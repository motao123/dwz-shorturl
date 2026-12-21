<?php
/**
 * PHP 侧纯函数单元测试（零外部依赖，直接 php tests/php/function_test.php 运行）。
 *
 * 覆盖 includes/function.php 中不依赖数据库/配置的公共逻辑：
 * 反代信任链、URL 校验与私网拦截、短码/有效期校验、作用域哈希、base64url 编码。
 * 退出码 0 表示全部通过，1 表示存在失败。
 */
declare(strict_types=1);

require dirname(__DIR__, 2) . '/includes/function.php';

$passed = 0;
$failed = 0;
function check(string $name, bool $cond, string $detail = ''): void {
    global $passed, $failed;
    if ($cond) {
        $passed++;
        echo "PASS  $name\n";
        return;
    }
    $failed++;
    echo "FAIL  $name" . ($detail !== '' ? " — $detail" : '') . "\n";
}

// ---- trusted_proxy_match ----
check('trusted_proxy_match: exact ip', trusted_proxy_match('127.0.0.1', array('127.0.0.1')) === true);
check('trusted_proxy_match: ip not listed', trusted_proxy_match('10.0.0.9', array('127.0.0.1')) === false);
check('trusted_proxy_match: CIDR hit', trusted_proxy_match('10.1.2.3', array('10.1.0.0/16')) === true);
check('trusted_proxy_match: CIDR miss', trusted_proxy_match('10.2.0.1', array('10.1.0.0/16')) === false);
check('trusted_proxy_match: invalid ip', trusted_proxy_match('not-an-ip', array('127.0.0.1')) === false);
check('trusted_proxy_match: non-array proxies', trusted_proxy_match('127.0.0.1', null) === false);

// ---- validate_long_url / 私网拦截（返回 [ok, msg, code]）----
$ok = validate_long_url('https://example.com/a?b=1', true);
check('validate_long_url: 正常 https 通过', is_array($ok) && $ok[0] === true, json_encode($ok, JSON_UNESCAPED_UNICODE));
$ok = validate_long_url('javascript:alert(1)', true);
check('validate_long_url: 拒绝 javascript 协议', is_array($ok) && $ok[0] === false);
$ok = validate_long_url('file:///etc/passwd', true);
check('validate_long_url: 拒绝 file 协议', is_array($ok) && $ok[0] === false);
$ok = validate_long_url('http://127.0.0.1/admin', true);
check('validate_long_url: 拒绝环回地址', is_array($ok) && $ok[0] === false && $ok[2] === 10004);
$ok = validate_long_url('http://10.0.0.5/x', true);
check('validate_long_url: 拒绝内网 10.x', is_array($ok) && $ok[0] === false && $ok[2] === 10004);
$ok = validate_long_url('http://169.254.169.254/latest/meta-data', true);
check('validate_long_url: 拒绝云元数据地址', is_array($ok) && $ok[0] === false && $ok[2] === 10004);
$ok = validate_long_url('', true);
check('validate_long_url: 空字符串拒绝', is_array($ok) && $ok[0] === false && $ok[2] === 10001);
$ok = validate_long_url('https://user:pass@example.com/x', true);
check('validate_long_url: 拒绝带凭据 URL', is_array($ok) && $ok[0] === false);

// ---- validate_custom_code（v1.27 统一规则：3-16 位 [a-z0-9_-]，保留路径拒绝）----
check('validate_custom_code: 6 位合法短码', validate_custom_code('abc123') === true);
check('validate_custom_code: 8 位合法短码', validate_custom_code('a0b1c2d3') === true);
check('validate_custom_code: 3 位最短合法短码', validate_custom_code('abc') === true);
check('validate_custom_code: 16 位最长合法短码', validate_custom_code('abcdefghijklmnop') === true);
check('validate_custom_code: 数字 6-9 合法', validate_custom_code('abc129') === true);
check('validate_custom_code: 连字符与下划线合法', validate_custom_code('spring-sale_2') === true);
check('validate_custom_code: 过短拒绝（2 位）', validate_custom_code('ab') === false);
check('validate_custom_code: 过长拒绝（17 位）', validate_custom_code('abcdefghijklmnopq') === false);
check('validate_custom_code: 大写字母拒绝', validate_custom_code('Abc123') === false);
check('validate_custom_code: 非字母数字开头拒绝', validate_custom_code('-abc123') === false && validate_custom_code('_abc123') === false);
check('validate_custom_code: 系统保留路径拒绝', validate_custom_code('member') === false && validate_custom_code('admin') === false && validate_custom_code('assets') === false);
check('validate_custom_code: 空值视为自动生成', validate_custom_code('') === true);

// ---- validate_expire_days（合法值返回天数，非法返回 false）----
check('validate_expire_days: 0 永久有效', validate_expire_days(0) === 0);
check('validate_expire_days: 允许 7 天', validate_expire_days(7) === 7);
check('validate_expire_days: 非法值返回 false', validate_expire_days(999) === false);
check('validate_expire_days: 负数返回 false', validate_expire_days(-5) === false);
check('validate_expire_days: 空值按 0 处理', validate_expire_days('') === 0);

// ---- 作用域哈希 ----
$h1 = url_scope_hash('https://example.com/x', url_scope_key(null));
$h2 = url_scope_hash('https://example.com/x', url_scope_key(null));
$h3 = url_scope_hash('https://example.com/x', url_scope_key(7));
check('url_scope_hash: 同作用域确定性', $h1 === $h2 && strlen($h1) === 32);
check('url_scope_hash: 不同作用域哈希不同', $h1 !== $h3);
check('url_scope_key: 匿名与会员作用域不同', url_scope_key(null) !== url_scope_key(7));

// ---- base64url_encode ----
$enc = base64url_encode("\xfb\xff\xfe");
check('base64url_encode: 无 + / = 字符', strpbrk($enc, '+/=') === false, $enc);
check('base64url_encode: 可解码还原', base64_decode(strtr($enc, '-_', '+/')) === "\xfb\xff\xfe");

// ---- 会员安全：TOTP / 恢复码 / 设备名 ----
if (!defined('IN_CRONLITE')) define('IN_CRONLITE', true);
require dirname(__DIR__, 2) . '/includes/member_security.php';

// RFC 6238 test vector: secret = base32("12345678901234567890"), decode must round-trip.
$rfcSecret = 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ';
check('member_base32_decode: RFC 4648 解码', member_base32_decode('MZXW6===') === 'foo');
check('member_base32_decode: 忽略空格与小写', member_base32_decode('gezd gnbv gy3t qojq gezd gnbv gy3t qojq') === '12345678901234567890');
check('member_totp_code: RFC 6238 时间 59s -> 287082', member_totp_code($rfcSecret, intdiv(59, 30)) === '287082', member_totp_code($rfcSecret, intdiv(59, 30)));
check('member_totp_code: RFC 6238 时间 1111111109s', member_totp_code($rfcSecret, intdiv(1111111109, 30)) === '081804', member_totp_code($rfcSecret, intdiv(1111111109, 30)));
check('member_totp_validate: 当前窗口通过', member_totp_validate('287082', $rfcSecret, 1, 59) === true);
check('member_totp_validate: +/-1 窗口容错（上一窗口）', member_totp_validate(member_totp_code($rfcSecret, intdiv(59, 30) - 1), $rfcSecret, 1, 59) === true);
check('member_totp_validate: 超出窗口拒绝', member_totp_validate(member_totp_code($rfcSecret, intdiv(59, 30) - 2), $rfcSecret, 1, 59) === false);
check('member_totp_validate: 非 6 位数字拒绝', member_totp_validate('12345', $rfcSecret, 1, 59) === false && member_totp_validate('abcdef', $rfcSecret, 1, 59) === false);
check('member_totp_validate: 空密钥拒绝', member_totp_validate('287082', '', 1, 59) === false);

$stored = json_encode(array(member_recovery_hash('ABCDE-FGHJK'), member_recovery_hash('22222-33333')));
$matched = false;
$next = member_recovery_consume_json($stored, 'abcde fghjk', $matched);
check('member_recovery_consume_json: 大小写/空格容错命中并移除', $matched === true && member_recovery_count($next) === 1);
$matched = false;
member_recovery_consume_json($next, 'ABCDE-FGHJK', $matched);
check('member_recovery_consume_json: 同一恢复码不可复用', $matched === false);
$matched = false;
member_recovery_consume_json($next, '22222-33333', $matched);
check('member_recovery_consume_json: 另一个恢复码仍可用', $matched === true);
$matched = false;
member_recovery_consume_json('not-json', '22222-33333', $matched);
check('member_recovery_consume_json: 损坏存储拒绝', $matched === false);
check('member_recovery_count: 非法值返回 0', member_recovery_count('') === 0);

check('member_device_name: iPhone Safari', member_device_name('Mozilla/5.0 (iPhone) Version/17.0 Mobile Safari/604.1') === 'Safari · iPhone');
check('member_device_name: 微信内置浏览器', member_device_name('Mozilla/5.0 MicroMessenger/8.0') === '微信');
check('member_device_name: 空 UA', member_device_name('') === '未知设备');

if (function_exists('openssl_encrypt')) {
    $enc = member_totp_encrypt('JBSWY3DPEHPK3PXP', 'test-member-secret');
    check('member_totp_encrypt: v1 格式且不含明文', strpos($enc, 'v1:') === 0 && strpos($enc, 'JBSWY3DPEHPK3PXP') === false);
    check('member_totp_decrypt: 正确密钥还原', member_totp_decrypt($enc, 'test-member-secret') === 'JBSWY3DPEHPK3PXP');
    check('member_totp_decrypt: 错误密钥失败', member_totp_decrypt($enc, 'wrong-secret') === '');
    check('member_totp_decrypt: 篡改密文失败', member_totp_decrypt(substr($enc, 0, -4) . 'AAAA', 'test-member-secret') === '');
}


// ---- 举报查询编号与对外状态（P2-2）----
$tk = report_generate_ticket();
check('report_generate_ticket: 16 位 base32', (bool)preg_match('/^[A-Z2-7]{16}$/', $tk), $tk);
$tk2 = report_generate_ticket();
check('report_generate_ticket: 两次生成不同', $tk !== $tk2);
check('report_normalize_ticket: 大小写/连字符/空格容错', report_normalize_ticket(' ' . strtolower(substr($tk, 0, 4)) . '-' . substr($tk, 4) . ' ') === $tk);
check('report_normalize_ticket: 非法字符拒绝', report_normalize_ticket('K7Q2M4XZ!B3N5V7A') === '');
check('report_normalize_ticket: 空值拒绝', report_normalize_ticket('   ') === '');
check('report_normalize_ticket: 过长拒绝', report_normalize_ticket(str_repeat('A', 33)) === '');
check('report_feedback_label: removed', report_feedback_label('removed') === '已确认违规并处理');
check('report_feedback_label: dismissed', report_feedback_label('dismissed') === '未发现违规');
check('report_feedback_label: need_info', report_feedback_label('need_info') === '需要补充信息');
check('report_feedback_label: 未知结果回落为处理中', report_feedback_label('whatever') === '处理中');
$row = array(
    'ticket' => $tk,
    'uid' => 'abc123',
    'reviewed' => 1,
    'feedback_result' => 'removed',
    'feedback_note' => '已停止跳转并删除',
    'feedback_at' => '2026-12-17 10:00:00',
    'created_at' => '2026-12-16 09:00:00',
    // 以下是隐私字段：绝不许出现在对外响应里
    'ip' => '203.0.113.9',
    'contact' => 'reporter@example.com',
    'detail' => '我的详细说明',
);
$pub = report_public_status($row);
check('report_public_status: 返回处理结果与说明', $pub['result'] === 'removed' && $pub['result_label'] === '已确认违规并处理' && $pub['note'] === '已停止跳转并删除');
check('report_public_status: reviewed 归一为布尔', $pub['reviewed'] === true);
$pubJson = json_encode($pub, JSON_UNESCAPED_UNICODE);
check('report_public_status: 不泄露 IP', strpos($pubJson, '203.0.113.9') === false, $pubJson);
check('report_public_status: 不泄露联系方式', strpos($pubJson, 'reporter@example.com') === false, $pubJson);
check('report_public_status: 不泄露详细说明', strpos($pubJson, '我的详细说明') === false, $pubJson);
check('report_public_status: 非数组输入返回 null', report_public_status(null) === null);
check('report_looks_like_email: 合法邮箱', report_looks_like_email('reporter@example.com') === true);
check('report_looks_like_email: 非邮箱拒绝', report_looks_like_email('微信 abc123') === false);
check('report_looks_like_email: 含换行拒绝（头注入）', report_looks_like_email("a@b.com\r\nBcc: x@y.com") === false);
check('report_looks_like_email: 空值拒绝', report_looks_like_email('') === false);

// ---- 品牌页共享样式（P3-3：CSP 收紧后不再允许 style-src 'unsafe-inline'）----
// assets/brand.css 是唯一来源：Go 侧 go:embed 同一份文本，nginx CSP 用它的
// sha256 作唯一内联白名单。三处漂移会让品牌页样式在浏览器里被整块拦掉。
$brandCss = brand_page_css();
check('brand_page_css: 读取到 assets/brand.css', strlen($brandCss) > 500, (string)strlen($brandCss));
check('brand_page_css: 含暗色适配', strpos($brandCss, 'prefers-color-scheme:dark') !== false);
check('brand_page_css: 含品牌色变量', strpos($brandCss, '--pg-brand:') !== false && strpos($brandCss, '--pg-brand-fill:') !== false);
check('brand_page_css: 不再使用内联脚本依赖', strpos($brandCss, '<script') === false);
check('brand_page_css: 多次调用结果一致（static 缓存）', brand_page_css() === $brandCss);

$pwHtml = password_page_html('abc12345', '密码错误，请重试');
check('password_page_html: 内联共享品牌样式', strpos($pwHtml, $brandCss) !== false);
check('password_page_html: 保留暗色适配与错误文案', strpos($pwHtml, 'prefers-color-scheme:dark') !== false && strpos($pwHtml, '密码错误，请重试') !== false);
check('password_page_html: 保留品牌返回入口与 noindex', strpos($pwHtml, '返回短网址首页') !== false && strpos($pwHtml, 'noindex') !== false);
check('password_page_html: 不含内联脚本', strpos($pwHtml, '<script') === false);
check('password_page_html: 仍提交到当前 URL（空 action）', strpos($pwHtml, 'action=""') !== false);
check('password_page_html: 无错误时不渲染错误提示', strpos(password_page_html('abc12345', ''), 'class="err"') === false);

// Go 侧内联副本必须与 assets/brand.css 字节一致（build_assets.php 负责同步）
$goCopy = dirname(__DIR__, 2) . '/backend/internal/handler/brand_page.css';
check('brand_page.css: Go 侧副本存在', is_file($goCopy));
if (is_file($goCopy)) {
    check('brand_page.css: 与 assets/brand.css 字节一致', file_get_contents($goCopy) === $brandCss);
}

// nginx CSP 必须带这份 CSS 的 sha256，且不得再有 unsafe-inline
$nginx = @file_get_contents(dirname(__DIR__, 2) . '/deploy/docker/web/nginx.conf');
check('nginx.conf: 可读', is_string($nginx) && $nginx !== '');
if (is_string($nginx) && $nginx !== '') {
    $hash = 'sha256-' . base64_encode(hash('sha256', $brandCss, true));
    check('nginx.conf: CSP 含品牌页样式 hash', strpos($nginx, $hash) !== false, $hash);
    check("nginx.conf: style-src 不再含 'unsafe-inline'", strpos($nginx, "style-src 'self' 'unsafe-inline'") === false);
    check("nginx.conf: CSP 禁止 object-src", strpos($nginx, "object-src 'none'") !== false);
}

// 静态页样式必须外置（404 / report / stats 不再自带 <style>）
foreach (array('404.html', 'report.html', 'stats.php') as $page) {
    $html = (string)@file_get_contents(dirname(__DIR__, 2) . '/' . $page);
    check("$page: 不再含内联 <style> 块", strpos($html, '<style') === false);
    check("$page: 引用外置样式表", strpos($html, 'assets/brand.min.css') !== false || strpos($html, 'assets/stats.min.css') !== false);
}

// 首页与站点页不应再有内联 style 属性（CSP 收紧后会被拦）
foreach (array('index.html', 'site/index.html') as $page) {
    $html = (string)@file_get_contents(dirname(__DIR__, 2) . '/' . $page);
    check("$page: 无内联 style 属性", (bool)preg_match('/\sstyle\s*=\s*["\']/', $html) === false);
}


// ---- 首页 SEO 渲染纯函数（includes/home_render.php）----
require_once dirname(__DIR__, 2) . '/includes/home_render.php';
$homeTpl = '<title>x</title>'
    . '<meta name="keywords" content="old"><meta name="description" content="old"><meta name="robots" content="old">'
    . '<link rel="canonical" href="/">'
    . '<meta property="og:title" content="old"><meta property="og:description" content="old"><meta property="og:site_name" content="old">'
    . '<meta property="og:image" content="old"><meta property="og:image:alt" content="old"><meta property="og:url" content="/">'
    . '<meta name="twitter:card" content="old"><meta name="twitter:image" content="old"><meta name="twitter:title" content="old"><meta name="twitter:description" content="old">'
    . '<meta name="baidu-site-verification" content="old">'
    . '<script type="application/ld+json">{}</script>'
    . '<script src="./assets/app.min.js"></script>'
    . '<script src="./assets/public-i18n.js" defer></script>'
    . '<!-- 百度统计 --><script>PLACEHOLDER_BAIDU_TONGJI_ID</script>'
    . '<!-- Google Analytics --><script>G-PLACEHOLDER</script></body>'
    . '<p id="seo-copyright">old</p><p id="seo-filing">old</p>';
$homeCfg = array(
    'site.name' => '测试站点',
    'site.icp' => '陕ICP备00000000号',
    'site.contact_email' => 'hi@example.com',
    'seo.title' => '标题 <b>&"',
    'seo.description' => '描述内容',
    'seo.keywords' => '短网址,短链',
    'seo.baidu_verify' => 'codeva-XYZ',
);
$rendered = home_render_html($homeTpl, $homeCfg, 'https://links.example.com/');
check('home_render: 标题转义且写入', strpos($rendered, '<title>标题 &lt;b&gt;&amp;&quot;</title>') !== false && strpos($rendered, '标题 <b>') === false);
check('home_render: canonical/og:url 使用配置域名绝对地址', strpos($rendered, 'href="https://links.example.com/"') !== false && strpos($rendered, 'og:url" content="https://links.example.com/"') !== false);
check('home_render: og:image 相对路径升级为绝对地址', strpos($rendered, 'og:image" content="https://links.example.com/assets/og-cover.png"') !== false);
check('home_render: keywords/description/robots 替换', strpos($rendered, 'content="短网址,短链"') !== false && strpos($rendered, 'content="描述内容"') !== false && strpos($rendered, 'name="robots" content="index, follow, max-image-preview:large"') !== false);
check('home_render: 站长验证 meta 按配置输出（空则移除）', strpos($rendered, 'baidu-site-verification" content="codeva-XYZ"') !== false && strpos($rendered, 'msvalidate.01') === false);
check('home_render: 未配置统计 ID 时移除整段脚本', strpos($rendered, '百度统计') === false && strpos($rendered, 'Google Analytics') === false && strpos($rendered, 'PLACEHOLDER') === false);
// 回归（v1.20.1）：语言切换脚本位于统计注释之前，移除统计脚本块后仍必须保留；
// 若误放在 Google Analytics 注释之后会被「注释 → </body>」正则一并吞掉（预览验证发现）。
check('home_render: 未配置统计 ID 时仍保留 public-i18n.js 语言脚本', strpos($rendered, 'assets/public-i18n.js') !== false && strpos($rendered, 'app.min.js') !== false);
check('home_render: 页脚输出版权/备案/联系邮箱并转义', strpos($rendered, 'seo-filing') !== false && strpos($rendered, '陕ICP备00000000号') !== false && strpos($rendered, 'mailto:hi@example.com') !== false);
check('home_render: JSON-LD 含站点名与配置域名', strpos($rendered, '测试站点') !== false && strpos($rendered, 'https://links.example.com/') !== false && strpos($rendered, '"@type":"WebApplication"') !== false);

// ---- rate_limit：文件锁固定窗口语义（与 Go pkg.RateLimiter 对齐）----
$rlDir = sys_get_temp_dir() . '/dwz-rl-test-' . getmypid() . '-' . bin2hex(random_bytes(4));
$rate_limit_dir = $rlDir;
$rlKey = 'ut-fixed:' . bin2hex(random_bytes(4));
$rlFile = $rlDir . '/' . md5($rlKey) . '.rl';
check('rate_limit: 首次放行', rate_limit($rlKey, 2, 60) === true);
check('rate_limit: 窗口内第二次放行', rate_limit($rlKey, 2, 60) === true);
check('rate_limit: 超过上限拒绝', rate_limit($rlKey, 2, 60) === false);
$rlRaw = json_decode((string)@file_get_contents($rlFile), true);
check('rate_limit: 被拒不消耗额度且窗口起点不变', is_array($rlRaw) && (int)$rlRaw['count'] === 2 && isset($rlRaw['start']));
$rlStart = is_array($rlRaw) ? (int)$rlRaw['start'] : 0;
// 模拟窗口已经到期（start 早于 window 之前）：下一次请求重置为 1 并放行。
$rlStaleStart = time() - 61;
file_put_contents($rlFile, json_encode(array('start' => $rlStaleStart, 'count' => 2)));
check('rate_limit: 窗口到期后重置并放行', rate_limit($rlKey, 2, 60) === true);
$rlAfter = json_decode((string)@file_get_contents($rlFile), true);
check('rate_limit: 重置后窗口起点刷新且计数为 1', is_array($rlAfter) && (int)$rlAfter['count'] === 1 && (int)$rlAfter['start'] > $rlStaleStart && (int)$rlAfter['start'] >= $rlStart, json_encode($rlAfter));
// cost：一次消耗多个额度；剩余不足时整体拒绝且计数不变。
$rlCostKey = 'ut-cost:' . bin2hex(random_bytes(4));
$rlCostFile = $rlDir . '/' . md5($rlCostKey) . '.rl';
check('rate_limit: cost 一次消耗多个额度', rate_limit($rlCostKey, 5, 60, 3) === true);
check('rate_limit: cost 剩余额度不足时拒绝', rate_limit($rlCostKey, 5, 60, 3) === false);
$rlCostRaw = json_decode((string)@file_get_contents($rlCostFile), true);
check('rate_limit: cost 被拒后计数保持不变', is_array($rlCostRaw) && (int)$rlCostRaw['count'] === 3, json_encode($rlCostRaw));
check('rate_limit: 被拒后剩余额度仍可被较小 cost 使用', rate_limit($rlCostKey, 5, 60, 2) === true);
rate_limit_reset($rlCostKey);
check('rate_limit: reset 清除计数后可重新使用完整额度', rate_limit($rlCostKey, 5, 60, 3) === true);
// max<=0 与 Go AllowN 一致：不限流，且无需写文件。
$rlUnlimitedKey = 'ut-unlimited:' . bin2hex(random_bytes(4));
$rlUnlimitedOk = true;
for ($i = 0; $i < 50; $i++) {
    if (rate_limit($rlUnlimitedKey, 0, 60) !== true) { $rlUnlimitedOk = false; break; }
}
check('rate_limit: max<=0 视为不限流（不创建桶文件）', $rlUnlimitedOk && !is_file($rlDir . '/' . md5($rlUnlimitedKey) . '.rl'));
// 清理临时目录
foreach ((glob($rlDir . '/*.rl') ?: array()) as $rlF) { @unlink((string)$rlF); }
@rmdir($rlDir);
$rate_limit_dir = '';

// ---- 统计可信与隐私基线（v1.13）：机器人识别 / IP 存储策略 ----
check('analytics: 无配置时默认开启过滤机器人', analytics_filter_bots_enabled() === true);
check('analytics: 无配置时默认 IP 存储策略为 truncate', analytics_ip_storage_mode() === 'truncate');
check('analytics: Chrome 桌面 UA 不判定为机器人', analytics_is_bot_user_agent('Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36') === false);
check('analytics: iPhone Safari UA 不判定为机器人', analytics_is_bot_user_agent('Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1') === false);
check('analytics: 空 UA 判定为机器人', analytics_is_bot_user_agent('') === true);
foreach (array(
    'Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)',
    'facebookexternalhit/1.1',
    'curl/8.5.0',
    'python-requests/2.32.3',
    'Mozilla/5.0 HeadlessChrome/131.0',
    'Slackbot-LinkExpanding 1.0',
    'Go-http-client/1.1',
) as $botUa) {
    check('analytics: 机器人 UA 命中 — ' . substr($botUa, 0, 24), analytics_is_bot_user_agent($botUa) === true);
}
check('analytics: full 模式保留完整 IP', analytics_mask_ip('203.0.113.45', 'full') === '203.0.113.45');
check('analytics: truncate 模式 IPv4 保留 /24', analytics_mask_ip('203.0.113.45', 'truncate') === '203.0.113.0');
check('analytics: truncate 模式 IPv6 保留 /48', analytics_mask_ip('2001:db8:abcd:1234::1', 'truncate') === '2001:db8:abcd::');
check('analytics: none 模式不保存 IP', analytics_mask_ip('203.0.113.45', 'none') === '');
check('analytics: 非法 IP 在 truncate 模式丢弃', analytics_mask_ip('not-an-ip', 'truncate') === '');
$h1 = analytics_mask_ip('203.0.113.45', 'hash');
$h2 = analytics_mask_ip('203.0.113.45', 'hash');
check('analytics: hash 模式输出稳定伪匿名且不泄露 IP', strlen($h1) === 34 && strpos($h1, 'h:') === 0 && $h1 === $h2 && strpos($h1, '203') === false, $h1);

// ---- 条件重定向规则（v1.16）：双栈契约矩阵 + GeoIP 映射 ----
// 与 Go 侧 TestRedirectRulesContract 共用 tests/contracts/redirect_rules_cases.json：
// 两边任何一方语义漂移都会在这里或 Go 单测里立即失败。
$contractFile = dirname(__DIR__, 2) . '/tests/contracts/redirect_rules_cases.json';
$contractRaw = @file_get_contents($contractFile);
$contract = $contractRaw !== false ? json_decode($contractRaw, true) : null;
check('redirect-rules: 契约用例文件可读', is_array($contract) && isset($contract['cases']) && count($contract['cases']) >= 40, $contractFile);
if (is_array($contract) && isset($contract['cases'])) {
    foreach ($contract['cases'] as $case) {
        $cc = $case['context'];
        $res = link_rule_evaluate($case['rules'], array(
            'uid' => $cc['uid'],
            'ua' => $cc['ua'],
            'accept_language' => $cc['accept_language'],
            'ip' => $cc['ip'],
            'country' => $cc['country'],
            'query' => $cc['query'],
        ));
        $exp = $case['expect'];
        $matched = $res['target'] !== '';
        check('redirect-rules: ' . $case['name'],
            $res['target'] === $exp['target'] && $res['rule_id'] === $exp['rule_id'] && $matched === $exp['matched'],
            json_encode($res, JSON_UNESCAPED_UNICODE) . ' want ' . json_encode($exp, JSON_UNESCAPED_UNICODE));
    }
}
// 数据库行形态：conditions / targets 以 JSON 字符串传入时同样能解码求值。
$dbStyle = link_rule_evaluate(array(array(
    'id' => 21, 'priority' => 10, 'enabled' => true,
    'conditions' => '{"devices":["mobile"]}',
    'action' => 'ab', 'target_url' => '',
    'targets' => '[{"url":"https://example.com/a","weight":100}]',
)), array('uid' => 'abc123', 'ua' => 'Mozilla/5.0 (iPhone) Mobile Safari', 'accept_language' => '', 'ip' => '203.0.113.1', 'country' => '', 'query' => array()));
check('redirect-rules: JSON 字符串列可直接解码求值', $dbStyle['target'] === 'https://example.com/a' && $dbStyle['rule_id'] === 21, json_encode($dbStyle));
check('redirect-rules: 空规则集返回未命中', link_rule_evaluate(array(), array()) === array('target' => '', 'rule_id' => 0));
check('redirect-rules: 未知动作/空规则项不崩溃', link_rule_evaluate(array('bad', array('id' => 1, 'enabled' => true, 'conditions' => '{}', 'action' => 'proxy')), array())['target'] === '');

// GeoIP：中文国名 → ISO 代码映射与 ip2region 读取（未配置数据库时返回空串）。
check('geoip: 中国 → CN', geoip_country_code_from_region('中国|0|广东省|深圳市|电信') === 'CN');
check('geoip: 美国 → US', geoip_country_code_from_region('美国|0|0|0|0') === 'US');
check('geoip: 中国台湾 → TW', geoip_country_code_from_region('中国台湾|0|0|0') === 'TW');
check('geoip: 未知或空区域返回空串', geoip_country_code_from_region('') === '' && geoip_country_code_from_region('0|0|0|0') === '');
check('geoip: 英文双字母代码兜底大写', geoip_country_code_from_region('us|0|0|0') === 'US');
check('geoip: 未配置数据库时返回空串', geoip_country_code('8.8.8.8') === '');

// 批量轻量一致性：设备识别与语言前缀
check('redirect-rules: iPad 先判平板再判移动', link_rule_detect_device('Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) Mobile/15E148 Safari/604.1') === 'tablet');
check('redirect-rules: Android 无 Mobile 判平板', link_rule_detect_device('Mozilla/5.0 (Linux; Android 14; Pixel Tablet) Chrome/131.0') === 'tablet');
check('redirect-rules: 空 UA 判桌面', link_rule_detect_device('') === 'desktop');
check('redirect-rules: 语言 q=0 不可接受', link_rule_match_language('zh-CN;q=0, en;q=0.8', array('zh')) === false);
check('redirect-rules: 语言前缀命中 zh-CN', link_rule_match_language('zh-CN,zh;q=0.9', array('zh')) === true);

// ---- 增长体验（v1.19）：查询参数透传 + Open Graph 预览页 ----
$q = append_forward_query('https://example.com/a', array('utm_source' => 'wechat', 'x' => '1'), 'uid');
check('forward-query: 向普通目标追加参数', $q === 'https://example.com/a?utm_source=wechat&x=1', $q);
$q = append_forward_query('https://example.com/a?x=1&utm_source=target', array('x' => '2', 'utm_source' => 'visitor', 'y' => '3'), '');
$parsed = array();
parse_str((string)parse_url($q, PHP_URL_QUERY), $parsed);
check('forward-query: 合并查询串且目标已有同名参数优先', $parsed === array('x' => '1', 'utm_source' => 'target', 'y' => '3'), $q);
$q = append_forward_query('https://example.com/a#frag', array('y' => '2', 'uid' => 'abc123'), 'uid');
check('forward-query: 保留 fragment 且排除路由参数 uid', $q === 'https://example.com/a?y=2#frag', $q);
check('forward-query: 空查询串保持原目标', append_forward_query('https://example.com/a', array(), '') === 'https://example.com/a');
check('forward-query: 非法目标原样返回', append_forward_query('not a url', array('a' => '1'), '') === 'not a url');
$q = append_forward_query('https://example.com/a', array('tag' => array('a', 'b')), '');
check('forward-query: 数组参数值保留', $q === 'https://example.com/a?tag%5B0%5D=a&tag%5B1%5D=b', $q);

$html = link_preview_page_html('abc123', '春季"活动" <script>x</script>', '限时 5 折 & 包邮', 'https://cdn.example.com/og.png?a=1&b=2', 'https://example.com/landing?x=1', '备用标题');
check('og-preview: 输出 og:title 且转义HTML', strpos($html, 'property="og:title" content="春季&quot;活动&quot; &lt;script&gt;x&lt;/script&gt;"') !== false && strpos($html, '<script>x</script>') === false, substr($html, 0, 240));
check('og-preview: 输出 og:description 转义与号', strpos($html, 'property="og:description" content="限时 5 折 &amp; 包邮"') !== false);
check('og-preview: 输出 og:image 与 twitter:image 及大图卡片', strpos($html, 'property="og:image" content="https://cdn.example.com/og.png?a=1&amp;b=2"') !== false && strpos($html, 'name="twitter:card" content="summary_large_image"') !== false);
check('og-preview: 输出 og:url 指向短链与继续访问按钮', strpos($html, 'property="og:url" content="') !== false && strpos($html, 'href="https://example.com/landing?x=1"') !== false);
$html2 = link_preview_page_html('abc123', '', '仅描述', '', 'https://example.com/x', '默认标题');
check('og-preview: 无自定义标题回退链接标题、无图时 summary 且无 og:image',
    strpos($html2, 'content="默认标题"') !== false && strpos($html2, 'name="twitter:card" content="summary"') !== false && strpos($html2, 'property="og:image"') === false);

// ---- 转化归因（v1.21）：跳转目标附加/覆盖 dwz_cid 点击标识 ----
check('tracking-param: 无查询串时追加 dwz_cid', append_tracking_param('https://example.com/a', 'dwz_cid', 'abc123') === 'https://example.com/a?dwz_cid=abc123');
$q = append_tracking_param('https://example.com/a?b=1#frag', 'dwz_cid', 'abc123');
check('tracking-param: 保留原有参数与 fragment', $q === 'https://example.com/a?b=1&dwz_cid=abc123#frag', $q);
$q = append_tracking_param('https://example.com/a?dwz_cid=old&a=1', 'dwz_cid', 'new');
$parsed = array();
parse_str((string)parse_url($q, PHP_URL_QUERY), $parsed);
check('tracking-param: 覆盖已有同名参数且保留其他参数', $parsed === array('dwz_cid' => 'new', 'a' => '1') && substr_count($q, 'dwz_cid=') === 1, $q);
check('tracking-param: 保留端口', append_tracking_param('https://example.com:8443/p?x=1', 'dwz_cid', 'z') === 'https://example.com:8443/p?x=1&dwz_cid=z');
check('tracking-param: 非 http(s) 目标原样返回', append_tracking_param('ftp://example.com/a', 'dwz_cid', 'z') === 'ftp://example.com/a');
check('tracking-param: 非法目标原样返回', append_tracking_param('not a url', 'dwz_cid', 'z') === 'not a url');
check('tracking-param: 空 key 原样返回', append_tracking_param('https://example.com/a', '', 'z') === 'https://example.com/a');

echo "\nSUMMARY passed=$passed failed=$failed\n";
exit($failed > 0 ? 1 : 0);
