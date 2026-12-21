#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""自定义短码规则统一集成测试（真实栈，deploy/e2e.sh 调用，v1.27）。

覆盖（路线图「编码细节」残余项：原规则 6-8 位 [a-z0-5] 与管理台表单宣称的
3-16 位字母/数字/连字符/下划线不一致，v1.27 统一为 3-16 位 [a-z0-9_-]、以
字母或数字开头、拒绝系统保留路径）：
  - 管理台创建：3 位最短 / 16 位最长 / 连字符 / 下划线 / 数字 6-9 / 旧 6-8 位规则
    继续可用；大写、过短、过长、非法字符、保留路径（member/admin/assets…）被拒
  - 跳转双路径：根路径 /<短码>（Nginx 新正则 → Go）与 /r/<短码> 均 302；
    PHP api.php 用新规则建链后 /do.php?uid= 与 /<短码> 均 302
  - 导入预览：新规则合法短码保留、保留路径与过长/大写短码逐行报错
  - 会员端：新规则创建成功、保留路径/大写被拒、会员导入预览逐行判定
  - 结束时清理测试短链

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v127_test.py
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
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
CODE_ALPHABET = "abcdefghijklmnopqrstuvwxyz012345"
CODE_OLD = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
# 新规则样例：3 位最短 / 连字符 / 16 位最长 / 下划线+数字 6-9
CODE_MIN = "z" + "".join(CODE_ALPHABET[int(ch) % 26] for ch in SUFFIX[-2:])
CODE_HYPHEN = "p-" + SUFFIX[:4] + "-x"
CODE_MAX = ("m" + SUFFIX + "abcdefg")[:16]
CODE_DIGITS = "z6" + SUFFIX[:2] + "9_" + SUFFIX[4:6]
IMP_CODE = "i-" + SUFFIX[:5]
MEMBER_CODE = "u-" + SUFFIX[4:8]
PHP_CODE = "h-" + SUFFIX[:4] + "_9"
MP_CODE = "n-" + SUFFIX[:5]
PASS = 0
FAIL = 0

CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/604.1")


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


def has_member_cookie(jar):
    return any(c.name == "dwz_member_token" and c.value for c in jar)


def register_member(tag):
    jar = http.cookiejar.CookieJar()
    r = request("GET", "/member.php", jar=jar)
    csrf = ((r.json or {}).get("data") or {}).get("csrf") or ""
    username = ("m27" + tag + SUFFIX)[:28]
    r = request("POST", "/member.php", jar=jar, form={
        "action": "register", "csrf": csrf, "agree": "1",
        "username": username, "email": username + "@example.com", "password": "Passw0rd!123",
    })
    return jar, username, r


def verify_member(admin_jar, username):
    r = request("GET", "/admin/api/members?keyword=" + urllib.parse.quote(username), jar=admin_jar)
    rows = (r.data() or {}).get("list") or []
    mem = next((x for x in rows if x.get("username") == username), None)
    if not mem:
        return False, f"member not found: {r.status} {r.text()[:160]}"
    r2 = request("PUT", f"/admin/api/members/{mem['id']}/verify-email", jar=admin_jar, body={})
    return r2.status == 200, f"{r2.status} {r2.text()[:140]}"


def admin_delete_uid(admin_jar, uid):
    r = request("GET", "/admin/api/short-urls?keyword=" + urllib.parse.quote(uid), jar=admin_jar)
    rows = (r.data() or {}).get("list") or []
    for row in rows:
        if row.get("uid") == uid and row.get("id"):
            request("DELETE", f"/admin/api/short-urls/{row['id']}", jar=admin_jar)


print("== Custom short-code rule integration tests (v1.27): %s ==" % BASE)

admin_jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=admin_jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

m1_jar, m1_user, reg1 = register_member("a")
check("注册会员成功（HttpOnly Cookie 会话）",
      reg1.status == 200 and has_member_cookie(m1_jar) and (reg1.json or {}).get("result") == 1,
      f"{reg1.status} {reg1.text()[:160]}")
ok1, det1 = verify_member(admin_jar, m1_user)
check("管理员验证会员邮箱", ok1, det1)

created_ids = []
php_uids = []
member_link_ids = []

try:
    # ============================================================
    # 1) 管理台创建：新规则合法形态
    # ============================================================
    for label, code in [
        ("3 位最短短码", CODE_MIN),
        ("连字符短码", CODE_HYPHEN),
        ("16 位最长短码", CODE_MAX),
        ("下划线 + 数字 6-9 短码", CODE_DIGITS),
        ("旧规则 6 位 [a-z0-5] 短码", CODE_OLD),
    ]:
        target = f"https://example.com/v127-{code}"
        r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
            "url": target, "title": "v127 " + label, "custom": code})
        d = r.data() or {}
        if d.get("id"):
            created_ids.append(d["id"])
        check(f"管理台创建：{label} 可创建（{code}）",
              r.status == 200 and d.get("uid") == code and d.get("short_url", "").endswith("/" + code),
              f"{r.status} {r.text()[:200]}")

    # 重复占用
    r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
        "url": "https://example.com/v127-conflict-" + SUFFIX, "custom": CODE_HYPHEN})
    check("管理台创建：连字符短码重复被拒绝", r.status in (400, 409) and "已被占用" in r.text(), f"{r.status} {r.text()[:160]}")

    # 保留路径（长度/字符符合格式）
    for code in ["admin", "member", "assets", "health", "public", "bio", "migrations"]:
        r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
            "url": f"https://example.com/v127-reserved-{code}-{SUFFIX}", "custom": code})
        check(f"管理台创建：保留路径 {code} 被拒绝（400 + 明确提示）",
              r.status == 400 and "保留路径" in r.text(), f"{r.status} {r.text()[:160]}")

    # 格式非法
    for label, code in [
        ("2 位过短", "ab"),
        ("17 位过长", "abcdefghijklmnopq"),
        ("大写字母", "Abc123"),
        ("以连字符开头", "-abc123"),
        ("以下划线开头", "_abc123"),
        ("含点号", "abc.def"),
        ("含空格", "abc def"),
    ]:
        r = request("POST", "/admin/api/short-urls", jar=admin_jar, body={
            "url": f"https://example.com/v127-bad-{abs(hash(label))}-{SUFFIX}", "custom": code})
        check(f"管理台创建：{label} 被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:160]}")

    # 双路径跳转：根路径（Nginx 新正则）与 /r/：连字符短码 / 3 位短码
    r = request("GET", "/" + CODE_HYPHEN)
    check("根路径 /<连字符短码> 经 Nginx 新正则 302 到目标",
          r.status == 302 and r.header("Location") == f"https://example.com/v127-{CODE_HYPHEN}",
          f"{r.status} {r.header('Location')}")
    r = request("GET", "/r/" + CODE_MIN)
    check("/r/<3 位短码> 302 到目标",
          r.status == 302 and r.header("Location") == f"https://example.com/v127-{CODE_MIN}",
          f"{r.status} {r.header('Location')}")
    r = request("GET", "/" + CODE_DIGITS)
    check("根路径 /<下划线+数字 6-9 短码> 302 到目标",
          r.status == 302 and r.header("Location") == f"https://example.com/v127-{CODE_DIGITS}",
          f"{r.status} {r.header('Location')}")
    r = request("GET", "/" + "abcdefghijklmnopq")
    check("根路径超长非法短码 404（不进入跳转）", r.status == 404, f"{r.status}")

    # ============================================================
    # 2) 管理台导入预览：新规则 / 保留路径 / 非法
    # ============================================================
    # 管理端通用 CSV 导入逐行解析、不跳表头（会员端 parseMemberImportRows 才跳过模板表头），
    # 因此这里只放数据行。
    csv_body = "\n".join([
        f"https://example.com/v127-imp-1,导入连字符短码,{IMP_CODE},0",
        "https://example.com/v127-imp-2,保留路径,member,0",
        "https://example.com/v127-imp-3,过长短码,abcdefghijklmnopq,0",
        "https://example.com/v127-imp-4,大写短码,Abc123,0",
    ])
    r = request("POST", "/admin/api/short-urls/import/preview", jar=admin_jar, body={
        "format": "csv", "content": csv_body})
    d = r.data() or {}
    rows = d.get("rows") or []
    check("导入预览：新规则短码可导入、保留路径与非法短码逐行报错",
          r.status == 200 and d.get("total") == 4 and d.get("valid") == 1 and d.get("invalid") == 3
          and len(rows) == 4
          and rows[0].get("status") == "ok" and rows[0].get("custom") == IMP_CODE
          and rows[1].get("status") == "error" and "保留路径" in (rows[1].get("message") or "")
          and rows[2].get("status") == "error" and "自定义短码格式" in (rows[2].get("message") or "")
          and rows[3].get("status") == "error" and "自定义短码格式" in (rows[3].get("message") or ""),
          f"{r.status} {r.text()[:360]}")

    r = request("POST", "/admin/api/short-urls/import", jar=admin_jar, body={
        "format": "csv",
        "content": "https://example.com/v127-imp-real,导入落库," + IMP_CODE + ",0\n",
    })
    d = r.data() or {}
    results = d.get("results") or []
    for row in results:
        if row.get("id"):
            created_ids.append(row["id"])
    check("正式导入：连字符短码作为 uid 落库",
          r.status == 200 and len(results) == 1 and results[0].get("uid") == IMP_CODE,
          f"{r.status} {r.text()[:240]}")
    r = request("GET", "/" + IMP_CODE)
    check("导入的连字符短链根路径可跳转", r.status == 302, f"{r.status}")

    # ============================================================
    # 3) 会员端：新规则创建 / 保留路径拒绝 / 导入预览
    # ============================================================
    r = request("POST", "/member/api/links", jar=m1_jar, body={
        "url": f"https://example.com/v127-member-{SUFFIX}", "title": "会员连字符短链", "custom": MEMBER_CODE})
    d = r.data() or {}
    if d.get("id"):
        member_link_ids.append(d["id"])
    check("会员创建：连字符短码创建成功",
          r.status == 200 and d.get("uid") == MEMBER_CODE, f"{r.status} {r.text()[:220]}")
    r = request("GET", "/" + MEMBER_CODE)
    check("会员连字符短链根路径可跳转", r.status == 302, f"{r.status}")

    for code in ["member", "api", "site"]:
        r = request("POST", "/member/api/links", jar=m1_jar, body={
            "url": f"https://example.com/v127-member-res-{code}-{SUFFIX}", "custom": code})
        check(f"会员创建：保留路径 {code} 被拒绝（400 + 提示）",
              r.status == 400 and "保留路径" in r.text(), f"{r.status} {r.text()[:160]}")
    for label, code in [("大写", "Member01"), ("过短", "a"), ("过长", "abcdefghijklmnopq")]:
        r = request("POST", "/member/api/links", jar=m1_jar, body={
            "url": f"https://example.com/v127-member-bad-{abs(hash(label))}-{SUFFIX}", "custom": code})
        check(f"会员创建：{label}短码被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:160]}")

    m_csv = "\n".join([
        "url,title,custom,expire_days",
        f"https://example.com/v127-mp-1,会员新规则,{MP_CODE},0",
        "https://example.com/v127-mp-2,保留路径,assets,0",
        "https://example.com/v127-mp-3,非法短码,ab,0",
    ])
    r = request("POST", "/member/api/links/import/preview", jar=m1_jar, body={
        "format": "csv", "content": m_csv})
    d = r.data() or {}
    rows = d.get("rows") or []
    check("会员导入预览：新规则短码 ok、保留路径与过短短码逐行报错",
          r.status == 200 and len(rows) == 3
          and rows[0].get("status") == "ok" and rows[0].get("custom") == MP_CODE
          and rows[1].get("status") == "error" and "保留路径" in (rows[1].get("message") or "")
          and rows[2].get("status") == "error" and "自定义短码格式" in (rows[2].get("message") or ""),
          f"{r.status} {r.text()[:320]}")

    # ============================================================
    # 4) PHP 前台 api.php：新规则建链 + 双路径跳转 + 非法/保留拒绝
    # ============================================================
    php_target = f"https://example.com/v127-php-{SUFFIX}"
    r = request("POST", "/api.php", form={"url": php_target, "custom": PHP_CODE})
    pj = r.json if isinstance(r.json, dict) else {}
    if pj.get("result") == 1 and pj.get("code") == PHP_CODE:
        php_uids.append(PHP_CODE)
    check("PHP api.php 创建新规则短码成功（数字 6-9 + 下划线 + 连字符）",
          r.status == 200 and pj.get("result") == 1 and pj.get("code") == PHP_CODE,
          f"{r.status} {r.text()[:200]}")
    if pj.get("code") == PHP_CODE:
        r_php = request("GET", "/do.php?uid=" + PHP_CODE)
        r_go = request("GET", "/" + PHP_CODE)
        check("PHP 新规则短链双路径 302（do.php 与根路径）",
              r_php.status == 302 and r_php.header("Location") == php_target
              and r_go.status == 302 and r_go.header("Location") == php_target,
              f"php={r_php.status} {r_php.header('Location')} go={r_go.status} {r_go.header('Location')}")
    r = request("POST", "/api.php", form={"url": f"https://example.com/v127-php-res-{SUFFIX}", "custom": "member"})
    check("PHP api.php 拒绝保留路径（422 + result 10006 + 提示）",
          r.status == 422 and (r.json or {}).get("result") == 10006 and "保留路径" in r.text(),
          f"{r.status} {r.text()[:180]}")
    r = request("POST", "/api.php", form={"url": f"https://example.com/v127-php-bad-{SUFFIX}", "custom": "abcd-efgh-ijkl-mnop"})
    check("PHP api.php 拒绝 19 位过长短码（422）", r.status == 422 and (r.json or {}).get("result") == 10006,
          f"{r.status} {r.text()[:160]}")

finally:
    for pid in php_uids:
        admin_delete_uid(admin_jar, pid)
    for cid in created_ids:
        request("DELETE", f"/admin/api/short-urls/{cid}", jar=admin_jar)
    for lid in member_link_ids:
        request("DELETE", f"/member/api/links/{lid}", jar=m1_jar)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
