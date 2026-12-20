#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""开放平台集成测试（真实栈，deploy/e2e.sh 调用，v1.15）。

覆盖：
  - 公开只读分析 API（analytics.read scope）：overview / trend / top / countries /
    referrer-types / links/:id，按 API Key 所属工作区隔离、Top 结果脱敏
  - 无 analytics.read 的 Key 访问分析接口返回 403；无 Key 返回 401；旧 /public/api 别名可用
  - 公开创建响应包含 id，供 analytics/links/:id 使用
  - Webhook 生命周期事件：link.updated / link.deleted 按订阅写入投递队列（含 payload uid）
  - 结束时清理测试短链、Webhook 与 API Key

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/open_platform_test.py
"""
import http.cookiejar
import json
import os
import random
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
PASS = 0
FAIL = 0

CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")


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


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, jar=None, body=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = dict(headers or {})
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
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
        print("  FAIL  " + name + (" — " + str(detail)[:300] if detail else ""))


def admin(method, path, body=None, jar=None):
    return request(method, path, jar=jar, body=body)


def poll_job(jar, hook_id, event, max_wait=4.0):
    deadline = time.time() + max_wait
    last = None
    while time.time() < deadline:
        r = request("GET", f"/admin/api/webhooks/jobs?webhook_id={hook_id}&event={event}&per_page=20", jar=jar)
        rows = (r.data() or {}).get("list") or []
        last = rows
        if rows:
            return r, rows
        time.sleep(0.4)
    return last and None, last


print("== Open platform (analytics API + webhook events) integration tests: %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = admin("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS}, jar=jar)
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

key_a = key_b = None  # (id, plaintext)
hook_id = link_id = 0
uid = ""
try:
    # ---- API keys: A has analytics.read, B only short_urls.read ----
    r = admin("POST", "/admin/api/api-keys", jar=jar, body={
        "name": "open-platform-a-" + SUFFIX,
        "permissions": json.dumps(["short_urls.create", "short_urls.read", "short_urls.delete", "analytics.read"]),
        "rate_limit": 600,
    })
    d = r.data() or {}
    if r.status == 200 and d.get("id") and d.get("api_key"):
        key_a = (d["id"], d["api_key"])
    check("创建带 analytics.read 权限的 API Key", key_a is not None, f"{r.status} {r.text()[:160]}")

    r = admin("POST", "/admin/api/api-keys", jar=jar, body={
        "name": "open-platform-b-" + SUFFIX,
        "permissions": json.dumps(["short_urls.read"]),
        "rate_limit": 600,
    })
    d = r.data() or {}
    if r.status == 200 and d.get("id") and d.get("api_key"):
        key_b = (d["id"], d["api_key"])
    check("创建仅 short_urls.read 权限的 API Key", key_b is not None, f"{r.status} {r.text()[:160]}")

    # ---- Public API v1: create link, returns id + uid; hit it twice ----
    target = f"https://example.com/open-platform-{SUFFIX}"
    if key_a:
        r = request("POST", "/public/api/v1/short-urls", body={"url": target},
                    headers={"X-API-Key": key_a[1]})
        d = r.data() or {}
        uid = d.get("uid") or ""
        link_id = d.get("id") or 0
        check("公开 API 创建短链返回 id 与 uid", r.status == 200 and bool(uid) and link_id > 0, f"{r.status} {r.text()[:160]}")

        if uid:
            for _ in range(2):
                hit = request("GET", f"/r/{uid}", headers={"User-Agent": CHROME_UA})
                assert hit.status == 302
        time.sleep(2.8)  # ClickQueue flush

    # ---- Public analytics API with analytics.read ----
    if key_a and uid:
        hdr = {"X-API-Key": key_a[1]}
        r = request("GET", "/public/api/v1/analytics/overview", headers=hdr)
        d = r.data() or {}
        check("GET /analytics/overview 返回统计概览",
              r.status == 200 and d.get("total_urls", 0) >= 1 and d.get("total_clicks", 0) >= 2
              and "today_clicks" in d and "active_rate" in d, f"{r.status} {r.text()[:160]}")

        r = request("GET", "/public/api/v1/analytics/trend?granularity=day&days=7", headers=hdr)
        check("GET /analytics/trend 返回趋势数组", r.status == 200 and isinstance(r.data(), list), f"{r.status} {r.text()[:120]}")

        r = request("GET", "/public/api/v1/analytics/top?limit=20", headers=hdr)
        top = r.data() if isinstance(r.data(), list) else []
        mine = next((row for row in top if row.get("uid") == uid), None)
        check("GET /analytics/top 包含本工作区短链且点击数正确",
              r.status == 200 and mine is not None and mine.get("clicks") == 2, f"{r.status} {str(top)[:200]}")
        check("公开 Top 结果已脱敏（不含 workspace_id / ip / password 字段）",
              mine is not None and "workspace_id" not in mine and "ip" not in mine and "password_hash" not in mine,
              str(mine)[:160])

        r = request("GET", "/public/api/v1/analytics/countries", headers=hdr)
        check("GET /analytics/countries 返回国家分布数组", r.status == 200 and isinstance(r.data(), list), f"{r.status} {r.text()[:100]}")
        r = request("GET", "/public/api/v1/analytics/referrer-types", headers=hdr)
        check("GET /analytics/referrer-types 返回来源类型数组", r.status == 200 and isinstance(r.data(), list), f"{r.status} {r.text()[:100]}")

        r = request("GET", f"/public/api/v1/analytics/links/{link_id}", headers=hdr)
        d = r.data() or {}
        check("GET /analytics/links/:id 返回单链统计且 total=2",
              r.status == 200 and d.get("uid") == uid and d.get("total") == 2, f"{r.status} {r.text()[:160]}")

        r = request("GET", "/public/api/analytics/overview", headers=hdr)
        check("旧 /public/api 别名仍可用并带弃用响应头",
              r.status == 200 and "deprecation" in {k.lower() for k in r.headers}, f"{r.status} {dict(r.headers)}")

    # ---- Scope & auth boundaries ----
    if key_b:
        r = request("GET", "/public/api/v1/analytics/overview", headers={"X-API-Key": key_b[1]})
        check("无 analytics.read 的 Key 访问分析接口返回 403", r.status == 403, f"{r.status} {r.text()[:120]}")
        r = request("GET", "/public/api/v1/short-urls", headers={"X-API-Key": key_b[1]})
        check("仅 short_urls.read 的 Key 仍可查询短链列表", r.status == 200, f"{r.status} {r.text()[:120]}")

    r = request("GET", "/public/api/v1/analytics/overview")
    check("未携带 API Key 访问分析接口返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

    # ---- Webhook lifecycle events: link.updated / link.deleted ----
    if link_id:
        r = admin("POST", "/admin/api/webhooks", jar=jar, body={
            "name": "open-platform-hook-" + SUFFIX,
            "url": f"https://example.com/open-hook-{SUFFIX}",
            "events": ["link.updated", "link.deleted"],
        })
        hook_id = (r.data() or {}).get("id") or 0
        check("创建订阅 link.updated / link.deleted 的 Webhook", r.status == 200 and hook_id > 0, f"{r.status} {r.text()[:160]}")

        if hook_id:
            new_target = f"https://example.com/open-platform-updated-{SUFFIX}"
            r = admin("PUT", f"/admin/api/short-urls/{link_id}", jar=jar, body={"long_url": new_target, "title": "开放平台测试"})
            check("管理员更新短链成功", r.status == 200, f"{r.status} {r.text()[:160]}")

            rr, rows = poll_job(jar, hook_id, "link.updated")
            ok_payload = False
            if rows:
                payload = rows[0].get("payload") or ""
                ok_payload = isinstance(payload, str) and uid in payload
            check("link.updated 事件写入持久化投递队列且载荷包含 uid",
                  rows is not None and len(rows) >= 1 and ok_payload,
                  f"rows={str(rows)[:240]}")

            r = admin("DELETE", f"/admin/api/short-urls/{link_id}", jar=jar)
            check("管理员删除短链成功", r.status == 200, f"{r.status} {r.text()[:160]}")
            link_id = 0

            rr, rows = poll_job(jar, hook_id, "link.deleted")
            ok_payload = False
            if rows:
                payload = rows[0].get("payload") or ""
                ok_payload = isinstance(payload, str) and uid in payload
            check("link.deleted 事件写入持久化投递队列且载荷包含 uid",
                  rows is not None and len(rows) >= 1 and ok_payload,
                  f"rows={str(rows)[:240]}")
finally:
    # Always clean up what we created (best effort).
    try:
        if hook_id:
            admin("DELETE", f"/admin/api/webhooks/{hook_id}", jar=jar)
    except Exception:
        pass
    try:
        if link_id:
            admin("DELETE", f"/admin/api/short-urls/{link_id}", jar=jar)
    except Exception:
        pass
    for k in (key_a, key_b):
        try:
            if k:
                rr = admin("DELETE", f"/admin/api/api-keys/{k[0]}", jar=jar)
                if k is key_a:
                    check("清理测试 API Key 成功", rr.status == 200, f"{rr.status} {rr.text()[:120]}")
        except Exception:
            pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
