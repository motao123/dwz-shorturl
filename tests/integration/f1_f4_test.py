#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Compose-level integration tests for F1–F8.

Runs against a real nginx + PHP-FPM + Go + MySQL stack (deploy/e2e.sh):
  F1  guest claim requires the one-time claim token; uid-only claim fails;
      admin-created links cannot be claimed; token works once then is cleared.
  F2  password-protected link unlock redirects to /r/<code>, and nginx proxies
      that path so the browser can complete the redirect (no 404).
  F3  fresh deployment has webhooks.secret_rotated_at: create + rotate work.
  F4  webhook creation rejects private/metadata targets (delivery-time guard is
      covered by backend/cmd/verify and service unit tests).
  F5  creating a user / resetting a password then logging in within the same
      second must not be rejected as "会话已失效" (watermark is ms-precise).
  F6  behind a TLS-terminating proxy (X-Forwarded-Proto: https) the session and
      password-unlock cookies carry Secure; without it they don't.
  F7  CSV exports neutralise formula injection in attacker-controlled cells.
  F8  API-key rotate / IP allow-list and webhook ping / retry / rotate-secret
      require the dedicated `update` permission, not `create`.

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/f1_f4_test.py
"""
import http.cookiejar
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:]
# 真实浏览器 UA：v1.13 起默认过滤机器人访问（空 UA / 脚本客户端不计入点击与访问上限），
# 集成测试模拟的是真实访客，因此未显式指定 UA 的请求统一带浏览器 UA。
BROWSER_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
              "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
PASS = 0
FAIL = 0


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

    def h(self, name):
        for k, v in self.headers.items():
            if k.lower() == name.lower():
                return v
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
        with o.open(request, timeout=20) as r:
            return Resp(r.status, dict(r.headers.items()), r.read())
    except urllib.error.HTTPError as e:
        try:
            body = e.read()
        except Exception:
            body = b""
        return Resp(e.code, dict(e.headers.items()), body)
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


def token_cookie_in_jar(jar):
    """Return the dwz_member_token JWT stored in a CookieJar ('' if absent)."""
    for c in jar:
        if c.name == "dwz_member_token" and c.value and c.value.count(".") == 2:
            return c.value
    return ""


def register_member(tag):
    jar = http.cookiejar.CookieJar()
    op = opener(jar)
    r = req("GET", "/member.php", op=op)
    csrf = ((r.json or {}).get("data") or {}).get("csrf") or ""
    username = ("it" + tag + SUFFIX)[:28]
    r = req("POST", "/member.php", form={
        "action": "register", "csrf": csrf, "agree": "1",
        "username": username, "email": username + "@example.com", "password": "Passw0rd!123",
    }, op=op)
    return r, jar, username


print("== F1-F4 integration tests: %s ==" % BASE)

# ---- Admin login ----
r = req("POST", "/admin/api/auth/login", json_body={"username": "admin", "password": ADMIN_PASS})
admin_token = ((r.json or {}).get("data") or {}).get("access_token") or ""
check("管理员登录", r.status == 200 and bool(admin_token), f"{r.status} {r.text()[:160]}")

# ---- F2: password-protected unlock redirect through nginx ----
target_pw = f"https://example.com/it-pw/{SUFFIX}"
r = req("POST", "/admin/api/short-urls", json_body={"url": target_pw, "password": "Secret123!"}, token=admin_token)
pw_uid = ((r.json or {}).get("data") or {}).get("uid") or ""
check("F2 创建密码保护短链", r.status == 200 and bool(pw_uid), f"{r.status} {r.text()[:160]}")
if pw_uid:
    r = req("GET", f"/r/{pw_uid}")
    check("F2 /r/<code> 经 nginx 可达（未解锁返回密码页而非 404）", r.status == 200 and "password" in r.text().lower(), f"{r.status} {r.text()[:80]}")
    jar = http.cookiejar.CookieJar()
    op = opener(jar)
    r = req("POST", f"/{pw_uid}", form={"password": "Secret123!"}, op=op)
    loc = r.h("Location")
    check("F2 正确密码返回 302 到 /r/<code>", r.status == 302 and loc == f"/r/{pw_uid}", f"{r.status} {loc}")
    r = req("GET", loc, op=op)
    check("F2 跟随 /r/<code> 完成跳转到目标（不再 404）", r.status == 302 and r.h("Location") == target_pw, f"{r.status} {r.h('Location')}")

target_normal = f"https://example.com/it-normal/{SUFFIX}"
r = req("POST", "/admin/api/short-urls", json_body={"url": target_normal}, token=admin_token)
normal_uid = ((r.json or {}).get("data") or {}).get("uid") or ""
if normal_uid:
    r = req("GET", f"/r/{normal_uid}")
    check("F2 普通短链 /r/<code> 也可跳转", r.status == 302 and r.h("Location") == target_normal, f"{r.status} {r.h('Location')}")

# ---- F3: webhook create + rotate on a fresh deployment ----
r = req("POST", "/admin/api/webhooks", json_body={"name": "it-hook-" + SUFFIX, "url": "https://example.com/hook", "events": ["link.created"]}, token=admin_token)
hook_id = ((r.json or {}).get("data") or {}).get("id") or 0
check("F3 新部署可创建 Webhook（secret_rotated_at 列存在）", r.status == 200 and hook_id > 0, f"{r.status} {r.text()[:200]}")
if hook_id:
    r = req("POST", f"/admin/api/webhooks/{hook_id}/rotate-secret", json_body={}, token=admin_token)
    secret = ((r.json or {}).get("data") or {}).get("secret") or ""
    check("F3 Webhook 签名密钥轮换成功", r.status == 200 and len(secret) == 64, f"{r.status} {r.text()[:160]}")

# ---- F4: private/metadata webhook targets rejected at creation ----
for label, url in [("回环", "http://127.0.0.1:8080/health"), ("云元数据", "http://169.254.169.254/latest/meta-data/"), ("Docker 内网", "http://backend:8080/health")]:
    r = req("POST", "/admin/api/webhooks", json_body={"name": "it-bad", "url": url, "events": ["ping"]}, token=admin_token)
    check(f"F4 Webhook 创建拒绝{label}地址", r.status == 400, f"{r.status} {r.text()[:120]}")

# ---- F1: guest claim requires claim token ----
guest_target = f"https://example.com/it-guest/{SUFFIX}"
r = req("POST", "/api.php", form={"url": guest_target})
guest_json = r.json or {}
guest_uid = guest_json.get("code") if isinstance(guest_json.get("code"), str) else ""
claim_token = guest_json.get("claim_token") if isinstance(guest_json.get("claim_token"), str) else ""
check("F1 匿名 api.php 创建游客短链并返回 claim_token", r.status == 200 and guest_json.get("result") == 1 and bool(guest_uid) and len(claim_token) >= 32,
      f"{r.status} {r.text()[:200]}")

# admin-created link (must never be claimable)
admin_target = f"https://example.com/it-admin-owned/{SUFFIX}"
r = req("POST", "/admin/api/short-urls", json_body={"url": admin_target}, token=admin_token)
admin_uid = ((r.json or {}).get("data") or {}).get("uid") or ""

reg, member_jar, member_name = register_member("c")
member_reg_data = (reg.json or {}).get("data") or {}
check("F1 注册测试会员（令牌仅写入 HttpOnly Cookie，JSON 不含 token）",
      reg.status == 200 and bool(token_cookie_in_jar(member_jar)) and "token" not in member_reg_data,
      f"{reg.status} {reg.text()[:160]}")

if guest_uid and token_cookie_in_jar(member_jar):
    r = req("POST", "/member/api/links/claim", json_body={"uids": [guest_uid]}, jar=member_jar)
    check("F1 仅提交 uid 的旧认领请求被拒绝 400", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": guest_uid, "claim_token": "0" * 48}]}, jar=member_jar)
    d = (r.json or {}).get("data") or {}
    check("F1 错误 claim_token 无法认领", r.status == 200 and not d.get("claimed") and guest_uid in (d.get("failed") or []), f"{r.status} {r.text()[:200]}")

    if admin_uid:
        r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": admin_uid, "claim_token": claim_token}]}, jar=member_jar)
        d = (r.json or {}).get("data") or {}
        check("F1 管理员创建的短链不可被会员认领", r.status == 200 and not d.get("claimed") and admin_uid in (d.get("failed") or []), f"{r.status} {r.text()[:200]}")

    r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": guest_uid, "claim_token": claim_token}]}, jar=member_jar)
    d = (r.json or {}).get("data") or {}
    check("F1 正确 claim_token 认领成功", r.status == 200 and guest_uid in (d.get("claimed") or []), f"{r.status} {r.text()[:200]}")

    r = req("GET", "/member/api/links?keyword=" + guest_uid, jar=member_jar)
    check("F1 认领后出现在会员短链列表", r.status == 200 and guest_uid in r.text(), f"{r.status} {r.text()[:200]}")

    # the token is cleared on claim, so replaying it must not re-claim
    r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": guest_uid, "claim_token": claim_token}]}, jar=member_jar)
    d = (r.json or {}).get("data") or {}
    check("F1 已认领的短链再次提交进入 skipped（令牌已失效）", r.status == 200 and guest_uid in (d.get("skipped") or []) and not d.get("claimed"), f"{r.status} {r.text()[:200]}")

# ---- F5: same-second login after an account change must work ----
# 水位线曾按秒比较，必须抬高整整一秒才能覆盖同秒签发的旧凭证，代价是
# 新建用户 / 改密后同一秒内的首次登录被误判为「会话已失效」。
f5_name = ("f5" + SUFFIX)[:24]
r = req("POST", "/admin/api/users", json_body={
    "username": f5_name, "email": f5_name + "@example.com",
    "password": "Passw0rd!2024", "display_name": "F5",
}, token=admin_token)
check("F5 管理员创建新用户", r.status == 200, f"{r.status} {r.text()[:160]}")

r = req("POST", "/admin/api/auth/login", json_body={"username": f5_name, "password": "Passw0rd!2024"})
check("F5 新建用户同秒内首次登录成功（不再 401 会话已失效）", r.status == 200 and bool(((r.json or {}).get("data") or {}).get("access_token")),
      f"{r.status} {r.text()[:160]}")
f5_token = ((r.json or {}).get("data") or {}).get("access_token") or ""

if f5_token:
    r = req("GET", "/admin/api/auth/me", token=f5_token)
    check("F5 新登录的会话可用", r.status == 200, f"{r.status}")

    # 改密后旧 token 必须立刻失效（F5 不能靠放宽比较来修）
    r = req("POST", "/admin/api/auth/login", json_body={"username": "admin", "password": ADMIN_PASS})
    admin_token2 = ((r.json or {}).get("data") or {}).get("access_token") or admin_token
    r = req("GET", "/admin/api/users?keyword=" + f5_name, token=admin_token2)
    uid5 = 0
    rows = ((r.json or {}).get("data") or {}).get("list") or []
    if rows:
        uid5 = rows[0].get("id") or 0
    if uid5:
        r = req("PUT", f"/admin/api/users/{uid5}/password", json_body={"password": "NewPassw0rd!2024"}, token=admin_token2)
        check("F5 管理员重置该用户密码", r.status == 200, f"{r.status} {r.text()[:160]}")
        r = req("GET", "/admin/api/auth/me", token=f5_token)
        check("F5 改密后旧会话立即失效（401）", r.status == 401, f"{r.status}")
        r = req("POST", "/admin/api/auth/login", json_body={"username": f5_name, "password": "NewPassw0rd!2024"})
        check("F5 改密后同秒内用新密码登录成功", r.status == 200, f"{r.status} {r.text()[:160]}")

# ---- F6: Secure cookie behind a TLS-terminating proxy ----
# 外层代理传入 X-Forwarded-Proto: https 时，两枚 cookie 都必须带 Secure；
# 不传则不应带（否则明文部署下浏览器根本不会回传）。
r = req("POST", "/admin/api/auth/login",
        json_body={"username": "admin", "password": ADMIN_PASS},
        extra={"X-Forwarded-Proto": "https"})
set_cookie = " || ".join(v for k, v in r.headers.items() if k.lower() == "set-cookie")
check("F6 代理传 https 时管理员会话 cookie 带 Secure", r.status == 200 and "Secure" in set_cookie,
      f"{r.status} {set_cookie[:160]}")

r_plain = req("POST", "/admin/api/auth/login",
              json_body={"username": "admin", "password": ADMIN_PASS},
              extra={"X-Forwarded-Proto": "http"})
plain_cookie = " || ".join(v for k, v in r_plain.headers.items() if k.lower() == "set-cookie")
check("F6 代理传 http 时 cookie 不带 Secure", "Secure" not in plain_cookie, plain_cookie[:160])

if pw_uid:
    jar_f6 = http.cookiejar.CookieJar()
    r = req("POST", f"/{pw_uid}", form={"password": "Secret123!"}, op=opener(jar_f6),
            extra={"X-Forwarded-Proto": "https"})
    unlock_cookie = " || ".join(v for k, v in r.headers.items() if k.lower() == "set-cookie")
    check("F6 代理传 https 时密码解锁 cookie 也带 Secure", r.status == 302 and "Secure" in unlock_cookie,
          f"{r.status} {unlock_cookie[:160]}")

# ---- F7: CSV exports neutralise formula injection ----
# 标题是用户可控字段（新建时不收，编辑时收），导出后一打开就是公式执行。
f7_url = f"https://example.com/it-csv/{SUFFIX}"
r = req("POST", "/admin/api/short-urls", json_body={"url": f7_url}, token=admin_token)
f7_uid = ((r.json or {}).get("data") or {}).get("uid") or ""
f7_id = ((r.json or {}).get("data") or {}).get("id") or 0
check("F7 创建测试短链", r.status == 200 and bool(f7_uid), f"{r.status} {r.text()[:160]}")

if f7_id:
    r = req("PUT", f"/admin/api/short-urls/{f7_id}", json_body={"title": "=cmd|'/c calc'!A0"}, token=admin_token)
    check("F7 把标题改成公式样式", r.status == 200, f"{r.status} {r.text()[:160]}")

r = req("GET", "/admin/api/stats/export?granularity=day", token=admin_token)
body = r.text()
check("F7 统计导出把 = 开头的标题中和为文本", r.status == 200 and "'=cmd" in body, f"{r.status} {body[:300]}")

# 审计导出里的 User-Agent 来自请求头，同样是攻击者可控的。
req("POST", "/admin/api/short-urls", json_body={"url": f"https://example.com/it-ua/{SUFFIX}"},
    token=admin_token, extra={"User-Agent": "=1+1"})
r = req("GET", "/admin/api/audit-logs/export", token=admin_token)
check("F7 审计导出中和 User-Agent 里的公式", r.status == 200 and "'=1+1" in r.text(), f"{r.status} {r.text()[:300]}")

# ---- F8: update-type operations need the dedicated `update` permission ----
# 只被授予 create 的角色不该能轮换密钥 / 改白名单 / 重放投递。
role_name = ("f8role" + SUFFIX)[:24]
r = req("POST", "/admin/api/roles",
        json_body={"name": role_name, "display_name": "F8 create-only", "description": "F8"},
        token=admin_token)
role_id = ((r.json or {}).get("data") or {}).get("id") or 0
check("F8 创建只有 create 权限的角色", r.status == 200 and role_id > 0, f"{r.status} {r.text()[:200]}")

f8_token = ""
if role_id:
    # 只给 api_keys.create + webhooks.create（+ 读，能进页面），**不给 update**
    r = req("PUT", f"/admin/api/roles/{role_id}/permissions",
            json_body={"permissions": ["api_keys.create", "api_keys.read",
                                       "webhooks.create", "webhooks.read"]},
            token=admin_token)
    check("F8 给角色只授 create/read（不含 update）", r.status == 200, f"{r.status} {r.text()[:200]}")

    f8_name = ("f8user" + SUFFIX)[:24]
    r = req("POST", "/admin/api/users", json_body={
        "username": f8_name, "email": f8_name + "@example.com",
        "password": "Passw0rd!2024", "display_name": "F8", "role_ids": [role_id],
    }, token=admin_token)
    check("F8 创建只带该角色的用户", r.status == 200, f"{r.status} {r.text()[:200]}")
    r = req("POST", "/admin/api/auth/login", json_body={"username": f8_name, "password": "Passw0rd!2024"})
    f8_token = ((r.json or {}).get("data") or {}).get("access_token") or ""
    check("F8 该用户登录成功", r.status == 200 and bool(f8_token), f"{r.status} {r.text()[:160]}")

if f8_token:
    r = req("POST", "/admin/api/api-keys",
            json_body={"name": "f8-" + SUFFIX, "permissions": '["*"]', "rate_limit": 10},
            token=admin_token)
    k8 = ((r.json or {}).get("data") or {}).get("id") or 0
    if k8:
        r = req("POST", f"/admin/api/api-keys/{k8}/rotate", token=f8_token)
        check("F8 只有 create 权限不能轮换 API Key（403）", r.status == 403, f"{r.status} {r.text()[:120]}")
        r = req("PUT", f"/admin/api/api-keys/{k8}/ips",
                json_body={"allowed_ips": "127.0.0.1"}, token=f8_token)
        check("F8 只有 create 权限不能改 IP 白名单（403）", r.status == 403, f"{r.status} {r.text()[:120]}")
        # 同一个角色调「创建」本身是允许的，说明拦截点确实在 update 而不是全禁
        r = req("POST", "/admin/api/api-keys",
                json_body={"name": "f8-ok-" + SUFFIX, "permissions": '["*"]', "rate_limit": 10},
                token=f8_token)
        check("F8 该角色仍可创建 API Key（只拦 update）", r.status == 200, f"{r.status} {r.text()[:120]}")

    if hook_id:
        r = req("POST", f"/admin/api/webhooks/{hook_id}/rotate-secret", token=f8_token)
        check("F8 只有 create 权限不能轮换 Webhook 密钥（403）", r.status == 403, f"{r.status} {r.text()[:120]}")
        r = req("POST", f"/admin/api/webhooks/{hook_id}/ping", json_body={}, token=f8_token)
        check("F8 只有 create 权限不能 Ping Webhook（403）", r.status == 403, f"{r.status} {r.text()[:120]}")

    # 反过来：admin（拿到 update）仍然可以，说明不是一刀切禁掉
    if hook_id:
        r = req("POST", f"/admin/api/webhooks/{hook_id}/rotate-secret", json_body={}, token=admin_token)
        check("F8 admin 仍可轮换 Webhook 密钥", r.status == 200, f"{r.status} {r.text()[:120]}")

# ---- Link capabilities: max visits / one-time and activation window ----
from datetime import datetime, timedelta, timezone

# max_visits=2: two redirects allowed, third returns 410 ("达到访问次数上限")
lim_target = f"https://example.com/f10-limit-{SUFFIX}"
r = req("POST", "/admin/api/short-urls", json_body={"url": lim_target, "max_visits": 2}, token=admin_token)
ld = ((r.json or {}).get("data") or {})
lim_id, lim_uid = ld.get("id") or 0, ld.get("uid") or ""
check("F10 创建带最大访问次数短链（max_visits=2）", r.status == 200 and lim_id > 0 and lim_uid and ld.get("max_visits") == 2 and ld.get("visit_count") == 0,
      f"{r.status} {r.text()[:200]}")
if lim_uid:
    r1 = req("GET", f"/{lim_uid}")
    r2 = req("GET", f"/{lim_uid}")
    check("F10 上限内前两次访问正常 302", r1.status == 302 and r2.status == 302 and r1.h("Location") == lim_target and r2.h("Location") == lim_target,
          f"1={r1.status} 2={r2.status}")
    r3 = req("GET", f"/{lim_uid}")
    check("F10 达到上限后第三次 410 且文案正确", r3.status == 410 and not r3.h("Location") and "达到访问次数上限" in r3.text(), f"{r3.status} {r3.text()[:160]}")
    r_php = req("GET", f"/do.php?uid={lim_uid}")
    check("F10 PHP 路径共享同一访问计数并返回 410", r_php.status == 410 and not r_php.h("Location") and "达到访问次数上限" in r_php.text(), f"{r_php.status} {r_php.text()[:160]}")
    r = req("GET", f"/admin/api/short-urls/{lim_id}", token=admin_token)
    row = ((r.json or {}).get("data") or {})
    check("F10 管理端计数为 2/2", r.status == 200 and row.get("visit_count") == 2 and row.get("max_visits") == 2, f"{r.status} {r.text()[:180]}")
    # lowering cap below consumed visits must be rejected
    r = req("PUT", f"/admin/api/short-urls/{lim_id}", json_body={"max_visits": 1}, token=admin_token)
    check("F10 上限不能低于已访问次数（400）", r.status == 400 and "不能小于已访问次数" in r.text(), f"{r.status} {r.text()[:160]}")
    # clearing cap (0) restores unlimited redirects and keeps history count
    r = req("PUT", f"/admin/api/short-urls/{lim_id}", json_body={"max_visits": 0}, token=admin_token)
    rd = ((r.json or {}).get("data") or {})
    check("F10 清除上限后 max_visits 为空且计数保留", r.status == 200 and rd.get("max_visits") is None and rd.get("visit_count") == 2, f"{r.status} {r.text()[:180]}")
    r4 = req("GET", f"/{lim_uid}")
    check("F10 清除上限后恢复 302 跳转", r4.status == 302 and r4.h("Location") == lim_target, f"{r4.status}")

# one-time link (max_visits=1) consumed on PHP path, then Go path 410
one_target = f"https://example.com/f10-once-{SUFFIX}"
r = req("POST", "/admin/api/short-urls", json_body={"url": one_target, "max_visits": 1}, token=admin_token)
od = ((r.json or {}).get("data") or {})
one_id, one_uid = od.get("id") or 0, od.get("uid") or ""
if one_uid:
    rp = req("GET", f"/do.php?uid={one_uid}")
    rg = req("GET", f"/{one_uid}")
    check("F10 一次性链接首次 PHP 访问 302、随后 Go 访问 410", rp.status == 302 and rp.h("Location") == one_target and rg.status == 410 and "达到访问次数上限" in rg.text(),
          f"php={rp.status} go={rg.status}")

# invalid max_visits values
for bad in [0, -1, 1000001]:
    r = req("POST", "/admin/api/short-urls", json_body={"url": f"https://example.com/f10-bad-{bad}-{SUFFIX}", "max_visits": bad}, token=admin_token)
    check(f"F10 非法 max_visits={bad} 被拒 400", r.status == 400, f"{r.status} {r.text()[:140]}")

# start_at in the future -> 403 on both paths, then clear -> 302
future = (datetime.now(timezone.utc) + timedelta(hours=2)).strftime("%Y-%m-%dT%H:%M:%SZ")
st_target = f"https://example.com/f10-start-{SUFFIX}"
r = req("POST", "/admin/api/short-urls", json_body={"url": st_target, "start_at": future}, token=admin_token)
sd = ((r.json or {}).get("data") or {})
st_id, st_uid = sd.get("id") or 0, sd.get("uid") or ""
check("F10 创建未来生效短链成功并返回 start_at", r.status == 200 and st_id > 0 and bool(sd.get("start_at")), f"{r.status} {r.text()[:200]}")
if st_uid:
    rg = req("GET", f"/{st_uid}")
    rp = req("GET", f"/do.php?uid={st_uid}")
    check("F10 未到生效时间 Go 路径 403 且显示尚未生效", rg.status == 403 and not rg.h("Location") and "尚未生效" in rg.text(), f"{rg.status} {rg.text()[:140]}")
    check("F10 未到生效时间 PHP 路径 403 且显示尚未生效", rp.status == 403 and not rp.h("Location") and "尚未生效" in rp.text(), f"{rp.status} {rp.text()[:140]}")
    r = req("PUT", f"/admin/api/short-urls/{st_id}", json_body={"start_at": ""}, token=admin_token)
    check("F10 清除生效时间成功", r.status == 200 and ((r.json or {}).get("data") or {}).get("start_at") is None, f"{r.status} {r.text()[:160]}")
    rg2 = req("GET", f"/{st_uid}")
    check("F10 清除生效时间后恢复 302", rg2.status == 302 and rg2.h("Location") == st_target, f"{rg2.status}")

# start_at must be earlier than expiry; malformed values rejected
bad_start = (datetime.now(timezone.utc) + timedelta(days=3)).strftime("%Y-%m-%dT%H:%M:%SZ")
r = req("POST", "/admin/api/short-urls", json_body={"url": f"https://example.com/f10-order-{SUFFIX}", "expire_days": 1, "start_at": bad_start}, token=admin_token)
check("F10 生效时间晚于过期时间被拒 400", r.status == 400 and "生效时间必须早于过期时间" in r.text(), f"{r.status} {r.text()[:160]}")
r = req("POST", "/admin/api/short-urls", json_body={"url": f"https://example.com/f10-fmt-{SUFFIX}", "start_at": "not-a-date"}, token=admin_token)
check("F10 非法生效时间格式被拒 400", r.status == 400 and "生效时间格式不正确" in r.text(), f"{r.status} {r.text()[:160]}")

print("")
print("== Result: %d passed, %d failed ==" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
