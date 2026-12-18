<?php
/**
 * dwz-shorturl statistics page.
 *
 * Disabled by default. Enable in config.php with BOTH:
 *   $stats_enabled = true;
 *   $stats_token   = 'a-long-random-secret';   // required when enabled
 * Send the token in Authorization: Bearer <token> or X-Stats-Token.
 * Leaving $stats_token empty while $stats_enabled is true is treated as a
 * misconfiguration and the page is refused (never served unauthenticated).
 */
define('IN_CRONLITE', true);
define('SYSTEM_ROOT', __DIR__ . '/includes/');
define('ROOT', __DIR__ . '/');

// Never leak filesystem paths or stack traces to the public network.
error_reporting(E_ALL);
ini_set('display_errors', '0');

if (!is_file(ROOT . 'config.php') || !is_file(SYSTEM_ROOT . 'db.class.php')) {
    if (!headers_sent()) http_response_code(500);
    exit('Service unavailable');
}

require ROOT . 'config.php';

if (empty($stats_enabled)) {
    if (!headers_sent()) http_response_code(404);
    exit('Not Found');
}

// An enabled stats page MUST carry a non-empty token, otherwise it would be
// exposed to the public with no authentication. Refuse instead of serving it.
if (!isset($stats_token) || !is_string($stats_token) || $stats_token === '') {
    error_log('stats.php is enabled but $stats_token is empty; refusing to serve unauthenticated.');
    if (!headers_sent()) http_response_code(404);
    exit('Not Found');
}

$providedToken = isset($_SERVER['HTTP_X_STATS_TOKEN']) ? trim((string) $_SERVER['HTTP_X_STATS_TOKEN']) : '';
$authorization = isset($_SERVER['HTTP_AUTHORIZATION']) ? trim((string) $_SERVER['HTTP_AUTHORIZATION']) : '';
if ($providedToken === '' && preg_match('/^Bearer\s+(.+)$/i', $authorization, $matches)) {
    $providedToken = trim($matches[1]);
}
if ($providedToken === '' || !hash_equals($stats_token, $providedToken)) {
    if (!headers_sent()) http_response_code(404);
    exit('Not Found');
}

header('Cache-Control: no-store');
header('X-Robots-Tag: noindex, nofollow', true);
header('X-Content-Type-Options: nosniff');
header('Referrer-Policy: no-referrer');

if (!isset($port)) {
    $port = 3306;
}
require SYSTEM_ROOT . 'db.class.php';
$DB = new DB($host, $user, $pwd, $dbname, $port);
if (empty($DB->link)) {
    http_response_code(500);
    exit('统计服务暂时不可用');
}

function displayUrl($value)
{
    if (preg_match('#^https?://#i', $value)) {
        return $value;
    }
    $decoded = base64_decode($value, true);
    if ($decoded !== false
        && hash_equals(rtrim(base64_encode($decoded), '='), rtrim($value, '='))
        && filter_var($decoded, FILTER_VALIDATE_URL)) {
        return $decoded;
    }
    return $value;
}

function redactUrl($value)
{
    $url = displayUrl($value);
    $parts = parse_url($url);
    if ($parts === false || empty($parts['scheme']) || empty($parts['host'])) {
        return '[invalid URL]';
    }

    $redacted = strtolower($parts['scheme']) . '://';
    if (!empty($parts['user'])) {
        $redacted .= '[redacted]@';
    }
    $redacted .= $parts['host'];
    if (isset($parts['port'])) {
        $redacted .= ':' . (int) $parts['port'];
    }
    $redacted .= isset($parts['path']) && $parts['path'] !== '' ? $parts['path'] : '/';
    if (isset($parts['query'])) {
        $redacted .= '?[redacted]';
    }
    if (isset($parts['fragment'])) {
        $redacted .= '#[redacted]';
    }
    return $redacted;
}

function shortUrlLink($base, $uid)
{
    return $base . rawurlencode($uid);
}

function html($value)
{
    return htmlspecialchars((string) $value, ENT_QUOTES, 'UTF-8');
}

if (empty($public_base_url) || !is_string($public_base_url)
    || !preg_match('#^https?://#i', $public_base_url)) {
    http_response_code(500);
    exit('统计服务缺少 public_base_url 配置');
}
$base = rtrim($public_base_url, '/') . '/';

$totalLinks = (int) $DB->count('SELECT COUNT(*) FROM wjoy_log');
$totalClicks = (int) $DB->count('SELECT COALESCE(SUM(clicks),0) FROM wjoy_log');
$topRes = $DB->query('SELECT uid, longurl, clicks, created_at FROM wjoy_log ORDER BY clicks DESC LIMIT 10');
$recentRes = $DB->query('SELECT uid, longurl, clicks, created_at FROM wjoy_log ORDER BY created_at DESC LIMIT 20');

$top = array();
if ($topRes) {
    while ($row = mysqli_fetch_assoc($topRes)) {
        $top[] = $row;
    }
}
$recent = array();
if ($recentRes) {
    while ($row = mysqli_fetch_assoc($recentRes)) {
        $recent[] = $row;
    }
}

header('Content-Type: text/html; charset=utf-8');
?>
<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow">
<title>短链统计 - dwz-shorturl</title>
<link rel="stylesheet" href="./assets/tokens.min.css?v=65e66ea8">
<link rel="stylesheet" href="./assets/stats.min.css?v=ee55e9d8">
</head>
<body>
<div class="shell">
  <header class="topbar">
    <a class="brand" href="index.html"><span class="brand-mark" aria-hidden="true">↗</span><span>短网址</span></a>
    <span>运营统计</span>
  </header>

  <main>
    <p class="eyebrow">PRIVATE ANALYTICS</p>
    <h1>短链统计</h1>
    <p class="intro">查看短链规模、累计点击和近期创建情况。目标网址中的查询参数已隐藏。</p>

    <div class="cards" aria-label="统计摘要">
      <div class="card"><div class="metric"><?php echo $totalLinks; ?></div><div class="metric-label">短链总数</div></div>
      <div class="card"><div class="metric"><?php echo $totalClicks; ?></div><div class="metric-label">累计点击</div></div>
    </div>

    <section class="section" aria-labelledby="top-title">
      <h2 id="top-title">热门短链（点击 Top 10）</h2>
      <div class="table-wrap" tabindex="0" role="region" aria-labelledby="top-title">
        <table>
          <caption>点击量最高的十条短链</caption>
          <thead><tr><th scope="col">短链</th><th scope="col">目标地址（查询参数已隐藏）</th><th scope="col" class="number">点击</th><th scope="col">创建时间</th></tr></thead>
          <tbody>
          <?php if (empty($top)): ?>
            <tr><td colspan="4" class="empty">暂无数据</td></tr>
          <?php else: foreach ($top as $row): $label = redactUrl($row['longurl']); ?>
            <tr>
              <td class="code"><a href="<?php echo html(shortUrlLink($base, $row['uid'])); ?>" target="_blank" rel="noopener noreferrer"><?php echo html($row['uid']); ?></a></td>
              <td class="url"><?php echo html($label); ?></td>
              <td class="number"><?php echo (int) $row['clicks']; ?></td>
              <td class="date"><?php echo html($row['created_at']); ?></td>
            </tr>
          <?php endforeach; endif; ?>
          </tbody>
        </table>
      </div>
    </section>

    <section class="section" aria-labelledby="recent-title">
      <h2 id="recent-title">最近创建（20 条）</h2>
      <div class="table-wrap" tabindex="0" role="region" aria-labelledby="recent-title">
        <table>
          <caption>最近创建的二十条短链</caption>
          <thead><tr><th scope="col">短链</th><th scope="col">目标地址（查询参数已隐藏）</th><th scope="col" class="number">点击</th><th scope="col">创建时间</th></tr></thead>
          <tbody>
          <?php if (empty($recent)): ?>
            <tr><td colspan="4" class="empty">暂无数据</td></tr>
          <?php else: foreach ($recent as $row): $label = redactUrl($row['longurl']); ?>
            <tr>
              <td class="code"><a href="<?php echo html(shortUrlLink($base, $row['uid'])); ?>" target="_blank" rel="noopener noreferrer"><?php echo html($row['uid']); ?></a></td>
              <td class="url"><?php echo html($label); ?></td>
              <td class="number"><?php echo (int) $row['clicks']; ?></td>
              <td class="date"><?php echo html($row['created_at']); ?></td>
            </tr>
          <?php endforeach; endif; ?>
          </tbody>
        </table>
      </div>
    </section>
  </main>

  <a class="back" href="index.html">← 返回生成页</a>
</div>
</body>
</html>
