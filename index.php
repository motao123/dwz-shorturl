<?php
/**
 * 首页动态渲染：读取数据库中的站点 / SEO 配置，替换 index.html 中的静态值。
 * Nginx 优先解析 index.php（index index.php index.html），因此本文件会先于 index.html 生效。
 */
define('SYSTEM_ROOT', __DIR__ . '/includes/');

// 安全响应头（nginx 层通常会再补一遍，这里保证 PHP-FPM 直连场景亦有兜底）
if (!headers_sent()) {
    header('X-Content-Type-Options: nosniff');
    header('X-Frame-Options: SAMEORIGIN');
    header('Referrer-Policy: strict-origin-when-cross-origin');
}

if (!file_exists(__DIR__ . '/config.php')) {
    require __DIR__ . '/index.html';
    return;
}

require __DIR__ . '/config.php';
define('IN_CRONLITE', true);
require SYSTEM_ROOT . 'db.class.php';

$DB = new DB($host, $user, $pwd, $dbname, $port ?? 3306);

// 从 system_configs 读取公开配置（is_public=1）
$configs = [];
if (!empty($DB->link)) {
    $result = $DB->link->query(
        "SELECT config_key, config_value FROM system_configs WHERE is_public = 1"
    );
    if ($result) {
        while ($row = $result->fetch_assoc()) {
            $configs[$row['config_key']] = $row['config_value'];
        }
    }
}
$DB->close();

$html = file_get_contents(__DIR__ . '/index.html');

$cfg = static function (string $key, string $default = '') use ($configs): string {
    $value = isset($configs[$key]) ? trim((string)$configs[$key]) : '';
    return $value !== '' ? $value : $default;
};
$esc = static function (string $value): string {
    return htmlspecialchars($value, ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8');
};

$origin = rtrim((string)($public_base_url ?? ''), '/');
$absolute = static function (string $url) use ($origin): string {
    $url = trim($url);
    if ($url === '') return '';
    if (preg_match('#^https?://#i', $url) || strpos($url, '//') === 0) return $url;
    $path = '/' . ltrim($url, '/');
    return $origin !== '' ? $origin . $path : $path;
};

$siteName = $cfg('site.name', 'DWZ 短网址');
$seoTitle = $cfg('seo.title', '短网址生成 - 免费在线缩短链接');
$seoDesc = $cfg('seo.description', '免费专业的网址缩短服务，支持自定义短码、有效期、访问密码、二维码与批量生成。注册即用，秒级生成，永久有效。');
$seoKeywords = $cfg('seo.keywords', '缩短网址,网址压缩,网址缩短,短网址,短域名,短地址,短URL,免费缩短网址,短链接生成器,短网址生成,免费缩址,域名伪装,域名转向,网站推广,短链接,长网址变短网址');
$seoRobots = $cfg('seo.robots', 'index, follow, max-image-preview:large');
$ogTitle = $cfg('seo.og_title', $seoTitle);
$ogDesc = $cfg('seo.og_description', $seoDesc);
$ogImage = $absolute($cfg('seo.og_image', '/assets/og-cover.png'));
$twitterCard = $cfg('seo.twitter_card', 'summary_large_image');
$copyright = $cfg('site.copyright', '© 2020–2026 DWZ ShortURL');
$icp = $cfg('site.icp', '');
$policeIcp = $cfg('site.police_icp', '');
$contactEmail = $cfg('site.contact_email', '');

// 基础 meta：标题 / 描述 / 关键词 / robots
$html = preg_replace_callback('#<title>[^<]*</title>#u', static function () use ($seoTitle, $esc) {
    return '<title>' . $esc($seoTitle) . '</title>';
}, $html, 1);
$html = preg_replace_callback('#<meta name="keywords" content="[^"]*">#u', static function () use ($seoKeywords, $esc) {
    return '<meta name="keywords" content="' . $esc($seoKeywords) . '">';
}, $html, 1);
$html = preg_replace_callback('#<meta name="description" content="[^"]*">#u', static function () use ($seoDesc, $esc) {
    return '<meta name="description" content="' . $esc($seoDesc) . '">';
}, $html, 1);
$html = preg_replace_callback('#<meta name="robots" content="[^"]*">#u', static function () use ($seoRobots, $esc) {
    return '<meta name="robots" content="' . $esc($seoRobots) . '">';
}, $html, 1);

// Open Graph / Twitter Card
$metaReplacements = [
    '#<meta property="og:title" content="[^"]*">#u'       => '<meta property="og:title" content="' . $esc($ogTitle) . '">',
    '#<meta property="og:description" content="[^"]*">#u' => '<meta property="og:description" content="' . $esc($ogDesc) . '">',
    '#<meta property="og:site_name" content="[^"]*">#u'   => '<meta property="og:site_name" content="' . $esc($siteName) . '">',
    '#<meta property="og:image" content="[^"]*">#u'       => '<meta property="og:image" content="' . $esc($ogImage) . '">',
    '#<meta property="og:image:alt" content="[^"]*">#u'   => '<meta property="og:image:alt" content="' . $esc($ogTitle) . '">',
    '#<meta name="twitter:card" content="[^"]*">#u'       => '<meta name="twitter:card" content="' . $esc($twitterCard) . '">',
    '#<meta name="twitter:image" content="[^"]*">#u'      => '<meta name="twitter:image" content="' . $esc($ogImage) . '">',
    '#<meta name="twitter:title" content="[^"]*">#u'      => '<meta name="twitter:title" content="' . $esc($ogTitle) . '">',
    '#<meta name="twitter:description" content="[^"]*">#u' => '<meta name="twitter:description" content="' . $esc($ogDesc) . '">',
];
foreach ($metaReplacements as $pattern => $replacement) {
    $html = preg_replace_callback($pattern, static function () use ($replacement) {
        return $replacement;
    }, $html, 1);
}

// 结构化数据：按配置重建 WebApplication JSON-LD
$ldJson = json_encode([
    '@context' => 'https://schema.org',
    '@type' => 'WebApplication',
    'name' => $siteName,
    'url' => $origin !== '' ? $origin . '/' : '/',
    'description' => $seoDesc,
    'applicationCategory' => 'UtilitiesApplication',
    'operatingSystem' => 'Any',
    'offers' => ['@type' => 'Offer', 'price' => '0', 'priceCurrency' => 'CNY'],
    'featureList' => ['自定义短码', '短链有效期管理', '访问密码保护', '批量生成', '二维码生成', '点击统计'],
], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_HEX_TAG | JSON_HEX_AMP | JSON_HEX_APOS | JSON_HEX_QUOT);
if ($ldJson !== false) {
    $html = preg_replace_callback('#<script type="application/ld\+json">.*?</script>#s', static function () use ($ldJson) {
        return '<script type="application/ld+json">' . "\n  " . $ldJson . "\n  " . '</script>';
    }, $html, 1);
}

// 站长验证：仅在填写时输出对应 meta（按 content 整体替换，避免 codeva- 前缀重复）
$verifyMetas = [
    'baidu-site-verification' => $cfg('seo.baidu_verify', ''),
    'google-site-verification' => $cfg('seo.google_verify', ''),
    'msvalidate.01' => $cfg('seo.bing_verify', ''),
];
foreach ($verifyMetas as $metaName => $metaValue) {
    $pattern = '#<meta name="' . preg_quote($metaName, '#') . '" content="[^"]*">#u';
    $html = preg_replace_callback($pattern, static function () use ($metaName, $metaValue, $esc) {
        return $metaValue !== ''
            ? '<meta name="' . $metaName . '" content="' . $esc($metaValue) . '">'
            : '';
    }, $html, 1);
}

// 首页是全站唯一由 PHP 渲染的页面，因此把相对地址升级成绝对地址：canonical /
// og:url / og:image 用绝对 URL 才是规范写法。仓库里存的是相对形式，这样在
// config.php 缺失、或页面被静态直出时，也不会指向任何人的域名（#20）。
if ($origin !== '') {
    $safe = $esc($origin);
    $html = str_replace(
        ['<link rel="canonical" href="/">', '<meta property="og:url" content="/">', '"url": "/",'],
        ['<link rel="canonical" href="' . $safe . '/">', '<meta property="og:url" content="' . $safe . '/">', '"url": "' . $safe . '/",'],
        $html
    );
}

// 统计脚本：ID 为空时移除整段，避免留下占位地址/空脚本
$baiduId = preg_replace('/[^A-Za-z0-9_-]/', '', $cfg('seo.baidu_tongji_id', ''));
if ($baiduId === '') {
    $html = preg_replace('#\s*<!-- 百度统计 -->.*?</script>\s*#s', "\n", $html, 1);
} else {
    $html = str_replace('PLACEHOLDER_BAIDU_TONGJI_ID', $baiduId, $html);
}
$gaId = trim($cfg('seo.ga_id', ''));
if ($gaId !== '' && stripos($gaId, 'G-') !== 0) $gaId = 'G-' . $gaId;
$gaId = preg_replace('/[^A-Za-z0-9-]/', '', $gaId);
if ($gaId === '') {
    $html = preg_replace('#\s*<!-- Google Analytics -->.*?</body>#s', "\n</body>", $html, 1);
} else {
    $html = str_replace('G-PLACEHOLDER', $gaId, $html);
}

// 页脚：版权文案、ICP/公安备案与联系邮箱
$html = preg_replace_callback('#<p id="seo-copyright">.*?</p>#s', static function () use ($copyright, $esc) {
    return '<p id="seo-copyright">' . $esc($copyright) . '</p>';
}, $html, 1);
$filingParts = [];
if ($contactEmail !== '') {
    $filingParts[] = '<a href="mailto:' . $esc($contactEmail) . '">' . $esc($contactEmail) . '</a>';
}
if ($policeIcp !== '') {
    $filingParts[] = $esc($policeIcp);
}
if ($icp !== '') {
    $filingParts[] = '<a href="https://beian.miit.gov.cn/" rel="nofollow noopener" target="_blank">' . $esc($icp) . '</a>';
}
$filingHtml = $filingParts
    ? '<p id="seo-filing">' . implode(' <span aria-hidden="true">·</span> ', $filingParts) . '</p>'
    : '';
$html = preg_replace_callback('#<p id="seo-filing">.*?</p>\s*#s', static function () use ($filingHtml) {
    return $filingHtml . "\n      ";
}, $html, 1);

header('Content-Type: text/html; charset=utf-8');
echo $html;
