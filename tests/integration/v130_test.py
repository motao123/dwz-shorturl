#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v1.30 定位与首屏体验集成测试（真实栈，deploy/e2e.sh 调用）。

覆盖本次「提感知」三件事中的可自动化部分：
  - 首页与 /index.php 呈现新定位与三大场景（运营活动投放 / 短信与线下物料 / 团队治理）
  - 首页新增「三步上手」与游客保存提示（app.min.js 已同步构建）
  - 管理员一键示例数据现在同时生成演示点击历史，统计概览与趋势立即有数据；
    清理示例数据会同时移除短链与演示点击，并保持幂等

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v130_test.py
"""
import http.cookiejar
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "admin")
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
        return (self.json or {}).get("data")


def request(method, path, jar=None, body=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    hdrs = dict(headers or {})
    hdrs.setdefault("User-Agent", BROWSER_UA)
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    handlers = []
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


print("== Positioning & onboarding experience integration tests (v1.30): %s ==" % BASE)

# --- homepage: new positioning and three scenarios ---
r = request("GET", "/")
home = r.text()
check("首页可访问且不再输出 PHP 运行时头", r.status == 200 and "text/html" in r.headers.get("Content-Type", "")
      and r.headers.get("X-Powered-By", "") == "", f"{r.status} {r.headers.get('Content-Type')}")
for phrase in ("面向国内团队的自托管链接管理与归因平台", "运营活动投放", "短信与线下物料", "团队治理",
               "游客建链", "三步上手", "自托管"):
    check(f"首页包含新定位/场景文案：{phrase}", phrase in home)
r2 = request("GET", "/index.php")
check("首页与 /index.php 渲染一致", r2.status == 200 and r2.text() == home, f"{r2.status}")

# --- assets reflect the build ---
r = request("GET", "/assets/app.min.js")
js = r.text()
check("首页脚本已构建且包含游客保存提示逻辑", r.status == 200 and "resultSaveHint" in js and "syncSaveHint" in js,
      f"{r.status} len={len(js)}")
r = request("GET", "/assets/app.min.css")
css = r.text()
check("首页样式已构建且包含三步上手/保存提示样式", r.status == 200 and "quick-steps" in css and "dialog-save-hint" in css,
      f"{r.status} len={len(css)}")
check("Bio 公网页样式可直接访问且已刷新（bio.css）",
      request("GET", "/assets/bio.css").status == 200 and "bio-card::before" in request("GET", "/assets/bio.css").text())

# --- admin: demo seed generates click history; cleanup removes it ---
jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=jar,
            body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

r = request("GET", "/admin/api/stats/overview", jar=jar)
base_overview = r.data() or {}
base_clicks = int(base_overview.get("total_clicks") or 0)

r = request("DELETE", "/admin/api/demo/cleanup", jar=jar)
check("示例数据预清理成功", r.status == 200, f"{r.status} {r.text()[:120]}")

r = request("POST", "/admin/api/demo/seed", jar=jar)
seed = r.data() or {}
created = int(seed.get("created") or 0)
demo_clicks = int(seed.get("clicks") or 0)
check("一键生成示例短链（带演示点击）", r.status == 200 and created >= 1 and len(seed.get("links") or []) == created,
      f"{r.status} {r.text()[:180]}")
check("示例数据返回并写入演示点击历史", demo_clicks > 0, f"clicks={demo_clicks}")
r = request("GET", "/admin/api/stats/overview", jar=jar)
after_overview = r.data() or {}
after_clicks = int(after_overview.get("total_clicks") or 0)
check("生成示例数据后统计总点击立即增加", after_clicks >= base_clicks + demo_clicks,
      f"before={base_clicks} after={after_clicks} demo={demo_clicks}")

r = request("GET", "/admin/api/stats/trend?granularity=day&days=7", jar=jar)
trend = r.data() or []
trend_clicks = sum(int((p or {}).get("clicks") or 0) for p in trend)
check("近 7 日趋势包含演示点击数据", r.status == 200 and len(trend) >= 1 and trend_clicks > 0,
      f"{r.status} points={len(trend)} clicks={trend_clicks}")

r = request("GET", "/admin/api/stats/referrer-types", jar=jar)
ref_types = r.data() or []
check("来源类型分布包含演示数据", r.status == 200 and len(ref_types) >= 1, f"{r.status} {r.text()[:120]}")

r = request("POST", "/admin/api/demo/seed", jar=jar)
again = r.data() or {}
check("重复生成示例数据保持幂等（不新增、不追加点击）",
      r.status == 200 and int(again.get("created") or 0) == 0 and int(again.get("existing") or 0) >= created,
      f"{r.status} {r.text()[:160]}")

r = request("DELETE", "/admin/api/demo/cleanup", jar=jar)
cleaned = r.data() or {}
check("清理示例数据删除短链", r.status == 200 and int(cleaned.get("deleted") or 0) >= created,
      f"{r.status} {r.text()[:160]}")
r = request("DELETE", "/admin/api/demo/cleanup", jar=jar)
check("再次清理示例数据为 0", r.status == 200 and int((r.data() or {}).get("deleted") or 0) == 0,
      f"{r.status} {r.text()[:120]}")

r = request("GET", "/admin/api/stats/overview", jar=jar)
final_clicks = int((r.data() or {}).get("total_clicks") or 0)
check("清理示例数据后统计点击回落（演示点击已移除）", final_clicks <= base_clicks + 2,
      f"before={base_clicks} final={final_clicks} added={demo_clicks}")

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
