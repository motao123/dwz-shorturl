#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Compose-level integration tests for F1–F4.

Runs against a real nginx + PHP-FPM + Go + MySQL stack (deploy/e2e.sh):
  F1  guest claim requires the one-time claim token; uid-only claim fails;
      admin-created links cannot be claimed; token works once then is cleared.
  F2  password-protected link unlock redirects to /r/<code>, and nginx proxies
      that path so the browser can complete the redirect (no 404).
  F3  fresh deployment has webhooks.secret_rotated_at: create + rotate work.
  F4  webhook creation rejects private/metadata targets (delivery-time guard is
      covered by backend/cmd/verify and service unit tests).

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
    data = (r.json or {}).get("data") or {}
    return r, data.get("token") or "", username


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

reg, member_token, member_name = register_member("c")
check("F1 注册测试会员", reg.status == 200 and bool(member_token), f"{reg.status} {reg.text()[:160]}")

if guest_uid and member_token:
    r = req("POST", "/member/api/links/claim", json_body={"uids": [guest_uid]}, token=member_token)
    check("F1 仅提交 uid 的旧认领请求被拒绝 400", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": guest_uid, "claim_token": "0" * 48}]}, token=member_token)
    d = (r.json or {}).get("data") or {}
    check("F1 错误 claim_token 无法认领", r.status == 200 and not d.get("claimed") and guest_uid in (d.get("failed") or []), f"{r.status} {r.text()[:200]}")

    if admin_uid:
        r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": admin_uid, "claim_token": claim_token}]}, token=member_token)
        d = (r.json or {}).get("data") or {}
        check("F1 管理员创建的短链不可被会员认领", r.status == 200 and not d.get("claimed") and admin_uid in (d.get("failed") or []), f"{r.status} {r.text()[:200]}")

    r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": guest_uid, "claim_token": claim_token}]}, token=member_token)
    d = (r.json or {}).get("data") or {}
    check("F1 正确 claim_token 认领成功", r.status == 200 and guest_uid in (d.get("claimed") or []), f"{r.status} {r.text()[:200]}")

    r = req("GET", "/member/api/links?keyword=" + guest_uid, token=member_token)
    check("F1 认领后出现在会员短链列表", r.status == 200 and guest_uid in r.text(), f"{r.status} {r.text()[:200]}")

    # the token is cleared on claim, so replaying it must not re-claim
    r = req("POST", "/member/api/links/claim", json_body={"links": [{"uid": guest_uid, "claim_token": claim_token}]}, token=member_token)
    d = (r.json or {}).get("data") or {}
    check("F1 已认领的短链再次提交进入 skipped（令牌已失效）", r.status == 200 and guest_uid in (d.get("skipped") or []) and not d.get("claimed"), f"{r.status} {r.text()[:200]}")

print("")
print("== Result: %d passed, %d failed ==" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
