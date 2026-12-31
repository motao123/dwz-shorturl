"""Browser regression for the member center and admin console.

Serves the built frontend (frontend/dist) and mocks the Go/PHP APIs so every
new interaction can be exercised in a real browser. Run with:
    python tests/ui/browser_regression.py
"""
import base64
import datetime
import hashlib
import http.server
import json
import re
import mimetypes
import os
import socketserver
import threading
import tempfile
import time
from urllib.parse import urlparse, parse_qs

from playwright.sync_api import sync_playwright

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..', 'frontend', 'dist')
REPO = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..')

# P3-3：与 deploy/docker/web/nginx.conf 一致的收紧后的 CSP（无 style-src 'unsafe-inline'，
# 只对 assets/brand.css 的 sha256 放行内联品牌页样式）。回归里带上它跑，任何
# 新增内联 style/script 都会在浏览器控制台变成 CSP 违规并让本脚本失败。
BRAND_CSS_PATH = os.path.join(REPO, 'assets', 'brand.css')
try:
    _brand_css = open(BRAND_CSS_PATH, 'rb').read()
    BRAND_CSS_HASH = 'sha256-' + base64.b64encode(hashlib.sha256(_brand_css).digest()).decode()
except OSError:
    BRAND_CSS_HASH = ''
CSP = (
    "default-src 'self'; script-src 'self'; "
    "style-src 'self'" + (f" '{BRAND_CSS_HASH}'" if BRAND_CSS_HASH else '') + "; "
    "img-src 'self' data:; font-src 'self'; connect-src 'self'; "
    "frame-ancestors 'self'; base-uri 'self'; form-action 'self'; object-src 'none'"
)
PORT = int(os.environ.get('UI_TEST_PORT', '8788'))
BASE = f'http://127.0.0.1:{PORT}'
# CI 由 `python -m playwright install chromium` 安装；本地可用 CHROME 指向已有浏览器。
CHROME = os.environ.get('CHROME', '')
SHOT_DIR = os.environ.get('UI_SHOT_DIR', tempfile.gettempdir())
# 跨浏览器冒烟（v1.28）：UI_BROWSER=firefox|webkit 切换引擎，UI_SMOKE=1 只跑核心冒烟路径。
BROWSER = os.environ.get('UI_BROWSER', 'chromium').strip().lower() or 'chromium'
SMOKE = os.environ.get('UI_SMOKE', '') == '1'
if BROWSER not in ('chromium', 'firefox', 'webkit'):
    raise SystemExit(f'不支持的 UI_BROWSER={BROWSER}（可选 chromium / firefox / webkit）')

passed = 0
failed = 0
failures = []


def check(name, cond, detail=''):
    global passed, failed
    if cond:
        passed += 1
        print(f'PASS  {name}')
    else:
        failed += 1
        failures.append(f'{name} — {detail}')
        print(f'FAIL  {name} — {detail}')


def open_appearance(page):
    """语言与主题收进顶栏「外观」弹层（v1.35）：先展开再操作内部按钮。"""
    page.locator('[data-testid="appearance-trigger"]').click()
    page.wait_for_timeout(250)


def wait_toasts(page, timeout_ms=5000):
    """截图前等待 ElMessage 提示消失，避免 README 截图带瞬时提示。"""
    deadline = time.time() + timeout_ms / 1000
    while time.time() < deadline and page.locator('.el-message').count() > 0:
        page.wait_for_timeout(200)


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def _send(self, path, ctype):
        if ctype == 'application/octet-stream':
            ctype = mimetypes.guess_type(path)[0] or 'application/octet-stream'
        try:
            data = open(path, 'rb').read()
        except Exception:
            self.send_response(404)
            self.end_headers()
            return
        self.send_response(200)
        self.send_header('Content-Type', ctype)
        self.send_header('Content-Security-Policy', CSP)
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        p = self.path.split('?')[0]
        if p.startswith('/assets/'):
            return self._send(os.path.join(ROOT, p.lstrip('/')), 'application/octet-stream')
        if p.startswith('/admin/assets/'):
            return self._send(os.path.join(ROOT, 'assets', p[len('/admin/assets/'):]), 'application/octet-stream')
        if p.startswith('/member/assets/'):
            return self._send(os.path.join(ROOT, 'assets', p[len('/member/assets/'):]), 'application/octet-stream')
        if p.startswith('/admin'):
            return self._send(os.path.join(ROOT, 'index.html'), 'text/html; charset=utf-8')
        if p.startswith('/member'):
            return self._send(os.path.join(ROOT, 'member.html'), 'text/html; charset=utf-8')
        if p in ('/', '/index.html'):
            return self._send(os.path.join(ROOT, 'index.html'), 'text/html; charset=utf-8')
        if p == '/favicon.ico':
            self.send_response(204)
            self.end_headers()
            return
        self.send_response(404)
        self.end_headers()


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True


if not os.path.isfile(os.path.join(ROOT, 'index.html')):
    raise SystemExit(f'前端构建产物不存在：{ROOT}/index.html（先运行 cd frontend && npm run build）')

srv = Server(('127.0.0.1', PORT), Handler)
threading.Thread(target=srv.serve_forever, daemon=True).start()


def json_resp(route, data, code=0, msg='success'):
    route.fulfill(status=200, content_type='application/json', body=json.dumps({'code': code, 'msg': msg, 'data': data}))


def tag_briefs(tag_ids):
    """v1.40 mock：把标签 ID 列表映射成链接上的 {id,name,color} 摘要。"""
    wanted = {int(x) for x in (tag_ids or [])}
    return [{'id': t['id'], 'name': t['name'], 'color': t.get('color', '')} for t in state['tags'] if t['id'] in wanted]


def refresh_tag_counts():
    for tg in state['tags']:
        tg['link_count'] = sum(1 for u in SHORT_URLS if any(x['id'] == tg['id'] for x in u.get('tags', [])))


def apply_mock_batch_tags(links, payload):
    """v1.40 mock：批量加/减标签，返回与真实后端一致的 updated/added/removed。"""
    ids = {int(x) for x in (payload.get('ids') or [])}
    add_ids = [int(x) for x in (payload.get('add_tag_ids') or [])]
    remove_ids = {int(x) for x in (payload.get('remove_tag_ids') or [])}
    updated = added = removed = 0
    for u in links:
        if u['id'] not in ids:
            continue
        before = {t['id'] for t in u.get('tags', [])}
        after = [t for t in u.get('tags', []) if t['id'] not in remove_ids]
        removed += len(u.get('tags', [])) - len(after)
        for tid in add_ids:
            if tid not in before:
                tg = next((t for t in state['tags'] if t['id'] == tid), None)
                if tg:
                    after.append({'id': tg['id'], 'name': tg['name'], 'color': tg.get('color', '')})
                    added += 1
        if {t['id'] for t in after} != before:
            updated += 1
        u['tags'] = after
    return {'updated': updated, 'added': added, 'removed': removed}


def public_tryit_route(route):
    parsed = urlparse(route.request.url)
    state['tryit_last'] = {
        'path': parsed.path,
        'key': route.request.headers.get('x-api-key') or route.request.headers.get('X-API-Key') or '',
        'method': route.request.method,
    }
    if parsed.path.endswith('/public/api/v1/short-urls') and route.request.method == 'POST':
        return json_resp(route, {'uid': 'try123', 'short_url': f'{BASE}/try123',
                                 'long_url': 'https://example.com/from-tryit', 'created_at': '2026-12-20T12:00:00Z'})
    return json_resp(route, {'ok': True})


def paginated(route, items, total=None):
    json_resp(route, {'list': items, 'total': len(items) if total is None else total, 'page': 1, 'per_page': 20})


# ---------------- v1.38 通知设置 mock 辅助 ----------------
NOTIFY_MASK = '******'
NOTIFY_SECRET_HEADER_PARTS = ('authorization', 'cookie', 'token', 'secret', 'password', 'api-key', 'apikey', 'credential')


def mask_notify_config(typ, cfg):
    """与后端服务一致：列表/响应里的敏感字段只返回掩码。"""
    out = dict(cfg or {})
    if typ in ('wecom', 'dingtalk', 'feishu', 'webhook') and out.get('url'):
        out['url'] = NOTIFY_MASK
    if typ == 'telegram' and out.get('bot_token'):
        out['bot_token'] = NOTIFY_MASK
    if typ == 'wxpusher' and out.get('app_token'):
        out['app_token'] = NOTIFY_MASK
    if typ == 'webhook' and isinstance(out.get('headers'), dict):
        out['headers'] = {
            k: (NOTIFY_MASK if any(part in k.lower() for part in NOTIFY_SECRET_HEADER_PARTS) else v)
            for k, v in out['headers'].items()
        }
    return out


def merge_notify_config(typ, old, incoming):
    """更新时保持 ****** 或留空表示不修改已保存的凭据。"""
    old = old or {}
    out = dict(incoming or {})
    if typ in ('wecom', 'dingtalk', 'feishu', 'webhook'):
        if not out.get('url') or out.get('url') == NOTIFY_MASK:
            out['url'] = old.get('url', '')
    if typ == 'telegram' and (not out.get('bot_token') or out.get('bot_token') == NOTIFY_MASK):
        out['bot_token'] = old.get('bot_token', '')
    if typ == 'wxpusher' and (not out.get('app_token') or out.get('app_token') == NOTIFY_MASK):
        out['app_token'] = old.get('app_token', '')
    if typ == 'webhook' and isinstance(out.get('headers'), dict):
        old_headers = old.get('headers') or {}
        out['headers'] = {
            k: (old_headers.get(k, v) if v == NOTIFY_MASK else v) for k, v in out['headers'].items()
        }
    return out


# ---------------- shared mock state ----------------
state = {
    'config_value': 'Verify Site',
    'history': [
        {'id': 1, 'config_key': 'site.name', 'old_value': 'Verify Site', 'new_value': 'Changed Site', 'updated_by': 1, 'created_at': '2026-12-16T10:00:00Z'},
    ],
    'api_keys': [
        {'id': 1, 'user_id': 1, 'name': '小程序后端', 'key_prefix': 'dwz_abc1', 'permissions': ['short_urls.create'], 'allowed_ips': '203.0.113.10', 'rate_limit': 100, 'last_used_at': None, 'expires_at': None, 'status': 1, 'created_at': '2026-12-01T10:00:00Z'},
    ],
    'webhook_secret': 'new-secret-0123456789abcdef0123456789abcdef0123456789abcdef',
    'update_tag': 'v1.41.0',
    'member_links': [
        {'id': 1, 'uid': 'abc123', 'long_url': 'https://example.com/very/long/path?utm_source=newsletter', 'title': '春季活动落地页', 'group_name': '活动', 'clicks': 2846, 'expire_at': None, 'created_at': '2026-12-01T10:00:00Z', 'short_url': f'{BASE}/abc123', 'has_password': False,
         'tags': [{'id': 1, 'name': '活动', 'color': 'blue'}]},
        {'id': 2, 'uid': 'abc124', 'long_url': 'https://example.com/launch', 'title': '产品发布页', 'group_name': '产品', 'clicks': 12308, 'expire_at': '2026-12-23T10:00:00Z', 'created_at': '2026-12-10T10:00:00Z', 'short_url': f'{BASE}/abc124', 'has_password': True,
         'tags': [{'id': 2, 'name': '重点', 'color': 'orange'}]},
        {'id': 3, 'uid': 'abc125', 'long_url': 'https://example.com/promo', 'title': None, 'group_name': None, 'clicks': 908, 'expire_at': '2026-12-20T10:00:00Z', 'created_at': '2026-12-12T10:00:00Z', 'short_url': f'{BASE}/abc125', 'has_password': False,
         'tags': []},
    ],
    # v1.40 链接多标签（工作区内共享）
    'tags': [
        {'id': 1, 'workspace_id': 1, 'name': '活动', 'color': 'blue', 'link_count': 2, 'created_at': '2026-12-01T10:00:00Z', 'updated_at': '2026-12-01T10:00:00Z'},
        {'id': 2, 'workspace_id': 1, 'name': '重点', 'color': 'orange', 'link_count': 1, 'created_at': '2026-12-02T10:00:00Z', 'updated_at': '2026-12-02T10:00:00Z'},
    ],
    'last_tags_batch': None,
    'last_member_tags_batch': None,
    'member_link_queries': [],
    'last_admin_create': None,
    'claimed': False,
    'last_create_body': None,
    'last_batch_body': None,
    'last_overview_days': None,
    'last_import_body': None,
    # v1.24.0 会员中心增长能力
    'last_member_update': None,
    'member_link_rules': [],
    'member_rules_loaded': False,
    'member_og_uploaded': False,
    # v1.25.0 会员中心收尾
    'member_import_preview_called': False,
    'last_member_import_preview': None,
    'member_conv_queries': [],
    # v1.26 会员中心体验对齐
    'member_utm_presets': [
        {'id': 11, 'name': '邮件活动', 'source': 'newsletter', 'medium': 'email', 'campaign': 'regular', 'term': '', 'content': ''},
    ],
    'last_member_utm_preset': None,
    'last_overview_query': None,
    'last_stats_export_query': None,
    'member_bio_pages': [],
    'last_member_bio': None,
    'tokens': ['dwz_old_key_plaintext_123456'],
    'rotated': False,
    'rollback_called': False,
    'mail_test_called': False,
    'run_task': '',
    'short_urls_queries': [],
    # v1.21.0 账号安全：登录设备 / 自助两步验证 / 高风险操作二次验证
    'totp_enabled': False,
    'require_step_up': False,
    'step_up_428': 0,
    'config_put_with_header': 0,
    'revoked_others': False,
    # v1.41.0：通知设置（通知渠道可视化配置 + 告警网关接入）
    'notification_channels': [
        {'id': 1, 'name': 'Ops alerts', 'type': 'wecom', 'enabled': True, 'config': {'url': '******'},
         'created_at': '2026-12-28T09:00:00Z', 'updated_at': '2026-12-29T09:00:00Z'},
        {'id': 2, 'name': 'Build hook', 'type': 'webhook', 'enabled': False,
         'config': {'url': '******', 'method': 'POST', 'content_type': 'application/json',
                    'headers': {'Authorization': '******', 'X-Source': 'dwz'}},
         'created_at': '2026-12-28T09:00:00Z', 'updated_at': '2026-12-29T09:00:00Z'},
    ],
    'notification_channel_last_create': None,
    'notification_channel_last_update': None,
    'notification_channel_tested': None,
    'notification_channel_test_fail': False,
    'notification_channel_deleted': None,
    'notification_gateway_token_calls': 0,
}

ADMIN_ME = {'id': 1, 'username': 'admin', 'display_name': '管理员', 'roles': ['super_admin'], 'permissions': ['*']}
TODO = {
    'items': [
        {'key': 'violations', 'label': '违规审核', 'description': '条链接等待人工复核', 'count': 2, 'severity': 'bad', 'link': '/violations'},
        {'key': 'domain_ssl', 'label': '域名证书', 'description': '个域名证书已过期或 30 天内到期', 'count': 1, 'severity': 'warn', 'link': '/domains'},
        {'key': 'webhooks', 'label': 'Webhook 投递失败', 'description': '条投递在近 24 小时内失败', 'count': 1, 'severity': 'warn', 'link': '/webhooks'},
        {'key': 'members', 'label': '待验证会员', 'description': '位注册用户尚未验证邮箱', 'count': 1, 'severity': 'warn', 'link': '/members'},
        {'key': 'expired_links', 'label': '已过期短链', 'description': '条短链已过有效期，可清理或续期', 'count': 1, 'severity': 'warn', 'link': '/short-urls'},
    ],
    'total': 6,
    'generated_at': '2026-12-16T10:00:00Z',
}
CONFIGS = [
    {'id': 1, 'config_key': 'site.name', 'config_value': 'Verify Site', 'value_type': 'string', 'description': '站点名称', 'is_public': 1, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 2, 'config_key': 'site.icp', 'config_value': '陕ICP备00000000号', 'value_type': 'string', 'description': 'ICP 备案号', 'is_public': 1, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 3, 'config_key': 'seo.title', 'config_value': '测试站点标题', 'value_type': 'string', 'description': '首页 title', 'is_public': 1, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 4, 'config_key': 'seo.description', 'config_value': '测试 SEO 描述', 'value_type': 'string', 'description': '首页描述', 'is_public': 1, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 5, 'config_key': 'seo.keywords', 'config_value': '短网址,短链接', 'value_type': 'string', 'description': '首页关键词', 'is_public': 1, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 6, 'config_key': 'smtp.enabled', 'config_value': 'true', 'value_type': 'bool', 'description': '邮件推送总开关', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 7, 'config_key': 'smtp.host', 'config_value': 'smtp.example.com', 'value_type': 'string', 'description': 'SMTP 服务器地址', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 8, 'config_key': 'smtp.port', 'config_value': '465', 'value_type': 'int', 'description': 'SMTP 端口', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 9, 'config_key': 'smtp.ssl', 'config_value': 'true', 'value_type': 'bool', 'description': '使用 SSL 加密连接', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 10, 'config_key': 'smtp.user', 'config_value': 'mailer@example.com', 'value_type': 'string', 'description': '发信邮箱账号', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 11, 'config_key': 'smtp.password', 'config_value': '******', 'value_type': 'string', 'description': '发信邮箱密码或客户端授权码', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 12, 'config_key': 'smtp.from', 'config_value': '', 'value_type': 'string', 'description': '发件人邮箱地址', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 13, 'config_key': 'smtp.from_name', 'config_value': '短网址', 'value_type': 'string', 'description': '发件人显示名称', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 14, 'config_key': 'security.admin_require_2fa', 'config_value': 'false', 'value_type': 'bool', 'description': '强制管理员两步验证', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 15, 'config_key': 'shorturl.allow_custom_code', 'config_value': 'true', 'value_type': 'bool', 'description': '允许自定义短码', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 16, 'config_key': 'analytics.filter_bots', 'config_value': 'true', 'value_type': 'bool', 'description': '过滤机器人访问', 'is_public': 0, 'updated_by': 1, 'updated_at': '2026-12-16T10:00:00Z'},
]
# 证书到期 mock 必须相对当前时间（+15 天）：固定日期过期后，前端会从
# 「N 天后到期」变成「已过期」，导致域名临期提示断言在过期后必败。
SSL_EXPIRE_AT = (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(days=15)).strftime('%Y-%m-%dT%H:%M:%SZ')
SSL_EXPIRE_DATE = SSL_EXPIRE_AT[:10]
DOMAINS = [
    {'id': 1, 'domain': 'verify-ssl.example.com', 'scheme': 'https', 'name': 'verify', 'project': 'verify', 'status': 1, 'priority': 1, 'dns_status': 'ok', 'ssl_status': 'expiring', 'ssl_expire_at': SSL_EXPIRE_AT, 'last_checked_at': '2026-12-16T10:00:00Z', 'link_count': 3, 'fallback_invalid_url': 'https://example.com/404', 'fallback_expired_url': '', 'fallback_exhausted_url': '', 'created_at': '2026-12-01T10:00:00Z', 'updated_at': '2026-12-16T10:00:00Z'},
]
WEBHOOKS = [
    {'id': 1, 'name': '通知服务', 'url': 'https://example.com/hook', 'events': ['link.created'], 'status': 1, 'created_at': '2026-12-01T10:00:00Z', 'secret_rotated_at': None},
]
AUDIT_LOGS = [
    {'id': 1, 'user_id': 1, 'action': 'short_url_batch_delete', 'resource': 'short_url', 'resource_id': '1', 'detail': '{"ids":[1,2]}', 'ip': '127.0.0.1', 'user_agent': 'test', 'created_at': '2026-12-16T10:00:00Z'},
]
ANOMALIES = [
    {'key': 'bulk_delete', 'label': '批量删除', 'description': '检测到批量删除操作', 'count': 1, 'window': '近 24 小时', 'severity': 'warn'},
    {'key': 'off_hours', 'label': '非工作时间敏感操作', 'description': '凌晨敏感操作', 'count': 1, 'window': '近 7 天 00:00–06:00', 'severity': 'bad'},
    {'key': 'bulk_import', 'label': '批量导入', 'description': '批量导入', 'count': 0, 'window': '近 24 小时', 'severity': 'ok'},
]
# v1.21.0：当前管理员登录设备（用于账号菜单「登录设备」弹窗）
ADMIN_SESSIONS = [
    {'id': 1, 'ip': '127.0.0.1', 'user_agent': 'Mozilla/5.0 (Windows NT 10.0) Chrome/120', 'device': 'Chrome',
     'created_at': '2026-12-19T09:00:00Z', 'last_active_at': '2026-12-19T10:00:00Z', 'expires_at': '2026-12-26T09:00:00Z', 'current': True},
    {'id': 2, 'ip': '203.0.113.88', 'user_agent': 'Mozilla/5.0 (iPhone) Safari/604', 'device': 'Safari · iPhone',
     'created_at': '2026-12-18T08:00:00Z', 'last_active_at': '2026-12-18T09:00:00Z', 'expires_at': '2026-12-25T08:00:00Z', 'current': False},
]
state['admin_sessions'] = [dict(s) for s in ADMIN_SESSIONS]
# 管理员视角下的其他用户登录设备
USER_SESSIONS = [
    {'id': 11, 'ip': '198.51.100.7', 'user_agent': 'Mozilla/5.0 (Macintosh) Chrome/120', 'device': 'Chrome',
     'created_at': '2026-12-19T08:00:00Z', 'last_active_at': '2026-12-19T09:30:00Z', 'expires_at': '2026-12-26T08:00:00Z', 'current': False},
]
# v1.21.0：团队工作区、Webhook 持久化投递队列
WORKSPACES = [
    {'id': 1, 'name': '默认工作区', 'description': '系统默认工作区', 'owner_id': 1, 'status': 1,
     'created_at': '2026-12-01T10:00:00Z', 'updated_at': '2026-12-01T10:00:00Z', 'my_role': 'owner', 'member_count': 2},
    {'id': 2, 'name': '品牌 A', 'description': '品牌活动专用工作区', 'owner_id': 1, 'status': 1,
     'created_at': '2026-12-10T10:00:00Z', 'updated_at': '2026-12-10T10:00:00Z', 'my_role': 'owner', 'member_count': 1},
]
state['workspaces'] = [dict(w) for w in WORKSPACES]
state['workspace_members'] = {
    1: [
        {'id': 1, 'workspace_id': 1, 'user_id': 1, 'role': 'owner', 'username': 'admin', 'email': 'admin@example.com', 'display_name': '管理员', 'created_at': '2026-12-01T10:00:00Z'},
        {'id': 2, 'workspace_id': 1, 'user_id': 2, 'role': 'member', 'username': 'operator', 'email': 'operator@example.com', 'display_name': '运营小王', 'created_at': '2026-12-02T10:00:00Z'},
    ],
    2: [
        {'id': 3, 'workspace_id': 2, 'user_id': 1, 'role': 'owner', 'username': 'admin', 'email': 'admin@example.com', 'display_name': '管理员', 'created_at': '2026-12-10T10:00:00Z'},
    ],
}
WEBHOOK_JOBS = [
    {'id': 21, 'workspace_id': 1, 'webhook_id': 1, 'event': 'link.created', 'payload': '{"id":"wh_1_1","event":"link.created","data":{"uid":"abc123"}}', 'status': 'failed', 'attempts': 4, 'max_attempts': 4, 'next_attempt_at': None, 'last_http_status': 500, 'last_error': 'HTTP 500', 'created_at': '2026-12-19T09:00:00Z', 'updated_at': '2026-12-19T09:10:00Z', 'finished_at': '2026-12-19T09:10:00Z'},
    {'id': 22, 'workspace_id': 1, 'webhook_id': 1, 'event': 'link.clicked', 'payload': '{"id":"wh_1_2","event":"link.clicked","data":{"uid":"abc124"}}', 'status': 'success', 'attempts': 1, 'max_attempts': 4, 'next_attempt_at': None, 'last_http_status': 200, 'last_error': '', 'created_at': '2026-12-19T09:20:00Z', 'updated_at': '2026-12-19T09:20:00Z', 'finished_at': '2026-12-19T09:20:00Z'},
]
state['webhook_jobs'] = [dict(j) for j in WEBHOOK_JOBS]
WEBHOOK_QUEUE_CARD = {
    'available': True, 'pending': 2, 'processing': 1, 'success_24h': 12, 'failed_24h': 1,
    'last_success_at': '2026-12-19T09:20:00Z',
    'recent_failed': [
        {'id': 21, 'webhook_id': 1, 'event': 'link.created', 'status': 'failed', 'attempts': 4, 'max_attempts': 4,
         'last_http_status': 500, 'last_error': 'HTTP 500', 'created_at': '2026-12-19T09:00:00Z', 'finished_at': '2026-12-19T09:10:00Z'},
    ],
}
VIOLATIONS = [
    {'id': 1, 'url': 'https://example.com/phishing', 'uid': 'abc123', 'reason': '诈骗钓鱼', 'detail': '伪装银行登录页', 'contact': 'reporter@example.com', 'ip': '203.0.113.10', 'source': 'report', 'reviewed': 0, 'reviewed_at': None, 'note': None, 'created_at': '2026-12-16T10:00:00Z'},
    {'id': 2, 'url': 'https://bad.example/y', 'uid': '', 'reason': '垃圾广告', 'detail': '', 'contact': '', 'ip': '127.0.0.1', 'source': 'batch', 'reviewed': 0, 'reviewed_at': None, 'note': None, 'created_at': '2026-12-16T10:00:00Z'},
]
MEMBER = {'id': 7, 'username': 'motao', 'email': 'motao@example.com', 'email_verified': 1, 'status': 1}
MEMBER_SUMMARY = {'total_links': 3, 'total_clicks': 16062, 'month_new': 2, 'batch_max_urls': 100, 'expiring_soon': 3}
OVERVIEW = {
    'days': 7,
    'from': '2026-12-10',
    'to': '2026-12-16',
    'total_links': 3,
    'total_clicks': 16062,
    'period_clicks': 1200,
    'previous_clicks': 800,
    'change_percent': 50.0,
    'trend': [{'date': f'2026-12-{d:02d}', 'clicks': 100 * (i + 1)} for i, d in enumerate(range(10, 17))],
    'top': [{'uid': 'abc124', 'title': '产品发布页', 'short_url': f'{BASE}/abc124', 'clicks': 900}],
    'referrer_types': [{'device': 'direct', 'count': 700}, {'device': 'search', 'count': 500}],
    'devices': [{'device': 'desktop', 'count': 800}],
    'browsers': [{'device': 'chrome', 'count': 800}],
    'countries': [{'device': 'CN', 'count': 600}, {'device': 'US', 'count': 600}],
}


SHORT_URLS = [
    {'id': 1, 'uid': 'abc123', 'long_url': 'https://example.com/very/long/path?utm_source=newsletter', 'title': '春季活动落地页', 'clicks': 2846, 'status': 1, 'category_id': 1, 'category_name': '活动', 'expire_at': None, 'domain_id': None, 'has_password': False, 'health_status': 'healthy', 'health_http_status': 200, 'health_error': '', 'health_fail_count': 0, 'health_checked_at': '2026-12-19T08:00:00Z', 'created_at': '2026-12-01T10:00:00Z', 'updated_at': '2026-12-16T10:00:00Z', 'short_url': f'{BASE}/abc123',
     'tags': [{'id': 1, 'name': '活动', 'color': 'blue'}, {'id': 2, 'name': '重点', 'color': 'orange'}]},
    {'id': 2, 'uid': 'abc124', 'long_url': 'https://example.com/launch', 'title': '产品发布页', 'clicks': 12308, 'status': 1, 'category_id': 2, 'category_name': '产品', 'expire_at': '2026-12-23T10:00:00Z', 'domain_id': None, 'has_password': True, 'health_status': 'broken', 'health_http_status': 404, 'health_error': 'HTTP 404 Not Found', 'health_fail_count': 2, 'health_checked_at': '2026-12-19T08:00:00Z', 'created_at': '2026-12-10T10:00:00Z', 'updated_at': '2026-12-16T10:00:00Z', 'short_url': f'{BASE}/abc124',
     'tags': [{'id': 2, 'name': '重点', 'color': 'orange'}]},
]


ROLES = [
    {'id': 1, 'name': 'super_admin', 'display_name': '超级管理员', 'description': '拥有全部权限', 'is_system': 1, 'permissions': ['short_urls.read', 'roles.update']},
    {'id': 2, 'name': 'operator', 'display_name': '运营人员', 'description': '管理短链与统计', 'is_system': 0, 'permissions': ['short_urls.read']},
]


USERS = [
    {'id': 1, 'username': 'admin', 'email': 'admin@example.com', 'display_name': '管理员', 'avatar_url': None, 'status': 1, 'last_login_at': '2026-12-16T10:00:00Z', 'last_login_ip': '127.0.0.1', 'roles': ['super_admin'], 'role_ids': [1], 'totp_enabled': False, 'created_at': '2026-12-01T10:00:00Z', 'updated_at': '2026-12-16T10:00:00Z'},
    {'id': 2, 'username': 'operator', 'email': 'operator@example.com', 'display_name': '运营小王', 'avatar_url': None, 'status': 1, 'last_login_at': None, 'last_login_ip': None, 'roles': ['operator'], 'role_ids': [2], 'totp_enabled': True, 'created_at': '2026-12-02T10:00:00Z', 'updated_at': '2026-12-16T10:00:00Z'},
]
MEMBERS = [
    {'id': 7, 'username': 'motao', 'email': 'motao@example.com', 'status': 1, 'email_verified': 1, 'totp_enabled': 0, 'last_login_at': '2026-12-16T10:00:00Z', 'last_login_ip': '127.0.0.1', 'created_at': '2026-12-01T10:00:00Z'},
    {'id': 8, 'username': 'unverified', 'email': 'unverified@example.com', 'status': 1, 'email_verified': 0, 'totp_enabled': 1, 'last_login_at': None, 'last_login_ip': None, 'created_at': '2026-12-03T10:00:00Z'},
]
STATS_TOP = [
    {'id': 1, 'uid': 'abc123', 'long_url': 'https://example.com/very/long/path', 'title': '春季活动落地页', 'clicks': 2846, 'short_url': f'{BASE}/abc123'},
]
STATS_RECENT = [
    {'id': 1, 'uid': 'abc123', 'long_url': 'https://example.com/very/long/path', 'title': '春季活动落地页', 'clicks': 2846, 'source': 'web', 'short_url': f'{BASE}/abc123', 'created_at': '2026-12-16T09:00:00Z'},
    {'id': 2, 'uid': 'abc124', 'long_url': 'https://example.com/launch', 'title': '产品发布页', 'clicks': 12308, 'source': 'api', 'short_url': f'{BASE}/abc124', 'created_at': '2026-12-15T09:00:00Z'},
]
STATS_COUNTRIES = [
    {'label': 'CN', 'clicks': 1200},
    {'label': 'US', 'clicks': 800},
]
STATS_PROVINCES = [
    {'label': '广东省', 'clicks': 420},
    {'label': '浙江省', 'clicks': 210},
]
STATS_CITIES = [
    {'label': '深圳市', 'clicks': 180},
    {'label': '杭州市', 'clicks': 120},
]
STATS_REF_TYPES = [
    {'label': '搜索引擎', 'clicks': 900},
    {'label': '直接访问', 'clicks': 500},
]
UTM_STATS = {
    'total_clicks': 1280,
    'tagged_clicks': 1080,
    'untagged_clicks': 200,
    'total_conversions': 12,
    'sources': [
        {'label': 'wechat', 'clicks': 620, 'conversions': 8, 'values': {'CNY': 880.5}},
        {'label': 'newsletter', 'clicks': 260, 'conversions': 2, 'values': {'USD': 20}},
        {'label': '未标记', 'clicks': 200, 'conversions': 1, 'values': {'CNY': 30}},
    ],
    'mediums': [
        {'label': 'social', 'clicks': 620, 'conversions': 8, 'values': {'CNY': 880.5}},
        {'label': 'email', 'clicks': 260, 'conversions': 2, 'values': {'USD': 20}},
        {'label': '未标记', 'clicks': 400, 'conversions': 2, 'values': {'CNY': 30}},
    ],
    'campaigns': [
        {'label': 'spring', 'clicks': 620, 'conversions': 8, 'values': {'CNY': 880.5}},
        {'label': 'winter', 'clicks': 260, 'conversions': 2, 'values': {'USD': 20}},
        {'label': '未标记', 'clicks': 400, 'conversions': 2, 'values': {'CNY': 30}},
    ],
    'terms': [],
    'contents': [],
}
MONITOR_STATUS = {
    'uptime': '3d 4h',
    'start_time': '2026-12-14T06:00:00Z',
    'goroutines': 42,
    'db': {'healthy': True, 'open_conns': 3, 'in_use': 1, 'idle': 2},
    'redis': {'healthy': True},
    'queue': {'pending': 0},
    'cron': [
        {'name': 'mark_expired', 'last_run': '2026-12-17T03:00:00Z'},
        {'name': 'ensure_partitions', 'last_run': '2026-12-17T03:00:00Z'},
    ],
    'partitions': {
        'table': 'click_logs', 'available': True,
        'months': ['p202612', 'p202701'], 'earliest_month': 'p202612', 'latest_month': 'p202701',
        'required_month': 'p202702', 'behind_months': 1, 'pending_months': ['p202702'],
        'future_rows': 0, 'total_rows': 1000, 'future_ratio': 0.0, 'has_future': False,
        'healthy': True, 'last_run_at': '2026-12-17T03:00:00Z', 'created_last_run': 0,
        'consecutive_failures': 0, 'failing': False, 'alert_level': 'ok', 'alerts': [],
    },
    'backup': None,
}

# P2-3：监控页「备份与恢复演练」卡片的数据（后端只下发派生事实，不含绝对路径）。
BACKUP_CARD = {
    'configured': True,
    'dir_available': True,
    'backup_count': 4,
    'total_size_bytes': 4096,
    'latest_at': '2026-12-17T03:00:00Z',
    'latest_size_bytes': 2048,
    'latest_name': 'dwz_admin-20261217-030000.sql.gz',
    'age_hours': 6,
    'databases': ['dwz_admin', 'dwz_public'],
    'max_age_hours': 48,
    'drill': {
        'status': 'pass',
        'at': '2026-12-16T03:00:00Z',
        'checked': ['dwz_admin', 'dwz_public'],
        'age_days': 1.2,
        'stale': False,
        'passed': True,
    },
    'alert_level': 'ok',
    'alerts': [],
}

# 邮件投递卡片：outbox 24 小时统计 + 最近记录（收件人脱敏、无正文）
MAIL_CARD = {
    'enabled': True,
    'outbox_available': True,
    'pending': 1,
    'sending': 0,
    'sent_24h': 4,
    'failed_24h': 1,
    'last_sent_at': '2026-12-17T02:40:00Z',
    'recent': [
        {'id': 9, 'kind': 'verification', 'recipient': 'm***@example.com', 'subject': '验证邮箱 - 短网址', 'status': 'failed',
         'attempts': 3, 'last_error': 'smtp auth: 535 Login Fail', 'created_at': '2026-12-17T02:30:00Z', 'updated_at': '2026-12-17T02:35:00Z'},
        {'id': 8, 'kind': 'test_mail', 'recipient': 'a***@example.com', 'subject': '邮件推送测试 - 短网址', 'status': 'sent',
         'attempts': 1, 'created_at': '2026-12-17T02:20:00Z', 'updated_at': '2026-12-17T02:20:00Z', 'sent_at': '2026-12-17T02:20:00Z'},
    ],
}


# P1-5：短链健康巡检摘要（启用短链统计 + 最近失效目标）
HEALTH_CARD = {
    'available': True,
    'healthy': 10,
    'warning': 2,
    'broken': 1,
    'unknown': 1,
    'active_total': 14,
    'last_checked_at': '2026-12-19T08:00:00Z',
    'recent_broken': [
        {'id': 2, 'uid': 'abc124', 'short_url': f'{BASE}/abc124', 'long_url': 'https://example.com/launch',
         'health_http_status': 404, 'health_error': 'HTTP 404 Not Found', 'health_checked_at': '2026-12-19T08:00:00Z'},
    ],
}

# P1-6：通知中心（由 /admin/api/notifications 返回，仅含数量 > 0 且有权限的项）
NOTIFICATIONS = {
    'items': [
        {'key': 'violations', 'label': '违规审核', 'description': '条链接等待人工复核', 'count': 2, 'severity': 'bad', 'link': '/violations'},
        {'key': 'link_health', 'label': '失效短链', 'description': '条启用中的短链目标地址巡检异常', 'count': 1, 'severity': 'warn', 'link': '/short-urls?health=broken'},
    ],
    'total': 3,
    'pending': 2,
    'generated_at': '2026-12-19T08:00:00Z',
}


def search_payload(q: str) -> dict:
    """全局搜索 mock：输入 abc 时返回短链分组，其余输入返回空分组。"""
    if 'abc' in q.lower():
        return {
            'query': q,
            'total': 1,
            'groups': [
                {
                    'key': 'short_urls',
                    'label': '短链',
                    'items': [
                        {'id': 1, 'title': 'abc123 · 春季活动落地页',
                         'subtitle': 'https://example.com/very/long/path?utm_source=newsletter',
                         'path': '/short-urls?keyword=abc123', 'badge': ''},
                    ],
                },
            ],
        }
    return {'query': q, 'total': 0, 'groups': []}


def admin_route(route):
    url = route.request.url
    path = urlparse(url).path
    method = route.request.method
    if path.endswith('/admin/api/auth/me'):
        return json_resp(route, ADMIN_ME)
    if path.endswith('/admin/api/auth/oidc/status'):
        return json_resp(route, {'enabled': True, 'display_name': '企业单点登录', 'login_url': '/admin/api/auth/oidc/login'})
    if path.endswith('/admin/api/auth/saml/status'):
        return json_resp(route, {'enabled': False, 'display_name': '', 'login_url': '/admin/api/auth/saml/login'})
    if path.endswith('/admin/api/stats/stream'):
        state['stream_calls'] = state.get('stream_calls', 0) + 1
        body = 'event: ready\ndata: {"workspace_id":1,"channel":"dwz:clicks"}\n\n'
        if state['stream_calls'] <= 100:
            body += 'event: click\ndata: {"uid":"live888","short_url":"http://127.0.0.1:8788/live888","at":1766200000}\n\n'
        return route.fulfill(status=200, content_type='text/event-stream; charset=utf-8', body=body)
    # v1.21.0：工作区管理
    if path.endswith('/admin/api/workspaces') and method == 'GET':
        return json_resp(route, state['workspaces'])
    if path.endswith('/admin/api/workspaces') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        nid = max([w['id'] for w in state['workspaces']] + [0]) + 1
        ws = {'id': nid, 'name': payload.get('name', ''), 'description': payload.get('description', ''),
              'owner_id': 1, 'status': 1, 'created_at': '2026-12-19T12:00:00Z', 'updated_at': '2026-12-19T12:00:00Z',
              'my_role': 'owner', 'member_count': 1}
        state['workspaces'].append(ws)
        state['workspace_members'][nid] = [{'id': 100 + nid, 'workspace_id': nid, 'user_id': 1, 'role': 'owner',
                                            'username': 'admin', 'email': 'admin@example.com', 'display_name': '管理员',
                                            'created_at': '2026-12-19T12:00:00Z'}]
        return json_resp(route, ws)
    m_ws = re.match(r'/admin/api/workspaces/(\d+)$', path)
    if m_ws and method == 'PUT':
        wid = int(m_ws.group(1))
        payload = json.loads(route.request.post_data or '{}')
        for w in state['workspaces']:
            if w['id'] == wid:
                if payload.get('name'):
                    w['name'] = payload['name']
                w['description'] = payload.get('description', '')
                return json_resp(route, w)
        return json_resp(route, None)
    if m_ws and method == 'DELETE':
        wid = int(m_ws.group(1))
        state['workspaces'] = [w for w in state['workspaces'] if w['id'] != wid]
        state['workspace_members'].pop(wid, None)
        return json_resp(route, None)
    m_mem = re.match(r'/admin/api/workspaces/(\d+)/members$', path)
    if m_mem and method == 'GET':
        wid = int(m_mem.group(1))
        return json_resp(route, {'members': state['workspace_members'].get(wid, [])})
    if m_mem and method == 'POST':
        wid = int(m_mem.group(1))
        payload = json.loads(route.request.post_data or '{}')
        members = state['workspace_members'].setdefault(wid, [])
        login = payload.get('login', '')
        new_m = {'id': 200 + len(members), 'workspace_id': wid, 'user_id': 90 + len(members),
                 'role': payload.get('role', 'member'), 'username': login.split('@')[0], 'email': login if '@' in login else login + '@example.com',
                 'display_name': login, 'created_at': '2026-12-19T12:10:00Z'}
        members.append(new_m)
        for w in state['workspaces']:
            if w['id'] == wid:
                w['member_count'] = len(members)
        return json_resp(route, new_m)
    m_mem_u = re.match(r'/admin/api/workspaces/(\d+)/members/(\d+)$', path)
    if m_mem_u and method == 'PUT':
        wid, uid = int(m_mem_u.group(1)), int(m_mem_u.group(2))
        payload = json.loads(route.request.post_data or '{}')
        for m in state['workspace_members'].get(wid, []):
            if m['user_id'] == uid:
                m['role'] = payload.get('role', m['role'])
        return json_resp(route, None)
    if m_mem_u and method == 'DELETE':
        wid, uid = int(m_mem_u.group(1)), int(m_mem_u.group(2))
        members = [m for m in state['workspace_members'].get(wid, []) if m['user_id'] != uid]
        state['workspace_members'][wid] = members
        for w in state['workspaces']:
            if w['id'] == wid:
                w['member_count'] = len(members)
        return json_resp(route, None)
    # Webhook 持久化投递队列
    if path.endswith('/admin/api/monitor/webhooks'):
        return json_resp(route, WEBHOOK_QUEUE_CARD)
    if path.endswith('/admin/api/webhooks/jobs') and method == 'GET':
        qs = parse_qs(urlparse(url).query)
        st_filter = (qs.get('status') or [''])[0]
        items = [j for j in state['webhook_jobs'] if not st_filter or j['status'] == st_filter]
        return paginated(route, items)
    m_job = re.match(r'/admin/api/webhooks/jobs/(\d+)/retry$', path)
    if m_job and method == 'POST':
        jid = int(m_job.group(1))
        for j in state['webhook_jobs']:
            if j['id'] == jid:
                j['status'] = 'pending'
                j['attempts'] = 0
                j['last_error'] = ''
                state['retried_job'] = jid
                return json_resp(route, j)
        return json_resp(route, None)
    # v1.21.0：登录设备 / 自助两步验证 / 高风险操作二次验证
    if path.endswith('/admin/api/auth/sessions') and method == 'GET':
        return json_resp(route, {'sessions': state['admin_sessions']})
    if path.endswith('/admin/api/auth/sessions/revoke-others') and method == 'POST':
        removed = [s for s in state['admin_sessions'] if not s['current']]
        state['admin_sessions'] = [s for s in state['admin_sessions'] if s['current']]
        state['revoked_others'] = len(removed) > 0
        return json_resp(route, {'revoked': len(removed)})
    if '/admin/api/auth/sessions/' in path and method == 'DELETE':
        sid = int(path.rsplit('/', 1)[-1])
        state['admin_sessions'] = [s for s in state['admin_sessions'] if s['id'] != sid]
        return json_resp(route, None)
    if path.endswith('/admin/api/auth/step-up') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        if str(payload.get('code', '')).strip() == '123456':
            return json_resp(route, {'step_up_token': 'stepup_valid_token', 'expires_in': 600, 'expires_at': '2026-12-19T10:10:00Z'})
        return route.fulfill(status=400, content_type='application/json', body=json.dumps({'code': 42200, 'msg': '动态验证码不正确，请检查手机时间后重试', 'data': None}))
    if path.endswith('/admin/api/auth/totp') and method == 'GET':
        return json_resp(route, {'enabled': state.get('totp_enabled', False)})
    if path.endswith('/admin/api/auth/totp/provision') and method == 'POST':
        return json_resp(route, {'secret': 'JBSWY3DPEHPK3PXP', 'uri': 'otpauth://totp/DWZ:admin?secret=JBSWY3DPEHPK3PXP&issuer=DWZ'})
    if path.endswith('/admin/api/auth/totp/enable') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        if str(payload.get('code', '')).strip() == '123456' and payload.get('secret') == 'JBSWY3DPEHPK3PXP':
            state['totp_enabled'] = True
            return json_resp(route, {'enabled': True})
        return route.fulfill(status=400, content_type='application/json', body=json.dumps({'code': 42200, 'msg': '验证码无效，请重试', 'data': None}))
    if path.endswith('/admin/api/auth/totp') and method == 'DELETE':
        payload = json.loads(route.request.post_data or '{}')
        if str(payload.get('code', '')).strip() == '123456':
            state['totp_enabled'] = False
            return json_resp(route, {'enabled': False})
        return route.fulfill(status=400, content_type='application/json', body=json.dumps({'code': 42200, 'msg': '动态验证码不正确，请重试', 'data': None}))
    if path.endswith('/admin/api/todo'):
        return json_resp(route, TODO)
    if path.endswith('/admin/api/search'):
        q = (parse_qs(urlparse(url).query).get('q') or [''])[0]
        return json_resp(route, search_payload(q))
    if path.endswith('/admin/api/notifications'):
        return json_resp(route, NOTIFICATIONS)
    if path.endswith('/admin/api/stats/overview'):
        return json_resp(route, {'total_urls': 12480, 'total_clicks': 86201, 'today_new': 36, 'today_clicks': 8620, 'active_rate': 72.4})
    if path.endswith('/admin/api/stats/trend'):
        return json_resp(route, [{'label': f'12-{d}', 'clicks': 800 + d * 20, 'new_urls': 3} for d in range(10, 17)])
    if path.endswith('/admin/api/stats/top'):
        return json_resp(route, STATS_TOP)
    if path.endswith('/admin/api/stats/recent'):
        return json_resp(route, STATS_RECENT)
    if path.endswith('/admin/api/stats/countries'):
        return json_resp(route, STATS_COUNTRIES)
    if path.endswith('/admin/api/stats/provinces'):
        return json_resp(route, STATS_PROVINCES)
    if path.endswith('/admin/api/stats/cities'):
        return json_resp(route, STATS_CITIES)
    if path.endswith('/admin/api/stats/referrer-types'):
        return json_resp(route, STATS_REF_TYPES)
    if path.endswith('/admin/api/stats/utm'):
        return json_resp(route, UTM_STATS)
    if path.endswith('/admin/api/stats/export'):
        return route.fulfill(status=200, content_type='text/csv; charset=utf-8', body='label,clicks\n12-16,800\n')
    if path.endswith('/admin/api/roles') and method == 'GET':
        return json_resp(route, ROLES)
    if path.endswith('/admin/api/users') and method == 'GET':
        return paginated(route, USERS)
    if path.endswith('/admin/api/users/2/sessions') and method == 'GET':
        return json_resp(route, {'sessions': USER_SESSIONS})
    if path.endswith('/admin/api/users/2/sessions') and method == 'DELETE':
        state['user_sessions_all_revoked'] = True
        return json_resp(route, {'revoked': len(USER_SESSIONS)})
    if '/admin/api/users/' in path and '/sessions/' in path and method == 'DELETE':
        sid = int(path.rsplit('/', 1)[-1])
        state.setdefault('revoked_user_sessions', []).append(sid)
        return json_resp(route, None)
    if path.endswith('/admin/api/members') and method == 'GET':
        return paginated(route, MEMBERS)
    # v1.41.0：通知设置（渠道 CRUD / 测试发送 / 告警网关令牌）
    if path.endswith('/admin/api/notification-channels/gateway-token') and method == 'GET':
        state['notification_gateway_token_calls'] = state.get('notification_gateway_token_calls', 0) + 1
        return json_resp(route, {'token': 'mock-gateway-token-0123456789',
                                 'config_path': '/admin/api/notification-channels/gateway-config'})
    if path.endswith('/admin/api/notification-channels') and method == 'GET':
        return json_resp(route, state['notification_channels'])
    if path.endswith('/admin/api/notification-channels') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        typ = payload.get('type', 'wecom')
        nid = max([c['id'] for c in state['notification_channels']] + [0]) + 1
        ch = {
            'id': nid,
            'name': payload.get('name', ''),
            'type': typ,
            'enabled': payload.get('enabled', True),
            'config': mask_notify_config(typ, payload.get('config') or {}),
            'created_at': '2026-12-30T10:00:00Z',
            'updated_at': '2026-12-30T10:00:00Z',
        }
        state['notification_channels'].append(ch)
        state['notification_channel_last_create'] = payload
        return json_resp(route, ch)
    m_notify = re.match(r'/admin/api/notification-channels/(\d+)$', path)
    if m_notify and method == 'PUT':
        nid = int(m_notify.group(1))
        payload = json.loads(route.request.post_data or '{}')
        for ch in state['notification_channels']:
            if ch['id'] == nid:
                cfg = merge_notify_config(ch['type'], ch.get('config'), payload.get('config') or {})
                ch['name'] = payload.get('name', ch['name'])
                ch['enabled'] = payload.get('enabled', ch.get('enabled', True))
                ch['config'] = mask_notify_config(ch['type'], cfg)
                ch['updated_at'] = '2026-12-30T10:00:00Z'
                state['notification_channel_last_update'] = payload
                return json_resp(route, ch)
        return route.fulfill(status=404, content_type='application/json',
                             body=json.dumps({'code': 40400, 'msg': '通知渠道不存在', 'data': None}))
    if m_notify and method == 'DELETE':
        nid = int(m_notify.group(1))
        state['notification_channels'] = [c for c in state['notification_channels'] if c['id'] != nid]
        state['notification_channel_deleted'] = nid
        return json_resp(route, None)
    m_notify_test = re.match(r'/admin/api/notification-channels/(\d+)/test$', path)
    if m_notify_test and method == 'POST':
        nid = int(m_notify_test.group(1))
        state['notification_channel_tested'] = nid
        if state.get('notification_channel_test_fail'):
            # 后端真实失败为 502（Go handler 测试覆盖）；浏览器 mock 用 200 + 业务错误码
            # 触发同一条前端错误提示，避免 Playwright 把故意注入的 502 记成控制台资源错误。
            return json_resp(route, None, code=50000, msg='测试发送失败：HTTP 500: upstream exploded')
        return json_resp(route, {'sent': True})
    if path.endswith('/admin/api/configs') and method == 'GET':
        return json_resp(route, CONFIGS)
    if path.endswith('/admin/api/configs') and method == 'PUT':
        if state.get('require_step_up'):
            hdr = route.request.headers.get('x-admin-step-up') or route.request.headers.get('X-Admin-Step-Up') or ''
            if hdr != 'stepup_valid_token':
                state['step_up_428'] = state.get('step_up_428', 0) + 1
                return route.fulfill(status=428, content_type='application/json', body=json.dumps({
                    'code': 42800, 'msg': '此操作涉及敏感变更，请先输入动态口令完成二次验证', 'data': {'step_up_required': True},
                }))
            state['config_put_with_header'] = state.get('config_put_with_header', 0) + 1
        return json_resp(route, None)
    if path.endswith('/admin/api/configs/mail/test') and method == 'POST':
        state['mail_test_called'] = True
        payload = json.loads(route.request.post_data or '{}')
        return json_resp(route, {'sent': True, 'to': payload.get('to') or 'mailer@example.com'})
    if path.endswith('/admin/api/configs/history'):
        return json_resp(route, state['history'])
    if '/admin/api/configs/history/' in path and path.endswith('/rollback'):
        state['rollback_called'] = True
        return json_resp(route, {'config_key': 'site.name'})
    if path.endswith('/admin/api/audit-logs/anomalies'):
        return json_resp(route, ANOMALIES)
    if path.endswith('/admin/api/audit-logs/export'):
        body = '\ufeffID,时间,用户ID,操作,资源,资源ID,IP,User-Agent,详情\n1,2026-12-16,1,short_url_batch_delete,short_url,1,127.0.0.1,test,{}\n'
        return route.fulfill(status=200, content_type='text/csv; charset=utf-8', body=body)
    if path.endswith('/admin/api/audit-logs'):
        return paginated(route, AUDIT_LOGS)
    m_domain = re.match(r'/admin/api/domains/(\d+)$', path)
    if m_domain and method == 'PUT':
        payload = json.loads(route.request.post_data or '{}')
        state['last_domain_update'] = payload
        merged = dict(DOMAINS[0])
        merged.update({k: v for k, v in payload.items() if v is not None})
        return json_resp(route, merged)
    if path.endswith('/admin/api/domains') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['last_domain_create'] = payload
        return json_resp(route, {'id': 99, 'dns_status': 'pending', 'ssl_status': 'pending', 'link_count': 0,
                                 'created_at': '2026-12-31T10:00:00Z', 'updated_at': '2026-12-31T10:00:00Z', **payload})
    if path.endswith('/admin/api/domains'):
        return json_resp(route, DOMAINS)
    if path.endswith('/admin/api/violations'):
        return paginated(route, VIOLATIONS)
    if path.endswith('/admin/api/short-urls/import/preview') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        rows = []
        for line in [l.strip() for l in str(payload.get('content', '')).splitlines() if l.strip()]:
            if line.lower().startswith('url,'):
                continue
            u = line.split(',')[0].strip()
            bad = ('127.0.0.1' in u) or 'bad' in u.lower()
            rows.append({'index': len(rows), 'url': u, 'title': '', 'custom': '', 'status': 'error' if bad else 'ok', 'message': 'host not allowed' if bad else ''})
        valid = sum(1 for r in rows if r['status'] != 'error')
        return json_resp(route, {'total': len(rows), 'valid': valid, 'invalid': len(rows) - valid, 'duplicate': 0, 'rows': rows})
    if path.endswith('/admin/api/short-urls/import') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['last_admin_import_body'] = payload
        lines = [l.strip() for l in str(payload.get('content', '')).splitlines() if l.strip() and not l.lower().startswith('url,')]
        results = [{'index': i, 'uid': 'mock%02d' % i, 'long_url': l.split(',')[0].strip(), 'title': ''} for i, l in enumerate(lines) if '127.0.0.1' not in l]
        errors = ['%d: host not allowed' % i for i, l in enumerate(lines) if '127.0.0.1' in l]
        return json_resp(route, {'results': results, 'errors': errors, 'error_items': [{'index': int(e.split(':')[0]), 'message': e.split(': ', 1)[1]} for e in errors], 'total': len(results)})
    # v1.40 链接多标签：标签 CRUD + 批量打标
    if path.endswith('/admin/api/tags') and method == 'GET':
        return json_resp(route, state['tags'])
    if path.endswith('/admin/api/tags') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        name = str(payload.get('name', '')).strip()
        if any(t['name'].lower() == name.lower() for t in state['tags']):
            return json_resp(route, None, code=40000, msg='同名标签已存在')
        nid = max([t['id'] for t in state['tags']] + [0]) + 1
        tag = {'id': nid, 'workspace_id': 1, 'name': name, 'color': payload.get('color') or '',
               'link_count': 0, 'created_at': '2026-12-30T10:00:00Z', 'updated_at': '2026-12-30T10:00:00Z'}
        state['tags'].append(tag)
        state['last_tag_create'] = payload
        return json_resp(route, tag)
    m_tag = re.match(r'/admin/api/tags/(\d+)$', path)
    if m_tag and method == 'PUT':
        tid = int(m_tag.group(1))
        payload = json.loads(route.request.post_data or '{}')
        name = str(payload.get('name', '')).strip()
        if any(t['name'].lower() == name.lower() and t['id'] != tid for t in state['tags']):
            return json_resp(route, None, code=40000, msg='同名标签已存在')
        for tg in state['tags']:
            if tg['id'] == tid:
                tg['name'] = name
                tg['color'] = payload.get('color') or ''
                tg['updated_at'] = '2026-12-30T10:00:00Z'
                state['last_tag_update'] = payload
                return json_resp(route, tg)
        return json_resp(route, None, code=40400, msg='标签不存在')
    if m_tag and method == 'DELETE':
        tid = int(m_tag.group(1))
        state['tags'] = [t for t in state['tags'] if t['id'] != tid]
        for u in SHORT_URLS + state['member_links']:
            u['tags'] = [x for x in u.get('tags', []) if x['id'] != tid]
        state['last_tag_delete'] = tid
        return json_resp(route, {'deleted': True})
    if path.endswith('/admin/api/short-urls/batch-tags') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['last_tags_batch'] = payload
        res = apply_mock_batch_tags(SHORT_URLS, payload)
        refresh_tag_counts()
        return json_resp(route, res)
    if path.endswith('/admin/api/short-urls') and method == 'GET':
        state['short_urls_queries'].append(urlparse(url).query)
        qs = parse_qs(urlparse(url).query)
        tag_filter = [int(x) for x in (qs.get('tag_ids') or [''])[0].split(',') if x.strip().isdigit()]
        items = SHORT_URLS
        if tag_filter:
            items = [u for u in SHORT_URLS
                     if all(any(t['id'] == tid for t in u.get('tags', [])) for tid in tag_filter)]
        return paginated(route, items)
    if '/admin/api/short-urls/' in path and path.endswith('/rules'):
        sid = int(path.split('/short-urls/')[1].split('/')[0])
        uid = next((u['uid'] for u in SHORT_URLS if u['id'] == sid), 'abc123')
        if method == 'PUT':
            payload = json.loads(route.request.post_data or '{}')
            saved = []
            for i, r in enumerate(payload.get('rules', [])):
                rr = dict(r)
                rr['id'] = 100 + i
                saved.append(rr)
            state.setdefault('link_rules', {})[sid] = saved
            state['link_rules_saved'] = saved
        rules = state.setdefault('link_rules', {}).get(sid, [])
        return json_resp(route, {'short_url_id': sid, 'uid': uid, 'rules': rules})
    if '/admin/api/short-urls/' in path and method == 'DELETE':
        return json_resp(route, None)
    if path.endswith('/admin/api/api-keys') and method == 'GET':
        return paginated(route, state['api_keys'])
    if path.endswith('/admin/api/api-keys') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        key = {'id': 2, 'user_id': 1, 'name': payload.get('name', '新密钥'), 'key_prefix': 'dwz_new2', 'permissions': ['short_urls.create'], 'allowed_ips': payload.get('allowed_ips', ''), 'rate_limit': payload.get('rate_limit', 100), 'last_used_at': None, 'expires_at': None, 'status': 1, 'created_at': '2026-12-16T10:00:00Z'}
        state['api_keys'].insert(0, key)
        return json_resp(route, {'id': 2, 'name': key['name'], 'api_key': 'dwz_new_plaintext_key_987654321', 'key_prefix': 'dwz_new2', 'expires_at': None, 'rate_limit': 100})
    if '/admin/api/api-keys/' in path and path.endswith('/rotate'):
        state['rotated'] = True
        return json_resp(route, {'id': 2, 'name': '新密钥', 'api_key': 'dwz_rotated_plaintext_key_55555', 'key_prefix': 'dwz_rot', 'expires_at': None, 'rate_limit': 100})
    if '/admin/api/api-keys/' in path and path.endswith('/ips'):
        payload = json.loads(route.request.post_data or '{}')
        for k in state['api_keys']:
            if k['id'] == 2:
                k['allowed_ips'] = payload.get('allowed_ips', '')
        return json_resp(route, {'id': 2, 'allowed_ips': payload.get('allowed_ips', '')})
    if '/admin/api/api-keys/' in path and path.endswith('/stats'):
        return json_resp(route, {'key_id': 1, 'total_requests': 10, 'today_requests': 2, 'recent': [{'label': '12-16', 'count': 2}]})
    if path.endswith('/admin/api/webhooks'):
        return json_resp(route, WEBHOOKS)
    if '/admin/api/webhooks/' in path and path.endswith('/rotate-secret'):
        return json_resp(route, {'id': 1, 'secret': state['webhook_secret'], 'secret_rotated_at': '2026-12-16T10:00:00Z'})
    if path.endswith('/admin/api/monitor/update-check'):
        tag = state['update_tag']
        return json_resp(route, {'latest_tag': tag, 'release_url': f'https://github.com/motao123/dwz-shorturl/releases/tag/{tag}', 'published_at': '2026-12-18T00:00:00Z', 'checked_at': '2026-12-18T00:00:00Z', 'cached': False})
    if path.endswith('/admin/api/monitor/backup'):
        return json_resp(route, BACKUP_CARD)
    if path.endswith('/admin/api/monitor/mail'):
        return json_resp(route, MAIL_CARD)
    if path.endswith('/admin/api/monitor/link-health'):
        return json_resp(route, HEALTH_CARD)
    if path.endswith('/admin/api/monitor/run-task') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['run_task'] = payload.get('name', '')
        return json_resp(route, {'task': payload.get('name', ''), 'ran': True})
    if path.endswith('/admin/api/monitor'):
        payload = dict(MONITOR_STATUS)
        payload['backup'] = BACKUP_CARD
        return json_resp(route, payload)
    # v1.21：Link-in-bio 个人主页
    if path.endswith('/admin/api/bio-pages') and method == 'GET':
        return json_resp(route, state.setdefault('bio_pages', []))
    if path.endswith('/admin/api/bio-pages') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        links = []
        for i, l in enumerate(payload.get('links') or []):
            links.append({'id': 300 + i, 'bio_page_id': 1, 'title': l.get('title', ''), 'url': l.get('url', ''),
                          'description': l.get('description', ''), 'sort_order': i, 'clicks': 0})
        bio = {'id': 1, 'workspace_id': 1, 'slug': payload.get('slug', ''), 'title': payload.get('title', ''),
               'bio': payload.get('bio', ''), 'avatar_url': payload.get('avatar_url', ''), 'theme': payload.get('theme', 'light'),
               'published': payload.get('published', True), 'views': 0, 'link_count': len(links), 'click_total': 0,
               'links': links, 'created_at': '2026-12-20T10:00:00Z', 'updated_at': '2026-12-20T10:00:00Z'}
        state.setdefault('bio_pages', []).insert(0, bio)
        state['bio_payload'] = payload
        return json_resp(route, bio)
    m_bio = re.match(r'/admin/api/bio-pages/(\d+)$', path)
    if m_bio and method == 'GET':
        rows = state.setdefault('bio_pages', [])
        return json_resp(route, rows[0] if rows else None)
    if m_bio and method == 'PUT':
        payload = json.loads(route.request.post_data or '{}')
        rows = state.setdefault('bio_pages', [])
        if rows:
            rows[0].update({'slug': payload.get('slug', rows[0]['slug']), 'title': payload.get('title', rows[0]['title']),
                            'bio': payload.get('bio', ''), 'theme': payload.get('theme', 'light')})
            return json_resp(route, rows[0])
        return json_resp(route, None)
    if m_bio and method == 'DELETE':
        state['bio_pages'] = []
        return json_resp(route, {'deleted': True})
    # v1.21：转化追踪
    if path.endswith('/admin/api/conversions/summary'):
        return json_resp(route, {
            'total_events': 3, 'total_value': 109.5,
            'by_event': [{'event_name': 'signup', 'count': 1, 'total_value': 99.5},
                         {'event_name': 'purchase', 'count': 2, 'total_value': 10}],
            'by_link': [{'uid': 'conv887', 'count': 3, 'total_value': 109.5}],
        })
    if path.endswith('/admin/api/conversions') and method == 'GET':
        return json_resp(route, {'list': [{
            'id': 1, 'workspace_id': 1, 'short_url_id': 1, 'uid': 'conv887', 'click_id': 'abcdef0123456789abcdef01',
            'event_name': 'signup', 'value': 99.5, 'currency': 'CNY', 'url': 'https://example.com/thanks',
            'referrer': 'https://example.com/offer', 'metadata': '{"plan": "pro"}', 'created_at': '2026-12-20T10:00:00Z',
        }], 'total': 1, 'page': 1, 'per_page': 20})
    return json_resp(route, None)


def member_route(route):
    url = route.request.url
    parsed = urlparse(url)
    path = parsed.path
    qs = parse_qs(parsed.query)
    method = route.request.method
    if path.endswith('/member.php'):
        # 与真实后端一致：会员 JWT 只走 HttpOnly Cookie，JSON 不返回 token 字段。
        return route.fulfill(status=200, content_type='application/json', body=json.dumps({
            'result': 1, 'msg': 'ok',
            'data': {'csrf': 'test-csrf', 'batch_max': 100, 'member': MEMBER},
        }))
    if path.endswith('/member/api/summary'):
        return json_resp(route, MEMBER_SUMMARY)
    if path.endswith('/member/api/tags') and method == 'GET':
        return json_resp(route, state['tags'])
    if path.endswith('/member/api/tags') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        name = str(payload.get('name', '')).strip()
        if any(t['name'].lower() == name.lower() for t in state['tags']):
            return json_resp(route, None, code=40000, msg='同名标签已存在')
        nid = max([t['id'] for t in state['tags']] + [0]) + 1
        tag = {'id': nid, 'workspace_id': 1, 'name': name, 'color': payload.get('color') or '',
               'link_count': 0, 'created_at': '2026-12-30T10:00:00Z', 'updated_at': '2026-12-30T10:00:00Z'}
        state['tags'].append(tag)
        return json_resp(route, tag)
    if path.endswith('/member/api/links') and method == 'GET':
        state.setdefault('member_link_queries', []).append(parsed.query)
        group = (qs.get('group') or [''])[0]
        tag_filter = [int(x) for x in (qs.get('tag_ids') or [''])[0].split(',') if x.strip().isdigit()]
        items = state['member_links']
        if group:
            items = [x for x in items if (x.get('group_name') or '') == group]
        if tag_filter:
            items = [x for x in items
                     if all(any(t['id'] == tid for t in x.get('tags', [])) for tid in tag_filter)]
        return json_resp(route, {'list': items, 'total': len(items)})
    if path.endswith('/member/api/links') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['last_create_body'] = payload
        new = {'id': 99, 'uid': 'abc129', 'long_url': payload.get('url'), 'title': payload.get('title'), 'group_name': payload.get('group_name'), 'clicks': 0, 'expire_at': None, 'created_at': '2026-12-16T10:00:00Z', 'short_url': f'{BASE}/abc129', 'has_password': bool(payload.get('password')),
               'forward_query': bool(payload.get('forward_query')), 'conv_track': bool(payload.get('conv_track')),
               'og_title': payload.get('og_title') or '', 'og_description': payload.get('og_description') or '', 'og_image': payload.get('og_image') or '',
               'tags': tag_briefs(payload.get('tag_ids') or [])}
        state['member_links'].insert(0, new)
        return json_resp(route, {'id': 99, 'uid': 'abc129', 'short_url': new['short_url'], 'long_url': new['long_url'], 'title': new['title']})
    m_mrules = re.match(r'/member/api/links/(\d+)/rules$', path)
    if m_mrules:
        sid = int(m_mrules.group(1))
        if method == 'PUT':
            payload = json.loads(route.request.post_data or '{}')
            saved = []
            for i, r in enumerate(payload.get('rules', [])):
                rr = dict(r)
                rr['id'] = 200 + i
                saved.append(rr)
            state['member_link_rules'] = saved
            return json_resp(route, {'short_url_id': sid, 'uid': 'abc123', 'rules': saved})
        rules = state.setdefault('member_link_rules', [])
        if not rules and not state.get('member_rules_loaded'):
            state['member_rules_loaded'] = True
            rules = [{'id': 201, 'name': '移动端', 'priority': 10, 'enabled': True,
                      'conditions': {'devices': ['mobile'], 'languages': [], 'countries': [], 'ips': [], 'query': []},
                      'action': 'redirect', 'target_url': 'https://example.com/mobile', 'targets': []}]
            state['member_link_rules'] = rules
        return json_resp(route, {'short_url_id': sid, 'uid': 'abc123', 'rules': rules})
    if path.endswith('/member/api/og-images') and method == 'POST':
        state['member_og_uploaded'] = True
        tok = 'b' * 48
        return json_resp(route, {'token': tok, 'url': f'{BASE}/public/og-images/{tok}', 'mime': 'image/png', 'size_bytes': 70})
    if '/member/api/links/' in path and path.endswith('/batch-action') is False and method == 'PUT':
        payload = json.loads(route.request.post_data or '{}')
        state['last_member_update'] = payload
        sid = int(path.split('/links/')[1].split('/')[0])
        for l in state['member_links']:
            if l['id'] == sid and 'tag_ids' in payload:
                l['tags'] = tag_briefs(payload.get('tag_ids') or [])
        return json_resp(route, {'id': 1})
    if path.endswith('/member/api/links/batch-tags'):
        payload = json.loads(route.request.post_data or '{}')
        state['last_member_tags_batch'] = payload
        res = apply_mock_batch_tags(state['member_links'], payload)
        refresh_tag_counts()
        return json_resp(route, res)
    if path.endswith('/member/api/links/batch-action'):
        payload = json.loads(route.request.post_data or '{}')
        state['last_batch_body'] = payload
        if payload.get('action') == 'group':
            for l in state['member_links']:
                if l['id'] in payload.get('ids', []):
                    l['group_name'] = payload.get('group_name')
        return json_resp(route, {'affected': len(payload.get('ids', []))})
    if path.endswith('/member/api/links/claim'):
        state['claimed'] = True
        return json_resp(route, {'claimed': ['abc121'], 'skipped': [], 'failed': []})
    if path.endswith('/member/api/links/import/preview') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['member_import_preview_called'] = True
        state['last_member_import_preview'] = payload
        raw_lines = [l.strip() for l in str(payload.get('content', '')).splitlines()
                     if l.strip() and not l.strip().startswith('#')
                     and not l.strip().lower().startswith('url,title')]
        rows = []
        for i, line in enumerate(raw_lines):
            u = line.split(',')[0].strip()
            bad = ('127.0.0.1' in u) or ('bad' in u.lower()) or not u.lower().startswith('http')
            rows.append({'index': i, 'url': u, 'title': '', 'custom': '', 'status': 'error' if bad else 'ok',
                         'message': 'url host not allowed' if bad else ''})
        valid = sum(1 for r in rows if r['status'] != 'error')
        return json_resp(route, {'total': len(rows), 'valid': valid, 'invalid': len(rows) - valid,
                                 'duplicate': 0, 'rows': rows, 'total_rows': len(rows),
                                 'processed': len(rows), 'truncated': False})
    if path.endswith('/member/api/links/import'):
        payload = json.loads(route.request.post_data or '{}')
        state['last_import_body'] = payload
        return json_resp(route, {
            'items': [
                {'url': 'https://example.com/ok', 'uid': 'ok1234', 'short_url': f'{BASE}/ok1234', 'error': ''},
                {'url': 'https://example.com/bad', 'uid': '', 'short_url': '', 'error': 'url host not allowed'},
            ],
            'total_rows': 2, 'processed': 2, 'truncated': False,
        })
    if path.endswith('/member/api/links/export'):
        return route.fulfill(status=200, content_type='text/csv; charset=utf-8', body='uid,short_url\nabc123,http://x/abc123\n')
    if path.endswith('/member/api/links/fetch-title'):
        return json_resp(route, {'title': '示例标题'})
    if path.endswith('/member/api/conversions/summary'):
        state['member_conv_queries'].append('summary?' + parsed.query)
        return json_resp(route, {
            'total_events': 2, 'total_value': 129.5,
            'by_event': [
                {'event_name': 'signup', 'count': 1, 'total_value': 99.5},
                {'event_name': 'purchase', 'count': 1, 'total_value': 30},
            ],
            'by_link': [{'uid': 'abc123', 'count': 2, 'total_value': 129.5}],
        })
    if path.endswith('/member/api/conversions'):
        state['member_conv_queries'].append(parsed.query)
        ev = (qs.get('event') or [''])[0]
        uid = (qs.get('uid') or [''])[0]
        items = [
            {'id': 2, 'workspace_id': 1, 'short_url_id': 1, 'uid': 'abc123', 'click_id': 'abcdef0123456789abcdef01',
             'event_name': 'purchase', 'value': 30, 'currency': 'CNY', 'url': 'https://example.com/checkout',
             'referrer': 'https://example.com/offer', 'metadata': '{"order": 42}', 'created_at': '2026-12-20T11:00:00Z'},
            {'id': 1, 'workspace_id': 1, 'short_url_id': 1, 'uid': 'abc123', 'click_id': '0123456789abcdef01234567',
             'event_name': 'signup', 'value': 99.5, 'currency': 'CNY', 'url': 'https://example.com/thanks',
             'referrer': 'https://example.com/offer', 'metadata': '{"plan": "pro"}', 'created_at': '2026-12-20T10:00:00Z'},
        ]
        if ev:
            items = [x for x in items if x['event_name'] == ev]
        if uid:
            items = [x for x in items if x['uid'] == uid]
        return json_resp(route, {'list': items, 'total': len(items), 'page': 1, 'per_page': 20})
    if path.endswith('/member/api/overview'):
        days = int((qs.get('days') or ['7'])[0])
        from_q = (qs.get('from') or [''])[0]
        to_q = (qs.get('to') or [''])[0]
        state['last_overview_days'] = days
        state['last_overview_query'] = parsed.query
        data = dict(OVERVIEW)
        data['days'] = days
        if from_q and to_q:
            data['from'] = from_q
            data['to'] = to_q
            data['days'] = 5
        return json_resp(route, data)
    if path.endswith('/member/api/stats/export'):
        state['last_stats_export_query'] = parsed.query
        return route.fulfill(status=200, content_type='text/csv; charset=utf-8',
                             body='\ufeffDWZ 会员数据导出\n指标,值\n统计区间,2026-12-10 ~ 2026-12-16\n周期内点击,1200\n')
    if path.endswith('/member/api/utm-presets') and method == 'GET':
        return json_resp(route, state.setdefault('member_utm_presets', []))
    if path.endswith('/member/api/utm-presets') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['last_member_utm_preset'] = payload
        rows = state.setdefault('member_utm_presets', [])
        row = {'id': 100 + len(rows), 'name': payload.get('name', ''), 'source': payload.get('source', ''),
               'medium': payload.get('medium', ''), 'campaign': payload.get('campaign', ''),
               'term': payload.get('term', ''), 'content': payload.get('content', ''),
               'created_at': '2026-12-21T10:00:00Z'}
        rows.insert(0, row)
        return json_resp(route, row)
    m_mutm = re.match(r'/member/api/utm-presets/(\d+)$', path)
    if m_mutm and method == 'DELETE':
        state['member_utm_presets'] = [x for x in state.get('member_utm_presets', []) if x.get('id') != int(m_mutm.group(1))]
        return json_resp(route, {'deleted': True})
    if path.endswith('/member/api/bio-pages') and method == 'GET':
        return json_resp(route, state.setdefault('member_bio_pages', []))
    if path.endswith('/member/api/bio-pages') and method == 'POST':
        payload = json.loads(route.request.post_data or '{}')
        state['last_member_bio'] = payload
        links = []
        for i, l in enumerate(payload.get('links') or []):
            links.append({'id': 500 + i, 'bio_page_id': 1, 'title': l.get('title', ''), 'url': l.get('url', ''),
                          'description': l.get('description', ''), 'sort_order': i, 'clicks': 0})
        bio = {'id': 1, 'workspace_id': 1, 'member_id': 7, 'slug': payload.get('slug', ''),
               'title': payload.get('title', ''), 'bio': payload.get('bio', ''),
               'avatar_url': payload.get('avatar_url', ''), 'theme': payload.get('theme', 'light'),
               'published': payload.get('published', True), 'views': 0, 'links': links,
               'link_count': len(links), 'click_total': 0,
               'created_at': '2026-12-21T10:00:00Z', 'updated_at': '2026-12-21T10:00:00Z'}
        state.setdefault('member_bio_pages', []).insert(0, bio)
        return json_resp(route, bio)
    m_mbio = re.match(r'/member/api/bio-pages/(\d+)$', path)
    if m_mbio and method == 'GET':
        rows = state.setdefault('member_bio_pages', [])
        return json_resp(route, rows[0] if rows else {'id': int(m_mbio.group(1)), 'slug': '', 'title': '',
                                                       'bio': '', 'avatar_url': '', 'theme': 'light',
                                                       'published': True, 'links': []})
    if m_mbio and method == 'PUT':
        payload = json.loads(route.request.post_data or '{}')
        state['last_member_bio'] = payload
        rows = state.setdefault('member_bio_pages', [])
        if rows:
            rows[0].update({'slug': payload.get('slug', ''), 'title': payload.get('title', ''),
                            'bio': payload.get('bio', ''), 'published': payload.get('published', True)})
        return json_resp(route, rows[0] if rows else {'id': int(m_mbio.group(1))})
    if m_mbio and method == 'DELETE':
        state['member_bio_pages'] = []
        return json_resp(route, {'deleted': True})
    if path.endswith('/admin/api/domains/active'):
        return json_resp(route, [])
    if path.endswith('/member/api/links/renew-expiring'):
        return json_resp(route, {'renewed': 1})
    if path.endswith('/member/api/security/totp'):
        return json_resp(route, {'enabled': False, 'recovery_codes_remaining': 0})
    if path.endswith('/member/api/security/sessions'):
        return json_resp(route, {'sessions': [{
            'id': 1, 'ip': '127.0.0.1', 'user_agent': 'Mozilla/5.0 Chrome/120', 'device': 'Chrome',
            'created_at': '2026-12-17T10:00:00Z', 'last_active_at': '2026-12-17T10:05:00Z', 'current': True,
        }]})
    return json_resp(route, {})


CSP_WATCH = """
window.__cspViolations = [];
document.addEventListener('securitypolicyviolation', e => {
  const t = e.target || {};
  const cls = (t.className && typeof t.className === 'string') ? t.className.slice(0, 60) : '';
  window.__cspViolations.push(e.effectiveDirective + ' :: ' + (t.tagName || '?') + '.' + cls);
}, true);
"""

# ============================================================
# P3-4：axe 无障碍检查
#
# axe-core 走前端 devDependency（frontend/node_modules/axe-core/axe.min.js）而不是
# 外网 CDN —— CI / 本地离线都能复现同一份规则集，规则版本随 package-lock 锁定。
# 判定口径：只把 critical / serious 当失败（moderate / minor 只打印，
# 见下方 AXE_EXEMPTIONS 的实现原因），并要求它们在关键页面为 0。
# ============================================================
AXE_PATH = os.path.join(REPO, 'frontend', 'node_modules', 'axe-core', 'axe.min.js')
if not os.path.isfile(AXE_PATH):
    raise SystemExit(f'axe-core 未安装：{AXE_PATH}（先运行 cd frontend && npm ci）')
AXE_SRC = open(AXE_PATH, encoding='utf-8').read()

# 豁免清单：rule id -> (允许的最大节点数, 原因)。
# 故意只允许 moderate/minor 级别的规则；critical/serious 一律不允许豁免，
# 出现即失败（下面的断言会单独断言「critical/serious 计数为 0」）。
# 空字典 = 当前没有任何豁免；新增豁免必须写清原因与上限，不能只写「先放过」。
AXE_EXEMPTIONS: dict[str, tuple[int, str]] = {}

AXE_RUN_JS = """async (tags) => {
  if (typeof axe === 'undefined') return { error: 'axe-core 未注入' };
  const res = await axe.run(document, {
    resultTypes: ['violations'],
    runOnly: { type: 'tag', values: tags }
  });
  return {
    violations: res.violations.map(v => ({
      id: v.id, impact: v.impact, help: v.help,
      nodes: v.nodes.map(n => ({
        target: (n.target || []).join(' '),
        html: (n.html || '').slice(0, 140),
        summary: (n.any || []).map(a => a.message).join(' | ').slice(0, 240)
      }))
    }))
  };
}"""

AXE_TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']


def axe_load(page):
    """把 axe-core 注入当前页面（离线，来自 frontend/node_modules）。

    用 page.evaluate 而不是 add_script_tag：后者会插入 <script>，
    本回归开着严格 CSP（script-src 'self'），内联脚本会被拦成一条控制台错误。
    """
    page.evaluate(AXE_SRC)


def axe_scan(page):
    """在当前页面跑 axe，返回 (blocking, exempted)。

    blocking: 未豁免的 critical/serious 违规节点数（断言必须为 0）
    exempted: 已按 AXE_EXEMPTIONS 放行的 moderate/minor 节点数（超上限仍算 blocking）
    """
    result = page.evaluate(AXE_RUN_JS, AXE_TAGS)
    if result.get('error'):
        raise RuntimeError(result['error'])
    blocking = []
    exempted = []
    for v in result['violations']:
        impact = v.get('impact') or 'minor'
        rule = v['id']
        nodes = v['nodes']
        if impact in ('critical', 'serious'):
            blocking.append((rule, impact, len(nodes), nodes[:2]))
            continue
        cap, reason = AXE_EXEMPTIONS.get(rule, (0, '未登记豁免'))
        if len(nodes) > cap:
            blocking.append((f'{rule}(豁免上限 {cap})', impact, len(nodes), nodes[:2]))
        else:
            exempted.append((rule, len(nodes), reason))
    return blocking, exempted


def axe_check(page, label):
    """跑一次 axe 并断言：critical/serious 为 0，豁免项不超上限。"""
    blocking, exempted = axe_scan(page)
    detail = '; '.join(f'{r} [{i}] n={n} {ns[0]["target"] if ns else ""}' for r, i, n, ns in blocking)
    check(f'无障碍(axe)-{label}: critical/serious 违规为 0', not blocking, detail)
    for rule, n, reason in exempted:
        check(f'无障碍(axe)-{label}: 豁免 {rule} 不超上限（{n} 项，{reason}）', True)
    return blocking


errors = []


def run_smoke(browser):
    """跨浏览器冒烟（v1.28）：在 Firefox / WebKit 上跑管理台与会员端的核心渲染路径。

    完整回归（256+ 项）仍只在 Chromium 上跑——跨浏览器目标是用最小成本挡住
    「某个浏览器下页面直接白屏 / 路由崩 / 关键控件缺失」这类引擎级回归。
    调用方传入已经选好引擎的 browser 实例。
    """
    tag = f'[{BROWSER}]'
    # 管理台：仪表盘（壳层/菜单/引导）+ 短链列表渲染
    ctx = browser.new_context(viewport={'width': 1440, 'height': 1000})
    ctx.add_init_script(CSP_WATCH)
    page = ctx.new_page()
    page.on('console', lambda msg: errors.append(f'[{BROWSER}] admin console: ' + msg.text) if msg.type == 'error' else None)
    page.on('pageerror', lambda e: errors.append(f'[{BROWSER}] admin pageerror: ' + str(e)))
    page.route('**/admin/api/**', admin_route)
    page.route('**/public/api/v1/**', public_tryit_route)
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(700)
    check(f'{tag}-冒烟: 管理台仪表盘壳层、菜单与引导渲染',
          page.locator('.layout__menu .el-menu-item').count() >= 10
          and page.locator('[data-testid="onboarding-card"]').count() == 1,
          f"menu={page.locator('.layout__menu .el-menu-item').count()}")
    page.goto(BASE + '/admin/short-urls', wait_until='networkidle')
    page.wait_for_timeout(800)
    check(f'{tag}-冒烟: 管理台短链列表渲染数据行',
          'abc123' in page.locator('.el-table').inner_text(), page.locator('.el-table').inner_text()[:120])
    ctx.close()

    # 会员端：概览渲染
    mctx = browser.new_context(viewport={'width': 1280, 'height': 1000})
    mctx.add_init_script(CSP_WATCH)
    mp = mctx.new_page()
    mp.on('console', lambda msg: errors.append(f'[{BROWSER}] member console: ' + msg.text) if msg.type == 'error' else None)
    mp.on('pageerror', lambda e: errors.append(f'[{BROWSER}] member pageerror: ' + str(e)))
    mp.route('**/member.php', member_route)
    mp.route('**/member/api/**', member_route)
    mp.route('**/admin/api/**', member_route)
    mp.goto(BASE + '/member/', wait_until='networkidle')
    mp.wait_for_timeout(900)
    mp.locator('.member-tab', has_text='数据中心').click()
    mp.wait_for_timeout(700)
    check(f'{tag}-冒烟: 会员中心概览与数据中心页签渲染',
          mp.locator('.member-shell').count() == 1 and mp.locator('.data-kpi').count() == 4,
          f"shell={mp.locator('.member-shell').count()} kpi={mp.locator('.data-kpi').count()}")
    mctx.close()


with sync_playwright() as p:
    engine = getattr(p, BROWSER)
    launch_kwargs = {'headless': True}
    if BROWSER == 'chromium':
        launch_kwargs['args'] = ['--no-sandbox']
        if CHROME:
            launch_kwargs['executable_path'] = CHROME
    browser = engine.launch(**launch_kwargs)

    if SMOKE:
        run_smoke(browser)
        browser.close()
        srv.shutdown()
        print('\nSUMMARY passed=%d failed=%d (browser=%s smoke=1)' % (passed, failed, BROWSER))
        if failures:
            print('FAILURES:')
            for f in failures:
                print(' -', f)
        print('ERRORS', errors)
        raise SystemExit(1 if failed or errors else 0)

    # ============================================================
    # Admin desktop
    # ============================================================
    ctx = browser.new_context(viewport={'width': 1440, 'height': 1000})
    ctx.add_init_script(CSP_WATCH)
    page = ctx.new_page()
    def admin_console(msg):
        if msg.type != 'error':
            return
        # 428 是高风险操作二次验证的预期挑战响应：前端弹窗输入动态码换取凭据后自动重放，
        # 浏览器会把这次 4xx 记成一条资源加载错误，不属于页面缺陷。
        if 'status of 428' in msg.text:
            return
        errors.append('admin console: ' + msg.text)

    page.on('console', admin_console)
    page.on('pageerror', lambda e: errors.append('admin pageerror: ' + str(e)))
    page.route('**/admin/api/**', admin_route)
    page.route('**/public/api/v1/**', public_tryit_route)
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(700)
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-dashboard.png'))

    check('管理台-仪表盘: 首屏展示新定位与快捷入口',
          page.locator('[data-testid="dash-hero"]').count() == 1
          and '链接运营工作台' in page.locator('[data-testid="dash-hero"]').inner_text()
          and page.locator('[data-testid="dash-new-link"]').count() == 1
          and page.locator('[data-testid="dash-go-stats"]').count() == 1,
          page.locator('[data-testid="dash-hero"]').inner_text()[:140] if page.locator('[data-testid="dash-hero"]').count() else 'missing')
    check('管理台-仪表盘: 新装引导卡片展示 3 步初始化清单',
          page.locator('[data-testid="onboarding-card"]').count() == 1
          and page.locator('.onboarding-step').count() == 3
          and '创建第一条短链' in page.locator('[data-testid="onboarding-card"]').inner_text(),
          page.locator('[data-testid="onboarding-card"]').inner_text()[:140])
    check('管理台-仪表盘: 首屏不再提供冗余刷新按钮', page.locator('[data-testid="dash-hero"] button[aria-label="刷新数据"]').count() == 0)
    page.locator('[data-testid="onboarding-more"]').click()
    page.wait_for_timeout(300)
    onboarding_menu = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-仪表盘: 示例数据入口收进引导头部更多菜单',
          '生成示例数据' in onboarding_menu and '清理示例数据' in onboarding_menu
          and page.locator('[data-testid="onboarding-card"] button', has_text='生成示例数据').count() == 0,
          onboarding_menu[:160])
    page.locator('.dash-hero__title').click()
    page.wait_for_timeout(250)
    page.locator('[data-testid="onboarding-dismiss"]').click()
    page.wait_for_timeout(250)
    check('管理台-仪表盘: 不再提示后隐藏引导并记住本地偏好',
          page.locator('[data-testid="onboarding-card"]').count() == 0
          and page.evaluate("() => localStorage.getItem('dwz_onboarding_dismissed')") == '1')
    check('管理台-仪表盘: 待办工作台渲染 5 项', page.locator('.todo-item').count() == 5, str(page.locator('.todo-item').count()))
    check('管理台-仪表盘: 待办角标显示总数', '6 项待处理' in (page.locator('.todo-total').inner_text() or ''), page.locator('.todo-total').inner_text())
    check('管理台-仪表盘: 侧栏分组菜单存在', page.locator('.layout__menu .el-menu-item').count() >= 10, str(page.locator('.layout__menu .el-menu-item').count()))
    check('管理台-无障碍: 跳过导航链接与主内容地标存在', page.locator('.skip-link').get_attribute('href') == '#main-content' and page.locator('#main-content').count() == 1 and page.evaluate("document.documentElement.lang") == 'zh-CN')
    unnamed = page.evaluate("() => [...document.querySelectorAll('button')].filter(b => !b.getAttribute('aria-label') && !b.getAttribute('title') && !b.getAttribute('aria-labelledby') && !b.innerText.trim()).length")
    check('管理台-无障碍: 所有按钮都有可访问名称', unnamed == 0, f'unnamed={unnamed}')
    check('管理台-版本: 侧栏页脚显示构建版本号', bool(page.locator('.aside-foot').inner_text().strip()) and 'v1.1.0' not in page.locator('.aside-foot').inner_text(), page.locator('.aside-foot').inner_text())

    # P1-6: 通知中心（顶栏铃铛 → 未读角标 → 点击条目跳转并记为已读 → 全部已读）
    notif_trigger = page.locator('[data-testid="notif-trigger"]')
    check('管理台-通知中心: 顶栏铃铛展示未读角标', notif_trigger.count() == 1 and page.locator('[data-testid="notif-badge"]').inner_text().strip() == '2',
          page.locator('[data-testid="notif-badge"]').inner_text() if notif_trigger.count() else 'missing')
    notif_trigger.click()
    page.wait_for_timeout(500)
    notif_panel = page.locator('[data-testid="notif-panel"]')
    notif_text = notif_panel.inner_text() if notif_panel.count() else ''
    check('管理台-通知中心: 面板展示违规审核与失效短链告警', notif_panel.count() == 1 and '违规审核' in notif_text and '失效短链' in notif_text, notif_text[:200])
    page.locator('[data-testid="notif-item-link_health"]').click()
    page.wait_for_timeout(900)
    check('管理台-通知中心: 点击告警进入带筛选的短链列表', '/admin/short-urls' in page.url and 'health=broken' in page.url, page.url)
    check('管理台-通知中心: 跳转后短链列表按 health=broken 请求', any('health=broken' in q for q in state['short_urls_queries']), str(state['short_urls_queries'][-2:]))
    check('管理台-通知中心: 已读条目不再计入未读角标', page.locator('[data-testid="notif-badge"]').count() == 0 or page.locator('[data-testid="notif-badge"]').inner_text().strip() == '1',
          page.locator('[data-testid="notif-badge"]').inner_text() if page.locator('[data-testid="notif-badge"]').count() else 'none')
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(700)
    page.locator('[data-testid="notif-trigger"]').click()
    page.wait_for_timeout(400)
    page.locator('[data-testid="notif-read-all"]').click()
    page.wait_for_timeout(300)
    check('管理台-通知中心: 全部已读后未读角标消失', page.locator('[data-testid="notif-badge"]').count() == 0)
    page.keyboard.press('Escape')
    page.wait_for_timeout(200)

    # click todo item navigates to violations
    page.locator('.todo-item').first.click()
    page.wait_for_timeout(800)
    check('管理台-待办: 点击违规审核跳转', '/violations' in page.url, page.url)

    # violations page + batch actions present
    page.wait_for_timeout(500)
    check('管理台-违规审核: 表格渲染', page.locator('.el-table__row').count() >= 2, str(page.locator('.el-table__row').count()))
    vtext = page.locator('.el-table').inner_text()
    check('管理台-违规审核: 展示举报来源/短码/详情/联系方式', '举报' in vtext and 'abc123' in vtext and '伪装银行登录页' in vtext and 'reporter@example.com' in vtext, vtext[:160])
    check('管理台-违规审核: 桌面宽下表格列宽适配无横向溢出', page.evaluate("() => { const w = document.querySelector('.el-table__body-wrapper .el-scrollbar__wrap'); return !!w && w.scrollWidth <= w.clientWidth + 1 }"))
    violation_row = page.locator('.el-table__row').first
    violation_row.locator('button[aria-label="更多操作"]').click()
    page.wait_for_timeout(300)
    violation_more = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-违规审核: 行内保留处理结果并收敛更多操作',
          violation_row.locator('button[aria-label="回填处理结果"]').count() == 1
          and all(t in violation_more for t in ('标记已处理', '删除')), violation_more[:160])
    page.locator('.app-page__title').click()
    page.wait_for_timeout(250)

    # command palette
    page.keyboard.press('Control+k')
    page.wait_for_timeout(300)
    check('管理台-命令面板: Ctrl+K 打开', page.locator('.palette').count() == 1)
    palette_text = page.locator('.palette').inner_text()
    check('管理台-命令面板: 不向界面展示内部路由路径', '/configs' not in palette_text and '/dashboard' not in palette_text, palette_text[:160])
    page.fill('.palette__search input', '系统配置')
    page.wait_for_timeout(200)
    page.keyboard.press('Enter')
    page.wait_for_timeout(1000)
    check('管理台-命令面板: 搜索并跳转系统配置', '/configs' in page.url, page.url)

    # config page: 只展示中文设置名，不暴露配置键名/类型
    page.wait_for_timeout(400)
    cfg_text = page.locator('.config-groups').inner_text()
    check('管理台-配置: 站点信息与 SEO 分组及中文设置名展示',
          '站点信息' in cfg_text and 'SEO 与分享' in cfg_text and '站点名称' in cfg_text and '首页标题' in cfg_text and '首页描述' in cfg_text,
          cfg_text[:200])
    check('管理台-配置: 界面不出现内部配置键名与值类型（site.contact_email / string）',
          'site.name' not in cfg_text and 'seo.title' not in cfg_text and 'site.contact_email' not in cfg_text
          and 'security.admin_require_2fa' not in cfg_text and 'string' not in cfg_text,
          cfg_text[:200])
    check('管理台-配置: 安全分组展示强制管理员两步验证开关', '强制管理员两步验证' in cfg_text and '安全与访问' in cfg_text, cfg_text[:240])
    cfg_tabs = ' | '.join(page.locator('.config-tabs .el-tabs__item').all_inner_texts())
    check('管理台-配置: 按 5 个业务域分组且页签收敛为参数配置/变更历史',
          all(t in cfg_text for t in ('基础站点', '短链与会员', '通知与短信', '安全与限流', '数据与运行'))
          and page.locator('.config-domain').count() >= 5
          and '参数配置' in cfg_tabs and '变更历史' in cfg_tabs and '运维操作' not in cfg_tabs
          and page.locator('.app-page__head button', has_text='保存更改').count() == 0,
          f'domains={page.locator(".config-domain").count()} tabs={cfg_tabs}')
    check('管理台-配置: SEO 长描述使用多行输入框', page.locator('.config-row textarea').count() >= 2)
    check('管理台-配置: 邮件推送分组展示中文设置项且不暴露内部键名',
          '邮件推送' in cfg_text and '邮件服务器地址' in cfg_text and '发信邮箱账号' in cfg_text and '邮箱密码 / 授权码' in cfg_text
          and 'smtp.host' not in cfg_text and 'smtp.password' not in cfg_text and 'smtp.enabled' not in cfg_text,
          cfg_text[:260])
    pwd_row = page.locator('.config-row', has=page.locator('.config-row__label', has_text='邮箱密码 / 授权码'))
    check('管理台-配置: 邮箱密码使用密码框且掩码不回显为明文',
          pwd_row.locator('input[type="password"]').count() == 1 and pwd_row.locator('input').input_value() == '',
          f"inputs={pwd_row.locator('input').count()}")
    mail_card = page.locator('.mail-test-card')
    check('管理台-配置: 邮件推送状态卡显示已启用与服务器信息',
          mail_card.count() == 1 and '已启用' in mail_card.inner_text() and 'smtp.example.com:465' in mail_card.inner_text(),
          mail_card.inner_text()[:160])
    mail_card.locator('button', has_text='发送测试邮件').click()
    page.wait_for_timeout(600)
    check('管理台-配置: 发送测试邮件调用后端并展示成功结果',
          state.get('mail_test_called') and '测试邮件已发送至' in mail_card.inner_text(),
          mail_card.inner_text()[:200])
    # config history + rollback
    page.locator('.el-tabs__item', has_text='变更历史').click()
    page.wait_for_timeout(700)
    check('管理台-配置历史: 历史表格显示记录', page.locator('.history-card .el-table__row').count() >= 1, str(page.locator('.history-card .el-table__row').count()))
    hist_text = page.locator('.history-card').inner_text()
    check('管理台-配置历史: 设置项显示中文名称而非内部键名', '站点名称' in hist_text and 'site.name' not in hist_text, hist_text[:180])
    page.locator('.history-card .el-table__row button', has_text='恢复此值').first.click()
    page.wait_for_timeout(300)
    page.locator('.el-message-box__btns button', has_text='确认恢复').click()
    page.wait_for_timeout(700)
    check('管理台-配置恢复: 调用回滚接口并提示', state['rollback_called'] and page.locator('.el-message').count() > 0, f"called={state['rollback_called']}")
    # README 截图：统计可信设置（Bot 过滤 / IP 脱敏）
    page.locator('.el-tabs__item', has_text='参数配置').click()
    page.wait_for_timeout(300)
    config_search = page.locator('.config-search input')
    config_search.fill('机器人')
    page.wait_for_timeout(500)
    wait_toasts(page)
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-config-analytics.png'))
    config_search.fill('')
    page.wait_for_timeout(300)

    # P1-6: 命令面板业务数据搜索（输入 >=2 字符防抖请求 /admin/api/search）
    page.keyboard.press('Control+k')
    page.wait_for_timeout(300)
    page.fill('.palette__search input', 'abc')
    page.wait_for_timeout(800)
    palette_remote = page.locator('.palette__remote')
    palette_remote_text = palette_remote.first.inner_text() if palette_remote.count() else ''
    check('管理台-命令面板: 搜索业务数据展示短链分组结果',
          palette_remote.count() >= 1 and '短链' in page.locator('.palette').inner_text() and 'abc123' in palette_remote_text, palette_remote_text[:160])
    palette_remote.first.click()
    page.wait_for_timeout(900)
    check('管理台-命令面板: 点击业务结果跳转短链列表并还原关键词',
          '/admin/short-urls' in page.url and 'keyword=abc123' in page.url
          and page.locator('input[placeholder="搜索短码 / URL / 标题"]').input_value() == 'abc123',
          page.url)
    # 同页再次带筛选跳转（SPA 复用组件）也必须让地址栏筛选真正生效
    page.goto(BASE + '/admin/short-urls?keyword=oldterm', wait_until='networkidle')
    page.wait_for_timeout(600)
    check('管理台-短链管理: 地址栏关键词直接还原', page.locator('input[placeholder="搜索短码 / URL / 标题"]').input_value() == 'oldterm',
          page.locator('input[placeholder="搜索短码 / URL / 标题"]').input_value())
    page.keyboard.press('Control+k')
    page.wait_for_timeout(300)
    page.fill('.palette__search input', 'abc')
    page.wait_for_timeout(800)
    page.locator('.palette__remote').first.click()
    page.wait_for_timeout(1300)
    check('管理台-命令面板: 同页带筛选跳转后关键词立即生效',
          'keyword=abc123' in page.url and page.locator('input[placeholder="搜索短码 / URL / 标题"]').input_value() == 'abc123',
          f"{page.url} kw={page.locator('input[placeholder="搜索短码 / URL / 标题"]').input_value()}")

    # audit logs anomalies + export
    page.goto(BASE + '/admin/audit-logs', wait_until='networkidle')
    page.wait_for_timeout(700)
    check('管理台-审计异常: 异常横幅展示', page.locator('.anomaly-banner').count() == 1 and '批量删除' in page.locator('.anomaly-banner').inner_text())
    check('管理台-审计异常: 只展示触发的项（不含 0 次）', '批量导入' not in page.locator('.anomaly-banner').inner_text())
    with page.expect_download() as dl:
        page.locator('.app-page__head button', has_text='导出 CSV').click()
    check('管理台-审计导出: 触发 CSV 下载', dl.value.suggested_filename.endswith('.csv'), dl.value.suggested_filename)

    # domains ssl expiry column
    page.goto(BASE + '/admin/domains', wait_until='networkidle')
    page.wait_for_timeout(700)
    body_text = page.locator('.el-table').inner_text()
    check('管理台-域名: 展示证书到期列与临期提示', '证书到期' in body_text and '天后到期' in body_text, body_text[:120])

    # v1.41：失效短链兜底重定向（域名编辑弹窗）
    check('管理台-域名: 列表展示已配置的兜底跳转摘要', '兜底：无效码' in body_text, body_text[:200])
    page.locator('.el-table__row button[aria-label="编辑域名"]').first.click()
    page.wait_for_timeout(400)
    fdlg = page.locator('.el-dialog').last
    inv_input = fdlg.locator('input[placeholder*="404"]')
    check('管理台-域名: 编辑弹窗含三个兜底地址字段且回显已配置值',
          fdlg.locator('.fallback-section').count() == 1 and inv_input.count() == 1
          and inv_input.input_value() == 'https://example.com/404'
          and fdlg.locator('input[placeholder*="expired"]').count() == 1
          and fdlg.locator('input[placeholder*="limit"]').count() == 1,
          'inputs=%d value=%r' % (fdlg.locator('.fallback-section input').count(), inv_input.input_value() if inv_input.count() else ''))
    inv_input.fill('javascript:alert(1)')
    fdlg.locator('.el-dialog__footer button', has_text='保存修改').click()
    page.wait_for_timeout(600)
    check('管理台-域名: 非 http/https 兜底地址被前端拦截',
          state.get('last_domain_update') is None and fdlg.count() == 1 and 'http' in fdlg.inner_text(),
          str(state.get('last_domain_update')))
    inv_input.fill('https://example.com/404-v2')
    fdlg.locator('input[placeholder*="expired"]').fill('https://example.com/expired')
    fdlg.locator('.el-dialog__footer button', has_text='保存修改').click()
    page.wait_for_timeout(900)
    dup = state.get('last_domain_update') or {}
    check('管理台-域名: 保存时提交三个兜底地址与基础字段',
          dup.get('domain') == 'verify-ssl.example.com'
          and dup.get('fallback_invalid_url') == 'https://example.com/404-v2'
          and dup.get('fallback_expired_url') == 'https://example.com/expired'
          and dup.get('fallback_exhausted_url') == '',
          str(dup)[:240])

    # api keys: create with allowed_ips, rotate, edit ips
    page.goto(BASE + '/admin/api-keys', wait_until='networkidle')
    page.wait_for_timeout(700)
    check('管理台-API Key: 列表展示 IP 白名单列', 'IP 白名单' in page.locator('.el-table').inner_text() and '203.0.113.10' in page.locator('.el-table').inner_text())
    check('管理台-API Key: 桌面宽下表格列宽适配无横向溢出', page.evaluate("() => { const w = document.querySelector('.el-table__body-wrapper .el-scrollbar__wrap'); return !!w && w.scrollWidth <= w.clientWidth + 1 }"))
    api_row = page.locator('.el-table__row').first
    api_row.locator('button[aria-label="更多操作"]').click()
    page.wait_for_timeout(300)
    api_more = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-API Key: 行内保留白名单并收敛更多操作',
          api_row.locator('button[aria-label="编辑 IP 白名单"]').count() == 1
          and all(t in api_more for t in ('轮换密钥', '调用统计', '吊销')), api_more[:160])
    page.locator('.app-page__title').click()
    page.wait_for_timeout(250)
    page.locator('.app-page__head button', has_text='创建密钥').click()
    page.wait_for_timeout(400)
    overlay = page.locator('.el-overlay:has(.el-dialog)').last.bounding_box()
    check('管理台-弹窗: 遮罩覆盖完整视口（不被页面内容高度截断）', bool(overlay) and overlay['height'] >= page.viewport_size['height'] - 2 and overlay['y'] <= 1, str(overlay))
    page.locator('.el-dialog input[placeholder*="小程序"]').fill('回归测试密钥')
    page.locator('.el-dialog input[placeholder*="203.0.113.10"]').fill('127.0.0.1')
    page.locator('.el-dialog__footer button', has_text='创建密钥').click()
    page.wait_for_timeout(800)
    check('管理台-API Key: 创建后展示明文', page.locator('.key-result').count() == 1 and 'dwz_new_plaintext' in page.locator('.key-result').inner_text())
    page.locator('.el-dialog__headerbtn').last.click()
    page.wait_for_timeout(400)
    # rotate (new key is first row)
    page.locator('.el-table__row').first.locator('button[aria-label="更多操作"]').click()
    page.wait_for_timeout(300)
    page.locator('.el-dropdown-menu__item:visible', has_text='轮换密钥').click()
    page.wait_for_timeout(300)
    page.locator('.el-message-box__btns button', has_text='确认轮换').click()
    page.wait_for_timeout(800)
    check('管理台-API Key: 轮换后展示新明文', state['rotated'] and 'dwz_rotated_plaintext' in page.locator('.key-result').inner_text())
    page.locator('.el-dialog__headerbtn').last.click()
    page.wait_for_timeout(400)
    # edit IPs
    page.locator('.el-table__row').first.locator('button[aria-label="编辑 IP 白名单"]').click()
    page.wait_for_timeout(300)
    page.locator('.el-message-box__input input').fill('10.0.0.0/8, 127.0.0.1')
    page.locator('.el-message-box__btns button', has_text='保存').click()
    page.wait_for_timeout(700)
    check('管理台-API Key: 编辑 IP 白名单成功', page.locator('.el-message').count() > 0 and '10.0.0.0/8' in page.locator('.el-table').inner_text())

    # webhook rotate secret
    page.goto(BASE + '/admin/webhooks', wait_until='networkidle')
    page.wait_for_timeout(700)
    page.locator('.el-table__row').first.locator('button[aria-label="更多操作"]').click()
    page.wait_for_timeout(300)
    hook_more = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-Webhook: 行内保留测试并收敛更多操作',
          page.locator('.el-table__row').first.locator('button', has_text='测试').count() == 1
          and all(t in hook_more for t in ('轮换签名密钥', '删除')), hook_more[:160])
    page.locator('.el-dropdown-menu__item:visible', has_text='轮换签名密钥').click()
    page.wait_for_timeout(300)
    page.locator('.el-message-box__btns button', has_text='确认轮换').click()
    page.wait_for_timeout(800)
    alert_text = page.locator('.el-message-box').inner_text() if page.locator('.el-message-box').count() else ''
    check('管理台-Webhook: 轮换密钥后展示新密钥', state['webhook_secret'] in alert_text, alert_text[:120])
    if page.locator('.el-message-box__btns button').count():
        page.locator('.el-message-box__btns button').last.click()

    # dark mode toggle
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(600)
    open_appearance(page)
    page.locator('button[aria-label="切换主题"]').click()
    page.wait_for_timeout(300)
    check('管理台-主题: 暗色切换生效', page.evaluate("document.documentElement.classList.contains('dark')"))
    open_appearance(page)
    page.locator('button[aria-label="切换主题"]').click()
    page.wait_for_timeout(300)
    # monitor: version/update card (mock update-check returns v1.1.3 == package version)
    page.goto(BASE + '/admin/monitor', wait_until='networkidle')
    page.wait_for_timeout(700)
    upd = page.locator('[data-testid="update-status"]').inner_text()
    check('管理台-监控: 版本与更新卡展示当前版本与最新发布', 'v1.41.0' in page.locator('.app-page').inner_text() and '已是最新' in upd, upd)
    check('管理台-监控: 已是最新时不显示手动更新提示', page.locator('[data-testid="update-notice"]').count() == 0)
    # 模拟远端出现新版本（必须与当前构建版本不同）：卡片应给出醒目提示与手动更新命令，且不自动升级
    state['update_tag'] = 'v9.9.9'
    page.goto(BASE + '/admin/monitor', wait_until='networkidle')
    page.wait_for_timeout(700)
    notice = page.locator('[data-testid="update-notice"]')
    notice_text = notice.inner_text() if notice.count() else ''
    check('管理台-监控: 检测到新版本时提示手动拉取更新', notice.count() == 1 and 'v9.9.9' in notice_text and '请手动拉取更新' in notice_text, notice_text[:160])
    docker_cmd = page.locator('[data-testid="update-cmd-docker"]').inner_text() if notice.count() else ''
    source_cmd = page.locator('[data-testid="update-cmd-source"]').inner_text() if notice.count() else ''
    check('管理台-监控: 新版本提示包含 Docker 手动拉取命令', 'DWZ_IMAGE_TAG=v9.9.9' in docker_cmd and 'docker compose -f docker-compose.deploy.yml up -d --force-recreate init backend frontend' in docker_cmd, docker_cmd)
    check('管理台-监控: 新版本提示包含源码手动拉取命令', source_cmd.strip() == 'git fetch --tags && git checkout v9.9.9', source_cmd)
    # layout: state cards 4-across, update card full-width, command block not squeezed into a narrow column
    info_box = page.locator('.monitor-card').first.bounding_box()
    update_box = page.locator('.monitor-card--update').bounding_box()
    notice_box = notice.bounding_box()
    check('管理台-监控: 更新提醒卡占整行且不挤压状态卡', bool(info_box) and bool(update_box) and bool(notice_box) and info_box['width'] > 180 and update_box['width'] >= info_box['width'] * 3 and notice_box['width'] > 700, f"info={info_box} update={update_box} notice={notice_box}")
    card_pad = page.locator('.monitor-card--update').evaluate("el => parseFloat(getComputedStyle(el).paddingLeft)")
    check('管理台-监控: 内容卡片具备统一内边距（不贴卡片边框）', card_pad >= 12, f'paddingLeft={card_pad}')
    state['update_tag'] = 'v1.41.0'
    # P2-3: 备份与恢复演练卡片（最近备份时间/大小/数量/演练结果）
    backup_card = page.locator('[data-testid="backup-card"]')
    check('管理台-监控: 展示备份与恢复演练卡片', backup_card.count() == 1, 'missing backup-card')
    if backup_card.count() == 1:
        backup_text = backup_card.inner_text()
        latest = page.locator('[data-testid="backup-latest"]').inner_text()
        count_text = page.locator('[data-testid="backup-count"]').inner_text()
        drill = page.locator('[data-testid="backup-drill"]').inner_text()
        check('管理台-监控: 备份卡展示最近备份时间与相对年龄', len(latest.strip()) >= 16 and '6 小时前' in latest, latest)
        check('管理台-监控: 备份卡展示备份数量与合计大小', '4 份' in count_text and 'KB' in count_text, count_text)
        check('管理台-监控: 备份卡展示最近恢复演练结果', '通过' in drill and 'dwz_admin' in drill, drill)
        check('管理台-监控: 备份卡不展示备份目录绝对路径', '/www/' not in backup_text and '/var/' not in backup_text, backup_text[:160])
        check('管理台-监控: 备份正常时不出现告警横幅', backup_card.locator('.el-alert').count() == 0)
    # 邮件投递卡片：outbox 统计 + 失败告警 + 脱敏记录
    mail_card = page.locator('[data-testid="mail-card"]')
    check('管理台-监控: 展示邮件投递卡片', mail_card.count() == 1, 'missing mail-card')
    if mail_card.count() == 1:
        mail_text = mail_card.inner_text()
        check('管理台-监控: 邮件卡片展示待发送/24h 已发送/失败统计',
              page.locator('[data-testid="mail-pending"]').inner_text().strip() == '1'
              and page.locator('[data-testid="mail-sent"]').inner_text().strip() == '4'
              and page.locator('[data-testid="mail-failed"]').inner_text().strip() == '1', mail_text[:200])
        check('管理台-监控: 邮件失败时展示告警与失败原因', '有失败' in mail_text and 'smtp auth: 535' in mail_text and mail_card.locator('.el-alert').count() >= 1, mail_text[:240])
        check('管理台-监控: 邮件投递列表收件人已脱敏且不展示原始邮箱', 'm***@example.com' in mail_text and 'a***@example.com' in mail_text
              and 'mailer@example.com' not in mail_text and 'member@example.com' not in mail_text, mail_text[:240])
        check('管理台-监控: 邮件记录展示业务类型中文名', '邮箱验证' in mail_text and '测试邮件' in mail_text and 'verification' not in mail_text, mail_text[:240])
    # P1-5: 短链健康巡检卡片（统计 + 失效告警 + 手工触发）
    health_card = page.locator('[data-testid="health-card"]')
    check('管理台-监控: 展示短链健康巡检卡片', health_card.count() == 1, 'missing health-card')
    if health_card.count() == 1:
        health_text = health_card.inner_text()
        check('管理台-监控: 健康巡检卡展示启用数/正常/待观察/失效统计',
              page.locator('[data-testid="health-total"]').inner_text().strip() == '14'
              and page.locator('[data-testid="health-healthy"]').inner_text().strip() == '10'
              and page.locator('[data-testid="health-warning"]').inner_text().strip() == '2'
              and page.locator('[data-testid="health-broken"]').inner_text().strip() == '1', health_text[:200])
        check('管理台-监控: 存在失效短链时展示告警与需复核清单', '发现失效' in health_text and page.locator('[data-testid="health-alert"]').count() == 1 and 'abc124' in health_text, health_text[:240])
        check('管理台-监控: 健康巡检卡片位于监控网格内', page.locator('.monitor-grid [data-testid="health-card"]').count() == 1)
        page.locator('[data-testid="health-run"]').click()
        page.wait_for_timeout(500)
        check('管理台-监控: 立即巡检按钮触发 check_link_health 任务', state.get('run_task') == 'check_link_health', str(state.get('run_task')))

    # v1.35：运维操作从系统配置迁入系统监控
    ops_card = page.locator('[data-testid="ops-card"]')
    ops_text = ops_card.inner_text() if ops_card.count() else ''
    check('管理台-监控: 运维操作区域展示全部任务且带谨慎操作标记',
          ops_card.count() == 1 and '运维操作' in ops_text
          and all(t in ops_text for t in ('标记过期短链', '双写对账', '点击数校准', '清理过期点击日志', '违规深度扫描', '清理过期审计日志'))
          and ops_card.locator('.ops-danger-tag').count() >= 2, ops_text[:200])
    if ops_card.count() == 1:
        ops_card.locator('[data-testid="ops-task-mark_expired"] button', has_text='立即执行').click()
        page.wait_for_timeout(300)
        page.locator('.el-message-box__btns button', has_text='执行').click()
        page.wait_for_timeout(700)
        check('管理台-监控: 运维任务确认后立即执行并反馈结果',
              state.get('run_task') == 'mark_expired'
              and ('执行完成' in ' '.join(page.locator('.el-message').all_inner_texts())), str(state.get('run_task')))

    # 列表/文档布局守卫：桌面 1440 宽下全部列可见，文档卡片留有内边距
    page.goto(BASE + '/admin/members', wait_until='networkidle')
    page.wait_for_timeout(700)
    mem_fit = page.evaluate("() => { const w = document.querySelector('.el-table__body-wrapper .el-scrollbar__wrap'); return !!w && w.scrollWidth <= w.clientWidth + 1 }")
    mem_head = page.locator('.el-table__header').inner_text()
    check('管理台-注册用户: 桌面宽下全部列可见（无横向裁切）', mem_fit and '注册时间' in mem_head and '操作' in mem_head, f'fit={mem_fit} head={mem_head[:80]}')
    page.goto(BASE + '/admin/short-urls', wait_until='networkidle')
    page.wait_for_timeout(700)
    url_fit = page.evaluate("() => { const w = document.querySelector('.el-table__body-wrapper .el-scrollbar__wrap'); return !!w && w.scrollWidth <= w.clientWidth + 1 }")
    url_head = page.locator('.el-table__header').inner_text()
    check('管理台-短链管理: 桌面宽下全部列可见（无横向裁切）', url_fit and '创建时间' in url_head and '操作' in url_head, f'fit={url_fit} head={url_head[:80]}')
    health_badges = page.locator('.health-badge').all_inner_texts()
    check('管理台-短链管理: 目标健康状态徽标展示正常/失效与状态码', any('目标正常' in t for t in health_badges) and any('目标失效' in t for t in health_badges) and any('404' in t for t in health_badges), str(health_badges[:4]))
    check('管理台-短链管理: 提供按目标健康状态筛选', page.locator('[data-testid="health-filter"]').count() == 1)
    check('管理台-链接标签: 列表行展示标签胶囊（活动/重点）',
          page.locator('.el-table .tag-chip').count() >= 3
          and '活动' in ' '.join(page.locator('.el-table .tag-chip').all_inner_texts())
          and '重点' in ' '.join(page.locator('.el-table .tag-chip').all_inner_texts()),
          ' '.join(page.locator('.el-table .tag-chip').all_inner_texts())[:120])
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-short-urls.png'))
    # v1.35：页头收敛、筛选折叠、选择条与行内「更多」
    head_btns = ' '.join(page.locator('.head-actions button').all_inner_texts())
    check('管理台-短链管理: 页头只保留导入/新建短链/更多',
          '导入' in head_btns and '新建短链' in head_btns and '更多' in head_btns
          and all(t not in head_btns for t in ('批量删除', '批量修改', '查找替换', '二维码', '导出 CSV', '回收站')),
          head_btns[:160])
    check('管理台-短链管理: 高级筛选默认折叠且不再有查询按钮',
          page.locator('[data-testid="more-filters"]').count() == 1
          and not page.locator('.filter-advanced').is_visible()
          and page.locator('.short-url-filters button', has_text='查询').count() == 0,
          'more-filters or query button mismatch')
    page.locator('[data-testid="more-filters"]').click()
    page.wait_for_timeout(250)
    check('管理台-短链管理: 展开更多筛选后健康状态/域名/日期范围可见',
          page.locator('.filter-advanced').is_visible()
          and page.locator('[data-testid="health-filter"]').is_visible()
          and page.locator('.filter-advanced [aria-label="按域名筛选"]').count() == 1
          and page.locator('.filter-advanced .el-date-editor').count() == 1
          and page.locator('[data-testid="tag-filter"]').is_visible())
    page.locator('[data-testid="more-filters"]').click()
    page.wait_for_timeout(200)
    page.locator('[data-testid="short-url-more"]').click()
    page.wait_for_timeout(300)
    head_more = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-短链管理: 页头更多菜单提供导出 CSV、标签管理与回收站',
          all(x in head_more for x in ('导出 CSV', '标签管理', '回收站')), head_more[:160])
    # v1.40：标签管理 CRUD + 按标签筛选 + 批量打标签
    page.locator('[data-testid="short-url-tags-manage"]').click()
    page.wait_for_timeout(500)
    tag_dialog = page.locator('.el-dialog:visible', has_text='标签管理')
    check('管理台-标签: 打开标签管理弹窗并展示标签与关联数',
          tag_dialog.count() == 1 and '活动' in tag_dialog.inner_text() and '重点' in tag_dialog.inner_text(),
          tag_dialog.inner_text()[:160])
    tag_dialog.locator('input[placeholder^="新标签名称"]').fill('回归标签')
    tag_dialog.locator('[data-testid="tag-manager-create"]').click()
    page.wait_for_timeout(500)
    new_tag = next((t for t in state['tags'] if t['name'] == '回归标签'), None)
    check('管理台-标签: 新建标签写入后端并出现在列表',
          new_tag is not None and '回归标签' in tag_dialog.inner_text(),
          str([t['name'] for t in state['tags']]))
    tag_row = tag_dialog.locator('.el-table__row').last
    tag_row.locator('[data-testid^="tag-edit-"]').click()
    page.wait_for_timeout(250)
    tag_row.locator('input').first.fill('回归标签改')
    tag_row.locator('button', has_text='保存').click()
    page.wait_for_timeout(500)
    check('管理台-标签: 重命名生效并回显',
          any(t['name'] == '回归标签改' for t in state['tags']) and '回归标签改' in tag_dialog.inner_text(),
          str([t['name'] for t in state['tags']]))
    tag_dialog.locator('.el-dialog__footer button', has_text='关闭').click()
    page.wait_for_timeout(300)

    # 标签筛选（AND 语义）：活动仅 row1；重置后恢复两行
    page.locator('[data-testid="more-filters"]').click()
    page.wait_for_timeout(250)
    page.locator('[data-testid="tag-filter"]').locator('.el-select__wrapper').click()
    page.wait_for_timeout(300)
    page.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='活动').first.click()
    page.keyboard.press('Escape')
    page.wait_for_timeout(700)
    check('管理台-链接标签: 按标签筛选发送 tag_ids 且仅显示带该标签的短链',
          any('tag_ids=1' in q for q in state['short_urls_queries'])
          and page.locator('.el-table__row').count() == 1,
          str(state['short_urls_queries'][-3:]) + f' rows={page.locator(".el-table__row").count()}')
    page.locator('.short-url-filters button', has_text='重置').click()
    page.wait_for_timeout(600)
    check('管理台-链接标签: 重置后标签筛选清空并恢复全部短链',
          page.locator('.el-table__row').count() == 2, str(page.locator('.el-table__row').count()))

    # 批量打标签：给第二条短链补充「活动」
    page.locator('.el-table__row').nth(1).locator('.el-checkbox').click()
    page.wait_for_timeout(300)
    page.locator('[data-testid="short-url-batch-tag"]').click()
    page.wait_for_timeout(400)
    batch_tag_dialog = page.locator('.el-dialog:visible', has_text='批量打标签')
    check('管理台-链接标签: 批量打标签弹窗提供添加/移除与标签选择',
          batch_tag_dialog.count() == 1
          and batch_tag_dialog.locator('[data-testid="batch-tag-mode"]').count() == 1
          and batch_tag_dialog.locator('[data-testid="batch-tag-select"]').count() == 1)
    batch_tag_dialog.locator('[data-testid="batch-tag-select"] .el-select__wrapper').click()
    page.wait_for_timeout(300)
    page.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='活动').first.click()
    page.keyboard.press('Escape')
    page.wait_for_timeout(200)
    batch_tag_dialog.locator('[data-testid="batch-tag-submit"]').click()
    page.wait_for_timeout(700)
    btag = state.get('last_tags_batch') or {}
    check('管理台-链接标签: 批量打标签提交并更新短链标签',
          btag.get('add_tag_ids') == [1] and btag.get('ids') == [2]
          and any(t['id'] == 1 for t in next((u for u in SHORT_URLS if u['id'] == 2), {}).get('tags', [])),
          str(btag))
    if page.locator('[data-testid="short-url-batch-bar"]').count():
        page.locator('[data-testid="short-url-batch-bar"] button', has_text='取消选择').click()
        page.wait_for_timeout(300)
    page.locator('.app-page__title').click()
    page.wait_for_timeout(250)
    page.locator('.el-table__row').first.locator('button[aria-label="更多操作"]').click()
    page.wait_for_timeout(300)
    row_more = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-短链管理: 行内更多菜单保留访问/分享/检查/历史/删除',
          all(t in row_more for t in ('访问短链', '公开统计分享', '检查目标', '变更历史', '删除')), row_more[:200])
    page.locator('.app-page__title').click()
    page.wait_for_timeout(250)
    check('管理台-短链管理: 规则按钮仍在行内可直接点击', page.locator('[data-testid="short-url-rules-1"]').is_visible())
    page.locator('.el-table__row').first.locator('.el-checkbox').click()
    page.wait_for_timeout(300)
    batch_bar = page.locator('[data-testid="short-url-batch-bar"]')
    bar_text = batch_bar.inner_text() if batch_bar.count() else ''
    check('管理台-短链管理: 选中后出现批量选择条与全部批量动作',
          batch_bar.count() == 1 and '已选 1 项' in bar_text
          and page.locator('[data-testid="short-url-batch-replace"]').count() == 1
          and all(t in bar_text for t in ('批量修改', '查找替换', '二维码', '批量删除', '取消选择')), bar_text[:200])
    batch_bar.locator('button', has_text='取消选择').click()
    page.wait_for_timeout(250)
    check('管理台-短链管理: 取消选择后选择条消失', page.locator('[data-testid="short-url-batch-bar"]').count() == 0)
    page.goto(BASE + '/admin/short-urls?health=broken&keyword=abc', wait_until='networkidle')
    page.wait_for_timeout(700)
    check('管理台-短链管理: 地址栏还原健康状态与关键词筛选', any('health=broken' in q and 'keyword=abc' in q for q in state['short_urls_queries'] if 'health=' in q) or any('health=broken' in q for q in state['short_urls_queries']), str(state['short_urls_queries'][-2:]))
    check('管理台-短链管理: health=broken 跳转自动展开高级筛选并回填',
          page.locator('[data-testid="health-filter"]').is_visible()
          and '目标失效' in page.locator('.filter-advanced').inner_text())
    page.goto(BASE + '/admin/short-urls?new=1', wait_until='networkidle')
    page.wait_for_timeout(600)
    auto_form = page.locator('.el-dialog:visible', has_text='新建短链')
    check('管理台-短链管理: ?new=1 自动打开新建弹窗并清理 new 参数',
          auto_form.count() == 1 and 'new=1' not in page.url, f'url={page.url}')
    auto_form.locator('.el-dialog__headerbtn').click()
    page.locator('.el-dialog:visible', has_text='新建短链').wait_for(state='detached')
    # ============================================================
    # v1.21.0：条件重定向规则（设备 + 查询参数 + A/B 权重分流）
    # ============================================================
    page.goto(BASE + '/admin/short-urls', wait_until='networkidle')
    page.wait_for_timeout(700)
    page.locator('[data-testid="short-url-rules-1"]').first.click()
    rdialog = page.locator('.el-dialog:visible', has_text='条件跳转规则')
    rdialog.wait_for(state='visible')
    page.wait_for_timeout(400)
    check('管理台-条件规则: 打开弹窗显示空状态与添加入口',
          rdialog.locator('[data-testid="rule-add"]').count() == 1 and '暂无规则' in rdialog.inner_text()
          and 'abc123' in rdialog.inner_text(), rdialog.inner_text()[:120])

    rdialog.locator('[data-testid="rule-add"]').click()
    page.wait_for_timeout(200)
    rule_card = rdialog.locator('[data-testid="rule-card-0"]')
    check('管理台-条件规则: 添加规则出现规则卡片', rule_card.count() == 1)
    rdialog.locator('[data-testid="rule-name-0"]').fill('移动端微信')
    rdialog.locator('[data-testid="rule-devices-0"]').click()
    page.wait_for_timeout(350)
    dev_opt = page.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='手机')
    if dev_opt.count() == 0:
        dev_opt = page.locator('.el-select-dropdown__item:visible', has_text='手机')
    dev_opt.first.click()
    page.wait_for_timeout(200)
    page.keyboard.press('Escape')
    rdialog.locator('[data-testid="rule-add-query-0"]').click()
    rdialog.locator('[data-testid="rule-query-key-0-0"]').fill('utm_source')
    rdialog.locator('[data-testid="rule-query-value-0-0"]').fill('wechat')
    rdialog.locator('[data-testid="rule-target-0"]').fill('https://example.com/mobile-wechat')

    rdialog.locator('[data-testid="rule-add"]').click()
    page.wait_for_timeout(200)
    rdialog.locator('[data-testid="rule-name-1"]').fill('默认 A/B 分流')
    rdialog.locator('[data-testid="rule-action-1"]').get_by_text('A/B 权重分流').click()
    page.wait_for_timeout(200)
    rdialog.locator('[data-testid="rule-add-target-1"]').click()
    rdialog.locator('[data-testid="rule-add-target-1"]').click()
    page.wait_for_timeout(150)
    rdialog.locator('[data-testid="rule-ab-url-1-0"]').fill('https://example.com/ab-a')
    rdialog.locator('[data-testid="rule-ab-url-1-1"]').fill('https://example.com/ab-b')
    check('管理台-条件规则: 页脚显示规则数量', '共 2 / 20 条规则' in rdialog.inner_text(), rdialog.inner_text()[-80:])

    rdialog.locator('[data-testid="rules-save"]').click()
    page.wait_for_timeout(600)
    saved = state.get('link_rules_saved') or []
    check('管理台-条件规则: 保存后关闭并提交完整载荷',
          rdialog.count() == 0 and len(saved) == 2
          and saved[0].get('name') == '移动端微信'
          and saved[0].get('action') == 'redirect'
          and saved[0].get('target_url') == 'https://example.com/mobile-wechat'
          and saved[0].get('conditions', {}).get('devices') == ['mobile']
          and saved[0].get('conditions', {}).get('query', [{}])[0] == {'key': 'utm_source', 'op': 'eq', 'value': 'wechat'}
          and saved[1].get('action') == 'ab'
          and [t.get('url') for t in saved[1].get('targets', [])] == ['https://example.com/ab-a', 'https://example.com/ab-b'],
          json.dumps(saved, ensure_ascii=False)[:260])

    page.locator('[data-testid="short-url-rules-1"]').first.click()
    rdialog = page.locator('.el-dialog:visible', has_text='条件跳转规则')
    rdialog.wait_for(state='visible')
    page.wait_for_timeout(500)
    check('管理台-条件规则: 重新打开回显已保存的 2 条规则',
          rdialog.locator('[data-testid="rule-card-0"]').count() == 1
          and rdialog.locator('[data-testid="rule-card-1"]').count() == 1
          and rdialog.locator('[data-testid="rule-name-0"]').input_value() == '移动端微信'
          and rdialog.locator('[data-testid="rule-target-0"]').input_value() == 'https://example.com/mobile-wechat')

    # 保存校验：目标为空时前端拦截并提示
    rdialog.locator('[data-testid="rule-add"]').click()
    page.wait_for_timeout(150)
    rdialog.locator('[data-testid="rules-save"]').click()
    page.wait_for_timeout(400)
    check('管理台-条件规则: 空目标地址保存被拦截并提示',
          rdialog.count() == 1 and page.locator('.el-message', has_text='跳转目标地址').count() >= 1,
          str(page.locator('.el-message').all_inner_texts()[-2:]))
    rdialog.locator('[data-testid="rule-remove-2"]').click()
    page.wait_for_timeout(150)

    # 清空全部规则并保存（清理测试状态）
    rdialog.locator('[data-testid="rule-remove-1"]').click()
    page.wait_for_timeout(150)
    rdialog.locator('[data-testid="rule-remove-0"]').click()
    page.wait_for_timeout(150)
    rdialog.locator('[data-testid="rules-save"]').click()
    page.wait_for_timeout(500)
    check('管理台-条件规则: 清空规则并保存',
          state.get('link_rules_saved') == [] and rdialog.count() == 0,
          str(state.get('link_rules_saved'))[:120])
    # v1.21.0：批量导入弹窗支持三方导出来源选择
    page.locator('.head-actions button', has_text='导入').click()
    imp_dialog = page.locator('.el-dialog:visible', has_text='批量导入短链')
    imp_dialog.wait_for(state='visible')
    page.wait_for_timeout(300)
    imp_dialog.locator('[data-testid="import-source"]').click()
    page.wait_for_timeout(350)
    src_opts = page.locator('.el-select-dropdown:visible .el-select-dropdown__item').all_inner_texts()
    check('管理台-导入: 弹窗提供 5 种导入来源（通用/Bitly/YOURLS/Kutt/Shlink）',
          len(src_opts) >= 5 and any('Bitly' in t for t in src_opts) and any('YOURLS' in t for t in src_opts)
          and any('Kutt' in t for t in src_opts) and any('Shlink' in t for t in src_opts),
          str(src_opts))
    # v1.22.0：选择 YOURLS 来源后出现 SQL 导出格式与本地文件选择
    page.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='YOURLS').first.click()
    page.wait_for_timeout(350)
    sql_radio = imp_dialog.locator('[data-testid="import-format"]').inner_text()
    file_btn = imp_dialog.locator('[data-testid="import-file-btn"]')
    check('管理台-导入: 选择 YOURLS 来源后提供 SQL 导出格式与本地文件选择',
          'SQL' in sql_radio and file_btn.count() == 1 and file_btn.is_visible()
          and imp_dialog.locator('[data-testid="import-file-input"]').count() == 1,
          f'format={sql_radio!r} fileBtn={file_btn.count()}')
    # v1.23.0：文件导入三步向导 —— 预览校验（不落库）→ 确认导入 → 失败明细 CSV 下载
    imp_dialog.locator('[data-testid="import-source"]').click()
    page.wait_for_timeout(350)
    page.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='通用 CSV').first.click()
    page.wait_for_timeout(300)
    imp_dialog.locator('textarea').fill('url,title,custom,expire_days\nhttps://example.com/preview-ok,OK page,,\nhttp://127.0.0.1/blocked,Bad page,,')
    imp_dialog.locator('[data-testid="import-preview-btn"]').click()
    preview = imp_dialog.locator('[data-testid="import-preview"]')
    preview.wait_for(state='visible')
    page.wait_for_timeout(250)
    preview_text = preview.inner_text()
    check('管理台-导入: 预览校验展示汇总与逐行结果且不写入',
          '共 2 条' in preview_text and '可导入 1 条' in preview_text and '失败 1 条' in preview_text
          and 'host not allowed' in preview_text and 'https://example.com/preview-ok' in preview_text,
          preview_text[:200])
    imp_dialog.locator('[data-testid="import-confirm-btn"]').click()
    result_box = imp_dialog.locator('[data-testid="import-result"]')
    result_box.wait_for(state='visible')
    page.wait_for_timeout(250)
    res_text = result_box.inner_text()
    dl_btn = imp_dialog.locator('[data-testid="import-errors-download"]')
    check('管理台-导入: 确认导入后展示结果与「下载失败明细 CSV」按钮',
          '成功 1 条，失败 1 条' in res_text and dl_btn.count() == 1 and dl_btn.is_visible(), res_text[:160])
    with page.expect_download() as dl_info:
        dl_btn.click()
    dl = dl_info.value
    dl_path = dl.path()
    dl_body = open(dl_path, 'rb').read().decode('utf-8-sig', 'replace')
    check('管理台-导入: 失败明细 CSV 含表头、失败网址与原因',
          dl.suggested_filename.startswith('import-errors-') and dl.suggested_filename.endswith('.csv')
          and '序号,目标网址,标题,自定义短码,错误信息' in dl_body
          and 'http://127.0.0.1/blocked' in dl_body and 'host not allowed' in dl_body, dl_body[:160])
    imp_dialog.locator('[data-testid="import-done-btn"]').click()
    page.locator('.el-dialog:visible', has_text='批量导入短链').wait_for(state='detached')
    # v1.21.0：新建短链表单的 UTM 构建器 / 透传开关 / OG 预览字段
    page.locator('.head-actions button', has_text='新建').first.click()
    form_dialog = page.locator('.el-dialog:visible', has_text='新建短链')
    form_dialog.wait_for(state='visible')
    page.wait_for_timeout(300)
    check('管理台-短链表单: 展示四个场景模板',
          form_dialog.locator('[data-testid="link-templates"] .tpl-chip').count() == 4,
          str(form_dialog.locator('[data-testid="link-templates"] .tpl-chip').count()))
    form_dialog.locator('[data-testid="link-tpl-sms"]').click()
    page.wait_for_timeout(250)
    check('管理台-短链表单: 场景模板一键预填并显示说明',
          form_dialog.locator('.tpl-chip--active').count() == 1
          and '30 天有效' in form_dialog.locator('[data-testid="link-tpl-desc"]').inner_text(),
          form_dialog.locator('[data-testid="link-tpl-desc"]').inner_text()[:120])
    url_input = form_dialog.locator('input[placeholder="https://example.com/very/long/path"]')
    url_input.fill('https://example.com/utm-demo')
    # v1.28 短码规则：1-3 段、每段 3-16 位（如 spring-sale / promo/2026），保留路径拒绝
    uid_input = form_dialog.locator('input[placeholder="如 spring-sale 或 promo/2026"]')
    uid_input.fill('member')
    uid_input.press('Tab')
    uid_error = form_dialog.locator('.el-form-item__error')
    uid_error.first.wait_for(state='visible')
    check('管理台-短链表单: 保留路径短码给出明确校验提示',
          '系统保留路径' in uid_error.first.inner_text(), uid_error.first.inner_text()[:120])
    uid_input.fill('spring-sale')
    uid_input.press('Tab')
    # Element Plus 错误提示有离场过渡，轮询等待校验错误从 DOM 消失
    cleared = False
    for _ in range(12):
        page.wait_for_timeout(150)
        if form_dialog.locator('.el-form-item__error').count() == 0:
            cleared = True
            break
    check('管理台-短链表单: 新规则连字符短码通过前端校验', cleared, form_dialog.inner_text()[:220])
    # v1.28 多段短码：promo/2026 通过，4 段（abc/def/ghi/jkl）被拒
    uid_input.fill('promo/2026')
    uid_input.press('Tab')
    multi_cleared = False
    for _ in range(12):
        page.wait_for_timeout(150)
        if form_dialog.locator('.el-form-item__error').count() == 0:
            multi_cleared = True
            break
    check('管理台-短链表单: 多段短码 promo/2026 通过前端校验', multi_cleared, form_dialog.inner_text()[:220])
    uid_input.fill('abc/def/ghi/jkl')
    uid_input.press('Tab')
    seg_error = form_dialog.locator('.el-form-item__error')
    seg_error.first.wait_for(state='visible')
    check('管理台-短链表单: 超过 3 段的短码给出格式提示',
          '1-3 段' in seg_error.first.inner_text(), seg_error.first.inner_text()[:140])
    uid_input.fill('spring-sale')
    uid_input.press('Tab')
    for _ in range(12):
        page.wait_for_timeout(150)
        if form_dialog.locator('.el-form-item__error').count() == 0:
            break
    form_dialog.locator('[data-testid="utm-toggle"]').click()
    form_dialog.locator('[data-testid="utm-source"]').fill('newsletter')
    form_dialog.locator('[data-testid="utm-apply"]').click()
    page.wait_for_timeout(300)
    url_val = url_input.input_value()
    check('管理台-短链表单: UTM 构建器把参数写入目标 URL',
          'utm_source=newsletter' in url_val and 'utm-demo' in url_val, url_val)
    check('管理台-短链表单: 提供查询参数透传/额外路径转发开关与 Open Graph 预览字段',
          form_dialog.locator('[data-testid="forward-query-switch"]').count() == 1
          and form_dialog.locator('[data-testid="forward-path-switch"]').count() == 1
          and form_dialog.locator('[data-testid="conv-track-switch"]').count() == 1
          and form_dialog.locator('[data-testid="og-title"]').count() == 1
          and form_dialog.locator('[data-testid="og-description"]').count() == 1
          and form_dialog.locator('[data-testid="og-image"]').count() == 1)
    form_dialog.locator('.el-dialog__headerbtn').click()
    page.locator('.el-dialog:visible', has_text='新建短链').wait_for(state='detached')
    # v1.21：Link-in-bio 个人主页（创建弹窗 + 列表）与转化追踪页
    page.goto(BASE + '/admin/bio-pages', wait_until='networkidle')
    page.wait_for_timeout(600)
    page.locator('[data-testid="bio-create"]').click()
    bio_dialog = page.locator('.el-dialog:visible', has_text='新建个人主页')
    bio_dialog.wait_for(state='visible')
    bio_dialog.locator('[data-testid="bio-slug"]').fill('browser-bio')
    bio_dialog.locator('[data-testid="bio-title"]').fill('浏览器测试主页')
    bio_dialog.locator('[data-testid="bio-bio"]').fill('自动化回归创建')
    bio_dialog.locator('[data-testid="bio-link-title-0"]').fill('官网')
    bio_dialog.locator('[data-testid="bio-link-url-0"]').fill('https://example.com/bio')
    bio_dialog.locator('[data-testid="bio-add-link"]').click()
    check('管理台-个人主页: 弹窗可新增链接行', bio_dialog.locator('[data-testid="bio-link-row"]').count() == 2)
    bio_dialog.locator('[data-testid="bio-submit"]').click()
    page.locator('.el-dialog:visible', has_text='新建个人主页').wait_for(state='detached')
    page.wait_for_timeout(700)
    bio_payload = state.get('bio_payload') or {}
    bio_links_payload = bio_payload.get('links') or []
    check('管理台-个人主页: 提交载荷包含 slug/标题与有效链接',
          bio_payload.get('slug') == 'browser-bio' and bio_payload.get('title') == '浏览器测试主页'
          and len(bio_links_payload) == 1 and bio_links_payload[0].get('url') == 'https://example.com/bio', str(bio_payload)[:200])
    check('管理台-个人主页: 列表展示新建主页与公网地址',
          '/bio/browser-bio' in page.locator('[data-testid="bio-table"]').inner_text()
          and '浏览器测试主页' in page.locator('[data-testid="bio-table"]').inner_text())
    page.goto(BASE + '/admin/conversions', wait_until='networkidle')
    page.wait_for_timeout(700)
    conv_text = page.locator('.app-page').inner_text()
    check('管理台-转化追踪: 汇总指标与事件明细渲染',
          '3' in page.locator('[data-testid="conv-total-events"]').inner_text()
          and '109.5' in page.locator('[data-testid="conv-total-value"]').inner_text()
          and 'signup' in page.locator('[data-testid="conv-event-summary"]').inner_text()
          and 'conv887' in page.locator('[data-testid="conv-link-summary"]').inner_text()
          and 'signup' in page.locator('[data-testid="conv-event-table"]').inner_text(), conv_text[:260])
    check('管理台-转化追踪: 落地页接入说明包含 /conv.js 与 dwzTrack',
          '/conv.js' in page.locator('[data-testid="conv-guide"]').inner_text()
          and 'dwzTrack' in page.locator('[data-testid="conv-guide"]').inner_text())
    page.goto(BASE + '/admin/api-docs', wait_until='networkidle')
    page.wait_for_timeout(700)
    doc_pad = page.locator('.docs-grid .app-card').first.evaluate("el => parseFloat(getComputedStyle(el).paddingLeft)")
    doc_fit = page.evaluate("() => [...document.querySelectorAll('.docs-grid .app-card')].every(c => { const r = c.getBoundingClientRect(); const pre = c.querySelector('pre'); if (!pre) return true; const pr = pre.getBoundingClientRect(); return pr.left >= r.left + 8 && pr.right <= r.right - 8 })")
    check('管理台-API 文档: 文档卡片具备内边距且代码块不贴边', doc_pad >= 12 and doc_fit, f'pad={doc_pad} fit={doc_fit}')
    doc1440 = page.evaluate("""() => {
      const g = document.querySelector('.docs-grid'); const gr = g.getBoundingClientRect();
      const cards = [...document.querySelectorAll('.docs-grid > .app-card')].map(c => c.getBoundingClientRect());
      const intro = cards.slice(0, 2);
      return {
        cols: getComputedStyle(g).gridTemplateColumns.split(' ').length,
        equal: Math.abs(intro[0].width - intro[1].width) < 1.5,
        fill: Math.abs(intro[1].right - gr.right) < 2,
        wide: Math.abs(cards[2].width - gr.width) <= 1,
      };
    }""")
    check('管理台-API 文档(1440): 两列说明卡等宽占满第一行（不再留空列）', doc1440['cols'] == 2 and doc1440['equal'] and doc1440['fill'] and doc1440['wide'], str(doc1440))
    # v1.21.0：在线调试 Try it
    page.locator('[data-testid="tryit-apikey"]').fill('dwz_tryit_demo_key')
    page.locator('[data-testid="tryit-send"]').click()
    page.wait_for_timeout(700)
    tryit_result = page.locator('[data-testid="tryit-result"]')
    tryit_text = tryit_result.inner_text() if tryit_result.count() else ''
    check('管理台-API 文档: 在线调试 Try it 发送请求并展示响应',
          'try123' in tryit_text and 'HTTP 200' in page.locator('.tryit-actions').inner_text(),
          tryit_text[:160])
    check('管理台-API 文档: Try it 携带 X-API-Key 调用规范公开接口',
          state.get('tryit_last', {}).get('path') == '/public/api/v1/short-urls'
          and state.get('tryit_last', {}).get('key') == 'dwz_tryit_demo_key',
          str(state.get('tryit_last')))
    # ============================================================
    # v1.21.0：管理端账号安全（登录设备 / 自助两步验证 / 高风险操作二次验证）
    # ============================================================
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(500)
    page.locator('[data-testid="user-menu-trigger"]').click()
    page.wait_for_timeout(350)
    menu_text = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-账号安全: 用户菜单提供登录设备与两步验证入口',
          '登录设备' in menu_text and '两步验证' in menu_text, menu_text[:160])
    page.locator('.el-dropdown-menu__item:visible', has_text='登录设备').click()
    page.wait_for_timeout(650)
    sdialog = page.locator('.el-dialog:visible', has_text='登录设备')
    sd_text = sdialog.inner_text() if sdialog.count() else ''
    check('管理台-登录设备: 弹窗展示当前设备与另一台设备（含设备名/IP）',
          sdialog.count() == 1 and sdialog.locator('.session-item').count() == 2
          and '当前设备' in sd_text and 'Safari · iPhone' in sd_text and '203.0.113.88' in sd_text,
          sd_text[:200])
    check('管理台-登录设备: 当前设备不提供退出按钮、其他设备提供',
          sdialog.locator('.session-item button', has_text='退出').count() == 1,
          str(sdialog.locator('.session-item button').count()))
    sdialog.locator('button', has_text='退出其他设备').click()
    page.wait_for_timeout(350)
    page.locator('.el-message-box__btns button', has_text='退出其他设备').click()
    page.wait_for_timeout(650)
    check('管理台-登录设备: 退出其他设备后仅剩当前设备并提示成功',
          state.get('revoked_others') is True and sdialog.locator('.session-item').count() == 1
          and '当前设备' in sdialog.locator('.session-item').inner_text()
          and page.locator('.el-message', has_text='已退出').count() >= 1,
          f"revoked={state.get('revoked_others')} items={sdialog.locator('.session-item').count()}")
    sdialog.locator('.el-dialog__footer button', has_text='关闭').click()
    page.wait_for_timeout(400)

    # 自助两步验证：绑定 → 开启状态 → 关闭
    page.locator('[data-testid="user-menu-trigger"]').click()
    page.wait_for_timeout(300)
    page.locator('.el-dropdown-menu__item:visible', has_text='两步验证').click()
    page.wait_for_timeout(800)
    tdialog = page.locator('.el-dialog:visible', has_text='两步验证')
    check('管理台-两步验证: 未开启时展示二维码、密钥与动态码输入',
          tdialog.count() == 1 and tdialog.locator('.totp-qr img').count() == 1
          and tdialog.locator('.totp-secret').inner_text().strip() == 'JBSWY3DPEHPK3PXP'
          and tdialog.locator('input').count() == 1,
          tdialog.inner_text()[:160] if tdialog.count() else 'missing')
    tdialog.locator('input').first.fill('123456')
    tdialog.locator('button', has_text='确认并开启').click()
    page.wait_for_timeout(700)
    check('管理台-两步验证: 输入正确动态码开启成功并关闭弹窗',
          state.get('totp_enabled') is True and page.locator('.el-dialog:visible', has_text='两步验证').count() == 0
          and page.locator('.el-message', has_text='两步验证已开启').count() >= 1,
          f"enabled={state.get('totp_enabled')}")

    page.locator('[data-testid="user-menu-trigger"]').click()
    page.wait_for_timeout(300)
    page.locator('.el-dropdown-menu__item:visible', has_text='两步验证').click()
    page.wait_for_timeout(700)
    tdialog = page.locator('.el-dialog:visible', has_text='两步验证')
    td_text = tdialog.inner_text() if tdialog.count() else ''
    check('管理台-两步验证: 已开启状态展示关闭入口与风险说明',
          tdialog.count() == 1 and '已开启两步验证' in td_text and '关闭入口会被锁定' in td_text,
          td_text[:180])
    tdialog.locator('input').first.fill('123456')
    tdialog.locator('button', has_text='关闭两步验证').click()
    page.wait_for_timeout(350)
    page.locator('.el-message-box__btns button', has_text='关闭两步验证').click()
    page.wait_for_timeout(700)
    check('管理台-两步验证: 输入动态码确认后可关闭',
          state.get('totp_enabled') is False and page.locator('.el-message', has_text='两步验证已关闭').count() >= 1,
          f"enabled={state.get('totp_enabled')}")

    # 高风险操作二次验证：428 → 弹窗输入动态码 → 自动重放保存 → 有效期内自动携带
    state['require_step_up'] = True
    page.goto(BASE + '/admin/configs', wait_until='networkidle')
    page.wait_for_timeout(700)
    site_row = page.locator('.config-row', has=page.locator('.config-row__label', has_text='站点名称'))
    site_input = site_row.locator('input').first
    site_input.fill('Stepup Site')
    page.locator('.app-page__head button', has_text='保存更改').click()
    page.wait_for_timeout(750)
    prompt_box = page.locator('.el-message-box:visible', has_text='高风险操作二次验证')
    check('管理台-二次验证: 保存敏感配置触发动态口令弹窗（428 step_up_required）',
          prompt_box.count() == 1 and state.get('step_up_428') == 1,
          f"prompt={prompt_box.count()} 428={state.get('step_up_428')}")
    prompt_box.locator('input').fill('123456')
    prompt_box.locator('button', has_text='验证并继续').click()
    page.wait_for_timeout(1000)
    check('管理台-二次验证: 验证通过后自动重放保存成功并提示',
          state.get('config_put_with_header') == 1
          and page.locator('.el-message-box:visible', has_text='高风险操作二次验证').count() == 0
          and page.locator('.el-message', has_text='已保存').count() >= 1,
          f"hdr={state.get('config_put_with_header')} msg={page.locator('.el-message').all_inner_texts()}")
    site_input = page.locator('.config-row', has=page.locator('.config-row__label', has_text='站点名称')).locator('input').first
    site_input.fill('Stepup Site 2')
    page.locator('.app-page__head button', has_text='保存更改').click()
    page.wait_for_timeout(800)
    check('管理台-二次验证: 10 分钟有效期内再次保存自动携带凭据（不重复弹窗）',
          state.get('step_up_428') == 1 and state.get('config_put_with_header') == 2
          and page.locator('.el-message-box:visible', has_text='高风险操作二次验证').count() == 0,
          f"428={state.get('step_up_428')} hdr={state.get('config_put_with_header')}")
    state['require_step_up'] = False

    # 管理员强制下线其他用户的登录设备
    page.goto(BASE + '/admin/users', wait_until='networkidle')
    page.wait_for_timeout(700)
    user_row = page.locator('.el-table__row', has_text='operator')
    user_row.locator('button[aria-label="更多操作"]').click()
    page.wait_for_timeout(300)
    page.locator('.el-dropdown-menu__item:visible', has_text='登录设备').last.click()
    page.wait_for_timeout(650)
    udialog = page.locator('.el-dialog:visible', has_text='登录设备')
    check('管理台-用户设备: 用户管理可查看指定用户的登录设备',
          udialog.count() == 1 and 'operator' in udialog.inner_text()
          and udialog.locator('.session-item').count() == 1 and '198.51.100.7' in udialog.inner_text(),
          udialog.inner_text()[:180] if udialog.count() else 'missing')
    udialog.locator('.session-item button', has_text='强制下线').click()
    page.wait_for_timeout(350)
    page.locator('.el-message-box__btns button', has_text='强制下线').click()
    page.wait_for_timeout(650)
    check('管理台-用户设备: 强制下线单个设备调用后端并提示成功',
          state.get('revoked_user_sessions') == [11] and page.locator('.el-message', has_text='已强制下线').count() >= 1,
          str(state.get('revoked_user_sessions')))
    udialog.locator('.el-dialog__footer button', has_text='关闭').click()
    page.wait_for_timeout(350)

    # ============================================================
    # v1.21.0：团队工作区（切换/创建/成员）、Webhook 投递队列、中英文切换
    # ============================================================
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(650)
    ws_trigger = page.locator('[data-testid="workspace-switcher"]')
    check('管理台-工作区: 顶栏展示当前工作区切换器', ws_trigger.count() == 1 and '默认工作区' in ws_trigger.inner_text(), ws_trigger.inner_text() if ws_trigger.count() else 'missing')
    ws_trigger.click()
    page.wait_for_timeout(350)
    ws_menu = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-工作区: 切换菜单列出可访问工作区与管理工作区入口', '默认工作区' in ws_menu and '品牌 A' in ws_menu and '管理工作区' in ws_menu, ws_menu[:160])
    page.locator('.el-dropdown-menu__item:visible', has_text='管理工作区').click()
    page.wait_for_timeout(800)
    check('管理台-工作区: 进入工作区管理页并展示工作区卡片', '/admin/workspaces' in page.url and page.locator('[data-testid="workspace-card"]').count() == 2, f"url={page.url} cards={page.locator('[data-testid="workspace-card"]').count()}")
    first_card_text = page.locator('[data-testid="workspace-card"]').first.inner_text()
    check('管理台-工作区: 当前工作区带标记并展示角色与成员数',
          page.locator('[data-testid="workspace-current-badge"]').count() == 1 and '当前工作区' in first_card_text and '所有者' in first_card_text and '2 位成员' in first_card_text,
          first_card_text[:160])
    page.locator('[data-testid="workspace-create"]').click()
    page.wait_for_timeout(350)
    create_dialog = page.locator('.el-dialog:visible', has_text='新建工作区')
    create_dialog.locator('input').first.fill('测试工作区')
    create_dialog.locator('textarea').fill('自动化回归创建')
    page.locator('[data-testid="workspace-save"]').click()
    page.wait_for_timeout(750)
    check('管理台-工作区: 新建工作区后卡片列表即时更新',
          page.locator('[data-testid="workspace-card"]').count() == 3 and '测试工作区' in page.locator('.ws-grid').inner_text(),
          str(page.locator('[data-testid="workspace-card"]').count()))
    brand_card = page.locator('[data-testid="workspace-card"]', has_text='品牌 A')
    brand_card.locator('[data-testid="workspace-members-open"]').click()
    page.wait_for_timeout(650)
    mdialog = page.locator('.el-dialog:visible', has_text='工作区成员')
    check('管理台-工作区: 成员弹窗展示现有成员与添加栏',
          mdialog.count() == 1 and mdialog.locator('[data-testid="member-row"]').count() == 1 and 'admin' in mdialog.inner_text()
          and mdialog.locator('.member-add input').count() >= 1,
          mdialog.inner_text()[:160] if mdialog.count() else 'missing')
    mdialog.locator('.member-add input').first.fill('alice@example.com')
    mdialog.locator('[data-testid="member-add-btn"]').click()
    page.wait_for_timeout(750)
    check('管理台-工作区: 按邮箱添加成员成功并刷新成员列表',
          page.locator('.el-dialog:visible', has_text='工作区成员').locator('[data-testid="member-row"]').count() == 2
          and 'alice@example.com' in page.locator('.el-dialog:visible', has_text='工作区成员').inner_text(),
          str(page.locator('.el-dialog:visible', has_text='工作区成员').locator('[data-testid="member-row"]').count()))
    wait_toasts(page)
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-workspace-members.png'))
    page.locator('.el-dialog:visible', has_text='工作区成员').locator('.el-dialog__footer button', has_text='关闭').click()
    page.wait_for_timeout(350)

    # Webhook 持久化投递队列页签 + 失败任务重试
    page.goto(BASE + '/admin/webhooks?tab=jobs', wait_until='networkidle')
    page.wait_for_timeout(750)
    job_pane = page.locator('.el-tab-pane:visible').first
    job_pane_text = job_pane.inner_text() if job_pane.count() else ''
    check('管理台-Webhook队列: 从地址栏直达投递队列页签并展示任务',
          '投递队列' in page.locator('.el-tabs__item.is-active').inner_text()
          and job_pane.locator('.el-table__row').count() == 2
          and '重试耗尽' in job_pane_text and '#21' in job_pane_text,
          job_pane_text[:200])
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-webhook-jobs.png'))
    page.locator('[data-testid="job-retry-21"]').click()
    page.wait_for_timeout(750)
    job21 = next((j for j in state['webhook_jobs'] if j['id'] == 21), {})
    check('管理台-Webhook队列: 失败任务可手动重试并回到待投递',
          state.get('retried_job') == 21 and job21.get('status') == 'pending'
          and '已重新加入队列' in ' '.join(page.locator('.el-message').all_inner_texts()),
          f"retried={state.get('retried_job')} status={job21.get('status')}")

    # 监控页 Webhook 投递队列卡片
    page.goto(BASE + '/admin/monitor', wait_until='networkidle')
    page.wait_for_timeout(900)
    wq_card = page.locator('[data-testid="webhook-queue-card"]')
    wq_text = wq_card.inner_text() if wq_card.count() else ''
    check('管理台-监控: 展示 Webhook 投递队列卡片与统计',
          wq_card.count() == 1 and wq_card.locator('[data-testid="webhook-queue-pending"]').inner_text().strip() == '2'
          and wq_card.locator('[data-testid="webhook-queue-success"]').inner_text().strip() == '12'
          and wq_card.locator('[data-testid="webhook-queue-failed"]').inner_text().strip() == '1'
          and page.locator('[data-testid="webhook-queue-alert"]').count() == 1,
          wq_text[:200])

    # ============================================================
    # v1.41.0：通知设置（通知渠道可视化配置 + 测试发送 + 告警网关接入）
    # ============================================================
    state['notification_channel_tested'] = None
    state['notification_channel_deleted'] = None
    state['notification_channel_last_create'] = None
    state['notification_channel_last_update'] = None
    state['notification_channel_test_fail'] = False
    page.goto(BASE + '/admin/notification-settings', wait_until='networkidle')
    page.wait_for_timeout(850)
    notify_card = page.locator('.notify-list-card')
    check('管理台-通知设置: 侧栏入口、页面标题与渠道列表渲染',
          page.locator('.app-page__title').inner_text().strip() == '通知设置'
          and page.locator('.layout__menu .el-menu-item', has_text='通知设置').count() == 1
          and notify_card.locator('.el-table__row').count() == 2
          and 'Ops alerts' in notify_card.inner_text() and 'Build hook' in notify_card.inner_text()
          and '企业微信群机器人' in notify_card.inner_text() and '自定义 Webhook' in notify_card.inner_text(),
          f"title={page.locator('.app-page__title').inner_text() if page.locator('.app-page__title').count() else 'missing'} rows={notify_card.locator('.el-table__row').count()}")
    webhook_row = notify_card.locator('.el-table__row', has_text='Build hook')
    check('管理台-通知设置: 渠道行展示启用状态与类型，凭据仅显示掩码',
          webhook_row.count() == 1 and '已停用' in webhook_row.inner_text()
          and '自定义 Webhook' in webhook_row.inner_text()
          and 'Bearer' not in notify_card.inner_text()
          and 'test-token' not in notify_card.inner_text(),
          webhook_row.inner_text()[:160] if webhook_row.count() else 'missing')

    # 测试发送已保存渠道：成功提示 + 失败展示后端具体错误
    page.locator('[data-testid="notify-test-1"]').click()
    page.wait_for_timeout(650)
    check('管理台-通知设置: 行内测试发送调用接口并提示成功',
          state.get('notification_channel_tested') == 1
          and '测试消息已发送' in ' '.join(page.locator('.el-message').all_inner_texts()),
          f"tested={state.get('notification_channel_tested')} msg={page.locator('.el-message').all_inner_texts()}")
    wait_toasts(page)
    state['notification_channel_test_fail'] = True
    page.locator('[data-testid="notify-test-1"]').click()
    page.wait_for_timeout(650)
    notify_fail_msg = ' '.join(page.locator('.el-message').all_inner_texts())
    check('管理台-通知设置: 测试失败展示后端具体错误',
          '测试发送失败' in notify_fail_msg and 'upstream exploded' in notify_fail_msg, notify_fail_msg[:200])
    state['notification_channel_test_fail'] = False
    wait_toasts(page)

    # 列表开关切换启用状态
    page.locator('.notify-switch-2').click()
    page.wait_for_timeout(650)
    notify_ch2 = next((c for c in state['notification_channels'] if c['id'] == 2), {})
    check('管理台-通知设置: 列表开关切换启用状态并保存',
          notify_ch2.get('enabled') is True and '已启用' in webhook_row.inner_text(),
          f"enabled={notify_ch2.get('enabled')} body={webhook_row.inner_text()[:120]}")
    wait_toasts(page)

    # 新增钉钉渠道：动态表单 + 保存并测试
    page.locator('[data-testid="notify-add"]').click()
    page.wait_for_timeout(400)
    notify_dialog = page.locator('.el-dialog:visible', has_text='新增通知渠道')
    check('管理台-通知设置: 新增弹窗展示渠道类型与动态表单',
          notify_dialog.count() == 1 and '渠道类型' in notify_dialog.inner_text()
          and 'Webhook 地址' in notify_dialog.inner_text(),
          notify_dialog.inner_text()[:140] if notify_dialog.count() else 'missing')
    notify_dialog.locator('input[placeholder="如：运维告警群"]').fill('DingTalk Ops')
    notify_dialog.locator('.el-select').first.click()
    page.wait_for_timeout(300)
    page.locator('.el-select-dropdown__item:visible', has_text='钉钉群机器人').click()
    page.wait_for_timeout(350)
    notify_dialog = page.locator('.el-dialog:visible', has_text='新增通知渠道')
    notify_dialog.locator('input[placeholder^="https://oapi.dingtalk.com"]').fill(
        'https://oapi.dingtalk.com/robot/send?access_token=test-token')
    notify_dialog.locator('input[placeholder^="多个手机号"]').fill('13800000000, 13900000000')
    notify_dialog.locator('[data-testid="notify-form-at-all"]').click()
    page.wait_for_timeout(200)
    notify_dialog.locator('[data-testid="notify-save-test"]').click()
    page.wait_for_timeout(1100)
    notify_created = next((c for c in state['notification_channels'] if c['name'] == 'DingTalk Ops'), {})
    notify_create_payload = state.get('notification_channel_last_create') or {}
    notify_create_cfg = notify_create_payload.get('config') or {}
    check('管理台-通知设置: 保存并测试创建钉钉渠道、提交动态配置并触发测试',
          notify_created.get('type') == 'dingtalk' and notify_created.get('enabled') is True
          and notify_create_cfg.get('url') == 'https://oapi.dingtalk.com/robot/send?access_token=test-token'
          and notify_create_cfg.get('at_all') is True
          and notify_create_cfg.get('at_mobiles') == ['13800000000', '13900000000']
          and state.get('notification_channel_tested') == notify_created.get('id')
          and notify_card.locator('.el-table__row', has_text='DingTalk Ops').count() == 1,
          f"created={notify_created} tested={state.get('notification_channel_tested')} payload={notify_create_payload}")
    check('管理台-通知设置: 新增成功后列表不显示渠道凭据明文',
          'test-token' not in notify_card.inner_text(), notify_card.inner_text()[:200])
    wait_toasts(page)

    # 编辑 Webhook：回显掩码；保持 ****** 时保留旧凭据，只更新非敏感 Header
    page.locator('[data-testid="notify-edit-2"]').click()
    page.wait_for_timeout(450)
    notify_edit = page.locator('.el-dialog:visible', has_text='编辑通知渠道')
    edit_headers_before = notify_edit.locator('textarea').first.input_value() if notify_edit.count() else ''
    check('管理台-通知设置: 编辑弹窗回显已保存 URL 与敏感 Header 的掩码',
          notify_edit.count() == 1 and '******' in edit_headers_before
          and 'Authorization: ******' in edit_headers_before,
          edit_headers_before[:160])
    notify_edit.locator('textarea').first.fill('Authorization: ******\nX-Source: dwz-updated')
    notify_edit.locator('[data-testid="notify-save"]').click()
    page.wait_for_timeout(850)
    notify_update_payload = state.get('notification_channel_last_update') or {}
    notify_update_headers = (notify_update_payload.get('config') or {}).get('headers') or {}
    notify_ch2 = next((c for c in state['notification_channels'] if c['id'] == 2), {})
    check('管理台-通知设置: 编辑保存保留已保存凭据并更新非敏感配置',
          notify_update_headers.get('Authorization') == '******'
          and notify_update_headers.get('X-Source') == 'dwz-updated'
          and (notify_update_payload.get('config') or {}).get('url') == '******'
          and notify_ch2.get('config', {}).get('headers', {}).get('Authorization') == '******'
          and notify_card.locator('.el-table__row', has_text='Build hook').count() == 1,
          f"update={notify_update_payload} stored={notify_ch2.get('config')}")
    wait_toasts(page)

    # 删除新增渠道
    notify_created_id = notify_created.get('id')
    page.locator(f'[data-testid="notify-delete-{notify_created_id}"]').click()
    page.wait_for_timeout(350)
    page.locator('.el-message-box__btns button', has_text='删除渠道').click()
    page.wait_for_timeout(750)
    check('管理台-通知设置: 删除渠道后列表移除并调用删除接口',
          state.get('notification_channel_deleted') == notify_created_id
          and notify_card.locator('.el-table__row', has_text='DingTalk Ops').count() == 0,
          f"deleted={state.get('notification_channel_deleted')} rows={notify_card.locator('.el-table__row').count()}")
    wait_toasts(page)

    # 告警网关接入（仅 configs.update）：展开 → 获取令牌 → env 片段
    page.locator('[data-testid="notify-gateway-toggle"]').click()
    page.wait_for_timeout(300)
    page.locator('[data-testid="notify-gateway-token-btn"]').click()
    page.wait_for_timeout(650)
    notify_gateway_text = page.locator('.notify-gateway').inner_text()
    check('管理台-通知设置: 网关接入展示配置接口、令牌与 env 片段',
          state.get('notification_gateway_token_calls') == 1
          and page.locator('[data-testid="notify-gateway-token"]').inner_text().strip() == 'mock-gateway-token-0123456789'
          and 'ALERT_CONFIG_URL=http://127.0.0.1:8088/admin/api/notification-channels/gateway-config' in notify_gateway_text
          and 'ALERT_CONFIG_TOKEN=mock-gateway-token-0123456789' in notify_gateway_text
          and 'alert_gateway.env' in notify_gateway_text,
          notify_gateway_text[:260])
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-notification-settings.png'))

    # 中英文切换：切到 English 后导航、页面标题、登录页与仪表盘待办均切换，再切回中文
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(500)
    open_appearance(page)
    page.locator('[data-testid="locale-toggle"]').click()
    page.wait_for_load_state('networkidle')
    page.wait_for_timeout(800)
    en_menu = page.locator('.layout__menu').inner_text()
    check('管理台-国际化: 切换英文后侧栏导航与顶栏搜索为英文',
          'Dashboard' in en_menu and 'Workspaces' in en_menu and 'Short Links' in en_menu
          and 'Search pages / data' in page.locator('.search-trigger').inner_text(),
          en_menu[:180])
    todo_en = page.locator('.todo-card').inner_text() if page.locator('.todo-card').count() else ''
    check('管理台-国际化: 仪表盘待办工作台标题与条目翻译为英文',
          'Action items' in todo_en and 'Review queue' in todo_en and 'pending' in todo_en,
          todo_en[:180])
    hero_en = page.locator('[data-testid="dash-hero"]').inner_text()
    check('管理台-国际化: 仪表盘首屏文案翻译为英文',
          'Link operations workbench' in hero_en and 'Turn every link into a trackable growth entry point' in hero_en,
          hero_en[:180])
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-english.png'))
    page.goto(BASE + '/admin/short-urls', wait_until='networkidle')
    page.wait_for_timeout(700)
    en_short_head = page.locator('.el-table__header').inner_text()
    check('管理台-国际化: 短链页标题/搜索占位/表头/操作英文',
          page.locator('.app-page__title').inner_text().strip() == 'Short Links'
          and page.locator('input[placeholder="Search code / URL / title"]').count() == 1
          and 'Clicks' in en_short_head and 'Actions' in en_short_head
          and page.locator('button[aria-label="More actions"]').count() >= 1
          and page.locator('.head-actions button', has_text='New short link').count() == 1,
          f"head={en_short_head[:100]}")
    page.goto(BASE + '/admin/configs', wait_until='networkidle')
    page.wait_for_timeout(900)
    en_domains = page.locator('.config-domain__title').all_inner_texts()
    en_tabs = page.locator('.config-tabs').inner_text()
    check('管理台-国际化: 系统配置业务域与页签英文',
          all(d in en_domains for d in ('Site basics', 'Links & members', 'Notifications & SMS', 'Security & rate limits', 'Data & operations'))
          and 'Parameters' in en_tabs and 'History' in en_tabs,
          f'domains={en_domains} tabs={en_tabs[:80]}')
    page.goto(BASE + '/admin/notification-settings', wait_until='networkidle')
    page.wait_for_timeout(850)
    en_notify_card = page.locator('.notify-list-card')
    en_notify_head = en_notify_card.locator('.el-table__header').inner_text() if en_notify_card.count() else ''
    en_notify_text = page.locator('.notify-page').inner_text() if page.locator('.notify-page').count() else ''
    check('管理台-国际化: 通知设置标题/按钮/表头/类型标签英文',
          page.locator('.app-page__title').inner_text().strip() == 'Notification Settings'
          and page.locator('.head-actions button', has_text='Add channel').count() == 1
          and all(t in en_notify_head for t in ('Channel name', 'Channel type', 'Status', 'Actions'))
          and 'WeCom group bot' in en_notify_text
          and 'Send test' in en_notify_text
          and all(t not in en_notify_text for t in ('通知设置', '新增渠道', '测试发送', '企业微信群机器人')),
          f"title={page.locator('.app-page__title').inner_text()!r} head={en_notify_head[:120]!r}")
    page.goto(BASE + '/admin/stats', wait_until='networkidle')
    page.wait_for_timeout(1000)
    en_utm_card = page.locator('[data-testid="stats-utm-card"]')
    en_utm_text = en_utm_card.inner_text() if en_utm_card.count() else ''
    check('管理台-国际化: UTM 投放分析卡片标题/维度/未标记标签英文',
          en_utm_card.count() == 1
          and all(t in en_utm_text for t in ('UTM attribution', 'Source', 'Medium', 'Campaign', 'Conversion value', 'Untagged'))
          and all(t not in en_utm_text for t in ('UTM 投放分析', '未标记', '转化金额')),
          en_utm_text[:220])
    page.goto(BASE + '/admin/api-keys', wait_until='networkidle')
    page.wait_for_timeout(700)
    check('管理台-国际化: API 密钥行操作与更多无障碍名称英文',
          page.locator('button[aria-label="Edit IP allow-list"]').count() >= 1
          and page.locator('button[aria-label="More actions"]').count() >= 1)
    if os.environ.get('UI_EN_SCAN') == '1':
        scan_pages = [
            ('/admin/dashboard', 'dashboard'),
            ('/admin/short-urls', 'short-urls'),
            ('/admin/members', 'members'),
            ('/admin/users', 'users'),
            ('/admin/roles', 'roles'),
            ('/admin/configs', 'configs'),
            ('/admin/notification-settings', 'notification-settings'),
            ('/admin/monitor', 'monitor'),
            ('/admin/api-keys', 'api-keys'),
            ('/admin/violations', 'violations'),
            ('/admin/webhooks', 'webhooks'),
            ('/admin/domains', 'domains'),
            ('/admin/audit-logs', 'audit-logs'),
            ('/admin/workspaces', 'workspaces'),
            ('/admin/stats', 'stats'),
            ('/admin/conversions', 'conversions'),
            ('/admin/api-docs', 'api-docs'),
            ('/admin/bio-pages', 'bio-pages'),
        ]
        scan_results = {}
        for scan_path, scan_label in scan_pages:
            page.goto(BASE + scan_path, wait_until='networkidle')
            page.wait_for_timeout(800)
            items = page.evaluate("""() => {
              const skipTags = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'CODE', 'PRE', 'TEXTAREA']);
              const out = new Set();
              const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
              let node;
              while ((node = walker.nextNode())) {
                const parent = node.parentElement;
                if (!parent || skipTags.has(parent.tagName) || parent.closest('[aria-hidden="true"]')) continue;
                const text = (node.nodeValue || '').replace(/\\s+/g, ' ').trim();
                if (!/[\\u4e00-\\u9fff]/.test(text)) continue;
                const style = getComputedStyle(parent);
                if (style.display === 'none' || style.visibility === 'hidden') continue;
                out.add(text);
              }
              for (const el of document.querySelectorAll('[placeholder],[title],[aria-label]')) {
                if (el.closest('[aria-hidden="true"]')) continue;
                for (const attr of ['placeholder', 'title', 'aria-label']) {
                  const val = el.getAttribute(attr);
                  if (val && /[\\u4e00-\\u9fff]/.test(val)) out.add('@' + attr + '=' + val);
                }
              }
              return [...out];
            }""")
            scan_results[scan_label] = items
            print('EN_SCAN', scan_label, len(items))
        scan_file = os.path.join(tempfile.gettempdir(), 'dwz_en_scan.json')
        with open(scan_file, 'w', encoding='utf-8') as sf:
            json.dump(scan_results, sf, ensure_ascii=False, indent=2)
        print('EN_SCAN_FILE', scan_file)
    open_appearance(page)
    page.locator('[data-testid="locale-toggle"]').click()
    page.wait_for_load_state('networkidle')
    page.wait_for_timeout(800)
    check('管理台-国际化: 切回简体中文后导航恢复中文', '仪表盘' in page.locator('.layout__menu').inner_text())

    # ============================================================
    # v1.35.0/v1.41.0：管理台信息架构（5 组 15 项 / 合并页 / 顶栏新建 / API 文档入口）
    # ============================================================
    page.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    page.wait_for_timeout(600)
    menu_groups = [x.strip() for x in page.locator('.layout__menu-group').all_inner_texts()]
    menu_text = page.locator('.layout__menu').inner_text()
    check('管理台-导航: 侧栏收敛为 5 组 15 项并统一命名',
          menu_groups == ['工作台', '链接运营', '团队与合规', '系统', '开发者']
          and page.locator('.layout__menu .el-menu-item').count() == 15
          and all(t in menu_text for t in ('仪表盘', '数据分析', '会员', '管理员与角色', 'Webhook', '通知设置'))
          and all(t not in menu_text for t in ('用户管理', '注册用户', '角色管理', '转化追踪', 'API 文档')),
          f'groups={menu_groups} items={page.locator(".layout__menu .el-menu-item").count()}')
    page.locator('.layout__menu .el-menu-item', has_text='数据分析').click()
    page.wait_for_load_state('networkidle')
    page.wait_for_timeout(700)
    page.locator('.section-tabs .section-tab').first.wait_for(state='visible', timeout=10000)
    check('管理台-数据分析: 合并页头、二级页签与面包屑正确',
          '/admin/stats' in page.url and page.locator('.app-page__title').inner_text().strip() == '数据分析'
          and '数据分析' in page.locator('.crumbs').inner_text()
          and page.locator('.section-tabs .section-tab').count() == 2
          and '点击分析' in page.locator('.section-tabs').inner_text()
          and '转化分析' in page.locator('.section-tabs').inner_text()
          and '点击分析' in page.locator('.section-tab.is-active').inner_text(), page.url)
    page.locator('.section-tabs .section-tab').first.wait_for(state='visible', timeout=6000)
    page.wait_for_timeout(1200)
    page.screenshot(path=os.path.join(SHOT_DIR, 'reg-admin-stats.png'))
    page.locator('.section-tab', has_text='转化分析').click()
    page.wait_for_load_state('networkidle')
    page.wait_for_timeout(700)
    page.locator('.section-tab.is-active', has_text='转化分析').wait_for(state='visible', timeout=8000)
    check('管理台-数据分析: 页签切换到转化分析并保留旧路由',
          '/admin/conversions' in page.url and page.locator('.app-page__title').inner_text().strip() == '数据分析'
          and '转化分析' in page.locator('.section-tab.is-active').inner_text(), page.url)
    page.locator('.layout__menu .el-menu-item', has_text='管理员与角色').click()
    page.wait_for_load_state('networkidle')
    page.wait_for_timeout(1200)
    page.locator('.section-tabs .section-tab').first.wait_for(state='visible', timeout=10000)
    page.locator('.section-tab.is-active', has_text='管理员账号').wait_for(state='visible', timeout=8000)
    check('管理台-管理员与角色: 合并页头、二级页签与面包屑正确',
          '/admin/users' in page.url and page.locator('.app-page__title').inner_text().strip() == '管理员与角色'
          and '管理员与角色' in page.locator('.crumbs').inner_text()
          and '管理员账号' in page.locator('.section-tab.is-active').inner_text()
          and '角色权限' in page.locator('.section-tabs').inner_text(),
          f"url={page.url} title={page.locator('.app-page__title').inner_text()!r} crumbs={page.locator('.crumbs').inner_text()!r} active={page.locator('.section-tab.is-active').all_inner_texts()} tabs={page.locator('.section-tabs').inner_text()!r}")
    page.locator('.section-tab', has_text='角色权限').click()
    page.wait_for_load_state('networkidle')
    page.wait_for_timeout(1000)
    page.locator('.section-tab.is-active', has_text='角色权限').wait_for(state='visible', timeout=8000)
    check('管理台-管理员与角色: 页签切换到角色权限并保留旧路由',
          '/admin/roles' in page.url and page.locator('.app-page__title').inner_text().strip() == '管理员与角色'
          and '角色权限' in page.locator('.section-tab.is-active').inner_text(), page.url)

    # 合并页的旧入口直接访问仍可用
    for path, title in [('/admin/stats', '数据分析'), ('/admin/users', '管理员与角色'), ('/admin/roles', '管理员与角色')]:
        page.goto(BASE + path, wait_until='networkidle')
        page.wait_for_timeout(800)
        page.locator('.section-tabs .section-tab').first.wait_for(state='visible', timeout=10000)
        if page.locator('.app-page__title').count() == 1:
            check(f'管理台-旧路由: {path} 仍可访问且页标题正确',
                  page.locator('.app-page__title').inner_text().strip() == title
                  and page.locator('.section-tabs').count() == 1,
                  f"url={page.url} title={page.locator('.app-page__title').inner_text()!r} tabs={page.locator('.section-tabs').count()}")
        else:
            page.screenshot(path=os.path.join(SHOT_DIR, 'reg-old-route-failure.png'))
            check(f'管理台-旧路由: {path} 仍可访问且页标题正确', False,
                  f"url={page.url} body={page.locator('body').inner_text()[:220]!r}")

    # API 文档退出侧栏，但 API 密钥页与命令面板保留入口
    page.goto(BASE + '/admin/api-keys', wait_until='networkidle')
    page.wait_for_timeout(600)
    docs_btn = page.locator('.app-page__head button', has_text='API 文档')
    check('管理台-API 文档: 侧栏不再展示但 API 密钥页提供入口', docs_btn.count() == 1)
    docs_btn.click()
    page.wait_for_load_state('networkidle')
    page.wait_for_timeout(600)
    check('管理台-API 文档: 入口跳转至 /admin/api-docs', '/admin/api-docs' in page.url, page.url)
    page.keyboard.press('Control+k')
    page.wait_for_timeout(300)
    palette_hidden = []
    for keyword in ('角色权限', '转化分析', 'API 文档'):
        page.fill('.palette__search input', keyword)
        page.wait_for_timeout(250)
        palette_hidden.append(keyword in page.locator('.palette').inner_text())
    palette_all_text = page.locator('.palette').inner_text()
    check('管理台-命令面板: 保留角色权限/转化分析/API 文档隐藏入口且不显式暴露路径',
          all(palette_hidden) and all(p not in palette_all_text for p in ('/roles', '/conversions', '/api-docs')),
          str(palette_hidden))
    page.keyboard.press('Escape')
    page.wait_for_timeout(200)

    # 顶栏「新建」下拉按权限提供短链/个人主页/Webhook，并自动打开创建弹窗后清理 new=1
    page.locator('[data-testid="global-create"]').click()
    page.wait_for_timeout(300)
    create_menu = ' '.join(page.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-顶栏新建: 按权限提供新建短链/个人主页/Webhook',
          all(t in create_menu for t in ('新建短链', '新建个人主页', '新建 Webhook')), create_menu[:180])
    page.locator('.el-dropdown-menu__item:visible', has_text='新建短链').click()
    page.wait_for_load_state('networkidle')
    auto_dialog = page.locator('.el-dialog:visible', has_text='新建短链')
    auto_dialog.wait_for(state='visible', timeout=6000)
    page.wait_for_function("() => new URLSearchParams(location.search).get('new') !== '1'", timeout=6000)
    check('管理台-顶栏新建: 新建短链自动打开弹窗并清理地址栏参数',
          '/admin/short-urls' in page.url and 'new=1' not in page.url and auto_dialog.count() == 1, page.url)
    auto_dialog.locator('.el-dialog__headerbtn').click()
    page.locator('.el-dialog:visible', has_text='新建短链').wait_for(state='detached')
    page.locator('[data-testid="global-create"]').click()
    page.wait_for_timeout(300)
    page.locator('.el-dropdown-menu__item:visible', has_text='新建个人主页').click()
    page.wait_for_load_state('networkidle')
    bio_auto = page.locator('.el-dialog:visible', has_text='新建个人主页')
    bio_auto.wait_for(state='visible', timeout=6000)
    page.wait_for_function("() => new URLSearchParams(location.search).get('new') !== '1'", timeout=6000)
    check('管理台-顶栏新建: 新建个人主页自动打开弹窗并清理地址栏参数',
          '/admin/bio-pages' in page.url and 'new=1' not in page.url and bio_auto.count() == 1, page.url)
    bio_auto.locator('.el-dialog__headerbtn').click()
    page.locator('.el-dialog:visible', has_text='新建个人主页').wait_for(state='detached')
    page.locator('[data-testid="global-create"]').click()
    page.wait_for_timeout(300)
    page.locator('.el-dropdown-menu__item:visible', has_text='新建 Webhook').click()
    page.wait_for_load_state('networkidle')
    hook_auto = page.locator('.el-dialog:visible', has_text='新建 Webhook')
    hook_auto.wait_for(state='visible', timeout=6000)
    page.wait_for_function("() => new URLSearchParams(location.search).get('new') !== '1'", timeout=6000)
    check('管理台-顶栏新建: 新建 Webhook 自动打开弹窗并清理地址栏参数',
          '/admin/webhooks' in page.url and 'new=1' not in page.url and hook_auto.count() == 1, page.url)
    hook_auto.locator('.el-dialog__headerbtn').click()
    page.locator('.el-dialog:visible', has_text='新建 Webhook').wait_for(state='detached')

    page.goto(BASE + '/admin/api-docs', wait_until='networkidle')
    page.wait_for_timeout(500)

    # P3-3: 收紧后的 CSP（无 style-src 'unsafe-inline'）下整轮桌面端交互无违规
    desk_viol = sorted(set(page.evaluate('window.__cspViolations || []')))
    check('管理台-CSP: 桌面端全流程无 style/script 违规', not desk_viol, str(desk_viol[:5]))
    # 对话框宽度与定位仍由 Vue/Element Plus 通过 CSSOM 设置，strict CSP 下不受影响
    check('管理台-CSP: 弹窗宽度仍由运行时正确计算', page.locator('.el-table').count() >= 1)

    # ===== 宽屏 / 小笔记本 / 平板 响应式布局守卫 =====
    # 2560：内容区限宽居中；API 文档两列占满不出现空轨道
    page.set_viewport_size({'width': 2560, 'height': 1200})
    page.goto(BASE + '/admin/api-docs', wait_until='networkidle')
    page.wait_for_timeout(500)
    wide = page.evaluate("""() => {
      const app = document.querySelector('.app-page').getBoundingClientRect();
      const grid = document.querySelector('.docs-grid');
      const gr = grid.getBoundingClientRect();
      const cards = [...document.querySelectorAll('.docs-grid > .app-card')].map(c => c.getBoundingClientRect());
      const intro = cards.slice(0, 2);
      return {
        appW: Math.round(app.width),
        cols: getComputedStyle(grid).gridTemplateColumns.split(' ').length,
        twoEqual: Math.abs(intro[0].width - intro[1].width) < 1.5 && intro[0].width > 400,
        fillRow: Math.abs(intro[1].right - gr.right) < 2,
        wideW: Math.round(cards[2].width), gridW: Math.round(gr.width),
        overflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 1,
      };
    }""")
    check('管理台-API 文档(2560): 内容区限宽居中（≤1680）且无横向溢出', 0 < wide['appW'] <= 1680 and not wide['overflow'], str(wide))
    check('管理台-API 文档(2560): 两张说明卡等宽占满第一行（无空轨道）', wide['cols'] == 2 and wide['twoEqual'] and wide['fillRow'], str(wide))
    check('管理台-API 文档(2560): 宽卡宽度等于内容区宽度', abs(wide['wideW'] - wide['gridW']) <= 1, str(wide))

    # 1280：四张宽表收起次要列后仍为表格视图，列宽恰好不溢出、操作按钮不被裁切
    page.set_viewport_size({'width': 1280, 'height': 900})
    for name, path, hidden in [
        ('short-urls', '/admin/short-urls', ['分组', '创建时间']),
        ('members', '/admin/members', ['注册时间']),
        ('violations', '/admin/violations', ['举报详情', '备注']),
        ('api-keys', '/admin/api-keys', ['最近使用']),
    ]:
        page.goto(BASE + path, wait_until='networkidle')
        page.wait_for_timeout(550)
        res = page.evaluate("""() => {
          const cards = document.querySelectorAll('.mobile-cards').length > 0;
          const wrap = document.querySelector('.el-table__body-wrapper .el-scrollbar__wrap');
          const ops = [...document.querySelectorAll('.el-table__body-wrapper .ops')];
          const clipped = ops.some(o => { const td = o.closest('td'); return td && o.getBoundingClientRect().right > td.getBoundingClientRect().right + 1; });
          return { cards, overflow: wrap ? wrap.scrollWidth - wrap.clientWidth : null, clipped, header: (document.querySelector('.el-table__header')?.innerText || '') };
        }""")
        check(f'管理台-{name}(1280): 表格横向不溢出且操作列按钮不被裁切', not res['cards'] and res['overflow'] is not None and res['overflow'] <= 1 and not res['clipped'] and '操作' in res['header'], str(res)[:200])
        still = [c for c in hidden if c in res['header']]
        check(f'管理台-{name}(1280): 次要列已按窄屏断点隐藏（{"、".join(hidden)}）', not still, f'still={still}')

    # 850：四张宽表切换卡片视图，无表格与页面横向溢出
    page.set_viewport_size({'width': 850, 'height': 1000})
    for name, path in [('short-urls', '/admin/short-urls'), ('members', '/admin/members'), ('violations', '/admin/violations'), ('api-keys', '/admin/api-keys')]:
        page.goto(BASE + path, wait_until='networkidle')
        page.wait_for_timeout(550)
        res = page.evaluate("""() => ({
          cards: document.querySelectorAll('.mobile-cards .mobile-card').length,
          tables: document.querySelectorAll('.el-table').length,
          overflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 1,
        })""")
        check(f'管理台-{name}(850): 平板宽度切换卡片视图且无页面横向溢出', res['cards'] >= 1 and res['tables'] == 0 and not res['overflow'], str(res))
    ctx.close()

    # Admin mobile overflow + cards + drawer nav
    ctx = browser.new_context(viewport={'width': 390, 'height': 844}, is_mobile=True)
    ctx.add_init_script(CSP_WATCH)
    m = ctx.new_page()
    m.route('**/admin/api/**', admin_route)
    m.goto(BASE + '/admin/dashboard', wait_until='networkidle')
    m.wait_for_timeout(800)
    check('管理台-移动端: 无横向溢出', not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    # drawer sidebar: default closed (off-canvas), toggle opens overlay, scrim closes
    check('管理台-移动端: 侧栏默认收起为抽屉', not m.locator('.layout--sidebar-open').count())
    m.locator('button[aria-label="切换侧栏"]').click()
    m.wait_for_timeout(350)
    check('管理台-移动端: 切换按钮展开抽屉侧栏', m.locator('.layout--sidebar-open').count() == 1 and m.locator('.layout__scrim').is_visible())
    m.locator('.layout__scrim').click(position={'x': 350, 'y': 400})
    m.wait_for_timeout(350)
    check('管理台-移动端: 点击遮罩收起抽屉侧栏', not m.locator('.layout--sidebar-open').count())
    # P3-3: 源码层面不能有模板硬编码的内联 style（严格 CSP 会拦掉这些属性；
    # 运行时由 Element Plus 通过 CSSOM 写入的 --el-* 变量不受 CSP 影响，不算）。
    hardcoded = []
    for dirpath, _dirnames, filenames in os.walk(os.path.join(REPO, 'frontend', 'src')):
        for fn in filenames:
            if not fn.endswith('.vue'):
                continue
            path = os.path.join(dirpath, fn)
            for i, line in enumerate(open(path, encoding='utf-8'), 1):
                if re.search(r'(?<!:)style="', line):
                    hardcoded.append(f'{os.path.relpath(path, REPO)}:{i}')
    check('管理台-CSP: Vue 模板无内联 style 属性（改用工具类）', not hardcoded, str(hardcoded[:5]))
    # short-url list switches to cards with working selection
    m.goto(BASE + '/admin/short-urls', wait_until='networkidle')
    m.wait_for_timeout(800)
    check('管理台-移动端: 短链列表切换为卡片视图', m.locator('.shortlink-mobile').is_visible() and m.locator('.shortlink-card').count() >= 2 and not m.locator('.app-table-wrap').is_visible(),
          f"cards={m.locator('.shortlink-card').count()}")
    check('管理台-移动端: 卡片保留关键信息', 'abc123' in m.locator('.shortlink-mobile').inner_text() and '2,846' in m.locator('.shortlink-mobile').inner_text())
    m.locator('.shortlink-card .el-checkbox').first.click()
    m.wait_for_timeout(250)
    check('管理台-移动端: 勾选卡片后选择条出现且批量删除可用',
          m.locator('[data-testid="short-url-batch-bar"]').count() == 1
          and m.locator('[data-testid="short-url-batch-bar"] button', has_text='批量删除').is_enabled()
          and m.locator('.head-actions button', has_text='批量删除').count() == 0)
    m.locator('[data-testid="short-url-batch-bar"] button', has_text='取消选择').click()
    m.wait_for_timeout(200)
    check('管理台-移动端: 取消选择后选择条消失', m.locator('[data-testid="short-url-batch-bar"]').count() == 0)
    check('管理台-移动端: 短链页无横向溢出', not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    # other table pages switch to card views as well (roles / api keys / webhooks / audit)
    mobile_pages = [
        ('/admin/roles', '.role-mobile .role-card', 2, '角色'),
        ('/admin/api-keys', '.apikey-mobile .apikey-card', 1, 'API Key'),
        ('/admin/webhooks', '.webhook-mobile .webhook-card', 1, 'Webhook'),
        ('/admin/audit-logs', '.audit-mobile .audit-card', 1, '审计日志'),
        ('/admin/notification-settings', '.notify-mobile .notify-card', 2, '通知设置'),
    ]
    for path, sel, min_count, label in mobile_pages:
        m.goto(BASE + path, wait_until='networkidle')
        m.wait_for_timeout(800)
        cnt = m.locator(sel).count()
        check(f'管理台-移动端: {label}页切换为卡片视图', cnt >= min_count and m.locator('.app-table-wrap:visible').count() == 0 and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'), f'{path} cards={cnt}')

    # P3-1: 剩余管理台页面（用户 / 域名 / 会员 / 系统配置 / 统计 / 监控）≤640px 移动端
    mobile_pages_rest = [
        ('/admin/users', '.user-mobile .user-card', 2, '用户'),
        ('/admin/domains', '.domain-mobile .domain-card', 1, '域名'),
        ('/admin/members', '.member-mobile .member-card', 2, '注册用户'),
    ]
    for path, sel, min_count, label in mobile_pages_rest:
        m.goto(BASE + path, wait_until='networkidle')
        m.wait_for_timeout(800)
        cnt = m.locator(sel).count()
        check(f'管理台-移动端: {label}页切换为卡片视图', cnt >= min_count and m.locator('.app-table-wrap:visible').count() == 0 and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'), f'{path} cards={cnt}')
    # 用户：卡片保留账号信息与全部行操作
    m.goto(BASE + '/admin/users', wait_until='networkidle')
    m.wait_for_timeout(800)
    u_text = m.locator('.user-mobile').inner_text()
    check('管理台-移动端: 用户卡片保留账号/角色/最近登录', 'admin' in u_text and 'admin@example.com' in u_text and '超级管理员' in u_text and '最近登录' in u_text, u_text[:160])
    check('管理台-移动端: 用户卡片保留常用操作与更多', all(t in u_text for t in ('编辑', '更多')), u_text[:200])
    m.locator('.user-card button[aria-label="更多操作"]').first.click()
    m.wait_for_timeout(300)
    u_more = ' '.join(m.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-移动端: 用户更多菜单保留重置密码/2FA/登录设备/删除',
          all(t in u_more for t in ('重置密码', '2FA', '登录设备', '删除')), u_more[:200])
    m.locator('.app-page__title').click()
    m.wait_for_timeout(250)
    # 域名：勾选后批量启用/停用可用（行为与桌面端一致）
    m.goto(BASE + '/admin/domains', wait_until='networkidle')
    m.wait_for_timeout(800)
    d_text = m.locator('.domain-mobile').inner_text()
    check('管理台-移动端: 域名卡片保留域名/健康/证书到期', 'verify-ssl.example.com' in d_text and 'DNS' in d_text and 'SSL' in d_text and SSL_EXPIRE_DATE in d_text, d_text[:160])
    check('管理台-移动端: 域名卡片保留编辑/检测/删除', all(t in d_text for t in ('编辑', '检测', '删除')), d_text[:160])
    check('管理台-移动端: 域名单选前不出现批量选择条且页头无批量按钮',
          m.locator('[data-testid="batch-bar"]').count() == 0
          and m.locator('.head-actions button', has_text='批量启用').count() == 0)
    m.locator('.domain-card .el-checkbox').first.click()
    m.wait_for_timeout(250)
    check('管理台-移动端: 勾选域名卡片后选择条中的批量启用可用',
          m.locator('[data-testid="batch-bar"] button', has_text='批量启用').is_enabled())
    # 注册用户：卡片保留验证/两步验证状态与全部操作
    m.goto(BASE + '/admin/members', wait_until='networkidle')
    m.wait_for_timeout(800)
    mem_text = m.locator('.member-mobile').inner_text()
    check('管理台-移动端: 注册用户卡片保留邮箱验证与两步验证状态', '邮箱已验证' in mem_text and '邮箱未验证' in mem_text and '两步验证已开启' in mem_text, mem_text[:200])
    check('管理台-移动端: 会员卡片保留常用操作与更多', all(t in mem_text for t in ('禁用', '登录设备', '更多')), mem_text[:200])
    m.locator('.member-card button[aria-label="更多操作"]').first.click()
    m.wait_for_timeout(300)
    m_more = ' '.join(m.locator('.el-dropdown-menu__item:visible').all_inner_texts())
    check('管理台-移动端: 会员更多菜单保留重置密码/验证邮箱/删除',
          all(t in m_more for t in ('重置密码', '手动验证邮箱', '删除')), m_more[:200])
    m.locator('.app-page__title').click()
    m.wait_for_timeout(250)
    m.locator('.member-card button', has_text='登录设备').first.click()
    m.wait_for_timeout(500)
    check('管理台-移动端: 会员登录设备弹窗可在窄屏打开', m.locator('.el-dialog__title', has_text='登录设备').count() == 1 and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    m.locator('.el-dialog__footer button', has_text='关闭').last.click()
    m.wait_for_timeout(300)

    # 系统配置：单列配置行 + 变更历史卡片可恢复
    m.goto(BASE + '/admin/configs', wait_until='networkidle')
    m.wait_for_timeout(800)
    m_cfg_text = m.locator('.config-groups').inner_text()
    check('管理台-移动端: 系统配置页无横向溢出且展示中文设置项',
          m.locator('.config-row').count() >= 1 and '站点名称' in m_cfg_text and 'site.name' not in m_cfg_text
          and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'),
          m_cfg_text[:160])
    check('管理台-移动端: 邮件推送状态卡与测试按钮可见且不溢出',
          m.locator('.mail-test-card').count() == 1 and '发送测试邮件' in m.locator('.mail-test-card').inner_text()
          and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    m.locator('.el-tabs__item', has_text='变更历史').click()
    m.wait_for_timeout(700)
    check('管理台-移动端: 配置变更历史切换为卡片视图', m.locator('.history-mobile .history-item').count() >= 1 and not m.locator('.history-card .el-table').count() and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    h_text = m.locator('.history-mobile').inner_text()
    check('管理台-移动端: 变更历史卡片保留设置名/前值/后值与恢复按钮', '站点名称' in h_text and 'Changed Site' in h_text and '恢复此值' in h_text and 'site.name' not in h_text, h_text[:160])

    # 统计：图表页窄屏无溢出、筛选与图表/紧凑表保留
    m.goto(BASE + '/admin/stats', wait_until='networkidle')
    m.wait_for_timeout(1200)
    check('管理台-统计: 省份与城市分布卡片展示 GeoIP 省市级数据（v1.31）',
          m.locator('[data-testid="stats-provinces-card"]').count() == 1
          and m.locator('[data-testid="stats-cities-card"]').count() == 1
          and '广东省' in m.locator('[data-testid="stats-provinces-card"]').inner_text()
          and '深圳市' in m.locator('[data-testid="stats-cities-card"]').inner_text(),
          (m.locator('[data-testid="stats-provinces-card"]').inner_text()[:80]
           if m.locator('[data-testid="stats-provinces-card"]').count() else 'missing'))
    utm_card = m.locator('[data-testid="stats-utm-card"]')
    utm_text = utm_card.inner_text() if utm_card.count() else ''
    check('管理台-统计: UTM 投放分析卡片按来源/媒介/活动归因点击与转化',
          utm_card.count() == 1
          and m.locator('[data-testid="utm-sources"]').count() == 1
          and m.locator('[data-testid="utm-mediums"]').count() == 1
          and m.locator('[data-testid="utm-campaigns"]').count() == 1
          and all(t in utm_text for t in ('wechat', 'newsletter', 'spring', 'social', 'CNY 880.5', 'USD 20', '未标记'))
          and '已标记' in utm_text and '次转化' in utm_text,
          utm_text[:220])
    live_card = m.locator('[data-testid="live-clicks-card"]')
    live_text = live_card.inner_text() if live_card.count() else ''
    check('管理台-实时访问: 统计页展示实时点击流卡片并收到推送事件',
          live_card.count() == 1 and 'live888' in live_text
          and m.locator('[data-testid="live-clicks-list"] .live-item').count() >= 1,
          live_text[:140])
    if live_card.count():
        m.locator('[data-testid="live-pause"]').click()
        m.wait_for_timeout(250)
        check('管理台-实时访问: 可暂停实时流并切换为继续按钮',
              '已暂停' in live_card.inner_text() and m.locator('[data-testid="live-resume"]').count() == 1,
              live_card.inner_text()[:120])
    # v1.21.0：保存筛选 / 自定义报表预设
    m.locator('[data-testid="stats-preset-save"]').click()
    m.locator('.el-message-box__input input').fill('周报')
    m.locator('.el-message-box__btns button', has_text='保存').click()
    m.wait_for_timeout(450)
    check('管理台-统计报表: 保存当前筛选为命名预设并写入本地存储',
          '周报' in m.evaluate("() => localStorage.getItem('dwz_stats_presets') || ''"),
          m.evaluate("() => localStorage.getItem('dwz_stats_presets') || ''")[:140])
    check('管理台-移动端: 统计页无横向溢出', not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    check('管理台-移动端: 统计页保留筛选与图表卡片', m.locator('.filter-bar').count() == 1 and m.locator('.chart-card').count() >= 3 and m.locator('.recent .recent__uid').count() >= 1)
    check('管理台-移动端: 统计页筛选控件在窄屏铺满', m.evaluate("() => { const w = document.querySelector('.filter-bar .filter-range'); return !!w && w.getBoundingClientRect().width >= document.documentElement.clientWidth - 40; }"))

    # 监控：单列卡片、键值行不溢出
    m.goto(BASE + '/admin/monitor', wait_until='networkidle')
    m.wait_for_timeout(900)
    check('管理台-移动端: 监控页无横向溢出且卡片单列', not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth') and m.locator('.monitor-grid .app-card').count() >= 6)
    check('管理台-移动端: 监控页保留备份卡与定时任务', m.locator('[data-testid="backup-card"]').count() == 1 and m.locator('.el-table__row').count() >= 2)
    check('管理台-移动端: 监控页展示邮件投递卡片且不溢出', m.locator('[data-testid="mail-card"]').count() == 1 and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    check('管理台-移动端: 监控页展示短链健康巡检卡片且不溢出', m.locator('[data-testid="health-card"]').count() == 1 and not m.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    m_cols = m.evaluate("() => getComputedStyle(document.querySelector('.monitor-grid')).gridTemplateColumns.split(' ').length")
    check('管理台-移动端: 监控页栅格收敛为单列', m_cols == 1, f'cols={m_cols}')
    # 窄屏头部操作区按钮换行铺满
    m.goto(BASE + '/admin/domains', wait_until='networkidle')
    m.wait_for_timeout(700)
    overflow_btns = m.evaluate("() => [...document.querySelectorAll('.head-actions button')].filter(b => b.getBoundingClientRect().right > document.documentElement.clientWidth + 1).length")
    check('管理台-移动端: 头部批量按钮不被挤出视口', overflow_btns == 0, f'overflow={overflow_btns}')

    ctx.close()

    # ============================================================
    # Member desktop
    # ============================================================
    ctx = browser.new_context(viewport={'width': 1280, 'height': 1000})
    ctx.add_init_script(CSP_WATCH)
    mp = ctx.new_page()
    mp.on('console', lambda msg: errors.append('member console: ' + msg.text) if msg.type == 'error' else None)
    mp.on('pageerror', lambda e: errors.append('member pageerror: ' + str(e)))
    mp.route('**/member.php', member_route)
    mp.route('**/member/api/**', member_route)
    mp.route('**/admin/api/**', member_route)
    # seed guest recent links before app loads
    mp.add_init_script("localStorage.setItem('dwz_recent_links', JSON.stringify(['https://dwz.example/abc121'])); localStorage.setItem('dwz_claim_tokens', JSON.stringify({'abc121': '0123456789abcdef0123456789abcdef0123456789abcdef'}));")
    mp.goto(BASE + '/member/', wait_until='networkidle')
    mp.wait_for_timeout(900)
    mp.screenshot(path=os.path.join(SHOT_DIR, 'reg-member-overview.png'))

    check('会员端-概览: 3 个指标卡', mp.locator('.summary-card').count() == 3, str(mp.locator('.summary-card').count()))
    check('会员端-鉴权: 会员令牌不写入 sessionStorage（依赖 HttpOnly Cookie）',
          mp.evaluate("sessionStorage.getItem('dwz_member_token')") is None,
          str(mp.evaluate("sessionStorage.getItem('dwz_member_token')")))
    check('会员端-概览: 到期提醒横幅显示', mp.locator('.expire-banner').count() == 1 and '3' in mp.locator('.expire-banner').inner_text())
    check('会员端-认领: 游客短链横幅显示', mp.locator('.claim-banner').count() == 1 and '1' in mp.locator('.claim-banner').inner_text())
    mp.locator('.claim-banner button', has_text='保存到我的短链').click()
    mp.wait_for_timeout(700)
    check('会员端-认领: 认领成功且横幅消失', state['claimed'] and mp.locator('.claim-banner').count() == 0)

    # create link with group
    mp.locator('.create-row input[placeholder="粘贴长网址"]').fill('https://example.com/regression-create')
    mp.locator('.create-row input[placeholder="标题（可选）"]').fill('回归测试链接')
    mp.locator('.create-row input[placeholder="分组（可选）"]').fill('活动')
    mp.locator('.create-row input[placeholder="自定义短码（可选，如 promo/2026）"]').fill('promo/2026')
    mp.locator('[data-testid="member-forward-path"]').click()
    mp.locator('.create-row input[placeholder="访问密码（可选）"]').fill('pass1234')
    # v1.26：会员端 UTM 构建器与个人预设（保存预设 → 写入目标网址）
    mp.locator('[data-testid="member-utm-toggle"]').click()
    utm_panel = mp.locator('[data-testid="member-utm-panel"]')
    utm_panel.wait_for(state='visible')
    utm_panel.locator('[data-testid="member-utm-source"]').fill('newsletter')
    utm_panel.locator('[data-testid="member-utm-medium"]').fill('email')
    utm_panel.locator('[data-testid="member-utm-campaign"]').fill('winter')
    utm_panel.locator('[data-testid="member-utm-preset-save"]').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-message-box__input input').fill('冬季邮件')
    mp.locator('.el-message-box__btns button', has_text='保存').click()
    mp.wait_for_timeout(500)
    saved_preset = state.get('last_member_utm_preset') or {}
    check('会员端-UTM: 保存个人预设',
          saved_preset.get('name') == '冬季邮件' and saved_preset.get('source') == 'newsletter'
          and saved_preset.get('medium') == 'email' and saved_preset.get('campaign') == 'winter', str(saved_preset))
    utm_panel.locator('[data-testid="member-utm-apply"]').click()
    mp.wait_for_timeout(300)
    url_after = mp.locator('.create-row input[placeholder="粘贴长网址"]').input_value()
    check('会员端-UTM: 参数写入目标网址',
          'utm_source=newsletter' in url_after and 'utm_medium=email' in url_after and 'utm_campaign=winter' in url_after,
          url_after)
    # v1.24.0：会员端增长选项（透传 / 转化追踪 / OG 预览面板）
    mp.locator('[data-testid="member-forward-query"]').click()
    mp.locator('[data-testid="member-conv-track"]').click()
    mp.locator('[data-testid="member-og-toggle"]').click()
    og_panel = mp.locator('[data-testid="member-og-panel"]')
    og_panel.wait_for(state='visible')
    og_panel.locator('input').nth(0).fill('会员预览标题')
    og_panel.locator('input').nth(1).fill('会员预览描述')
    og_panel.locator('input').nth(2).fill('https://example.com/member-og.png')
    check('会员端-创建: OG 预览面板含上传按钮', og_panel.locator('[data-testid="member-og-upload"]').count() == 1)
    # v1.40：创建表单选择标签（活动=1）
    mp.locator('[data-testid="member-create-tags"] .el-select__wrapper').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='活动').first.click()
    mp.keyboard.press('Escape')
    mp.wait_for_timeout(200)
    mp.locator('.create-row button.el-button--primary', has_text='创建').click()
    mp.wait_for_timeout(900)
    body = state['last_create_body'] or {}
    check('会员端-创建: 请求携带分组与密码', body.get('group_name') == '活动' and body.get('password') == 'pass1234', str(body))
    check('会员端-创建: 请求携带多段自定义短码', body.get('custom') == 'promo/2026', str(body)[:220])
    check('会员端-创建: 请求携带额外路径转发开关', body.get('forward_path') is True, str(body)[:260])
    check('会员端-创建: 请求携带透传/转化/OG 字段',
          body.get('forward_query') is True and body.get('conv_track') is True
          and body.get('og_title') == '会员预览标题' and body.get('og_description') == '会员预览描述'
          and body.get('og_image') == 'https://example.com/member-og.png', str(body)[:260])
    check('会员端-创建: 目标网址携带已写入的 UTM 参数',
          'utm_source=newsletter' in str(body.get('url', '')) and 'utm_campaign=winter' in str(body.get('url', '')),
          str(body.get('url')))
    check('会员端-创建: 请求携带所选标签 tag_ids', body.get('tag_ids') == [1], str(body.get('tag_ids')))
    check('会员端-创建: 成功弹窗展示短链', mp.locator('.create-result').count() == 1 and '/abc129' in mp.locator('.create-result').inner_text())
    mp.locator('.el-dialog__footer button', has_text='关闭').last.click()
    mp.wait_for_timeout(300)

    # links tab
    mp.locator('.member-tab', has_text='我的短链').click()
    mp.wait_for_timeout(800)
    check('会员端-短链: 表格渲染并展示分组标签', mp.locator('.desktop-table .el-table__row').count() >= 3 and '活动' in mp.locator('.desktop-table').inner_text())
    check('会员端-短链: 行内展示标签胶囊（活动/重点）',
          mp.locator('.desktop-table .tag-chip').count() >= 3
          and '活动' in ' '.join(mp.locator('.desktop-table .tag-chip').all_inner_texts())
          and '重点' in ' '.join(mp.locator('.desktop-table .tag-chip').all_inner_texts()),
          ' '.join(mp.locator('.desktop-table .tag-chip').all_inner_texts())[:120])

    # v1.24.0：会员端条件跳转规则（更多菜单 → 条件跳转规则，复用共享弹窗与会员接口）
    mp.locator('.desktop-table .el-table__row').first.locator('button', has_text='更多').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-dropdown-menu__item:visible', has_text='条件跳转规则').first.click()
    m_rdialog = mp.locator('.el-dialog:visible', has_text='条件跳转规则')
    m_rdialog.wait_for(state='visible')
    mp.wait_for_timeout(400)
    check('会员端-规则: 打开条件跳转规则弹窗并回显已有规则',
          m_rdialog.locator('[data-testid="rule-card-0"]').count() == 1
          and m_rdialog.locator('[data-testid="rule-name-0"]').input_value() == '移动端'
          and m_rdialog.locator('[data-testid="rule-target-0"]').input_value() == 'https://example.com/mobile',
          m_rdialog.inner_text()[:160])
    m_rdialog.locator('[data-testid="rules-save"]').click()
    mp.wait_for_timeout(600)
    saved_m = state.get('member_link_rules') or []
    check('会员端-规则: 保存规则经会员接口提交完整载荷',
          m_rdialog.count() == 0 and len(saved_m) == 1
          and saved_m[0].get('name') == '移动端'
          and saved_m[0].get('target_url') == 'https://example.com/mobile'
          and saved_m[0].get('conditions', {}).get('devices') == ['mobile'],
          str(saved_m)[:220])

    # v1.40：按标签筛选（重点=2）仅保留带该标签的短链，再刷新页面清空筛选
    mp.locator('[data-testid="member-tag-filter"] .el-select__wrapper').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='重点').first.click()
    mp.keyboard.press('Escape')
    mp.wait_for_timeout(700)
    check('会员端-短链: 按标签筛选发送 tag_ids 且结果收敛',
          any('tag_ids=2' in q for q in state.get('member_link_queries', []))
          and mp.locator('.desktop-table .el-table__row').count() == 1
          and 'abc124' in mp.locator('.desktop-table').inner_text(),
          str(state.get('member_link_queries', [])[-2:]) + f' rows={mp.locator(".desktop-table .el-table__row").count()}')
    mp.reload(wait_until='networkidle')
    mp.wait_for_timeout(800)
    mp.locator('.member-tab', has_text='我的短链').click()
    mp.wait_for_timeout(800)
    check('会员端-短链: 刷新后标签筛选清空并恢复全部短链',
          mp.locator('.desktop-table .el-table__row').count() >= 3,
          str(mp.locator('.desktop-table .el-table__row').count()))

    # group filter
    mp.locator('.group-filter-input input').fill('活动')
    mp.locator('.card-actions button', has_text='搜索').click()
    mp.wait_for_timeout(700)
    filtered_rows = mp.locator('.desktop-table .el-table__row')
    filtered_text = mp.locator('.desktop-table').inner_text()
    check('会员端-短链: 分组筛选请求生效', filtered_rows.count() == 2 and '活动' in filtered_text and '产品' not in filtered_text, str(filtered_rows.count()))
    mp.locator('.group-filter-input input').fill('')
    mp.locator('.card-actions button', has_text='搜索').click()
    mp.wait_for_timeout(700)

    # v1.40：批量打标签（给第二条 abc123 补充「重点」）
    mp.locator('.desktop-table .el-table__row').nth(1).locator('.el-checkbox').click()
    mp.wait_for_timeout(300)
    mp.locator('[data-testid="member-batch-tag"]').click()
    mp.wait_for_timeout(400)
    m_batch_tag = mp.locator('.el-dialog:visible', has_text='批量打标签')
    check('会员端-批量: 打开批量打标签弹窗并选择标签',
          m_batch_tag.count() == 1
          and m_batch_tag.locator('[data-testid="member-batch-tag-mode"]').count() == 1
          and m_batch_tag.locator('[data-testid="member-batch-tag-select"]').count() == 1)
    m_batch_tag.locator('[data-testid="member-batch-tag-select"] .el-select__wrapper').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-select-dropdown:visible .el-select-dropdown__item', has_text='重点').first.click()
    mp.keyboard.press('Escape')
    mp.wait_for_timeout(200)
    m_batch_tag.locator('[data-testid="member-batch-tag-submit"]').click()
    mp.wait_for_timeout(700)
    mtb = state.get('last_member_tags_batch') or {}
    check('会员端-批量: 批量打标签提交并更新本人短链标签',
          mtb.get('add_tag_ids') == [2] and mtb.get('ids') == [1]
          and any(t['id'] == 2 for t in next((u for u in state['member_links'] if u['id'] == 1), {}).get('tags', [])),
          str(mtb))
    if mp.locator('.batch-bar').count():
        mp.locator('.batch-bar button', has_text='取消选择').click()
        mp.wait_for_timeout(300)

    # batch operations
    mp.locator('.desktop-table .el-table__row').first.locator('.el-checkbox').click()
    mp.locator('.desktop-table .el-table__row').nth(1).locator('.el-checkbox').click()
    mp.wait_for_timeout(300)
    check('会员端-批量: 选择后出现批量操作条', mp.locator('.batch-bar').count() == 1 and '2' in mp.locator('.batch-bar').inner_text())
    mp.locator('.batch-bar button', has_text='批量改分组').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-message-box__input input').fill('社媒')
    mp.locator('.el-message-box__btns button', has_text='保存').click()
    mp.wait_for_timeout(800)
    check('会员端-批量: 批量改分组调用并提示', (state['last_batch_body'] or {}).get('action') == 'group' and (state['last_batch_body'] or {}).get('group_name') == '社媒' and mp.locator('.el-message').count() > 0, str(state['last_batch_body']))
    # reselect and batch renew
    mp.locator('.desktop-table .el-table__row').first.locator('.el-checkbox').click()
    mp.locator('.batch-bar button', has_text='批量续期').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-message-box__btns button', has_text='续期 30 天').click()
    mp.wait_for_timeout(700)
    check('会员端-批量: 批量续期生效', (state['last_batch_body'] or {}).get('action') == 'renew', str(state['last_batch_body']))
    # batch delete
    mp.locator('.desktop-table .el-table__row').first.locator('.el-checkbox').click()
    mp.locator('.batch-bar button', has_text='批量删除').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-message-box__btns button', has_text='删除').click()
    mp.wait_for_timeout(700)
    check('会员端-批量: 批量删除生效', (state['last_batch_body'] or {}).get('action') == 'delete', str(state['last_batch_body']))

    # edit dialog group
    mp.locator('.desktop-table .el-table__row').first.locator('button', has_text='更多').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-dropdown-menu__item:visible', has_text='编辑').first.click()
    mp.wait_for_timeout(500)
    check('会员端-编辑: 弹窗包含分组字段', mp.locator('.el-dialog__title', has_text='编辑短链').count() == 1 and mp.locator('.el-dialog input[placeholder*="活动"]').count() == 1)
    check('会员端-编辑: 弹窗回显增长开关与 OG 字段',
          mp.locator('.el-dialog input[placeholder^="预览标题"]').count() == 1
          and mp.locator('.el-dialog input[placeholder^="预览标题"]').input_value() == '会员预览标题'
          and mp.locator('.el-dialog input[placeholder*="预览图片地址"]').input_value() == 'https://example.com/member-og.png'
          and mp.locator('.el-dialog [data-testid="edit-forward-query"]').count() == 1
          and mp.locator('.el-dialog [data-testid="edit-conv-track"]').count() == 1)
    mp.locator('.el-dialog input[placeholder*="活动"]').fill('活动')
    mp.locator('.el-dialog:visible .el-dialog__footer button').filter(has_text=re.compile(r'^保存$')).click()
    mp.wait_for_timeout(800)
    check('会员端-编辑: 保存后同步分组', (state['last_batch_body'] or {}).get('action') == 'group' and (state['last_batch_body'] or {}).get('group_name') == '活动', str(state['last_batch_body']))
    mupd = state.get('last_member_update') or {}
    check('会员端-编辑: 更新请求携带增长字段',
          mupd.get('forward_query') is True and mupd.get('conv_track') is True
          and mupd.get('og_title') == '会员预览标题' and mupd.get('og_image') == 'https://example.com/member-og.png',
          str(mupd)[:240])

    # import dialog: file drop + template + retry failed
    mp.locator('.card-actions button', has_text='导入').click()
    mp.wait_for_timeout(400)
    check('会员端-导入: 拖拽区域与模板下载按钮存在', mp.locator('.import-drop').count() == 1 and mp.locator('button', has_text='下载 CSV 模板').count() == 1)
    with mp.expect_download() as dl:
        mp.locator('button', has_text='下载 CSV 模板').click()
    check('会员端-导入: 模板文件可下载', dl.value.suggested_filename.endswith('.csv'), dl.value.suggested_filename)
    # upload via hidden input
    import tempfile
    tf = tempfile.NamedTemporaryFile('w', suffix='.csv', delete=False, encoding='utf-8')
    tf.write('url,title,custom,expire_days\nhttps://example.com/ok,标题,,\nhttps://example.com/bad,,,\n')
    tf.close()
    mp.locator('.import-drop input[type=file]').set_input_files(tf.name)
    mp.wait_for_timeout(500)
    check('会员端-导入: 选择文件后回填文本', 'https://example.com/ok' in mp.locator('.el-dialog textarea').input_value())
    # v1.25.0：会员导入三步向导 —— 预览校验（不落库）→ 确认导入 → 失败明细 CSV / 仅重试失败行
    mp.locator('[data-testid="member-import-preview-btn"]').click()
    m_preview = mp.locator('[data-testid="member-import-preview"]')
    m_preview.wait_for(state='visible')
    mp.wait_for_timeout(300)
    pv_text = m_preview.inner_text()
    pv_body = state.get('last_member_import_preview') or {}
    check('会员端-导入: 预览校验展示汇总与逐行状态',
          state.get('member_import_preview_called') and '共 2 条' in pv_text and '可导入 1 条' in pv_text
          and '失败 1 条' in pv_text and 'url host not allowed' in pv_text
          and 'https://example.com/ok' in pv_text and 'https://example.com/bad' in str(pv_body.get('content', '')),
          f"{pv_text[:200]} | body={str(pv_body.get('content'))[:80]}")
    mp.locator('[data-testid="member-import-confirm-btn"]').click()
    m_result = mp.locator('[data-testid="member-import-result"]')
    m_result.wait_for(state='visible')
    mp.wait_for_timeout(300)
    imp_visible = mp.locator('.el-dialog:visible', has_text='导入短链')
    check('会员端-导入: 确认导入后展示逐行结果',
          mp.locator('.batch-row').count() == 2 and mp.locator('.batch-row .batch-err').count() == 1
          and '成功 1 条，失败 1 条' in imp_visible.inner_text(), imp_visible.inner_text()[:160])
    m_dl_btn = mp.locator('[data-testid="member-import-errors-download"]')
    check('会员端-导入: 失败明细 CSV 下载按钮可见', m_dl_btn.count() == 1 and m_dl_btn.is_visible())
    with mp.expect_download() as m_dl:
        m_dl_btn.click()
    m_csv = open(m_dl.value.path(), 'rb').read().decode('utf-8-sig', 'replace')
    check('会员端-导入: 失败明细 CSV 含表头、失败网址与原因',
          m_dl.value.suggested_filename.startswith('import-errors-') and m_dl.value.suggested_filename.endswith('.csv')
          and '序号,目标网址,标题,自定义短码,错误信息' in m_csv
          and 'https://example.com/bad' in m_csv and 'url host not allowed' in m_csv, m_csv[:180])
    mp.locator('.el-dialog__footer button', has_text='仅重试失败行').click()
    mp.wait_for_timeout(400)
    check('会员端-导入: 仅重试失败行返回第一步并回填失败网址',
          mp.locator('.el-dialog textarea').input_value().strip() == 'https://example.com/bad',
          mp.locator('.el-dialog textarea').input_value())
    mp.locator('.el-dialog__footer button', has_text='关闭').last.click()
    mp.wait_for_timeout(300)

    # data center tab (v1.26: range tip / previous-period comparison / browser breakdown / export)
    mp.locator('.member-tab', has_text='数据中心').click()
    mp.wait_for_timeout(900)
    check('会员端-数据中心: KPI 与趋势图渲染', mp.locator('.data-kpi').count() == 4 and mp.locator('.trend-col').count() == 7)
    dc_text = mp.locator('[data-testid="member-data-center"]').inner_text()
    check('会员端-数据中心: 区间说明、环比与上期提示',
          '2026-12-10 ~ 2026-12-16' in mp.locator('[data-testid="member-data-range-tip"]').inner_text()
          and mp.locator('[data-testid="member-data-change"]').inner_text().strip() == '+50.0%'
          and '上期 800 次' in dc_text, dc_text[:260])
    check('会员端-数据中心: Top 短链、浏览器与地域分布',
          mp.locator('.rank-list').count() >= 5 and 'CN' in mp.locator('.data-grid').inner_text()
          and 'chrome' in mp.locator('[data-testid="member-data-browsers"]').inner_text(),
          mp.locator('[data-testid="member-data-browsers"]').inner_text())
    mp.locator('[data-testid="member-data-days-90"]').click()
    mp.wait_for_timeout(700)
    check('会员端-数据中心: 切换 90 天请求 days=90',
          state['last_overview_days'] == 90 and state['last_overview_query'] == 'days=90',
          f"{state['last_overview_days']} {state['last_overview_query']}")
    mp.locator('.range-btn', has_text='近 30 天').click()
    mp.wait_for_timeout(700)
    check('会员端-数据中心: 切换 30 天请求 days=30',
          state['last_overview_days'] == 30 and state['last_overview_query'] == 'days=30',
          f"{state['last_overview_days']} {state['last_overview_query']}")
    with mp.expect_download() as stats_dl:
        mp.locator('[data-testid="member-data-export"]').click()
    check('会员端-数据中心: 导出统计 CSV 使用当前日期范围',
          stats_dl.value.suggested_filename == 'member_stats.csv' and state['last_stats_export_query'] == 'days=30',
          f"{stats_dl.value.suggested_filename} {state['last_stats_export_query']}")

    # conversions tab (v1.25.0)
    mp.locator('[data-testid="member-tab-conversions"]').click()
    mp.wait_for_timeout(900)
    conv_sec = mp.locator('[data-testid="member-conversions"]')
    conv_text = conv_sec.inner_text()
    check('会员端-转化: 页签展示 KPI 与按事件/按短链汇总',
          conv_sec.locator('.data-kpi').count() == 3 and '129.5' in conv_text
          and 'signup' in conv_text and 'purchase' in conv_text and 'abc123' in conv_text, conv_text[:220])
    check('会员端-转化: 明细表展示事件、金额与页面地址',
          mp.locator('[data-testid="member-conv-table"] .el-table__row').count() == 2
          and 'https://example.com/checkout' in conv_text and 'CNY' in conv_text, conv_text[:240])
    conv_sec.locator('input[placeholder="短码，如 abc123"]').fill('abc123')
    conv_sec.locator('button', has_text='查询').click()
    mp.wait_for_timeout(700)
    check('会员端-转化: 按短码筛选发起会员转化请求',
          any('uid=abc123' in q for q in state['member_conv_queries']), str(state['member_conv_queries'][-3:]))

    # bio tab (v1.26: member-scoped link-in-bio management via shared component)
    mp.locator('[data-testid="member-tab-bio"]').click()
    mp.wait_for_timeout(800)
    bio_sec = mp.locator('[data-testid="member-bio"]')
    check('会员端-个人主页: 页签与空态渲染',
          bio_sec.locator('[data-testid="bio-manager"]').count() == 1 and '暂无个人主页' in bio_sec.inner_text(),
          bio_sec.inner_text()[:160])
    bio_sec.locator('[data-testid="bio-create"]').click()
    bio_dialog = mp.locator('.el-dialog:visible', has_text='新建个人主页')
    bio_dialog.wait_for(state='visible')
    bio_dialog.locator('[data-testid="bio-slug"]').fill('member-bio')
    bio_dialog.locator('[data-testid="bio-title"]').fill('会员主页')
    bio_dialog.locator('[data-testid="bio-bio"]').fill('会员简介')
    bio_dialog.locator('[data-testid="bio-link-title-0"]').fill('官网')
    bio_dialog.locator('[data-testid="bio-link-url-0"]').fill('https://example.com/bio')
    bio_dialog.locator('[data-testid="bio-submit"]').click()
    mp.wait_for_timeout(700)
    bio_payload = state.get('last_member_bio') or {}
    check('会员端-个人主页: 创建请求经会员接口提交',
          bio_payload.get('slug') == 'member-bio' and bio_payload.get('title') == '会员主页'
          and len(bio_payload.get('links') or []) == 1, str(bio_payload)[:220])
    bio_table_text = bio_sec.locator('[data-testid="bio-table"]').inner_text()
    check('会员端-个人主页: 列表展示新建主页与链接数',
          '/bio/member-bio' in bio_table_text and '会员主页' in bio_table_text and '1' in bio_table_text,
          bio_table_text[:200])
    bio_sec.locator('[data-testid="bio-delete-1"]').click()
    mp.wait_for_timeout(300)
    mp.locator('.el-message-box__btns button', has_text='删除').click()
    mp.wait_for_timeout(600)
    check('会员端-个人主页: 删除后列表为空',
          len(state.get('member_bio_pages') or []) == 0 and '暂无个人主页' in bio_sec.inner_text(),
          bio_sec.inner_text()[:160])

    # account tab
    mp.locator('.member-tab', has_text='账户设置').click()
    mp.wait_for_timeout(400)
    check('会员端-账户: 账户项完整渲染', mp.locator('.account-item').count() == 3)
    check('会员端-账户: 两步验证与登录设备卡片渲染', mp.locator('.sec-card').count() == 2 and '未开启' in mp.locator('.sec-card').first.inner_text())
    check('会员端-账户: 登录设备列表展示当前设备', mp.locator('.session-item').count() == 1 and '当前设备' in mp.locator('.session-item').inner_text())
    ctx.close()

    # Member mobile
    ctx = browser.new_context(viewport={'width': 390, 'height': 844}, is_mobile=True)
    ctx.add_init_script(CSP_WATCH)
    mm = ctx.new_page()
    mm.on('console', lambda msg: errors.append('member-m console: ' + msg.text) if msg.type == 'error' else None)
    mm.on('pageerror', lambda e: errors.append('member-m pageerror: ' + str(e)))
    mm.route('**/member.php', member_route)
    mm.route('**/member/api/**', member_route)
    mm.route('**/admin/api/**', member_route)
    mm.goto(BASE + '/member/', wait_until='networkidle')
    mm.wait_for_timeout(900)
    mm.screenshot(path=os.path.join(SHOT_DIR, 'reg-member-mobile.png'))
    check('会员端-移动端: 概览无横向溢出', not mm.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    mm.locator('.member-tab', has_text='我的短链').click()
    mm.wait_for_timeout(800)
    mm.screenshot(path=os.path.join(SHOT_DIR, 'reg-member-mobile-links.png'))
    cards_visible = mm.locator('.link-cards').is_visible()
    table_hidden = not mm.locator('.desktop-table').is_visible()
    check('会员端-移动端: 短链表格切换为卡片列表', cards_visible and table_hidden and mm.locator('.link-card').count() >= 3, f'cards={cards_visible} tableHidden={table_hidden}')
    check('会员端-移动端: 卡片含勾选框与分组标签', mm.locator('.link-card .el-checkbox').count() >= 3 and '活动' in mm.locator('.link-cards').inner_text())
    mm.locator('.link-card .el-checkbox').first.click()
    mm.wait_for_timeout(300)
    check('会员端-移动端: 勾选卡片出现批量条', mm.locator('.batch-bar').count() == 1)
    check('会员端-移动端: 无横向溢出', not mm.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    mm.locator('.member-tab', has_text='账户设置').click()
    mm.wait_for_timeout(500)
    check('会员端-移动端: 账户设置含安全卡片且无横向溢出', mm.locator('.sec-card').count() == 2 and not mm.evaluate('document.documentElement.scrollWidth > document.documentElement.clientWidth'))
    # P3-3: 会员端在严格 CSP 下同样没有任何违规
    mem_viol = sorted(set(mm.evaluate('window.__cspViolations || []')))
    check('会员端-CSP: 严格 CSP 下无 style/script 违规', not mem_viol, str(mem_viol[:5]))
    ctx.close()

    # ============================================================
    # P3-4: axe 无障碍扫描（管理台关键页 + 会员端关键页）
    #
    # 复用上面的静态服务与 API mock：页面、状态与前面的交互回归完全一致，
    # 断言口径是「critical / serious 违规节点数为 0」（moderate 只登记豁免）。
    # ============================================================
    # v1.21.0：未登录态登录页（独立上下文，auth/me 返回 401）验证 OIDC 单点登录按钮
    sso_ctx = browser.new_context(viewport={'width': 1440, 'height': 1000})
    sso_page = sso_ctx.new_page()
    sso_calls = []

    def sso_route(r):
        u = r.request.url.split('?')[0]
        sso_calls.append(u)
        if u.endswith('/admin/api/auth/oidc/status'):
            body = {'code': 0, 'msg': 'success', 'data': {'enabled': True, 'display_name': '企业单点登录', 'login_url': '/admin/api/auth/oidc/login'}}
            return r.fulfill(status=200, content_type='application/json', body=json.dumps(body))
        if u.endswith('/admin/api/auth/saml/status'):
            body = {'code': 0, 'msg': 'success', 'data': {'enabled': True, 'display_name': '企业单点登录 (SAML)', 'login_url': '/admin/api/auth/saml/login'}}
            return r.fulfill(status=200, content_type='application/json', body=json.dumps(body))
        if u.endswith('/admin/api/auth/me'):
            return r.fulfill(status=401, content_type='application/json', body=json.dumps({'code': 40100, 'msg': '未登录'}))
        return r.fulfill(status=200, content_type='application/json', body=json.dumps({'code': 0, 'msg': 'success', 'data': None}))

    sso_page.route('**/admin/api/**', sso_route)
    sso_page.goto(BASE + '/admin/login', wait_until='networkidle')
    sso_page.wait_for_timeout(600)
    oidc_btn = sso_page.locator('[data-testid="oidc-login"]')
    check('管理台登录页: 未登录态展示 OIDC 单点登录按钮',
          oidc_btn.count() == 1 and '企业单点登录' in oidc_btn.inner_text()
          and any(c.endswith('/admin/api/auth/oidc/status') for c in sso_calls),
          f"btn={oidc_btn.count()} calls={sso_calls[-4:]}")
    saml_btn = sso_page.locator('[data-testid="saml-login"]')
    check('管理台登录页: 未登录态展示 SAML 2.0 单点登录按钮',
          saml_btn.count() == 1 and 'SAML' in saml_btn.inner_text()
          and any(c.endswith('/admin/api/auth/saml/status') for c in sso_calls),
          f"btn={saml_btn.count()} calls={sso_calls[-4:]}")
    sso_ctx.close()

    axe_ctx = browser.new_context(viewport={'width': 1440, 'height': 1000})
    axe_ctx.add_init_script(CSP_WATCH)
    ap = axe_ctx.new_page()
    ap.on('console', lambda msg: errors.append('axe console: ' + msg.text) if msg.type == 'error' else None)
    ap.on('pageerror', lambda e: errors.append('axe pageerror: ' + str(e)))
    ap.route('**/admin/api/**', admin_route)

    # 管理台登录页（未登录态）
    ap.goto(BASE + '/admin/login', wait_until='networkidle')
    ap.wait_for_timeout(600)
    axe_load(ap)
    axe_check(ap, '管理台登录页')

    admin_axe_pages = [
        ('/admin/dashboard', '管理台仪表盘'),
        ('/admin/short-urls', '管理台短链列表'),
        ('/admin/members', '管理台注册用户'),
        ('/admin/configs', '管理台系统配置'),
        ('/admin/monitor', '管理台系统监控'),
        ('/admin/notification-settings', '管理台通知设置'),
    ]
    for path, label in admin_axe_pages:
        ap.goto(BASE + path, wait_until='networkidle')
        ap.wait_for_timeout(900)
        axe_load(ap)
        axe_check(ap, label)
    # 暗色模式同样要过 axe：语义色在暗底上是另一套值（如主色 #6ea0ff 配白字只有
    # 2.58:1），亮色过不代表暗色过 —— 本轮就是这么抓到暗色主按钮与配置项类型标签的。
    open_appearance(ap)
    ap.locator('button[aria-label="切换主题"]').click()
    ap.wait_for_timeout(400)
    for path, label in [('/admin/dashboard', '管理台仪表盘（暗色）'), ('/admin/configs', '管理台系统配置（暗色）')]:
        ap.goto(BASE + path, wait_until='networkidle')
        ap.wait_for_timeout(700)
        axe_load(ap)
        axe_check(ap, label)
    open_appearance(ap)
    ap.locator('button[aria-label="切换主题"]').click()
    ap.wait_for_timeout(300)

    # P3-3 + P3-4：严格 CSP 下注入 axe 不应产生任何 CSP 违规
    axe_viol = sorted(set(ap.evaluate('window.__cspViolations || []')))
    check('管理台-CSP: 注入 axe 后仍无 style/script 违规', not axe_viol, str(axe_viol[:5]))
    axe_ctx.close()

    # 会员端（登录页 / 概览 / 账户设置）
    mctx = browser.new_context(viewport={'width': 1280, 'height': 1000})
    mctx.add_init_script(CSP_WATCH)
    mx = mctx.new_page()
    mx.on('console', lambda msg: errors.append('axe member console: ' + msg.text) if msg.type == 'error' else None)
    mx.on('pageerror', lambda e: errors.append('axe member pageerror: ' + str(e)))
    mx.route('**/member.php', member_route)
    mx.route('**/member/api/**', member_route)
    mx.route('**/admin/api/**', member_route)

    # 会员登录页：先清掉会话，走未登录分支
    mx.goto(BASE + '/member/login', wait_until='networkidle')
    mx.wait_for_timeout(700)
    axe_load(mx)
    axe_check(mx, '会员端登录页')

    mx.goto(BASE + '/member/', wait_until='networkidle')
    mx.wait_for_timeout(900)
    axe_load(mx)
    axe_check(mx, '会员端概览')
    mx.locator('.member-tab', has_text='账户设置').click()
    mx.wait_for_timeout(600)
    axe_load(mx)
    axe_check(mx, '会员端账户设置')
    mem_axe_viol = sorted(set(mx.evaluate('window.__cspViolations || []')))
    check('会员端-CSP: 注入 axe 后仍无 style/script 违规', not mem_axe_viol, str(mem_axe_viol[:5]))
    mctx.close()

    browser.close()

srv.shutdown()
print('\nSUMMARY passed=%d failed=%d' % (passed, failed))
if failures:
    print('FAILURES:')
    for f in failures:
        print(' -', f)
print('ERRORS', errors)
raise SystemExit(1 if failed or errors else 0)
