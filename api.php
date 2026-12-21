<?php
/*
@name:dwz-shorturl API
@description:dwz-shorturl接口文件
*/
include __DIR__ . '/includes/api.inc.php';
include __DIR__ . '/includes/auth.php';

// 会员会话以 member_current 校验（token_version + member_sessions 未吊销）为准，
// 避免管理员强制下线后 PHP 会话里的 member_id 仍能在本入口建链。
$session_member = member_current($DB);
$session_member_id = $session_member ? (int)$session_member['id'] : 0;

$format = isset($_POST['format']) && is_string($_POST['format']) ? $_POST['format'] : '';
if (!isset($_SERVER['REQUEST_METHOD']) || $_SERVER['REQUEST_METHOD'] !== 'POST') {
    if (!headers_sent()) header('Allow: POST');
    api_result(0, 'method not allowed', 10010, 405);
}

$longurl = isset($_POST['url']) && is_string($_POST['url']) ? trim($_POST['url']) : '';
$custom = isset($_POST['custom']) && is_string($_POST['custom']) ? trim($_POST['custom']) : '';
// 未显式传有效期时取后台配置的默认值（0 = 永久有效）
$expire_raw = isset($_POST['expire']) && $_POST['expire'] !== ''
    ? $_POST['expire']
    : system_config_int('shorturl.default_expire_days', 0);
$password = isset($_POST['password']) && is_string($_POST['password']) ? $_POST['password'] : '';
$domain_id = isset($_POST['domain']) && is_string($_POST['domain']) ? trim($_POST['domain']) : '';
// A3：domain 参数必须是纯数字 ID，且仅登录会员可用（匿名传 domain 一律忽略，
// 避免匿名枚举域名池）。非法值直接忽略。
if ($domain_id !== '' && !ctype_digit($domain_id)) {
    $domain_id = null;
}
if ($domain_id !== null && $domain_id !== '' && $session_member_id <= 0) {
    $domain_id = null;
}

if (!headers_sent() && $format !== 'txt') header('Content-Type: application/json; charset=utf-8');

// CSRF 防护：仅当请求携带已登录会员会话时校验（与 member.php / batch.php 一致），
// 避免攻击者借受害者身份建链。匿名 API 调用（curl、API Key 等无会话请求）不受影响。
if ($session_member_id > 0) {
    $csrf = isset($_POST['csrf']) && is_string($_POST['csrf']) ? trim($_POST['csrf']) : '';
    if ($csrf === '' || !hash_equals($_SESSION['member_csrf'] ?? '', $csrf)) {
        api_result(0, '页面已过期，请刷新后重试', 10020, 403);
    }
}

// B11：限流必须在任何昂贵的校验（validate_long_url 含 DNS 解析）之前执行，
// 否则攻击者可用解析开销打满请求，导致限流失效。
// 'api:' 前缀（#17）：会员注册/登录此前也传裸 real_ip()，三条不同的限额共用同一个桶。
if (!rate_limit_allows('api:' . real_ip(), system_config_int('shorturl.anon_rate_max', 20), system_config_int('shorturl.anon_rate_window', 60))) {
    if (!headers_sent()) header('Retry-After: 60');
    api_result(0, '请求过于频繁，请稍后再试', 10005, 429);
}

// 自定义短码总开关：关闭后所有 custom 参数一律拒绝（后台可即时切换）
if ($custom !== '' && !system_config_bool('shorturl.allow_custom_code', true)) {
    api_result(0, '站点已关闭自定义短码，请使用系统生成的短码', 10006, 422);
}

// 注册制开关：管理员在后台系统配置开启后，匿名建链一律引导注册/登录
// （batch.php 本就要求登录，不受影响）。会员 CSRF 校验在上方不受影响。
if ($session_member_id <= 0 && member_only_create_enabled()) {
    api_result(0, '当前站点已开启「仅注册使用」，请先注册或登录后再生成短链', 10015, 401);
}

$validation = validate_long_url($longurl);
if (!$validation[0]) api_result(0, $validation[1], $validation[2], 400);
$violation = check_url_violation($longurl);
if ($violation['blocked']) {
    log_violation($DB, $longurl, $violation['reason'], 'api');
    api_result(0, '目标网址包含违规内容，已拦截', 10014, 422);
}
if (!validate_custom_code($custom)) api_result(0, '自定义短码格式错误（需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，且以字母或数字开头；不能使用系统保留路径）', 10006, 422);
$expire = validate_expire_days($expire_raw);
if ($expire === false) api_result(0, '有效期仅支持 0、1、7、30 或 365 天', 10008, 422);

// 生效时间 / 最大访问次数（可选）：仅影响新建短链，重复提交同一 URL 复用已有
// 短链时不改写其策略（与有效期/密码的既有语义一致）。
// start_at 接受 YYYY-MM-DD HH:MM:SS 或 RFC3339，按站点本地时区存储。
$max_visits = null;
$max_visits_raw = isset($_POST['max_visits']) && is_string($_POST['max_visits']) ? trim($_POST['max_visits']) : '';
if ($max_visits_raw !== '') {
    if (!ctype_digit($max_visits_raw) || (int)$max_visits_raw < 1 || (int)$max_visits_raw > 1000000) {
        api_result(0, '最大访问次数需为 1-1000000 的整数', 10008, 422);
    }
    $max_visits = (int)$max_visits_raw;
}
$start_at = null;
$start_at_raw = isset($_POST['start_at']) && is_string($_POST['start_at']) ? trim($_POST['start_at']) : '';
if ($start_at_raw !== '') {
    $start_ts = strtotime($start_at_raw);
    if ($start_ts === false) api_result(0, '生效时间格式不正确（如 2026-12-20 09:00:00）', 10008, 422);
    if ($expire > 0 && $start_ts >= time() + $expire * 86400) {
        api_result(0, '生效时间必须早于过期时间', 10008, 422);
    }
    $start_at = date('Y-m-d H:i:s', $start_ts);
}

// C 类改造：短链唯一性从「URL 全局唯一」改为「同一会员内唯一」。
// 会员已登录时，其短链独立于匿名池与其他会员，可复用已有短码而不报冲突；
// 匿名请求仍走全局池，语义与改造前一致（避免历史匿名短链被重复创建）。
$owner_member = $session_member_id;
$owner_scope = url_scope_key($owner_member);
$owner_hash = url_scope_hash($longurl, $owner_scope);
$owner_uid = find_uid_by_scope($DB, $owner_hash);
if ($owner_uid !== '' && ($custom === '' || $custom === $owner_uid)) {
    // 该作用域下已存在同一目标 URL 的短链：复用已有短码，不重复 INSERT。
    //
    // A5 修复：这里原来会无条件 UPDATE wjoy_log.expire_at。匿名作用域是所有
    // 匿名请求共享的池子（member_id=0 → w:0），于是任何人只要知道某条长链，
    // 重发一次带 expire 的请求就能把全网在用的永久链改成 1 天后 410，且原值
    // 不可恢复；同一次调用还会把管理库副本的 password_hash 清成 NULL，使 Go
    // 跳转路径随后免密放行。
    //
    // 现在的语义与 PHP 侧既有函数 renew_if_expired() 一致：只在短链「已过期」
    // 时才续期，未过期或永久链保持原样。「续期」不再是「任意改写」。
    $r = short_url_result($owner_uid, 'existing', 'existence', $domain_id);
    if ($expire > 0) {
        $current_expire = null;
        if (isset($DB) && !empty($DB->link)) {
            $stmt = $DB->prepare('SELECT expire_at FROM wjoy_log WHERE url_hash=? LIMIT 1');
            if ($stmt) {
                mysqli_stmt_bind_param($stmt, 's', $owner_hash);
                mysqli_stmt_execute($stmt);
                $res = mysqli_stmt_get_result($stmt);
                if ($res && ($row = mysqli_fetch_assoc($res))) $current_expire = $row['expire_at'];
                mysqli_stmt_close($stmt);
            }
        }
        $is_expired = $current_expire !== null && $current_expire !== ''
            && strtotime($current_expire) !== false && strtotime($current_expire) < time();
        if ($is_expired) {
            $expire_at = date('Y-m-d H:i:s', time() + $expire * 86400);
            if (isset($DB) && !empty($DB->link)) {
                $stmt = $DB->prepare('UPDATE wjoy_log SET expire_at=? WHERE url_hash=?');
                if ($stmt) {
                    mysqli_stmt_bind_param($stmt, 'ss', $expire_at, $owner_hash);
                    mysqli_stmt_execute($stmt);
                    mysqli_stmt_close($stmt);
                }
                // password_hash 传 null 表示「本次请求未提供密码」；sync 内部对
                // null 不再下发，避免抹掉既有密码保护。
                sync_short_url_to_admin($owner_uid, $longurl, $expire_at, $owner_member, null);
            }
            $r = short_url_result($owner_uid, 'renewed', 'renewed', $domain_id);
        }
    }
} else {
    $r = create_short_url($DB, $longurl, $custom, $expire, $domain_id, $password, $owner_member, $owner_hash);
}
$claim_token = '';
if ($r['result'] == 1) {
    // 关联当前登录会员（未登录时为 0，sync 内部会转为 NULL），使单条生成的短链也能在会员中心“我的短链”看到
    $password_hash = $password !== '' ? password_hash($password, PASSWORD_DEFAULT) : null;
    // 仅在新建时回写 admin 表；复用已有短链时不做无意义的重复提交。
    if ($r['state'] === 'created') {
        $claim_token_hash = null;
        // 游客短链：签发一次性认领令牌，仅返回给创建它的浏览器。
        // 服务端只存 SHA-256 哈希，会员认领时必须提交明文令牌；公开短码本身
        // 不足以证明归属（否则任何知道短链的人都能认领并劫持它）。
        if ($owner_member <= 0) {
            $claim_token = bin2hex(random_bytes(24));
            $claim_token_hash = hash('sha256', $claim_token);
        }
        sync_short_url_to_admin($r['code'], $longurl, $expire > 0 ? date('Y-m-d H:i:s', time() + $expire * 86400) : null, $owner_member, $password_hash, $claim_token_hash, $start_at, $max_visits);
        // 新创建的短链派发 link.created 事件（与 Go 公开 API 行为对齐）
        dispatch_webhook_event('link.created', array(
            'id' => $r['code'],
            'uid' => $r['code'],
            'long_url' => $longurl,
            'short_url' => isset($r['short_url']) ? $r['short_url'] : '',
        ));
    }
}
$status = $r['result'] == 1 ? 200 : (in_array($r['result'], array(10007, 10013), true) ? 409 : 500);
api_result(
    $r['result'] == 1 ? $r['code'] : 0,
    $r['msg'],
    $r['result'],
    $status,
    isset($r['short_url']) ? $r['short_url'] : '',
    isset($r['state']) ? $r['state'] : '',
    $claim_token
);

function api_result($code, $msg, $result, $status = 200, $short_url = '', $state = '', $claim_token = '') {
    global $format, $DB;
    if (!headers_sent()) http_response_code($status);
    if ($format === 'txt') {
        echo $code === 0 ? $msg : ($short_url !== '' ? $short_url : $code);
    } else {
        $payload = array('code' => $code, 'msg' => $msg, 'result' => $result);
        if ($short_url !== '') $payload['short_url'] = $short_url;
        if ($state !== '') $payload['state'] = $state;
        if ($claim_token !== '') $payload['claim_token'] = $claim_token;
        echo json_encode($payload, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    }
    if (isset($DB)) $DB->close();
    exit();
}
