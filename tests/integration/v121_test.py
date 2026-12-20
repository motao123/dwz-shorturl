#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""企业身份与增长闭环集成测试（真实栈，deploy/e2e.sh 调用，v1.21）。

覆盖：
  - SAML 2.0 SSO：状态接口、SP 元数据、启用配置后登录跳转与 ACS 错误处理
  - SCIM 2.0：Token 鉴权、Users 全生命周期（创建/过滤/PATCH/PUT/删除/冲突）、
    Groups 映射角色与成员管理
  - Link-in-bio：CRUD、公网 SSR 转义/未发布 404、链接点击计数、更新保留点击数
  - 转化追踪：conv_track 跳转附带 dwz_cid（机器人不附带）、/conv.js、CORS 预检、
    公开事件上报、管理端明细与汇总、异常参数拒绝

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v121_test.py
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
PASS = 0
FAIL = 0
CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
SCIM_TOKEN = "scim_it_token_" + SUFFIX + "_abcdef"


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


print("== Enterprise & growth completion integration tests (v1.21): %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

created_link_ids = []
bio_ids = []
scim_user_id = ""
scim_group_id = ""
saml_meta_xml = (
    '<?xml version="1.0" encoding="UTF-8"?>'
    '<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="https://idp.example.test">'
    '  <IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">'
    '    <SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="https://idp.example.test/sso"/>'
    '    <SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="https://idp.example.test/sso"/>'
    '  </IDPSSODescriptor>'
    '</EntityDescriptor>'
)


def set_config(items):
    return request("PUT", "/admin/api/configs", jar=jar, body={
        "configs": [{"config_key": k, "config_value": v} for k, v in items]
    })


def scim(method, path, body=None, token=SCIM_TOKEN, headers=None):
    hdrs = dict(headers or {})
    if token:
        hdrs["Authorization"] = "Bearer " + token
    return request(method, "/scim/v2" + path, body=body, headers=hdrs)


try:
    # ============================================================
    # 1) SAML 2.0 SSO
    # ============================================================
    r = request("GET", "/admin/api/auth/saml/status")
    d = r.data() or {}
    check("SAML 默认关闭", r.status == 200 and d.get("enabled") is False and d.get("login_url") == "/admin/api/auth/saml/login",
          f"{r.status} {r.text()[:160]}")

    r = request("GET", "/admin/api/auth/saml/metadata")
    meta = r.text()
    check("SAML SP 元数据可下载且包含 ACS 与证书",
          r.status == 200 and "EntityDescriptor" in meta and "/admin/api/auth/saml/acs" in meta and "X509Certificate" in meta
          and "samlmetadata+xml" in r.header("Content-Type"), f"{r.status} {r.header('Content-Type')} {meta[:120]}")

    r = set_config([
        ("security.saml_enabled", "true"),
        ("security.saml_idp_metadata_xml", saml_meta_xml),
        ("security.saml_display_name", "集成测试 SAML"),
        ("security.saml_idp_metadata_url", ""),
    ])
    check("写入 SAML 配置成功", r.status == 200, f"{r.status} {r.text()[:160]}")

    r = request("GET", "/admin/api/auth/saml/status")
    d = r.data() or {}
    check("启用后 SAML 状态返回显示名", r.status == 200 and d.get("enabled") is True and d.get("display_name") == "集成测试 SAML",
          f"{r.status} {r.text()[:160]}")

    r = request("GET", "/admin/api/auth/saml/login?redirect=/admin/stats")
    loc = r.header("Location")
    q = urllib.parse.parse_qs(urllib.parse.urlparse(loc).query)
    check("SAML 登录跳转到 IdP 并携带 SAMLRequest/RelayState",
          r.status == 302 and loc.startswith("https://idp.example.test/sso?") and "SAMLRequest" in q and "RelayState" in q,
          f"{r.status} {loc[:160]}")

    r = request("POST", "/admin/api/auth/saml/acs", raw=b"", headers={"Content-Type": "application/x-www-form-urlencoded"})
    check("缺少状态 Cookie 的 ACS 回调被拒绝并跳回登录页",
          r.status == 302 and "/admin/login?sso_error=" in r.header("Location"), f"{r.status} {r.header('Location')[:160]}")

    r = set_config([("security.saml_enabled", "false"), ("security.saml_idp_metadata_xml", "")])
    r = request("GET", "/admin/api/auth/saml/status")
    d = r.data() or {}
    check("恢复 SAML 关闭状态", r.status == 200 and d.get("enabled") is False, f"{r.status} {r.text()[:120]}")

    # ============================================================
    # 2) SCIM 2.0
    # ============================================================
    r = scim("GET", "/Users", token="whatever")
    check("SCIM 默认关闭时返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")

    r = set_config([
        ("security.scim_enabled", "true"),
        ("security.scim_token", SCIM_TOKEN),
        ("security.scim_default_role", "viewer"),
    ])
    check("写入 SCIM 配置成功", r.status == 200, f"{r.status} {r.text()[:160]}")

    r = scim("GET", "/ServiceProviderConfig", token="")
    check("SCIM 缺少 Bearer Token 返回 401", r.status == 401 and "Bearer" in r.header("WWW-Authenticate"),
          f"{r.status} www={r.header('WWW-Authenticate')!r}")
    r = scim("GET", "/ServiceProviderConfig", token="wrong-token-000000")
    check("SCIM 错误 Token 返回 401", r.status == 401, f"{r.status}")

    r = scim("GET", "/ServiceProviderConfig")
    d = r.json or {}
    check("SCIM ServiceProviderConfig 返回 PATCH/filter 能力",
          r.status == 200 and (d.get("patch") or {}).get("supported") is True and (d.get("filter") or {}).get("supported") is True
          and "scim+json" in r.header("Content-Type"), f"{r.status} {r.text()[:160]}")
    r = scim("GET", "/Schemas")
    d = r.json or {}
    check("SCIM Schemas 返回 User 与 Group", r.status == 200 and d.get("totalResults") == 2, f"{r.status} {r.text()[:120]}")
    r = scim("GET", "/ResourceTypes")
    d = r.json or {}
    check("SCIM ResourceTypes 返回 2 项", r.status == 200 and d.get("totalResults") == 2, f"{r.status} {r.text()[:120]}")

    scim_username = "scim.it.%s@example.test" % SUFFIX
    scim_external = "scim-ext-" + SUFFIX
    r = scim("POST", "/Users", body={
        "schemas": ["urn:ietf:params:scim:schemas:core:2.0:User"],
        "externalId": scim_external,
        "userName": scim_username,
        "displayName": "SCIM Integration User",
        "emails": [{"value": scim_username, "type": "work", "primary": True}],
        "active": True,
    })
    d = r.json or {}
    scim_user_id = str(d.get("id") or "")
    check("SCIM 创建用户返回 201 且保留 userName/externalId",
          r.status == 201 and bool(scim_user_id) and d.get("userName") == scim_username and d.get("externalId") == scim_external
          and d.get("active") is True and (d.get("emails") or [{}])[0].get("value") == scim_username
          and r.header("Location") == "/scim/v2/Users/" + scim_user_id,
          f"{r.status} {r.text()[:200]}")

    r = scim("POST", "/Users", body={"userName": scim_username, "externalId": scim_external, "emails": [{"value": scim_username}]})
    check("SCIM 重复创建用户返回 409", r.status == 409, f"{r.status} {r.text()[:120]}")

    r = scim("GET", "/Users?filter=" + urllib.parse.quote('userName eq "%s"' % scim_username))
    d = r.json or {}
    check("SCIM 按 userName 过滤命中新用户",
          r.status == 200 and d.get("totalResults") == 1 and len(d.get("Resources") or []) == 1
          and str((d.get("Resources") or [{}])[0].get("id")) == scim_user_id, f"{r.status} {r.text()[:160]}")
    r = scim("GET", "/Users?filter=" + urllib.parse.quote('externalId eq "%s"' % scim_external))
    d = r.json or {}
    check("SCIM 按 externalId 过滤命中新用户", r.status == 200 and d.get("totalResults") == 1, f"{r.status} {r.text()[:120]}")

    r = scim("GET", "/Users/" + scim_user_id)
    check("SCIM 读取单个用户", r.status == 200 and (r.json or {}).get("userName") == scim_username, f"{r.status} {r.text()[:120]}")

    r = scim("PATCH", "/Users/" + scim_user_id, body={
        "schemas": ["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
        "Operations": [{"op": "replace", "value": {"active": False, "displayName": "SCIM Disabled User"}}],
    })
    d = r.json or {}
    check("SCIM PATCH 停用用户并更新显示名",
          r.status == 200 and d.get("active") is False and d.get("displayName") == "SCIM Disabled User",
          f"{r.status} {r.text()[:160]}")

    r = scim("PUT", "/Users/" + scim_user_id, body={
        "userName": scim_username, "externalId": scim_external, "displayName": "SCIM Active User",
        "emails": [{"value": scim_username, "primary": True}], "active": True,
    })
    d = r.json or {}
    check("SCIM PUT 重新启用用户", r.status == 200 and d.get("active") is True and d.get("displayName") == "SCIM Active User",
          f"{r.status} {r.text()[:160]}")

    r = scim("GET", "/Users?filter=" + urllib.parse.quote("complex and unsupported"))
    check("SCIM 复杂过滤表达式被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

    # Groups -> roles + membership
    r = scim("POST", "/Groups", body={
        "displayName": "SCIM Engineering " + SUFFIX, "externalId": "scim-grp-" + SUFFIX,
        "members": [{"value": scim_user_id}],
    })
    d = r.json or {}
    scim_group_id = str(d.get("id") or "")
    check("SCIM 创建分组并关联成员",
          r.status == 201 and bool(scim_group_id) and d.get("displayName") == "SCIM Engineering " + SUFFIX
          and len(d.get("members") or []) == 1 and str((d.get("members") or [{}])[0].get("value")) == scim_user_id,
          f"{r.status} {r.text()[:200]}")

    r = scim("GET", "/Groups?filter=" + urllib.parse.quote('displayName co "SCIM Engineering %s"' % SUFFIX))
    d = r.json or {}
    check("SCIM 分组过滤命中新分组", r.status == 200 and d.get("totalResults", 0) >= 1, f"{r.status} {r.text()[:160]}")

    r = scim("PATCH", "/Groups/" + scim_group_id, body={
        "Operations": [{"op": "remove", "path": 'members[value eq "%s"]' % scim_user_id}],
    })
    d = r.json or {}
    check("SCIM PATCH 移除分组成员", r.status == 200 and len(d.get("members") or []) == 0, f"{r.status} {r.text()[:160]}")

    r = scim("PATCH", "/Groups/" + scim_group_id, body={
        "Operations": [
            {"op": "add", "path": "members", "value": [{"value": scim_user_id}]},
            {"op": "replace", "path": "displayName", "value": "SCIM Eng Renamed " + SUFFIX},
        ],
    })
    d = r.json or {}
    check("SCIM PATCH 添加成员并重命名分组",
          r.status == 200 and len(d.get("members") or []) == 1 and d.get("displayName") == "SCIM Eng Renamed " + SUFFIX,
          f"{r.status} {r.text()[:160]}")

    r = scim("GET", "/Groups/" + scim_group_id)
    d = r.json or {}
    check("SCIM 读取分组包含成员", r.status == 200 and len(d.get("members") or []) == 1, f"{r.status} {r.text()[:160]}")

    # ============================================================
    # 3) Link-in-bio
    # ============================================================
    bio_slug = "it-bio-" + SUFFIX
    r = request("POST", "/admin/api/bio-pages", jar=jar, body={
        "slug": bio_slug, "title": "集成 <测试> & Bio", "bio": "欢迎来到我的主页", "theme": "dark", "published": True,
        "links": [
            {"title": "官网", "url": "https://example.com/landing?from=bio", "description": "主站"},
            {"title": "文档", "url": "https://example.com/docs", "description": ""},
        ],
    })
    d = r.data() or {}
    bio_id = d.get("id") or 0
    if bio_id:
        bio_ids.append(bio_id)
    bio_links = d.get("links") or []
    check("创建个人主页并返回链接",
          r.status == 200 and bio_id > 0 and len(bio_links) == 2 and bio_links[0].get("title") == "官网", f"{r.status} {r.text()[:200]}")

    r = request("POST", "/admin/api/bio-pages", jar=jar, body={"slug": bio_slug, "title": "dup"})
    check("重复个人主页短路径被拒绝（409）", r.status == 409, f"{r.status} {r.text()[:120]}")
    r = request("POST", "/admin/api/bio-pages", jar=jar, body={"slug": "Bad Slug", "title": "x"})
    check("非法 slug 被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")
    r = request("POST", "/admin/api/bio-pages", jar=jar, body={
        "slug": bio_slug + "-bad", "title": "x", "links": [{"title": "bad", "url": "http://127.0.0.1/internal"}],
    })
    check("个人主页内网链接被 SSRF 校验拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = request("GET", "/bio/" + bio_slug)
    html = r.text()
    check("公网个人主页 200 且转义标题并渲染链接",
          r.status == 200 and "集成 &lt;测试&gt; &amp; Bio" in html and "集成 <测试>" not in html
          and "/bio/%s/go/%s" % (bio_slug, bio_links[0].get("id")) in html and "欢迎来到我的主页" in html
          and "/assets/bio.css" in html, f"{r.status} {html[:220]}")

    r = request("GET", "/bio/%s/go/%s" % (bio_slug, bio_links[0].get("id")), headers={"User-Agent": CHROME_UA})
    check("个人主页链接跳转 302 到目标地址", r.status == 302 and r.header("Location") == "https://example.com/landing?from=bio",
          f"{r.status} {r.header('Location')}")
    r = request("GET", "/bio/%s/go/999999" % bio_slug)
    check("不存在的个人主页链接返回 404", r.status == 404, f"{r.status}")

    r = request("GET", "/admin/api/bio-pages", jar=jar)
    rows = r.data() if isinstance(r.data(), list) else []
    row = next((x for x in rows if x.get("id") == bio_id), {})
    check("个人主页列表包含链接数与点击/访问计数",
          r.status == 200 and row.get("link_count") == 2 and row.get("click_total") == 1 and (row.get("views") or 0) >= 1,
          f"{r.status} {str(row)[:200]}")

    r = request("PUT", "/admin/api/bio-pages/%d" % bio_id, jar=jar, body={
        "slug": bio_slug, "title": "改名后的主页", "bio": "updated", "theme": "auto", "published": True,
        "links": [
            {"id": bio_links[0].get("id"), "title": "官网（保留）", "url": "https://example.com/landing?from=bio", "description": "keep"},
            {"title": "新增链接", "url": "https://example.com/new", "description": "new"},
        ],
    })
    d = r.data() or {}
    upd_links = d.get("links") or []
    check("更新个人主页保留原链接点击并移除旧链接",
          r.status == 200 and len(upd_links) == 2 and upd_links[0].get("id") == bio_links[0].get("id")
          and upd_links[0].get("clicks") == 1 and upd_links[1].get("title") == "新增链接",
          f"{r.status} {r.text()[:200]}")

    # Unpublish -> public 404, then cleanup.
    r = request("PUT", "/admin/api/bio-pages/%d" % bio_id, jar=jar, body={
        "slug": bio_slug, "title": "改名后的主页", "bio": "updated", "theme": "auto", "published": False,
    })
    check("取消发布个人主页", r.status == 200, f"{r.status} {r.text()[:120]}")
    r = request("GET", "/bio/" + bio_slug)
    check("未发布个人主页公网返回 404", r.status == 404, f"{r.status}")

    # ============================================================
    # 4) 转化追踪
    # ============================================================
    conv_url = "https://example.com/offer?plan=pro&click_id=old"
    r = request("POST", "/admin/api/short-urls", jar=jar, body={
        "url": conv_url, "title": "转化追踪测试", "conv_track": True, "forward_query": True,
    })
    d = r.data() or {}
    conv_link_id = d.get("id") or 0
    conv_uid = d.get("uid") or ""
    if conv_link_id:
        created_link_ids.append(conv_link_id)
    check("创建开启转化追踪的短链", r.status == 200 and conv_link_id > 0 and bool(conv_uid) and d.get("conv_track") is True,
          f"{r.status} {r.text()[:200]}")

    r = request("GET", "/" + conv_uid + "?utm_source=spring&click_id=visitor", headers={"User-Agent": CHROME_UA})
    loc = r.header("Location")
    q = urllib.parse.parse_qs(urllib.parse.urlparse(loc).query)
    conv_cid = (q.get("dwz_cid") or [""])[0]
    check("转化短链 302 目标附带 24 位 dwz_cid 且覆盖访客同名参数",
          r.status == 302 and len(conv_cid) == 24 and all(ch in "0123456789abcdef" for ch in conv_cid)
          and q.get("click_id") == ["old"] and q.get("utm_source") == ["spring"] and q.get("plan") == ["pro"],
          f"{r.status} loc={loc}")

    # Bot visits must not receive a click id (nothing to mis-attribute).
    r = request("GET", "/" + conv_uid, headers={"User-Agent": "TelegramBot (like TwitterBot)"})
    bot_loc = r.header("Location")
    check("机器人访问转化短链不附带 dwz_cid", r.status == 302 and "dwz_cid=" not in bot_loc, f"{r.status} {bot_loc}")

    r = request("GET", "/conv.js")
    check("转化脚本 /conv.js 可访问且暴露 dwzTrack",
          r.status == 200 and "window.dwzTrack" in r.text() and "/public/api/v1/conversions" in r.text()
          and "javascript" in r.header("Content-Type"), f"{r.status} {r.header('Content-Type')}")
    r = request("OPTIONS", "/public/api/v1/conversions")
    check("转化上报 CORS 预检返回 204 与允许头",
          r.status == 204 and r.header("Access-Control-Allow-Origin") == "*"
          and "POST" in r.header("Access-Control-Allow-Methods"), f"{r.status} {r.headers}")

    r = request("POST", "/public/api/v1/conversions", body={"click_id": "short", "event": "signup"})
    check("非法 click_id 上报被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")
    r = request("POST", "/public/api/v1/conversions", body={"click_id": "f" * 24, "event": "signup"})
    check("未落库 click_id 上报返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")

    conv_resp = None
    conv_event_ok = False
    used_cid = ""
    payload_tpl = lambda cid, ev, val, cur, meta: {
        "click_id": cid, "event": ev, "value": val, "currency": cur,
        "url": "https://example.com/thanks?from=offer", "referrer": "https://example.com/offer",
        "metadata": meta,
    }
    for attempt in range(20):
        cid = conv_cid if attempt == 0 else conv_cid
        r = request("POST", "/public/api/v1/conversions",
                    body=payload_tpl(cid, "Signup", 99.5, "cny", {"plan": "pro"}),
                    headers={"User-Agent": CHROME_UA})
        if r.status == 200:
            conv_resp = r
            used_cid = cid
            break
        time.sleep(0.4)
    check("人类点击落库后公开转化上报成功", conv_resp is not None and (conv_resp.data() or {}).get("id"),
          f"{conv_resp.status if conv_resp else 'none'} {conv_resp.text()[:140] if conv_resp else ''}")
    r = request("POST", "/public/api/v1/conversions",
                body=payload_tpl(conv_cid, "purchase", 10, "", None), headers={"User-Agent": CHROME_UA})
    check("同一短链可继续上报其他目标事件", r.status == 200, f"{r.status} {r.text()[:120]}")
    r = request("POST", "/public/api/v1/conversions",
                body=payload_tpl(conv_cid, "bad event!", 1, "CNY", None), headers={"User-Agent": CHROME_UA})
    check("非法事件名被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = request("GET", "/admin/api/conversions?event=signup&uid=" + conv_uid, jar=jar)
    d = r.data() or {}
    items = d.get("list") or []
    check("管理端转化明细按事件与短码过滤",
          r.status == 200 and d.get("total") == 1 and len(items) == 1
          and items[0].get("event_name") == "signup" and items[0].get("uid") == conv_uid
          and abs(float(items[0].get("value") or 0) - 99.5) < 0.01 and items[0].get("currency") == "CNY"
          and "pro" in (items[0].get("metadata") or "") and items[0].get("click_id") == conv_cid,
          f"{r.status} {r.text()[:260]}")
    stored_ip = items[0].get("ip", "") if items else ""
    check("转化明细中保存的访客 IP 遵循截断策略（IPv4 /24 保留网段前缀）",
          bool(stored_ip) and stored_ip.endswith(".0") and len(stored_ip) <= 15, f"ip={stored_ip!r}")

    r = request("GET", "/admin/api/conversions/summary", jar=jar)
    d = r.data() or {}
    by_event = d.get("by_event") or []
    by_link = d.get("by_link") or []
    ev_row = next((x for x in by_event if x.get("event_name") == "signup"), {})
    link_row = next((x for x in by_link if x.get("uid") == conv_uid), {})
    check("管理端转化汇总按事件/短链聚合",
          r.status == 200 and (d.get("total_events") or 0) >= 2 and abs(float(d.get("total_value") or 0) - 109.5) < 0.01
          and ev_row.get("count", 0) >= 1 and abs(float(ev_row.get("total_value") or 0) - 99.5) < 0.01
          and link_row.get("count") == 2 and abs(float(link_row.get("total_value") or 0) - 109.5) < 0.01,
          f"{r.status} {r.text()[:320]}")

    r = request("GET", "/admin/api/conversions?date_from=not-a-date", jar=jar)
    check("转化明细非法日期参数被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")
    r = request("GET", "/admin/api/conversions?uid=nonexistent" + SUFFIX, jar=jar)
    d = r.data() or {}
    check("转化明细按不存在短码过滤返回空", r.status == 200 and d.get("total") == 0, f"{r.status} {r.text()[:140]}")

finally:
    # ---------- Cleanup: SCIM / bio / short links / configs ----------
    try:
        if scim_group_id:
            scim("DELETE", "/Groups/" + scim_group_id)
        if scim_user_id:
            scim("DELETE", "/Users/" + scim_user_id)
    except Exception:
        pass
    try:
        for bid in bio_ids:
            request("DELETE", "/admin/api/bio-pages/%d" % bid, jar=jar)
    except Exception:
        pass
    try:
        for lid in created_link_ids:
            request("DELETE", "/admin/api/short-urls/%d" % lid, jar=jar)
    except Exception:
        pass
    try:
        set_config([
            ("security.saml_enabled", "false"),
            ("security.saml_idp_metadata_xml", ""),
            ("security.scim_enabled", "false"),
            ("security.scim_token", ""),
        ])
    except Exception:
        pass
    # Confirm SCIM is closed again.
    try:
        r = scim("GET", "/Users", token=SCIM_TOKEN)
        check("清理后 SCIM 恢复关闭状态（404）", r.status == 404, f"{r.status} {r.text()[:100]}")
    except Exception:
        pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
