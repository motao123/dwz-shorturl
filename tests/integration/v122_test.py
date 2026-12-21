#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""收尾完善集成测试（真实栈，deploy/e2e.sh 调用，v1.22）。

覆盖：
  - 完整英文 API 参考页 /api.en.html：可达、lang=en、与中文页互链、正文无中文残留、
    v1.22 新章节存在；公开 i18n 运行时包含双语页面互跳逻辑
  - YOURLS SQL 导出文件导入：标准列顺序 + 注释/其他表跳过、keyword 合法时作为自定义短码、
    不合法 keyword 回退自动生成、省略 format 自动识别 SQL、显式列清单、错误格式拒绝
  - SAML HTTP-POST 绑定回退：仅提供 HTTP-POST SSO 端点的 IdP 返回自动提交表单页
    （严格 CSP + 逐响应 nonce + form-action 限定 IdP 源 + SAMLRequest 可解码），
    状态 Cookie 存在且 HttpOnly；同时提供 Redirect 时仍优先 302

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v122_test.py
"""
import base64
import http.cookiejar
import json
import os
import random
import re
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
CODE_ALPHABET = "abcdefghijklmnopqrstuvwxyz012345"
CODE1 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
CODE2 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
CODE3 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
CODE4 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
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
        print("  FAIL  " + name + (" — " + str(detail)[:300] if detail else ""))


print("== Final polish integration tests (v1.22): %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

created_ids = []
saml_touched = False

yourls_dump = (
    "-- MySQL dump 10.13  Distrib 8.0.36\n"
    "/*!40101 SET NAMES utf8mb4 */;\n"
    "# phpMyAdmin SQL Dump\n"
    "CREATE TABLE `wp_yourls_url` (`keyword` varchar(200), `url` text, `title` text, `timestamp` datetime, `ip` varchar(40), `clicks` int);\n"
    "INSERT INTO `wp_yourls_url` VALUES "
    "('" + CODE1 + "','https://example.com/a?from=yourls','Title A','2024-01-01 00:00:00','1.2.3.4',5),"
    "('promo','https://example.com/b','It\\'s \\\"quoted\\\" title',NULL,'',0),"
    "('" + CODE3 + "','https://example.com/c','Line1\\nLine2',NULL,NULL,1);\n"
    "INSERT INTO `wp_yourls_options` VALUES ('db_version','1.9.2');\n"
    "UNLOCK TABLES;\n"
)

saml_post_only_meta = (
    '<?xml version="1.0" encoding="UTF-8"?>'
    '<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="https://idp-post.example.test">'
    '  <IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">'
    '    <SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="https://idp-post.example.test/sso"/>'
    '  </IDPSSODescriptor>'
    '</EntityDescriptor>'
)
saml_redirect_meta = (
    '<?xml version="1.0" encoding="UTF-8"?>'
    '<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="https://idp-redir.example.test">'
    '  <IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">'
    '    <SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="https://idp-redir.example.test/sso"/>'
    '  </IDPSSODescriptor>'
    '</EntityDescriptor>'
)


def set_config(items):
    return request("PUT", "/admin/api/configs", jar=jar, body={
        "configs": [{"config_key": k, "config_value": v} for k, v in items]
    })


try:
    # ============================================================
    # 1) 英文 API 参考页与双语互链
    # ============================================================
    r = request("GET", "/api.en.html")
    en_html = r.text()
    body = en_html[en_html.find("<body"):] if "<body" in en_html else en_html
    text = re.sub(r"<script[\s\S]*?</script>", " ", body)
    text = re.sub(r"<[^>]+>", " ", text)
    cjk = sorted({w for w in re.findall(r"[\u4e00-\u9fff]+", text) if w != "中文"})
    check("英文 API 参考页可访问且 lang=en",
          r.status == 200 and '<html lang="en">' in en_html and "API Reference" in en_html,
          f"{r.status} {r.header('Content-Type')}")
    check("英文 API 参考页声明 zh-CN 语言互链",
          'hreflang="zh-CN"' in en_html and 'href="./api.html"' in en_html, en_html[:160])
    check("英文 API 参考页正文无中文残留（顶栏「中文」链接除外）", len(cjk) == 0, cjk[:8])
    check("英文 API 参考页包含 v1.22 新章节（SAML POST / YOURLS SQL / English reference）",
          "Final polish (v1.22)" in en_html and "SAML HTTP-POST binding fallback" in en_html
          and "YOURLS SQL dump import" in en_html and "English API reference" in en_html, "")
    r = request("GET", "/api.html")
    zh_html = r.text()
    check("中文 API 参考页互链英文版并包含 v1.22 章节",
          r.status == 200 and 'href="./api.en.html"' in zh_html and 'hreflang="en"' in zh_html
          and "收尾完善（v1.22）" in zh_html and "SAML HTTP-POST 绑定回退" in zh_html,
          f"{r.status} {zh_html[:120]}")
    r = request("GET", "/assets/public-i18n.js")
    js = r.text()
    check("公开 i18n 运行时支持双语页面按 alternate 互跳",
          r.status == 200 and "alternateFor" in js and "pageLang" in js and "DwzPublicI18n" in js,
          f"{r.status} {len(js)}")

    # ============================================================
    # 2) YOURLS SQL 导出文件导入
    # ============================================================
    r = request("POST", "/admin/api/short-urls/import", jar=jar, body={
        "source": "yourls", "format": "sql", "content": yourls_dump,
    })
    d = r.data() or {}
    results = d.get("results") or []
    errs = d.get("errors") or []
    by_uid = {row.get("uid"): row for row in results}
    for row in results:
        if row.get("id"):
            created_ids.append(row["id"])
    check("YOURLS SQL 导出导入成功 3 条且无错误",
          r.status == 200 and d.get("total") == 3 and len(errs) == 0 and len(results) == 3,
          f"{r.status} {r.text()[:260]}")
    a = by_uid.get(CODE1) or {}
    check("标准列顺序解析：keyword 作为自定义短码，url/title 正确且忽略其它表",
          a.get("long_url") == "https://example.com/a?from=yourls" and a.get("title") == "Title A"
          and sum(1 for row in results if row.get("title") == "Title A") == 1,
          f"{a}")
    b_rows = [row for row in results if row.get("long_url") == "https://example.com/b"]
    b = b_rows[0] if b_rows else {}
    check("不合法 keyword 回退自动生成短码且转义标题正确解码",
          len(b_rows) == 1 and b.get("uid") and b.get("uid") != "promo"
          and b.get("title") == "It's \"quoted\" title", f"{b}")
    c = by_uid.get(CODE3) or {}
    check("多行转义（\\n）标题正确解码",
          c.get("long_url") == "https://example.com/c" and c.get("title") == "Line1\nLine2", f"{c}")

    # 省略 format 自动识别 SQL；显式列清单映射。
    r = request("POST", "/admin/api/short-urls/import", jar=jar, body={
        "source": "yourls",
        "content": "INSERT INTO `yourls_url` (`url`, `title`, `keyword`, `clicks`) VALUES "
                   "('https://example.com/auto?from=detect','Auto title','" + CODE4 + "',7);",
    })
    d = r.data() or {}
    rows = d.get("results") or []
    for row in rows:
        if row.get("id"):
            created_ids.append(row["id"])
    check("省略 format 自动识别 SQL 并支持显式列清单",
          r.status == 200 and d.get("total") == 1 and len(rows) == 1
          and rows[0].get("uid") == CODE4 and rows[0].get("title") == "Auto title"
          and rows[0].get("long_url") == "https://example.com/auto?from=detect",
          f"{r.status} {r.text()[:240]}")

    # 错误场景
    r = request("POST", "/admin/api/short-urls/import", jar=jar, body={
        "source": "bitly", "format": "sql", "content": "INSERT INTO yourls_url VALUES ('a');",
    })
    check("非 YOURLS 来源使用 sql 格式被拒绝（400）",
          r.status == 400 and "YOURLS" in r.text(), f"{r.status} {r.text()[:160]}")
    r = request("POST", "/admin/api/short-urls/import", jar=jar, body={
        "source": "yourls", "format": "sql", "content": "CREATE TABLE x (id int);",
    })
    check("SQL 导出未包含 yourls_url 链接表被拒绝（400）",
          r.status == 400 and "YOURLS" in r.text(), f"{r.status} {r.text()[:160]}")
    r = request("POST", "/admin/api/short-urls/import", jar=jar, body={
        "source": "yourls", "format": "sql",
        "content": "INSERT INTO `yourls_url` (keyword, title) VALUES ('" + CODE1 + "','no url');",
    })
    check("YOURLS 表 INSERT 缺少 url 列被拒绝（400）",
          r.status == 400 and "url" in r.text(), f"{r.status} {r.text()[:160]}")

    r = request("GET", "/admin/api/short-urls?keyword=" + CODE1, jar=jar)
    d = r.data() or {}
    lst = d.get("list") or []
    hit = next((x for x in lst if x.get("uid") == CODE1), {})
    check("导入的自定义短码短链可在管理端检索到",
          r.status == 200 and hit.get("uid") == CODE1 and hit.get("long_url") == "https://example.com/a?from=yourls",
          f"{r.status} {r.text()[:200]}")

    # ============================================================
    # 3) SAML HTTP-POST 绑定回退（仅提供 HTTP-POST 的 IdP）
    # ============================================================
    r = set_config([
        ("security.saml_enabled", "true"),
        ("security.saml_idp_metadata_xml", saml_post_only_meta),
        ("security.saml_idp_metadata_url", ""),
        ("security.saml_display_name", "POST 绑定测试"),
    ])
    saml_touched = True
    check("写入仅 HTTP-POST 的 SAML 配置成功", r.status == 200, f"{r.status} {r.text()[:160]}")

    r = request("GET", "/admin/api/auth/saml/login?redirect=/admin/stats")
    html = r.text()
    csp = r.header("Content-Security-Policy")
    m_nonce = re.search(r"script-src 'nonce-([^']+)'", csp)
    nonce = m_nonce.group(1) if m_nonce else ""
    m_req = re.search(r'name="SAMLRequest" value="([^"]+)"', html)
    m_relay = re.search(r'name="RelayState" value="([^"]+)"', html)
    check("仅 HTTP-POST IdP：登录接口返回 200 自动提交表单页（不再 302/报错）",
          r.status == 200 and "text/html" in r.header("Content-Type")
          and '<form id="saml-post-form" method="post" action="https://idp-post.example.test/sso">' in html,
          f"{r.status} ct={r.header('Content-Type')} {html[:200]}")
    check("表单页 CSP 严格：default-src none + nonce 脚本 + form-action 限定 IdP 源",
          "default-src 'none'" in csp and nonce != "" and "form-action https://idp-post.example.test" in csp
          and "base-uri 'none'" in csp and "frame-ancestors 'none'" in csp, csp)
    check("表单页包含带同一 nonce 的自动提交脚本与隐藏字段",
          bool(nonce) and ('<script nonce="%s">document.getElementById(\'saml-post-form\').submit();</script>' % nonce) in html
          and m_req is not None and m_relay is not None and bool(m_relay.group(1)),
          f"nonce={nonce[:8]} req={bool(m_req)} relay={bool(m_relay)}")
    decoded = ""
    if m_req:
        try:
            decoded = base64.b64decode(m_req.group(1)).decode("utf-8", "replace")
        except Exception:
            decoded = ""
    check("SAMLRequest 可解码且为 POST 绑定 AuthnRequest（Destination/ACS/ProtocolBinding）",
          "AuthnRequest" in decoded and 'Destination="https://idp-post.example.test/sso"' in decoded
          and "/admin/api/auth/saml/acs" in decoded and "HTTP-POST" in decoded, decoded[:220])
    set_cookie = r.header("Set-Cookie")
    check("表单页响应写入 HttpOnly SAML 状态 Cookie 且不缓存",
          "dwz_saml_state=" in set_cookie and "HttpOnly" in set_cookie
          and r.header("Cache-Control") == "no-store" and r.header("Referrer-Policy") == "no-referrer",
          f"cookie={set_cookie[:80]} cache={r.header('Cache-Control')}")

    # 同时提供两种绑定时仍优先 HTTP-Redirect（302）。
    r = set_config([("security.saml_idp_metadata_xml", saml_redirect_meta)])
    r = request("GET", "/admin/api/auth/saml/login?redirect=/admin/stats")
    loc = r.header("Location")
    check("仅 HTTP-Redirect IdP 仍走 302 跳转（保持原优先路径）",
          r.status == 302 and loc.startswith("https://idp-redir.example.test/sso?")
          and "SAMLRequest=" in loc and "RelayState=" in loc, f"{r.status} {loc[:160]}")

finally:
    # ---------- Cleanup ----------
    if saml_touched:
        try:
            set_config([
                ("security.saml_enabled", "false"),
                ("security.saml_idp_metadata_xml", ""),
                ("security.saml_idp_metadata_url", ""),
                ("security.saml_display_name", ""),
            ])
        except Exception:
            pass
    try:
        for lid in created_ids:
            request("DELETE", "/admin/api/short-urls/%d" % lid, jar=jar)
    except Exception:
        pass
    try:
        r = request("GET", "/admin/api/auth/saml/status")
        d = r.data() or {}
        check("清理后 SAML 恢复关闭状态", r.status == 200 and d.get("enabled") is False, f"{r.status} {r.text()[:120]}")
    except Exception:
        pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
