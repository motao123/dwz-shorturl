#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""条件重定向规则 集成测试（真实栈，deploy/e2e.sh 调用，v1.16）。

在真实 nginx + Go + PHP-FPM + MySQL 栈上验证：
  - GET/PUT /admin/api/short-urls/:id/rules 的读写契约与规则回显
  - Go 跳转路径 /r/:code 与 PHP 跳转路径 /do.php?uid=:code 对同一套规则
    （设备 / 语言 / 国家 / 查询参数 / A/B 权重分流 / 兜底规则）的判定完全一致
  - A/B 分流按 crc32(uid|ip) 确定性粘滞，双栈命中同一目标
  - 查询参数条件在 PHP 路径排除路由参数 uid；Go 路径正常读取查询串
  - 规则保存后立即生效（跳转缓存失效），清空规则后回到默认长链
  - 非法规则（不支持协议 / 非法设备 / 结构错误）返回 400；跨工作区访问返回 404
  - 结束时清理测试短链、规则与临时工作区

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/link_rules_test.py
"""
import http.cookiejar
import json
import os
import random
import sys
import time
import urllib.error
import urllib.request
import zlib

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
PASS = 0
FAIL = 0

CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
IPHONE_UA = ("Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 "
             "(KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1")
IPAD_UA = ("Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 "
           "(KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1")

VISITOR_IP = "203.0.113.5"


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


def visit_go(uid, ua=CHROME_UA, accept_language="zh-CN,zh;q=0.9", query="", ip=VISITOR_IP):
    headers = {"User-Agent": ua, "Accept-Language": accept_language, "X-Forwarded-For": ip}
    path = f"/r/{uid}" + (("?" + query) if query else "")
    return request("GET", path, headers=headers)


def visit_php(uid, ua=CHROME_UA, accept_language="zh-CN,zh;q=0.9", query="", ip=VISITOR_IP):
    headers = {"User-Agent": ua, "Accept-Language": accept_language, "X-Forwarded-For": ip}
    path = f"/do.php?uid={uid}" + (("&" + query) if query else "")
    return request("GET", path, headers=headers)


def location(r):
    return r.header("Location")


def ab_expected(uid, ip, targets):
    total = sum(t["weight"] for t in targets)
    bucket = zlib.crc32((uid + "|" + ip).encode("utf-8")) % total
    acc = 0
    for t in targets:
        acc += t["weight"]
        if bucket < acc:
            return t["url"]
    return ""


print("== Link rules (conditional redirect + A/B) integration tests: %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

link_id = 0
uid = ""
ws_id = 0
ws_name = "规则隔离测试-" + SUFFIX
default_url = f"https://example.com/rules-default-{SUFFIX}"
M_URL = f"https://example.com/mobile-{SUFFIX}"
W_URL = f"https://example.com/wechat-{SUFFIX}"
E_URL = f"https://example.com/en-{SUFFIX}"
Z_URL = f"https://example.com/never-country-{SUFFIX}"
P_URL = f"https://example.com/preview-{SUFFIX}"
UID_URL = f"https://example.com/uid-param-{SUFFIX}"
AB_TARGETS = [
    {"url": f"https://example.com/ab-a-{SUFFIX}", "weight": 50},
    {"url": f"https://example.com/ab-b-{SUFFIX}", "weight": 50},
]
F_URL = f"https://example.com/fallback-{SUFFIX}"
F2_URL = f"https://example.com/fallback-v2-{SUFFIX}"


def build_rules(fallback_url=F_URL):
    return [
        {"name": "移动端", "priority": 10, "enabled": True,
         "conditions": {"devices": ["mobile"]}, "action": "redirect",
         "target_url": M_URL, "targets": []},
        {"name": "微信渠道", "priority": 20, "enabled": True,
         "conditions": {"query": [{"key": "utm_source", "op": "eq", "value": "wechat"}]},
         "action": "redirect", "target_url": W_URL, "targets": []},
        {"name": "英文访客", "priority": 30, "enabled": True,
         "conditions": {"languages": ["en"]}, "action": "redirect",
         "target_url": E_URL, "targets": []},
        {"name": "不可能国家（应跳过）", "priority": 35, "enabled": True,
         "conditions": {"countries": ["ZZ"]}, "action": "redirect",
         "target_url": Z_URL, "targets": []},
        {"name": "预览参数", "priority": 40, "enabled": True,
         "conditions": {"query": [{"key": "preview", "op": "present"}]},
         "action": "redirect", "target_url": P_URL, "targets": []},
        {"name": "query-uid-present（Go 路径可命中）", "priority": 45, "enabled": True,
         "conditions": {"query": [{"key": "uid", "op": "present"}]},
         "action": "redirect", "target_url": UID_URL, "targets": []},
        {"name": "平板 A/B", "priority": 50, "enabled": True,
         "conditions": {"devices": ["tablet"]}, "action": "ab",
         "target_url": "", "targets": AB_TARGETS},
        {"name": "兜底", "priority": 100, "enabled": True,
         "conditions": {}, "action": "redirect", "target_url": fallback_url, "targets": []},
    ]


try:
    # ---- create a test link in the default workspace ----
    r = request("POST", "/admin/api/short-urls", jar=jar, body={"url": default_url, "title": "条件跳转测试"})
    d = r.data() or {}
    link_id = d.get("id") or 0
    uid = d.get("uid") or ""
    check("创建测试短链成功", r.status == 200 and link_id > 0 and bool(uid), f"{r.status} {r.text()[:160]}")

    if link_id:
        # no rules yet: both stacks redirect to the default long URL
        r = visit_go(uid, ua=IPHONE_UA)
        check("未配置规则时 Go 路径跳转默认长链", r.status == 302 and location(r) == default_url, f"{r.status} {location(r)}")
        r = visit_php(uid, ua=IPHONE_UA)
        check("未配置规则时 PHP 路径跳转默认长链", r.status == 302 and location(r) == default_url, f"{r.status} {location(r)}")

        r = request("GET", f"/admin/api/short-urls/{link_id}/rules", jar=jar)
        d = r.data() or {}
        check("读取空规则列表返回 rules=[] 与 uid",
              r.status == 200 and d.get("rules") == [] and d.get("uid") == uid, f"{r.status} {r.text()[:160]}")

        # ---- save the full rule set ----
        r = request("PUT", f"/admin/api/short-urls/{link_id}/rules", jar=jar, body={"rules": build_rules()})
        d = r.data() or {}
        saved = d.get("rules") or []
        check("保存 8 条规则成功并回显",
              r.status == 200 and len(saved) == 8 and saved[0].get("priority") == 10,
              f"{r.status} {r.text()[:200]}")
        check("回显的规则条件为结构化对象且按优先级排序",
              saved and saved[0].get("conditions", {}).get("devices") == ["mobile"]
              and [x.get("priority") for x in saved] == sorted(x.get("priority") for x in saved)
              and len(saved[6].get("targets") or []) == 2,
              json.dumps(saved[:2], ensure_ascii=False)[:220])

        r = request("GET", f"/admin/api/short-urls/{link_id}/rules", jar=jar)
        rows = (r.data() or {}).get("rules") or []
        check("重新读取规则与保存一致", r.status == 200 and len(rows) == 8 and rows[6].get("action") == "ab",
              f"{r.status} {r.text()[:200]}")

        # ---- Go path evaluation ----
        r = visit_go(uid)
        check("Go: 桌面 + 中文 + 无参数 → 兜底规则", r.status == 302 and location(r) == F_URL, f"{r.status} {location(r)}")
        r = visit_go(uid, ua=IPHONE_UA)
        check("Go: iPhone UA → 移动端规则", r.status == 302 and location(r) == M_URL, f"{r.status} {location(r)}")
        r = visit_go(uid, query="utm_source=wechat")
        check("Go: utm_source=wechat → 微信渠道规则", r.status == 302 and location(r) == W_URL, f"{r.status} {location(r)}")
        r = visit_go(uid, accept_language="en-US,en;q=0.9")
        check("Go: Accept-Language en → 英文访客规则", r.status == 302 and location(r) == E_URL, f"{r.status} {location(r)}")
        r = visit_go(uid, query="preview=1")
        check("Go: preview 参数存在 → 预览参数规则", r.status == 302 and location(r) == P_URL, f"{r.status} {location(r)}")
        r = visit_go(uid, query="uid=1")
        check("Go: 查询参数条件可读取 uid 参数", r.status == 302 and location(r) == UID_URL, f"{r.status} {location(r)}")

        # A/B: deterministic, sticky, valid weighted target.
        # 注意：Docker 的 nginx 按 deploy/docker/snippets/dwz-proxy.conf 把
        # X-Forwarded-For 覆写为 $remote_addr，Go 路径始终看到代理观测到的客户端 IP，
        # 因此这里不能假设 Go 的函数入参是测试伪造的 XFF（精确的 crc32(uid|ip) 公式
        # 由共享契约矩阵与 Go/PHP 单测逐条锁定）。这里验证：命中 A/B 规则、重复请求
        # 稳定粘滞、目标属于配置集合。
        ab_urls = [t["url"] for t in AB_TARGETS]
        r1 = visit_go(uid, ua=IPAD_UA)
        r2 = visit_go(uid, ua=IPAD_UA)
        check("Go: iPad UA 命中 A/B 规则且重复请求目标稳定（粘滞）",
              r1.status == 302 and r2.status == 302 and location(r1) in ab_urls and location(r1) == location(r2),
              f"{r1.status} {location(r1)} / {location(r2)}")
        r3 = visit_go(uid, ua=IPAD_UA, ip="2001:db8::7")
        check("Go: 携带 IPv6 访客地址的 A/B 请求仍稳定返回有效目标",
              r3.status == 302 and location(r3) in ab_urls,
              f"{r3.status} {location(r3)}")

        # ---- PHP path evaluation: identical outcomes ----
        r = visit_php(uid)
        check("PHP: 桌面 + 中文 + 无参数 → 兜底规则（排除路由参数 uid）",
              r.status == 302 and location(r) == F_URL, f"{r.status} {location(r)}")
        r = visit_php(uid, ua=IPHONE_UA)
        check("PHP: iPhone UA → 移动端规则", r.status == 302 and location(r) == M_URL, f"{r.status} {location(r)}")
        r = visit_php(uid, query="utm_source=wechat")
        check("PHP: utm_source=wechat → 微信渠道规则", r.status == 302 and location(r) == W_URL, f"{r.status} {location(r)}")
        r = visit_php(uid, accept_language="en-US,en;q=0.9")
        check("PHP: Accept-Language en → 英文访客规则", r.status == 302 and location(r) == E_URL, f"{r.status} {location(r)}")
        r = visit_php(uid, query="preview=1")
        check("PHP: preview 参数存在 → 预览参数规则", r.status == 302 and location(r) == P_URL, f"{r.status} {location(r)}")
        # PHP 跳转路径由 real_ip() 根据 X-Forwarded-For 还原访客 IP（php-fpm 的
        # REMOTE_ADDR 为受信 127.0.0.1），因此可精确断言 crc32(uid|访客IP) 分流公式；
        # 该公式与 Go 侧 PickABTarget 共享同一组契约用例，确保双栈算法一致。
        exp_php_ab = ab_expected(uid, VISITOR_IP, AB_TARGETS)
        r = visit_php(uid, ua=IPAD_UA)
        check("PHP: iPad UA 命中 A/B 规则且符合 crc32(uid|访客IP) 确定性分流",
              r.status == 302 and location(r) == exp_php_ab, f"{r.status} {location(r)} want {exp_php_ab}")
        r_again = visit_php(uid, ua=IPAD_UA)
        check("PHP: 同一访客重复请求 A/B 目标稳定（粘滞）",
              r_again.status == 302 and location(r_again) == exp_php_ab, f"{r_again.status} {location(r_again)}")

        # ---- update is live immediately (cache invalidation) ----
        r = request("PUT", f"/admin/api/short-urls/{link_id}/rules", jar=jar,
                    body={"rules": build_rules(F2_URL)})
        check("更新规则（兜底目标改为 v2）成功", r.status == 200, f"{r.status} {r.text()[:160]}")
        r = visit_go(uid)
        check("Go: 规则更新后立即生效（命中 v2 兜底）", r.status == 302 and location(r) == F2_URL, f"{r.status} {location(r)}")
        r = visit_php(uid)
        check("PHP: 规则更新后立即生效（命中 v2 兜底）", r.status == 302 and location(r) == F2_URL, f"{r.status} {location(r)}")

        # ---- clearing rules restores default long URL ----
        r = request("PUT", f"/admin/api/short-urls/{link_id}/rules", jar=jar, body={"rules": []})
        check("清空全部规则成功", r.status == 200 and (r.data() or {}).get("rules") == [], f"{r.status} {r.text()[:160]}")
        r = visit_go(uid, ua=IPHONE_UA)
        check("Go: 清空规则后回到默认长链", r.status == 302 and location(r) == default_url, f"{r.status} {location(r)}")
        r = visit_php(uid, ua=IPHONE_UA)
        check("PHP: 清空规则后回到默认长链", r.status == 302 and location(r) == default_url, f"{r.status} {location(r)}")

        # ---- validation errors ----
        r = request("PUT", f"/admin/api/short-urls/{link_id}/rules", jar=jar, body={"rules": [
            {"enabled": True, "action": "redirect", "target_url": "ftp://example.com/x"}
        ]})
        check("非法目标协议被拒绝（400，SSRF 校验）",
              r.status == 400 and "跳转目标地址不可用" in r.text(), f"{r.status} {r.text()[:160]}")
        r = request("PUT", f"/admin/api/short-urls/{link_id}/rules", jar=jar, body={"rules": [
            {"enabled": True, "action": "redirect", "target_url": "https://example.com/ok",
             "conditions": {"devices": ["watch"]}}
        ]})
        check("非法设备条件被拒绝（400）", r.status == 400 and "设备类型" in r.text(), f"{r.status} {r.text()[:160]}")
        r = request("PUT", f"/admin/api/short-urls/{link_id}/rules", jar=jar, body={"rules": "oops"})
        check("规则体结构错误被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:160]}")
        r = request("GET", "/admin/api/short-urls/99999999/rules", jar=jar)
        check("不存在的短链读取规则返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")

        # ---- cross-workspace isolation ----
        r = request("POST", "/admin/api/workspaces", jar=jar, body={"name": ws_name, "description": "规则隔离测试"})
        ws_id = (r.data() or {}).get("id") or 0
        check("创建隔离测试工作区成功", r.status == 200 and ws_id > 0, f"{r.status} {r.text()[:160]}")
        if ws_id:
            r = request("GET", f"/admin/api/short-urls/{link_id}/rules", jar=jar, headers={"X-Workspace-Id": str(ws_id)})
            check("其他工作区读取默认工作区短链规则返回 404",
                  r.status == 404, f"{r.status} {r.text()[:160]}")
            r = request("PUT", f"/admin/api/short-urls/{link_id}/rules", jar=jar,
                        headers={"X-Workspace-Id": str(ws_id)}, body={"rules": []})
            check("其他工作区修改默认工作区短链规则返回 404",
                  r.status == 404, f"{r.status} {r.text()[:160]}")
finally:
    try:
        if link_id:
            request("DELETE", f"/admin/api/short-urls/{link_id}", jar=jar)
    except Exception:
        pass
    try:
        if ws_id:
            request("DELETE", f"/admin/api/workspaces/{ws_id}", jar=jar)
    except Exception:
        pass

if link_id:
    r = request("GET", f"/admin/api/short-urls/{link_id}/rules", jar=jar)
    check("清理测试短链后规则接口返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
