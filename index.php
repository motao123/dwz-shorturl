<?php
/**
 * 首页动态渲染：读取数据库中的站点 / SEO 配置，替换 index.html 中的静态值。
 * Nginx 优先解析 index.php（index index.php index.html），因此本文件会先于 index.html 生效。
 *
 * 性能：完整渲染结果按「公开配置哈希 + 模板更新书 + 渲染器更新书」缓存到系统临时目录
 * （每个 PHP-FPM 容器本地、原子写入、只保留最近 8 份）。配置一改缓存键立刻变化，
 * 无需手工失效；渲染逻辑已抽到 includes/home_render.php 纯函数，便于单测。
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
require_once SYSTEM_ROOT . 'home_render.php';

$DB = new DB($host, $user, $pwd, $dbname, $port ?? 3306);

// 从 system_configs 读取公开配置（is_public=1）；ORDER BY 保证缓存键稳定
$configs = [];
if (!empty($DB->link)) {
    $result = $DB->link->query(
        "SELECT config_key, config_value FROM system_configs WHERE is_public = 1 ORDER BY config_key"
    );
    if ($result) {
        while ($row = $result->fetch_assoc()) {
            $configs[$row['config_key']] = $row['config_value'];
        }
    }
}
$DB->close();

$templatePath = __DIR__ . '/index.html';
$template = @file_get_contents($templatePath);
if ($template === false) {
    $template = '';
}
$origin = rtrim((string)($public_base_url ?? ''), '/');

$cacheKey = hash('sha256', json_encode($configs) . '|' . $origin . '|'
    . ((int)@filemtime($templatePath)) . '|' . ((int)@filemtime(SYSTEM_ROOT . 'home_render.php')));
$cacheDir = rtrim(sys_get_temp_dir(), '/\\') . '/dwz-home-cache';
$cacheFile = $cacheDir . '/home-' . substr($cacheKey, 0, 32) . '.html';

$html = false;
if (is_file($cacheFile)) {
    $cached = @file_get_contents($cacheFile);
    if (is_string($cached) && $cached !== '') {
        $html = $cached;
    }
}

if ($html === false) {
    $html = home_render_html($template, $configs, $origin);
    // 缓存写入失败不影响响应，下次请求重试即可
    if (@is_dir($cacheDir) || @mkdir($cacheDir, 0755, true)) {
        $tmp = $cacheFile . '.' . getmypid() . '.tmp';
        if (@file_put_contents($tmp, $html, LOCK_EX) !== false) {
            @rename($tmp, $cacheFile);
            // 清理旧键缓存文件（配置多次变更后避免临时目录堆积），只保留最近 8 份
            $files = glob($cacheDir . '/home-*.html') ?: [];
            if (count($files) > 8) {
                usort($files, static function ($a, $b) {
                    return (int)@filemtime($a) <=> (int)@filemtime($b);
                });
                foreach (array_slice($files, 0, count($files) - 8) as $old) {
                    if ($old !== $cacheFile) {
                        @unlink($old);
                    }
                }
            }
        } else {
            @unlink($tmp);
        }
    }
}

header('Content-Type: text/html; charset=utf-8');
echo $html;
