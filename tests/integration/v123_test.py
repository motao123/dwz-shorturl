#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""导入向导预览校验集成测试（真实栈，deploy/e2e.sh 调用，v1.23）。

覆盖：
  - POST /admin/api/short-urls/import/preview：与正式导入同一解析/行上限，
    返回逐行状态（ok / duplicate / error）与汇总，且绝不写入数据库
  - 批内重复 URL、SSRF 拒绝、非法自定义短码、已有短链复用/冲突、YOURLS SQL 来源
  - 预览后按同样载荷执行正式导入：结果与预览口径一致（可导入行成功、失败行报错）
  - 导入完成后再次预览：已有短链命中 duplicate 并返回 existing_uid
  - 错误输入（空内容、缺格式、超过 500 行）返回 400

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v123_test.py
"""
import http.cookiejar
import json
import os
import random
import string
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
ALPHABET = string.ascii_lowercase + "012345"
CODE = "".join(random.choice(ALPHABET) for _ in range(6))  # valid DWZ custom code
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
        return (self.json or {}).get("data")

    def header(self, name):
        for k, v in self.headers.items():
            if k.lower() == name.lower():
                return v
        return ""


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, jar=None, body=None, headers=None, raw=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = dict(headers or {})
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    if raw is not None:
        data = raw
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    handlers = [NoRedirect()]
    if jar is not None:
        handlers.append(urllib.cookiejar.HTTPCookieProcessor(jar))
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
        print("  FAIL  " + name + (" — " + str(detail)[:300] if detail else ""))


print("== Import wizard preview integration tests (v1.23): %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

url_ok = "https://example.com/v123-ok-" + SUFFIX
url_custom_bad = "https://example.com/v123-badcustom-" + SUFFIX
csv_body = "\n".join([
    f"{url_ok},OK Title,{CODE},0",
    "http://127.0.0.1/blocked,Bad Host,,",
    f"{url_ok},Dup Row,,",
    f"{url_custom_bad},Bad Custom,BAD,0",
])
created_ids = []

try:
    # ------------------------------------------------------------
    # 1) 预览校验：逐行状态与汇总，且不写入
    # ------------------------------------------------------------
    r = request("POST", "/admin/api/short-urls/import/preview", jar=jar, body={
        "format": "csv", "content": csv_body,
    })
    d = r.data() or {}
    rows = d.get("rows") or []
    check("预览接口返回逐行状态与汇总（不落库）",
          r.status == 200 and d.get("total") == 4 and d.get("valid") == 2 and d.get("invalid") == 2
          and d.get("duplicate") == 1 and len(rows) == 4,
          f"{r.status} {r.text()[:260]}")
    check("预览逐行判定：可导入 / 批内复用 / SSRF 拒绝 / 短码格式错误",
          len(rows) == 4
          and rows[0].get("status") == "ok" and rows[0].get("url") == url_ok
          and rows[0].get("custom") == CODE and rows[0].get("title") == "OK Title"
          and rows[1].get("status") == "error" and rows[1].get("message")
          and rows[2].get("status") == "duplicate" and "第 1 行" in (rows[2].get("message") or "")
          and rows[3].get("status") == "error" and "短码" in (rows[3].get("message") or ""),
          str(rows)[:320])
    r = request("GET", "/admin/api/short-urls?keyword=" + CODE, jar=jar)
    d = r.data() or {}
    check("预览不会创建任何短链", r.status == 200 and d.get("total") == 0, f"{r.status} {r.text()[:160]}")

    # YOURLS SQL 来源同样可预览（自动识别 format）。
    r = request("POST", "/admin/api/short-urls/import/preview", jar=jar, body={
        "source": "yourls",
        "content": "INSERT INTO `yourls_url` VALUES ('bad','https://example.com/v123-sql-" + SUFFIX + "','SQL title',NULL,'',0);",
    })
    d = r.data() or {}
    rows = d.get("rows") or []
    check("YOURLS SQL 来源省略 format 可预览（合法短码保留、非法短码丢弃为自动生成）",
          r.status == 200 and d.get("total") == 1 and d.get("valid") == 1 and d.get("invalid") == 0
          and len(rows) == 1 and rows[0].get("status") == "ok"
          and rows[0].get("url") == "https://example.com/v123-sql-" + SUFFIX
          and rows[0].get("custom") in ("", None),
          f"{r.status} {r.text()[:260]}")

    # ------------------------------------------------------------
    # 2) 预览后确认导入：结果与预览口径一致
    # ------------------------------------------------------------
    r = request("POST", "/admin/api/short-urls/import", jar=jar, body={
        "format": "csv", "content": csv_body,
    })
    d = r.data() or {}
    results = d.get("results") or []
    errs = d.get("errors") or []
    for row in results:
        if row.get("id"):
            created_ids.append(row["id"])
    uids = [row.get("uid") for row in results]
    check("正式导入与预览口径一致：成功 2 条（含复用行）、失败 2 条（下标 1 与 3）",
          r.status == 200 and d.get("total") == 2 and len(results) == 2 and len(errs) == 2
          and CODE in uids and any(e.startswith("1: ") for e in errs) and any(e.startswith("3: ") for e in errs),
          f"{r.status} {r.text()[:300]}")

    # ------------------------------------------------------------
    # 3) 导入后再次预览：已有短链命中 duplicate 并返回 existing_uid
    # ------------------------------------------------------------
    r = request("POST", "/admin/api/short-urls/import/preview", jar=jar, body={
        "format": "csv", "content": csv_body,
    })
    d = r.data() or {}
    rows = d.get("rows") or []
    check("导入后再次预览：已有短链标记 duplicate 并回显 existing_uid",
          r.status == 200 and d.get("total") == 4 and d.get("valid") == 2 and d.get("invalid") == 2
          and d.get("duplicate") == 2 and len(rows) == 4
          and rows[0].get("status") == "duplicate" and rows[0].get("existing_uid") == CODE
          and rows[2].get("status") == "duplicate" and rows[2].get("existing_uid") == CODE,
          f"{r.status} {r.text()[:320]}")

    r = request("GET", "/admin/api/short-urls?keyword=" + CODE, jar=jar)
    d = r.data() or {}
    lst = d.get("list") or []
    check("管理端可检索到导入成功的自定义短码短链",
          r.status == 200 and any(x.get("uid") == CODE and x.get("long_url") == url_ok for x in lst),
          f"{r.status} {r.text()[:200]}")

    # ------------------------------------------------------------
    # 4) 输入校验
    # ------------------------------------------------------------
    r = request("POST", "/admin/api/short-urls/import/preview", jar=jar, body={
        "content": "https://example.com/no-format",
    })
    check("通用来源缺少 format 的预览被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:160]}")
    r = request("POST", "/admin/api/short-urls/import/preview", jar=jar, body={
        "format": "csv", "content": "   ",
    })
    check("空内容预览被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:160]}")
    many = "\n".join("https://example.com/v123-many-%d" % i for i in range(501))
    r = request("POST", "/admin/api/short-urls/import/preview", jar=jar, body={
        "format": "csv", "content": many,
    })
    check("超过 500 行的预览被拒绝（400，与导入同一上限）",
          r.status == 400 and "500" in r.text(), f"{r.status} {r.text()[:160]}")

finally:
    for lid in created_ids:
        try:
            request("DELETE", "/admin/api/short-urls/%d" % lid, jar=jar)
        except Exception:
            pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
