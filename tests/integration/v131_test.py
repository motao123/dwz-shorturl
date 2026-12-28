#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v1.31 营销闭环集成测试（真实栈，deploy/e2e.sh 调用）。

覆盖：
  - 跳转中间页 + 图片像素信标（真人 200 中间页 / CSP 切换 / 机器人仍 302 / 非法像素拒绝）
  - 规则 2.0（OS / 浏览器 / 星期 / 时间段 / 日期范围 / 来源域名 / 省市条件的匹配与回落）
  - 二维码 2.0（SVG 模板 + 形状、PDF 打印版 ZIP 导出）
  - 城市级统计接口（provinces / cities）与 AI 来源归类（AI 助手）
  - 公开只读统计分享（开启 / 页面 / JSON / 非法 token / 关闭后失效）

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v131_test.py
"""
import datetime
import io
import json
import os
import random
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "admin")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
PASS = 0
FAIL = 0
BROWSER_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
              "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
IPHONE_UA = ("Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) "
             "AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1")
BOT_UA = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"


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


def check(name, cond, detail=""):
    global PASS, FAIL
    if cond:
        PASS += 1
        print("  PASS  " + name)
    else:
        FAIL += 1
        print("  FAIL  " + name + (" — " + str(detail)[:320] if detail else ""))


print("== Marketing loop integration tests (v1.31): %s ==" % BASE)

# --- admin login ---
r = request("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS})
token = ((r.json or {}).get("data") or {}).get("access_token") or ""
auth = {"Authorization": "Bearer " + token}
check("管理员登录", r.status == 200 and bool(token), f"{r.status} {r.text()[:140]}")

# --- 1) interstitial + pixel beacons ---
code_a = ("v131a" + SUFFIX)[:16]
url_a = f"https://example.com/v131?x=1&run={SUFFIX}"
r = request("POST", "/admin/api/short-urls", headers=auth, body={
    "url": url_a,
    "custom": code_a,
    "title": "v131 中间页",
    "interstitial_enabled": True,
    "interstitial_title": "即将前往活动页",
    "interstitial_message": "点击继续访问",
    "interstitial_delay": 5,
    "pixels": [
        {"type": "meta", "id": "123456"},
        {"type": "google", "id": "G-TEST131"},
        {"type": "custom", "url": "https://pixel.example.com/p.gif"}
    ]
})
link_a = r.data() or {}
id_a = link_a.get("id") or 0
check("创建带中间页与像素的短链", r.status == 200 and id_a > 0
      and link_a.get("interstitial_enabled") is True and link_a.get("interstitial_delay") == 5
      and len(link_a.get("pixels") or []) == 3, f"{r.status} {r.text()[:220]}")

r = request("GET", "/" + code_a, headers={"User-Agent": BROWSER_UA, "Accept": "text/html"})
body = r.text()
check("真人访问中间页返回 200 HTML（no-store + noindex）",
      r.status == 200 and "text/html" in r.header("Content-Type") and "no-store" in r.header("Cache-Control")
      and "noindex" in r.header("X-Robots-Tag"), f"{r.status} ct={r.header('Content-Type')}")
check("中间页包含 meta refresh 倒计时目标",
      'http-equiv="refresh"' in body and f'content="5;url=https://example.com/v131?x=1&amp;run={SUFFIX}"' in body, body[:260])
check("中间页包含标题、提示语与立即继续按钮",
      "即将前往活动页" in body and "点击继续访问" in body and "立即继续" in body)
check("中间页触发 Meta / GA / 自定义图片像素",
      "https://www.facebook.com/tr?id=123456&amp;ev=PageView&amp;noscript=1" in body
      and "https://www.google-analytics.com/g/collect?v=2&amp;tid=G-TEST131" in body
      and "https://pixel.example.com/p.gif" in body)
check("中间页不包含任何脚本", "<script" not in body.lower())
csp = r.header("Content-Security-Policy")
check("中间页 CSP 允许图片信标且禁止脚本",
      "script-src 'none'" in csp and "img-src https: http: data:" in csp, csp[:220])
check("内部策略标记 X-Dwz-Policy 不暴露给客户端", r.header("X-Dwz-Policy") == "", r.header("X-Dwz-Policy"))

r = request("GET", "/" + code_a, headers={"User-Agent": BOT_UA})
check("机器人访问仍直接 302（不显示中间页）",
      r.status == 302 and r.header("Location") == url_a,
      f"{r.status} {r.header('Location')}")

r = request("POST", "/admin/api/short-urls", headers=auth, body={
    "url": "https://example.com/v131-bad",
    "pixels": [{"type": "custom", "url": "javascript:alert(1)"}]
})
check("非法像素地址被拒绝", r.status == 400, f"{r.status} {r.text()[:160]}")

# --- 2) rule engine 2.0 ---
code_b = ("v131b" + SUFFIX)[:16]
url_b = f"https://example.com/v131b?run={SUFFIX}"
r = request("POST", "/admin/api/short-urls", headers=auth, body={
    "url": url_b,
    "custom": code_b,
    "title": "v131 规则与统计"
})
link_b = r.data() or {}
id_b = link_b.get("id") or 0
uid_b = link_b.get("uid") or code_b
check("创建规则测试短链", r.status == 200 and id_b > 0, f"{r.status} {r.text()[:180]}")

# 创建接口不接收标题，标题通过更新接口写入（分享页标题断言依赖它）。
r = request("PUT", f"/admin/api/short-urls/{id_b}", headers=auth, body={
    "long_url": url_b,
    "title": "v131 规则与统计"
})
check("更新短链标题（供公开统计页展示）",
      r.status == 200 and (r.data() or {}).get("title") == "v131 规则与统计",
      f"{r.status} {r.text()[:180]}")

tz8 = datetime.timezone(datetime.timedelta(hours=8))
today = datetime.datetime.now(tz8).date()
rules = [
    {
        "name": "iOS 微信来源命中",
        "priority": 5,
        "enabled": True,
        "conditions": {
            "os": ["ios"],
            "browsers": ["safari"],
            "weekdays": [0, 1, 2, 3, 4, 5, 6],
            "time_ranges": [{"start": "00:00", "end": "23:59"}],
            "date_range": {"start": (today - datetime.timedelta(days=1)).strftime("%Y-%m-%d"),
                           "end": (today + datetime.timedelta(days=1)).strftime("%Y-%m-%d")},
            "referers": ["mp.weixin.qq.com"]
        },
        "action": "redirect",
        "target_url": "https://example.com/rule-hit"
    },
    {
        "name": "广东省规则（本地测试 IP 无省市数据，不应命中）",
        "priority": 10,
        "enabled": True,
        "conditions": {"provinces": ["广东"], "cities": ["深圳市"]},
        "action": "redirect",
        "target_url": "https://example.com/rule-geo"
    }
]
r = request("PUT", f"/admin/api/short-urls/{id_b}/rules", headers=auth, body={"rules": rules})
saved_rules = (r.data() or {}).get("rules") or []
check("保存规则 2.0（新条件字段回显）", r.status == 200 and len(saved_rules) == 2
      and (saved_rules[0].get("conditions") or {}).get("os") == ["ios"]
      and (saved_rules[0].get("conditions") or {}).get("referers") == ["mp.weixin.qq.com"],
      f"{r.status} {r.text()[:200]}")

r = request("GET", "/" + code_b, headers={
    "User-Agent": IPHONE_UA,
    "Referer": "https://mp.weixin.qq.com/s/demo"
})
check("规则 2.0 命中（iOS + Safari + 时间段 + 来源域名）",
      r.status == 302 and r.header("Location") == "https://example.com/rule-hit",
      f"{r.status} {r.header('Location')}")

r = request("GET", "/" + code_b, headers={"User-Agent": BROWSER_UA})
check("条件不满足时回落默认长链",
      r.status == 302 and r.header("Location") == url_b,
      f"{r.status} {r.header('Location')}")

r = request("PUT", f"/admin/api/short-urls/{id_b}/rules", headers=auth, body={
    "rules": [{"priority": 1, "enabled": True, "conditions": {"os": ["beos"]},
               "action": "redirect", "target_url": "https://example.com/x"}]
})
check("非法操作系统条件被拒绝", r.status == 400, f"{r.status} {r.text()[:160]}")

# --- 3) QR 2.0: SVG template + PDF ---
r = request("POST", "/admin/api/short-urls/qrcodes", headers=auth, body={
    "ids": [id_b], "format": "svg", "template": "card", "shape": "dots",
    "title": "活动扫码", "caption": "扫码访问活动页", "size": 256
})
ok_svg = False
svg_detail = ""
if r.status == 200:
    try:
        zf = zipfile.ZipFile(io.BytesIO(r.body))
        names = zf.namelist()
        if len(names) == 1 and names[0].endswith(".svg"):
            svg = zf.read(names[0]).decode("utf-8", "replace")
            ok_svg = "<svg" in svg and "<circle" in svg and "活动扫码" in svg and "扫码访问活动页" in svg
        svg_detail = f"names={names}"
    except Exception as e:
        svg_detail = str(e)
check("二维码 SVG 卡片模板 + 圆点样式导出", r.status == 200 and ok_svg, f"{r.status} {svg_detail} {r.text()[:120] if r.status != 200 else ''}")

r = request("POST", "/admin/api/short-urls/qrcodes", headers=auth, body={
    "ids": [id_b], "format": "pdf", "size": 256
})
ok_pdf = False
pdf_detail = ""
if r.status == 200:
    try:
        zf = zipfile.ZipFile(io.BytesIO(r.body))
        names = zf.namelist()
        if len(names) == 1 and names[0].endswith(".pdf"):
            content = zf.read(names[0])
            ok_pdf = content.startswith(b"%PDF-1.4") and b"/DCTDecode" in content and content.rstrip().endswith(b"%%EOF")
        pdf_detail = f"names={names}"
    except Exception as e:
        pdf_detail = str(e)
check("二维码 PDF 打印版导出", r.status == 200 and ok_pdf, f"{r.status} {pdf_detail}")

# --- 4) province/city stats + AI referrer ---
r = request("GET", "/admin/api/stats/provinces?limit=12", headers=auth)
check("GET /admin/api/stats/provinces 返回数组", r.status == 200 and isinstance(r.data(), list), f"{r.status} {r.text()[:140]}")
r = request("GET", "/admin/api/stats/cities?limit=12", headers=auth)
check("GET /admin/api/stats/cities 返回数组", r.status == 200 and isinstance(r.data(), list), f"{r.status} {r.text()[:140]}")

r = request("GET", "/" + code_b, headers={"User-Agent": BROWSER_UA, "Referer": "https://chatgpt.com/"})
check("AI 来源点击跳转成功", r.status == 302, f"{r.status}")

ai_seen = False
stats = {}
for _ in range(12):
    time.sleep(1)
    rs = request("GET", f"/admin/api/stats/link/{id_b}", headers=auth)
    stats = rs.data() or {}
    ref_types = stats.get("referrer_types") or []
    if any(p.get("label") == "AI 助手" and int(p.get("clicks") or 0) > 0 for p in ref_types):
        ai_seen = True
        break
check("链接统计包含 AI 助手来源", ai_seen, json.dumps(stats.get("referrer_types"), ensure_ascii=False))
check("链接统计包含省份/城市字段",
      isinstance(stats.get("provinces"), list) and isinstance(stats.get("cities"), list),
      str(list(stats.keys()))[:200])

# --- 5) public read-only stats share ---
r = request("POST", f"/admin/api/short-urls/{id_b}/public-stats", headers=auth)
share = r.data() or {}
share_token = share.get("token") or ""
share_url = share.get("url") or ""
check("开启公开统计分享（返回 32 位 token 与分享地址）",
      r.status == 200 and share.get("enabled") is True and bool(re.fullmatch(r"[0-9a-f]{32}", share_token))
      and ("/share/" + share_token) in share_url, f"{r.status} {r.text()[:200]}")

r = request("GET", "/public/api/v1/stats/share/" + share_token)
pub = r.data() or {}
check("公开统计 JSON 无需登录且返回脱敏统计",
      r.status == 200 and pub.get("uid") == uid_b and int(pub.get("total") or 0) >= 1
      and all(k in pub for k in ("trend", "countries", "provinces", "cities", "devices", "browsers", "referrer_types"))
      and "long_url" not in pub,
      f"{r.status} {r.text()[:220]}")

r = request("GET", "/share/" + share_token)
page = r.text()
check("公开统计页面（SSR，无脚本）可访问且展示标题与累计点击",
      r.status == 200 and "text/html" in r.header("Content-Type")
      and "v131 规则与统计" in page and "累计点击" in page and "share-list" in page and "<script" not in page.lower(),
      f"{r.status} {page[:160]}")

r = request("GET", "/public/api/v1/stats/share/" + "0" * 32)
check("未知分享 token 返回 404", r.status == 404, f"{r.status}")
r = request("GET", "/share/" + "0" * 32)
check("未知分享页面返回 404", r.status == 404, f"{r.status}")

r = request("POST", f"/admin/api/short-urls/{id_b}/public-stats", headers=auth)
check("重复开启复用同一 token", r.status == 200 and (r.data() or {}).get("token") == share_token,
      f"{r.status} {r.text()[:160]}")

r = request("DELETE", f"/admin/api/short-urls/{id_b}/public-stats", headers=auth)
check("关闭公开统计分享", r.status == 200 and (r.data() or {}).get("enabled") is False, f"{r.status} {r.text()[:160]}")
check("关闭后分享 JSON 立即 404", request("GET", "/public/api/v1/stats/share/" + share_token).status == 404)
check("关闭后分享页面立即 404", request("GET", "/share/" + share_token).status == 404)

# --- cleanup ---
for lid in (id_a, id_b):
    if lid:
        request("DELETE", f"/admin/api/short-urls/{lid}", headers=auth)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
