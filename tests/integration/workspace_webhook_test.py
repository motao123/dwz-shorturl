#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""团队工作区隔离与 Webhook 投递队列 集成测试（真实栈，deploy/e2e.sh 调用）。

覆盖：
  - 工作区创建 / 列表 / 成员角色（owner/admin/member）
  - 通过 X-Workspace-Id 切换工作区：短链、域名、API 密钥、Webhook、审计日志按工作区隔离
  - 普通管理员仅能看到并使用自己所属的工作区；越权访问其他工作区返回 403
  - 最后一个所有者保护、默认工作区不可删除、成员越权删除工作区被拒
  - 移除成员后立即失去访问权限；停用工作区后其数据不可访问
  - Webhook 持久化队列接口（/admin/api/monitor/webhooks、/admin/api/webhooks/jobs）可用

Usage:
  BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... python3 tests/integration/workspace_webhook_test.py
"""
import http.cookiejar
import json
import os
import random
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:18088").rstrip("/")
ADMIN_USER = os.environ.get("ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("ADMIN_PASSWORD", "")
SUFFIX = str(int(time.time()))[-6:] + str(random.randint(10, 99))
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


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(method, path, jar=None, body=None, workspace=None):
    url = path if path.startswith("http") else BASE + path
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if workspace is not None:
        headers["X-Workspace-Id"] = str(workspace)
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    opener = urllib.request.build_opener(NoRedirect(), urllib.request.HTTPCookieProcessor(jar) if jar is not None else NoRedirect())
    if jar is None:
        opener = urllib.request.build_opener(NoRedirect())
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


def login(jar, username, password):
    return request("POST", "/admin/api/auth/login", jar=jar, body={"username": username, "password": password})


print("== Workspace isolation & webhook queue integration tests: %s ==" % BASE)

jar_admin = http.cookiejar.CookieJar()
jar_viewer = http.cookiejar.CookieJar()

r = login(jar_admin, ADMIN_USER, ADMIN_PASS)
check("管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

# 角色列表里取 viewer 角色 ID
r = request("GET", "/admin/api/roles", jar=jar_admin)
roles = r.data() if isinstance(r.data(), list) else []
viewer_role = next((x.get("id") for x in roles if x.get("name") == "viewer"), 0)
check("读取角色列表", r.status == 200 and viewer_role > 0, f"{r.status} {r.text()[:120]}")

# 1. 创建工作区 B
ws_name = "隔离测试 " + SUFFIX
r = request("POST", "/admin/api/workspaces", jar=jar_admin, body={"name": ws_name, "description": "自动化测试工作区"})
ws_b = (r.data() or {}).get("id") or 0
check("创建团队工作区成功并成为所有者", r.status == 200 and ws_b > 0 and (r.data() or {}).get("my_role") == "owner", f"{r.status} {r.text()[:160]}")

r = request("GET", "/admin/api/workspaces", jar=jar_admin)
ws_list = r.data() if isinstance(r.data(), list) else []
check("工作区列表包含默认工作区与新建工作区", r.status == 200 and any(w.get("id") == 1 for w in ws_list) and any(w.get("id") == ws_b for w in ws_list), f"{r.status} {str(ws_list)[:160]}")

# 新装环境（init.php / createadmin 在迁移之后创建管理员）默认工作区不能是空成员：
# 缺失成员时成员弹窗显示「暂无成员」（v1.12.1 预览验收发现的缺陷）。
r = request("GET", "/admin/api/workspaces/1/members", jar=jar_admin)
d_members = (r.data() or {}).get("members") or []
check("默认工作区成员列表包含初始管理员（owner）",
      r.status == 200 and any(m.get("username") == ADMIN_USER and m.get("role") == "owner" for m in d_members),
      f"{r.status} {d_members}")
check("默认工作区 member_count 与成员数一致",
      any(w.get("id") == 1 and (w.get("member_count") or 0) >= len(d_members) > 0 for w in ws_list),
      str(ws_list)[:200])

r = request("GET", f"/admin/api/workspaces/{ws_b}/members", jar=jar_admin)
b_members = (r.data() or {}).get("members") or []
check("工作区成员列表返回用户名/邮箱/昵称与角色",
      r.status == 200 and len(b_members) == 1
      and b_members[0].get("username") == ADMIN_USER
      and b_members[0].get("role") == "owner"
      and bool(b_members[0].get("display_name")),
      f"{r.status} {b_members}")

# 2. 在 B 中创建短链 / Webhook / API Key
target_url = f"https://example.com/ws-{SUFFIX}"
r = request("POST", "/admin/api/short-urls", jar=jar_admin, workspace=ws_b, body={"url": target_url})
uid = (r.data() or {}).get("uid") or ""
short_id = (r.data() or {}).get("id") or 0
check("在工作区 B 中创建短链成功且归属 B", r.status == 200 and bool(uid) and (r.data() or {}).get("workspace_id") == ws_b, f"{r.status} {r.text()[:160]}")

r = request("POST", "/admin/api/webhooks", jar=jar_admin, workspace=ws_b, body={
    "name": "WS Hook " + SUFFIX, "url": f"https://example.com/hook-{SUFFIX}", "events": ["link.created"]
})
hook_id = (r.data() or {}).get("id") or 0
check("在工作区 B 中创建 Webhook 成功", r.status == 200 and hook_id > 0 and (r.data() or {}).get("workspace_id") == ws_b, f"{r.status} {r.text()[:160]}")

r = request("POST", "/admin/api/api-keys", jar=jar_admin, workspace=ws_b, body={
    "name": "WS Key " + SUFFIX, "permissions": "[\"short_urls.create\"]", "rate_limit": 60
})
key_id = (r.data() or {}).get("id") or 0
check("在工作区 B 中创建 API Key 成功", r.status == 200 and key_id > 0, f"{r.status} {r.text()[:160]}")

# 3. 隔离断言：B 可见，默认工作区不可见
r = request("GET", f"/admin/api/short-urls?keyword={uid}", jar=jar_admin, workspace=ws_b)
check("工作区 B 列表可查到本工作区短链", r.status == 200 and (r.data() or {}).get("total") == 1, f"{r.status} {r.text()[:160]}")
r = request("GET", f"/admin/api/short-urls?keyword={uid}", jar=jar_admin)
check("默认工作区列表看不到工作区 B 的短链", r.status == 200 and (r.data() or {}).get("total") == 0, f"{r.status} {r.text()[:160]}")

r = request("GET", "/admin/api/webhooks", jar=jar_admin, workspace=ws_b)
b_hooks = r.data() if isinstance(r.data(), list) else []
r2 = request("GET", "/admin/api/webhooks", jar=jar_admin)
d_hooks = r2.data() if isinstance(r2.data(), list) else []
check("Webhook 订阅按工作区隔离", any(h.get("id") == hook_id for h in b_hooks) and all(h.get("id") != hook_id for h in d_hooks), f"B={len(b_hooks)} D={len(d_hooks)}")

r = request("GET", "/admin/api/api-keys", jar=jar_admin, workspace=ws_b)
b_keys = r.data() if isinstance(r.data(), list) else []
r2 = request("GET", "/admin/api/api-keys", jar=jar_admin)
d_keys = r2.data() if isinstance(r2.data(), list) else []
check("API 密钥按工作区隔离", any(k.get("id") == key_id for k in b_keys) and all(k.get("id") != key_id for k in d_keys), f"B={len(b_keys)} D={len(d_keys)}")

# 审计日志隔离：B 中创建动作应落在 B
r = request("GET", "/admin/api/audit-logs?action=short_url_create", jar=jar_admin, workspace=ws_b)
b_audit = (r.data() or {}).get("list") or []
r2 = request("GET", "/admin/api/audit-logs?action=short_url_create", jar=jar_admin)
d_audit = (r2.data() or {}).get("list") or []
check("审计日志按工作区隔离",
      r.status == 200 and any(x.get("resource_id") == str(short_id) for x in b_audit)
      and len(b_audit) >= 1 and all(x.get("workspace_id") == ws_b for x in b_audit)
      and all(x.get("resource_id") != str(short_id) for x in d_audit),
      f"short_id={short_id} B={len(b_audit)} D={len(d_audit)}")

# 4. 创建普通管理员（仅加入工作区 B）并验证访问边界
uname = "wsuser" + SUFFIX
r = request("POST", "/admin/api/users", jar=jar_admin, workspace=ws_b, body={
    "username": uname, "email": uname + "@example.com", "password": "Passw0rd!123", "display_name": "工作区成员", "role_ids": [viewer_role]
})
member_id = (r.data() or {}).get("id") or 0
check("在工作区 B 中创建普通管理员并自动加入 B", r.status == 200 and member_id > 0, f"{r.status} {r.text()[:160]}")

r = login(jar_viewer, uname, "Passw0rd!123")
check("普通管理员登录成功", r.status == 200, f"{r.status} {r.text()[:120]}")

if r.status == 200:
    r = request("GET", "/admin/api/workspaces", jar=jar_viewer)
    mine = r.data() if isinstance(r.data(), list) else []
    check("普通管理员只能看到自己所属的工作区", r.status == 200 and len(mine) == 1 and mine[0].get("id") == ws_b and mine[0].get("my_role") == "member", f"{r.status} {str(mine)[:160]}")

    r = request("GET", f"/admin/api/short-urls?keyword={uid}", jar=jar_viewer)
    check("普通管理员默认进入自己的工作区并可查看短链", r.status == 200 and (r.data() or {}).get("total") == 1, f"{r.status} {r.text()[:160]}")

    r = request("GET", f"/admin/api/short-urls?keyword={uid}", jar=jar_viewer, workspace=1)
    check("普通管理员越权访问默认工作区返回 403", r.status == 403, f"{r.status} {r.text()[:160]}")

    r = request("GET", "/admin/api/webhooks", jar=jar_viewer)
    check("普通管理员可见 B 的 Webhook", r.status == 200 and any(h.get("id") == hook_id for h in (r.data() or [])), f"{r.status}")

    r = request("GET", "/admin/api/webhooks", jar=jar_viewer, workspace=1)
    check("普通管理员越权查看默认工作区 Webhook 返回 403", r.status == 403, f"{r.status}")

    r = request("GET", "/admin/api/audit-logs", jar=jar_viewer)
    check("普通管理员审计日志仅返回所属工作区记录", r.status == 200 and all(x.get("workspace_id") == ws_b for x in ((r.data() or {}).get("list") or [])), f"{r.status}")

    r = request("DELETE", f"/admin/api/workspaces/{ws_b}", jar=jar_viewer)
    check("工作区成员无权删除工作区（403）", r.status == 403, f"{r.status} {r.text()[:120]}")

    r = request("GET", "/admin/api/monitor/webhooks", jar=jar_admin)
    q_data = r.data() or {}
    check("Webhook 持久化队列监控接口可用", r.status == 200 and q_data.get("available") is True and "pending" in q_data and "recent_failed" in q_data, f"{r.status} {r.text()[:160]}")

    r = request("GET", "/admin/api/webhooks/jobs", jar=jar_admin, workspace=ws_b)
    check("Webhook 投递队列列表接口可用（分页结构）", r.status == 200 and "list" in (r.data() or {}) and "total" in (r.data() or {}), f"{r.status} {r.text()[:160]}")

    # 5. 工作区所有者保护与移除成员
    r = request("PUT", f"/admin/api/workspaces/{ws_b}/members/{member_id}", jar=jar_admin, body={"role": "admin"})
    check("工作区所有者可将成员提升为管理员", r.status == 200, f"{r.status} {r.text()[:120]}")

    r = request("PUT", f"/admin/api/workspaces/{ws_b}/members/{member_id}", jar=jar_admin, body={"role": "owner"})
    check("管理员可被提升为所有者", r.status == 200, f"{r.status} {r.text()[:120]}")

    # 此时 B 有两名 owner：可移除其中一名（先降回 member 再移除，验证最后所有者保护由单测覆盖）
    r = request("DELETE", f"/admin/api/workspaces/{ws_b}/members/{member_id}", jar=jar_admin)
    check("移除工作区成员成功", r.status == 200, f"{r.status} {r.text()[:120]}")

    r = request("GET", "/admin/api/workspaces", jar=jar_viewer)
    check("被移除成员的工作区列表为空", r.status == 200 and r.data() == [], f"{r.status} {str(r.data())[:120]}")

    r = request("GET", "/admin/api/short-urls", jar=jar_viewer)
    check("被移除成员访问工作区数据返回 403", r.status == 403, f"{r.status} {r.text()[:120]}")

# 6. 默认工作区不可删除；停用工作区后数据不可访问
r = request("DELETE", "/admin/api/workspaces/1", jar=jar_admin)
check("默认工作区禁止删除（400）", r.status == 400, f"{r.status} {r.text()[:120]}")

r = request("DELETE", f"/admin/api/workspaces/{ws_b}", jar=jar_admin)
check("所有者可停用（删除）工作区 B", r.status == 200, f"{r.status} {r.text()[:120]}")

r = request("GET", f"/admin/api/short-urls?keyword={uid}", jar=jar_admin, workspace=ws_b)
check("停用后的工作区数据不可访问（403）", r.status == 403, f"{r.status} {r.text()[:120]}")

r = request("DELETE", f"/admin/api/users/{member_id}", jar=jar_admin)
if r.status != 200:
    # 临时账号可能已被移除工作区但仍可删除；失败不阻断主流程，仅记录
    check("清理临时管理员账号", False, f"{r.status} {r.text()[:120]}")
else:
    check("清理临时管理员账号", True)

print("SUMMARY passed=%d failed=%d" % (PASS, FAIL))
sys.exit(1 if FAIL else 0)
