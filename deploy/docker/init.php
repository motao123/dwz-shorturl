<?php
/**
 * dwz-shorturl 一键部署初始化器（一次性容器）。
 *
 * 职责：让「拉起来就能用」成立，把原本需要手工做的四件事自动化：
 *   1. 等待 MySQL / Redis 就绪
 *   2. 在【单个数据库】里跑完全部迁移（管理表 + 公共表同库，
 *      即 $admin_db_same_as_main = true 的单库模式）
 *   3. 生成 PHP 前台用的 config.php（含随机 member_secret）
 *   4. 创建管理员账号（用户名/密码来自环境变量），并打印一次性口令
 *
 * 设计约束：
 *   - 幂等：重复执行不重复建表、不覆盖已改过的管理员密码（除非显式重置）
 *   - 不打印任何密码到非 stdout 通道，避免进入容器日志以外的位置
 *   - 失败即非 0 退出，让编排层停在「未就绪」而不是「看起来起来了」
 */

error_reporting(E_ALL);
ini_set('display_errors', 'stderr');
mysqli_report(MYSQLI_REPORT_OFF);

// ---------------- 环境变量 ----------------
function env(string $key, string $default = ''): string
{
    $v = getenv($key);
    return ($v === false || $v === '') ? $default : $v;
}

$dbHost = env('DB_HOST', 'mysql');
$dbPort = (int) env('DB_PORT', '3306');
$dbUser = env('DB_USER', 'dwz');
$dbPass = env('DB_PASSWORD');
$dbName = env('DB_NAME', 'dwz');
$publicBaseUrl = rtrim(env('PUBLIC_BASE_URL', 'http://localhost'), '/');
$redisAddr = env('REDIS_ADDR', 'redis:6379');
$redisPass = env('REDIS_PASSWORD', '');
$redisHost = $redisAddr;
$redisPort = 6379;
if (strpos($redisAddr, '://') !== false) {
    $u = @parse_url($redisAddr);
    if (is_array($u) && !empty($u['host'])) {
        $redisHost = $u['host'];
        if (!empty($u['port'])) $redisPort = (int)$u['port'];
    }
} elseif (substr_count($redisAddr, ':') === 1) {
    list($h, $prt) = explode(':', $redisAddr, 2);
    if ($h !== '') $redisHost = $h;
    if (ctype_digit($prt) && (int)$prt > 0) $redisPort = (int)$prt;
}
if ($redisHost === '') $redisHost = 'redis';
$adminUser = env('ADMIN_USERNAME', 'admin');
$adminPass = env('ADMIN_PASSWORD');
$adminEmail = env('ADMIN_EMAIL', 'admin@localhost');
$appKey = env('APP_SECRET_KEY');
$resetAdmin = env('RESET_ADMIN_PASSWORD', '') === '1';
$backupDir = env('BACKUP_DIR', '');
$trustedProxiesRaw = env('TRUSTED_PROXIES', '["127.0.0.1", "172.16.0.0/12"]');
$trustedProxies = json_decode($trustedProxiesRaw, true);
if (!is_array($trustedProxies)) {
    $trustedProxies = array();
}
$trustedProxies = array_values(array_filter(array_map(static function ($v) {
    return is_string($v) ? trim($v) : '';
}, $trustedProxies), static function ($v) {
    return $v !== '' && preg_match('/^[0-9a-fA-F:.\/]+$/', $v) === 1;
}));
if (count($trustedProxies) === 0) {
    $trustedProxies = array('127.0.0.1', '172.16.0.0/12');
}
$trustedProxiesYaml = json_encode($trustedProxies, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
$trustedProxiesPhp = "array('" . implode("', '", $trustedProxies) . "')";

function logLine(string $msg, bool $err = false): void
{
    fwrite($err ? STDERR : STDOUT, ($err ? '[ERR] ' : '[OK]  ') . $msg . PHP_EOL);
}

function fatal(string $msg): void
{
    logLine($msg, true);
    exit(1);
}

if ($dbPass === '') {
    fatal('缺少 DB_PASSWORD。请在 .env 中设置（见 deploy/.env.example）。');
}
if ($adminPass === '') {
    fatal('缺少 ADMIN_PASSWORD。一键部署必须显式设置管理员初始密码，不提供默认弱口令。');
}
if (strlen($adminPass) < 8) {
    fatal('ADMIN_PASSWORD 至少 8 位。');
}
if ($appKey === '') {
    // 固定密钥很重要：容器重建后旧会话/密码保护短链仍然可用。
    $appKey = bin2hex(random_bytes(32));
    logLine('未提供 APP_SECRET_KEY，本次随机生成（容器重建后会失效，建议在 .env 中固定）。');
}

$dbNameSafe = preg_match('/^[A-Za-z0-9_]{1,64}$/D', $dbName) === 1;
if (!$dbNameSafe) {
    fatal('DB_NAME 只允许字母/数字/下划线。');
}

// ---------------- 1. 等待数据库 ----------------
$deadline = time() + (int) env('DB_WAIT_SECONDS', '120');
$link = null;
while (true) {
    $link = @mysqli_connect($dbHost, $dbUser, $dbPass, '', $dbPort);
    if ($link) {
        break;
    }
    if (time() > $deadline) {
        fatal('等待 MySQL 超时：' . mysqli_connect_error());
    }
    sleep(2);
}
logLine("已连接 MySQL {$dbHost}:{$dbPort}");

if (!mysqli_set_charset($link, 'utf8mb4')) {
    fatal('设置字符集失败：' . mysqli_error($link));
}
$quoted = '`' . str_replace('`', '``', $dbName) . '`';
if (!mysqli_query($link, "CREATE DATABASE IF NOT EXISTS {$quoted} DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci")
    || !mysqli_select_db($link, $dbName)) {
    fatal('创建/选择数据库失败：' . mysqli_error($link));
}
logLine("数据库就绪：{$dbName}（单库模式：管理表与公共表同库）");

// ---------------- 2. 执行统一迁移入口 ----------------
// 迁移二进制由镜像内置（backend/cmd/migrate）。它按目录扫描执行全部迁移，
// 并把版本写入 schema_migrations；单库模式下两个角色解析到同一个库，
// 因此版本表只有一张、不会出现「一边已应用一边待应用」。
// 邮件配置：全部来自环境变量（见 .env.example「邮件（SMTP）」段）。
$smtpHost = env('SMTP_HOST', '');
$smtpPort = env('SMTP_PORT', '465');
$smtpUser = env('SMTP_USER', '');
$smtpPassword = env('SMTP_PASSWORD', '');
$smtpFrom = env('SMTP_FROM', '') !== '' ? env('SMTP_FROM', '') : $smtpUser;
$smtpFromName = env('SMTP_FROM_NAME', '短网址');
$smtpSSL = !in_array(strtolower((string) env('SMTP_SSL', 'true')), array('0', 'false', 'no'), true);

$geoDir = rtrim((string) env('GEOIP_DIR', '/app/data'), '/');
$geoDst = $geoDir !== '' ? $geoDir . '/ip2region.db' : '';
$geoConfigPath = (string) env('GEOIP_DB_PATH', $geoDst);

$configDir = '/app/configs';
if (!is_dir($configDir) && !@mkdir($configDir, 0700, true)) {
    fatal("无法创建配置目录 {$configDir}");
}
$yamlPath = $configDir . '/config.yaml';
$yaml = "server:\n"
    . "  port: 8080\n"
    . "  mode: release\n"
    . "database:\n"
    . "  host: " . yamlQuote($dbHost) . "\n"
    . "  port: {$dbPort}\n"
    . "  user: " . yamlQuote($dbUser) . "\n"
    . "  password: " . yamlQuote($dbPass) . "\n"
    . "  dbname: " . yamlQuote($dbName) . "\n"
    . "  charset: utf8mb4\n"
    // 单库模式：public_db 指向同一个库，迁移工具据此把两个角色折叠成一个 schema。
    . "public_db:\n"
    . "  host: " . yamlQuote($dbHost) . "\n"
    . "  port: {$dbPort}\n"
    . "  user: " . yamlQuote($dbUser) . "\n"
    . "  password: " . yamlQuote($dbPass) . "\n"
    . "  dbname: " . yamlQuote($dbName) . "\n"
    . "  charset: utf8mb4\n"
    . "jwt:\n"
    . "  secret: " . yamlQuote($appKey) . "\n"
    . "  member_secret: " . yamlQuote($appKey) . "\n"
    . "public:\n"
    . "  base_url: " . yamlQuote($publicBaseUrl) . "\n"
    // 反代链（宿主 nginx → 容器 nginx → backend）都在 docker 内网：声明可信
    // 网段后 backend 才会信任 X-Forwarded-For，按真实访客 IP 限流与审计。
    . "  trusted_proxies: " . $trustedProxiesYaml . "\n"
    . "redis:\n"
    . "  addr: " . yamlQuote(env('REDIS_ADDR', 'redis:6379')) . "\n"
    . "  password: " . yamlQuote(env('REDIS_PASSWORD', '')) . "\n"
    . "rate_limit:\n"
    . "  single_max: 20\n"
    . "  single_window: 60\n"
    . "  batch_max: 100\n"
    . "  batch_window: 60\n"
    . "log:\n"
    . "  level: info\n"
    // 容器里 stdout 就是日志流，JSON 才能被 Loki/ELK 直接解析（#59）。
    . "  format: json\n"
    // 邮件（可选）：不填 host/user/password 时后端会明确提示「邮件服务未配置」，
    // 而不是泛化的发送失败，方便自助部署者定位。
    . "smtp:\n"
    . "  host: " . yamlQuote($smtpHost) . "\n"
    . "  port: " . (int) $smtpPort . "\n"
    . "  user: " . yamlQuote($smtpUser) . "\n"
    . "  password: " . yamlQuote($smtpPassword) . "\n"
    . "  from: " . yamlQuote($smtpFrom) . "\n"
    . "  from_name: " . yamlQuote($smtpFromName) . "\n"
    . "  ssl: " . ($smtpSSL ? 'true' : 'false') . "\n"
    // GeoIP 国家解析（可选）：init 会把 ip2region v1 数据库下载到共享卷 /app/data，
    // backend 读取同一路径；下载失败时后端仅禁用国家维度并记录告警，不影响跳转与其它统计。
    . "geoip:\n"
    . "  db_path: " . yamlQuote($geoConfigPath) . "\n";
// 备份目录（Docker 一键部署由 backup 服务写入 /backups 共享卷，backend 只读挂载）；
// 留空则不写该段，后端回落默认路径（/www/server/dwz-admin/backups）。
if ($backupDir !== '') {
    $yaml .= "backup:\n"
        . "  dir: " . yamlQuote($backupDir) . "\n"
        . "  drill_status_file: " . yamlQuote(rtrim($backupDir, '/') . '/restore_drill.json') . "\n"
        . "  max_age_hours: 48\n"
        . "  drill_max_age_days: 30\n";
}
if (file_put_contents($yamlPath, $yaml, LOCK_EX) === false) {
    fatal("写入 {$yamlPath} 失败");
}
// 0644 而非 0600：backend 容器以非特权 app 用户只读挂载本卷，
// 0600 root 会导致 backend 读不到配置而崩溃循环。文件在 docker 卷内，不对外暴露。
@chmod($yamlPath, 0644);
logLine('已生成迁移用 config.yaml（0644，backend 容器 app 用户可读）');

// GeoIP 数据库（ip2region v1，约 8.3MB）：优先复用共享卷里已有的文件，缺失时
// 尝试下载（可用 GEOIP_DB_URL 指向内网镜像；离线环境可提前放置）。下载失败不阻断
// 部署：Go 后端会记录「country resolution disabled」告警，其它功能照常工作。
if ($geoDst !== '' && !is_file($geoDst)) {
    if (!is_dir($geoDir)) @mkdir($geoDir, 0755, true);
    $geoUrl = trim((string) env('GEOIP_DB_URL', ''));
    if ($geoUrl === '') {
        // 固定指向 ip2region v1 数据库最后一次存在的提交（后续版本只发 v2 xdb）。
        $geoUrl = 'https://raw.githubusercontent.com/lionsoul2014/ip2region/5f9bf8d8d3297bed6c48ad4bd93cf04da660edb6/data/ip2region.db';
    }
    $tmpGeo = $geoDst . '.tmp';
    $downloaded = false;
    $httpCode = 0;
    if ($geoUrl !== '' && function_exists('curl_init')) {
        $fh = @fopen($tmpGeo, 'wb');
        if ($fh) {
            $ch = curl_init($geoUrl);
            curl_setopt_array($ch, array(
                CURLOPT_FILE => $fh,
                CURLOPT_FOLLOWLOCATION => true,
                CURLOPT_CONNECTTIMEOUT => 10,
                CURLOPT_TIMEOUT => 90,
                CURLOPT_SSL_VERIFYPEER => true,
            ));
            $downloaded = curl_exec($ch) !== false;
            $httpCode = (int) curl_getinfo($ch, CURLINFO_HTTP_CODE);
            curl_close($ch);
            fclose($fh);
        }
        if (!$downloaded || $httpCode < 200 || $httpCode >= 300) $downloaded = false;
    } elseif ($geoUrl !== '' && ini_get('allow_url_fopen')) {
        $downloaded = @copy($geoUrl, $tmpGeo);
    }
    $geoSize = ($downloaded && is_file($tmpGeo)) ? (int) filesize($tmpGeo) : 0;
    if ($geoSize > 1000000) {
        @chmod($tmpGeo, 0644);
        @rename($tmpGeo, $geoDst);
        logLine('GeoIP 数据库已就绪（ip2region.db，' . round($geoSize / 1048576, 1) . 'MB），点击国家/地区统计开箱可用');
    } else {
        @unlink($tmpGeo);
        logLine('⚠️ GeoIP 数据库下载失败（不影响启动）：国家/地区统计暂不可用；可设置 GEOIP_DB_URL 或手动放置 ' . $geoDst, true);
    }
} elseif ($geoDst !== '') {
    logLine('GeoIP 数据库已存在：' . $geoDst);
}
if ($smtpHost === '' || $smtpUser === '' || $smtpPassword === '') {
    logLine('⚠️ 未配置 SMTP：会员「忘记密码」与邮箱验证不可用（批量生成需邮箱已验证）。');
    logLine('   如需启用，请在 .env 填写 SMTP_HOST / SMTP_USER / SMTP_PASSWORD 后重启 init 容器。');
} else {
    logLine("📧 SMTP 已配置：{$smtpHost}:{$smtpPort}（发件人 {$smtpFrom}）");
}

function yamlQuote(string $v): string
{
    return '"' . str_replace(['\\', '"'], ['\\\\', '\\"'], $v) . '"';
}

$migrateOut = [];
$migrateCode = 0;
exec('/usr/local/bin/migrate -config ' . escapeshellarg($yamlPath)
    . ' -migrations /app/backend/migrations -all 2>&1', $migrateOut, $migrateCode);
foreach ($migrateOut as $line) {
    logLine($line);
}
if ($migrateCode !== 0) {
    fatal("迁移失败（退出码 {$migrateCode}），请查看上方输出。");
}
logLine('数据库迁移完成');

// ---------------- 3. 设置管理员账号密码 ----------------
// users 表由 schema.sql 建立；密码用 bcrypt（与 Go 侧 pkg.HashPassword 一致）。
$hash = password_hash($adminPass, PASSWORD_BCRYPT);
if ($hash === false) {
    fatal('生成密码哈希失败');
}

$stmt = mysqli_prepare($link, 'SELECT id FROM users WHERE username = ? LIMIT 1');
mysqli_stmt_bind_param($stmt, 's', $adminUser);
mysqli_stmt_execute($stmt);
mysqli_stmt_store_result($stmt);
$exists = mysqli_stmt_num_rows($stmt) > 0;
mysqli_stmt_close($stmt);

if ($exists && !$resetAdmin) {
    logLine("管理员 {$adminUser} 已存在，保留现有密码（如需重置请设 RESET_ADMIN_PASSWORD=1）");
} else {
    if ($exists) {
        $stmt = mysqli_prepare($link, 'UPDATE users SET password_hash = ?, status = 1 WHERE username = ?');
        mysqli_stmt_bind_param($stmt, 'ss', $hash, $adminUser);
        $ok = mysqli_stmt_execute($stmt);
        mysqli_stmt_close($stmt);
        if (!$ok) {
            fatal('重置管理员密码失败：' . mysqli_error($link));
        }
        logLine("已重置管理员 {$adminUser} 的密码");
    } else {
        $stmt = mysqli_prepare($link,
            'INSERT INTO users (username, email, password_hash, display_name, status) VALUES (?,?,?,?,1)');
        $display = '系统管理员';
        mysqli_stmt_bind_param($stmt, 'ssss', $adminUser, $adminEmail, $hash, $display);
        if (!mysqli_stmt_execute($stmt)) {
            fatal('创建管理员失败：' . mysqli_stmt_error($stmt));
        }
        $adminId = (int) mysqli_insert_id($link);
        mysqli_stmt_close($stmt);
        logLine("已创建管理员 {$adminUser}（id={$adminId}）");

        // 绑定 super_admin（seed 由 schema.sql 之外的 seed 逻辑负责；这里直接按名字找，
        // 找不到就直接以 all-permissions 的方式插入角色关联，避免依赖角色 id 顺序）。
        $stmt = mysqli_prepare($link, 'SELECT id FROM roles WHERE name = ? LIMIT 1');
        $roleName = 'super_admin';
        mysqli_stmt_bind_param($stmt, 's', $roleName);
        mysqli_stmt_execute($stmt);
        mysqli_stmt_bind_result($stmt, $roleId);
        $found = mysqli_stmt_fetch($stmt);
        mysqli_stmt_close($stmt);
        if ($found) {
            $stmt = mysqli_prepare($link,
                'INSERT IGNORE INTO user_roles (user_id, role_id) VALUES (?,?)');
            mysqli_stmt_bind_param($stmt, 'ii', $adminId, $roleId);
            if (mysqli_stmt_execute($stmt)) {
                logLine("已授予 {$adminUser} 角色 super_admin（role_id={$roleId}）");
            } else {
                logLine('授予角色失败：' . mysqli_stmt_error($stmt), true);
            }
            mysqli_stmt_close($stmt);
        } else {
            logLine('未找到 super_admin 角色，跳过授权（请检查 seed 数据）', true);
        }

        // 加入默认工作区（add_workspaces.sql 建表并写入 id=1 的默认工作区）。
        // 新装时迁移先于管理员创建执行，迁移里的存量回填看不到这个账号，
        // 缺少这一行会让默认工作区的成员列表为空。
        $stmt = mysqli_prepare($link,
            "INSERT IGNORE INTO workspace_members (workspace_id, user_id, role, created_at, updated_at) VALUES (1, ?, 'owner', NOW(), NOW())");
        mysqli_stmt_bind_param($stmt, 'i', $adminId);
        if (mysqli_stmt_execute($stmt)) {
            logLine("已将 {$adminUser} 加入默认工作区（owner）");
        } else {
            logLine('加入默认工作区失败：' . mysqli_stmt_error($stmt), true);
        }
        mysqli_stmt_close($stmt);
    }
}

// ---------------- 4. 生成 PHP 前台 config.php ----------------
// PHP 跳转路径（do.php）与 Go 路径共享同一份库表，因此这里必须是单库配置：
// $admin_db_* 直接复用主库连接（$admin_db_same_as_main = true），
// 双写退化为同库写入，不再需要第二个库的账号与权限。
// 用占位符模板而不是逐行拼接：PHP 里 '\$host' 是字面量反斜杠，很容易把生成的
// 配置文件写坏（曾实际产出 '\$host = ...'）。模板 + strtr 只替换值，不碰代码本身。
$phpConfigTemplate = <<<'PHPTPL'
<?php
// 由一键部署初始化器自动生成（deploy/docker/init.php）。请勿手工提交到版本库。
$host = '{{DB_HOST}}';
$port = {{DB_PORT}};
$user = '{{DB_USER}}';
$pwd = '{{DB_PASSWORD}}';
$dbname = '{{DB_NAME}}';

// 对外短链规范地址（反向代理后填真实对外地址，如 https://s.example.com）。
$public_base_url = '{{PUBLIC_BASE_URL}}';

// 反向代理 IP 白名单：仅当 REMOTE_ADDR 命中此处才信任 X-Forwarded-For。
// 容器部署的代理链（宿主 nginx → 容器 nginx → php-fpm）都在 docker 内网，
// 必须声明网段后 PHP 才会按 X-Forwarded-For 还原真实访客 IP 做限流与审计，
// 否则全体访客会被并成同一个限流桶（20 次/分钟全局共享，瞬间全部 429）。
$trusted_proxies = {{TRUSTED_PROXIES_PHP}};

// 单库模式：管理库与公共库是同一个库，双写连接复用主库。
// 不需要第二个库的账号与权限，也不会有跨库 COLLATE 差异。
$admin_db_same_as_main = true;
if ($admin_db_same_as_main) {
    $admin_db_host = $host;
    $admin_db_port = $port;
    $admin_db_user = $user;
    $admin_db_pwd = $pwd;
    $admin_db_name = $dbname;
} else {
    $admin_db_host = '127.0.0.1';
    $admin_db_port = 3306;
    $admin_db_user = '';
    $admin_db_pwd = '';
    $admin_db_name = '';
}

// config.php 落在只读共享卷（/app/configs），限流桶必须写到容器内可写目录，
// 与 Dockerfile 预创建的 logs/ratelimit（www-data 可写）保持一致；
// 用 __DIR__ 会指向只读卷导致 rate_limit() 写入失败，所有请求恒为 429。
$rate_limit_dir = '/var/www/dwz/logs/ratelimit';

// 必须与后端 config.yaml 的 jwt.member_secret 一致，否则 PHP 与 Go 两条跳转
// 路径的密码解锁 cookie 互不认可（设置了访问密码的短链永远打不开）。
$member_secret = '{{APP_SECRET_KEY}}';

// Go 侧 Redis：会员注销账号时 PHP 直接 DEL shorturl:<uid>，避免 Go 跳转缓存
// 在账号停用后仍返回 302（最长 1 小时）。留空则跳过缓存失效。
$redis_host = '{{REDIS_HOST}}';
$redis_port = {{REDIS_PORT}};
$redis_password = '{{REDIS_PASSWORD}}';

// GeoIP 数据库（ip2region v1）：条件重定向 country 条件与 PHP 跳转路径使用；
// 与 backend 共用 geoip_data 卷（web 容器只读挂载到 /app/data）。下载失败或
// 留空时 PHP 侧不做国家解析，不影响默认跳转。
$geoip_db_path = '{{GEOIP_DB_PATH}}';

// 跳转层收敛（v1.20）：非空时 do.php 把跳转请求代理给 Go 后端 /r/:code，
// 由统一实现求值规则、缓存、计数与 SSE 发布；Go 不可用时自动回落本地逻辑。
// 置空即关闭代理，退回纯 PHP 求值。
$redirect_delegate_url = '{{REDIRECT_DELEGATE_URL}}';

$stats_enabled = false;
$stats_token = '';
PHPTPL;

// 值里的单引号会截断 PHP 单引号字符串，转义后再替换。
$phpEscape = static function (string $v): string {
    return str_replace(['\\', "'"], ['\\\\', "\\'"], $v);
};

$phpConfig = strtr($phpConfigTemplate, [
    '{{DB_HOST}}'         => $phpEscape($dbHost),
    '{{DB_PORT}}'         => (string) $dbPort,
    '{{DB_USER}}'         => $phpEscape($dbUser),
    '{{DB_PASSWORD}}'     => $phpEscape($dbPass),
    '{{DB_NAME}}'         => $phpEscape($dbName),
    '{{PUBLIC_BASE_URL}}' => $phpEscape($publicBaseUrl),
    '{{APP_SECRET_KEY}}'  => $phpEscape($appKey),
    '{{REDIS_HOST}}'      => $phpEscape($redisHost),
    '{{REDIS_PORT}}'      => (string) $redisPort,
    '{{REDIS_PASSWORD}}'  => $phpEscape($redisPass),
    '{{TRUSTED_PROXIES_PHP}}' => $trustedProxiesPhp,
    '{{GEOIP_DB_PATH}}'   => $phpEscape($geoConfigPath),
    '{{REDIRECT_DELEGATE_URL}}' => $phpEscape(rtrim((string) env('REDIRECT_DELEGATE_URL', 'http://backend:' . env('BACKEND_PORT', '8080')), '/')),
]);

$phpConfigPath = $configDir . '/config.php';
if (file_put_contents($phpConfigPath, $phpConfig, LOCK_EX) === false) {
    fatal("写入 {$phpConfigPath} 失败");
}
// 0644 而非 0600：web 容器的 php-fpm 以 www-data 运行，只靠软链指向本文件，
// 0600 会让 acquire 后的 PHP 前台全部 500（do.php/api.php/member.php 都 require 它）。
// 该文件位于共享卷、不在 Web 根下，nginx 也显式拒绝 /config.php，且同卷的
// config.yaml 出于同样理由使用 0644，因此这里保持一致。
@chmod($phpConfigPath, 0644);
@chmod($configDir, 0755); // web 容器需要读到软链目标
logLine('已生成前台 config.php（单库模式，0644，供 php-fpm 读取）');

// ---------------- 4. 打印访问信息 ----------------
$backendUrl = 'http://127.0.0.1:' . env('HTTP_PORT', '8080');
logLine('============================================================');
logLine(' 初始化完成 —— 可以直接登录使用了');
logLine("   管理台地址 : {$publicBaseUrl}/admin/");
logLine("   登录账号   : {$adminUser}");
logLine("   登录密码   : （即 .env 中的 ADMIN_PASSWORD）");
logLine('   单库模式   : 管理表与公共表同库（' . $dbName . '）');
logLine('============================================================');
logLine('提示：登录后请立即在「系统设置」中修改密码；首次登录建议开启两步验证。');

mysqli_close($link);
exit(0);
