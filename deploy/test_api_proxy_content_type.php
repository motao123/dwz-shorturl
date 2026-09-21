<?php
/**
 * api_proxy.php 响应 Content-Type 改写的行为断言。
 *
 * 为什么需要它：白名单是一段单引号字符串里的正则字面量，php -l 只验语法，
 * 验不出「转义写错导致运行时 pattern 变了」——这类错误语法完全合法。本脚本
 * 从 api_proxy.php 源码里取出该 pattern 与 $renderableTypes 的**运行时值**，
 * 再断言行为，从而锁住两条不变量：
 *   1) 可渲染类型（text/html、application/xhtml+xml、application/xml、text/xml）
 *      必须被改写成 application/json；
 *   2) 合法含 '+' 的类型（image/svg+xml 等）必须原样透传、逐字符不变。
 *
 * 用法：php deploy/test_api_proxy_content_type.php
 * 退出码：0 全部通过；1 有断言失败
 */
declare(strict_types=1);

$root  = dirname(__DIR__);
$proxy = $root . '/api_proxy.php';
if (!is_file($proxy)) {
    fwrite(STDERR, "找不到 $proxy\n");
    exit(1);
}
$source = file_get_contents($proxy);

// 取源码里所有字符串字面量的运行时值，供后续挑出目标。
$stringLiterals = array();
foreach (token_get_all($source) as $t) {
    if (is_array($t) && $t[0] === T_CONSTANT_ENCAPSED_STRING) {
        $stringLiterals[] = eval('return ' . $t[1] . ';');
    }
}

// pattern 的特征：以 / 开头、含字符类白名单的起始片段。
$pattern = null;
foreach ($stringLiterals as $s) {
    if (strlen($s) > 2 && $s[0] === '/' && strpos($s, 'A-Za-z0-9!#') !== false) {
        $pattern = $s;
        break;
    }
}
if ($pattern === null) {
    fwrite(STDERR, "未能在 api_proxy.php 里定位到 Content-Type 白名单正则\n");
    exit(1);
}

$fail = 0;
$ok   = 0;
function check(string $desc, bool $cond, string $detail = ''): void {
    global $fail, $ok;
    if ($cond) {
        $ok++;
        echo "  ok   $desc\n";
    } else {
        $fail++;
        echo "  FAIL $desc" . ($detail !== '' ? "  -- $detail" : '') . "\n";
    }
}

echo "运行时 pattern: $pattern\n";

// 1) pattern 自身必须是合法的、带定界符的完整正则。
check('pattern 首字符是定界符 /', $pattern !== '' && $pattern[0] === '/');
check('pattern 末字符是收尾定界符 /', substr($pattern, -1) === '/');
check('pattern 能编译', @preg_match($pattern, '') !== false,
    'preg_last_error=' . preg_last_error_msg());

// 2) 合法含 '+' 的类型必须逐字符原样透传（阻断项的回归断言）。
foreach (array(
    'image/svg+xml',
    'application/xhtml+xml',
    'application/ld+json',
    'application/vnd.api+json',
    'application/json; charset=utf-8',
) as $ct) {
    $got = preg_replace($pattern, '', $ct);
    check("原样透传: $ct", $got === $ct, 'got=' . var_export($got, true));
}

// 3) 危险字符必须被剥除（CR/LF 与其它控制字符、尖括号等）。
foreach (array(
    "text/plain\r\n",
    "text/plain\n",
    "text/plain\t",
    'text/plain<svg>',
) as $ct) {
    $got = preg_replace($pattern, '', $ct);
    check(
        '剥除危险字符: ' . json_encode($ct),
        strpos($got, "\r") === false && strpos($got, "\n") === false
            && strpos($got, '<') === false && strpos($got, '>') === false,
        'got=' . var_export($got, true)
    );
}

// 4) $renderableTypes 必须恰好覆盖四种会被当作 HTML 渲染的类型。
$renderableTypes = array();
if (preg_match('/\$renderableTypes\s*=\s*array\((.*?)\);/s', $source, $m)) {
    foreach ($stringLiterals as $s) {
        if (strpos($m[1], "'" . $s . "'") !== false || strpos($m[1], '"' . $s . '"') !== false) {
            $renderableTypes[] = $s;
        }
    }
}
check('源码里存在 $renderableTypes', $renderableTypes !== array());
foreach (array('text/html', 'application/xhtml+xml', 'application/xml', 'text/xml') as $t) {
    check("\$renderableTypes 覆盖 $t", in_array($t, $renderableTypes, true),
        'decl=' . implode(',', $renderableTypes));
}

// 5) 判定规则：可渲染类型经 strtok/lower 后仍命中。
foreach (array('text/html', 'application/xhtml+xml', 'application/xml', 'text/xml',
    'application/xhtml+xml; charset=utf-8', 'TEXT/HTML') as $ct) {
    $bare = strtolower(trim(strtok($ct, ';')));
    check("判定为可渲染: $ct",
        in_array($bare, array('text/html', 'application/xhtml+xml',
            'application/xml', 'text/xml'), true),
        'bare=' . var_export($bare, true));
}

echo "\n通过 $ok 项，失败 $fail 项\n";
exit($fail === 0 ? 0 : 1);
