#!/usr/bin/env python3
"""Provision / reset the public read-only demo account (idempotent).

Usage (admin credentials come from the environment, never from shell history):

    DWZ_ADMIN_USERNAME=admin DWZ_ADMIN_PASSWORD='***' \
      python3 deploy/demo/readonly_demo.py --base-url https://s.example.com

Options:
    --demo-password  password for the public `demo` account (default DwzDemo#2026)
    --skip-reset     only reconcile role / accounts / workspace, keep demo data

The script uses the regular admin API and performs these steps:
  1. Create/reconcile the `demo_readonly` role (read + export permissions only);
  2. Create/reconcile the dedicated demo workspace;
  3. Create/reconcile a non-sensitive workspace owner `demo_owner` and the public
     `demo` account (fixed password from --demo-password, TOTP disabled);
  4. Ensure the workspace only contains those demo accounts, and neither demo
     account belongs to any other workspace (especially the default one);
  5. In the demo workspace run demo/cleanup + demo/seed: four sample short links
     and synthetic clicks for the last seven days; revoke demo sessions.

Read-only enforcement is server-side: the roles are `demo_readonly`, so the
DemoReadOnly middleware rejects every non-GET/HEAD/OPTIONS request except
POST /admin/api/auth/logout. This script never touches the default workspace's
real links, statistics or configuration. It requires a server version that
contains the DemoReadOnly middleware.
"""
import argparse
import json
import os
import secrets
import sys
import urllib.error
import urllib.request

DEMO_ROLE = "demo_readonly"
DEMO_ROLE_DISPLAY = "只读演示"
DEMO_ROLE_DESC = "公开只读演示：仅可读取演示工作区数据，写操作一律拒绝"
DEMO_USERNAME = "demo"
DEMO_EMAIL = "demo@example.com"
DEMO_DISPLAY = "演示访客"
DEMO_OWNER_USERNAME = "demo_owner"
DEMO_OWNER_EMAIL = "demo-owner@example.com"
DEMO_OWNER_DISPLAY = "演示管理员"
DEMO_WORKSPACE = "只读演示工作区"
DEMO_WORKSPACE_DESC = "公开只读 Demo 示例数据；禁止写入真实业务数据"
DEMO_PASSWORD_DEFAULT = "DwzDemo#2026"

# Read + export only; no configs / monitor / users / roles / members /
# violations / audit permissions, so real operational data is not reachable.
DEMO_PERMISSIONS = [
    "short_urls.read",
    "short_urls.export",
    "stats.read",
    "stats.export",
    "domains.read",
    "api_keys.read",
    "webhooks.read",
]


class ApiError(RuntimeError):
    pass


class Api:
    def __init__(self, base_url):
        self.base = base_url.rstrip("/")
        self.token = ""

    def call(self, method, path, body=None, workspace_id=None):
        data = json.dumps(body).encode("utf-8") if body is not None else None
        headers = {
            "Content-Type": "application/json",
            "Origin": self.base,
            "Referer": self.base + "/admin/",
        }
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        if workspace_id is not None:
            headers["X-Workspace-Id"] = str(workspace_id)
        req = urllib.request.Request(self.base + path, data=data, method=method, headers=headers)
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                raw = resp.read().decode("utf-8")
                return resp.status, json.loads(raw) if raw else {}
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", "replace")
            try:
                payload = json.loads(raw)
            except ValueError:
                payload = raw
            return exc.code, payload
        except urllib.error.URLError as exc:
            raise ApiError(f"{method} {path}: cannot reach {self.base}: {exc.reason}") from exc

    def ok(self, method, path, body=None, workspace_id=None):
        status, payload = self.call(method, path, body, workspace_id)
        if status < 200 or status >= 300:
            msg = payload.get("msg") if isinstance(payload, dict) else payload
            raise ApiError(f"{method} {path} -> HTTP {status}: {str(msg)[:300]}")
        return payload


def data_of(payload):
    return payload.get("data") if isinstance(payload, dict) else None


def login(api, username, password):
    payload = api.ok("POST", "/admin/api/auth/login", {"username": username, "password": password})
    token = (data_of(payload) or {}).get("access_token")
    if not token:
        raise ApiError("login succeeded but no access_token returned")
    api.token = token
    me = data_of(api.ok("GET", "/admin/api/auth/me")) or {}
    if not me.get("id"):
        raise ApiError("cannot determine the acting admin id")
    return int(me["id"])


def ensure_role(api):
    roles = data_of(api.ok("GET", "/admin/api/roles")) or []
    role = next((r for r in roles if r.get("name") == DEMO_ROLE), None)
    if role is None:
        payload = api.ok(
            "POST",
            "/admin/api/roles",
            {"name": DEMO_ROLE, "display_name": DEMO_ROLE_DISPLAY, "description": DEMO_ROLE_DESC},
        )
        role = data_of(payload)
        if not isinstance(role, dict) or not role.get("id"):
            raise ApiError("create role returned no id: " + str(payload)[:200])
    else:
        api.ok(
            "PUT",
            f"/admin/api/roles/{role['id']}",
            {"display_name": DEMO_ROLE_DISPLAY, "description": DEMO_ROLE_DESC},
        )
    role_id = int(role["id"])
    api.ok("PUT", f"/admin/api/roles/{role_id}/permissions", {"permissions": DEMO_PERMISSIONS})
    roles = data_of(api.ok("GET", "/admin/api/roles")) or []
    role = next((r for r in roles if r.get("id") == role_id), None)
    actual = set((role or {}).get("permissions") or [])
    if actual != set(DEMO_PERMISSIONS):
        raise ApiError(f"role permissions unexpected: {sorted(actual)}")
    return role_id


def list_users(api):
    out = []
    page = 1
    while True:
        payload = api.ok("GET", f"/admin/api/users?page={page}&per_page=100")
        data = data_of(payload) or {}
        rows = data.get("list") or []
        out.extend(rows)
        total = int(data.get("total") or 0)
        if len(out) >= total or not rows:
            return out
        page += 1


def ensure_user(api, username, email, display, role_id, password, workspace_id):
    users = list_users(api)
    user = next((u for u in users if u.get("username") == username), None)
    if user is None:
        payload = api.ok(
            "POST",
            "/admin/api/users",
            {
                "username": username,
                "email": email,
                "password": password,
                "display_name": display,
                "role_ids": [role_id],
            },
            workspace_id=workspace_id,
        )
        user = data_of(payload)
        if not isinstance(user, dict) or not user.get("id"):
            raise ApiError("create user returned no id: " + str(payload)[:200])
        user_id = int(user["id"])
    else:
        user_id = int(user["id"])
        api.ok(
            "PUT",
            f"/admin/api/users/{user_id}",
            {"email": email, "display_name": display, "status": 1},
        )
        api.ok("PUT", f"/admin/api/users/{user_id}/password", {"password": password})
        api.ok("PUT", f"/admin/api/users/{user_id}/roles", {"role_ids": [role_id]})
        if user.get("totp_enabled"):
            # A previous visitor must not be able to lock the shared demo behind
            # a TOTP secret. Ignore "not enabled" responses.
            status, payload = api.call("DELETE", f"/admin/api/users/{user_id}/totp")
            if status not in (200, 204, 400, 404):
                raise ApiError(f"reset TOTP for {username} -> HTTP {status}: {str(payload)[:200]}")
    return user_id


def ensure_workspace(api):
    workspaces = data_of(api.ok("GET", "/admin/api/workspaces")) or []
    ws = next((w for w in workspaces if w.get("name") == DEMO_WORKSPACE), None)
    if ws is None:
        payload = api.ok(
            "POST",
            "/admin/api/workspaces",
            {"name": DEMO_WORKSPACE, "description": DEMO_WORKSPACE_DESC},
        )
        ws = data_of(payload)
        if not isinstance(ws, dict) or not ws.get("id"):
            raise ApiError("create workspace returned no id: " + str(payload)[:200])
    ws_id = int(ws["id"])
    if ws_id == 1:
        raise ApiError("refusing to use the default workspace (id=1) for the public demo")
    return ws_id


def workspace_members(api, ws_id):
    payload = api.ok("GET", f"/admin/api/workspaces/{ws_id}/members")
    data = data_of(payload)
    members = data.get("members") if isinstance(data, dict) else data
    return members or []


def ensure_demo_workspace_members(api, ws_id, owner_id, demo_id):
    """The demo workspace must only contain the two synthetic demo accounts."""
    members = workspace_members(api, ws_id)
    by_id = {int(m["user_id"]): m for m in members}
    for uid, username in ((owner_id, DEMO_OWNER_USERNAME), (demo_id, DEMO_USERNAME)):
        if uid not in by_id:
            status, payload = api.call(
                "POST",
                f"/admin/api/workspaces/{ws_id}/members",
                {"login": username, "role": "owner" if uid == owner_id else "member"},
            )
            if status not in (200, 201) and "已" not in str(payload):
                raise ApiError(f"add {username} to demo workspace -> HTTP {status}: {str(payload)[:200]}")
    # Ensure the synthetic owner is actually an owner before removing anyone.
    api.ok("PUT", f"/admin/api/workspaces/{ws_id}/members/{owner_id}", {"role": "owner"})
    # Remove the acting admin / any stray member from the demo workspace so real
    # admin identity and email are never exposed through the member list.
    members = workspace_members(api, ws_id)
    for m in members:
        uid = int(m.get("user_id", 0))
        if uid in (owner_id, demo_id):
            continue
        status, payload = api.call("DELETE", f"/admin/api/workspaces/{ws_id}/members/{uid}")
        if status not in (200, 204):
            raise ApiError(f"remove non-demo member {uid} from demo workspace -> HTTP {status}: {str(payload)[:200]}")


def remove_demo_memberships_elsewhere(api, ws_id, owner_id, demo_id):
    """Demo accounts must not belong to the default/production workspace."""
    workspaces = data_of(api.ok("GET", "/admin/api/workspaces")) or []
    for ws in workspaces:
        wid = int(ws.get("id", 0))
        if not wid or wid == ws_id:
            continue
        for m in workspace_members(api, wid):
            uid = int(m.get("user_id", 0))
            if uid not in (owner_id, demo_id):
                continue
            status, payload = api.call("DELETE", f"/admin/api/workspaces/{wid}/members/{uid}")
            if status not in (200, 204) and "不存在" not in str(payload):
                raise ApiError(f"remove demo account {uid} from workspace {wid} -> HTTP {status}: {str(payload)[:200]}")


def main():
    parser = argparse.ArgumentParser(description="Create/reset the public read-only demo account")
    parser.add_argument("--base-url", default=os.environ.get("DWZ_BASE_URL", "http://localhost"))
    parser.add_argument("--demo-password", default=os.environ.get("DWZ_DEMO_PASSWORD", DEMO_PASSWORD_DEFAULT))
    parser.add_argument("--skip-reset", action="store_true")
    args = parser.parse_args()

    admin_user = os.environ.get("DWZ_ADMIN_USERNAME", "")
    admin_pass = os.environ.get("DWZ_ADMIN_PASSWORD", "")
    if not admin_user or not admin_pass:
        print("请通过环境变量 DWZ_ADMIN_USERNAME / DWZ_ADMIN_PASSWORD 提供管理员凭据", file=sys.stderr)
        return 2

    api = Api(args.base_url)
    acting_admin_id = login(api, admin_user, admin_pass)
    role_id = ensure_role(api)
    print(f"[ok] 角色 {DEMO_ROLE} (id={role_id})：{', '.join(DEMO_PERMISSIONS)}")
    ws_id = ensure_workspace(api)
    print(f"[ok] 工作区「{DEMO_WORKSPACE}」(id={ws_id})")
    owner_id = ensure_user(
        api, DEMO_OWNER_USERNAME, DEMO_OWNER_EMAIL, DEMO_OWNER_DISPLAY,
        role_id, secrets.token_urlsafe(24), ws_id,
    )
    print(f"[ok] 演示管理员 {DEMO_OWNER_USERNAME} (id={owner_id})：只读角色 + 工作区所有者")
    demo_id = ensure_user(
        api, DEMO_USERNAME, DEMO_EMAIL, DEMO_DISPLAY, role_id, args.demo_password, ws_id,
    )
    print(f"[ok] 演示账号 {DEMO_USERNAME} (id={demo_id})：登录 2FA 已关闭，密码已重置")
    ensure_demo_workspace_members(api, ws_id, owner_id, demo_id)
    remove_demo_memberships_elsewhere(api, ws_id, owner_id, demo_id)
    print(f"[ok] 演示工作区成员仅保留 {DEMO_OWNER_USERNAME} / {DEMO_USERNAME}；演示账号已移出其他工作区")
    if acting_admin_id == demo_id or acting_admin_id == owner_id:
        raise ApiError("refusing to continue: the acting admin is one of the demo accounts")

    if not args.skip_reset:
        cleanup = api.ok("DELETE", "/admin/api/demo/cleanup", workspace_id=ws_id)
        deleted = (data_of(cleanup) or {}).get("deleted", 0)
        # Invalidate existing demo visitors so a reset truly resets the view.
        status, payload = api.call("DELETE", f"/admin/api/users/{demo_id}/sessions")
        if status not in (200, 204):
            print(f"[warn] 清理 demo 登录会话失败：HTTP {status} {str(payload)[:120]}", file=sys.stderr)
        seed = api.ok("POST", "/admin/api/demo/seed", workspace_id=ws_id)
        seed_data = data_of(seed) or {}
        print(
            f"[ok] 示例数据已重置：清理 {deleted} 条，新建 {seed_data.get('created', 0)} 条，"
            f"示例点击 {seed_data.get('clicks', 0)} 次"
        )
    print("完成。只读边界由 demo_readonly 角色 + 后端 DemoReadOnly 中间件强制；请勿把真实数据放进该工作区。")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except ApiError as exc:
        print(f"[error] {exc}", file=sys.stderr)
        sys.exit(1)
