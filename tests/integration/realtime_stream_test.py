#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""实时分析 SSE 集成测试（真实栈，deploy/e2e.sh 调用，v1.17）。

在真实 nginx + Go + PHP-FPM + MySQL + Redis 栈上验证：
  - 未登录访问 GET /admin/api/stats/stream 返回 401
  - 管理员登录后建立 SSE 流，立即收到 ready 事件（确认订阅已就绪）
  - Go 跳转路径 /r/:code 的浏览器点击 → ClickQueue 发布 Redis Pub/Sub → 流收到 click 事件
  - PHP 跳转路径 /do.php?uid=:code 的浏览器点击 → record_click_analytics 发布 → 流同样收到
    （双栈实时流一致）
  - 机器人 UA 点击只记 is_bot=1，不向实时流推送
  - 结束时删除测试短链

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/realtime_stream_test.py
"""
import http.cookiejar
import json
import os
import queue
import random
import sys
import threading
import time
import urllib.error
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
PASS = 0
FAIL = 0

CHROME_UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
             "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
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
        return (self.json or {}).get("data")


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, jar=None, body=None, headers=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    hdrs = dict(headers or {})
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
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


def sse_reader(cookie_header, q, stop_evt):
    req = urllib.request.Request(
        BASE + "/admin/api/stats/stream",
        headers={"Accept": "text/event-stream", "Cookie": cookie_header, "Cache-Control": "no-cache"},
        method="GET",
    )
    try:
        resp = urllib.request.urlopen(req, timeout=20)
    except Exception as e:  # noqa: BLE001
        q.put(("error", str(e)))
        return
    event = "message"
    try:
        while not stop_evt.is_set():
            raw = resp.readline()
            if not raw:
                break
            line = raw.decode("utf-8", "replace").rstrip("\r\n")
            if line == "":
                event = "message"
                continue
            if line.startswith("event:"):
                event = line[6:].strip()
            elif line.startswith("data:"):
                q.put((event, line[5:].strip()))
    except Exception as e:  # noqa: BLE001
        if not stop_evt.is_set():
            q.put(("error", str(e)))
    finally:
        try:
            resp.close()
        except Exception:  # noqa: BLE001
            pass


def wait_event(q, predicate, timeout):
    """Read (event, data) tuples until predicate matches or timeout."""
    deadline = time.time() + timeout
    seen = []
    while time.time() < deadline:
        remaining = max(0.05, deadline - time.time())
        try:
            evt, data = q.get(timeout=min(remaining, 1.0))
        except queue.Empty:
            continue
        seen.append((evt, data[:160]))
        if evt == "error":
            return None, seen
        if predicate(evt, data):
            return (evt, data), seen
    return None, seen


print("== Realtime analytics SSE integration tests: %s ==" % BASE)

jar = http.cookiejar.CookieJar()
r = request("POST", "/admin/api/auth/login", jar=jar, body={"username": ADMIN_USER, "password": ADMIN_PASS})
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

link_id = 0
uid = ""
stop_evt = threading.Event()
reader = None
try:
    # 1) unauthenticated SSE must be rejected
    r = request("GET", "/admin/api/stats/stream")
    check("未登录访问实时流返回 401", r.status == 401, f"{r.status} {r.text()[:120]}")

    # 2) create a test link
    r = request("POST", "/admin/api/short-urls", jar=jar,
                body={"url": f"https://example.com/live-{SUFFIX}", "title": "实时流测试"})
    d = r.data() or {}
    link_id, uid = d.get("id") or 0, d.get("uid") or ""
    check("创建实时流测试短链成功", r.status == 200 and link_id > 0 and bool(uid), f"{r.status} {r.text()[:160]}")

    if link_id:
        # 3) open the SSE stream with the admin cookie and wait for ready
        cookie_header = "; ".join(f"{c.name}={c.value}" for c in jar)
        q = queue.Queue()
        reader = threading.Thread(target=sse_reader, args=(cookie_header, q, stop_evt), daemon=True)
        reader.start()
        ready, seen = wait_event(q, lambda e, d: e == "ready", 10.0)
        check("SSE 连接建立并收到 ready 事件", ready is not None and '"workspace_id"' in (ready[1] if ready else ""),
              str(seen[-4:]))

        # 4) Go redirect path click -> realtime event
        r = request("GET", f"/r/{uid}", headers={"User-Agent": CHROME_UA, "Accept-Language": "zh-CN,zh;q=0.9"})
        check("Go 路径浏览器点击返回 302", r.status == 302, f"{r.status}")
        hit, seen = wait_event(
            q,
            lambda e, d: e == "click" and uid in d,
            10.0,
        )
        ok_data = False
        if hit:
            try:
                payload = json.loads(hit[1])
                ok_data = payload.get("uid") == uid and "short_url" in payload
            except Exception:  # noqa: BLE001
                ok_data = False
        check("Go 路径点击经 Redis Pub/Sub 推送到 SSE 流", hit is not None and ok_data,
              f"hit={hit} seen={seen[-5:]}")

        # 5) PHP redirect path click -> realtime event (dual-stack parity)
        r = request("GET", f"/do.php?uid={uid}", headers={"User-Agent": CHROME_UA, "Accept-Language": "zh-CN,zh;q=0.9"})
        check("PHP 路径浏览器点击返回 302", r.status == 302, f"{r.status} {r.text()[:100]}")
        hit, seen = wait_event(
            q,
            lambda e, d: e == "click" and uid in d,
            10.0,
        )
        check("PHP 路径点击同样推送到 SSE 流（双栈一致）", hit is not None, f"seen={seen[-5:]}")

        # 6) bot clicks must not be published to the realtime stream
        r = request("GET", f"/r/{uid}", headers={"User-Agent": BOT_UA})
        check("机器人 UA 点击仍返回 302 但不计数", r.status == 302, f"{r.status}")
        bot_hit, seen = wait_event(q, lambda e, d: e == "click" and uid in d, 2.5)
        check("机器人点击不会出现在实时流", bot_hit is None, f"unexpected={bot_hit}")
finally:
    stop_evt.set()
    if link_id:
        try:
            request("DELETE", f"/admin/api/short-urls/{link_id}", jar=jar)
        except Exception:  # noqa: BLE001
            pass

print("\nSUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(0 if FAIL == 0 else 1)
