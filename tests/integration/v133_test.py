#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v1.33 短信验证码注册 + 注册开关集成测试（真实栈，deploy/e2e.sh 调用）。

覆盖：
  - 配置目录存在「短信服务」「注册方式」配置项与默认值
  - member.php bootstrap 下发 registration_enabled / registration_mode / sms_available / sms_cooldown
  - 关闭注册开关：前台注册被拒（10030）、bootstrap 反映
  - 注册方式：email（默认）/ both / phone；强制手机号但短信未配置时的拒绝路径
  - 短信服务未配置（缺账号密码）时 send_sms_code 被拒
  - 短信配置齐全但网关不可达时，send_sms_code 返回 502（确认真的调用了短信网关，不会误发）
  - 手机号格式校验、密码掩码回显、测试后恢复默认注册设置

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v133_test.py
"""
import http.cookiejar
import json
import os
import random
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
        return (self.json or {}).get("data") if isinstance(self.json, dict) else None

    def result(self):
        if isinstance(self.json, dict):
            return self.json.get("result")
        return None


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def opener(jar=None):
    handlers = [NoRedirect()]
    if jar is not None:
        handlers.append(urllib.request.HTTPCookieProcessor(jar))
    return urllib.request.build_opener(*handlers)


def request(method, path, body=None, headers=None, jar=None):
    url = path if path.startswith("http") else BASE + path
    hdrs = dict(headers or {})
    hdrs.setdefault("User-Agent", BROWSER_UA)
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with opener(jar).open(req, timeout=40) as r:
            return Resp(r.status, dict(r.headers.items()), r.read())
    except urllib.error.HTTPError as e:
        return Resp(e.code, dict(e.headers.items()), e.read())
    except Exception as e:
        return Resp(0, {}, str(e).encode("utf-8"))


def member_call(jar, form):
    data = urllib.parse.urlencode(form).encode("utf-8")
    req = urllib.request.Request(BASE + "/member.php", data=data, headers={
        "User-Agent": BROWSER_UA,
        "Content-Type": "application/x-www-form-urlencoded",
    }, method="POST")
    try:
        with opener(jar).open(req, timeout=30) as r:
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


def set_configs(auth, kv):
    return request("PUT", "/admin/api/configs", headers=auth, body={
        "configs": [{"config_key": k, "config_value": str(v)} for k, v in kv.items()]
    })


print("== SMS verification registration integration tests (v1.33): %s ==" % BASE)

r = request("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS})
token = ((r.json or {}).get("data") or {}).get("access_token") or ""
auth = {"Authorization": "Bearer " + token}
check("管理员登录", r.status == 200 and bool(token), f"{r.status} {r.text()[:140]}")

# --- config catalog seeds ---
r = request("GET", "/admin/api/configs", headers=auth)
arr = r.data() or []
if isinstance(arr, dict):
    arr = arr.get("list") or arr.get("configs") or []
cfg = {c.get("config_key"): c.get("config_value") for c in arr if isinstance(c, dict)}
sms_keys = ["sms.enabled", "sms.api_url", "sms.account", "sms.password", "sms.sign",
            "sms.template", "sms.code_ttl", "sms.send_interval", "sms.daily_limit",
            "sms.global_daily_limit"]
reg_keys = ["member.registration_enabled", "member.registration_mode"]
missing = [k for k in sms_keys + reg_keys if k not in cfg]
check("配置目录包含短信与注册方式配置项（12 项）", not missing, missing)
check("注册默认值：开放注册 / 仅邮箱", cfg.get("member.registration_enabled") == "true"
      and cfg.get("member.registration_mode") == "email",
      (cfg.get("member.registration_enabled"), cfg.get("member.registration_mode")))
check("短信默认关闭且指向 0654 通道3 接口",
      cfg.get("sms.enabled") == "false" and "ffsms.0654.cn" in (cfg.get("sms.api_url") or ""),
      (cfg.get("sms.enabled"), cfg.get("sms.api_url")))
check("全站每日短信预算默认 500 条", cfg.get("sms.global_daily_limit") == "500",
      cfg.get("sms.global_daily_limit"))

jar = http.cookiejar.CookieJar()
boot = member_call(jar, {})
bd = boot.data() or {}
check("bootstrap 返回注册设置字段", boot.status == 200 and bd.get("registration_enabled") is True
      and bd.get("registration_mode") == "email" and bd.get("sms_available") is False
      and bd.get("sms_cooldown") == 60, bd)
csrf = bd.get("csrf") or ""

try:
    # --- 1) registration switch off ---
    r = set_configs(auth, {"member.registration_enabled": "false"})
    check("关闭注册开关保存成功", r.status == 200 and (r.json or {}).get("code") == 0, r.text()[:140])
    boot = member_call(jar, {})
    bd = boot.data() or {}
    csrf = bd.get("csrf") or csrf
    check("关闭后 bootstrap 反映 registration_enabled=false", bd.get("registration_enabled") is False, bd)
    r = member_call(jar, {"action": "register", "csrf": csrf, "agree": "1", "username": "v133closed" + SUFFIX,
                          "email": "v133closed%s@example.com" % SUFFIX, "password": "Passw0rd123"})
    check("关闭注册后注册被拒（403 / 10030）", r.status == 403 and r.result() == 10030
          and "关闭" in r.text(), f"{r.status} {r.text()[:160]}")
    r = member_call(jar, {"action": "send_sms_code", "csrf": csrf, "phone": "13800138000"})
    check("关闭注册后发送验证码同样被拒（403 / 10030）", r.status == 403 and r.result() == 10030,
          f"{r.status} {r.text()[:160]}")

    # --- 2) reopen: default email registration still works ---
    r = set_configs(auth, {"member.registration_enabled": "true"})
    check("重新开启注册", r.status == 200, r.text()[:120])
    jar2 = http.cookiejar.CookieJar()
    boot = member_call(jar2, {})
    csrf2 = (boot.data() or {}).get("csrf") or ""
    uname = "v133mail" + SUFFIX
    r = member_call(jar2, {"action": "register", "csrf": csrf2, "agree": "1", "username": uname,
                           "email": uname + "@example.com", "password": "Passw0rd123"})
    check("默认（仅邮箱）注册成功", r.status == 200 and r.result() == 1, f"{r.status} {r.text()[:160]}")

    # --- 3) mode=phone without SMS configured must be refused at save time ---
    # v1.34 配置保存联检：强制手机号注册前必须先完整启用短信服务；否则保存
    # 成功会把所有新注册挡在不可用的必填表单上。旧的运行时 422 断言不再可
    # 达，这里改为验证 400 + 不落库。
    r = set_configs(auth, {"member.registration_mode": "phone"})
    check("短信未配置时保存强制手机号模式被拒（400）",
          r.status == 400 and "短信" in r.text(), f"{r.status} {r.text()[:200]}")
    jar3 = http.cookiejar.CookieJar()
    boot = member_call(jar3, {})
    bd = boot.data() or {}
    check("保存被拒后注册方式仍为仅邮箱",
          bd.get("registration_mode") == "email" and bd.get("sms_available") is False, bd)

    # --- 4) mode=both: email registration keeps working; sms still not configured ---
    set_configs(auth, {"member.registration_mode": "both"})
    jar4 = http.cookiejar.CookieJar()
    boot = member_call(jar4, {})
    bd = boot.data() or {}
    csrf4 = bd.get("csrf") or ""
    check("both 模式 bootstrap", bd.get("registration_mode") == "both", bd)
    r = member_call(jar4, {"action": "send_sms_code", "csrf": csrf4, "phone": "13800138000"})
    check("both 模式但短信未配置：发送验证码被拒（422 / 10031）",
          r.status == 422 and r.result() == 10031, f"{r.status} {r.text()[:160]}")
    uname2 = "v133bothmail" + SUFFIX
    r = member_call(jar4, {"action": "register", "csrf": csrf4, "agree": "1", "username": uname2,
                           "email": uname2 + "@example.com", "password": "Passw0rd123"})
    check("both 模式下邮箱注册仍成功（不传手机号）", r.status == 200 and r.result() == 1,
          f"{r.status} {r.text()[:160]}")
    r = member_call(jar4, {"action": "register", "csrf": csrf4, "agree": "1", "username": "v133bothphone" + SUFFIX,
                           "password": "Passw0rd123", "phone": "13800138000", "sms_code": "123456",
                           "register_type": "phone"})
    check("both 模式手机号注册在短信未配置时被拒（422 / 10031）",
          r.status == 422 and r.result() == 10031, f"{r.status} {r.text()[:160]}")

    # --- 5) SMS configured but gateway unreachable: no real SMS is sent ---
    r = set_configs(auth, {
        "sms.enabled": "true",
        "sms.account": "v133-acct",
        "sms.password": "v133-secret",
        "sms.api_url": "http://127.0.0.1:1/api/v1/send",
        "sms.sign": "短网址",
    })
    check("写入短信配置成功", r.status == 200, r.text()[:140])
    r = set_configs(auth, {"member.registration_mode": "phone"})
    check("短信启用后保存强制手机号模式成功", r.status == 200, r.text()[:140])
    r = set_configs(auth, {"member.registration_mode": "both"})
    check("恢复 both 模式用于后续网关失败断言", r.status == 200, r.text()[:140])
    r = request("GET", "/admin/api/configs", headers=auth)
    arr = r.data() or []
    if isinstance(arr, dict):
        arr = arr.get("list") or arr.get("configs") or []
    after = {c.get("config_key"): c.get("config_value") for c in arr if isinstance(c, dict)}
    check("短信密码读取时掩码显示", after.get("sms.password") == "******", after.get("sms.password"))
    boot = member_call(jar4, {})
    bd = boot.data() or {}
    csrf4 = bd.get("csrf") or csrf4
    check("短信配置齐全后 sms_available=true", bd.get("sms_available") is True, bd)

    r = member_call(jar4, {"action": "send_sms_code", "csrf": csrf4, "phone": "12345"})
    check("非法手机号被拒（400 / 10032）", r.status == 400 and r.result() == 10032,
          f"{r.status} {r.text()[:160]}")
    r = member_call(jar4, {"action": "send_sms_code", "csrf": csrf4, "phone": "13800138000"})
    check("网关不可达时发送验证码返回 502 且不误报成功",
          r.status == 502 and r.result() == 10010, f"{r.status} {r.text()[:200]}")

    # phone mode with sms configured but gateway down: register without code fails on code check
    r = set_configs(auth, {"member.registration_mode": "phone"})
    check("网关不可达前保存 phone 模式成功", r.status == 200, r.text()[:140])
    jar5 = http.cookiejar.CookieJar()
    boot = member_call(jar5, {})
    csrf5 = (boot.data() or {}).get("csrf") or ""
    r = member_call(jar5, {"action": "register", "csrf": csrf5, "agree": "1", "username": "v133phone2" + SUFFIX,
                           "password": "Passw0rd123", "phone": "13800138000", "sms_code": ""})
    check("手机号注册缺少验证码被拒（400 / 10034）",
          r.status == 400 and r.result() == 10034, f"{r.status} {r.text()[:160]}")
    r = member_call(jar5, {"action": "register", "csrf": csrf5, "agree": "1", "username": "v133phone2" + SUFFIX,
                           "password": "Passw0rd123", "phone": "13800138000", "sms_code": "654321"})
    check("未收到验证码（未发送成功）时注册被拒（400 / 10034）",
          r.status == 400 and r.result() == 10034, f"{r.status} {r.text()[:160]}")
finally:
    # restore defaults so later suites see the original registration behaviour
    rr = set_configs(auth, {
        "member.registration_enabled": "true",
        "member.registration_mode": "email",
        "sms.enabled": "false",
        "sms.api_url": "https://ffsms.0654.cn/api/v1/send",
    })
    boot = member_call(http.cookiejar.CookieJar(), {})
    bd = boot.data() or {}
    check("收尾恢复默认注册设置（开放 / 仅邮箱 / 短信关闭）",
          rr.status == 200 and bd.get("registration_enabled") is True
          and bd.get("registration_mode") == "email" and bd.get("sms_available") is False, bd)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
if FAIL:
    sys.exit(1)
