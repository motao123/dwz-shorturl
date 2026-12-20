#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""统计可信与隐私基线 集成测试（真实栈，deploy/e2e.sh 调用，v1.13）。

覆盖：
  - analytics.filter_bots=true（默认）：Googlebot / curl 等机器人访问 302 正常跳转，
    但 click_logs 记 is_bot=1，不计入短链 clicks 与统计（total 为 0）
  - 浏览器 UA 访问正常计数，统计 total 与列表 clicks 一致
  - 关闭 analytics.filter_bots 后机器人访问也计数；恢复开启后再次过滤
  - analytics.ip_storage_mode 的 truncate / hash / none 不破坏点击统计
  - 配置修改即时生效（runtime_config 缓存失效）
  - 结束时还原配置并删除测试短链

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/analytics_trust_test.py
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

BOT_UA = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
CURL_UA = "curl/8.5.0"
CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
IPHONE_UA = ("Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 "
             "(KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1")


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


def login(jar, username, password):
    return request("POST", "/admin/api/auth/login", jar=jar, body={"username": username, "password": password})


def set_config(jar, key, value):
    """Update one system_configs value through the admin API (invalidates cache)."""
    return request("PUT", "/admin/api/configs", jar=jar, body={
        "configs": [{"config_key": key, "config_value": value}]
    })


def link_stats(jar, link_id):
    r = request("GET", f"/admin/api/stats/link/{link_id}", jar=jar)
    return r


def link_clicks(jar, uid):
    r = request("GET", f"/admin/api/short-urls?keyword={uid}", jar=jar)
    rows = (r.data() or {}).get("list") or []
    for row in rows:
        if row.get("uid") == uid:
            return row.get("clicks")
    return None


def hit(uid, ua):
    return request("GET", f"/r/{uid}", headers={"User-Agent": ua})


def flush_clicks():
    # ClickQueue batch worker flushes every 2s (or at 100 events).
    time.sleep(2.8)


print("== Analytics trust integration tests: %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = login(jar, ADMIN_USER, ADMIN_PASS)
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

link_id = 0
uid = ""
try:
    # Force the documented defaults for the duration of this suite.
    r1 = set_config(jar, "analytics.filter_bots", "true")
    r2 = set_config(jar, "analytics.ip_storage_mode", "truncate")
    check("管理员可更新统计可信配置项", r1.status == 200 and r2.status == 200, f"{r1.status}/{r2.status} {r1.text()[:100]}")

    target = f"https://example.com/trust-{SUFFIX}"
    r = request("POST", "/admin/api/short-urls", jar=jar, body={"url": target})
    uid = (r.data() or {}).get("uid") or ""
    link_id = (r.data() or {}).get("id") or 0
    check("创建测试短链成功", r.status == 200 and bool(uid) and link_id > 0, f"{r.status} {r.text()[:160]}")

    # 1) Bot traffic: redirect works (302) but must not count.
    for ua in (BOT_UA, CURL_UA):
        b = hit(uid, ua)
        check(f"机器人访问仍正常跳转（{ua[:18]}）",
              b.status == 302 and target in (b.headers.get("Location") or ""), f"{b.status} {dict(b.headers)}")
    flush_clicks()
    r = link_stats(jar, link_id)
    check("开启过滤时机器人访问不计入统计 total=0", r.status == 200 and (r.data() or {}).get("total") == 0, f"{r.status} {r.text()[:160]}")
    check("开启过滤时机器人访问不计入 short_urls.clicks", link_clicks(jar, uid) == 0, f"clicks={link_clicks(jar, uid)}")

    # 2) Human traffic counts (and matches the list counter).
    for ua in (CHROME_UA, IPHONE_UA):
        h = hit(uid, ua)
        check("真实浏览器访问 302 跳转", h.status == 302 and target in (h.headers.get("Location") or ""), f"{h.status}")
    flush_clicks()
    r = link_stats(jar, link_id)
    total_human = (r.data() or {}).get("total")
    check("浏览器访问正常计数 total=2", r.status == 200 and total_human == 2, f"{r.status} {r.text()[:160]}")
    check("列表 clicks 与统计 total 一致", link_clicks(jar, uid) == 2, f"clicks={link_clicks(jar, uid)}")

    # 3) Turning the filter off makes bot hits count again; turning it back on filters them.
    r = set_config(jar, "analytics.filter_bots", "false")
    check("关闭过滤开关成功", r.status == 200, f"{r.status}")
    hit(uid, BOT_UA)
    flush_clicks()
    r = link_stats(jar, link_id)
    check("关闭过滤后机器人访问计入统计 total=3", (r.data() or {}).get("total") == 3, f"{r.text()[:160]}")

    r = set_config(jar, "analytics.filter_bots", "true")
    check("重新开启过滤开关成功", r.status == 200, f"{r.status}")
    hit(uid, CURL_UA)
    flush_clicks()
    r = link_stats(jar, link_id)
    check("重新开启过滤后机器人访问不再计数 total 仍为 3", (r.data() or {}).get("total") == 3, f"{r.text()[:160]}")

    # 4) IP storage modes must not break counting; each human hit adds exactly one.
    expected = 3
    for mode in ("hash", "none", "truncate"):
        r = set_config(jar, "analytics.ip_storage_mode", mode)
        check(f"切换 IP 存储策略为 {mode} 成功", r.status == 200, f"{r.status}")
        hit(uid, CHROME_UA)
        flush_clicks()
        expected += 1
        r = link_stats(jar, link_id)
        check(f"IP 存储策略 {mode} 下浏览器点击正常计数 total={expected}",
              (r.data() or {}).get("total") == expected, f"{r.text()[:160]}")
finally:
    # Always restore defaults & remove the test link, even if an assertion failed.
    try:
        set_config(jar, "analytics.filter_bots", "true")
        set_config(jar, "analytics.ip_storage_mode", "truncate")
    except Exception:
        pass
    if link_id:
        d = request("DELETE", f"/admin/api/short-urls/{link_id}", jar=jar)
        check("清理测试短链成功", d.status == 200, f"{d.status} {d.text()[:120]}")

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
