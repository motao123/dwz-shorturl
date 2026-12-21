#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Go 单栈化（v1.29）集成测试（真实栈，deploy/e2e.sh 调用）。

历史 PHP 入口（/、/index.php、/sitemap.xml、/rum.php、/stats.php、/api.php、
/member.php、/do.php、/report.php）现在全部由 Go 后端处理，URL 保持兼容：

  - 首页与 /index.php 由 Go 读取 system_configs 渲染：修改 seo.title 后立即生效
  - /sitemap.xml 与 /sitemap.php 返回同一份 XML，包含首页 / API 双语页 / 产品页
  - /rum.php 对有效/非法请求一律 204，非 POST 也 204
  - /stats.php 默认禁用返回 404；不泄露任何 PHP 运行时响应头（X-Powered-By）
  - 历史入口的方法门控、会话 Cookie 属性、举报页跳转与错误页请求编号仍与旧契约一致

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v129_test.py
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
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "admin")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
PASS = 0
FAIL = 0
BROWSER_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
              "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")


class Resp:
    def __init__(self, status, headers, body, set_cookies=None):
        self.status = status
        self.headers = headers
        self.body = body
        self.set_cookies = set_cookies or []
        try:
            self.json = json.loads(body.decode("utf-8", "replace")) if body else None
        except Exception:
            self.json = None

    def text(self):
        return self.body.decode("utf-8", "replace")

    def header(self, name):
        for k, v in self.headers.items():
            if k.lower() == name.lower():
                return v
        return ""

    def cookie_header(self, name):
        for c in self.set_cookies:
            if c.startswith(name + "="):
                return c
        return ""


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, jar=None, body=None, form=None, headers=None, raw=None):
    url = path if path.startswith("http") else BASE + path
    data = raw
    hdrs = dict(headers or {})
    hdrs.setdefault("User-Agent", BROWSER_UA)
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
            set_cookies = r.headers.get_all("Set-Cookie") if hasattr(r.headers, "get_all") else [
                v for k, v in r.headers.items() if k.lower() == "set-cookie"]
            return Resp(r.status, dict(r.headers.items()), r.read(), list(set_cookies or []))
    except urllib.error.HTTPError as e:
        set_cookies = e.headers.get_all("Set-Cookie") if hasattr(e.headers, "get_all") else [
            v for k, v in e.headers.items() if k.lower() == "set-cookie"]
        return Resp(e.code, dict(e.headers.items()), e.read(), list(set_cookies or []))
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


print("== Go single-stack integration tests (v1.29): %s ==" % BASE)

# --- admin login ---
r = request("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS})
admin_token = ((r.json or {}).get("data") or {}).get("access_token") or ""
check("管理员登录", r.status == 200 and bool(admin_token), f"{r.status} {r.text()[:160]}")

# --- homepage rendering from system_configs ---
old_title = ""
r = request("GET", "/admin/api/configs", headers={"Authorization": "Bearer " + admin_token})
configs = r.json.get("data") if isinstance(r.json, dict) else None
if isinstance(configs, dict):
    configs = configs.get("list") or []
for c in configs or []:
    if c.get("config_key") == "seo.title":
        old_title = c.get("config_value") or ""
new_title = "单栈验证 " + SUFFIX
try:
    r = request("PUT", "/admin/api/configs",
                headers={"Authorization": "Bearer " + admin_token},
                body={"configs": [{"config_key": "seo.title", "config_value": new_title}]})
    check("管理端修改 seo.title 成功", r.status == 200, f"{r.status} {r.text()[:160]}")
    r = request("GET", "/")
    body = r.text()
    check("GET / 由 Go 渲染且即时反映配置（无 PHP 运行时头）",
          r.status == 200 and "text/html" in r.header("Content-Type").lower()
          and new_title in body and r.header("X-Powered-By") == "",
          f"{r.status} ct={r.header('Content-Type')} xpb={r.header('X-Powered-By')} title={'yes' if new_title in body else 'no'}")
    r2 = request("GET", "/index.php")
    check("GET /index.php 与首页渲染一致", r2.status == 200 and r2.text() == body, f"{r2.status}")
    check("首页默认移除未配置的统计脚本块",
          "hm.baidu.com" not in body and "googletagmanager.com" not in body)
finally:
    if old_title:
        request("PUT", "/admin/api/configs",
                headers={"Authorization": "Bearer " + admin_token},
                body={"configs": [{"config_key": "seo.title", "config_value": old_title}]})

# --- sitemap ---
r = request("GET", "/sitemap.xml")
body = r.text()
check("GET /sitemap.xml 由 Go 生成（含首页与双语 API 文档）",
      r.status == 200 and "application/xml" in r.header("Content-Type").lower()
      and re.search(r"<loc>https?://[^<]+/</loc>", body) is not None
      and "/api.html</loc>" in body and "/api.en.html</loc>" in body and "hreflang=\"en\"" in body,
      f"{r.status} {body[:200]}")
r2 = request("GET", "/sitemap.php")
check("GET /sitemap.php 与 /sitemap.xml 一致", r2.status == 200 and r2.text() == body, f"{r2.status}")

# --- RUM ---
beacon = json.dumps({"m": "cwv", "lcp": 1234.5678, "cls": 0.0123, "inp": 45.6, "ttfb": 12.3, "url": "/v129"}).encode("utf-8")
r = request("POST", "/rum.php", raw=beacon, headers={"Content-Type": "application/json"})
check("POST /rum.php 有效指标返回 204", r.status == 204, f"{r.status} {r.text()[:120]}")
check("POST /rum.php 非法 JSON 仍静默 204",
      request("POST", "/rum.php", raw=b"not-json", headers={"Content-Type": "application/json"}).status == 204)
check("GET /rum.php 返回 204", request("GET", "/rum.php").status == 204)

# --- stats (disabled by default) ---
r = request("GET", "/stats.php")
check("GET /stats.php 默认禁用返回 404", r.status == 404 and r.text().strip() == "Not Found", f"{r.status} {r.text()[:80]}")
r = request("GET", "/stats.php", headers={"X-Stats-Token": "guess"})
check("GET /stats.php 无有效令牌同样 404", r.status == 404, f"{r.status}")

# --- legacy entry method gates / headers ---
r = request("GET", "/api.php")
check("GET /api.php -> 405 JSON + Allow: POST（Go 单栈）",
      r.status == 405 and "POST" in r.header("Allow") and (r.json or {}).get("result") == 10010 and r.header("X-Powered-By") == "",
      f"{r.status} allow={r.header('Allow')} {r.text()[:120]}")
r = request("GET", "/batch.php")
check("GET /batch.php -> 405 JSON + Allow: POST", r.status == 405 and "POST" in r.header("Allow") and (r.json or {}).get("result") == 10010)

jar = http.cookiejar.CookieJar()
r = request("GET", "/member.php", jar=jar)
sess_cookie = r.cookie_header("dwz_member")
data = (r.json or {}).get("data") or {}
check("GET /member.php 下发会话 Cookie 与 CSRF（无 PHP 运行时头）",
      r.status == 200 and bool(data.get("csrf")) and "httponly" in sess_cookie.lower()
      and "samesite=lax" in sess_cookie.lower() and r.header("X-Powered-By") == "",
      f"{r.status} cookie={sess_cookie[:120]}")
r = request("GET", "/member.php", jar=http.cookiejar.CookieJar(), headers={"X-Forwarded-Proto": "https"})
ck = r.cookie_header("dwz_member").lower()
check("X-Forwarded-Proto: https 时 Go 单栈会话 Cookie 带 Secure",
      r.status == 200 and "secure" in ck and "httponly" in ck and "samesite=lax" in ck, ck[:160])

r = request("GET", "/do.php?uid=zzzzzz")
m = re.search(r"请求编号：([0-9a-f]{32})", r.text())
check("do.php 未知短码返回 Go 品牌错误页并展示请求编号（与响应头一致）",
      r.status == 404 and "短链不存在" in r.text() and m is not None and m.group(1) == r.header("X-Request-ID"),
      f"{r.status} hdr={r.header('X-Request-ID')} tail={r.text()[-120:]}")

r = request("GET", "/report.php")
check("GET /report.php 跳转到静态说明与表单页",
      r.status in (301, 302) and "report.html" in r.header("Location"), f"{r.status} loc={r.header('Location')}")

# --- anonymous api.php works end-to-end on the Go stack ---
target = f"https://example.com/v129-{SUFFIX}"
r = request("POST", "/api.php", form={"url": target})
j = r.json if isinstance(r.json, dict) else {}
uid = j.get("code") if isinstance(j.get("code"), str) else ""
check("POST /api.php 匿名建链成功并返回 claim_token（Go 单栈）",
      r.status == 200 and j.get("result") == 1 and bool(uid) and len(j.get("claim_token") or "") == 48
      and r.header("X-Powered-By") == "",
      f"{r.status} {r.text()[:200]}")
if uid:
    rp = request("GET", f"/do.php?uid={uid}")
    rg = request("GET", f"/{uid}")
    check("Go 单栈建链后 do.php 与根路径双路径 302 一致",
          rp.status == 302 and rg.status == 302 and rp.header("Location") == target and rg.header("Location") == target,
          f"do={rp.status} {rp.header('Location')} root={rg.status} {rg.header('Location')}")
    if admin_token:
        rr = request("GET", "/admin/api/short-urls?keyword=" + urllib.parse.quote(uid),
                     headers={"Authorization": "Bearer " + admin_token})
        rows = ((rr.json or {}).get("data") or {}).get("list") or []
        row = next((x for x in rows if x.get("uid") == uid), None)
        if row and row.get("id"):
            request("DELETE", f"/admin/api/short-urls/{row['id']}",
                    headers={"Authorization": "Bearer " + admin_token})

print("")
print("== Result: %d passed, %d failed ==" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
