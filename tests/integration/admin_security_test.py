#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""管理端账号安全集成测试：登录设备（会话）管理、自助两步验证、高风险操作二次验证。

覆盖（真实 nginx + Go + MySQL + Redis 栈，deploy/e2e.sh 调用）：
  - 登录设备列表（当前设备标记、UA/IP 展示）与登录响应不泄露内部会话标识
  - 单设备下线：该设备访问令牌立即 401、刷新令牌不能再换新令牌
  - 退出其他设备：其他设备立即失效，当前设备保持可用
  - 退出登录：当前设备会话立即失效
  - 管理员查看 / 单台强制下线 / 全部强制下线其他管理员的登录设备
  - 自助两步验证：provision → 错误码拒绝 → 正确动态码开启 → 登录需动态码
  - 高风险操作二次验证策略：开启需已绑定动态口令；未携带凭据返回 428 +
    step_up_required；动态码换取短期凭据后可执行敏感操作；策略开启期间
    禁止关闭动态口令、敏感路由（配置保存 / 删除用户）均被保护

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/admin_security_test.py
"""
import base64
import hashlib
import hmac
import http.cookiejar
import json
import os
import random
import struct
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
        return (self.json or {}).get("data") or {}


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def opener(jar=None):
    handlers = [NoRedirect()]
    if jar is not None:
        handlers.append(urllib.request.HTTPCookieProcessor(jar))
    return urllib.request.build_opener(*handlers)


def req(method, path, jar=None, json_body=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = {}
    if json_body is not None:
        data = json.dumps(json_body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    if headers:
        hdrs.update(headers)
    request = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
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


def totp_code(secret, ts=None):
    key = base64.b32decode(secret + "=" * ((8 - len(secret) % 8) % 8))
    counter = int((time.time() if ts is None else ts) // 30)
    digest = hmac.new(key, struct.pack(">Q", counter), hashlib.sha1).digest()
    off = digest[-1] & 0x0F
    value = (struct.unpack(">I", digest[off:off + 4])[0] & 0x7FFFFFFF) % 1000000
    return "%06d" % value


def wrong_code(secret):
    cur = totp_code(secret)
    return "000000" if cur != "000000" else "111111"


def login(jar, username, password, totp=None, ua=""):
    body = {"username": username, "password": password}
    if totp is not None:
        body["totp_code"] = totp
    headers = {"User-Agent": ua} if ua else None
    return req("POST", "/admin/api/auth/login", jar=jar, json_body=body, headers=headers)


def admin_req(method, path, jar=None, body=None, ua="", step_up=""):
    headers = {}
    if ua:
        headers["User-Agent"] = ua
    if step_up:
        headers["X-Admin-Step-Up"] = step_up
    return req(method, path, jar=jar, json_body=body, headers=headers or None)


def find_session(jar, ua):
    r = admin_req("GET", "/admin/api/auth/sessions", jar=jar)
    for s in (r.data().get("sessions") or []):
        if s.get("user_agent") == ua:
            return r, s
    return r, None


print("== Admin security integration tests: %s ==" % BASE)

jar_primary = http.cookiejar.CookieJar()
jar2 = http.cookiejar.CookieJar()
jar3 = http.cookiejar.CookieJar()
jar4 = http.cookiejar.CookieJar()
ua_primary = "DWZ-AdminSec primary " + SUFFIX
ua2 = "DWZ-AdminSec device2 " + SUFFIX
ua3 = "DWZ-AdminSec device3 " + SUFFIX
ua4 = "DWZ-AdminSec device4 " + SUFFIX

created_user_id = 0
totp_secret = ""
policy_enabled = False
old_site_name = ""

try:
    # ------------------------------------------------------------------
    # 1. 登录设备列表 + 单设备下线 + 刷新令牌被拒
    # ------------------------------------------------------------------
    r = login(jar_primary, ADMIN_USER, ADMIN_PASS, ua=ua_primary)
    login_data = r.data()
    check("管理员登录成功（Cookie 会话建立）", r.status == 200 and bool(login_data.get("access_token")), f"{r.status} {r.text()[:160]}")
    check("登录响应不暴露内部会话标识字段", "session_id" not in login_data and "sid" not in login_data, json.dumps(login_data)[:160])

    r = admin_req("GET", "/admin/api/auth/sessions", jar=jar_primary)
    sessions = r.data().get("sessions") or []
    current = [s for s in sessions if s.get("current")]
    check("登录设备列表返回当前设备并标记 current", r.status == 200 and len(current) == 1 and current[0].get("id") and current[0].get("user_agent") == ua_primary, f"{r.status} {r.text()[:160]}")

    r = login(jar2, ADMIN_USER, ADMIN_PASS, ua=ua2)
    check("第二台设备登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")
    r, s2 = find_session(jar_primary, ua2)
    check("新登录设备出现在设备列表且非当前设备", r.status == 200 and s2 is not None and s2.get("current") is False, f"{r.status} {s2}")
    sid2 = s2.get("id") if s2 else 0

    r = admin_req("DELETE", f"/admin/api/auth/sessions/{sid2}", jar=jar_primary)
    check("下线指定设备成功", r.status == 200, f"{r.status} {r.text()[:160]}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar2)
    check("被下线设备的访问令牌立即 401", r.status == 401, f"{r.status} {r.text()[:160]}")
    r = admin_req("POST", "/admin/api/auth/refresh", jar=jar2, body={})
    check("被下线设备的刷新令牌不能再换新令牌", r.status == 401, f"{r.status} {r.text()[:160]}")
    r, gone = find_session(jar_primary, ua2)
    check("被下线设备不再出现在设备列表", gone is None, str(gone))

    # ------------------------------------------------------------------
    # 2. 退出其他设备 + 退出登录
    # ------------------------------------------------------------------
    r = login(jar3, ADMIN_USER, ADMIN_PASS, ua=ua3)
    check("第三台设备登录成功", r.status == 200, f"{r.status}")
    r = login(jar4, ADMIN_USER, ADMIN_PASS, ua=ua4)
    check("第四台设备登录成功", r.status == 200, f"{r.status}")

    r = admin_req("POST", "/admin/api/auth/sessions/revoke-others", jar=jar3, body={})
    revoked = r.data().get("revoked") or 0
    check("退出其他设备返回下线数量", r.status == 200 and revoked >= 1, f"{r.status} {r.text()[:160]}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar4)
    check("其他设备（第四台）立即失效", r.status == 401, f"{r.status} {r.text()[:120]}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar3)
    check("当前设备（第三台）保持有效", r.status == 200, f"{r.status} {r.text()[:120]}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar_primary)
    check("同一账号的旧主设备也被退出其他设备波及", r.status == 401, f"{r.status}")

    # 主设备重新登录（限流预算内）
    jar_primary = http.cookiejar.CookieJar()
    r = login(jar_primary, ADMIN_USER, ADMIN_PASS, ua=ua_primary)
    check("主设备重新登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

    r = admin_req("POST", "/admin/api/auth/logout", jar=jar3, body={})
    check("退出登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar3)
    check("退出登录后原设备令牌失效", r.status == 401, f"{r.status} {r.text()[:120]}")
    r, logged_out = find_session(jar_primary, ua3)
    check("退出登录后会话从设备列表移除", logged_out is None, str(logged_out))

    # ------------------------------------------------------------------
    # 3. 管理员管理其他管理员的登录设备
    # ------------------------------------------------------------------
    r = admin_req("GET", "/admin/api/roles", jar=jar_primary)
    roles = r.data() if isinstance(r.data(), list) else (r.data().get("list") or [])
    viewer_id = 0
    for role in roles:
        if role.get("name") == "viewer":
            viewer_id = role.get("id") or 0
    check("读取角色列表以创建临时管理员", r.status == 200 and viewer_id > 0, f"{r.status} {r.text()[:160]}")

    uname = "secadmin" + SUFFIX
    r = admin_req("POST", "/admin/api/users", jar=jar_primary, body={
        "username": uname,
        "email": uname + "@example.com",
        "password": "Passw0rd!123",
        "display_name": "临时安全测试账号",
        "role_ids": [viewer_id],
    })
    created_user_id = r.data().get("id") or 0
    check("创建临时管理员账号成功", r.status == 200 and created_user_id > 0, f"{r.status} {r.text()[:160]}")

    jar_u1 = http.cookiejar.CookieJar()
    jar_u2 = http.cookiejar.CookieJar()
    ua_u1 = "DWZ-AdminSec temp1 " + SUFFIX
    ua_u2 = "DWZ-AdminSec temp2 " + SUFFIX
    r = login(jar_u1, uname, "Passw0rd!123", ua=ua_u1)
    check("临时管理员设备 1 登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")
    r = login(jar_u2, uname, "Passw0rd!123", ua=ua_u2)
    check("临时管理员设备 2 登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

    r = admin_req("GET", f"/admin/api/users/{created_user_id}/sessions", jar=jar_primary)
    usessions = r.data().get("sessions") or []
    u_s1 = next((s for s in usessions if s.get("user_agent") == ua_u1), None)
    u_s2 = next((s for s in usessions if s.get("user_agent") == ua_u2), None)
    check("管理员可查看其他管理员的登录设备（不标记 current）", r.status == 200 and u_s1 is not None and u_s2 is not None and all(not s.get("current") for s in usessions), f"{r.status} {r.text()[:160]}")

    r = admin_req("DELETE", f"/admin/api/users/{created_user_id}/sessions/{u_s1['id']}", jar=jar_primary)
    check("管理员强制下线指定管理员的单台设备", r.status == 200, f"{r.status} {r.text()[:160]}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar_u1)
    check("被强制下线的临时管理员设备 1 立即 401", r.status == 401, f"{r.status}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar_u2)
    check("临时管理员设备 2 暂不受影响", r.status == 200, f"{r.status}")

    r = admin_req("DELETE", f"/admin/api/users/{created_user_id}/sessions", jar=jar_primary)
    revoked = r.data().get("revoked") or 0
    check("管理员强制下线该管理员全部剩余设备", r.status == 200 and revoked >= 1, f"{r.status} {r.text()[:160]}")
    r = admin_req("GET", "/admin/api/auth/me", jar=jar_u2)
    check("临时管理员设备 2 被全部下线后立即 401", r.status == 401, f"{r.status}")

    # ------------------------------------------------------------------
    # 4. 自助两步验证 + 高风险操作二次验证
    # ------------------------------------------------------------------
    r = admin_req("GET", "/admin/api/auth/totp", jar=jar_primary)
    check("当前管理员初始未绑定动态口令", r.status == 200 and r.data().get("enabled") is False, f"{r.status} {r.text()[:120]}")

    r = admin_req("POST", "/admin/api/auth/totp/provision", jar=jar_primary, body={})
    totp_secret = r.data().get("secret") or ""
    check("可获取动态口令绑定密钥与二维码 URI", r.status == 200 and bool(totp_secret) and str(r.data().get("uri") or "").startswith("otpauth://"), f"{r.status} {r.text()[:160]}")

    r = admin_req("POST", "/admin/api/auth/totp/enable", jar=jar_primary, body={"code": wrong_code(totp_secret), "secret": totp_secret})
    check("错误的动态验证码不能完成绑定", r.status == 400, f"{r.status} {r.text()[:160]}")

    r = admin_req("POST", "/admin/api/auth/totp/enable", jar=jar_primary, body={"code": totp_code(totp_secret), "secret": totp_secret})
    check("正确动态验证码开启当前账号两步验证", r.status == 200, f"{r.status} {r.text()[:160]}")
    r = admin_req("GET", "/admin/api/auth/totp", jar=jar_primary)
    check("两步验证状态变为已开启", r.status == 200 and r.data().get("enabled") is True, f"{r.status} {r.text()[:120]}")

    jar_login = http.cookiejar.CookieJar()
    r = login(jar_login, ADMIN_USER, ADMIN_PASS, ua="DWZ-AdminSec login-no-totp " + SUFFIX)
    check("开启两步验证后仅凭密码登录被拒并要求动态码", r.status == 401 and (r.data().get("totp_required") is True), f"{r.status} {r.text()[:160]}")

    jar_login2 = http.cookiejar.CookieJar()
    r = login(jar_login2, ADMIN_USER, ADMIN_PASS, totp=totp_code(totp_secret), ua="DWZ-AdminSec login-with-totp " + SUFFIX)
    check("携带正确动态验证码可登录", r.status == 200, f"{r.status} {r.text()[:160]}")

    # 开启高风险操作二次验证策略
    r = admin_req("GET", "/admin/api/configs", jar=jar_primary)
    configs = r.data() if isinstance(r.data(), list) else (r.data().get("list") or [])
    for c in configs:
        if c.get("config_key") == "site.name":
            old_site_name = c.get("config_value") or ""
    check("读取系统配置（获取站点名称原值）", r.status == 200 and bool(configs), f"{r.status}")

    r = admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
        "configs": [{"config_key": "security.admin_step_up", "config_value": "true"}]
    })
    policy_enabled = r.status == 200
    check("绑定动态口令后开启高风险操作二次验证策略", r.status == 200, f"{r.status} {r.text()[:160]}")

    new_site_name = "安全验证 " + SUFFIX
    r = admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
        "configs": [{"config_key": "site.name", "config_value": new_site_name}]
    })
    check("策略开启后未二次验证的敏感保存返回 428 + step_up_required", r.status == 428 and r.data().get("step_up_required") is True, f"{r.status} {r.text()[:200]}")

    r = admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
        "configs": [{"config_key": "site.name", "config_value": new_site_name}]
    }, step_up="not-a-valid-stepup-token")
    check("无效的二次验证凭据被拒绝", r.status == 428, f"{r.status} {r.text()[:160]}")

    r = admin_req("POST", "/admin/api/auth/step-up", jar=jar_primary, body={"code": wrong_code(totp_secret)})
    check("二次验证接口拒绝错误的动态验证码", r.status == 400, f"{r.status} {r.text()[:160]}")

    r = admin_req("POST", "/admin/api/auth/step-up", jar=jar_primary, body={"code": totp_code(totp_secret)})
    stepup_token = r.data().get("step_up_token") or ""
    expires_in = r.data().get("expires_in") or 0
    check("二次验证通过并签发短期凭据", r.status == 200 and bool(stepup_token) and expires_in == 600, f"{r.status} {r.text()[:160]}")

    r = admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
        "configs": [{"config_key": "site.name", "config_value": new_site_name}]
    }, step_up=stepup_token)
    check("携带二次验证凭据后敏感保存成功", r.status == 200, f"{r.status} {r.text()[:160]}")

    # 策略开启期间禁止关闭动态口令（避免自锁）
    r = admin_req("DELETE", "/admin/api/auth/totp", jar=jar_primary, body={"code": totp_code(totp_secret)})
    check("策略开启期间禁止关闭动态口令", r.status == 422, f"{r.status} {r.text()[:160]}")

    # 删除临时管理员同样受保护：无凭据 428，带凭据成功
    r = admin_req("DELETE", f"/admin/api/users/{created_user_id}", jar=jar_primary)
    check("策略开启后未二次验证的删除操作返回 428", r.status == 428 and r.data().get("step_up_required") is True, f"{r.status} {r.text()[:160]}")
    r = admin_req("DELETE", f"/admin/api/users/{created_user_id}", jar=jar_primary, step_up=stepup_token)
    if r.status == 200:
        created_user_id = 0
    check("携带二次验证凭据后删除临时管理员成功", r.status == 200, f"{r.status} {r.text()[:160]}")

    # 关闭策略（本身也需要凭据）→ 恢复站点名称 → 关闭动态口令
    r = admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
        "configs": [{"config_key": "security.admin_step_up", "config_value": "false"}]
    }, step_up=stepup_token)
    if r.status == 200:
        policy_enabled = False
    check("携带凭据可关闭高风险操作二次验证策略", r.status == 200, f"{r.status} {r.text()[:160]}")

    if old_site_name:
        r = admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
            "configs": [{"config_key": "site.name", "config_value": old_site_name}]
        })
        check("策略关闭后恢复站点名称无需二次验证", r.status == 200, f"{r.status} {r.text()[:160]}")

    r = admin_req("DELETE", "/admin/api/auth/totp", jar=jar_primary, body={"code": totp_code(totp_secret)})
    if r.status == 200:
        totp_secret = ""
    check("策略关闭后输入动态码可关闭当前账号两步验证", r.status == 200, f"{r.status} {r.text()[:160]}")

finally:
    # 尽力清理，避免影响后续套件（浏览器 E2E 以密码登录管理员）。
    try:
        if policy_enabled and totp_secret:
            code = totp_code(totp_secret)
            sr = admin_req("POST", "/admin/api/auth/step-up", jar=jar_primary, body={"code": code})
            tok = sr.data().get("step_up_token") or ""
            headers_tok = tok if tok else ""
            admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
                "configs": [{"config_key": "security.admin_step_up", "config_value": "false"}]
            }, step_up=headers_tok)
        if totp_secret:
            admin_req("DELETE", "/admin/api/auth/totp", jar=jar_primary, body={"code": totp_code(totp_secret)})
        if created_user_id:
            admin_req("DELETE", f"/admin/api/users/{created_user_id}", jar=jar_primary)
        if old_site_name and policy_enabled is False:
            admin_req("PUT", "/admin/api/configs", jar=jar_primary, body={
                "configs": [{"config_key": "site.name", "config_value": old_site_name}]
            })
    except Exception:
        pass

print("SUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
