#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""PHP 前台入口 HTTP 级集成测试（member.php / api.php / batch.php / do.php）.

在真实 nginx + PHP-FPM + Go + MySQL 栈（deploy/e2e.sh）上经 HTTP 验证：

  member.php   会话 Cookie 属性（HttpOnly / SameSite=Lax / 仅 HTTPS 时 Secure）、
               方法限制与 OPTIONS、CSRF 缺失/错误、注册校验与自动登录、
               注销后旧令牌失效、改密/改邮箱后的会话吊销与重新登录、
               批量生成前的邮箱验证门槛、账号注销对名下短链的联动停用。
  api.php      匿名游客建链一次性返回 claim_token（仅首次创建；重复提交、
               txt 输出、已登录会员建链均不泄露）、会员会话 CSRF、
               自定义短码格式与冲突、非法 URL / 有效期校验、响应头与请求 ID。
  batch.php    方法/登录/邮箱验证/CSRF 门槛、逐条结果（成功/失败/同会员去重）、
               超限结构化报错、批量密码保护短链。
  do.php       正常 302 与跳转头、畸形短码 404、禁用/删除与 Go 路径一致停止、
               过期 410、密码页与错误密码、解锁 Cookie 的 Secure 判定与
               Go 路径互通、错误密码 IP+短码限流 429、点击计数。
  数据面        claim_token 仅以 SHA-256 落库且不出现于管理/会员列表；
               密码仅以哈希落库。

依赖 DB 的断言通过 DWZ_E2E_* 环境变量调用 compose 栈内 MySQL；未提供时记为
SKIP（deploy/e2e.sh 默认提供，因此 CI 上应全部执行）。

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... \
  DWZ_E2E_PROJECT=... DWZ_E2E_COMPOSE_FILE=... DWZ_E2E_ENV_FILE=... \
  python3 tests/integration/php_entry_test.py
"""
import hashlib
import http.cookiejar
from datetime import datetime, timedelta, timezone
import json
import os
import random
import string
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import re
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:]
# v1.13 起默认过滤机器人访问：集成测试请求未显式指定 UA 时统一带浏览器 UA，
# 使 do.php 点击计数与访问上限断言与真实访客一致。
BROWSER_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
              "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
PASS = 0
FAIL = 0
SKIP = 0

E2E_PROJECT = os.environ.get("DWZ_E2E_PROJECT", "")
E2E_COMPOSE_FILE = os.environ.get("DWZ_E2E_COMPOSE_FILE", "")
E2E_ENV_FILE = os.environ.get("DWZ_E2E_ENV_FILE", "")


class Resp:
    def __init__(self, status, headers, body, set_cookies):
        self.status = status
        self.headers = headers
        self.body = body
        self.set_cookies = set_cookies
        try:
            self.json = json.loads(body.decode("utf-8", "replace")) if body else None
        except Exception:
            self.json = None

    def text(self):
        return self.body.decode("utf-8", "replace")

    def h(self, name):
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


def opener(jar=None):
    handlers = [NoRedirect()]
    if jar is not None:
        handlers.append(urllib.request.HTTPCookieProcessor(jar))
    return urllib.request.build_opener(*handlers)


def req(method, path, json_body=None, form=None, token=None, extra=None, op=None, jar=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    headers = dict(extra or {})
    headers.setdefault("User-Agent", BROWSER_UA)
    if json_body is not None:
        data = json.dumps(json_body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    elif form is not None:
        data = urllib.parse.urlencode(form).encode("utf-8")
        headers["Content-Type"] = "application/x-www-form-urlencoded"
    if token:
        headers["Authorization"] = "Bearer " + token
    request = urllib.request.Request(url, data=data, headers=headers, method=method)
    o = op or opener(jar)
    try:
        with o.open(request, timeout=25) as r:
            body = r.read()
            raw_items = r.headers.items()
            set_cookies = r.headers.get_all("Set-Cookie") if hasattr(r.headers, "get_all") else [
                v for k, v in raw_items if k.lower() == "set-cookie"
            ]
            return Resp(r.status, dict(raw_items), body, list(set_cookies or []))
    except urllib.error.HTTPError as e:
        try:
            body = e.read()
        except Exception:
            body = b""
        raw_items = e.headers.items()
        set_cookies = e.headers.get_all("Set-Cookie") if hasattr(e.headers, "get_all") else [
            v for k, v in raw_items if k.lower() == "set-cookie"
        ]
        return Resp(e.code, dict(raw_items), body, list(set_cookies or []))
    except Exception as e:
        return Resp(0, {}, str(e).encode("utf-8"), [])


def check(name, cond, detail=""):
    global PASS, FAIL
    if cond:
        PASS += 1
        print("  PASS  " + name)
    else:
        FAIL += 1
        print("  FAIL  " + name + (" — " + str(detail)[:300] if detail else ""))


def skip(name, reason):
    global SKIP
    SKIP += 1
    print("  SKIP  " + name + " — " + reason)


def db_ready():
    return bool(E2E_PROJECT and E2E_COMPOSE_FILE and E2E_ENV_FILE and os.path.isfile(E2E_COMPOSE_FILE) and os.path.isfile(E2E_ENV_FILE))


def db_query(sql):
    """Run SQL in the e2e compose MySQL service; returns (stdout, error)."""
    cmd = [
        "docker", "compose", "-p", E2E_PROJECT, "-f", E2E_COMPOSE_FILE,
        "--env-file", E2E_ENV_FILE, "exec", "-T", "mysql", "sh", "-c",
        'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql --default-character-set=utf8mb4 -uroot "$MYSQL_DATABASE" -N -B -e "$1"', "_", sql,
    ]
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
    except Exception as e:
        return "", str(e)
    if p.returncode != 0:
        return "", (p.stderr or p.stdout).strip()
    return p.stdout.strip(), ""


def fresh_csrf(jar):
    r = req("GET", "/member.php", jar=jar)
    data = (r.json or {}).get("data") or {}
    return r, data.get("csrf") or ""


def login_admin():
    r = req("POST", "/admin/api/auth/login", json_body={"username": "admin", "password": ADMIN_PASS})
    tok = ((r.json or {}).get("data") or {}).get("access_token") or ""
    return r, tok


def member_post(jar, csrf, form):
    body = dict(form or {})
    if csrf is not None:
        body["csrf"] = csrf
    return req("POST", "/member.php", form=body, jar=jar)


def cookie_value(r, name):
    """Extract the value of Set-Cookie `name` from a response ('' if absent)."""
    c = r.cookie_header(name)
    if not c:
        return ""
    return c.split("=", 1)[1].split(";", 1)[0]


def cookie_cleared(r, name):
    """True when the response expires `name` (Set-Cookie empty/deleted + past expiry)."""
    c = r.cookie_header(name).lower()
    return bool(c) and ("expires=" in c or "max-age=0" in c)


def admin_short_url(admin_token, uid):
    r = req("GET", "/admin/api/short-urls?keyword=" + urllib.parse.quote(uid) + "&per_page=50", token=admin_token)
    rows = ((r.json or {}).get("data") or {}).get("list") or []
    for row in rows:
        if row.get("uid") == uid:
            return row
    return None


def rand_code(n=8):
    alphabet = string.ascii_lowercase + "012345"
    return "".join(random.choice(alphabet) for _ in range(n))


print("== PHP entry integration tests: %s ==" % BASE)

# ---------------------------------------------------------------------------
# 1. 管理端登录 + 基础响应头 / 请求 ID / 会话 Cookie 属性
# ---------------------------------------------------------------------------
r, admin_token = login_admin()
check("管理员登录", r.status == 200 and bool(admin_token), f"{r.status} {r.text()[:160]}")

r = req("GET", "/member.php", extra={"X-Request-ID": "php-entry-test-0001"})
data = (r.json or {}).get("data") or {}
check("member.php 默认 GET 返回 JSON 会话包", r.status == 200 and (r.json or {}).get("code") == 1 and (r.json or {}).get("result") == 1 and data.get("member") is None and "token" not in data and bool(data.get("csrf")),
      f"{r.status} {r.text()[:200]}")
check("未登录默认 GET 不写会员令牌 Cookie", cookie_value(r, "dwz_member_token") in ("", "deleted") and cookie_cleared(r, "dwz_member_token"),
      r.cookie_header("dwz_member_token")[:160])
check("member.php 响应 Content-Type / 禁止缓存", "application/json" in r.h("Content-Type").lower() and "no-store" in r.h("Cache-Control") and "private" in r.h("Cache-Control") and r.h("Pragma") == "no-cache",
      f"ct={r.h('Content-Type')} cc={r.h('Cache-Control')} pragma={r.h('Pragma')}")
# nginx 用 $request_id 作为权威请求编号：覆盖客户端自带值（防伪造/保证与日志一致），
# 响应头必须是 32 位十六进制，且不是调用方传入的值。
rid_hdr = r.h("X-Request-ID")
check("PHP 响应请求编号为 nginx 生成的 32 位十六进制", len(rid_hdr) == 32 and all(c in "0123456789abcdef" for c in rid_hdr) and rid_hdr != "php-entry-test-0001", rid_hdr)
check("PHP 响应带基础安全头", r.h("X-Content-Type-Options") == "nosniff" and r.h("X-Frame-Options") == "SAMEORIGIN" and "default-src 'self'" in r.h("Content-Security-Policy"),
      f"xcto={r.h('X-Content-Type-Options')} xfo={r.h('X-Frame-Options')}")

session_cookie = r.cookie_header("dwz_member")
cl = session_cookie.lower()
check("会话 Cookie 为 HttpOnly + SameSite=Lax，明文 HTTP 下不带 Secure", bool(session_cookie) and "httponly" in cl and "samesite=lax" in cl and "secure" not in cl and "path=/" in cl,
      session_cookie[:200])

r_bad = req("GET", "/member.php", extra={"X-Request-ID": "bad"})
rid = r_bad.h("X-Request-ID")
check("非法 X-Request-ID 被 nginx 请求编号覆盖为 32 位十六进制", rid != "bad" and len(rid) == 32 and all(c in "0123456789abcdef" for c in rid), rid)

r_https = req("GET", "/member.php", extra={"X-Forwarded-Proto": "https"})
https_cookie = r_https.cookie_header("dwz_member").lower()
check("X-Forwarded-Proto: https 时会话 Cookie 带 Secure", bool(https_cookie) and "secure" in https_cookie and "httponly" in https_cookie and "samesite=lax" in https_cookie,
      https_cookie[:200])

# ---------------------------------------------------------------------------
# 2. 方法限制 / OPTIONS / 只读 action 门控
# ---------------------------------------------------------------------------
for path, allow_expected in [("/api.php", "POST"), ("/batch.php", "POST")]:
    r = req("GET", path)
    j = r.json if isinstance(r.json, dict) else {}
    check(f"GET {path} -> 405 JSON 且带 Allow: {allow_expected}", r.status == 405 and allow_expected in r.h("Allow") and j.get("result") == 10010,
          f"{r.status} allow={r.h('Allow')} {r.text()[:120]}")

r = req("OPTIONS", "/member.php")
check("OPTIONS /member.php -> 204 + Allow", r.status == 204 and "GET" in r.h("Allow") and "POST" in r.h("Allow"), f"{r.status} {r.h('Allow')}")

r = req("GET", "/member.php?action=register")
check("GET /member.php?action=register 写操作被拒 405", r.status == 405 and (r.json or {}).get("result") == 10010, f"{r.status} {r.text()[:120]}")

r = req("GET", "/member.php?action=my_links")
check("GET /member.php?action=my_links 未登录 401", r.status == 401 and (r.json or {}).get("result") == 10015, f"{r.status} {r.text()[:120]}")

# ---------------------------------------------------------------------------
# 3. 注册校验、CSRF 与会话
# ---------------------------------------------------------------------------
jar_member = http.cookiejar.CookieJar()
_, csrf = fresh_csrf(jar_member)
r = req("POST", "/member.php", form={"action": "register", "agree": "1", "username": "nocsrf" + SUFFIX, "email": "nocsrf" + SUFFIX + "@example.com", "password": "Passw0rd!123"}, jar=jar_member)
check("POST member.php 注册缺 CSRF -> 403", r.status == 403 and (r.json or {}).get("result") == 10020, f"{r.status} {r.text()[:120]}")

_, csrf = fresh_csrf(jar_member)
r = member_post(jar_member, csrf, {"action": "register", "username": "noagree" + SUFFIX, "email": "noagree" + SUFFIX + "@example.com", "password": "Passw0rd!123"})
check("注册未勾选同意协议 -> 400", r.status == 400 and (r.json or {}).get("result") == 10021, f"{r.status} {r.text()[:120]}")

r = member_post(jar_member, csrf, {"action": "register", "agree": "1", "username": "weak" + SUFFIX, "email": "weak" + SUFFIX + "@example.com", "password": "weakpassword"})
check("注册弱密码（缺数字）-> 400", r.status == 400 and (r.json or {}).get("result") == 10016, f"{r.status} {r.text()[:120]}")

username = ("php" + SUFFIX)[:24]
email = username + "@example.com"
password1 = "Passw0rd!123"
r = member_post(jar_member, csrf, {"action": "register", "agree": "1", "username": username, "email": email, "password": password1})
reg_data = (r.json or {}).get("data") or {}
member = reg_data.get("member") or {}
member_id = member.get("id") or 0
reg_cookie = r.cookie_header("dwz_member_token")
reg_jwt = cookie_value(r, "dwz_member_token")
check("注册成功并自动登录（JWT 仅写入 Cookie，JSON 不返回 token）", r.status == 200 and (r.json or {}).get("code") == 1 and member_id > 0 and member.get("username") == username and "token" not in reg_data and reg_jwt.count(".") == 2 and member.get("email_verified") == 0,
      f"{r.status} {r.text()[:200]}")
check("注册响应下发 HttpOnly + SameSite=Lax + Path=/ 的会员令牌 Cookie（明文 HTTP 不带 Secure）", bool(reg_cookie) and "httponly" in reg_cookie.lower() and "samesite=lax" in reg_cookie.lower() and "path=/" in reg_cookie.lower() and "secure" not in reg_cookie.lower(),
      reg_cookie[:160])

# duplicate registration must use a unified message (no username/email enumeration)
_, csrf_dup = fresh_csrf(jar_member)
r = member_post(jar_member, csrf_dup, {"action": "register", "agree": "1", "username": username, "email": "other" + SUFFIX + "@example.com", "password": password1})
check("重复用户名注册 -> 400 统一占用提示", r.status == 400 and (r.json or {}).get("result") == 10017 and "注册信息已被占用" in r.text(), f"{r.status} {r.text()[:140]}")

# default GET with session: member visible + token cookie issued; JSON carries no token
r, csrf = fresh_csrf(jar_member)
data = (r.json or {}).get("data") or {}
token_cookie = r.cookie_header("dwz_member_token")
member_jwt = cookie_value(r, "dwz_member_token")
check("已登录会话 GET member.php 返回当前会员且响应不含 token 字段", r.status == 200 and (data.get("member") or {}).get("username") == username and "token" not in data,
      f"{r.status} {r.text()[:160]}")
check("默认 GET 写入 HttpOnly 会员令牌 Cookie（JWT；明文下无 Secure）", bool(token_cookie) and member_jwt.count(".") == 2 and "httponly" in token_cookie.lower() and "samesite=lax" in token_cookie.lower() and "path=/" in token_cookie.lower() and "secure" not in token_cookie.lower(),
      token_cookie[:160])

# PHP-issued member JWT is accepted by the Go member API (cookie for browsers, Bearer for API clients)
r = req("GET", "/member/api/me", token=member_jwt)
check("API 客户端可用 Authorization: Bearer 访问 Go /member/api/me", r.status == 200 and ((r.json or {}).get("data") or {}).get("username") == username,
      f"{r.status} {r.text()[:160]}")
r = req("GET", "/member/api/me", jar=jar_member)
check("Go /member/api/me 通过 dwz_member_token Cookie 鉴权", r.status == 200 and ((r.json or {}).get("data") or {}).get("username") == username,
      f"{r.status} {r.text()[:160]}")

# ---------------------------------------------------------------------------
# 4. 退出登录 / 错误密码 / 正确登录
# ---------------------------------------------------------------------------
r = member_post(jar_member, csrf, {"action": "logout"})
logout_cookie = r.cookie_header("dwz_member_token").lower()
check("注销登录成功", r.status == 200 and (r.json or {}).get("code") == 1, f"{r.status} {r.text()[:120]}")
check("注销登录清除会员令牌 Cookie（HttpOnly + SameSite=Lax）", cookie_cleared(r, "dwz_member_token") and "httponly" in logout_cookie and "samesite=lax" in logout_cookie,
      logout_cookie[:200])
r = req("GET", "/member/api/me", token=member_jwt)
check("退出登录后旧会员令牌立即失效（401）", r.status == 401, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar_member)
check("退出登录后浏览器 Cookie 不再可用（401）", r.status == 401, f"{r.status} {r.text()[:120]}")

jar_login = http.cookiejar.CookieJar()
_, csrf_login = fresh_csrf(jar_login)
r = member_post(jar_login, csrf_login, {"action": "login", "username": username, "password": "WrongPass9"})
check("错误密码登录 -> 401", r.status == 401 and (r.json or {}).get("result") == 10018, f"{r.status} {r.text()[:120]}")
r = member_post(jar_login, csrf_login, {"action": "login", "username": username, "password": password1})
login_data = (r.json or {}).get("data") or {}
login_cookie = r.cookie_header("dwz_member_token").lower()
member_jwt = cookie_value(r, "dwz_member_token")
check("正确密码登录成功并签发新令牌（仅 HttpOnly SameSite=Lax Cookie）", r.status == 200 and (r.json or {}).get("code") == 1 and "token" not in login_data and member_jwt.count(".") == 2 and "httponly" in login_cookie and "samesite=lax" in login_cookie,
      f"{r.status} {r.text()[:160]}")

# ---------------------------------------------------------------------------
# 5. 修改密码：校验、会话吊销与重新登录
# ---------------------------------------------------------------------------
jar_login = http.cookiejar.CookieJar()  # 清掉旧会话 cookie，重新以新会话登录
_, csrf = fresh_csrf(jar_login)
r = member_post(jar_login, csrf, {"action": "login", "username": username, "password": password1})
member_jwt = cookie_value(r, "dwz_member_token")

r = member_post(jar_login, csrf, {"action": "change_password", "current_password": "WrongPass9", "new_password": "NewPassw0rd!456"})
check("改密时当前密码错误 -> 422", r.status == 422 and (r.json or {}).get("result") == 10022, f"{r.status} {r.text()[:120]}")
r = member_post(jar_login, csrf, {"action": "change_password", "current_password": password1, "new_password": "short"})
check("改密时新密码强度不足 -> 422", r.status == 422 and (r.json or {}).get("result") == 10021, f"{r.status} {r.text()[:120]}")

password2 = "NewPassw0rd!456"
r = member_post(jar_login, csrf, {"action": "change_password", "current_password": password1, "new_password": password2})
pw_logout_cookie = r.cookie_header("dwz_member_token").lower()
check("修改密码成功并要求重新登录", r.status == 200 and (r.json or {}).get("code") == 1 and ((r.json or {}).get("data") or {}).get("must_login") is True,
      f"{r.status} {r.text()[:160]}")
check("修改密码成功后清除会员令牌 Cookie", cookie_cleared(r, "dwz_member_token") and "httponly" in pw_logout_cookie,
      pw_logout_cookie[:200])
r = req("GET", "/member/api/me", token=member_jwt)
check("改密后旧会员令牌立即失效（401）", r.status == 401, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar_login)
check("改密后浏览器 Cookie 会话失效（401）", r.status == 401, f"{r.status} {r.text()[:120]}")

jar_pw = http.cookiejar.CookieJar()
_, csrf = fresh_csrf(jar_pw)
r = member_post(jar_pw, csrf, {"action": "login", "username": username, "password": password1})
check("改密后旧密码无法登录 -> 401", r.status == 401 and (r.json or {}).get("result") == 10018, f"{r.status} {r.text()[:120]}")
r = member_post(jar_pw, csrf, {"action": "login", "username": username, "password": password2})
member_jwt = cookie_value(r, "dwz_member_token")
check("改密后新密码登录成功", r.status == 200 and member_jwt.count(".") == 2, f"{r.status} {r.text()[:140]}")

# ---------------------------------------------------------------------------
# 6. 修改邮箱：校验、未验证归零与重新登录
# ---------------------------------------------------------------------------
_, csrf = fresh_csrf(jar_pw)
r = member_post(jar_pw, csrf, {"action": "change_email", "password": "WrongPass9", "email": "x" + SUFFIX + "@example.com"})
check("改邮箱时密码错误 -> 422", r.status == 422 and (r.json or {}).get("result") == 10022, f"{r.status} {r.text()[:120]}")
r = member_post(jar_pw, csrf, {"action": "change_email", "password": password2, "email": "not-an-email"})
check("改邮箱格式非法 -> 422", r.status == 422 and (r.json or {}).get("result") == 10023, f"{r.status} {r.text()[:120]}")
new_email = username + ".new@example.com"
r = member_post(jar_pw, csrf, {"action": "change_email", "password": password2, "email": new_email})
check("修改邮箱成功并要求重新登录", r.status == 200 and ((r.json or {}).get("data") or {}).get("must_login") is True, f"{r.status} {r.text()[:160]}")
r = req("GET", "/member/api/me", token=member_jwt)
check("改邮箱后旧会员令牌立即失效（401）", r.status == 401, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar_pw)
check("改邮箱后浏览器 Cookie 会话失效（401）", r.status == 401, f"{r.status} {r.text()[:120]}")

jar_email = http.cookiejar.CookieJar()
_, csrf = fresh_csrf(jar_email)
r = member_post(jar_email, csrf, {"action": "login", "username": username, "password": password2})
email_login_data = (r.json or {}).get("data") or {}
member_jwt = cookie_value(r, "dwz_member_token")
check("改邮箱后用新凭证登录成功", r.status == 200 and member_jwt.count(".") == 2 and "token" not in email_login_data, f"{r.status} {r.text()[:140]}")
r, csrf = fresh_csrf(jar_email)
me = ((r.json or {}).get("data") or {}).get("member") or {}
check("改邮箱后邮箱已更新且验证状态归零", me.get("email") == new_email and me.get("email_verified") == 0, json.dumps(me, ensure_ascii=False)[:200])

# ---------------------------------------------------------------------------
# 7. 会员会话经 PHP api.php 建链（会话 CSRF 与归属）
# ---------------------------------------------------------------------------
owned_target = f"https://example.com/php-own-{SUFFIX}"
r = req("POST", "/api.php", form={"url": owned_target}, jar=jar_email)
check("会员会话经 api.php 建链缺 CSRF -> 403", r.status == 403 and (r.json or {}).get("result") == 10020, f"{r.status} {r.text()[:120]}")
r = req("POST", "/api.php", form={"url": owned_target, "csrf": csrf}, jar=jar_email)
owned_uid = (r.json or {}).get("code") if isinstance((r.json or {}).get("code"), str) else ""
check("会员会话经 api.php 建链成功且不返回 claim_token", r.status == 200 and (r.json or {}).get("result") == 1 and bool(owned_uid) and "claim_token" not in r.text(),
      f"{r.status} {r.text()[:200]}")
if owned_uid:
    r = req("GET", f"/{owned_uid}")
    check("会员 PHP 建链 Go 跳转 302", r.status == 302 and r.h("Location") == owned_target, f"{r.status} {r.h('Location')}")
    r = req("GET", f"/do.php?uid={owned_uid}")
    check("会员 PHP 建链 do.php 跳转 302", r.status == 302 and r.h("Location") == owned_target, f"{r.status} {r.h('Location')}")
    r = req("GET", "/member.php?action=my_links", jar=jar_email)
    my_list = ((r.json or {}).get("data") or {}).get("list") or []
    check("my_links 列出当前会员的 PHP 建链", r.status == 200 and any(x.get("uid") == owned_uid for x in my_list), f"{r.status} {r.text()[:200]}")
    if admin_token:
        row = admin_short_url(admin_token, owned_uid)
        check("管理端可见该短链归属正确会员", row is not None and row.get("member_id") == member_id, json.dumps(row or {}, ensure_ascii=False)[:200])

# ---------------------------------------------------------------------------
# 8. 匿名 api.php：认领令牌只随首次创建返回、各类校验
# ---------------------------------------------------------------------------
guest_target = f"https://example.com/php-guest-{SUFFIX}"
r = req("POST", "/api.php", form={"url": guest_target})
gj = r.json if isinstance(r.json, dict) else {}
guest_uid = gj.get("code") if isinstance(gj.get("code"), str) else ""
guest_token = gj.get("claim_token") if isinstance(gj.get("claim_token"), str) else ""
check("匿名 api.php 创建返回一次性 claim_token", r.status == 200 and gj.get("result") == 1 and bool(guest_uid) and len(guest_token) == 48 and all(c in "0123456789abcdef" for c in guest_token) and gj.get("state") == "created",
      f"{r.status} {r.text()[:220]}")

r = req("POST", "/api.php", form={"url": guest_target})
gj2 = r.json if isinstance(r.json, dict) else {}
check("重复提交同一 URL 返回 existing 且不再返回 claim_token", r.status == 200 and gj2.get("result") == 1 and gj2.get("state") == "existence" and gj2.get("code") == guest_uid and "claim_token" not in gj2 and guest_token not in r.text(),
      f"{r.status} {r.text()[:220]}")

if admin_token and guest_uid:
    r = req("GET", "/admin/api/short-urls?keyword=" + urllib.parse.quote(guest_uid), token=admin_token)
    check("管理端列表不泄露 claim_token 及其哈希", r.status == 200 and guest_uid in r.text() and guest_token not in r.text() and "claim_token" not in r.text(),
          f"{r.status} {r.text()[:220]}")

if db_ready() and guest_uid and guest_token:
    out, err = db_query(f"SELECT claim_token_hash FROM short_urls WHERE uid='{guest_uid}'")
    want = hashlib.sha256(guest_token.encode()).hexdigest()
    check("claim_token 仅以 SHA-256 哈希落库且与明文不同", out == want and out != guest_token, f"out={out[:80]} want={want[:80]} err={err[:120]}")
else:
    skip("claim_token 仅以 SHA-256 哈希落库", "未提供 DWZ_E2E_* compose/DB 环境")

# txt 格式输出：只回短链本身，不携带任何令牌
txt_target = f"https://example.com/php-txt-{SUFFIX}"
r = req("POST", "/api.php", form={"url": txt_target, "format": "txt"})
txt_body = r.text().strip()
txt_uid = txt_body.rstrip("/").split("/")[-1] if txt_body else ""
check("format=txt 仅返回短链文本且不含令牌", r.status == 200 and txt_body.startswith("http") and bool(txt_uid) and "claim_token" not in txt_body and "\n" not in txt_body and guest_token not in txt_body,
      f"{r.status} {txt_body[:160]}")
if txt_uid:
    r = req("GET", f"/do.php?uid={txt_uid}")
    check("txt 格式创建的短链 do.php 可跳转", r.status == 302 and r.h("Location") == txt_target, f"{r.status} {r.h('Location')}")

# 自定义短码：合法、冲突
custom_code = rand_code(8)
custom_target = f"https://example.com/php-custom-{SUFFIX}"
r = req("POST", "/api.php", form={"url": custom_target, "custom": custom_code})
cj = r.json if isinstance(r.json, dict) else {}
check("合法自定义短码创建成功", r.status == 200 and cj.get("result") == 1 and cj.get("code") == custom_code and r.text().find(custom_code) >= 0,
      f"{r.status} {r.text()[:200]}")

r = req("POST", "/api.php", form={"url": f"https://example.com/php-custom2-{SUFFIX}", "custom": custom_code})
check("自定义短码冲突 -> 409", r.status == 409 and (r.json or {}).get("result") == 10007, f"{r.status} {r.text()[:140]}")

r = req("POST", "/api.php", form={"url": "javascript:alert(1)"})
check("非法协议链接被拒 -> 400", r.status == 400 and (r.json or {}).get("result") in (10002, 10004), f"{r.status} {r.text()[:140]}")
r = req("POST", "/api.php", form={"url": ""})
check("空链接被拒 -> 400", r.status == 400 and (r.json or {}).get("result") == 10001, f"{r.status} {r.text()[:140]}")
r = req("POST", "/api.php", form={"url": f"https://example.com/php-exp-invalid-{SUFFIX}", "expire": "3"})
check("不支持的有效期被拒 -> 422", r.status == 422 and (r.json or {}).get("result") == 10008, f"{r.status} {r.text()[:140]}")

# ---------------------------------------------------------------------------
# 9. 密码保护短链（do.php / Go 双路径 + Cookie Secure + 限流）
# ---------------------------------------------------------------------------
pw1_target = f"https://example.com/php-pw1-{SUFFIX}"
r = req("POST", "/api.php", form={"url": pw1_target, "password": "Pw1234!", "expire": "7"})
pwj = r.json if isinstance(r.json, dict) else {}
pw1_uid = pwj.get("code") if isinstance(pwj.get("code"), str) else ""
check("创建带密码与有效期的短链", r.status == 200 and pwj.get("result") == 1 and bool(pw1_uid), f"{r.status} {r.text()[:180]}")
if admin_token and pw1_uid:
    row = admin_short_url(admin_token, pw1_uid)
    check("有效期已落库（expire_at 非空）", row is not None and bool(row.get("expire_at")), json.dumps(row or {}, ensure_ascii=False)[:200])
if db_ready() and pw1_uid:
    out, err = db_query(f"SELECT password_hash FROM short_urls WHERE uid='{pw1_uid}'")
    check("访问密码仅以哈希落库（非明文）", out.startswith("$2") and out != "Pw1234!" and len(out) > 30, f"out={out[:60]} err={err[:120]}")
else:
    skip("访问密码仅以哈希落库", "未提供 DWZ_E2E_* compose/DB 环境")

if pw1_uid:
    r = req("GET", f"/do.php?uid={pw1_uid}")
    check("PHP 密码页：明文 GET 返回 200 解锁页", r.status == 200 and "text/html" in r.h("Content-Type").lower() and "此链接受密码保护" in r.text(), f"{r.status} {r.text()[:120]}")
    r = req("GET", f"/{pw1_uid}")
    check("Go 密码页：未解锁返回 200 解锁页（非 302）", r.status == 200 and ("password" in r.text().lower() or "密码" in r.text()), f"{r.status} {r.text()[:120]}")

    r = req("POST", f"/do.php?uid={pw1_uid}", form={"password": "WrongPw"})
    check("PHP 密码错误返回 200 密码页含错误提示", r.status == 200 and "密码错误" in r.text(), f"{r.status} {r.text()[:120]}")

    # 解锁成功的 Set-Cookie 属性：https 头下必须带 Secure
    jar_https_pw = http.cookiejar.CookieJar()
    r = req("POST", f"/do.php?uid={pw1_uid}", form={"password": "Pw1234!"}, jar=jar_https_pw, extra={"X-Forwarded-Proto": "https"})
    unlock_cookie = r.cookie_header("dwz_plink_" + pw1_uid)
    ul = unlock_cookie.lower()
    check("PHP 密码解锁成功 302 且回跳自身路径", r.status == 302 and r.h("Location").rstrip("/").endswith("/" + pw1_uid), f"{r.status} {r.h('Location')}")
    check("X-Forwarded-Proto: https 时解锁 Cookie 带 Secure/HttpOnly/SameSite=Lax", bool(unlock_cookie) and "secure" in ul and "httponly" in ul and "samesite=lax" in ul and "path=/" in ul,
          unlock_cookie[:160])
    check("解锁 Cookie 值由过期时间与 HMAC 签名组成", "." in unlock_cookie.split("=", 1)[-1].split(";", 1)[0], unlock_cookie[:120])

# 明文 http 下解锁 Cookie 不带 Secure，且 PHP/Go 双路径都认可该解锁
if pw1_uid:
    pw2_target = f"https://example.com/php-pw2-{SUFFIX}"
    r = req("POST", "/api.php", form={"url": pw2_target, "password": "Pw1234!"})
    pw2j = r.json if isinstance(r.json, dict) else {}
    pw2_uid = pw2j.get("code") if isinstance(pw2j.get("code"), str) else ""
    if pw2_uid:
        jar_pw = http.cookiejar.CookieJar()
        r = req("POST", f"/do.php?uid={pw2_uid}", form={"password": "Pw1234!"}, jar=jar_pw)
        plain_unlock = r.cookie_header("dwz_plink_" + pw2_uid).lower()
        check("明文 http 下解锁 Cookie 不带 Secure", r.status == 302 and bool(plain_unlock) and "secure" not in plain_unlock, plain_unlock[:160])
        r = req("GET", f"/do.php?uid={pw2_uid}", jar=jar_pw)
        check("已解锁后 PHP do.php 正常 302", r.status == 302 and r.h("Location") == pw2_target, f"{r.status} {r.h('Location')}")
        r = req("GET", f"/{pw2_uid}", jar=jar_pw)
        check("PHP 解锁 Cookie 在 Go 跳转路径同样生效（双路径互通）", r.status == 302 and r.h("Location") == pw2_target, f"{r.status} {r.h('Location')}")

# 错误密码限流：同一 IP+短码 5 次后第 6 次 429
pw3_target = f"https://example.com/php-pw3-{SUFFIX}"
r = req("POST", "/api.php", form={"url": pw3_target, "password": "Pw1234!"})
pw3j = r.json if isinstance(r.json, dict) else {}
pw3_uid = pw3j.get("code") if isinstance(pw3j.get("code"), str) else ""
if pw3_uid:
    codes = []
    for _ in range(6):
        rr = req("POST", f"/do.php?uid={pw3_uid}", form={"password": "bad"})
        codes.append(rr.status)
    r6 = req("POST", f"/do.php?uid={pw3_uid}", form={"password": "bad"})
    check("错误密码 5 次后触发 429 限流并提示稍后再试", codes[:5] == [200] * 5 and r6.status == 429 and "尝试次数过多" in r6.text() and r6.h("Retry-After") == "60",
          f"codes={codes} sixth={r6.status} ra={r6.h('Retry-After')}")

# ---------------------------------------------------------------------------
# 10. 禁用 / 恢复 / 软删除：PHP 与 Go 双路径行为一致
# ---------------------------------------------------------------------------
if custom_code:
    row = admin_short_url(admin_token, custom_code)
    link_id = (row or {}).get("id") or 0
    if link_id:
        r = req("PUT", f"/admin/api/short-urls/{link_id}", json_body={"status": 0}, token=admin_token)
        check("管理端禁用短链成功", r.status == 200, f"{r.status} {r.text()[:140]}")
        r_php = req("GET", f"/do.php?uid={custom_code}")
        r_go = req("GET", f"/{custom_code}")
        check("禁用后 PHP 与 Go 路径一致返回 410 并停止跳转", r_php.status == 410 and r_go.status == 410 and not r_php.h("Location") and not r_go.h("Location") and "这个短链已被停用" in r_php.text(),
              f"php={r_php.status} go={r_go.status} body={r_php.text()[:80]}")

        r = req("PUT", f"/admin/api/short-urls/{link_id}", json_body={"status": 1}, token=admin_token)
        check("管理端重新启用短链成功", r.status == 200, f"{r.status} {r.text()[:140]}")
        r_php = req("GET", f"/do.php?uid={custom_code}")
        r_go = req("GET", f"/{custom_code}")
        check("恢复后 PHP 与 Go 双路径重新跳转", r_php.status == 302 and r_go.status == 302 and r_php.h("Location") == custom_target and r_go.h("Location") == custom_target,
              f"php={r_php.status} {r_php.h('Location')} go={r_go.status} {r_go.h('Location')}")

        r = req("DELETE", f"/admin/api/short-urls/{link_id}", token=admin_token)
        check("管理端软删除短链成功", r.status == 200, f"{r.status} {r.text()[:140]}")
        r_php = req("GET", f"/do.php?uid={custom_code}")
        r_go = req("GET", f"/{custom_code}")
        check("软删除后 PHP 与 Go 路径一致返回 410 并停止跳转", r_php.status == 410 and r_go.status == 410 and not r_php.h("Location") and not r_go.h("Location") and "这个短链已被停用" in r_php.text(),
              f"php={r_php.status} go={r_go.status} body={r_php.text()[:80]}")

# do.php 畸形短码
for bad in ["", "abc", "../etc/passwd", "ABCDEF", "zzzzzzz", "abc12345"]:
    rr = req("GET", "/do.php?uid=" + urllib.parse.quote(bad))
    check(f"do.php 畸形短码 {bad!r} 返回 404 品牌错误页", rr.status == 404 and "text/html" in rr.h("Content-Type").lower() and "短链不存在" in rr.text(),
          f"{rr.status} {rr.text()[:80]}")

# 错误页请求编号：PHP 与 Go 两条路径都展示与响应头一致的 32 位编号
rid_php = req("GET", "/do.php?uid=abc12345")
m_php = re.search(r"请求编号：([0-9a-f]{32})", rid_php.text())
check("do.php 错误页展示请求编号且与 X-Request-ID 一致", rid_php.status == 404 and m_php is not None and m_php.group(1) == rid_php.h("X-Request-ID"),
      f"status={rid_php.status} hdr={rid_php.h('X-Request-ID')} body={rid_php.text()[-160:]}")
rid_go = req("GET", "/zzzzzy")
m_go = re.search(r"请求编号：([0-9a-f]{32})", rid_go.text())
check("Go 错误页展示请求编号且与 X-Request-ID 一致", rid_go.status == 404 and m_go is not None and m_go.group(1) == rid_go.h("X-Request-ID"),
      f"status={rid_go.status} hdr={rid_go.h('X-Request-ID')} body={rid_go.text()[-160:]}")

# 正常跳转头与点击计数
click_target = f"https://example.com/php-click-{SUFFIX}"
r = req("POST", "/api.php", form={"url": click_target})
click_uid = (r.json or {}).get("code") if isinstance((r.json or {}).get("code"), str) else ""
if click_uid:
    r = req("GET", f"/do.php?uid={click_uid}")
    check("do.php 302 响应头：no-referrer / noindex / no-store", r.status == 302 and r.h("Location") == click_target and r.h("Referrer-Policy") == "no-referrer" and "noindex" in r.h("X-Robots-Tag") and "no-store" in r.h("Cache-Control"),
          f"{r.status} {r.h('Referrer-Policy')} {r.h('X-Robots-Tag')} {r.h('Cache-Control')}")
    clicks = -1
    # v1.20：do.php 默认代理到 Go /r/:code，人类点击由 Go ClickQueue 批量落库
    # （约 2s 刷新一次）；本地 PHP 回落路径则是同步写入。轮询 6s 兼容两种模式。
    for _ in range(30):
        row = admin_short_url(admin_token, click_uid) if admin_token else None
        if row is not None:
            clicks = row.get("clicks", -1)
            if clicks >= 1:
                break
        time.sleep(0.2)
    check("do.php 跳转后点击计数 +1", clicks >= 1, f"clicks={clicks}")

# 过期短链双路径：通过 e2e compose 内 MySQL 把 expire_at 改到过去
exp_target = f"https://example.com/php-exp-{SUFFIX}"
r = req("POST", "/api.php", form={"url": exp_target, "expire": "7"})
exp_uid = (r.json or {}).get("code") if isinstance((r.json or {}).get("code"), str) else ""
if exp_uid and db_ready():
    out, err = db_query(
        f"UPDATE short_urls SET expire_at = DATE_SUB(NOW(), INTERVAL 1 DAY) WHERE uid='{exp_uid}';"
        f"UPDATE wjoy_log SET expire_at = DATE_SUB(NOW(), INTERVAL 1 DAY) WHERE uid='{exp_uid}';"
    )
    if err:
        check("将短链有效期改到过去（DB 准备）", False, err[:200])
    else:
        r_php = req("GET", f"/do.php?uid={exp_uid}")
        r_go = req("GET", f"/{exp_uid}")
        check("过期短链 PHP 与 Go 双路径一致返回 410", r_php.status == 410 and r_go.status == 410 and "已过期" in r_php.text(),
              f"php={r_php.status} go={r_go.status}")
        check("过期短链不再返回跳转目标", not r_php.h("Location") and not r_go.h("Location"), f"{r_php.h('Location')} {r_go.h('Location')}")
else:
    skip("过期短链双路径 410", "未提供 DWZ_E2E_* compose/DB 环境")

# ---------------------------------------------------------------------------
# 10b. report.php：举报闭环（校验、入库、去重、蜜罐、限流、管理端可见）
# ---------------------------------------------------------------------------
if guest_uid:
    report_payload = {
        "target": f"{BASE}/{guest_uid}",
        "reason": "诈骗钓鱼",
        "detail": "页面伪装成银行登录页，要求填写卡号",
        "contact": "reporter@example.com",
    }
    r = req("POST", "/report.php", form=report_payload, extra={"Origin": "https://evil.example", "Accept": "application/json"})
    check("举报：跨站 Origin 提交被拒 403", r.status == 403 and isinstance(r.json, dict) and r.json.get("result") == 10020, f"{r.status} {r.text()[:140]}")

    r = req("POST", "/report.php", form={"target": "not-a-short-link", "reason": "诈骗钓鱼"}, extra={"Accept": "application/json"})
    check("举报：非法短链格式 -> 400", r.status == 400 and isinstance(r.json, dict) and r.json.get("result") == 10002, f"{r.status} {r.text()[:140]}")

    r = req("POST", "/report.php", form={"target": "zzzzzz", "reason": "诈骗钓鱼"}, extra={"Accept": "application/json"})
    check("举报：不存在的短码 -> 404", r.status == 404 and isinstance(r.json, dict) and r.json.get("result") == 10026, f"{r.status} {r.text()[:140]}")

    r = req("POST", "/report.php", form={"target": f"{BASE}/{guest_uid}", "reason": "不存在的类型"}, extra={"Accept": "application/json"})
    check("举报：非法违规类型 -> 400", r.status == 400 and isinstance(r.json, dict) and r.json.get("result") == 10003, f"{r.status} {r.text()[:140]}")

    r = req("POST", "/report.php", form={"target": guest_uid, "reason": "诈骗钓鱼", "detail": "x" * 501}, extra={"Accept": "application/json"})
    check("举报：说明超长 -> 400", r.status == 400 and isinstance(r.json, dict) and r.json.get("result") == 10004, f"{r.status} {r.text()[:140]}")

    r = req("POST", "/report.php", form=report_payload, extra={"Accept": "application/json"})
    rj = r.json if isinstance(r.json, dict) else {}
    report_id = ((rj.get("data") or {}).get("id") or 0) if rj.get("code") == 1 else 0
    check("举报：合法提交成功并写入审核队列", r.status == 200 and rj.get("code") == 1 and rj.get("result") == 1 and report_id > 0 and (rj.get("data") or {}).get("duplicate") is False,
          f"{r.status} {r.text()[:200]}")

    if admin_token:
        r = req("GET", "/admin/api/violations?keyword=" + urllib.parse.quote(guest_uid), token=admin_token)
        rows = ((r.json or {}).get("data") or {}).get("list") or []
        row = next((x for x in rows if x.get("source") == "report" and x.get("uid") == guest_uid), None)
        check("举报：管理端违规审核列表可见来源/短码/详情/联系方式", r.status == 200 and row is not None and row.get("url") == guest_target and row.get("reason") == "诈骗钓鱼" and row.get("detail") == "页面伪装成银行登录页，要求填写卡号" and row.get("contact") == "reporter@example.com" and row.get("reviewed") == 0,
              f"{r.status} {json.dumps(row or {}, ensure_ascii=False)[:240]}")

    r = req("POST", "/report.php", form=report_payload, extra={"Accept": "application/json"})
    rj2 = r.json if isinstance(r.json, dict) else {}
    check("举报：同 IP 同短链 24 小时内重复提交去重", r.status == 200 and (rj2.get("data") or {}).get("duplicate") is True and (rj2.get("data") or {}).get("id") == report_id,
          f"{r.status} {r.text()[:180]}")

    r = req("POST", "/report.php", form=report_payload, extra={"Accept": "text/html"})
    check("举报：浏览器表单提交返回品牌化 HTML 成功页", r.status == 200 and "text/html" in r.h("Content-Type").lower() and "举报已提交" in r.text() and "返回首页" in r.text(),
          f"{r.status} {r.h('Content-Type')} {r.text()[:100]}")

    r = req("POST", "/report.php", form={**report_payload, "target": f"{BASE}/{pw1_uid}" if pw1_uid else guest_uid, "reason": "其他违法", "contact": "", "website": "http://spam.example"}, extra={"Accept": "application/json"})
    check("举报：蜜罐字段命中时假装成功但不入库", r.status == 200 and isinstance(r.json, dict) and r.json.get("code") == 1, f"{r.status} {r.text()[:140]}")

    if db_ready():
        out, err = db_query(f"SELECT COUNT(*) FROM violation_reviews WHERE source='report' AND uid='{guest_uid}'")
        check("举报：重复/蜜罐提交未产生重复队列记录（库内仅 1 条）", out == "1", f"out={out} err={err[:120]}")
        out, err = db_query(f"SELECT CONCAT_WS('|', source, uid, reason, detail, contact, url) FROM violation_reviews WHERE id={report_id}")
        check("举报：库内字段落库完整且记录来源 report", out == f"report|{guest_uid}|诈骗钓鱼|页面伪装成银行登录页，要求填写卡号|reporter@example.com|{guest_target}", f"out={out[:200]} err={err[:120]}")
    else:
        skip("举报：库内记录数/字段落库断言", "未提供 DWZ_E2E_* compose/DB 环境")

    # ---- P2-2 举报处理结果反馈：查询编号 + 举报人自查 ----
    ticket = ((rj.get("data") or {}).get("ticket") or "")
    check("举报：提交成功响应带 16 位查询编号", bool(re.match(r"^[A-Z2-7]{16}$", ticket)), f"ticket={ticket!r}")

    if ticket:
        r = req("GET", f"/report.php?ticket={ticket.lower()}&format=json")
        st = ((r.json or {}).get("data") or {}).get("status") or {}
        check("举报查询：凭查询编号可查（大小写不敏感，未处理态）",
              r.status == 200 and (r.json or {}).get("code") == 1 and st.get("ticket") == ticket and st.get("reviewed") is False and st.get("result") == "",
              f"{r.status} {r.text()[:200]}")
        # 对外响应绝不能带举报人隐私与内部备注
        body = r.text()
        check("举报查询：不返回举报人 IP / 联系方式 / 详细说明",
              "reporter@example.com" not in body and "203.0.113" not in body and "页面伪装成银行登录页" not in body,
              body[:200])

        r = req("GET", "/report.php?ticket=AAAAAAAAAAAAAAAA&format=json")
        check("举报查询：不存在的编号统一 404（不区分格式/查不到）",
              r.status == 404 and isinstance(r.json, dict) and r.json.get("result") == 10027, f"{r.status} {r.text()[:140]}")
        r = req("GET", "/report.php?ticket=not-a-ticket!!&format=json")
        check("举报查询：格式非法同样 404（避免编号枚举探针）",
              r.status == 404 and isinstance(r.json, dict) and r.json.get("result") == 10027, f"{r.status} {r.text()[:140]}")

        if admin_token and report_id:
            r = req("PUT", f"/admin/api/violations/{report_id}/feedback",
                    json_body={"result": "removed", "note": "已核实并停止该短链跳转", "notify": False},
                    token=admin_token)
            check("管理端：回填举报处理结果成功", r.status in (200, 201), f"{r.status} {r.text()[:200]}")

            r = req("GET", f"/report.php?ticket={ticket}&format=json")
            st = ((r.json or {}).get("data") or {}).get("status") or {}
            check("举报查询：处理后能查到处理结果与说明",
                  r.status == 200 and st.get("reviewed") is True and st.get("result") == "removed"
                  and st.get("result_label") == "已确认违规并处理" and st.get("note") == "已核实并停止该短链跳转",
                  f"{r.status} {r.text()[:220]}")
            body = r.text()
            check("举报查询：结果页仍不泄露举报人隐私",
                  "reporter@example.com" not in body and "203.0.113" not in body, body[:200])

            r = req("GET", "/admin/api/violations?keyword=" + urllib.parse.quote(guest_uid), token=admin_token)
            rows2 = ((r.json or {}).get("data") or {}).get("list") or []
            row2 = next((x for x in rows2 if x.get("id") == report_id), None)
            check("管理端：违规列表展示反馈状态",
                  row2 is not None and row2.get("feedback_result") == "removed" and row2.get("feedback_note") == "已核实并停止该短链跳转",
                  json.dumps(row2 or {}, ensure_ascii=False)[:220])

            # 非法参数被拒且不污染数据
            r = req("PUT", f"/admin/api/violations/{report_id}/feedback", json_body={"result": "deleted"}, token=admin_token)
            check("管理端：非法处理结果被拒 400/422", r.status in (400, 422), f"{r.status} {r.text()[:160]}")
            r = req("PUT", "/admin/api/violations/999999/feedback", json_body={"result": "removed"}, token=admin_token)
            check("管理端：不存在的记录回填 404", r.status == 404, f"{r.status} {r.text()[:160]}")
            r = req("PUT", f"/admin/api/violations/{report_id}/feedback", json_body={"result": "removed"})
            check("管理端：未授权回填被拒（401/403）", r.status in (401, 403), f"{r.status} {r.text()[:160]}")

            r = req("GET", "/admin/api/violations/notification-status", token=admin_token)
            check("管理端：通知通道可用性可查", r.status == 200 and isinstance((r.json or {}).get("data"), dict),
                  f"{r.status} {r.text()[:140]}")
        else:
            skip("举报反馈管理端断言", "缺少 admin_token 或 report_id")

        # HTML 分支：查询结果页可直接用浏览器打开
        r = req("GET", f"/report.php?ticket={ticket}")
        check("举报查询：HTML 分支返回结果页（含处理结论/说明或处理中）",
              r.status in (200, 404) and "text/html" in r.h("Content-Type").lower(), f"{r.status} {r.h('Content-Type')}")
    else:
        skip("举报查询断言", "提交未返回查询编号")

    # 限流：此前合法/非法/重复/蜜罐请求已消耗额度，补到 10 次后第 11 次必须 429。
    # 已消耗 9 次（非法格式、未知短码、非法类型、说明超长、合法、重复 JSON、HTML、蜜罐 = 8，
    # Origin 拒绝在限流之前不计入）；再发 2 次重复达到 10 次，下一次被拒。
    for _ in range(2):
        r = req("POST", "/report.php", form=report_payload, extra={"Accept": "application/json"})
        check("举报：限流额度内重复提交仍返回成功", r.status == 200, f"{r.status} {r.text()[:120]}")
    r = req("POST", "/report.php", form=report_payload, extra={"Accept": "application/json"})
    check("举报：超过 10 次/小时后返回 429 并带 Retry-After", r.status == 429 and isinstance(r.json, dict) and r.json.get("result") == 10005 and r.h("Retry-After") == "3600",
          f"{r.status} ra={r.h('Retry-After')} {r.text()[:140]}")

# ---------------------------------------------------------------------------
# 11. batch.php：门槛、逐条结果、去重、超限与密码保护
# ---------------------------------------------------------------------------
r = req("POST", "/batch.php", form={"urls": f"https://example.com/php-anon-batch-{SUFFIX}", "csrf": "x"})
check("匿名 POST batch.php -> 401", r.status == 401 and (r.json or {}).get("result") == 10015, f"{r.status} {r.text()[:120]}")

r, csrf = fresh_csrf(jar_email)
batch_max = (r.json or {}).get("data", {}).get("batch_max")
r = req("POST", "/batch.php", form={"urls": f"https://example.com/php-unverified-batch-{SUFFIX}", "csrf": csrf}, jar=jar_email)
check("未验证邮箱的会员使用批量生成被拒 403", r.status == 403 and (r.json or {}).get("result") == 10022, f"{r.status} {r.text()[:140]}")

r = req("PUT", f"/admin/api/members/{member_id}/verify-email", token=admin_token)
check("管理员手动验证会员邮箱成功", r.status == 200, f"{r.status} {r.text()[:140]}")

r = req("POST", "/batch.php", form={"urls": f"https://example.com/php-nocsrf-batch-{SUFFIX}"}, jar=jar_email)
check("已验证会员批量生成缺 CSRF -> 403", r.status == 403 and (r.json or {}).get("result") == 10020, f"{r.status} {r.text()[:120]}")

b1 = f"https://example.com/php-batch-a-{SUFFIX}"
b2 = f"https://example.com/php-batch-b-{SUFFIX}"
r = req("POST", "/batch.php", form={"urls": "\n".join([b1, b2, "not-a-url", b1]), "csrf": csrf}, jar=jar_email)
items = r.json if isinstance(r.json, list) else []
b1_code = items[0].get("code") if len(items) >= 1 and isinstance(items[0], dict) else None
b2_code = items[1].get("code") if len(items) >= 2 and isinstance(items[1], dict) else None
check("批量生成返回逐条结果（4 条）", r.status == 200 and len(items) == 4, f"{r.status} {r.text()[:220]}")
if len(items) == 4:
    check("批量逐条：合法项 1/2 成功并拿到短码", items[0].get("result") == 1 and bool(b1_code) and items[1].get("result") == 1 and bool(b2_code) and b1_code != b2_code,
          json.dumps(items[:2], ensure_ascii=False)[:220])
    check("批量逐条：非法 URL 单独失败但不影响其它条", items[2].get("result") != 1 and items[2].get("code") is None and "格式" in str(items[2].get("msg")),
          json.dumps(items[2], ensure_ascii=False)[:160])
    check("批量逐条：同一会员重复 URL 复用同一短码", items[3].get("result") == 1 and items[3].get("code") == b1_code, json.dumps(items[3], ensure_ascii=False)[:160])
    check("批量响应不包含 claim_token", "claim_token" not in r.text(), r.text()[:160])
    if b1_code and b2_code:
        r1 = req("GET", f"/do.php?uid={b1_code}")
        r2 = req("GET", f"/{b2_code}")
        check("批量生成的短链双路径跳转正确", r1.status == 302 and r1.h("Location") == b1 and r2.status == 302 and r2.h("Location") == b2,
              f"php={r1.status} {r1.h('Location')} go={r2.status} {r2.h('Location')}")

if isinstance(batch_max, int) and batch_max >= 1:
    over_urls = "\n".join(f"https://example.com/php-over-{SUFFIX}-{i}" for i in range(batch_max + 1))
    r = req("POST", "/batch.php", form={"urls": over_urls, "csrf": csrf}, jar=jar_email)
    extra = ((r.json or {}).get("data") or {}) if isinstance(r.json, dict) else {}
    check("超出批量上限返回 422 与结构化超出明细", r.status == 422 and (r.json or {}).get("result") == 10012 and extra.get("submitted") == batch_max + 1 and extra.get("maximum") == batch_max and extra.get("excess") == 1,
          f"{r.status} {r.text()[:200]}")
else:
    check("member.php 下发合法 batch_max", False, str(batch_max))

# 批量创建带密码的短链
b3 = f"https://example.com/php-batch-pw-{SUFFIX}"
r = req("POST", "/batch.php", form={"urls": b3, "password": "BatchP@ss1", "csrf": csrf}, jar=jar_email)
b3_items = r.json if isinstance(r.json, list) else []
b3_code = b3_items[0].get("code") if b3_items and isinstance(b3_items[0], dict) else None
check("批量创建带密码的短链成功", r.status == 200 and len(b3_items) == 1 and b3_items[0].get("result") == 1 and bool(b3_code), f"{r.status} {r.text()[:180]}")
if b3_code:
    r_php = req("GET", f"/do.php?uid={b3_code}")
    r_go = req("GET", f"/{b3_code}")
    check("批量创建的密码短链在 PHP/Go 双路径都展示解锁页", r_php.status == 200 and "此链接受密码保护" in r_php.text() and r_go.status == 200 and ("password" in r_go.text().lower() or "密码" in r_go.text()),
          f"php={r_php.status} go={r_go.status}")

# ---------------------------------------------------------------------------
# 12. 注销账号：确认口令、联动停用短链与旧令牌失效
# ---------------------------------------------------------------------------
r, csrf = fresh_csrf(jar_email)
r = member_post(jar_email, csrf, {"action": "close_account", "password": password2, "confirm": "delete"})
check("注销账号确认口令错误 -> 422", r.status == 422 and (r.json or {}).get("result") == 10025, f"{r.status} {r.text()[:140]}")
r = member_post(jar_email, csrf, {"action": "close_account", "password": "WrongPass9", "confirm": "DELETE"})
check("注销账号密码错误 -> 422", r.status == 422 and (r.json or {}).get("result") == 10022, f"{r.status} {r.text()[:140]}")
r = member_post(jar_email, csrf, {"action": "close_account", "password": password2, "confirm": "DELETE"})
close_cookie = r.cookie_header("dwz_member_token").lower()
check("正确确认后注销账号成功", r.status == 200 and (r.json or {}).get("code") == 1 and ((r.json or {}).get("data") or {}).get("must_login") is True,
      f"{r.status} {r.text()[:160]}")
check("注销账号后清除会员令牌 Cookie", cookie_cleared(r, "dwz_member_token") and "httponly" in close_cookie,
      close_cookie[:200])

r = req("GET", "/member/api/me", token=member_jwt)
check("注销账号后旧会员令牌失效（401）", r.status == 401, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar_email)
check("注销账号后浏览器 Cookie 会话失效（401）", r.status == 401, f"{r.status} {r.text()[:120]}")

jar_dead = http.cookiejar.CookieJar()
_, csrf_dead = fresh_csrf(jar_dead)
r = member_post(jar_dead, csrf_dead, {"action": "login", "username": username, "password": password2})
check("已注销账号无法再次登录（禁用提示）", r.status == 401 and (r.json or {}).get("result") == 10019 and "禁用" in r.text(), f"{r.status} {r.text()[:140]}")

if owned_uid:
    r_php = req("GET", f"/do.php?uid={owned_uid}")
    r_go = req("GET", f"/{owned_uid}")
    check("注销账号后名下短链双路径一致 410 停止跳转", r_php.status == 410 and r_go.status == 410 and not r_php.h("Location") and not r_go.h("Location"),
          f"php={r_php.status} go={r_go.status}")
    if admin_token:
        row = admin_short_url(admin_token, owned_uid)
        check("管理端可见名下短链已被联动停用", row is not None and row.get("status") == 0, json.dumps(row or {}, ensure_ascii=False)[:160])

# ---------------------------------------------------------------------------
# 13. PHP 前台建链的生效时间 / 最大访问次数，与 Go 路径共享策略
# ---------------------------------------------------------------------------
# 非法输入被拒
r = req("POST", "/api.php", form={"url": f"https://example.com/php-limit-bad-{SUFFIX}", "max_visits": "0"})
check("api.php 非法 max_visits=0 -> 422", r.status == 422 and (r.json or {}).get("result") == 10008, f"{r.status} {r.text()[:140]}")
r = req("POST", "/api.php", form={"url": f"https://example.com/php-limit-bad2-{SUFFIX}", "max_visits": "abc"})
check("api.php 非数字 max_visits -> 422", r.status == 422 and (r.json or {}).get("result") == 10008, f"{r.status} {r.text()[:140]}")
r = req("POST", "/api.php", form={"url": f"https://example.com/php-limit-bad3-{SUFFIX}", "start_at": "not-a-date"})
check("api.php 非法 start_at -> 422", r.status == 422 and (r.json or {}).get("result") == 10008, f"{r.status} {r.text()[:140]}")
r = req("POST", "/api.php", form={"url": f"https://example.com/php-limit-bad4-{SUFFIX}", "expire": "1", "start_at": "2099-01-01 00:00:00"})
check("api.php start_at 晚于过期时间 -> 422", r.status == 422 and (r.json or {}).get("result") == 10008 and "生效时间必须早于过期时间" in r.text(), f"{r.status} {r.text()[:140]}")

# PHP 匿名建链：未来生效 + 一次性；落库到管理表并由两条路径共享
php_lim_url = f"https://example.com/php-limit-{SUFFIX}"
# RFC3339 带显式 UTC 时区：PHP 容器时区可能不是 UTC，裸本地时间会被按站点时区解释
# 而落成过去时间（这条用例此前因此误判为 403 未生效）。
future_local = (datetime.now(timezone.utc) + timedelta(hours=2)).strftime("%Y-%m-%dT%H:%M:%SZ")
r = req("POST", "/api.php", form={"url": php_lim_url, "max_visits": "1", "start_at": future_local})
pj = r.json if isinstance(r.json, dict) else {}
php_lim_uid = pj.get("code") if pj.get("result") == 1 and isinstance(pj.get("code"), str) else ""
check("api.php 创建带生效时间与最大访问次数的短链成功", r.status == 200 and pj.get("result") == 1 and len(php_lim_uid) >= 6, f"{r.status} {r.text()[:180]}")
if php_lim_uid:
    rp = req("GET", f"/do.php?uid={php_lim_uid}")
    rg = req("GET", f"/{php_lim_uid}")
    check("PHP 建的未生效短链双路径返回 403 尚未生效", rp.status == 403 and "尚未生效" in rp.text() and rg.status == 403 and "尚未生效" in rg.text(),
          f"php={rp.status} go={rg.status}")
    row = admin_short_url(admin_token, php_lim_uid) if admin_token else None
    check("管理端可见 PHP 建链的 start_at 与 max_visits 已落库", row is not None and row.get("max_visits") == 1 and bool(row.get("start_at")),
          json.dumps(row or {}, ensure_ascii=False)[:200])
    if row is not None:
        r = req("PUT", f"/admin/api/short-urls/{row['id']}", json_body={"start_at": ""}, token=admin_token)
        check("管理端清除生效时间成功", r.status == 200, f"{r.status} {r.text()[:140]}")
        r_first = req("GET", f"/do.php?uid={php_lim_uid}")
        r_second = req("GET", f"/{php_lim_uid}")
        check("清除生效时间后首次 PHP 跳转 302，随后 Go 路径因次数用尽 410",
              r_first.status == 302 and r_first.h("Location") == php_lim_url and r_second.status == 410 and "达到访问次数上限" in r_second.text(),
              f"first={r_first.status} second={r_second.status} {r_second.text()[:120]}")

print("")
print("== Result: %d passed, %d failed, %d skipped ==" % (PASS, FAIL, SKIP))
sys.exit(1 if FAIL else 0)
