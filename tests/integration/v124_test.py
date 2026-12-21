#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""会员中心增长能力对齐集成测试（真实栈，deploy/e2e.sh 调用，v1.24）。

覆盖：
  - 会员创建/编辑短链的 forward_query / Open Graph 预览 / conv_track（与管理台、公开 API 对齐）
  - 会员短链透传与转化追踪在 Go /r/:code 与 PHP do.php 双栈生效；爬虫 UA 返回会员配置的 OG 预览页
  - 会员三态更新：只改提交的字段（未提交的 og_image 保持原值）
  - 会员条件跳转规则：本人可读写并双栈生效、空数组清空、SSRF 目标拒绝、跨会员 404、未登录 401
  - 会员 OG 图片本地上传（校验、公网只读、ETag/304、配额隔离、上传后的自托管 URL 即使在本机部署也可保存）
  - 结束时删除测试短链

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v124_test.py
"""
import http.cookiejar
import json
import os
import random
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
PASS = 0
FAIL = 0

CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
IPHONE_UA = ("Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 "
             "(KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1")
BOT_UA = "TelegramBot (like TwitterBot)"
# 1x1 transparent PNG
PNG_B64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="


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
        return (self.json or {}).get("data")

    def header(self, name):
        for k, v in self.headers.items():
            if k.lower() == name.lower():
                return v
        return ""


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, jar=None, body=None, form=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = dict(headers or {})
    hdrs.setdefault("User-Agent", CHROME_UA)
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    elif form is not None:
        data = urllib.parse.urlencode(form).encode("utf-8")
        hdrs["Content-Type"] = "application/x-www-form-urlencoded"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    handlers = [NoRedirect()]
    if jar is not None:
        handlers.append(urllib.request.HTTPCookieProcessor(jar))
    opener = urllib.request.build_opener(*handlers)
    try:
        with opener.open(req, timeout=25) as r:
            return Resp(r.status, dict(r.headers.items()), r.read())
    except urllib.error.HTTPError as e:
        return Resp(e.code, dict(e.headers.items()), e.read())
    except Exception as e:
        return Resp(0, {}, str(e).encode("utf-8"))


def check(name, cond, detail=""):
    global PASS, FAIL
    if cond:
        PASS += 1
        print("  PASS  " + name)
    else:
        FAIL += 1
        print("  FAIL  " + name + (" — " + str(detail)[:320] if detail else ""))


def location(r):
    return r.header("Location")


def query_of(url):
    q = urllib.parse.urlparse(url).query
    return {k: v[-1] for k, v in urllib.parse.parse_qs(q).items()}


def has_member_cookie(jar):
    return any(c.name == "dwz_member_token" and c.value for c in jar)


def register_member(tag):
    jar = http.cookiejar.CookieJar()
    r = request("GET", "/member.php", jar=jar)
    csrf = ((r.json or {}).get("data") or {}).get("csrf") or ""
    username = ("m24" + tag + SUFFIX)[:28]
    r = request("POST", "/member.php", jar=jar, form={
        "action": "register", "csrf": csrf, "agree": "1",
        "username": username, "email": username + "@example.com", "password": "Passw0rd!123",
    })
    return jar, username, r


print("== Member growth parity integration tests (v1.24): %s ==" % BASE)

admin_jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=admin_jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

m1_jar, m1_name, reg1 = register_member("a")
m2_jar, m2_name, reg2 = register_member("b")
check("注册两个测试会员（令牌仅走 HttpOnly Cookie）",
      reg1.status == 200 and reg2.status == 200 and has_member_cookie(m1_jar) and has_member_cookie(m2_jar)
      and (reg1.json or {}).get("result") == 1 and (reg2.json or {}).get("result") == 1,
      f"{reg1.status} {reg1.text()[:120]} / {reg2.status} {reg2.text()[:120]}")

member_link_ids = []
admin_link_ids = []

try:
    # ---- 1) 创建会员短链：透传 + 转化追踪 + OG 预览 ----
    target = f"https://example.com/v124-member-{SUFFIX}"
    r = request("POST", "/member/api/links", jar=m1_jar, body={
        "url": target,
        "title": "会员增长链接",
        "forward_query": True,
        "conv_track": True,
        "og_title": "会员预览标题",
        "og_description": "会员描述 & 详情",
        "og_image": "https://example.com/member-og.png",
    })
    d = r.data() or {}
    link_id, uid = d.get("id") or 0, d.get("uid") or ""
    if link_id:
        member_link_ids.append(link_id)
    check("会员创建带透传/转化/OG 的短链成功", r.status == 200 and link_id > 0 and bool(uid),
          f"{r.status} {r.text()[:200]}")

    # ---- 2) 会员短链列表回显增长字段 ----
    r = request("GET", "/member/api/links?keyword=" + uid, jar=m1_jar)
    rows = (r.data() or {}).get("list") or []
    hit = next((x for x in rows if x.get("uid") == uid), {})
    check("会员短链列表回显 forward_query / conv_track / OG 字段",
          r.status == 200 and hit.get("forward_query") is True and hit.get("conv_track") is True
          and hit.get("og_title") == "会员预览标题" and hit.get("og_description") == "会员描述 & 详情"
          and hit.get("og_image") == "https://example.com/member-og.png",
          f"{r.status} {json.dumps(hit, ensure_ascii=False)[:260]}")

    # ---- 3) 双栈跳转：透传 + dwz_cid ----
    r = request("GET", f"/r/{uid}?utm_source=wx&keep=1", headers={"User-Agent": CHROME_UA})
    loc = location(r)
    q = query_of(loc)
    check("Go: 会员短链透传查询串并附带 dwz_cid",
          r.status == 302 and loc.startswith(target) and q.get("utm_source") == "wx" and q.get("keep") == "1"
          and re.fullmatch(r"[0-9a-f]{24}", q.get("dwz_cid") or "") is not None,
          f"{r.status} {loc}")

    r = request("GET", f"/do.php?uid={uid}&utm_source=wx&keep=1", headers={"User-Agent": CHROME_UA})
    loc = location(r)
    q = query_of(loc)
    check("PHP: 会员短链透传且排除 uid 并附带 dwz_cid",
          r.status == 302 and loc.startswith(target) and q.get("utm_source") == "wx" and q.get("keep") == "1"
          and q.get("uid") is None and re.fullmatch(r"[0-9a-f]{24}", q.get("dwz_cid") or "") is not None,
          f"{r.status} {loc}")

    # ---- 4) 爬虫 UA 读取会员配置的 OG 预览（Go + PHP）----
    r = request("GET", f"/r/{uid}", headers={"User-Agent": BOT_UA})
    body = r.text()
    check("Go: 会员短链 OG 预览页含自定义标题/描述/图片",
          r.status == 200 and r.header("Content-Type").startswith("text/html")
          and '<meta property="og:title" content="会员预览标题">' in body
          and '<meta property="og:description" content="会员描述 &amp; 详情">' in body
          and '<meta property="og:image" content="https://example.com/member-og.png">' in body,
          f"{r.status} {body[:220]}")

    r = request("GET", f"/do.php?uid={uid}", headers={"User-Agent": BOT_UA})
    body = r.text()
    check("PHP: 会员短链 OG 预览页同样生效",
          r.status == 200 and '<meta property="og:title" content="会员预览标题">' in body
          and '<meta property="og:image" content="https://example.com/member-og.png">' in body,
          f"{r.status} {body[:220]}")

    # ---- 5) 三态更新：关闭透传/转化、改 OG 标题与描述，未提交的 og_image 保持不变 ----
    r = request("PUT", f"/member/api/links/{link_id}", jar=m1_jar, body={
        "long_url": "",
        "forward_query": False,
        "conv_track": False,
        "og_title": "更新后的标题",
        "og_description": "",
    })
    d = r.data() or {}
    check("会员更新增长字段生效且未提交的 og_image 保留",
          r.status == 200 and d.get("forward_query") is False and d.get("conv_track") is False
          and d.get("og_title") == "更新后的标题" and d.get("og_description") == ""
          and d.get("og_image") == "https://example.com/member-og.png",
          f"{r.status} {r.text()[:260]}")

    r = request("GET", f"/r/{uid}?utm_source=wx", headers={"User-Agent": CHROME_UA})
    check("Go: 关闭透传与转化后不再追加查询串与 dwz_cid",
          r.status == 302 and location(r) == target, f"{r.status} {location(r)}")
    r = request("GET", f"/do.php?uid={uid}&utm_source=wx", headers={"User-Agent": CHROME_UA})
    check("PHP: 关闭透传与转化后不再追加查询串", r.status == 302 and location(r) == target,
          f"{r.status} {location(r)}")

    # ---- 6) 会员 OG 图片上传 ----
    r = request("POST", "/member/api/og-images", jar=m1_jar, body={"data": "data:image/png;base64," + PNG_B64})
    og = r.data() or {}
    og_token, og_url = og.get("token") or "", og.get("url") or ""
    # 注意：og_url 的 origin 取自服务端 PUBLIC_BASE_URL，可能与本机测试 BASE_URL 不同
    # （CNB 预览经 SSH 访问 127.0.0.1 时就是如此），因此只断言路径形态与可访问性。
    check("会员上传 OG 预览图片成功（返回 token 与公网 URL）",
          r.status == 200 and len(og_token) == 48 and og.get("mime") == "image/png"
          and bool(re.match(r"^https?://[^/]+/public/og-images/" + og_token + "$", og_url)),
          f"{r.status} {r.text()[:200]}")
    if og_token:
        r = request("GET", "/public/og-images/" + og_token)
        check("会员上传的图片经公网只读端点可访问",
              r.status == 200 and r.header("Content-Type") == "image/png" and len(r.body) > 0
              and r.header("ETag") == '"' + og_token + '"',
              f"{r.status} {r.header('Content-Type')} {len(r.body)}")
        r = request("GET", "/public/og-images/" + og_token, headers={"If-None-Match": '"' + og_token + '"'})
        check("上传图片支持 ETag 304", r.status == 304, f"{r.status}")

    r = request("POST", "/member/api/og-images", jar=m1_jar, body={"data": "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="})
    check("会员上传非法/不支持类型被拒绝 400", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = request("POST", "/member/api/og-images", body={"data": "data:image/png;base64," + PNG_B64})
    check("未登录上传会员 OG 图片返回 401", r.status == 401, f"{r.status} {r.text()[:140]}")

    # ---- 7) 上传的自托管 URL 在本机部署（PUBLIC_BASE_URL=http://localhost:PORT）下可作为 og_image 保存 ----
    if og_url:
        r = request("PUT", f"/member/api/links/{link_id}", jar=m1_jar, body={
            "long_url": "", "og_image": og_url,
        })
        d = r.data() or {}
        check("会员可将本机部署上传的 OG 图片 URL 保存到短链（自托管地址免 SSRF 误杀）",
              r.status == 200 and d.get("og_image") == og_url, f"{r.status} {r.text()[:220]}")
        r = request("GET", f"/r/{uid}", headers={"User-Agent": BOT_UA})
        check("预览页 og:image 指向会员上传的自托管图片",
              r.status == 200 and '<meta property="og:image" content="' + og_url.replace("&", "&amp;") + '">' in r.text(),
              f"{r.status} {r.text()[:260]}")

    # 管理端上传的自托管 URL 同样可保存（同一校验函数）
    r = request("POST", "/admin/api/og-images", jar=admin_jar, body={"data": "data:image/png;base64," + PNG_B64})
    a_og = r.data() or {}
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": f"https://example.com/v124-admin-{SUFFIX}", "og_image": a_og.get("url") or "",
    })
    ad = r.data() or {}
    if ad.get("id"):
        admin_link_ids.append(ad["id"])
    check("管理端上传的自托管 OG 图片 URL 也可保存到短链",
          r.status == 200 and a_og.get("url") and ad.get("og_image") == a_og.get("url"),
          f"{r.status} {r.text()[:200]}")

    # ---- 8) 会员条件跳转规则：所有权与校验 ----
    r = request("GET", f"/member/api/links/{link_id}/rules")
    check("未登录读取会员规则返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

    r = request("GET", f"/member/api/links/{link_id}/rules", jar=m2_jar)
    check("其他会员读取规则返回 404（不泄露链接存在性）", r.status == 404, f"{r.status} {r.text()[:140]}")
    r = request("PUT", f"/member/api/links/{link_id}/rules", jar=m2_jar, body={"rules": []})
    check("其他会员写入规则返回 404", r.status == 404, f"{r.status} {r.text()[:140]}")

    r = request("GET", "/member/api/links/not-a-number/rules", jar=m1_jar)
    check("非法链接 ID 返回 400", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = request("PUT", f"/member/api/links/{link_id}/rules", jar=m1_jar, body={
        "rules": [{"name": "ssrf", "priority": 10, "enabled": True, "action": "redirect",
                   "target_url": "http://127.0.0.1/private"}],
    })
    check("会员规则目标地址经 SSRF 校验被拒绝 400", r.status == 400 and "跳转目标地址不可用" in r.text(),
          f"{r.status} {r.text()[:160]}")

    # ---- 9) 会员保存规则并在 Go / PHP 双栈生效 ----
    mobile_target = f"https://example.com/v124-mobile-{SUFFIX}"
    r = request("PUT", f"/member/api/links/{link_id}/rules", jar=m1_jar, body={
        "rules": [{"name": "移动端", "priority": 10, "enabled": True,
                   "conditions": {"devices": ["mobile"]}, "action": "redirect", "target_url": mobile_target}],
    })
    saved = ((r.data() or {}).get("rules")) or []
    check("会员保存条件跳转规则成功", r.status == 200 and len(saved) == 1
          and saved[0].get("target_url") == mobile_target, f"{r.status} {r.text()[:200]}")

    r = request("GET", f"/member/api/links/{link_id}/rules", jar=m1_jar)
    got = ((r.data() or {}).get("rules")) or []
    check("会员读取规则回显（含设备条件）",
          r.status == 200 and len(got) == 1 and (got[0].get("conditions") or {}).get("devices") == ["mobile"],
          f"{r.status} {r.text()[:220]}")

    r = request("GET", f"/r/{uid}", headers={"User-Agent": IPHONE_UA})
    check("Go: 会员规则对 iPhone UA 生效跳转到移动端目标",
          r.status == 302 and location(r) == mobile_target, f"{r.status} {location(r)}")
    r = request("GET", f"/do.php?uid={uid}", headers={"User-Agent": IPHONE_UA})
    check("PHP: 会员规则对 iPhone UA 同样生效",
          r.status == 302 and location(r) == mobile_target, f"{r.status} {location(r)}")
    r = request("GET", f"/r/{uid}", headers={"User-Agent": CHROME_UA})
    check("Go: 桌面 UA 未命中规则回落默认目标", r.status == 302 and location(r) == target,
          f"{r.status} {location(r)}")

    r = request("PUT", f"/member/api/links/{link_id}/rules", jar=m1_jar, body={"rules": []})
    check("会员清空全部规则", r.status == 200 and len(((r.data() or {}).get("rules")) or []) == 0,
          f"{r.status} {r.text()[:160]}")
    r = request("GET", f"/r/{uid}", headers={"User-Agent": IPHONE_UA})
    check("清空规则后移动端 UA 恢复默认目标", r.status == 302 and location(r) == target,
          f"{r.status} {location(r)}")
finally:
    for lid in member_link_ids:
        request("DELETE", f"/member/api/links/{lid}", jar=m1_jar)
    for lid in admin_link_ids:
        request("DELETE", f"/admin/api/short-urls/{lid}", jar=admin_jar)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
