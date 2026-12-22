#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""会员中心体验对齐集成测试（真实栈，deploy/e2e.sh 调用，v1.26）。

覆盖：
  - 会员个人主页（Link-in-bio）：仅本人可读写、跨会员与管理员隔离、全局 slug 冲突、
    公网 SSR 转义与链接点击计数、发布/下线、SSRF 链接拒绝
  - 会员级 UTM 预设：增删改查、同名隔离（不同会员 / 管理台可同名）、
    跨会员与跨作用域 404、输入校验
  - 会员数据中心：days=7/30/90、自定义 from/to（含上期对比字段与浏览器分布）、
    非法区间 400、跨会员隔离、统计 CSV 导出（BOM/指标/趋势/Top/浏览器分布）
  - 结束时清理测试短链、个人主页与 UTM 预设

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/v126_test.py
"""
import datetime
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
CODE1 = "".join(random.choice(CODE_ALPHABET) for _ in range(6))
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
    username = ("m26" + tag + SUFFIX)[:28]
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


print("== Member center experience alignment integration tests (v1.26): %s ==" % BASE)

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
check("管理员验证两个测试会员的邮箱", ok1 and ok2, f"{det1} / {det2}")

bio_id = 0
bio_slug = "mbio" + SUFFIX
member_link_ids = []
preset_ids_m1 = []
preset_ids_m2 = []
admin_preset_ids = []

try:
    # ============================================================
    # 1) 会员个人主页（Link-in-bio）
    # ============================================================
    r = request("POST", "/member/api/bio-pages", jar=m1_jar, body={
        "slug": bio_slug, "title": "会员<主页>" + SUFFIX, "bio": "会员中心创建的个人主页",
        "theme": "dark", "published": True,
        "links": [
            {"title": "官网", "url": "https://example.com/v126-bio-one", "description": "第一条"},
            {"title": "文档", "url": "https://example.com/v126-bio-two", "description": ""},
        ],
    })
    d = r.data() or {}
    bio_id = d.get("id") or 0
    bio_links = d.get("links") or []
    check("会员创建个人主页（含 2 条链接）",
          r.status == 200 and bio_id > 0 and d.get("slug") == bio_slug and len(bio_links) == 2
          and not d.get("created_by") and "member_id" in d,
          f"{r.status} {r.text()[:240]}")
    first_link_id = (bio_links[0].get("id") if bio_links else 0) or 0

    # 跨会员隔离
    r = request("GET", f"/member/api/bio-pages/{bio_id}", jar=m2_jar)
    check("其他会员读取该个人主页返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("PUT", f"/member/api/bio-pages/{bio_id}", jar=m2_jar, body={
        "slug": bio_slug, "title": "改掉", "links": []})
    check("其他会员编辑该个人主页返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("DELETE", f"/member/api/bio-pages/{bio_id}", jar=m2_jar)
    check("其他会员删除该个人主页返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("GET", "/member/api/bio-pages", jar=m2_jar)
    check("其他会员的个人主页列表为空（不泄露存在性）",
          r.status == 200 and len(r.data() or []) == 0, f"{r.status} {r.text()[:160]}")

    # 全局 slug 冲突 / 参数校验
    r = request("POST", "/member/api/bio-pages", jar=m2_jar, body={"slug": bio_slug, "title": "冲突"})
    check("其他会员复用同一主页短路径返回 409", r.status == 409, f"{r.status} {r.text()[:140]}")
    r = request("POST", "/member/api/bio-pages", jar=m1_jar, body={"slug": "Bad Slug", "title": "x"})
    check("非法主页短路径返回 400", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = request("POST", "/member/api/bio-pages", jar=m1_jar, body={
        "slug": "ssrf" + SUFFIX, "title": "SSRF",
        "links": [{"title": "内网", "url": "http://127.0.0.1/secret"}]})
    check("个人主页链接拒绝内网地址（SSRF 校验）", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = request("POST", "/member/api/bio-pages", body={"slug": "anon" + SUFFIX, "title": "未登录"})
    check("未登录创建个人主页返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

    # 管理台隔离：管理端列表/读取看不到会员主页
    r = request("GET", "/admin/api/bio-pages", jar=admin_jar)
    admin_pages = r.data() or []
    check("管理台个人主页列表不包含会员主页",
          r.status == 200 and all(p.get("slug") != bio_slug for p in admin_pages),
          f"{r.status} {[p.get('slug') for p in admin_pages][:6]}")
    r = request("GET", f"/admin/api/bio-pages/{bio_id}", jar=admin_jar)
    check("管理台读取会员个人主页返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")

    # 公网访问：转义 + 点击计数
    r = request("GET", "/bio/" + bio_slug)
    html = r.text()
    check("公网个人主页 SSR 正常且转义用户输入",
          r.status == 200 and "会员&lt;主页&gt;" in html and "会员<主页>" not in html
          and f"/bio/{bio_slug}/go/{first_link_id}" in html and "官网" in html,
          f"{r.status} {html[:220]}")
    r = request("GET", f"/bio/{bio_slug}/go/{first_link_id}")
    check("个人主页链接跳转计数并 302 到目标地址",
          r.status == 302 and r.header("Location") == "https://example.com/v126-bio-one",
          f"{r.status} {r.header('Location')}")

    r = request("GET", "/member/api/bio-pages", jar=m1_jar)
    mine = r.data() or []
    check("会员个人主页列表回显链接数、点击与访问量",
          r.status == 200 and len(mine) == 1 and mine[0].get("id") == bio_id
          and mine[0].get("link_count") == 2 and mine[0].get("click_total", 0) >= 1 and mine[0].get("views", 0) >= 1,
          f"{r.status} {r.text()[:240]}")
    r = request("GET", f"/member/api/bio-pages/{bio_id}", jar=m1_jar)
    d = r.data() or {}
    check("会员个人主页详情返回有序链接",
          r.status == 200 and len(d.get("links") or []) == 2 and (d.get("links") or [{}])[0].get("id") == first_link_id,
          f"{r.status} {r.text()[:200]}")

    # 更新：保留首条链接、下线主页
    r = request("PUT", f"/member/api/bio-pages/{bio_id}", jar=m1_jar, body={
        "slug": bio_slug, "title": "会员主页已更新", "bio": "新的简介", "theme": "light", "published": False,
        "links": [
            {"id": first_link_id, "title": "官网（新）", "url": "https://example.com/v126-bio-one-new", "description": "保留"},
            {"id": 999999, "title": "新增", "url": "https://example.com/v126-bio-three", "description": "新增链接"},
        ],
    })
    d = r.data() or {}
    upd_links = d.get("links") or []
    check("会员更新个人主页（保留链接点击数并下线）",
          r.status == 200 and d.get("published") is False and d.get("title") == "会员主页已更新"
          and len(upd_links) == 2 and upd_links[0].get("id") == first_link_id and upd_links[0].get("clicks", 0) >= 1,
          f"{r.status} {r.text()[:260]}")
    r = request("GET", "/bio/" + bio_slug)
    check("下线后的个人主页公网返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")

    # ============================================================
    # 2) 会员级 UTM 预设
    # ============================================================
    pname = "活动" + SUFFIX
    r = request("POST", "/member/api/utm-presets", jar=m1_jar, body={
        "name": pname, "source": " news letter ", "medium": "email", "campaign": "winter"})
    p1 = r.data() or {}
    p1_id = p1.get("id") or 0
    if p1_id:
        preset_ids_m1.append(p1_id)
    check("会员保存个人 UTM 预设（参数去空格并归属本人）",
          r.status == 200 and p1_id > 0 and p1.get("name") == pname and p1.get("source") == "news letter"
          and p1.get("campaign") == "winter" and int(p1.get("member_id") or 0) > 0 and not p1.get("created_by"),
          f"{r.status} {r.text()[:220]}")
    r = request("POST", "/member/api/utm-presets", jar=m1_jar, body={"name": " " + pname + " ", "source": "x"})
    check("同一会员的同名预设返回 400", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = request("POST", "/member/api/utm-presets", jar=m1_jar, body={"name": "空参数"})
    check("会员 UTM 预设未填参数返回 400", r.status == 400, f"{r.status} {r.text()[:140]}")

    r = request("POST", "/member/api/utm-presets", jar=m2_jar, body={"name": pname, "source": "other"})
    p2 = r.data() or {}
    p2_id = p2.get("id") or 0
    if p2_id:
        preset_ids_m2.append(p2_id)
    check("不同会员可保存同名 UTM 预设（互不冲突）",
          r.status == 200 and p2_id > 0 and p2_id != p1_id and int(p2.get("member_id") or 0) != int(p1.get("member_id") or 0),
          f"{r.status} {r.text()[:180]}")
    r = request("POST", "/admin/api/utm-presets", jar=admin_jar, body={"name": pname, "source": "admin"})
    pa = r.data() or {}
    pa_id = pa.get("id") or 0
    if pa_id:
        admin_preset_ids.append(pa_id)
    check("管理台工作区可与会员使用同名 UTM 预设（独立池）",
          r.status == 200 and pa_id > 0 and not pa.get("member_id"), f"{r.status} {r.text()[:180]}")

    r = request("GET", "/member/api/utm-presets", jar=m1_jar)
    rows1 = r.data() or []
    r2 = request("GET", "/member/api/utm-presets", jar=m2_jar)
    rows2 = r2.data() or []
    check("会员 UTM 预设列表仅返回本人数据",
          r.status == 200 and [x.get("id") for x in rows1] == [p1_id]
          and r2.status == 200 and [x.get("id") for x in rows2] == [p2_id],
          f"m1={[x.get('id') for x in rows1]} m2={[x.get('id') for x in rows2]}")
    r = request("GET", "/admin/api/utm-presets", jar=admin_jar)
    admin_rows = r.data() or []
    check("管理台 UTM 预设列表不混入会员预设",
          r.status == 200 and any(x.get("id") == pa_id for x in admin_rows)
          and all(x.get("id") not in (p1_id, p2_id) for x in admin_rows),
          str([x.get("id") for x in admin_rows])[:180])

    # 跨会员 / 跨作用域 404
    r = request("PUT", f"/member/api/utm-presets/{p1_id}", jar=m2_jar, body={"name": "篡改", "source": "x"})
    check("其他会员编辑该 UTM 预设返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("DELETE", f"/member/api/utm-presets/{p1_id}", jar=m2_jar)
    check("其他会员删除该 UTM 预设返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("PUT", f"/admin/api/utm-presets/{p1_id}", jar=admin_jar, body={"name": "篡改", "source": "x"})
    check("管理台编辑会员 UTM 预设返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("DELETE", f"/admin/api/utm-presets/{p1_id}", jar=admin_jar)
    check("管理台删除会员 UTM 预设返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("DELETE", f"/member/api/utm-presets/{pa_id}", jar=m1_jar)
    check("会员删除管理台 UTM 预设返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")

    # 本人更新与重名
    r = request("POST", "/member/api/utm-presets", jar=m1_jar, body={"name": "第二个" + SUFFIX, "source": "s"})
    p1b = r.data() or {}
    if p1b.get("id"):
        preset_ids_m1.append(p1b["id"])
    check("会员可保存多个 UTM 预设", r.status == 200 and p1b.get("id", 0) > 0, f"{r.status} {r.text()[:140]}")
    r = request("PUT", f"/member/api/utm-presets/{p1b.get('id')}", jar=m1_jar, body={"name": pname, "source": "s"})
    check("会员重命名为已有预设名返回 400", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = request("PUT", f"/member/api/utm-presets/{p1_id}", jar=m1_jar, body={
        "name": pname + "改", "source": "updated", "medium": "social", "campaign": "spring"})
    d = r.data() or {}
    check("会员更新本人 UTM 预设成功",
          r.status == 200 and d.get("name") == pname + "改" and d.get("source") == "updated"
          and d.get("medium") == "social" and d.get("campaign") == "spring",
          f"{r.status} {r.text()[:180]}")
    r = request("DELETE", f"/member/api/utm-presets/{p1_id}", jar=m1_jar)
    check("会员删除本人 UTM 预设成功", r.status == 200 and (r.data() or {}).get("deleted") is True,
          f"{r.status} {r.text()[:140]}")
    r = request("DELETE", f"/member/api/utm-presets/{p1_id}", jar=m1_jar)
    check("重复删除 UTM 预设返回 404", r.status == 404, f"{r.status} {r.text()[:120]}")
    r = request("GET", "/member/api/utm-presets")
    check("未登录读取会员 UTM 预设返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

    # ============================================================
    # 3) 会员数据中心范围、对比与 CSV 导出
    # ============================================================
    r = request("POST", "/member/api/links", jar=m1_jar, body={
        "url": f"https://example.com/v126-stats-{SUFFIX}", "title": "统计短链", "custom": CODE1})
    d = r.data() or {}
    stat_link_id = d.get("id") or 0
    stat_uid = d.get("uid") or ""
    if stat_link_id:
        member_link_ids.append(stat_link_id)
    check("会员创建统计用短链成功", r.status == 200 and stat_link_id > 0 and stat_uid == CODE1,
          f"{r.status} {r.text()[:160]}")

    # two human clicks (async click queue -> poll overview until visible)
    for _ in range(2):
        rc = request("GET", "/r/" + stat_uid)
        if rc.status != 302:
            break
    # 服务端容器时区固定为 Asia/Shanghai（见 Dockerfile.entrypoint / Dockerfile.web）。
    # GitHub 夜间 runner 是 UTC，UTC 16:00 之后 date.today() 会取到上海的前一天，
    # 导致「今天」的统计查询漏掉当天点击（v1.29.1 夜跑失败）；统一按 UTC+8 计算。
    server_tz = datetime.timezone(datetime.timedelta(hours=8))
    today = datetime.datetime.now(server_tz).strftime("%Y-%m-%d")
    ov = {}
    r = None
    for _ in range(20):
        r = request("GET", f"/member/api/overview?from={today}&to={today}", jar=m1_jar)
        ov = r.data() or {}
        if ov.get("period_clicks", 0) >= 2:
            break
        time.sleep(0.4)
    check("会员概览支持自定义 from/to（今天，含点击）",
          r.status == 200 and ov.get("days") == 1 and ov.get("from") == today and ov.get("to") == today
          and len(ov.get("trend") or []) == 1 and ov.get("period_clicks", 0) == 2
          and sum(p.get("clicks", 0) for p in (ov.get("trend") or [])) == 2,
          f"{r.status} {r.text()[:260]}")
    check("会员概览返回上期对比与浏览器分布字段",
          isinstance(ov.get("previous_clicks"), int) and "change_percent" in ov
          and isinstance(ov.get("browsers"), list) and len(ov.get("browsers") or []) >= 1
          and isinstance(ov.get("devices"), list) and isinstance(ov.get("countries"), list)
          and any(t.get("uid") == stat_uid for t in (ov.get("top") or [])),
          f"prev={ov.get('previous_clicks')} change={ov.get('change_percent')} browsers={ov.get('browsers')}")

    for days in (7, 30, 90):
        r = request("GET", f"/member/api/overview?days={days}", jar=m1_jar)
        d = r.data() or {}
        check(f"会员概览 days={days} 返回对应天数趋势",
              r.status == 200 and d.get("days") == days and len(d.get("trend") or []) == days
              and "previous_clicks" in d and "browsers" in d,
              f"{r.status} days={d.get('days')} trend={len(d.get('trend') or [])}")

    r = request("GET", f"/member/api/overview?from={today}&to={today}", jar=m2_jar)
    d = r.data() or {}
    check("其他会员的概览不包含该短链的点击",
          r.status == 200 and d.get("period_clicks") == 0 and d.get("top") == []
          and d.get("browsers") == [] and d.get("countries") == [],
          f"{r.status} {r.text()[:220]}")

    for label, qs in [
        ("仅传 from", f"from={today}"),
        ("仅传 to", f"to={today}"),
        ("开始晚于结束", "from=2099-01-02&to=2099-01-01"),
        ("日期格式非法", "from=2026/01/01&to=2026/01/02"),
        ("结束日期晚于今天", "from=2020-01-01&to=2099-01-01"),
        ("区间超过 366 天", "from=2020-01-01&to=2024-12-31"),
    ]:
        r = request("GET", f"/member/api/overview?{qs}", jar=m1_jar)
        check(f"会员概览非法区间（{label}）返回 400", r.status == 400, f"{r.status} {r.text()[:140]}")
    r = request("GET", "/member/api/overview")
    check("未登录读取会员概览返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

    # CSV export
    r = request("GET", f"/member/api/stats/export?from={today}&to={today}", jar=m1_jar)
    csv_text = r.text()
    check("会员统计 CSV 导出成功（附件 + UTF-8 BOM + 指标/趋势/Top/浏览器）",
          r.status == 200 and "text/csv" in r.header("Content-Type")
          and "member_stats.csv" in r.header("Content-Disposition")
          and csv_text.startswith("\ufeff") and f"统计区间,{today} ~ {today}" in csv_text
          and "统计天数,1" in csv_text and "周期内点击,2" in csv_text
          and "日期,点击" in csv_text and "点击 Top 10" in csv_text and stat_uid in csv_text
          and "浏览器分布" in csv_text and "国家/地区分布" in csv_text,
          f"{r.status} {r.header('Content-Disposition')} {csv_text[:220]}")
    r = request("GET", f"/member/api/stats/export?from={today}&to={today}", jar=m2_jar)
    csv_text2 = r.text()
    check("其他会员的统计 CSV 不包含该短链且周期点击为 0",
          r.status == 200 and stat_uid not in csv_text2 and "周期内点击,0" in csv_text2,
          f"{r.status} {csv_text2[:200]}")
    r = request("GET", "/member/api/stats/export?days=90", jar=m1_jar)
    check("会员统计 CSV 支持 days=90 预设范围",
          r.status == 200 and "统计天数,90" in r.text() and "点击趋势" in r.text(), f"{r.status} {r.text()[:160]}")
    r = request("GET", "/member/api/stats/export?from=2026-01-02&to=2026-01-01", jar=m1_jar)
    check("会员统计 CSV 非法区间返回 400", r.status == 400, f"{r.status} {r.text()[:120]}")
    r = request("GET", "/member/api/stats/export")
    check("未登录导出会员统计返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

finally:
    if bio_id:
        request("DELETE", f"/member/api/bio-pages/{bio_id}", jar=m1_jar)
    for lid in member_link_ids:
        request("DELETE", f"/member/api/links/{lid}", jar=m1_jar)
    for pid in preset_ids_m1:
        request("DELETE", f"/member/api/utm-presets/{pid}", jar=m1_jar)
    for pid in preset_ids_m2:
        request("DELETE", f"/member/api/utm-presets/{pid}", jar=m2_jar)
    for pid in admin_preset_ids:
        request("DELETE", f"/admin/api/utm-presets/{pid}", jar=admin_jar)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
