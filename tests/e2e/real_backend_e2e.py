#!/usr/bin/env python3
"""真实后端栈的 Playwright 端到端测试（P3-4）。

与 tests/ui/browser_regression.py 的区别：那份用 mock API 覆盖交互分支，
**不碰真实后端**；这份跑在真实运行的 Compose 栈上（nginx + PHP + Go + MySQL +
Redis），从浏览器里真登录、真建链、真跳转，任何一环后端回归都会在这里暴露。

运行方式（deploy/e2e.sh 会自动调用）：
    BASE_URL=http://localhost:18088 ADMIN_PASSWORD=... \\
        python3 tests/e2e/real_backend_e2e.py

覆盖：
  1. 管理台登录 → 创建短链 → 列表可见 → 短链跳转生效
  2. 会员注册/登录 → 会员中心可见 → 创建短链 / 查看概览
  3. 举报提交（含查询编号）与查询
  4. 真实页面在收紧后的 CSP 下无控制台错误、关键安全响应头在位

退出码：0 全部通过；1 有断言失败；2 环境缺依赖（未装 Playwright 等）。
测试可重复运行：用户名 / 邮箱 / 目标 URL 全部带时间戳 + 随机后缀，
同一条短链重复提交不会与上一次冲突。
"""
import json
import os
import random
import re
import string
import sys
import time
from urllib.parse import urlparse

BASE = os.environ.get('BASE_URL', 'http://localhost:18088').rstrip('/')
ADMIN_USER = os.environ.get('ADMIN_USERNAME', 'admin')
ADMIN_PASS = os.environ.get('ADMIN_PASSWORD', '')
CHROME = os.environ.get('CHROME', '')
# 跨浏览器冒烟（v1.28）：E2E_BROWSER=firefox|webkit 切换引擎，E2E_SMOKE=1 只跑核心冒烟。
E2E_BROWSER = os.environ.get('E2E_BROWSER', 'chromium').strip().lower() or 'chromium'
E2E_SMOKE = os.environ.get('E2E_SMOKE', '') == '1'
if E2E_BROWSER not in ('chromium', 'firefox', 'webkit'):
    print(f'不支持的 E2E_BROWSER={E2E_BROWSER}', file=sys.stderr)
    raise SystemExit(2)

# 每次运行唯一：时间戳 + 随机串，避免与上一次运行的数据冲突
SUFFIX = '%d%s' % (int(time.time()), ''.join(random.choices(string.ascii_lowercase + string.digits, k=4)))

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


def skip(name, reason):
    print(f'SKIP  {name} — {reason}')


if not ADMIN_PASS:
    print('缺 ADMIN_PASSWORD（deploy/e2e.sh 会传入）', file=sys.stderr)
    raise SystemExit(2)

try:
    from playwright.sync_api import sync_playwright
except ImportError:  # pragma: no cover
    print('未安装 Playwright：python3 -m pip install playwright && python3 -m playwright install chromium',
          file=sys.stderr)
    raise SystemExit(2)

# 与 deploy/docker/web/nginx.conf 一致的 CSP 观察器：任何 style/script 违规都会被记下来。
# 页面本身在严格 CSP 下运行（无 unsafe-inline），所以任何新增的内联写法都会在这里抓现行。
CSP_WATCH = """
window.__cspViolations = [];
document.addEventListener('securitypolicyviolation', e => {
  const t = e.target || {};
  const cls = (t.className && typeof t.className === 'string') ? t.className.slice(0, 60) : '';
  window.__cspViolations.push(e.effectiveDirective + ' :: ' + (t.tagName || '?') + '.' + cls);
}, true);
"""

console_errors = []

# 预期内的失败响应白名单：(状态码, URL 片段, 原因)。
# 判「页面有没有控制台错误」时，这几条按设计就会出现，不算缺陷；
# 白名单之外任何 4xx/5xx 响应都会被记为失败，避免「端口写错」这种问题被吞掉。
ALLOWED_FAILURES = [
    (401, '/admin/api/auth/me', '未登录时登录页会用 /auth/me 探测会话，按设计返回 401'),
    (400, '/member/api/auth/send-verification', 'E2E 栈不配 SMTP，注册后自动发验证邮件返回 400 属预期'),
    (404, '/favicon.ico', '浏览器自动请求站点根 /favicon.ico；页面已声明 ./assets/favicon.svg'),
    (429, '/admin/api/auth/login', '此前 smoke / f1_f4 / php_entry / member_security 套件也登录过管理员，叠加触发管理员登录 IP 限流（10 次/分钟）；脚本等待窗口滑过后重试，不绕过限流'),
]
ALLOWED_FAILURES_HIT = set()


def is_allowed_failure(status, url):
    for code, frag, _reason in ALLOWED_FAILURES:
        if status == code and frag in url:
            return True
    return False


def watch(page, label):
    """接上控制台 / 页面异常 / 失败响应收集器。

    浏览器对 4xx 响应会额外打一条 "Failed to load resource" 控制台错误 —— 那条
    由 response 监听单独判定（能否对上白名单），这里跳过它，避免同一件事记两遍。
    """
    def on_console(msg):
        if msg.type != 'error':
            return
        if msg.text.startswith('Failed to load resource'):
            return
        console_errors.append(f'{label} console: {msg.text}')

    def on_response(resp):
        if resp.status < 400:
            return
        if is_allowed_failure(resp.status, resp.url):
            ALLOWED_FAILURES_HIT.add(f'{resp.status} {resp.url.split("?")[0]}')
            return
        console_errors.append(f'{label} http {resp.status}: {resp.url}')

    page.on('console', on_console)
    page.on('response', on_response)
    page.on('pageerror', lambda e: console_errors.append(f'{label} pageerror: {e}'))


def login_admin(page):
    """管理台登录：填用户名/密码 → 提交 → 等跳转到仪表盘。

    该套件在 e2e.sh 中排在其它集成测试之后，它们会各自登录管理员；管理员登录
    接口按 IP 限流 10 次/分钟（middleware.RateLimitByIP(admin-login)），累加后
    可能刚好撞窗返回 429。这里按产品的限流语义等待窗口滑过再重试，不绕过限流。
    """
    page.goto(BASE + '/admin/login', wait_until='networkidle')
    page.fill('input[placeholder="用户名"]', ADMIN_USER)
    page.fill('input[placeholder="密码"]', ADMIN_PASS)
    # 限流计数器每次请求都会重申 TTL（backend/internal/pkg/ratelimit.go 的 AllowN），
    # 所以被拒后必须保持 ≥1 分钟完全不再请求，让 key 自然过期；短间隔轮询重试
    # 反而会不断把窗口续期，永远出不去。最多等两个完整窗口。
    deadline = time.time() + 200
    last_status = 0
    while True:
        with page.expect_response(
            lambda r: '/admin/api/auth/login' in r.url and r.request.method == 'POST',
            timeout=20000,
        ) as resp_info:
            page.locator('button.submit').click()
        resp = resp_info.value
        last_status = resp.status
        if resp.status != 429:
            break
        if time.time() >= deadline:
            print(f'管理员登录持续被限流（429）：{resp.text()[:160]}', file=sys.stderr)
            break
        print('管理员登录触发跨套件 IP 限流（429），等待 65s 窗口过期后重试', file=sys.stderr)
        page.wait_for_timeout(65000)
    if last_status != 200:
        print(f'管理员登录响应 {last_status}：{resp.text()[:200]}', file=sys.stderr)
    page.wait_for_url(re.compile(r'/admin/(dashboard|short-urls)'), timeout=25000)
    page.wait_for_load_state('networkidle')


def create_admin_link(page, target):
    """在管理台短链页新建一条短链，返回 {uid, short_url}（从接口响应里取）。"""
    page.goto(BASE + '/admin/short-urls', wait_until='networkidle')
    page.wait_for_selector('.app-page__head', timeout=15000)
    with page.expect_response(lambda r: '/admin/api/short-urls' in r.url and r.request.method == 'POST', timeout=20000) as resp_info:
        page.locator('.app-page__head button', has_text='新建').first.click()
        page.wait_for_selector('.el-dialog', timeout=10000)
        page.fill('.el-dialog input[placeholder*="very/long/path"]', target)
        page.locator('.el-dialog__footer button', has_text='创建短链').click()
    resp = resp_info.value
    body = resp.json() if resp.status == 200 else {}
    data = body.get('data') or {}
    return {'uid': data.get('uid') or data.get('code') or '', 'short_url': data.get('short_url') or '', 'status': resp.status, 'raw': body}


def goto_member_tab(page, text):
    page.locator('.member-tab', has_text=text).click()
    page.wait_for_timeout(600)


with sync_playwright() as p:
    engine = getattr(p, E2E_BROWSER)
    launch_args = {'headless': True}
    if E2E_BROWSER == 'chromium':
        launch_args['args'] = ['--no-sandbox', '--disable-dev-shm-usage']
        if CHROME:
            launch_args['executable_path'] = CHROME
    browser = engine.launch(**launch_args)

    # ============================================================
    # 跨浏览器冒烟（v1.28）：真实栈下用 Firefox / WebKit 走一遍核心路径——
    # 登录页 → 管理员登录 → 仪表盘 → 短链列表 → 会员中心登录页；不建数据。
    # ============================================================
    if E2E_SMOKE:
        sctx = browser.new_context(viewport={'width': 1440, 'height': 1000})
        sp = sctx.new_page()
        watch(sp, f'{E2E_BROWSER}-smoke-admin')
        sp.goto(BASE + '/admin/login', wait_until='networkidle')
        check(f'[{E2E_BROWSER}] 冒烟: 管理台登录页可用', sp.locator('input[placeholder="用户名"]').count() == 1, sp.url)
        login_admin(sp)
        check(f'[{E2E_BROWSER}] 冒烟: 管理员登录成功进入仪表盘', '/admin/dashboard' in sp.url, sp.url)
        check(f'[{E2E_BROWSER}] 冒烟: 仪表盘侧栏与卡片渲染',
              sp.locator('.layout__aside').count() == 1 and sp.locator('.layout__menu .el-menu-item').count() >= 10,
              f"menu={sp.locator('.layout__menu .el-menu-item').count()}")
        sp.goto(BASE + '/admin/short-urls', wait_until='networkidle')
        # 懒加载路由 chunk + 页面过渡下，networkidle 可能早于页面首屏挂载；
        # 显式等待页头出现，避免 Firefox 偶发误报（v1.36）。
        short_urls_ready = True
        try:
            sp.locator('.app-page__head').first.wait_for(state='visible', timeout=10000)
        except Exception:
            short_urls_ready = False
        check(f'[{E2E_BROWSER}] 冒烟: 短链列表页渲染', short_urls_ready and sp.locator('.app-page__head').count() >= 1, sp.url)
        sp.goto(BASE + '/member/login', wait_until='networkidle')
        check(f'[{E2E_BROWSER}] 冒烟: 会员中心登录页可用', sp.locator('.login-card').count() == 1, sp.url)
        sp.goto(BASE + '/report.html', wait_until='domcontentloaded')
        check(f'[{E2E_BROWSER}] 冒烟: 公开举报页渲染', sp.locator('#report-target').count() == 1, sp.url)
        sctx.close()
        browser.close()
        print('\nSUMMARY passed=%d failed=%d (browser=%s smoke=1)' % (passed, failed, E2E_BROWSER))
        if failures:
            print('FAILURES:')
            for f in failures:
                print(' -', f)
        print('CONSOLE_ERRORS', console_errors)
        if failed or console_errors:
            raise SystemExit(1)
        raise SystemExit(0)

    # ============================================================
    # 1. 管理台：登录 → 创建短链 → 列表可见 → 跳转生效
    # ============================================================
    ctx = browser.new_context(viewport={'width': 1440, 'height': 1000})
    ctx.add_init_script(CSP_WATCH)
    page = ctx.new_page()
    watch(page, 'admin')

    page.goto(BASE + '/admin/login', wait_until='networkidle')
    check('管理台: 登录页可用（真实 nginx 下 SPA 入口 200）', page.locator('input[placeholder="用户名"]').count() == 1, page.url)

    login_admin(page)
    check('管理台: 管理员登录成功并进入仪表盘', '/admin/dashboard' in page.url, page.url)
    check('管理台: 登录后 /auth/me 会话生效（侧栏显示用户名）',
          bool(page.locator('.layout__aside').inner_text().strip()), page.locator('.layout__aside').inner_text()[:80])

    admin_target = f'https://example.com/e2e-admin-{SUFFIX}'
    created = create_admin_link(page, admin_target)
    admin_uid = created['uid']
    check('管理台: 创建短链接口 200 且返回短码', created['status'] == 200 and bool(admin_uid), f"{created['status']} {created['raw']}")
    if admin_uid:
        # 列表可见：按新建的短码搜索，行里出现该短码
        page.goto(BASE + '/admin/short-urls', wait_until='networkidle')
        page.fill('.app-toolbar input[placeholder*="搜索短码"]', admin_uid)
        # v1.35：列表页去掉「查询」按钮，回车即查询
        page.keyboard.press('Enter')
        page.wait_for_timeout(800)
        page.wait_for_timeout(900)
        list_text = page.locator('.app-table-wrap').inner_text() if page.locator('.app-table-wrap').count() else ''
        check('管理台: 新建短链在列表中可见', admin_uid in list_text, list_text[:160])
        # 跳转生效：不是 /admin/api 接口断言，而是浏览器真跟一次 302
        resp = page.request.get(f'{BASE}/{admin_uid}', max_redirects=0)
        loc = resp.headers.get('location', '')
        check('管理台: 短链跳转生效（302 -> 目标地址）', resp.status in (301, 302) and loc == admin_target, f'{resp.status} {loc}')
    else:
        skip('管理台: 列表可见与跳转断言', '未创建出短链')

    # P1-7: 公开 API 版本化：v1 规范路径带版本头，旧路径带弃用提示
    v1_resp = page.request.get(BASE + '/public/api/v1/short-urls')
    v1_headers = {k.lower(): v for k, v in v1_resp.headers.items()}
    check('公开 API: /public/api/v1 未认证返回 401 且带 X-DWZ-API-Version: v1',
          v1_resp.status == 401 and v1_headers.get('x-dwz-api-version') == 'v1' and 'deprecation' not in v1_headers,
          f"{v1_resp.status} {v1_headers.get('x-dwz-api-version')}")
    legacy_resp = page.request.get(BASE + '/public/api/short-urls')
    legacy_headers = {k.lower(): v for k, v in legacy_resp.headers.items()}
    check('公开 API: 旧版 /public/api 仍可用（401）并返回 Deprecation 与 successor Link',
          legacy_resp.status == 401 and legacy_headers.get('deprecation') == 'true'
          and '/public/api/v1/short-urls' in legacy_headers.get('link', ''),
          f"{legacy_resp.status} dep={legacy_headers.get('deprecation')} link={legacy_headers.get('link')}")

    # P1-5: 监控页短链健康巡检卡片 + P1-6 通知中心 / 全局搜索（真实 DB）
    page.goto(BASE + '/admin/monitor', wait_until='networkidle')
    page.wait_for_timeout(900)
    health_card = page.locator('[data-testid="health-card"]')
    check('管理台: 监控页展示短链健康巡检卡片', health_card.count() == 1 and '立即巡检' in health_card.inner_text(), health_card.inner_text()[:120] if health_card.count() else 'missing')
    page.locator('[data-testid="notif-trigger"]').click()
    page.wait_for_timeout(600)
    notif_panel = page.locator('[data-testid="notif-panel"]')
    check('管理台: 通知中心可打开且返回结构正常',
          notif_panel.count() == 1 and ('通知中心' in notif_panel.inner_text()) and ('暂无待办通知' in notif_panel.inner_text() or page.locator('.notif-item').count() >= 1),
          notif_panel.inner_text()[:140] if notif_panel.count() else 'missing')
    page.keyboard.press('Escape')
    page.wait_for_timeout(200)
    if admin_uid:
        page.keyboard.press('Control+k')
        page.wait_for_timeout(300)
        page.fill('.palette__search input', admin_uid)
        page.wait_for_timeout(1000)
        remote = page.locator('.palette__remote')
        check('管理台: 全局搜索命中新建短链并展示分组结果', remote.count() >= 1 and admin_uid in page.locator('.palette').inner_text(),
              page.locator('.palette').inner_text()[:160])
        if remote.count() >= 1:
            remote.first.click()
            page.wait_for_timeout(900)
            kw_input = page.locator('input[placeholder="搜索短码 / URL / 标题"]')
            check('管理台: 全局搜索结果跳转短链列表并还原关键词',
                  '/admin/short-urls' in page.url and 'keyword=' in page.url and kw_input.count() == 1 and kw_input.input_value() == admin_uid,
                  f"{page.url} kw={kw_input.input_value() if kw_input.count() else 'missing'}")
    else:
        skip('管理台: 全局搜索短链', '未创建出短链')

    # 真实响应头：收紧后的 CSP 与关键安全头在位
    hdr = page.request.get(BASE + '/admin/login')
    headers = {k.lower(): v for k, v in hdr.headers.items()}
    csp = headers.get('content-security-policy', '')
    check('响应头: CSP 存在且 script-src 为 self', "script-src 'self'" in csp, csp[:160])
    check('响应头: CSP 无 style-src unsafe-inline', "style-src" in csp and "'unsafe-inline'" not in csp.split('style-src')[1].split(';')[0], csp[:200])
    check('响应头: 关键安全头齐全（nosniff / SAMEORIGIN / Referrer-Policy）',
          headers.get('x-content-type-options') == 'nosniff'
          and headers.get('x-frame-options', '').upper() == 'SAMEORIGIN'
          and bool(headers.get('referrer-policy')), str({k: headers.get(k) for k in ('x-content-type-options', 'x-frame-options', 'referrer-policy')}))
    viol = sorted(set(page.evaluate('window.__cspViolations || []')))
    check('CSP: 管理台真实页面无 style/script 违规', not viol, str(viol[:5]))

    # ============================================================
    # 2. 会员端：注册 → 登录 → 会员中心 → 建链 / 概览
    # ============================================================
    mctx = browser.new_context(viewport={'width': 1280, 'height': 1000})
    mctx.add_init_script(CSP_WATCH)
    mp = mctx.new_page()
    watch(mp, 'member')

    username = ('e2e' + SUFFIX)[:24]
    email = f'{username}@example.com'
    password = 'Passw0rd!' + SUFFIX[:4]

    mp.goto(BASE + '/member/login', wait_until='networkidle')
    check('会员端: 登录页可用', mp.locator('.login-card').count() == 1, mp.url)

    # 注册：切到「注册」页签 → 填三个字段 → 勾选同意 → 提交
    mp.locator('.el-tabs__item', has_text='注册').click()
    mp.wait_for_timeout(300)
    mp.fill('input[placeholder="用户名"]', username)
    mp.fill('input[placeholder="邮箱"]', email)
    mp.fill('input[placeholder="密码"]', password)
    # 点 .el-checkbox__input 而不是整个 .el-checkbox：后者的文字里嵌着
    # 《用户协议》《隐私政策》两个链接，点在中心会落到链接上（新开标签页），
    # 复选框根本没勾上，提交时报「请先阅读并同意…」。
    mp.locator('.el-checkbox__input').first.click()
    mp.locator('button.submit').click()
    mp.wait_for_url(re.compile(r'/member/(?!login)'), timeout=20000)
    mp.wait_for_load_state('networkidle')
    mp.wait_for_timeout(800)
    check('会员端: 注册成功并自动登录进入会员中心', '/member/login' not in mp.url, mp.url)
    ss_token = mp.evaluate("sessionStorage.getItem('dwz_member_token')")
    doc_cookie = mp.evaluate("document.cookie") or ''
    member_cookie = next((c for c in mctx.cookies() if c['name'] == 'dwz_member_token'), {})
    cookie_meta = {k: v for k, v in member_cookie.items() if k != 'value'}
    check('会员端: 会员令牌仅存于 HttpOnly SameSite=Lax Cookie，不落入 JS 可读存储',
          ss_token is None and 'dwz_member_token' not in doc_cookie
          and member_cookie.get('httpOnly') is True
          and str(member_cookie.get('sameSite', '')).lower() == 'lax'
          and bool(member_cookie.get('value')),
          f"cookie_meta={cookie_meta} ss_token={ss_token!r} doc_cookie={doc_cookie[:80]!r}")
    check('会员端: 概览页渲染 3 个指标卡', mp.locator('.summary-card').count() == 3, str(mp.locator('.summary-card').count()))

    member_target = f'https://example.com/e2e-member-{SUFFIX}'
    mp.fill('.create-row input[placeholder="粘贴长网址"]', member_target)
    mp.fill('.create-row input[placeholder="标题（可选）"]', 'E2E ' + SUFFIX)
    with mp.expect_response(lambda r: '/member/api/links' in r.url and r.request.method == 'POST', timeout=20000) as mresp_info:
        mp.locator('.create-row button.el-button--primary', has_text='创建').click()
    mbody = mresp_info.value.json() if mresp_info.value.status == 200 else {}
    mdata = mbody.get('data') or {}
    member_uid = mdata.get('uid') or ''
    check('会员端: 创建短链成功并展示短链', bool(member_uid) and mp.locator('.create-result').count() == 1,
          f"{mresp_info.value.status} {mbody}")
    if mp.locator('.el-dialog__footer button').count():
        mp.locator('.el-dialog__footer button', has_text='关闭').last.click()
        mp.wait_for_timeout(300)

    goto_member_tab(mp, '我的短链')
    mt = mp.locator('.desktop-table').inner_text() if mp.locator('.desktop-table').count() else ''
    check('会员端: 新建短链出现在我的短链列表', bool(member_uid) and member_uid in mt, mt[:160])
    goto_member_tab(mp, '数据中心')
    mp.wait_for_timeout(900)
    # 新会员还没有点击数据：趋势图区显示空状态（.trend-col 为 0 是正常的），
    # 关键断言是「页面没被 null 数组打崩、KPI 正常渲染」——
    # 这里曾真实抓到一个缺陷：/member/api/overview 空数据时返回 null 数组，
    # 前端 overview.trend.length 直接 TypeError 把整个标签页打成白屏。
    mp.locator('.data-kpi').first.wait_for(state='visible', timeout=15000)
    # v1.26 数据中心新增「环比变化」KPI 卡，KPI 卡由 3 张变为 4 张。
    data_center_ok = mp.locator('.data-kpi').count() == 4 and mp.locator('.member-shell').count() == 1
    check('会员端: 数据中心渲染 KPI 卡（空数据不崩，趋势区走空状态）',
          data_center_ok and (mp.locator('.trend-col').count() >= 1 or mp.locator('.data-block .el-empty').count() >= 1),
          f"kpi={mp.locator('.data-kpi').count()} trend={mp.locator('.trend-col').count()}")
    goto_member_tab(mp, '账户设置')
    check('会员端: 账户设置渲染', mp.locator('.account-item').count() >= 1, str(mp.locator('.account-item').count()))

    if member_uid:
        r = mp.request.get(f'{BASE}/{member_uid}', max_redirects=0)
        check('会员端: 会员创建的短链跳转生效', r.status in (301, 302) and r.headers.get('location', '') == member_target,
              f"{r.status} {r.headers.get('location','')}")

    # 退出后用同一个账号再登录一次（验证真实登录路径，而不只是注册自动登录）
    mp.locator('button', has_text='退出').first.click()
    mp.wait_for_url(re.compile(r'/member/login'), timeout=15000)
    mp.wait_for_timeout(300)
    check('会员端: 退出后会员令牌 Cookie 已清除',
          not any(c['name'] == 'dwz_member_token' for c in mctx.cookies()),
          str([c['name'] for c in mctx.cookies()]))
    mp.fill('input[placeholder="用户名"]', username)
    mp.fill('input[placeholder="密码"]', password)
    mp.locator('button.submit').click()
    mp.wait_for_url(re.compile(r'/member/(?!login)'), timeout=20000)
    mp.wait_for_timeout(700)
    check('会员端: 退出后重新登录成功', '/member/login' not in mp.url, mp.url)
    relogin_cookie = next((c for c in mctx.cookies() if c['name'] == 'dwz_member_token'), {})
    ss_after_relogin = mp.evaluate("sessionStorage.getItem('dwz_member_token')")
    check('会员端: 重新登录后再次持有 HttpOnly 会员 Cookie 且仍不写 sessionStorage',
          relogin_cookie.get('httpOnly') is True and bool(relogin_cookie.get('value'))
          and ss_after_relogin is None,
          f"cookie_httpOnly={relogin_cookie.get('httpOnly')} ss={ss_after_relogin!r}")

    viol = sorted(set(mp.evaluate('window.__cspViolations || []')))
    check('CSP: 会员端真实页面无 style/script 违规', not viol, str(viol[:5]))

    # ============================================================
    # 3. 举报表单：提交 → 拿到查询编号 → 查询到状态
    # ============================================================
    rctx = browser.new_context(viewport={'width': 1280, 'height': 1000})
    rctx.add_init_script(CSP_WATCH)
    rp = rctx.new_page()
    watch(rp, 'report')
    rp.goto(BASE + '/report.html', wait_until='networkidle')
    check('举报页: static report.html 可访问且含表单', rp.locator('#report-target').count() == 1)

    # 举报对象必须是真实存在的短码（否则 report.php 返回 10026），用刚建的管理台短码
    reported_uid = admin_uid or member_uid
    if reported_uid:
        rp.fill('#report-target', reported_uid)
        rp.select_option('#report-reason', '诈骗钓鱼')
        rp.fill('#report-detail', f'E2E 自动化举报 {SUFFIX}')
        rp.fill('#report-contact', 'e2e@example.com')
        rp.locator('.report-form button[type=submit]').first.click()
        rp.wait_for_load_state('domcontentloaded')
        page_text = rp.locator('body').inner_text()
        ticket_match = re.search(r'([A-Z0-9]{12,20})', page_text)
        check('举报页: 提交成功页返回处理说明', '举报' in page_text, page_text[:160])
        ticket = ''
        m = re.search(r'查询编号[：:]\s*([A-Z0-9]{8,32})', page_text)
        if m:
            ticket = m.group(1)
        check('举报页: 提交后返回查询编号', bool(ticket), page_text[:200])
        if ticket:
            q = rp.request.get(f'{BASE}/report.php?ticket={ticket}&format=json')
            qbody = {}
            try:
                qbody = q.json()
            except Exception:
                qbody = {}
            check('举报页: 凭查询编号可查到处理状态', q.status == 200 and qbody.get('result') == 1 and bool((qbody.get('data') or {}).get('status')),
                  f'{q.status} {qbody}')
        # 未带编号的 GET 应回到表单页
        rp.goto(BASE + '/report.php', wait_until='domcontentloaded')
        check('举报页: GET /report.php 回到说明与表单页', 'report' in rp.url.lower() and rp.locator('form').count() >= 1, rp.url)
        viol = sorted(set(rp.evaluate('window.__cspViolations || []')))
        check('CSP: 举报页无 style/script 违规', not viol, str(viol[:5]))
    else:
        skip('举报提交与查询', '没有可用于举报的真实短码')

    rctx.close()
    mctx.close()
    ctx.close()
    browser.close()

print('\nSUMMARY passed=%d failed=%d' % (passed, failed))
if failures:
    print('FAILURES:')
    for f in failures:
        print(' -', f)
print('CONSOLE_ERRORS', console_errors)
if failed or console_errors:
    raise SystemExit(1)
