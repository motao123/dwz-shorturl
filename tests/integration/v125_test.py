#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""会员中心收尾集成测试（真实栈，deploy/e2e.sh 调用，v1.25）。

覆盖：
  - 会员导入预览 POST /member/api/links/import/preview：逐行 ok / duplicate(existing_uid) /
    error 状态、已有短链复用与自定义短码冲突、批内 URL 与短码冲突、批内截断提示、不写入任何短链
  - 预览与正式导入口径一致（同一 CSV：首行成功、非法 URL 失败、重复 URL 复用首条短码）
  - 会员转化数据 GET /member/api/conversions 与 /summary：仅本人短链的归因事件、按事件/短链汇总、
    事件/短码筛选、不返回访客 IP/User-Agent、跨会员隔离、未登录 401
  - 结束时删除测试短链

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v125_test.py
"""
import http.cookiejar
import json
import os
import random
import re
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
CODE1 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
CODE2 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
CODE3 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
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


def location(r):
    return r.header("Location")


def report_conversion(cid, event, value, currency="CNY", url="https://example.com/thanks", metadata=None):
    """POST a conversion event, retrying while the async click queue has not
    persisted the click row yet (same pattern as v121_test.py)."""
    payload = {"click_id": cid, "event": event, "value": value, "currency": currency, "url": url}
    if metadata is not None:
        payload["metadata"] = metadata
    last = None
    for _ in range(25):
        r = request("POST", "/public/api/v1/conversions", body=payload)
        if r.status != 404:
            return r
        last = r
        time.sleep(0.4)
    return last


def query_of(url):
    q = urllib.parse.urlparse(url).query
    return {k: v[-1] for k, v in urllib.parse.parse_qs(q).items()}


def has_member_cookie(jar):
    return any(c.name == "dwz_member_token" and c.value for c in jar)


def register_member(tag):
    jar = http.cookiejar.CookieJar()
    r = request("GET", "/member.php", jar=jar)
    csrf = ((r.json or {}).get("data") or {}).get("csrf") or ""
    username = ("m25" + tag + SUFFIX)[:28]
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
        return False, f"member not found in admin list: {r.status} {r.text()[:160]}"
    r2 = request("PUT", f"/admin/api/members/{mem['id']}/verify-email", jar=admin_jar, body={})
    return r2.status == 200, f"{r2.status} {r2.text()[:140]}"


print("== Member console completion integration tests (v1.25): %s ==" % BASE)

admin_jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=admin_jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

m1_jar, m1_user, reg1 = register_member("a")
m2_jar, m2_user, reg2 = register_member("b")
check("注册两个测试会员（HttpOnly Cookie 会话）",
      reg1.status == 200 and reg2.status == 200 and has_member_cookie(m1_jar) and has_member_cookie(m2_jar)
      and (reg1.json or {}).get("result") == 1 and (reg2.json or {}).get("result") == 1,
      f"{reg1.status} {reg1.text()[:120]} / {reg2.status} {reg2.text()[:120]}")

ok1, det1 = verify_member(admin_jar, m1_user)
ok2, det2 = verify_member(admin_jar, m2_user)
check("管理员验证两个测试会员的邮箱（解锁批量导入）", ok1 and ok2, f"{det1} / {det2}")

member_link_ids = []
try:
    # ---- 1) 已有短链（自定义短码），用于预览的复用 / 冲突判定 ----
    existing_target = f"https://example.com/v125-existing-{SUFFIX}"
    r = request("POST", "/member/api/links", jar=m1_jar, body={
        "url": existing_target, "title": "已有短链", "custom": CODE1,
    })
    d = r.data() or {}
    existing_id, existing_uid = d.get("id") or 0, d.get("uid") or ""
    if existing_id:
        member_link_ids.append(existing_id)
    check("会员创建已有短链（自定义短码）成功",
          r.status == 200 and existing_id > 0 and existing_uid == CODE1, f"{r.status} {r.text()[:200]}")

    # ---- 2) 导入预览：逐行状态与汇总 ----
    preview_content = "\n".join([
        "# 注释行",
        "",
        f"https://example.com/v125-new-{SUFFIX},新链接,,",
        "ftp://bad.example.com/x,坏协议,,",
        f"{existing_target},,",
        f"{existing_target},,{CODE1},",
        f"{existing_target},,{CODE2},",
        f"https://example.com/v125-custom-{SUFFIX},自定义,{CODE3},0",
        f"https://example.com/v125-custom2-{SUFFIX},重复短码,{CODE3},0",
    ])
    r = request("POST", "/member/api/links/import/preview", jar=m1_jar, body={"content": preview_content})
    d = r.data() or {}
    rows = d.get("rows") or []
    check("会员导入预览返回汇总与 7 行结果（注释/空行跳过）",
          r.status == 200 and d.get("total") == 7 and d.get("total_rows") == 7 and d.get("processed") == 7
          and d.get("truncated") is False and d.get("valid") == 4 and d.get("invalid") == 3
          and d.get("duplicate") == 2 and len(rows) == 7,
          f"{r.status} {r.text()[:260]}")
    row_ok = bool(rows) and (
        rows[0].get("status") == "ok"
        and rows[0].get("url") == f"https://example.com/v125-new-{SUFFIX}"
        and rows[2].get("status") == "duplicate" and rows[2].get("existing_uid") == CODE1
        and rows[3].get("status") == "duplicate" and rows[3].get("existing_uid") == CODE1
        and rows[4].get("status") == "error" and "short link" in (rows[4].get("message") or "")
        and rows[5].get("status") == "ok" and rows[5].get("custom") == CODE3
        and rows[6].get("status") == "error" and "自定义短码已被占用" in (rows[6].get("message") or "")
    )
    check("会员导入预览逐行判定（合法/已有复用/自定义短码冲突/批内短码重复）",
          bool(rows) and row_ok,
          json.dumps(rows, ensure_ascii=False)[:300])
    check("会员导入预览对非法 URL / 被封禁协议给出错误原因",
          len(rows) >= 2 and rows[1].get("status") == "error" and bool(rows[1].get("message")),
          str(rows[1] if len(rows) > 1 else None)[:160])

    # 预览不写库
    r = request("GET", "/member/api/links?keyword=v125-new-" + SUFFIX, jar=m1_jar)
    n_new = (r.data() or {}).get("total")
    r = request("GET", "/member/api/links?keyword=v125-custom2-" + SUFFIX, jar=m1_jar)
    n_custom2 = (r.data() or {}).get("total")
    check("会员导入预览不写入任何短链", n_new == 0 and n_custom2 == 0, f"new={n_new} custom2={n_custom2}")

    # ---- 3) 超过批量上限时提示截断 ----
    r = request("GET", "/member/api/summary", jar=m1_jar)
    max_batch = int((r.data() or {}).get("batch_max_urls") or 100)
    lines = [f"https://example.com/v125-tr-{SUFFIX}-{i},,," for i in range(max_batch + 2)]
    r = request("POST", "/member/api/links/import/preview", jar=m1_jar, body={"content": "\n".join(lines)})
    d = r.data() or {}
    check("会员导入预览超过批量上限时返回截断信息",
          r.status == 200 and d.get("total_rows") == max_batch + 2 and d.get("processed") == max_batch
          and d.get("total") == max_batch and d.get("truncated") is True and d.get("valid") == max_batch
          and len(d.get("rows") or []) == max_batch,
          f"max_batch={max_batch} {r.status} {r.text()[:200]}")

    # ---- 4) 预览参数校验与鉴权 ----
    r = request("POST", "/member/api/links/import/preview", body={"content": "https://example.com/x,,,"})
    check("未登录调用会员导入预览返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")
    r = request("POST", "/member/api/links/import/preview", jar=m1_jar, body={"content": ""})
    check("会员导入预览空内容返回 400", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = request("POST", "/member/api/links/import/preview", jar=m1_jar, body={"content": "# 只有注释"})
    check("会员导入预览无有效数据返回 400", r.status == 400 and "no valid rows" in r.text(),
          f"{r.status} {r.text()[:140]}")

    # ---- 5) 预览与正式导入口径一致 ----
    imp_target = f"https://example.com/v125-imp-{SUFFIX}"
    imp_content = f"{imp_target},标题,,0\nftp://bad.example.com/x,,\n{imp_target},,\n"
    r = request("POST", "/member/api/links/import/preview", jar=m1_jar, body={"content": imp_content})
    pd = r.data() or {}
    prows = pd.get("rows") or []
    check("口径一致（预览）：第 1 行可导入、第 2 行 URL 非法、第 3 行批内复用",
          r.status == 200 and len(prows) == 3 and prows[0].get("status") == "ok"
          and prows[1].get("status") == "error" and prows[2].get("status") == "duplicate"
          and "第 1 行" in (prows[2].get("message") or "")
          and (prows[2].get("existing_uid") or "") == (prows[0].get("custom") or ""),
          json.dumps(prows, ensure_ascii=False)[:240])
    r = request("POST", "/member/api/links/import", jar=m1_jar, body={"content": imp_content})
    d = r.data() or {}
    items = d.get("items") or []
    check("口径一致（正式导入）：首条创建成功、失败行报错、重复行复用首条短码",
          r.status == 200 and len(items) == 3 and not items[0].get("error") and bool(items[0].get("uid"))
          and bool(items[1].get("error"))
          and not items[2].get("error") and items[2].get("uid") == items[0].get("uid")
          and d.get("total_rows") == 3 and d.get("processed") == 3 and d.get("truncated") is False,
          json.dumps(items, ensure_ascii=False)[:260])
    r = request("GET", "/member/api/links?keyword=v125-imp-" + SUFFIX, jar=m1_jar)
    for row in ((r.data() or {}).get("list") or []):
        if row.get("id"):
            member_link_ids.append(row["id"])

    # ---- 6) 转化归因：会员短链点击 → 落地页上报 → 会员端可见 ----
    conv_target = f"https://example.com/v125-conv-{SUFFIX}"
    r = request("POST", "/member/api/links", jar=m1_jar, body={
        "url": conv_target, "title": "转化追踪短链", "conv_track": True,
    })
    d = r.data() or {}
    conv_id, conv_uid = d.get("id") or 0, d.get("uid") or ""
    if conv_id:
        member_link_ids.append(conv_id)
    check("会员创建开启转化追踪的短链成功", r.status == 200 and conv_id > 0 and bool(conv_uid),
          f"{r.status} {r.text()[:200]}")

    r = request("GET", f"/r/{conv_uid}", headers={"User-Agent": CHROME_UA})
    loc = location(r)
    q1 = query_of(loc)
    cid1 = q1.get("dwz_cid") or ""
    check("会员转化短链跳转附带 24 位 dwz_cid",
          r.status == 302 and loc.startswith(conv_target) and re.fullmatch(r"[0-9a-f]{24}", cid1) is not None,
          f"{r.status} {loc}")

    r = report_conversion(cid1, "signup", 99.5, metadata={"plan": "pro"})
    check("上报 signup 转化事件成功（等待点击队列落库后归因）",
          r is not None and r.status == 200 and bool((r.data() or {}).get("id")),
          f"{r.status if r else 'none'} {r.text()[:160] if r else ''}")

    r = request("GET", f"/r/{conv_uid}", headers={"User-Agent": CHROME_UA})
    cid2 = query_of(location(r)).get("dwz_cid") or ""
    r = report_conversion(cid2, "purchase", 30, url="https://example.com/checkout")
    check("上报 purchase 转化事件成功（每次点击独立 dwz_cid）",
          r is not None and r.status == 200 and bool(cid2) and cid1 != cid2,
          f"{r.status if r else 'none'} {r.text()[:160] if r else ''}")

    r = request("GET", f"/member/api/conversions?uid={conv_uid}", jar=m1_jar)
    d = r.data() or {}
    lst = d.get("list") or []
    events = {x.get("event_name"): x for x in lst}
    check("会员可查看本人短链的转化事件明细（2 条、金额与事件正确）",
          r.status == 200 and d.get("total") == 2 and len(lst) == 2
          and set(events.keys()) == {"signup", "purchase"}
          and abs(float((events.get("signup") or {}).get("value") or 0) - 99.5) < 0.001
          and abs(float((events.get("purchase") or {}).get("value") or 0) - 30) < 0.001
          and (events.get("signup") or {}).get("currency") == "CNY",
          f"{r.status} {r.text()[:260]}")
    raw = r.text()
    check("会员转化明细不返回访客 IP / User-Agent（隐私最小化）",
          '"ip"' not in raw and '"user_agent"' not in raw and "Mozilla" not in raw, raw[:200])

    r = request("GET", f"/member/api/conversions?uid={conv_uid}&event=signup", jar=m1_jar)
    d = r.data() or {}
    lst = d.get("list") or []
    check("会员转化明细支持按事件筛选", r.status == 200 and d.get("total") == 1
          and len(lst) == 1 and lst[0].get("event_name") == "signup", f"{r.status} {r.text()[:200]}")

    r = request("GET", f"/member/api/conversions?uid={conv_uid}&date_from=2099-01-01", jar=m1_jar)
    check("会员转化明细支持日期范围筛选（未来日期为 0 条）",
          r.status == 200 and (r.data() or {}).get("total") == 0, f"{r.status} {r.text()[:160]}")
    r = request("GET", "/member/api/conversions?date_from=bad", jar=m1_jar)
    check("会员转化明细非法日期返回 400", r.status == 400, f"{r.status} {r.text()[:120]}")

    r = request("GET", "/member/api/conversions/summary", jar=m1_jar)
    d = r.data() or {}
    by_event = {x.get("event_name"): x for x in (d.get("by_event") or [])}
    by_link = {x.get("uid"): x for x in (d.get("by_link") or [])}
    link_row = by_link.get(conv_uid) or {}
    check("会员转化汇总按事件与按短链聚合（仅本人短链）",
          r.status == 200 and d.get("total_events", 0) >= 2 and d.get("total_value", 0) >= 129.5
          and float((by_event.get("signup") or {}).get("total_value") or 0) >= 99.5
          and float((by_event.get("purchase") or {}).get("total_value") or 0) >= 30
          and link_row.get("count") == 2 and abs(float(link_row.get("total_value") or 0) - 129.5) < 0.001,
          f"{r.status} {r.text()[:300]}")

    # ---- 7) 跨会员隔离与鉴权 ----
    r = request("GET", f"/member/api/conversions?uid={conv_uid}", jar=m2_jar)
    check("其他会员无法查看该短链的转化事件", r.status == 200
          and (r.data() or {}).get("total") == 0 and len((r.data() or {}).get("list") or []) == 0,
          f"{r.status} {r.text()[:180]}")
    r = request("GET", "/member/api/conversions/summary", jar=m2_jar)
    by_link2 = {x.get("uid"): x for x in ((r.data() or {}).get("by_link") or [])}
    check("其他会员的转化汇总不包含该短链", r.status == 200 and conv_uid not in by_link2,
          f"{r.status} {r.text()[:200]}")

    r = request("GET", "/member/api/conversions")
    check("未登录读取会员转化明细返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")
    r = request("GET", "/member/api/conversions/summary")
    check("未登录读取会员转化汇总返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")
finally:
    for lid in member_link_ids:
        request("DELETE", f"/member/api/links/{lid}", jar=m1_jar)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
