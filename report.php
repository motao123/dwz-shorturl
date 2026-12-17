<?php
/*
@name:dwz-shorturl Abuse Report
@description:公开违法信息举报入口：校验短链后写入 violation_reviews 审核队列
*/

include __DIR__ . '/includes/api.inc.php';

$method = isset($_SERVER['REQUEST_METHOD']) ? strtoupper((string)$_SERVER['REQUEST_METHOD']) : 'GET';
$accept = isset($_SERVER['HTTP_ACCEPT']) ? (string)$_SERVER['HTTP_ACCEPT'] : '';
$wantJson = (isset($_GET['format']) && $_GET['format'] === 'json')
    || (isset($_POST['format']) && $_POST['format'] === 'json')
    || stripos($accept, 'application/json') !== false;

// 浏览器直接打开 report.php（而非从 report.html 提交）时回到说明与表单页。
if ($method === 'GET' || $method === 'HEAD') {
    header('Location: ./report.html', true, 302);
    exit();
}
if ($method !== 'POST') {
    if (!headers_sent()) header('Allow: POST');
    report_respond(405, 10010, 'method not allowed');
}

// 同源校验：浏览器跨站表单会带 Origin；与站点公开地址不同源则拒绝，降低被当作
// 第三方垃圾信息提交接口的风险。非浏览器调用（curl/脚本）没有 Origin，按限流约束。
$origin = isset($_SERVER['HTTP_ORIGIN']) ? trim((string)$_SERVER['HTTP_ORIGIN']) : '';
if ($origin !== '') {
    $originHost = strtolower((string)parse_url($origin, PHP_URL_HOST));
    $baseHost = strtolower((string)parse_url((string)(isset($public_base_url) ? $public_base_url : ''), PHP_URL_HOST));
    if ($originHost === '' || ($baseHost !== '' && $originHost !== $baseHost)) {
        report_respond(403, 10020, '请求来源校验失败，请从本站举报页面提交');
    }
}

// 按 IP 限流：正常访客每次举报需要填写表单，10 次/小时足够；防止批量刷队列。
if (!rate_limit_allows('report:' . real_ip(), 10, 3600)) {
    if (!headers_sent()) header('Retry-After: 3600');
    report_respond(429, 10005, '提交过于频繁，请稍后再试');
}

// 蜜罐字段：正常用户看不到，机器人填写后直接返回成功但不入库。
$trap = isset($_POST['website']) && is_string($_POST['website']) ? trim($_POST['website']) : '';
if ($trap !== '') {
    report_respond(200, 1, '举报已提交，感谢反馈', array('duplicate' => false));
}

$target = isset($_POST['target']) && is_string($_POST['target']) ? trim($_POST['target']) : '';
$reason = isset($_POST['reason']) && is_string($_POST['reason']) ? trim($_POST['reason']) : '';
$detail = isset($_POST['detail']) && is_string($_POST['detail']) ? trim($_POST['detail']) : '';
$contact = isset($_POST['contact']) && is_string($_POST['contact']) ? trim($_POST['contact']) : '';

if ($target === '') {
    report_respond(400, 10001, '请填写被举报的短链地址或短码');
}
if (strlen($target) > 512) {
    report_respond(400, 10002, '短链地址过长，请填写完整的短链或短码');
}

$allowedReasons = array('赌博博彩', '色情低俗', '暴恐内容', '诈骗钓鱼', '木马病毒', '盗版侵权', '其他违法');
if (!in_array($reason, $allowedReasons, true)) {
    report_respond(400, 10003, '请选择有效的违规类型');
}
if (report_strlen($detail) > 500) {
    report_respond(400, 10004, '补充说明过长（最多 500 字）');
}
if (report_strlen($contact) > 128) {
    report_respond(400, 10004, '联系方式过长（最多 128 字）');
}

$uid = report_extract_uid($target);
if ($uid === '') {
    report_respond(400, 10002, '请填写有效的短链地址或短码（6-8 位 a-z 与 0-5）');
}

// 解析被举报短链的真实目标：优先公共库 wjoy_log，其次管理库 short_urls（一键部署
// 单库模式下两者同库）。找不到明确报错，避免把不存在的短码写进审核队列制造噪音。
$linkUrl = '';
$stmt = $DB->prepare('SELECT longurl FROM wjoy_log WHERE uid=? LIMIT 1');
if ($stmt) {
    mysqli_stmt_bind_param($stmt, 's', $uid);
    if (mysqli_stmt_execute($stmt)) {
        mysqli_stmt_bind_result($stmt, $rowUrl);
        if (mysqli_stmt_fetch($stmt)) $linkUrl = (string)$rowUrl;
    }
    mysqli_stmt_close($stmt);
}
if ($linkUrl === '' && isset($ADMIN_DB) && $ADMIN_DB && !empty($ADMIN_DB->link)) {
    $stmt = $ADMIN_DB->prepare('SELECT long_url FROM short_urls WHERE uid=? LIMIT 1');
    if ($stmt) {
        mysqli_stmt_bind_param($stmt, 's', $uid);
        if (mysqli_stmt_execute($stmt)) {
            $res = mysqli_stmt_get_result($stmt);
            if ($res && ($row = mysqli_fetch_assoc($res)) && !empty($row['long_url'])) {
                $linkUrl = (string)$row['long_url'];
            }
        }
        mysqli_stmt_close($stmt);
    }
}
if ($linkUrl === '') {
    report_respond(404, 10026, '未找到该短链，请确认短链地址或短码是否正确', array('uid' => $uid));
}

$ip = real_ip();
if (strlen($ip) > 45) $ip = substr($ip, 0, 45);

// 同一 IP 对同一短码 24 小时内的待审核举报去重：重复提交返回成功但不重复排队。
$dupId = 0;
$stmt = $DB->prepare("SELECT id FROM violation_reviews WHERE source='report' AND uid=? AND ip=? AND reviewed=0 AND created_at >= DATE_SUB(NOW(), INTERVAL 1 DAY) LIMIT 1");
if ($stmt) {
    mysqli_stmt_bind_param($stmt, 'ss', $uid, $ip);
    if (mysqli_stmt_execute($stmt)) {
        mysqli_stmt_bind_result($stmt, $dupRow);
        if (mysqli_stmt_fetch($stmt)) $dupId = (int)$dupRow;
    }
    mysqli_stmt_close($stmt);
}
if ($dupId > 0) {
    report_respond(200, 1, '您已提交过该短链的举报，我们正在处理', array('duplicate' => true, 'id' => $dupId, 'uid' => $uid));
}

$source = 'report';
$stmt = $DB->prepare('INSERT INTO violation_reviews (url, uid, reason, detail, contact, ip, source) VALUES (?,?,?,?,?,?,?)');
if (!$stmt) {
    report_respond(500, 10010, '提交失败，请稍后重试');
}
mysqli_stmt_bind_param($stmt, 'sssssss', $linkUrl, $uid, $reason, $detail, $contact, $ip, $source);
$ok = mysqli_stmt_execute($stmt);
$errno = mysqli_stmt_errno($stmt);
mysqli_stmt_close($stmt);
if (!$ok) {
    error_log('[dwz] report insert failed: errno=' . $errno);
    report_respond(500, 10010, '提交失败，请稍后重试');
}
$id = isset($DB->link) ? (int)mysqli_insert_id($DB->link) : 0;
report_respond(200, 1, '举报已提交，我们将在 48 小时内复核', array('duplicate' => false, 'id' => $id, 'uid' => $uid));

/**
 * 从短码或短链 URL 中提取被举报的短码（6-8 位 a-z 与 0-5）。
 * 支持：裸短码、/<code>、/r/<code>、/do.php?uid=<code>、带子目录部署的短链。
 */
function report_extract_uid($target) {
    $target = trim((string)$target);
    if (preg_match('/^[a-z0-5]{6,8}$/', $target)) return $target;
    $parts = @parse_url($target);
    if (!is_array($parts)) return '';
    $path = isset($parts['path']) ? (string)$parts['path'] : '';
    if (!empty($parts['query'])) {
        parse_str((string)$parts['query'], $q);
        if (isset($q['uid']) && preg_match('/^[a-z0-5]{6,8}$/', (string)$q['uid'])) return (string)$q['uid'];
    }
    if (preg_match('~/r/([a-z0-5]{6,8})/?$~', $path, $m)) return $m[1];
    if (preg_match('~/([a-z0-5]{6,8})/?$~', $path, $m)) return $m[1];
    return '';
}

function report_strlen($s) {
    if (function_exists('mb_strlen')) return mb_strlen($s, 'UTF-8');
    $n = preg_match_all('/./us', $s, $m);
    return $n === false ? strlen($s) : $n;
}

function report_respond($status, $result, $msg, $data = array()) {
    global $wantJson, $DB;
    $ok = $result === 1;
    if (!headers_sent()) {
        http_response_code($status);
        header('Cache-Control: no-store');
        header('Pragma: no-cache');
        header('X-Robots-Tag: noindex, nofollow');
        header('Content-Type: ' . ($wantJson ? 'application/json; charset=utf-8' : 'text/html; charset=utf-8'));
    }
    if ($wantJson) {
        $payload = array('code' => $ok ? 1 : 0, 'msg' => $msg, 'result' => $result);
        if ($ok && !empty($data)) $payload['data'] = $data;
        echo json_encode($payload, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    } else {
        echo report_html_page($ok, $msg);
    }
    if (isset($DB) && $DB) $DB->close();
    exit();
}

function report_html_page($ok, $msg) {
    $title = $ok ? '举报已提交' : '提交未完成';
    $icon = $ok ? '✅' : '⚠️';
    $safeTitle = htmlspecialchars($title, ENT_QUOTES, 'UTF-8');
    $safeMsg = htmlspecialchars((string)$msg, ENT_QUOTES, 'UTF-8');
    return '<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">'
        . '<meta name="viewport" content="width=device-width,initial-scale=1">'
        . '<title>' . $safeTitle . ' - 短网址</title>'
        . '<meta name="robots" content="noindex,nofollow">'
        . '<meta name="referrer" content="no-referrer">'
        . '<style>'
        . ':root{--p:#f6f7f9;--c:#fff;--l:#e4e7ec;--t:#101828;--d:#667085;--b:#155eef;--bh:#0b44c4;--ok:#12805c;--bad:#d92d20}'
        . '@media (prefers-color-scheme:dark){:root{--p:#0d1b20;--c:#111b24;--l:#23343b;--t:#e6edf3;--d:#98a6b3;--b:#2f6bf0;--bh:#4b82ff;--ok:#34d399;--bad:#f87171}}'
        . '*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--p);color:var(--t);font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif}'
        . '.card{width:min(92vw,420px);background:var(--c);border:1px solid var(--l);border-radius:14px;padding:30px 26px;text-align:center;box-shadow:0 8px 30px rgba(16,24,40,.08)}'
        . '.ic{font-size:34px;margin:0 0 10px}h1{font-size:18px;margin:0 0 10px}'
        . 'p{font-size:13.5px;line-height:1.75;color:var(--d);margin:0 0 20px}'
        . '.ok{color:var(--ok)}.bad{color:var(--bad)}'
        . '.acts{display:flex;flex-direction:column;gap:10px}'
        . 'a{display:block;padding:11px;border-radius:9px;font-size:14px;font-weight:650;text-decoration:none}'
        . 'a.primary{background:var(--b);color:#fff}a.primary:hover{background:var(--bh)}'
        . 'a.ghost{border:1px solid var(--l);color:var(--t)}a.ghost:hover{border-color:var(--b);color:var(--b)}'
        . '</style></head><body><div class="card">'
        . '<p class="ic">' . $icon . '</p><h1 class="' . ($ok ? 'ok' : 'bad') . '">' . $safeTitle . '</h1>'
        . '<p>' . $safeMsg . '</p>'
        . '<div class="acts"><a class="primary" href="./">返回首页</a>'
        . '<a class="ghost" href="./report.html">继续举报 / 查看说明</a></div>'
        . '</div></body></html>';
}
