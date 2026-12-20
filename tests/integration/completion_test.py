#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""收尾增强集成测试（真实栈，deploy/e2e.sh 调用，v1.20）。

覆盖：
  - 公开统计 API 点击明细 /public/api/v1/analytics/clicks（分页字段、uid 过滤、Bot 排除）与 scope 校验
  - UTM 预设 CRUD（创建/列表/重名拒绝/更新/删除）
  - OG 预览图片本地上传（data URL 校验、公网只读访问 /public/og-images/:token、ETag 304、非法格式拒绝）
  - 一键示例数据（生成幂等、清理只删 is_demo=1、再次清理为 0）
  - 定时邮件报表 CRUD + 立即执行（无 SMTP 时记录未发送状态）
  - 远端导入的参数校验（YOURLS 不支持、内网地址 SSRF 拒绝）
  - GeoIP 一键检测接口
  - 结束时清理全部测试数据

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/completion_test.py
"""
import base64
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
BOT_UA = "TelegramBot (like TwitterBot)"
# 1x1 transparent PNG
PNG_B64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="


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


def admin(method, path, body=None, jar=None):
    return request(method, path, jar=jar, body=body)


print("== Completion features integration tests: %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = admin("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS}, jar=jar)
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

key = None
key_limited = None
schedule_ids = []
utm_ids = []
created_links = []

try:
    # ---------------- UTM presets ----------------
    r = admin("POST", "/admin/api/utm-presets", jar=jar, body={
        "name": "双十二-" + SUFFIX, "source": "newsletter", "medium": "email", "campaign": "double12",
    })
    d = r.data() or {}
    utm_id = d.get("id") or 0
    if utm_id:
        utm_ids.append(utm_id)
    check("创建 UTM 预设", r.status == 200 and utm_id > 0 and d.get("source") == "newsletter", f"{r.status} {r.text()[:160]}")

    r = admin("POST", "/admin/api/utm-presets", jar=jar, body={"name": "双十二-" + SUFFIX, "source": "x"})
    check("同名 UTM 预设被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = admin("POST", "/admin/api/utm-presets", jar=jar, body={"name": "空参数-" + SUFFIX})
    check("未填写任何 UTM 参数的预设被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = admin("GET", "/admin/api/utm-presets", jar=jar)
    rows = r.data() if isinstance(r.data(), list) else []
    check("UTM 预设列表包含新建项", r.status == 200 and any(x.get("id") == utm_id for x in rows), f"{r.status} {str(rows)[:160]}")

    if utm_id:
        r = admin("PUT", f"/admin/api/utm-presets/{utm_id}", jar=jar, body={
            "name": "双十二改-" + SUFFIX, "source": "wechat", "medium": "social", "campaign": "double12",
        })
        d = r.data() or {}
        check("更新 UTM 预设", r.status == 200 and d.get("name") == "双十二改-" + SUFFIX and d.get("source") == "wechat",
              f"{r.status} {r.text()[:160]}")
        r = admin("DELETE", f"/admin/api/utm-presets/{utm_id}", jar=jar)
        check("删除 UTM 预设", r.status == 200, f"{r.status} {r.text()[:120]}")
        if r.status == 200:
            utm_ids.remove(utm_id)

    # ---------------- OG image upload + public serve ----------------
    png_bytes = base64.b64decode(PNG_B64)
    r = admin("POST", "/admin/api/og-images", jar=jar, body={"data": "data:image/png;base64," + PNG_B64})
    d = r.data() or {}
    og_url = d.get("url") or ""
    check("上传 OG 预览图片返回公网 URL 与 token",
          r.status == 200 and bool(d.get("token")) and og_url.endswith("/public/og-images/" + str(d.get("token")))
          and d.get("size_bytes") == len(png_bytes), f"{r.status} {r.text()[:180]}")
    if og_url:
        parsed = urllib.parse.urlparse(og_url)
        path = parsed.path + (("?" + parsed.query) if parsed.query else "")
        if parsed.netloc and parsed.netloc not in BASE.replace("http://", "").replace("https://", ""):
            path = "/public/og-images/" + d.get("token")
        rr = request("GET", path)
        check("公网读取 OG 图片返回原始 PNG 字节与缓存头",
              rr.status == 200 and rr.body == png_bytes
              and "image/png" in rr.header("Content-Type")
              and "immutable" in rr.header("Cache-Control")
              and rr.header("X-Content-Type-Options") == "nosniff",
              f"{rr.status} {rr.header('Content-Type')} len={len(rr.body)}")
        rr = request("GET", path, headers={"If-None-Match": '"' + d.get("token", "") + '"'})
        check("OG 图片支持 ETag 命中返回 304", rr.status == 304, f"{rr.status}")
        rr = request("GET", "/public/og-images/" + "0" * 48)
        check("不存在的 OG 图片 token 返回 404", rr.status == 404, f"{rr.status}")

    r = admin("POST", "/admin/api/og-images", jar=jar, body={
        "data": "data:image/svg+xml;base64," + base64.b64encode(b"<svg onload=alert(1)></svg>").decode(),
    })
    check("SVG / 非白名单类型上传被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")
    r = admin("POST", "/admin/api/og-images", jar=jar, body={"data": "data:image/png;base64,AAAA"})
    check("内容与声明类型不一致的图片被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

    # ---------------- Demo data ----------------
    r = admin("DELETE", "/admin/api/demo/cleanup", jar=jar)
    check("预清理示例数据接口可用", r.status == 200, f"{r.status} {r.text()[:120]}")
    r = admin("POST", "/admin/api/demo/seed", jar=jar)
    d = r.data() or {}
    created = d.get("created") or 0
    check("一键生成示例短链（is_demo=1）", r.status == 200 and created >= 1 and len(d.get("links") or []) == created,
          f"{r.status} {r.text()[:180]}")
    r = admin("POST", "/admin/api/demo/seed", jar=jar)
    d2 = r.data() or {}
    check("重复生成示例数据保持幂等（不新增）", r.status == 200 and (d2.get("created") or 0) == 0 and (d2.get("existing") or 0) >= 1,
          f"{r.status} {r.text()[:160]}")
    r = admin("DELETE", "/admin/api/demo/cleanup", jar=jar)
    d = r.data() or {}
    check("清理示例数据返回已删除数量", r.status == 200 and (d.get("deleted") or 0) >= 1, f"{r.status} {r.text()[:160]}")
    r = admin("DELETE", "/admin/api/demo/cleanup", jar=jar)
    d = r.data() or {}
    check("再次清理示例数据为 0", r.status == 200 and (d.get("deleted") or 0) == 0, f"{r.status} {r.text()[:160]}")

    # ---------------- Report schedules ----------------
    r = admin("POST", "/admin/api/report-schedules", jar=jar, body={
        "name": "周报-" + SUFFIX, "frequency": "weekly", "recipients": "ops@example.com, boss@example.com",
    })
    d = r.data() or {}
    sched_id = d.get("id") or 0
    if sched_id:
        schedule_ids.append(sched_id)
    check("创建定时邮件报表", r.status == 200 and sched_id > 0 and d.get("enabled") is True and d.get("next_run_at"),
          f"{r.status} {r.text()[:180]}")

    r = admin("POST", "/admin/api/report-schedules", jar=jar, body={
        "name": "bad-" + SUFFIX, "frequency": "yearly", "recipients": "ops@example.com",
    })
    check("非法频率被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")
    r = admin("POST", "/admin/api/report-schedules", jar=jar, body={
        "name": "bad-" + SUFFIX, "frequency": "daily", "recipients": "not-an-email",
    })
    check("非法收件人被拒绝（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = admin("GET", "/admin/api/report-schedules", jar=jar)
    rows = r.data() if isinstance(r.data(), list) else []
    check("定时报表列表包含新建项", r.status == 200 and any(x.get("id") == sched_id for x in rows), f"{r.status} {str(rows)[:160]}")

    if sched_id:
        r = admin("POST", f"/admin/api/report-schedules/{sched_id}/run", jar=jar)
        d = r.data() or {}
        check("立即发送定时报表记录执行状态（无 SMTP 时说明未发送）",
              r.status == 200 and bool(d.get("last_run_at")) and bool(d.get("last_status")) and len(d.get("last_status", "")) > 0,
              f"{r.status} {r.text()[:180]}")
        r = admin("PUT", f"/admin/api/report-schedules/{sched_id}", jar=jar, body={
            "name": "周报改-" + SUFFIX, "frequency": "monthly", "recipients": "ops@example.com", "enabled": False,
        })
        d = r.data() or {}
        check("更新定时报表（改名 / 月频 / 停用）",
              r.status == 200 and d.get("name") == "周报改-" + SUFFIX and d.get("frequency") == "monthly" and d.get("enabled") is False,
              f"{r.status} {r.text()[:160]}")
        r = admin("DELETE", f"/admin/api/report-schedules/{sched_id}", jar=jar)
        check("删除定时报表", r.status == 200, f"{r.status} {r.text()[:120]}")
        if r.status == 200:
            schedule_ids.remove(sched_id)

    # ---------------- Remote import validation ----------------
    r = admin("POST", "/admin/api/short-urls/import-remote", jar=jar, body={
        "source": "yourls", "base_url": "https://example.com", "api_key": "k",
    })
    check("远端导入 YOURLS 被明确拒绝（仅支持文件导入）", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = admin("POST", "/admin/api/short-urls/import-remote", jar=jar, body={
        "source": "shlink", "base_url": "http://127.0.0.1:1", "api_key": "k",
    })
    check("远端导入内网地址被 SSRF 校验拒绝（400）", r.status == 400, f"{r.status} {r.text()[:140]}")

    # ---------------- GeoIP check ----------------
    r = admin("GET", "/admin/api/system/geoip-check", jar=jar)
    d = r.data() or {}
    check("GeoIP 一键检测返回探测结果结构",
          r.status == 200 and "ready" in d and d.get("sample_ip") == "8.8.8.8" and ("error" in d or d.get("ready") is True),
          f"{r.status} {r.text()[:160]}")

    # ---------------- Public analytics clicks + scope ----------------
    r = admin("POST", "/admin/api/api-keys", jar=jar, body={
        "name": "clicks-a-" + SUFFIX,
        "permissions": json.dumps(["short_urls.create", "short_urls.read", "short_urls.delete", "analytics.read"]),
        "rate_limit": 600,
    })
    d = r.data() or {}
    if r.status == 200 and d.get("id") and d.get("api_key"):
        key = (d["id"], d["api_key"])
    check("创建带 analytics.read 权限的 API Key", key is not None, f"{r.status} {r.text()[:160]}")

    r = admin("POST", "/admin/api/api-keys", jar=jar, body={
        "name": "clicks-b-" + SUFFIX,
        "permissions": json.dumps(["short_urls.read"]),
        "rate_limit": 600,
    })
    d = r.data() or {}
    if r.status == 200 and d.get("id") and d.get("api_key"):
        key_limited = (d["id"], d["api_key"])

    uid = ""
    if key:
        r = request("POST", "/public/api/v1/short-urls", body={"url": f"https://example.com/clicks-{SUFFIX}"},
                    headers={"X-API-Key": key[1]})
        d = r.data() or {}
        uid = d.get("uid") or ""
        if d.get("id"):
            created_links.append(d.get("id"))
        check("公开 API 创建短链用于点击明细测试", r.status == 200 and bool(uid), f"{r.status} {r.text()[:160]}")
        if uid:
            # one human click + one bot click (bot must be excluded)
            request("GET", f"/r/{uid}", headers={"User-Agent": CHROME_UA})
            request("GET", f"/r/{uid}", headers={"User-Agent": BOT_UA})
            time.sleep(2.8)
            hdr = {"X-API-Key": key[1]}
            r = request("GET", f"/public/api/v1/analytics/clicks?uid={uid}&per_page=10", headers=hdr)
            d = r.data() or {}
            rows = d.get("list") or []
            check("GET /analytics/clicks 返回分页结构与本链人类点击",
                  r.status == 200 and d.get("total", 0) >= 1 and d.get("page") == 1 and d.get("per_page") == 10
                  and any(row.get("uid") == uid and row.get("clicked_at") for row in rows),
                  f"{r.status} {r.text()[:220]}")
            check("点击明细排除机器人访问（仅记录 1 次人类点击）",
                  d.get("total", 0) == 1 and all(row.get("user_agent") != BOT_UA for row in rows),
                  f"total={d.get('total')} rows={str(rows)[:200]}")
            check("点击明细字段为公开投影（含 short_url / country / referer / ip）",
                  bool(rows) and all(k in rows[0] for k in ("id", "short_url_id", "uid", "short_url", "clicked_at", "ip", "user_agent", "referer", "country"))
                  and "is_bot" not in rows[0],
                  str(rows[0])[:200] if rows else "")
            # legacy alias + date filter
            r = request("GET", f"/public/api/analytics/clicks?uid={uid}&date_from=2020-01-01&date_to=2035-12-31", headers=hdr)
            d = r.data() or {}
            check("旧别名 /public/api/analytics/clicks 可用且日期过滤生效",
                  r.status == 200 and d.get("total", 0) >= 1 and "Deprecation" in r.header("Deprecation"),
                  f"{r.status} dep={r.header('Deprecation')} {r.text()[:120]}")
            r = request("GET", "/public/api/v1/analytics/clicks?date_from=2020-01-01&date_to=2020-01-02", headers=hdr)
            d = r.data() or {}
            check("点击明细日期范围过滤（历史区间为空）", r.status == 200 and d.get("total", 0) == 0, f"{r.status} {r.text()[:140]}")
            if key_limited:
                r = request("GET", "/public/api/v1/analytics/clicks", headers={"X-API-Key": key_limited[1]})
                check("无 analytics.read 的 Key 访问点击明细返回 403", r.status == 403, f"{r.status} {r.text()[:120]}")
            r = request("GET", "/public/api/v1/analytics/clicks")
            check("未携带 Key 访问点击明细返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")
finally:
    for sid in schedule_ids:
        try:
            admin("DELETE", f"/admin/api/report-schedules/{sid}", jar=jar)
        except Exception:
            pass
    for lid in utm_ids:
        try:
            admin("DELETE", f"/admin/api/utm-presets/{lid}", jar=jar)
        except Exception:
            pass
    for lid in created_links:
        try:
            admin("DELETE", f"/admin/api/short-urls/{lid}", jar=jar)
        except Exception:
            pass
    try:
        admin("DELETE", "/admin/api/demo/cleanup", jar=jar)
    except Exception:
        pass
    for k in (key, key_limited):
        try:
            if k:
                admin("DELETE", f"/admin/api/api-keys/{k[0]}", jar=jar)
        except Exception:
            pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
