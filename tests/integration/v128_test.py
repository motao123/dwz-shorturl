#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""多段短码与额外路径转发集成测试（真实栈，deploy/e2e.sh 调用，v1.28）。

覆盖：
  - 多段短码：管理台创建 2 段 / 3 段短码，根路径与 /r/ 双路径 302，do.php 同样可用；
    超过 3 段、段过短、首段保留路径、段以连字符开头等被拒绝
  - 额外路径转发：forward_path 开启后 /<短码>/<额外路径> 追加到目标（保留目标查询串），
    与 forward_query 叠加；精确多段短码优先于前缀转发；未开启时额外路径 404；
    管理台 PUT 三态开关生效
  - 多段短码 + 访问密码：解锁 Cookie 名称含 ~ 且解锁后 302
  - 会员端：创建多段短码 + forward_path、列表回显、PUT 关闭后额外路径 404，精确短码仍 302
  - 导入预览：多段短码可导入、4 段短码逐行报错、正式导入后可跳转
  - 结束时清理测试短链

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v128_test.py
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

CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/604.1")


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

    def data(self):
        return (self.json or {}).get("data")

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


def request(method, path, jar=None, body=None, form=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = dict(headers or {})
    hdrs.setdefault("User-Agent", CHROME_UA)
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


def register_member(tag):
    jar = http.cookiejar.CookieJar()
    r = request("GET", "/member.php", jar=jar)
    csrf = ((r.json or {}).get("data") or {}).get("csrf") or ""
    username = ("m28" + tag + SUFFIX)[:28]
    r = request("POST", "/member.php", jar=jar, form={
        "action": "register", "csrf": csrf, "agree": "1",
        "username": username, "email": username + "@example.com", "password": "Passw0rd!123",
    })
    return jar, username, r


print("== Multi-segment short codes & extra path forwarding integration tests (v1.28): %s ==" % BASE)

admin_jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=admin_jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

created_ids = []
member_link_ids = []
mjar = None
try:
    # ============================================================
    # 1) 多段短码：2 段 / 3 段创建与双路径跳转
    # ============================================================
    code2 = "seg/" + SUFFIX
    target2 = f"https://example.com/v128-two-{SUFFIX}"
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": target2, "title": "v128 两段短码", "custom": code2})
    d = r.data() or {}
    if d.get("id"):
        created_ids.append(d["id"])
    check("管理台创建：两段短码 seg/xxxxxx 创建成功",
          r.status == 200 and d.get("uid") == code2 and d.get("short_url", "").endswith("/" + code2),
          f"{r.status} {r.text()[:220]}")
    r = request("GET", "/" + code2)
    check("根路径 /<两段短码> 302 到目标",
          r.status == 302 and r.header("Location") == target2, f"{r.status} {r.header('Location')}")
    r = request("GET", "/r/" + code2)
    check("/r/<两段短码> 302 到目标",
          r.status == 302 and r.header("Location") == target2, f"{r.status} {r.header('Location')}")
    r = request("GET", "/do.php?uid=" + urllib.parse.quote(code2))
    check("do.php?uid=<两段短码> 302 到目标",
          r.status == 302 and r.header("Location") == target2, f"{r.status} {r.header('Location')}")

    code3 = "sale/" + SUFFIX + "/launch"
    target3 = f"https://example.com/v128-three-{SUFFIX}"
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": target3, "title": "v128 三段短码", "custom": code3})
    d = r.data() or {}
    if d.get("id"):
        created_ids.append(d["id"])
    check("管理台创建：三段短码 sale/xxxxxx/launch 创建成功",
          r.status == 200 and d.get("uid") == code3, f"{r.status} {r.text()[:220]}")
    r = request("GET", "/" + code3)
    check("根路径 /<三段短码> 302 到目标",
          r.status == 302 and r.header("Location") == target3, f"{r.status} {r.header('Location')}")

    # 非法与保留
    for label, code, keyword in [
        ("4 段短码", "abc/def/ghi/jkl", "1-3 段"),
        ("段过短（promo/x）", "promo/x", "格式"),
        ("首段为保留路径 admin/promo", "admin/promo", "保留路径"),
        ("首段为保留路径 member/xxxxxx", "member/" + SUFFIX, "保留路径"),
        ("段以连字符开头", "promo/-abc", "格式"),
        ("空段 promo//2026", "promo//2026", "格式"),
    ]:
        r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
            "url": f"https://example.com/v128-bad-{abs(hash(label))}-{SUFFIX}", "custom": code})
        check(f"管理台创建：{label} 被拒绝（400 且提示 {keyword}）",
              r.status == 400 and keyword in r.text(), f"{r.status} {r.text()[:160]}")

    # 根路径非法短码不进入跳转
    r = request("GET", "/" + "abcdefghijklmnopq/2026")
    check("根路径段过长非法短码 404（不进入跳转）", r.status == 404, f"{r.status}")

    # ============================================================
    # 2) 额外路径转发 forward_path
    # ============================================================
    fw = "fw" + SUFFIX
    fw_target = f"https://example.com/v128-fw-{SUFFIX}/base?x=1"
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": fw_target, "title": "v128 路径转发", "custom": fw, "forward_path": True})
    d = r.data() or {}
    fw_id = d.get("id") or 0
    if fw_id:
        created_ids.append(fw_id)
    check("管理台创建：forward_path 开启并回显",
          r.status == 200 and d.get("uid") == fw and d.get("forward_path") is True,
          f"{r.status} {r.text()[:220]}")
    base_fw = f"https://example.com/v128-fw-{SUFFIX}/base"
    r = request("GET", f"/{fw}")
    check("未带额外路径时保持原目标（含目标查询串）",
          r.status == 302 and r.header("Location") == fw_target, f"{r.status} {r.header('Location')}")
    r = request("GET", f"/{fw}/docs/guide.html")
    check("额外路径 /<短码>/docs/guide.html 追加到目标并保留目标查询串",
          r.status == 302 and r.header("Location") == f"{base_fw}/docs/guide.html?x=1",
          f"{r.status} {r.header('Location')}")
    r = request("GET", f"/r/{fw}/docs/guide.html")
    check("/r/<短码>/docs/guide.html 同样转发额外路径",
          r.status == 302 and r.header("Location") == f"{base_fw}/docs/guide.html?x=1",
          f"{r.status} {r.header('Location')}")
    r = request("GET", f"/{fw}/docs?utm_source=wx")
    check("未开启 forward_query 时访客查询串不并入目标",
          r.status == 302 and r.header("Location") == f"{base_fw}/docs?x=1",
          f"{r.status} {r.header('Location')}")

    fwq = "fq" + SUFFIX
    fwq_target = f"https://example.com/v128-fwq-{SUFFIX}"
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": fwq_target, "title": "v128 路径转发+查询透传", "custom": fwq,
        "forward_path": True, "forward_query": True})
    d = r.data() or {}
    if d.get("id"):
        created_ids.append(d["id"])
    check("管理台创建：forward_path 与 forward_query 同时开启",
          r.status == 200 and d.get("forward_path") is True and d.get("forward_query") is True,
          f"{r.status} {r.text()[:200]}")
    r = request("GET", f"/{fwq}/docs/guide?utm_source=wx&keep=1")
    loc = r.header("Location")
    check("额外路径与查询透传叠加：路径追加后合并访客查询串",
          r.status == 302 and loc.startswith(fwq_target + "/docs/guide?") and "utm_source=wx" in loc
          and "keep=1" in loc, f"{r.status} {loc}")

    # 精确多段短码优先于前缀转发
    mkt = "mkt" + SUFFIX
    exact_code = mkt + "/2026"
    mkt_target = f"https://example.com/v128-mkt-{SUFFIX}"
    exact_target = f"https://example.com/v128-mkt-exact-{SUFFIX}"
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": mkt_target, "title": "v128 前缀转发", "custom": mkt, "forward_path": True})
    d = r.data() or {}
    if d.get("id"):
        created_ids.append(d["id"])
    check("管理台创建：前缀短码（forward_path）成功", r.status == 200 and d.get("uid") == mkt,
          f"{r.status} {r.text()[:180]}")
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": exact_target, "title": "v128 精确多段", "custom": exact_code})
    d = r.data() or {}
    if d.get("id"):
        created_ids.append(d["id"])
    check("管理台创建：同前缀的精确多段短码成功", r.status == 200 and d.get("uid") == exact_code,
          f"{r.status} {r.text()[:180]}")
    r = request("GET", "/" + exact_code)
    check("精确多段短码优先命中自己的目标",
          r.status == 302 and r.header("Location") == exact_target, f"{r.status} {r.header('Location')}")
    r = request("GET", "/" + exact_code + "/07")
    check("精确短码不存在更长路径时回退到前缀转发",
          r.status == 302 and r.header("Location") == mkt_target + "/2026/07", f"{r.status} {r.header('Location')}")
    r = request("GET", "/" + mkt + "/other")
    check("前缀短码携带其他额外路径按前缀目标转发",
          r.status == 302 and r.header("Location") == mkt_target + "/other", f"{r.status} {r.header('Location')}")

    # 未开启 forward_path 的短码带额外路径 404
    plain = "pl" + SUFFIX
    plain_target = f"https://example.com/v128-plain-{SUFFIX}"
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": plain_target, "title": "v128 不转发路径", "custom": plain})
    d = r.data() or {}
    plain_id = d.get("id") or 0
    if plain_id:
        created_ids.append(plain_id)
    check("管理台创建：未开启 forward_path 时回显 false",
          r.status == 200 and d.get("forward_path") is False, f"{r.status} {r.text()[:180]}")
    r = request("GET", f"/{plain}/extra")
    check("未开启 forward_path 时额外路径返回 404 品牌错误页",
          r.status == 404 and "短链不存在" in r.text(), f"{r.status} {r.text()[:100]}")
    # PUT 三态：开启 → 生效；关闭 → 再次 404
    if plain_id:
        r = request("PUT", f"/admin/api/short-urls/{plain_id}", jar=admin_jar, body={"forward_path": True})
        check("管理台更新：PUT forward_path=true 生效",
              r.status == 200 and (r.data() or {}).get("forward_path") is True, f"{r.status} {r.text()[:180]}")
        r = request("GET", f"/{plain}/extra")
        check("更新开启后额外路径 302 到目标/extra",
              r.status == 302 and r.header("Location") == plain_target + "/extra", f"{r.status} {r.header('Location')}")
        r = request("PUT", f"/admin/api/short-urls/{plain_id}", jar=admin_jar, body={"forward_path": False})
        check("管理台更新：PUT forward_path=false 生效",
              r.status == 200 and (r.data() or {}).get("forward_path") is False, f"{r.status} {r.text()[:180]}")
        r = request("GET", f"/{plain}/extra")
        check("更新关闭后额外路径再次 404", r.status == 404, f"{r.status}")

    # ============================================================
    # 3) 多段短码 + 访问密码（解锁 Cookie 名称含 ~）
    # ============================================================
    pw_code = "pwd/" + SUFFIX
    pw_target = f"https://example.com/v128-pw-{SUFFIX}"
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": pw_target, "title": "v128 多段密码", "custom": pw_code, "password": "Pw1234!"})
    d = r.data() or {}
    if d.get("id"):
        created_ids.append(d["id"])
    check("管理台创建：带密码的多段短码成功", r.status == 200 and d.get("uid") == pw_code,
          f"{r.status} {r.text()[:200]}")
    r = request("GET", "/" + pw_code)
    check("多段密码短码未解锁返回 200 解锁页",
          r.status == 200 and "密码" in r.text(), f"{r.status} {r.text()[:100]}")
    r = request("POST", "/" + pw_code, form={"password": "Pw1234!"})
    cookie_name = "dwz_plink_" + pw_code.replace("/", "~")
    check("多段密码短码解锁 302 回跳自身路径且 Cookie 名称用 ~ 替换 /",
          r.status == 302 and r.header("Location").rstrip("/").endswith("/" + pw_code)
          and bool(r.cookie_header(cookie_name)), f"{r.status} {r.header('Location')} {r.cookie_header(cookie_name)[:120]}")
    jar_pw = http.cookiejar.CookieJar()
    r = request("POST", "/" + pw_code, form={"password": "Pw1234!"}, jar=jar_pw)
    r2 = request("GET", "/" + pw_code, jar=jar_pw)
    check("多段密码短码解锁后携带 Cookie 302 到目标",
          r.status == 302 and r2.status == 302 and r2.header("Location") == pw_target,
          f"{r2.status} {r2.header('Location')}")

    # ============================================================
    # 4) 会员端：多段短码 + forward_path
    # ============================================================
    mjar, muser, reg = register_member("a")
    check("注册会员成功", reg.status == 200 and (reg.json or {}).get("result") == 1,
          f"{reg.status} {reg.text()[:120]}")
    mem_code = "mem/" + SUFFIX
    mem_target = f"https://example.com/v128-mem-{SUFFIX}"
    r = request("POST", "/member/api/links", jar=mjar, body={
        "url": mem_target, "title": "v128 会员多段", "custom": mem_code, "forward_path": True})
    d = r.data() or {}
    mem_id = d.get("id") or 0
    if mem_id:
        member_link_ids.append(mem_id)
    check("会员创建多段短码 + forward_path 成功",
          r.status == 200 and d.get("uid") == mem_code, f"{r.status} {r.text()[:200]}")
    r = request("GET", f"/{mem_code}/docs")
    check("会员多段短码额外路径转发 302",
          r.status == 302 and r.header("Location") == mem_target + "/docs", f"{r.status} {r.header('Location')}")
    r = request("GET", "/member/api/links", jar=mjar)
    rows = (r.data() or {}).get("list") or []
    row = next((x for x in rows if x.get("uid") == mem_code), None)
    check("会员短链列表回显多段短码与 forward_path",
          r.status == 200 and row is not None and row.get("forward_path") is True,
          json.dumps(row or {}, ensure_ascii=False)[:200])
    if mem_id:
        r = request("PUT", f"/member/api/links/{mem_id}", jar=mjar, body={"forward_path": False})
        check("会员更新 forward_path=false 成功",
              r.status == 200 and (r.data() or {}).get("forward_path") is False, f"{r.status} {r.text()[:180]}")
        r = request("GET", f"/{mem_code}/docs")
        check("会员关闭 forward_path 后额外路径 404", r.status == 404, f"{r.status}")
        r = request("GET", "/" + mem_code)
        check("会员多段短码本身仍正常 302",
              r.status == 302 and r.header("Location") == mem_target, f"{r.status} {r.header('Location')}")

    # ============================================================
    # 5) 导入预览与正式导入
    # ============================================================
    imp_code = "imp/" + SUFFIX
    csv_body = "\n".join([
        f"https://example.com/v128-imp-{SUFFIX},导入多段短码,{imp_code},0",
        f"https://example.com/v128-imp2-{SUFFIX},四段非法,abc/def/ghi/jkl,0",
    ])
    r = request("POST", "/admin/api/short-urls/import/preview", jar=admin_jar, body={
        "format": "csv", "content": csv_body})
    d = r.data() or {}
    rows = d.get("rows") or []
    check("导入预览：多段短码可行、4 段短码逐行报错",
          r.status == 200 and d.get("total") == 2 and d.get("valid") == 1 and d.get("invalid") == 1
          and rows[0].get("status") == "ok" and rows[0].get("custom") == imp_code
          and rows[1].get("status") == "error" and "自定义短码格式" in (rows[1].get("message") or ""),
          f"{r.status} {r.text()[:300]}")
    r = request("POST", "/admin/api/short-urls/import", jar=admin_jar, body={
        "format": "csv",
        "content": f"https://example.com/v128-imp-real-{SUFFIX},导入落库,{imp_code},0\n",
    })
    d = r.data() or {}
    results = d.get("results") or []
    for row in results:
        if row.get("id"):
            created_ids.append(row["id"])
    check("正式导入：多段短码落库成功",
          r.status == 200 and len(results) == 1 and results[0].get("uid") == imp_code,
          f"{r.status} {r.text()[:260]}")
    r = request("GET", "/" + imp_code)
    check("导入的多段短码 302 到目标",
          r.status == 302 and r.header("Location") == f"https://example.com/v128-imp-real-{SUFFIX}",
          f"{r.status} {r.header('Location')}")

finally:
    for cid in created_ids:
        if cid:
            request("DELETE", f"/admin/api/short-urls/{cid}", jar=admin_jar)
    for lid in member_link_ids:
        if mjar is not None:
            request("DELETE", f"/member/api/links/{lid}", jar=mjar)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
