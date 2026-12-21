#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""双栈跳转共享契约集成测试（真实栈，deploy/e2e.sh 调用，v1.20）。

用例定义在 tests/contracts/dual_stack_cases.json：同一条用例分别对 Go /r/:code
与 PHP do.php?uid= 两条跳转路径执行（每条路径使用新建短链），断言两侧的状态码、
Location、响应体标记与最终人类点击计数一致，从而把「密码 / 生效时间 / 最大访问
次数 / Bot 过滤 / 查询透传 / OG 预览 / 禁用 / 未知短码」等双栈敏感行为锁进一份
共享契约。新增双栈能力时先往 JSON 加用例，再让 Go/PHP 实现同时通过。

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/dual_stack_contract_test.py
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
HERE = os.path.dirname(os.path.abspath(__file__))
CASES_PATH = os.path.join(HERE, "..", "contracts", "dual_stack_cases.json")
PASS = 0
FAIL = 0
CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
BOT_UA = "TelegramBot (like TwitterBot)"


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


def request(method, path, jar=None, body=None, headers=None, form=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = dict(headers or {})
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    if form is not None:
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
        print("  FAIL  " + name + (" — " + str(detail)[:300] if detail else ""))


def fill(value, ctx):
    if isinstance(value, str):
        out = value
        for k, v in ctx.items():
            out = out.replace("{" + k + "}", str(v))
        return out
    if isinstance(value, list):
        return [fill(v, ctx) for v in value]
    if isinstance(value, dict):
        return {k: fill(v, ctx) for k, v in value.items()}
    return value


def fetch_admin_clicks(jar, link_id, expected, timeout=8.0):
    """Poll the admin detail endpoint until the click counter reaches expected."""
    deadline = time.time() + timeout
    last = -1
    while time.time() < deadline:
        r = request("GET", f"/admin/api/short-urls/{link_id}", jar=jar)
        d = r.data() or {}
        last = d.get("clicks")
        if last == expected:
            return last
        time.sleep(0.4)
    return last


print("== Dual-stack redirect contract tests: %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", body={"username": ADMIN_USER, "password": ADMIN_PASS}, jar=jar)
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

with open(CASES_PATH, "r", encoding="utf-8") as fh:
    CONTRACT = json.load(fh)
cases = CONTRACT.get("cases") or []
check("契约用例文件可加载（tests/contracts/dual_stack_cases.json）", len(cases) >= 8, f"cases={len(cases)}")

created_ids = []
for case in cases:
    cid = case.get("id", "?")
    cname = case.get("name", cid)
    unknown = bool(case.get("unknown_code"))
    results = {}
    for stack in ("go", "php"):
        ctx = {"suffix": SUFFIX + stack[0], "stack": stack, "uid": ""}
        link_id = 0
        uid = ""
        ok_setup = True
        try:
            if unknown:
                # A format-valid code that was never created (3-16 chars of [a-z0-9_-]).
                uid = "".join(random.choice("abcde012345") for _ in range(8))
                ctx["uid"] = uid
                ctx["url"] = ""
            else:
                payload = fill(case.get("create") or {}, ctx)
                r = request("POST", "/admin/api/short-urls", jar=jar, body=payload)
                d = r.data() or {}
                link_id = d.get("id") or 0
                uid = d.get("uid") or ""
                if r.status != 200 or not uid or not link_id:
                    ok_setup = False
                    check(f"[{cid}/{stack}] 创建契约测试短链", False, f"{r.status} {r.text()[:160]}")
                else:
                    created_ids.append(link_id)
                ctx["uid"] = uid
                ctx["url"] = payload.get("url", "")
                if ok_setup and case.get("update"):
                    up = fill(case["update"], ctx)
                    rr = request("PUT", f"/admin/api/short-urls/{link_id}", jar=jar, body=up)
                    if rr.status != 200:
                        ok_setup = False
                        check(f"[{cid}/{stack}] 更新契约测试短链", False, f"{rr.status} {rr.text()[:160]}")
            if not ok_setup:
                results[stack] = None
                continue
            jars = {}
            action_results = []
            for action in case.get("actions") or []:
                act = fill(action, ctx)
                method = (act.get("method") or "GET").upper()
                query = act.get("query") or ""
                path = (f"/r/{uid}" if stack == "go" else f"/do.php?uid={uid}")
                if query:
                    path += ("&" if "?" in path else "?") + query
                ua_key = act.get("ua") or "chrome"
                ua = BOT_UA if ua_key == "bot" else (ua_key if ua_key != "chrome" else CHROME_UA)
                hdrs = {"User-Agent": ua}
                use_jar = jars.setdefault(act["jar"], http.cookiejar.CookieJar()) if act.get("jar") else None
                rr = request(method, path, jar=use_jar, headers=hdrs, form=act.get("form"))
                reasons = []
                if rr.status != act.get("expect_status"):
                    reasons.append(f"status={rr.status} want {act.get('expect_status')}")
                loc = rr.header("Location")
                if "expect_location" in act and loc != act["expect_location"]:
                    reasons.append(f"location={loc!r} want {act['expect_location']!r}")
                if "expect_location_ends_with" in act and not loc.endswith(act["expect_location_ends_with"]):
                    reasons.append(f"location={loc!r} should end with {act['expect_location_ends_with']!r}")
                if act.get("expect_no_location") and loc:
                    reasons.append(f"unexpected Location {loc!r}")
                body_text = rr.text()
                for needle in act.get("expect_body_contains") or []:
                    if needle not in body_text:
                        reasons.append(f"body missing {needle!r}")
                if act.get("expect_content_type_contains"):
                    if act["expect_content_type_contains"] not in rr.header("Content-Type").lower():
                        reasons.append(f"content-type={rr.header('Content-Type')!r}")
                action_results.append((reasons, rr.status, loc, body_text[:80]))
            clicks = None
            if link_id:
                clicks = fetch_admin_clicks(jar, link_id, case.get("expect_clicks", 0))
                if clicks != case.get("expect_clicks", 0):
                    action_results.append(([f"clicks={clicks} want {case.get('expect_clicks')}"], 0, "", ""))
            results[stack] = {"actions": action_results, "clicks": clicks, "uid": uid, "link_id": link_id}
        except Exception as exc:  # pragma: no cover - defensive
            results[stack] = None
            check(f"[{cid}/{stack}] 用例执行异常", False, str(exc))
    if unknown:
        # Unknown-code case has no link/clicks; both stacks still must satisfy the actions.
        pass
    ok = True
    detail = ""
    for stack in ("go", "php"):
        res = results.get(stack)
        if res is None:
            ok = False
            detail += f" {stack}:setup-failed"
            continue
        for reasons, st, loc, bd in res["actions"]:
            if reasons:
                ok = False
                detail += f" {stack}:{'; '.join(reasons)} (status={st} loc={loc} body={bd!r})"
    if ok and not unknown and results.get("go") and results.get("php"):
        if results["go"]["clicks"] != results["php"]["clicks"]:
            ok = False
            detail += f" clicks parity: go={results['go']['clicks']} php={results['php']['clicks']}"
    check(f"[契约] {cname}", ok, detail.strip())

for lid in created_ids:
    try:
        request("DELETE", f"/admin/api/short-urls/{lid}", jar=jar)
    except Exception:
        pass
if created_ids:
    check("清理契约测试短链", True)

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
