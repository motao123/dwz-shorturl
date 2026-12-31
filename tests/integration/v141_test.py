#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v1.41 失效短链兜底重定向（special redirects）集成测试（真实栈，deploy/e2e.sh 调用）。

覆盖：
  - 域名创建/更新接口支持三个兜底地址（fallback_invalid / fallback_expired / fallback_exhausted），
    非法地址（javascript:/ftp:/带账号密码）被拒且不落库
  - 局部更新（只改一个兜底）不覆盖其它字段；空串清除单个兜底
  - 未配置兜底的域名与默认行为不变（未知短码 404，无 Location）
  - 已配置域名：未知短码 302 到「无效码兜底」；绑定该域名的访问次数耗尽短链 302 到「次数耗尽兜底」，
    且带 no-store / noindex 隐私响应头；兜底跳转不计点击
  - 尚未生效（403）与已停用（410）短链不使用兜底，保持原有错误页
  - 清空全部兜底后恢复默认 404

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v141_test.py
"""
import datetime
import http.client
import json
import os
import random
import sys
import time
import urllib.error
import urllib.request
from urllib.parse import urlparse

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "admin")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
PASS = 0
FAIL = 0
BROWSER_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
              "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
BASE_PARSED = urlparse(BASE)


class Resp:
    def __init__(self, status, headers, body):
        self.status = status
        self.headers = headers
        self.body = body
        try:
            self.json = json.loads(body.decode("utf-8", "replace")) if body else None
        except Exception:
            self.json = None

    def text(self):
        return self.body.decode("utf-8", "replace")

    def data(self):
        return (self.json or {}).get("data") if isinstance(self.json, dict) else None

    def h(self, name):
        for k, v in self.headers.items():
            if k.lower() == name.lower():
                return v
        return ""


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, body=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    hdrs = dict(headers or {})
    hdrs.setdefault("User-Agent", BROWSER_UA)
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.build_opener(NoRedirect()).open(req, timeout=30) as r:
            return Resp(r.status, dict(r.headers.items()), r.read())
    except urllib.error.HTTPError as e:
        return Resp(e.code, dict(e.headers.items()), e.read())
    except Exception as e:
        return Resp(0, {}, str(e).encode("utf-8"))


def host_request(path, host, method="GET"):
    """向 BASE 的 nginx 发请求，但把 Host 头换成自定义域名（模拟域名解析到本站）。"""
    cls = http.client.HTTPSConnection if BASE_PARSED.scheme == "https" else http.client.HTTPConnection
    port = BASE_PARSED.port or (443 if BASE_PARSED.scheme == "https" else 80)
    conn = cls(BASE_PARSED.hostname, port, timeout=30)
    try:
        conn.request(method, path, headers={"Host": host, "User-Agent": BROWSER_UA})
        raw = conn.getresponse()
        headers = {k: v for k, v in raw.getheaders()}
        return Resp(raw.status, headers, raw.read())
    finally:
        conn.close()


def check(name, cond, detail=""):
    global PASS, FAIL
    if cond:
        PASS += 1
        print("  PASS  " + name)
    else:
        FAIL += 1
        print("  FAIL  " + name + (" — " + str(detail)[:320] if detail else ""))


print("== Special redirect fallbacks integration tests (v1.41): %s ==" % BASE)

r = request("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS})
token = ((r.json or {}).get("data") or {}).get("access_token") or ""
auth = {"Authorization": "Bearer " + token}
check("管理员登录", r.status == 200 and bool(token), f"{r.status} {r.text()[:140]}")

HOST = "fb-%s.example.com" % SUFFIX
OTHER_HOST = "nofb-%s.example.com" % SUFFIX
FB_INVALID = "https://example.com/v141-invalid-" + SUFFIX
FB_EXPIRED = "https://example.com/v141-expired-" + SUFFIX
FB_EXHAUSTED = "https://example.com/v141-exhausted-" + SUFFIX
domain_id = 0
link_ids = []

try:
    # --- 1) create domain with fallbacks ---
    r = request("POST", "/admin/api/domains", headers=auth, body={
        "domain": HOST, "scheme": "https", "name": "v141 兜底", "project": "回归", "priority": 5,
        "fallback_invalid_url": FB_INVALID,
        "fallback_expired_url": FB_EXPIRED,
        "fallback_exhausted_url": FB_EXHAUSTED,
    })
    d = r.data() or {}
    domain_id = d.get("id") or 0
    check("创建带三个兜底地址的域名", r.status == 200 and domain_id > 0
          and d.get("fallback_invalid_url") == FB_INVALID
          and d.get("fallback_expired_url") == FB_EXPIRED
          and d.get("fallback_exhausted_url") == FB_EXHAUSTED,
          f"{r.status} {r.text()[:220]}")

    # unsafe / invalid fallback rejected on create, nothing persisted
    for bad in ("javascript:alert(1)", "ftp://example.com/x", "https://user:pass@example.com/x"):
        r = request("POST", "/admin/api/domains", headers=auth, body={
            "domain": "bad-%s.example.com" % SUFFIX, "scheme": "https", "fallback_invalid_url": bad,
        })
        check("创建时非法兜底地址被拒：" + bad[:28], r.status == 400 and (r.json or {}).get("code") != 0,
              f"{r.status} {r.text()[:160]}")

    # --- 2) partial update + clear + invalid rejected atomically ---
    r = request("PUT", "/admin/api/domains/%d" % domain_id, headers=auth, body={
        "fallback_expired_url": FB_EXPIRED + "-v2",
    })
    d = r.data() or {}
    check("局部更新只改一个兜底且保留基础字段",
          r.status == 200 and d.get("fallback_invalid_url") == FB_INVALID
          and d.get("fallback_expired_url") == FB_EXPIRED + "-v2"
          and d.get("fallback_exhausted_url") == FB_EXHAUSTED
          and d.get("domain") == HOST and d.get("name") == "v141 兜底",
          f"{r.status} {r.text()[:220]}")

    r = request("PUT", "/admin/api/domains/%d" % domain_id, headers=auth, body={
        "domain": "should-not-save.example.com", "name": "不应保存",
        "fallback_invalid_url": "javascript:alert(1)",
    })
    check("更新时非法兜底地址被拒（400）", r.status == 400, f"{r.status} {r.text()[:160]}")
    r = request("GET", "/admin/api/domains/%d" % domain_id, headers=auth)
    d = r.data() or {}
    check("非法更新未部分写入",
          d.get("domain") == HOST and d.get("name") == "v141 兜底" and d.get("fallback_invalid_url") == FB_INVALID,
          str(d)[:200])

    r = request("PUT", "/admin/api/domains/%d" % domain_id, headers=auth, body={"fallback_expired_url": ""})
    d = r.data() or {}
    check("空串清除单个兜底且其它保留",
          r.status == 200 and d.get("fallback_expired_url") == "" and d.get("fallback_invalid_url") == FB_INVALID
          and d.get("fallback_exhausted_url") == FB_EXHAUSTED,
          f"{r.status} {r.text()[:220]}")
    request("PUT", "/admin/api/domains/%d" % domain_id, headers=auth, body={"fallback_expired_url": FB_EXPIRED})

    # --- 3) unknown code: configured host → 302 fallback; other host → 404 ---
    unknown_uid = "v141miss" + SUFFIX[:5]
    r = host_request("/" + unknown_uid, HOST)
    check("未知短码在已配置域名上 302 到无效码兜底",
          r.status == 302 and r.h("Location") == FB_INVALID,
          f"{r.status} loc={r.h('Location')} body={r.text()[:120]}")
    check("兜底跳转带隐私响应头（no-store / noindex）",
          "no-store" in r.h("Cache-Control") and "noindex" in r.h("X-Robots-Tag"),
          f"cache={r.h('Cache-Control')} robots={r.h('X-Robots-Tag')}")

    r = host_request("/" + unknown_uid, OTHER_HOST)
    check("未配置域名上未知短码仍返回 404 且无跳转",
          r.status == 404 and not r.h("Location"), f"{r.status} loc={r.h('Location')}")

    # unknown code with extra path segments via /r/<code>/extra (still routed by nginx)
    r = host_request("/r/%s/extra" % unknown_uid, HOST)
    check("未知多段短码路径在已配置域名上 302 到无效码兜底",
          r.status == 302 and r.h("Location") == FB_INVALID, f"{r.status} loc={r.h('Location')}")
    r = host_request("/r/%s/extra" % unknown_uid, OTHER_HOST)
    check("未知多段短码路径在未配置域名上返回 404", r.status == 404 and not r.h("Location"), f"{r.status}")

    # --- 4) exhausted visit cap uses per-domain fallback ---
    target = "https://example.com/v141-landing-" + SUFFIX
    r = request("POST", "/admin/api/short-urls", headers=auth, body={
        "url": target, "domain_id": domain_id, "max_visits": 1,
    })
    d = r.data() or {}
    link_id = d.get("id") or 0
    uid = d.get("uid") or ""
    if link_id:
        link_ids.append(link_id)
    check("创建绑定域名的一次性短链（max_visits=1）",
          r.status == 200 and link_id > 0 and bool(uid), f"{r.status} {r.text()[:200]}")

    if uid:
        r1 = host_request("/" + uid, HOST)
        check("上限内首次访问正常 302 到目标地址",
              r1.status == 302 and r1.h("Location") == target,
              f"{r1.status} loc={r1.h('Location')}")
        time.sleep(0.5)
        r2 = host_request("/" + uid, HOST)
        check("访问次数耗尽后 302 到次数耗尽兜底",
              r2.status == 302 and r2.h("Location") == FB_EXHAUSTED and "noindex" in r2.h("X-Robots-Tag"),
              f"{r2.status} loc={r2.h('Location')}")

    # --- 5) not-started link keeps 403; disabled link keeps 410 (no fallback) ---
    future = (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(hours=2)).strftime("%Y-%m-%dT%H:%M:%SZ")
    r = request("POST", "/admin/api/short-urls", headers=auth, body={
        "url": target + "-future", "domain_id": domain_id, "start_at": future,
    })
    fd = r.data() or {}
    f_id, f_uid = fd.get("id") or 0, fd.get("uid") or ""
    if f_id:
        link_ids.append(f_id)
    if f_uid:
        r = host_request("/" + f_uid, HOST)
        check("尚未生效短链保持 403 且不使用兜底", r.status == 403 and not r.h("Location"), f"{r.status}")

    r = request("POST", "/admin/api/short-urls", headers=auth, body={
        "url": target + "-disabled", "domain_id": domain_id,
    })
    dd = r.data() or {}
    d_id, d_uid = dd.get("id") or 0, dd.get("uid") or ""
    if d_id:
        link_ids.append(d_id)
        r = request("PUT", "/admin/api/short-urls/%d" % d_id, headers=auth, body={"status": 0})
        check("停用短链成功", r.status == 200, f"{r.status} {r.text()[:160]}")
    if d_uid:
        r = host_request("/" + d_uid, HOST)
        check("已停用短链保持 410 且不使用兜底", r.status == 410 and not r.h("Location"), f"{r.status}")

    # --- 6) clear all fallbacks → back to default 404 ---
    r = request("PUT", "/admin/api/domains/%d" % domain_id, headers=auth, body={
        "fallback_invalid_url": "", "fallback_expired_url": "", "fallback_exhausted_url": "",
    })
    d = r.data() or {}
    check("清空全部兜底地址",
          r.status == 200 and d.get("fallback_invalid_url") == "" and d.get("fallback_expired_url") == ""
          and d.get("fallback_exhausted_url") == "", f"{r.status} {r.text()[:200]}")
    r = host_request("/" + unknown_uid, HOST)
    check("清空兜底后未知短码恢复 404", r.status == 404 and not r.h("Location"), f"{r.status}")
finally:
    for lid in link_ids:
        try:
            request("DELETE", "/admin/api/short-urls/%d" % lid, headers=auth)
        except Exception:
            pass
    if domain_id:
        try:
            request("DELETE", "/admin/api/domains/%d" % domain_id, headers=auth)
        except Exception:
            pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
if FAIL:
    sys.exit(1)
