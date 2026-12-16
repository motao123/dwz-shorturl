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

// ---- validate_custom_code ----
check('validate_custom_code: 6 位合法短码', validate_custom_code('abc123') === true);
check('validate_custom_code: 8 位合法短码', validate_custom_code('a0b1c2d3') === true);
check('validate_custom_code: 含非法字符 6-9 拒绝', validate_custom_code('abc129') === false);
check('validate_custom_code: 过短拒绝', validate_custom_code('abc12') === false);
check('validate_custom_code: 过长拒绝', validate_custom_code('abc123456') === false);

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

echo "\nSUMMARY passed=$passed failed=$failed\n";
exit($failed > 0 ? 1 : 0);
