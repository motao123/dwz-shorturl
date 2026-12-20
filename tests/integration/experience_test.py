#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""增长体验集成测试（真实栈，deploy/e2e.sh 调用，v1.19）。

覆盖：
  - 管理端创建/更新短链的 forward_query（查询参数透传）与 og_title/og_description/og_image 字段
  - 查询参数透传：Go /r/:code 追加访客查询串；PHP do.php 追加且排除路由参数 uid；关闭后不再透传
  - Open Graph 预览：爬虫 UA 访问 Go /r/:code 与 PHP do.php 都返回 200 HTML（含 og:title /
    og:description / og:image / og:url，HTML 转义）；普通浏览器 UA 仍 302
  - 预览图片地址经 SSRF 校验（内网地址被拒 400）
  - 结束时删除测试短链

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/experience_test.py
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
BOT_UA = "TelegramBot (like TwitterBot)"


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
        print("  FAIL  " + name + (" — " + str(detail)[:320] if detail else ""))


def location(r):
    return r.header("Location")


def query_of(url):
    q = urllib.parse.urlparse(url).query
    return {k: v[-1] for k, v in urllib.parse.parse_qs(q).items()}


print("== Experience (forward_query + Open Graph preview) integration tests: %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

link_id = 0
uid = ""
target = f"https://example.com/exp-{SUFFIX}"
try:
    # SSRF-safe validation of og_image
    r = request("POST", "/admin/api/short-urls", jar=jar, body={
        "url": target, "og_title": "标题", "og_image": "http://127.0.0.1/og.png",
    })
    check("非法预览图片地址（内网）被拒绝 400",
          r.status == 400 and "预览图片地址不可用" in r.text(), f"{r.status} {r.text()[:140]}")

    # create with forward_query + Open Graph overrides
    r = request("POST", "/admin/api/short-urls", jar=jar, body={
        "url": target,
        "forward_query": True,
        "og_title": "预览验收标题",
        "og_description": "活动描述 & 详情",
        "og_image": "https://example.com/og-cover.png",
    })
    d = r.data() or {}
    link_id, uid = d.get("id") or 0, d.get("uid") or ""
    check("创建带透传与 OG 自定义预览的短链成功", r.status == 200 and link_id > 0 and bool(uid)
          and d.get("forward_query") is True and d.get("og_title") == "预览验收标题"
          and d.get("og_description") == "活动描述 & 详情" and d.get("og_image") == "https://example.com/og-cover.png",
          f"{r.status} {r.text()[:200]}")
    if not link_id:
        raise RuntimeError("create failed")

    # ---- forward_query: Go path ----
    r = request("GET", f"/r/{uid}?utm_source=wx&keep=1", headers={"User-Agent": CHROME_UA})
    loc = location(r)
    q = query_of(loc)
    check("Go: forward_query 开启时访客查询串追加到跳转目标",
          r.status == 302 and loc.startswith(target) and q == {"utm_source": "wx", "keep": "1"},
          f"{r.status} {loc}")

    # ---- forward_query: PHP path (routing param uid excluded) ----
    r = request("GET", f"/do.php?uid={uid}&utm_source=wx&keep=1", headers={"User-Agent": CHROME_UA})
    loc = location(r)
    q = query_of(loc)
    check("PHP: 访客查询串追加且排除路由参数 uid",
          r.status == 302 and loc.startswith(target) and q == {"utm_source": "wx", "keep": "1"},
          f"{r.status} {loc}")

    # ---- Open Graph preview: bot UA gets HTML on both stacks ----
    r = request("GET", f"/r/{uid}", headers={"User-Agent": BOT_UA})
    body = r.text()
    check("Go: 爬虫 UA 返回 200 HTML 预览页（不 302）",
          r.status == 200 and r.header("Content-Type").startswith("text/html")
          and '<meta property="og:title" content="预览验收标题">' in body
          and '<meta property="og:description" content="活动描述 &amp; 详情">' in body
          and '<meta property="og:image" content="https://example.com/og-cover.png">' in body
          and '<meta property="og:url" content="' in body and 'name="twitter:card" content="summary_large_image"' in body,
          f"{r.status} {body[:240]}")
    check("Go: 预览页未泄露未转义的原始脚本/未设置 no-store 之外的问题",
          "no-store" in r.header("Cache-Control"), r.header("Cache-Control"))

    r = request("GET", f"/do.php?uid={uid}", headers={"User-Agent": BOT_UA})
    body = r.text()
    check("PHP: 爬虫 UA 同样返回 200 HTML 预览页且 OG 标签一致",
          r.status == 200 and r.header("Content-Type").startswith("text/html")
          and '<meta property="og:title" content="预览验收标题">' in body
          and '<meta property="og:description" content="活动描述 &amp; 详情">' in body
          and '<meta property="og:image" content="https://example.com/og-cover.png">' in body
          and '<meta property="og:url" content="' in body,
          f"{r.status} {body[:240]}")

    # ---- Ordinary browsers still get 302 on both stacks ----
    r = request("GET", f"/r/{uid}", headers={"User-Agent": CHROME_UA})
    check("Go: 普通浏览器 UA 仍 302 跳转", r.status == 302 and location(r) == target, f"{r.status} {location(r)}")
    r = request("GET", f"/do.php?uid={uid}", headers={"User-Agent": CHROME_UA})
    check("PHP: 普通浏览器 UA 仍 302 跳转", r.status == 302 and location(r) == target, f"{r.status} {location(r)}")

    # ---- update: disable forward_query and clear OG overrides ----
    r = request("PUT", f"/admin/api/short-urls/{link_id}", jar=jar, body={
        "forward_query": False, "og_title": "", "og_description": "", "og_image": "",
    })
    d = r.data() or {}
    check("更新可关闭透传并清空 OG 自定义字段",
          r.status == 200 and d.get("forward_query") is False and d.get("og_title") == ""
          and d.get("og_image") == "", f"{r.status} {r.text()[:200]}")

    r = request("GET", f"/r/{uid}?utm_source=wx", headers={"User-Agent": CHROME_UA})
    check("Go: 关闭透传后不再追加查询串", r.status == 302 and location(r) == target, f"{r.status} {location(r)}")
    r = request("GET", f"/do.php?uid={uid}&utm_source=wx", headers={"User-Agent": CHROME_UA})
    check("PHP: 关闭透传后不再追加查询串", r.status == 302 and location(r) == target, f"{r.status} {location(r)}")
    r = request("GET", f"/r/{uid}", headers={"User-Agent": BOT_UA})
    check("Go: 清空 OG 后爬虫访问恢复 302", r.status == 302 and location(r) == target, f"{r.status} {location(r)}")
finally:
    if link_id:
        request("DELETE", f"/admin/api/short-urls/{link_id}", jar=jar)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
