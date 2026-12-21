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

// ---------------------------------------------------------------------------
// P2-2 举报处理结果查询：举报人凭提交时拿到的查询编号自查处理状态。
// 只回处理结果与说明，绝不返回举报人 IP / 联系方式 / 内部审核备注。
// 未带查询编号的 GET 仍然回到说明与表单页（保持原有行为）。
// ---------------------------------------------------------------------------
$ticketRaw = '';
if (isset($_GET['ticket']) && is_string($_GET['ticket'])) $ticketRaw = $_GET['ticket'];
if ($ticketRaw === '' && isset($_POST['ticket']) && is_string($_POST['ticket'])) $ticketRaw = $_POST['ticket'];
$isLookup = $ticketRaw !== '' || (isset($_GET['action']) && $_GET['action'] === 'lookup');

// 浏览器直接打开 report.php（而非从 report.html 提交）时回到说明与表单页。
if ($method === 'GET' || $method === 'HEAD') {
    if ($isLookup) {
        // 按 IP 独立限流：查询只需要一个编号，30 次/10 分钟足够正常使用，
        // 同时把「穷举编号」的成本压在可控范围。
        if (!rate_limit_allows('report-lookup:' . real_ip(), 30, 600)) {
            if (!headers_sent()) header('Retry-After: 600');
            report_respond(429, 10005, '查询过于频繁，请稍后再试', array(), '查询过于频繁');
        }
        $ticket = report_normalize_ticket($ticketRaw);
        $row = null;
        if ($ticket !== '') {
            $stmt = $DB->prepare('SELECT ticket, uid, reviewed, feedback_result, feedback_note, feedback_at, created_at FROM violation_reviews WHERE ticket=? LIMIT 1');
            if ($stmt) {
                mysqli_stmt_bind_param($stmt, 's', $ticket);
                if (mysqli_stmt_execute($stmt)) {
                    $res = mysqli_stmt_get_result($stmt);
                    if ($res && ($found = mysqli_fetch_assoc($res))) $row = $found;
                }
                mysqli_stmt_close($stmt);
            }
        }
        if (!$row) {
            // 格式非法与查不到统一一种答复：区分开就等于把接口变成编号枚举探针。
            report_respond(404, 10027, '未找到对应的举报记录，请核对查询编号', array(), '未查到举报记录');
        }
        report_respond(200, 1, '查询成功', array('status' => report_public_status($row)), '举报处理结果');
    }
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
    report_respond(400, 10002, '请填写有效的短链地址或短码（3-16 位小写字母、数字、连字符或下划线）');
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
    // 重复提交返回同一条记录的查询编号：举报人可能丢掉了第一次的编号，
    // 而这条记录本来就是他提交的（同 IP + 同短码 + 24h 内待审），不泄露额外信息。
    $dupTicket = '';
    $stmt = $DB->prepare('SELECT ticket FROM violation_reviews WHERE id=? LIMIT 1');
    if ($stmt) {
        mysqli_stmt_bind_param($stmt, 'i', $dupId);
        if (mysqli_stmt_execute($stmt)) {
            mysqli_stmt_bind_result($stmt, $dupTicketRow);
            if (mysqli_stmt_fetch($stmt)) $dupTicket = (string)$dupTicketRow;
        }
        mysqli_stmt_close($stmt);
    }
    report_respond(200, 1, '您已提交过该短链的举报，我们正在处理', array('duplicate' => true, 'id' => $dupId, 'uid' => $uid, 'ticket' => $dupTicket));
}

$source = 'report';
// 查询编号（P2-2）：举报人凭它自查处理结果，是唯一凭据，落库时生成。
$ticket = report_generate_ticket();
$stmt = $DB->prepare('INSERT INTO violation_reviews (url, uid, reason, detail, contact, ip, source, ticket) VALUES (?,?,?,?,?,?,?,?)');
if (!$stmt) {
    report_respond(500, 10010, '提交失败，请稍后重试');
}
mysqli_stmt_bind_param($stmt, 'ssssssss', $linkUrl, $uid, $reason, $detail, $contact, $ip, $source, $ticket);
$ok = mysqli_stmt_execute($stmt);
$errno = mysqli_stmt_errno($stmt);
mysqli_stmt_close($stmt);
if (!$ok) {
    error_log('[dwz] report insert failed: errno=' . $errno);
    report_respond(500, 10010, '提交失败，请稍后重试');
}
$id = isset($DB->link) ? (int)mysqli_insert_id($DB->link) : 0;
// Webhook 生命周期事件（v1.20）：新举报进入人工审核队列后派发 violation.reported，
// 便于运营侧即时告警；载荷不含举报人联系方式，只带工单号与被举报短码。
dispatch_webhook_event('violation.reported', array(
    'id' => $id,
    'uid' => $uid,
    'reason' => $reason,
    'ticket' => $ticket,
));
report_respond(200, 1, '举报已提交，我们将在 48 小时内复核', array('duplicate' => false, 'id' => $id, 'uid' => $uid, 'ticket' => $ticket));

/**
 * 从短码或短链 URL 中提取被举报的短码（3-16 位 a-z0-9_-，v1.27 起）。
 * 支持：裸短码、/<code>、/r/<code>、/do.php?uid=<code>、带子目录部署的短链。
 */
function report_extract_uid($target) {
    $target = trim((string)$target);
    if (preg_match('/^[a-z0-9][a-z0-9_-]{2,15}(\/[a-z0-9][a-z0-9_-]{2,15}){0,2}$/', $target)) return $target;
    $parts = @parse_url($target);
    if (!is_array($parts)) return '';
    $path = isset($parts['path']) ? (string)$parts['path'] : '';
    if (!empty($parts['query'])) {
        parse_str((string)$parts['query'], $q);
        if (isset($q['uid']) && preg_match('/^[a-z0-9][a-z0-9_-]{2,15}(\/[a-z0-9][a-z0-9_-]{2,15}){0,2}$/', (string)$q['uid'])) return (string)$q['uid'];
    }
    if (preg_match('~/r/((?:[a-z0-9][a-z0-9_-]{2,15})(?:/[a-z0-9][a-z0-9_-]{2,15}){0,2})/?$~', $path, $m)) return $m[1];
    if (preg_match('~/((?:[a-z0-9][a-z0-9_-]{2,15})(?:/[a-z0-9][a-z0-9_-]{2,15}){0,2})/?$~', $path, $m)) return $m[1];
    return '';
}

function report_strlen($s) {
    if (function_exists('mb_strlen')) return mb_strlen($s, 'UTF-8');
    $n = preg_match_all('/./us', $s, $m);
    return $n === false ? strlen($s) : $n;
}

function report_respond($status, $result, $msg, $data = array(), $title = '') {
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
        echo report_html_page($ok, $msg, is_array($data) ? $data : array(), $title);
    }
    if (isset($DB) && $DB) $DB->close();
    exit();
}

function report_html_page($ok, $msg, $data = array(), $titleOverride = '') {
    $title = $titleOverride !== '' ? $titleOverride : ($ok ? '举报已提交' : '提交未完成');
    $icon = $ok ? '✅' : '⚠️';
    $safeTitle = htmlspecialchars($title, ENT_QUOTES, 'UTF-8');
    $safeMsg = htmlspecialchars((string)$msg, ENT_QUOTES, 'UTF-8');
    // 查询编号只在提交成功时展示给举报人：这是日后自查处理结果的唯一凭据，
    // 页面上明确提示「请自行保存」，避免用户关掉页面后就再也查不到。
    $ticketBlock = '';
    $ticket = isset($data['ticket']) && is_string($data['ticket']) ? $data['ticket'] : '';
    if ($ticket !== '') {
        $safeTicket = htmlspecialchars($ticket, ENT_QUOTES, 'UTF-8');
        $ticketBlock = '<p class="ticket">查询编号：<b>' . $safeTicket . '</b><br>'
            . '<span class="ticket-hint">请妥善保存，可凭它在举报页面查询处理进度与结果。</span></p>';
    }
    // 查询结果页（report.php?ticket=... 的 HTML 分支）：只列处理结论与说明，
    // 与 JSON 分支同一份白名单字段，不含任何举报人隐私。
    $status = isset($data['status']) && is_array($data['status']) ? $data['status'] : null;
    if ($status !== null) {
        $rows = array(
            '被举报短码' => (string)($status['uid'] ?? ''),
            '提交时间'   => (string)($status['submitted_at'] ?? ''),
            '处理状态'   => !empty($status['reviewed']) ? '已处理' : '处理中',
            '处理结果'   => (string)($status['result_label'] ?? ''),
            '处理说明'   => (string)($status['note'] ?? ''),
            '处理时间'   => (string)($status['feedback_at'] ?? ''),
            '查询编号'   => (string)($status['ticket'] ?? ''),
        );
        $lines = '';
        foreach ($rows as $label => $value) {
            if ($value === '') continue;
            $lines .= '<li><span>' . htmlspecialchars($label, ENT_QUOTES, 'UTF-8') . '</span>'
                . '<b>' . htmlspecialchars($value, ENT_QUOTES, 'UTF-8') . '</b></li>';
        }
        $ticketBlock .= '<ul class="lookup-list">' . $lines . '</ul>';
    }
    // 样式统一来自 assets/brand.css（与 Go/PHP 其他品牌页同一份文本，
    // 且该文本的 sha256 是 nginx CSP style-src 的唯一内联白名单）。
    return '<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">'
        . '<meta name="viewport" content="width=device-width,initial-scale=1">'
        . '<title>' . $safeTitle . ' - 短网址</title>'
        . '<meta name="robots" content="noindex,nofollow">'
        . '<meta name="referrer" content="no-referrer">'
        . '<style>' . brand_page_css() . '</style></head>'
        . '<body class="brand-page"><div class="card">'
        . '<p class="ic">' . $icon . '</p><h1 class="' . ($ok ? 'ok' : 'bad') . '">' . $safeTitle . '</h1>'
        . '<p>' . $safeMsg . '</p>'
        . $ticketBlock
        . '<div class="acts"><a class="primary" href="./">返回首页</a>'
        . '<a class="ghost" href="./report.html">继续举报 / 查看说明</a></div>'
        . '</div></body></html>';
}
