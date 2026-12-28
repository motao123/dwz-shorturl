#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v1.32 Bio 2.0 + MCP + 协作能力集成测试（真实栈，deploy/e2e.sh 调用）。

覆盖：
  - Bio 2.0：主题配色 / 按钮样式 / 名片信息 / 社交图标 / 留资表单（创建、更新、公网页 SSR）
  - vCard 下载（/bio/:slug/vcard）
  - 留资表单提交（成功 / 蜜罐 / 非法 / 重定向横幅）、管理端线索列表 / CSV 导出 / 删除
  - 短链内部备注（三态）与批量查找替换（预览 → 执行 → 历史）
  - MCP 端点（/mcp）：initialize / tools/list / tools/call、API Key scope 校验、llms.txt

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v132_test.py
"""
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

    def header(self, name):
        for k, v in self.headers.items():
            if k.lower() == name.lower():
                return v
        return ""


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, body=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    hdrs = dict(headers or {})
    hdrs.setdefault("User-Agent", BROWSER_UA)
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    opener = urllib.request.build_opener(NoRedirect())
    try:
        with opener.open(req, timeout=30) as r:
            return Resp(r.status, dict(r.headers.items()), r.read())
    except urllib.error.HTTPError as e:
        return Resp(e.code, dict(e.headers.items()), e.read())
    except Exception as e:
        return Resp(0, {}, str(e).encode("utf-8"))


def form_post(path, fields):
    url = BASE + path
    data = urllib.parse.urlencode(fields).encode("utf-8")
    req = urllib.request.Request(url, data=data, headers={
        "User-Agent": BROWSER_UA,
        "Content-Type": "application/x-www-form-urlencoded",
    }, method="POST")
    opener = urllib.request.build_opener(NoRedirect())
    try:
        with opener.open(req, timeout=30) as r:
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


print("== Bio 2.0 / MCP / collaboration integration tests (v1.32): %s ==" % BASE)

# --- admin login ---
r = request("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS})
token = ((r.json or {}).get("data") or {}).get("access_token") or ""
auth = {"Authorization": "Bearer " + token}
check("管理员登录", r.status == 200 and bool(token), f"{r.status} {r.text()[:140]}")

bio_id = 0
bio_slug = "v132b" + SUFFIX[:10]
lead_ids = []
link_ids = []
key_ids = []

try:
    # --- 1) Bio 2.0 create ---
    r = request("POST", "/admin/api/bio-pages", headers=auth, body={
        "slug": bio_slug,
        "title": "林小满 · v132",
        "bio": "独立开发者，做小而美的工具。",
        "theme": "light",
        "accent_color": "#db2777",
        "button_style": "pill",
        "company": "小满工作室",
        "role": "独立开发者",
        "location": "西安",
        "contact_email": "me@example.com",
        "contact_phone": "+86 138-0000-0000",
        "socials": [
            {"platform": "github", "url": "https://github.com/motao123"},
            {"platform": "email", "url": "hi@example.com"},
            {"platform": "wechat", "url": "xm_2026"},
        ],
        "lead_form_enabled": True,
        "lead_form_title": "合作咨询",
        "lead_form_note": "留下需求，24 小时内回复。",
        "links": [{"title": "作品集", "url": "https://example.com/work-" + SUFFIX}],
    })
    d = r.data() or {}
    bio_id = d.get("id") or 0
    check("创建 Bio 2.0 个人主页", r.status == 200 and bio_id > 0 and d.get("accent_color") == "#db2777"
          and d.get("button_style") == "pill" and d.get("lead_form_enabled") is True,
          f"{r.status} {r.text()[:200]}")
    socials = d.get("socials") or []
    check("社交图标规范化（email 自动加 mailto:）",
          len(socials) == 3 and socials[1].get("url") == "mailto:hi@example.com",
          socials)

    # invalid accent / social rejected
    r = request("POST", "/admin/api/bio-pages", headers=auth, body={
        "slug": "bad" + bio_slug, "title": "坏配色", "accent_color": "#123456"})
    check("非预设配色被拒绝", r.status == 400, f"{r.status} {r.text()[:120]}")
    r = request("POST", "/admin/api/bio-pages", headers=auth, body={
        "slug": "bad2" + bio_slug, "title": "坏图标",
        "socials": [{"platform": "github", "url": "ftp://example.com"}]})
    check("非法社交图标地址被拒绝", r.status == 400, f"{r.status} {r.text()[:120]}")

    # --- 2) public page SSR ---
    r = request("GET", "/bio/" + bio_slug)
    html = r.text()
    check("公网个人主页 200 且无脚本", r.status == 200 and "<script" not in html.lower(), f"{r.status}")
    for label, needle in [
        ("配色与按钮样式 class", 'class="bio bio--light bio--accent-rose bio--btn-pill"'),
        ("社交图标", 'class="bio-social"'),
        ("微信文本图标", 'xm_2026'),
        ("名片职位/公司", "独立开发者 · 小满工作室"),
        ("所在地", "西安"),
        ("联系邮箱/电话", "mailto:me@example.com"),
        ("vCard 入口", "/bio/" + bio_slug + "/vcard"),
        ("留资表单", 'class="bio-lead-form"'),
        ("留资表单提交地址", 'action="' + BASE + "/bio/" + bio_slug + '/lead"'),
        ("蜜罐字段", 'name="website"'),
    ]:
        check("公网页包含 " + label, needle in html, html[:200])

    # update accent / button style via PUT
    r = request("PUT", f"/admin/api/bio-pages/{bio_id}", headers=auth, body={
        "slug": bio_slug,
        "title": "林小满 · v132",
        "bio": "独立开发者，做小而美的工具。",
        "theme": "dark",
        "accent_color": "#0d9488",
        "button_style": "square",
        "company": "小满工作室",
        "role": "独立开发者",
        "location": "西安",
        "contact_email": "me@example.com",
        "contact_phone": "+86 138-0000-0000",
        "socials": [{"platform": "github", "url": "https://github.com/motao123"}],
        "lead_form_enabled": True,
        "lead_form_title": "合作咨询",
        "lead_form_note": "留下需求，24 小时内回复。",
    })
    check("更新 Bio 2.0 配置", r.status == 200, f"{r.status} {r.text()[:160]}")
    html = request("GET", "/bio/" + bio_slug).text()
    check("公网页应用新配色与按钮样式",
          "bio--dark bio--accent-teal bio--btn-square" in html, html[:180])

    # --- 3) vCard ---
    r = request("GET", "/bio/" + bio_slug + "/vcard")
    vc = r.text()
    check("vCard 200 与 Content-Type", r.status == 200 and r.header("Content-Type").startswith("text/vcard"),
          f"{r.status} {r.header('Content-Type')}")
    check("vCard 作为附件下载", ".vcf" in r.header("Content-Disposition"), r.header("Content-Disposition"))
    check("vCard 内容完整",
          "BEGIN:VCARD" in vc and "FN:林小满 · v132" in vc and "ORG:小满工作室" in vc
          and "TITLE:独立开发者" in vc and "EMAIL;TYPE=INTERNET:me@example.com" in vc
          and "TEL;TYPE=CELL:+86 138-0000-0000" in vc and ("URL:" + BASE + "/bio/" + bio_slug) in vc
          and "END:VCARD" in vc, vc[:260])

    # --- 4) lead form submit ---
    r = form_post("/bio/" + bio_slug + "/lead", {
        "name": "张三", "email": "zhang@example.com", "phone": "13800000000",
        "message": "想咨询报价",
    })
    check("留资提交 303 跳转成功", r.status == 303 and r.header("Location") == "/bio/" + bio_slug + "?lead=ok#lead",
          f"{r.status} {r.header('Location')}")

    r = form_post("/bio/" + bio_slug + "/lead", {
        "name": "Bot", "email": "bot@example.com", "website": "http://spam.example"})
    check("蜜罐提交假装成功", r.status == 303 and "lead=ok" in r.header("Location"),
          f"{r.status} {r.header('Location')}")

    r = form_post("/bio/" + bio_slug + "/lead", {"name": "", "email": "a@b.co"})
    check("非法留资跳转错误态", r.status == 303 and r.header("Location") == "/bio/" + bio_slug + "?lead=error#lead",
          f"{r.status} {r.header('Location')}")

    html_ok = request("GET", "/bio/" + bio_slug + "?lead=ok").text()
    check("留资成功横幅", "已收到，感谢联系" in html_ok, html_ok[:160])
    html_err = request("GET", "/bio/" + bio_slug + "?lead=error").text()
    check("留资错误横幅", "请填写称呼以及邮箱或电话" in html_err, html_err[:160])

    # --- 5) admin leads inbox ---
    r = request("GET", f"/admin/api/bio-pages/{bio_id}/leads?page=1&per_page=20", headers=auth)
    d = r.data() or {}
    leads = d.get("list") or []
    check("留资列表仅含 1 条有效记录（蜜罐/非法未入库）",
          r.status == 200 and d.get("total") == 1 and len(leads) == 1 and leads[0].get("name") == "张三",
          f"{r.status} {r.text()[:220]}")
    if leads:
        lead_ids.append(leads[0].get("id"))

    r = request("GET", f"/admin/api/bio-pages/{bio_id}/leads/export", headers=auth)
    csv_text = r.text()
    check("留资 CSV 导出含 BOM 与记录",
          r.status == 200 and "text/csv" in r.header("Content-Type")
          and csv_text.startswith("\ufeff") and "称呼,邮箱,电话,留言" in csv_text and "张三" in csv_text,
          f"{r.status} {csv_text[:160]}")

    if lead_ids:
        r = request("DELETE", f"/admin/api/bio-pages/{bio_id}/leads/{lead_ids[0]}", headers=auth)
        check("删除留资记录", r.status == 200 and (r.data() or {}).get("deleted") is True,
              f"{r.status} {r.text()[:120]}")
    r = request("GET", f"/admin/api/bio-pages/{bio_id}/leads", headers=auth)
    check("删除后留资列表为空", (r.data() or {}).get("total") == 0, r.text()[:140])

    # --- 6) link notes + history + batch replace ---
    target_old = "https://example.com/v132old-" + SUFFIX
    r = request("POST", "/admin/api/short-urls", headers=auth, body={
        "url": target_old + "/a", "custom": ("v132a" + SUFFIX)[:16],
        "title": "v132 协作 A", "notes": "投放负责人：小王"})
    link_a = r.data() or {}
    id_a = link_a.get("id") or 0
    if id_a:
        link_ids.append(id_a)
    check("创建短链带内部备注", r.status == 200 and link_a.get("notes") == "投放负责人：小王",
          f"{r.status} {r.text()[:180]}")

    r = request("POST", "/admin/api/short-urls", headers=auth, body={
        "url": target_old + "/b", "custom": ("v132b" + SUFFIX)[:16],
        "title": "v132 协作 B", "notes": "随链接一起迁移"})
    link_b = r.data() or {}
    id_b = link_b.get("id") or 0
    if id_b:
        link_ids.append(id_b)
    check("创建第二条短链", r.status == 200 and id_b > 0, f"{r.status} {r.text()[:160]}")

    # notes omitted on edit keeps the memo
    r = request("PUT", f"/admin/api/short-urls/{id_a}", headers=auth, body={"title": "v132 协作 A（改）"})
    check("编辑省略备注时保留原备注", r.status == 200 and (r.data() or {}).get("notes") == "投放负责人：小王",
          f"{r.status} {r.text()[:160]}")
    # empty string clears it
    r = request("PUT", f"/admin/api/short-urls/{id_a}", headers=auth, body={"notes": ""})
    check("空字符串清除备注", r.status == 200 and (r.data() or {}).get("notes") == "",
          f"{r.status} {r.text()[:160]}")

    # dry run preview
    r = request("POST", "/admin/api/short-urls/batch-replace", headers=auth, body={
        "ids": [id_a, id_b], "old": "v132old-" + SUFFIX, "new": "v132new-" + SUFFIX, "dry_run": True})
    d = r.data() or {}
    check("批量替换预览（不写库）",
          r.status == 200 and d.get("dry_run") is True and d.get("matched") == 2 and d.get("updated") == 0,
          f"{r.status} {r.text()[:220]}")
    r = request("GET", f"/admin/api/short-urls/{id_a}", headers=auth)
    check("预览后目标地址未改变", (r.data() or {}).get("long_url") == target_old + "/a",
          (r.data() or {}).get("long_url"))

    # apply
    r = request("POST", "/admin/api/short-urls/batch-replace", headers=auth, body={
        "ids": [id_a, id_b], "old": "v132old-" + SUFFIX, "new": "v132new-" + SUFFIX})
    d = r.data() or {}
    check("批量替换执行成功", r.status == 200 and d.get("updated") == 2, f"{r.status} {r.text()[:220]}")
    r = request("GET", f"/admin/api/short-urls/{id_b}", headers=auth)
    check("替换后目标地址已更新", (r.data() or {}).get("long_url") == "https://example.com/v132new-" + SUFFIX + "/b",
          (r.data() or {}).get("long_url"))

    # invalid replace rejected
    r = request("POST", "/admin/api/short-urls/batch-replace", headers=auth, body={
        "ids": [id_a], "old": "a", "new": "a"})
    check("查找与替换文本相同时被拒绝", r.status == 400, f"{r.status} {r.text()[:120]}")

    # history
    r = request("GET", f"/admin/api/short-urls/{id_a}/history", headers=auth)
    entries = r.data() or []
    actions = [e.get("action") for e in entries]
    check("变更历史包含创建 / 编辑 / 批量替换",
          r.status == 200 and "short_url_create" in actions and "short_url_update" in actions
          and "short_url_batch_replace" in actions, f"{r.status} {actions[:8]}")
    replaced = [e for e in entries if e.get("action") == "short_url_batch_replace"]
    detail = replaced[0].get("detail") if replaced else {}
    check("批量替换历史带 before/after", isinstance(detail, dict)
          and detail.get("after") == "https://example.com/v132new-" + SUFFIX + "/a", detail)

    # --- 7) MCP endpoint ---
    r = request("POST", "/admin/api/api-keys", headers=auth, body={
        "name": "mcp-all-" + SUFFIX,
        "permissions": json.dumps(["short_urls.create", "short_urls.read", "analytics.read"]),
        "rate_limit": 600})
    d = r.data() or {}
    key_full = d.get("api_key") or ""
    if d.get("id"):
        key_ids.append(d["id"])
    r = request("POST", "/admin/api/api-keys", headers=auth, body={
        "name": "mcp-read-" + SUFFIX,
        "permissions": json.dumps(["short_urls.read"]),
        "rate_limit": 600})
    d = r.data() or {}
    key_read = d.get("api_key") or ""
    if d.get("id"):
        key_ids.append(d["id"])
    check("创建 MCP 测试 API Key", bool(key_full) and bool(key_read), r.text()[:160])

    def mcp(payload, key=key_full):
        return request("POST", "/mcp", headers={"X-API-Key": key}, body=payload)

    r = mcp({"jsonrpc": "2.0", "id": 1, "method": "initialize",
             "params": {"protocolVersion": "2025-06-18"}})
    res = (r.json or {}).get("result") or {}
    check("MCP initialize",
          r.status == 200 and res.get("protocolVersion") == "2025-06-18"
          and (res.get("serverInfo") or {}).get("name") == "dwz-shorturl",
          f"{r.status} {r.text()[:200]}")

    r = mcp({"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
    tools = ((r.json or {}).get("result") or {}).get("tools") or []
    names = sorted(t.get("name") for t in tools)
    check("MCP tools/list 返回 8 个工具",
          r.status == 200 and len(tools) == 8 and "create_short_link" in names and "get_link_stats" in names,
          names)

    r = mcp({"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {
        "name": "create_short_link",
        "arguments": {"long_url": "https://example.com/mcp-v132-" + SUFFIX,
                      "title": "MCP 创建", "notes": "由 AI 创建"}}})
    out = ((r.json or {}).get("result") or {})
    content = (out.get("content") or [{}])[0].get("text") or "{}"
    created = json.loads(content) if content.startswith("{") else {}
    mcp_link_id = created.get("id") or 0
    if mcp_link_id:
        link_ids.append(mcp_link_id)
    check("MCP create_short_link 创建短链",
          r.status == 200 and not out.get("isError") and created.get("title") == "MCP 创建"
          and created.get("notes") == "由 AI 创建" and bool(created.get("uid")) and bool(created.get("short_url")),
          f"{r.status} {r.text()[:260]}")

    r = mcp({"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": {
        "name": "list_short_links", "arguments": {"keyword": "mcp-v132-" + SUFFIX}}})
    out = ((r.json or {}).get("result") or {})
    content = (out.get("content") or [{}])[0].get("text") or "{}"
    listed = json.loads(content) if content.startswith("{") else {}
    check("MCP list_short_links 能查到刚创建的短链",
          not out.get("isError") and listed.get("total") == 1 and listed.get("items", [{}])[0].get("uid") == created.get("uid"),
          content[:200])

    r = mcp({"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": {
        "name": "update_short_link", "arguments": {"id": mcp_link_id, "status": 0}}})
    err = (r.json or {}).get("error") or {}
    check("MCP 缺少 short_urls.update 权限时被拒绝", err.get("code") == -32001, r.text()[:200])

    r = mcp({"jsonrpc": "2.0", "id": 6, "method": "tools/call", "params": {
        "name": "get_link_stats", "arguments": {"id": mcp_link_id}}})
    out = ((r.json or {}).get("result") or {})
    check("MCP get_link_stats 正常返回", not out.get("isError") and bool(out.get("content")), r.text()[:200])

    r = mcp({"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": {
        "name": "create_short_link", "arguments": {"long_url": "https://example.com/mcp-denied-" + SUFFIX}}},
            key=key_read)
    err = (r.json or {}).get("error") or {}
    check("MCP 只读 Key 创建短链被拒绝（-32001）", err.get("code") == -32001, r.text()[:200])

    r = request("POST", "/mcp", body={"jsonrpc": "2.0", "id": 8, "method": "ping"})
    err = (r.json or {}).get("error") or {}
    check("MCP 未携带 API Key 返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

    # llms.txt
    r = request("GET", "/llms.txt")
    check("llms.txt 可访问且描述 MCP", r.status == 200 and "MCP" in r.text() and "/mcp" in r.text(),
          f"{r.status} {r.text()[:120]}")

finally:
    # --- cleanup ---
    for lid in link_ids:
        try:
            request("DELETE", f"/admin/api/short-urls/{lid}", headers=auth)
        except Exception:
            pass
    if bio_id:
        try:
            request("DELETE", f"/admin/api/bio-pages/{bio_id}", headers=auth)
        except Exception:
            pass
    for kid in key_ids:
        try:
            request("DELETE", f"/admin/api/api-keys/{kid}", headers=auth)
        except Exception:
            pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
