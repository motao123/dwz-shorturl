#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""会员两步验证（TOTP）与登录设备/会话管理 集成测试.

覆盖（在真实 nginx + PHP-FPM + Go + MySQL 栈，deploy/e2e.sh 调用）：
  会话/设备   会员端列出设备、单设备退出、退出其他设备、PHP 登出仅注销当前设备、
              管理员查看设备/强制下线单设备/全部强制下线，PHP 前台会话同步失效。
  两步验证    Go 端 provision/enable/status/recovery-codes/disable，PHP 登录
              totp_required、动态码、一次性恢复码（大小写/分隔符容错、不可重放），
              改密敏感操作要求二次验证，管理员重置 2FA，Go/PHP 加密互通。

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/member_security_test.py
"""
import base64
import hashlib
import hmac
import http.cookiejar
import json
import os
import random
import string
import struct
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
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


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def opener(jar=None):
    handlers = [NoRedirect()]
    if jar is not None:
        handlers.append(urllib.request.HTTPCookieProcessor(jar))
    return urllib.request.build_opener(*handlers)


def req(method, path, json_body=None, form=None, token=None, jar=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    headers = {}
    if json_body is not None:
        data = json.dumps(json_body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    elif form is not None:
        data = urllib.parse.urlencode(form).encode("utf-8")
        headers["Content-Type"] = "application/x-www-form-urlencoded"
    if token:
        headers["Authorization"] = "Bearer " + token
    request = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        # Note: do not use `jar and opener(jar)` — CookieJar implements __len__,
        # so an empty jar is falsy and the first request would silently lose the
        # cookie processor (session cookie never stored -> every POST 403 CSRF).
        with opener(jar).open(request, timeout=25) as r:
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


def fresh_csrf(jar):
    r = req("GET", "/member.php", jar=jar)
    data = (r.json or {}).get("data") or {}
    return data.get("csrf") or ""


def member_post(jar, csrf, form):
    body = dict(form or {})
    if csrf:
        body["csrf"] = csrf
    return req("POST", "/member.php", form=body, jar=jar)


def token_cookie_value(jar):
    """Return the dwz_member_token JWT stored in a CookieJar ('' if absent)."""
    for c in jar:
        if c.name == "dwz_member_token" and c.value and c.value.count(".") == 2:
            return c.value
    return ""


def has_token_cookie(jar):
    return bool(token_cookie_value(jar))


def totp_code(secret, ts=None):
    key = base64.b32decode(secret + "=" * ((8 - len(secret) % 8) % 8))
    counter = int((time.time() if ts is None else ts) // 30)
    digest = hmac.new(key, struct.pack(">Q", counter), hashlib.sha1).digest()
    off = digest[-1] & 0x0F
    value = (struct.unpack(">I", digest[off:off + 4])[0] & 0x7FFFFFFF) % 1000000
    return "%06d" % value


print("== Member security integration tests: %s ==" % BASE)

# --- admin login ---
r = req("POST", "/admin/api/auth/login", json_body={"username": "admin", "password": ADMIN_PASS})
admin_token = ((r.json or {}).get("data") or {}).get("access_token") or ""
check("管理员登录", r.status == 200 and bool(admin_token), f"{r.status} {r.text()[:120]}")
if not admin_token:
    print("SUMMARY passed=%d failed=%d" % (PASS, FAIL))
    sys.exit(1)

# --- register member (jar1) ---
username = "sec" + SUFFIX
email = username + "@example.com"
password = "Passw0rd!123"
jar1 = http.cookiejar.CookieJar()
csrf1 = fresh_csrf(jar1)
r = member_post(jar1, csrf1, {"action": "register", "agree": "1", "username": username, "email": email, "password": password})
reg = (r.json or {}).get("data") or {}
member_id = (reg.get("member") or {}).get("id") or 0
check("注册会员并由 HttpOnly Cookie 持有令牌（JSON 不暴露 token）", r.status == 200 and has_token_cookie(jar1) and "token" not in reg and member_id > 0, f"{r.status} {r.text()[:160]}")

# --- sessions: list current device ---
r = req("GET", "/member/api/security/sessions", jar=jar1)
sessions = ((r.json or {}).get("data") or {}).get("sessions") or []
check("会员端可查看登录设备且当前设备被标记", r.status == 200 and len(sessions) == 1 and sessions[0].get("current") is True and bool(sessions[0].get("device")),
      f"{r.status} {r.text()[:200]}")
first_sid = sessions[0].get("id") if sessions else 0

# second device login
jar2 = http.cookiejar.CookieJar()
csrf2 = fresh_csrf(jar2)
r = member_post(jar2, csrf2, {"action": "login", "username": username, "password": password})
d2 = (r.json or {}).get("data") or {}
check("第二台设备登录成功（Cookie 持有令牌）", r.status == 200 and has_token_cookie(jar2) and "token" not in d2, f"{r.status} {r.text()[:140]}")

r = req("GET", "/member/api/security/sessions", jar=jar2)
sessions2 = ((r.json or {}).get("data") or {}).get("sessions") or []
check("两台设备同时可见且当前标记跟随令牌", r.status == 200 and len(sessions2) == 2 and sum(1 for s in sessions2 if s.get("current")) == 1,
      f"{r.status} {r.text()[:240]}")

# revoke other devices from device 2 -> device 1 token dies, device 2 stays valid
r = req("POST", "/member/api/security/sessions/revoke-others", json_body={}, jar=jar2)
revoked = ((r.json or {}).get("data") or {}).get("revoked")
check("退出其他设备返回被注销数量", r.status == 200 and revoked == 1, f"{r.status} {r.text()[:140]}")
r = req("GET", "/member/api/me", jar=jar1)
check("被退出设备的旧令牌立即 401", r.status == 401, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar2)
check("当前设备令牌保持有效", r.status == 200, f"{r.status} {r.text()[:120]}")

# PHP logout on device 3 only logs out that device, device 2 still valid
jar3 = http.cookiejar.CookieJar()
csrf3 = fresh_csrf(jar3)
r = member_post(jar3, csrf3, {"action": "login", "username": username, "password": password})
check("第三台设备登录成功", r.status == 200 and has_token_cookie(jar3), f"{r.status} {r.text()[:120]}")
r = member_post(jar3, csrf3, {"action": "logout"})
check("PHP 登出当前设备成功并清除令牌 Cookie", r.status == 200 and (r.json or {}).get("code") == 1 and not has_token_cookie(jar3), f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar3)
check("登出设备的令牌失效 401", r.status == 401, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar2)
check("其他设备不受单设备登出影响", r.status == 200, f"{r.status} {r.text()[:120]}")

# admin views devices and force-logs-out one then all
r = req("GET", f"/admin/api/members/{member_id}/sessions", token=admin_token)
admin_sessions = ((r.json or {}).get("data") or {}).get("sessions") or []
check("管理端可查看会员登录设备", r.status == 200 and len(admin_sessions) >= 1 and bool(admin_sessions[0].get("device")),
      f"{r.status} {r.text()[:200]}")
if admin_sessions:
    sid = admin_sessions[0]["id"]
    r = req("DELETE", f"/admin/api/members/{member_id}/sessions/{sid}", token=admin_token)
    check("管理端强制下线单个设备", r.status == 200, f"{r.status} {r.text()[:120]}")

# fresh login (jar4), then all-sessions force logout
jar4 = http.cookiejar.CookieJar()
csrf4 = fresh_csrf(jar4)
r = member_post(jar4, csrf4, {"action": "login", "username": username, "password": password})
r = req("GET", "/member/api/me", jar=jar4)
check("重新登录令牌有效", r.status == 200, f"{r.status} {r.text()[:120]}")
r = req("DELETE", f"/admin/api/members/{member_id}/sessions", token=admin_token)
check("管理端全部强制下线成功", r.status == 200, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member/api/me", jar=jar4)
check("全部强制下线后令牌立即 401", r.status == 401, f"{r.status} {r.text()[:120]}")
r = req("GET", "/member.php", jar=jar4)
member_after = ((r.json or {}).get("data") or {}).get("member")
check("全部强制下线后 PHP 前台会话同步失效", r.status == 200 and member_after is None, f"{r.status} {r.text()[:160]}")

# ---------------------------------------------------------------------------
# 2FA (TOTP)
# ---------------------------------------------------------------------------
jar5 = http.cookiejar.CookieJar()
csrf5 = fresh_csrf(jar5)
r = member_post(jar5, csrf5, {"action": "login", "username": username, "password": password})
check("开始两步验证测试前重新登录", r.status == 200 and has_token_cookie(jar5), f"{r.status} {r.text()[:120]}")

r = req("GET", "/member/api/security/totp", jar=jar5)
st = (r.json or {}).get("data") or {}
check("初始两步验证状态为未开启", r.status == 200 and st.get("enabled") is False, f"{r.status} {r.text()[:160]}")

r = req("POST", "/member/api/security/totp/provision", json_body={}, jar=jar5)
prov = (r.json or {}).get("data") or {}
secret = prov.get("secret") or ""
uri = prov.get("uri") or ""
check("获取 TOTP 密钥与 otpauth URI", r.status == 200 and len(secret) >= 16 and uri.startswith("otpauth://totp/"), f"{r.status} {r.text()[:200]}")

code = totp_code(secret)
r = req("POST", "/member/api/security/totp/enable", json_body={"password": "WrongPass1", "code": code, "secret": secret}, jar=jar5)
check("开启两步验证：密码错误被拒", r.status == 400, f"{r.status} {r.text()[:140]}")
r = req("POST", "/member/api/security/totp/enable", json_body={"password": password, "code": "000000", "secret": secret}, jar=jar5)
check("开启两步验证：错误动态码被拒", r.status == 400, f"{r.status} {r.text()[:140]}")

# Use a fresh code in case of a 30s boundary crossing.
code = totp_code(secret)
r = req("POST", "/member/api/security/totp/enable", json_body={"password": password, "code": code, "secret": secret}, jar=jar5)
en = (r.json or {}).get("data") or {}
recovery_codes = en.get("recovery_codes") or []
check("正确密码+动态码开启两步验证并返回 8 个恢复码", r.status == 200 and len(recovery_codes) == 8 and all("-" in c for c in recovery_codes),
      f"{r.status} {r.text()[:240]}")

r = req("GET", "/member/api/security/totp", jar=jar5)
st = (r.json or {}).get("data") or {}
check("开启后状态与剩余恢复码正确", r.status == 200 and st.get("enabled") is True and st.get("recovery_codes_remaining") == 8,
      f"{r.status} {r.text()[:160]}")

r = req("GET", f"/admin/api/members?keyword={urllib.parse.quote(username)}&per_page=20", token=admin_token)
rows = ((r.json or {}).get("data") or {}).get("list") or []
row = next((x for x in rows if x.get("username") == username), None)
check("管理端会员列表展示两步验证已开启", row is not None and row.get("totp_enabled") == 1, json.dumps(row or {}, ensure_ascii=False)[:240])

# PHP login now requires the second factor
jar6 = http.cookiejar.CookieJar()
csrf6 = fresh_csrf(jar6)
r = member_post(jar6, csrf6, {"action": "login", "username": username, "password": password})
d6 = (r.json or {}).get("data") or {}
check("开启 2FA 后密码登录缺少验证码返回 totp_required", r.status == 401 and d6.get("totp_required") is True and (r.json or {}).get("result") == 10026,
      f"{r.status} {r.text()[:180]}")
r = member_post(jar6, csrf6, {"action": "login", "username": username, "password": password, "totp_code": "000000"})
check("错误动态码登录被拒 10027", r.status == 401 and (r.json or {}).get("result") == 10027, f"{r.status} {r.text()[:160]}")

r = member_post(jar6, csrf6, {"action": "login", "username": username, "password": password, "totp_code": totp_code(secret)})
d6 = (r.json or {}).get("data") or {}
check("正确动态码（PHP 解密 Go 加密密钥）登录成功", r.status == 200 and has_token_cookie(jar6) and "token" not in d6 and (d6.get("member") or {}).get("totp_enabled") == 1,
      f"{r.status} {r.text()[:200]}")

# Recovery code: lowercase without dash must work once only
jar7 = http.cookiejar.CookieJar()
csrf7 = fresh_csrf(jar7)
loose_recovery = recovery_codes[0].replace("-", " ").lower()
r = member_post(jar7, csrf7, {"action": "login", "username": username, "password": password, "recovery_code": loose_recovery})
d7 = (r.json or {}).get("data") or {}
check("一次性恢复码（小写/空格容错）登录成功", r.status == 200 and has_token_cookie(jar7) and "token" not in d7, f"{r.status} {r.text()[:180]}")

jar8 = http.cookiejar.CookieJar()
csrf8 = fresh_csrf(jar8)
r = member_post(jar8, csrf8, {"action": "login", "username": username, "password": password, "recovery_code": recovery_codes[0]})
check("同一恢复码不可重放", r.status == 401 and (r.json or {}).get("result") == 10027, f"{r.status} {r.text()[:160]}")

r = req("GET", "/member/api/security/totp", jar=jar6)
st = (r.json or {}).get("data") or {}
check("恢复码使用后剩余数量减一", r.status == 200 and st.get("recovery_codes_remaining") == 7, f"{r.status} {r.text()[:160]}")

# Sensitive action (change password) requires the second factor
r = member_post(jar6, csrf6, {"action": "change_password", "current_password": password, "new_password": "NewPassw0rd!456"})
check("已开启 2FA 改密缺少验证码被拒 10026", r.status == 422 and (r.json or {}).get("result") == 10026, f"{r.status} {r.text()[:160]}")
r = member_post(jar6, csrf6, {"action": "change_password", "current_password": password, "new_password": "NewPassw0rd!456", "totp_code": "000000"})
check("已开启 2FA 改密错误验证码被拒 10027", r.status == 422 and (r.json or {}).get("result") == 10027, f"{r.status} {r.text()[:160]}")
new_password = "NewPassw0rd!456"
r = member_post(jar6, csrf6, {"action": "change_password", "current_password": password, "new_password": new_password, "totp_code": totp_code(secret)})
check("已开启 2FA 改密携带动态码成功", r.status == 200 and ((r.json or {}).get("data") or {}).get("must_login") is True, f"{r.status} {r.text()[:180]}")
check("改密成功后清除会员令牌 Cookie", not has_token_cookie(jar6), f"cookies={[c.name for c in jar6]}")
r = req("GET", "/member/api/me", jar=jar6)
check("改密后旧令牌立即失效", r.status == 401, f"{r.status} {r.text()[:120]}")

# Login with new password + TOTP
jar9 = http.cookiejar.CookieJar()
csrf9 = fresh_csrf(jar9)
r = member_post(jar9, csrf9, {"action": "login", "username": username, "password": new_password, "totp_code": totp_code(secret)})
d9 = (r.json or {}).get("data") or {}
check("新密码+动态码重新登录成功", r.status == 200 and has_token_cookie(jar9) and "token" not in d9, f"{r.status} {r.text()[:180]}")

# Regenerate recovery codes via Go (requires password + TOTP)
r = req("POST", "/member/api/security/totp/recovery-codes", json_body={"password": new_password, "code": totp_code(secret)}, jar=jar9)
new_codes = ((r.json or {}).get("data") or {}).get("recovery_codes") or []
check("Go 端重新生成恢复码", r.status == 200 and len(new_codes) == 8 and new_codes[0] != recovery_codes[1], f"{r.status} {r.text()[:200]}")
# Old unused code is now invalid
jar10 = http.cookiejar.CookieJar()
csrf10 = fresh_csrf(jar10)
r = member_post(jar10, csrf10, {"action": "login", "username": username, "password": new_password, "recovery_code": recovery_codes[1]})
check("重新生成后旧恢复码失效", r.status == 401 and (r.json or {}).get("result") == 10027, f"{r.status} {r.text()[:160]}")

# Disable 2FA via Go using a new recovery code
r = req("POST", "/member/api/security/totp/disable", json_body={"password": new_password, "recovery_code": new_codes[0]}, jar=jar9)
check("会员端使用恢复码关闭两步验证", r.status == 200 and ((r.json or {}).get("data") or {}).get("enabled") is False, f"{r.status} {r.text()[:180]}")
jar11 = http.cookiejar.CookieJar()
csrf11 = fresh_csrf(jar11)
r = member_post(jar11, csrf11, {"action": "login", "username": username, "password": new_password})
check("关闭后仅凭新密码即可登录", r.status == 200 and has_token_cookie(jar11), f"{r.status} {r.text()[:160]}")

# Re-enable via Go then admin resets 2FA
r = req("POST", "/member/api/security/totp/provision", json_body={}, jar=jar11)
secret2 = ((r.json or {}).get("data") or {}).get("secret") or ""
r = req("POST", "/member/api/security/totp/enable", json_body={"password": new_password, "code": totp_code(secret2), "secret": secret2}, jar=jar11)
check("再次开启两步验证", r.status == 200 and len(((r.json or {}).get("data") or {}).get("recovery_codes") or []) == 8, f"{r.status} {r.text()[:160]}")
r = req("POST", f"/admin/api/members/{member_id}/totp/reset", token=admin_token)
check("管理端重置会员两步验证", r.status == 200, f"{r.status} {r.text()[:140]}")
jar12 = http.cookiejar.CookieJar()
csrf12 = fresh_csrf(jar12)
r = member_post(jar12, csrf12, {"action": "login", "username": username, "password": new_password})
check("管理员重置后免动态码登录成功", r.status == 200 and has_token_cookie(jar12), f"{r.status} {r.text()[:160]}")

print("SUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
