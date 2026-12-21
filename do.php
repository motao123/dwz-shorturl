<?php
/*
@name:dwz-shorturl Redirect
@description:dwz-shorturl跳转文件
*/
include __DIR__ . '/includes/api.inc.php';

$uid = isset($_GET['uid']) && is_string($_GET['uid']) ? trim($_GET['uid']) : '';
if ($uid === '' || !preg_match('/^[a-z0-9][a-z0-9_-]{2,15}(\/[a-z0-9][a-z0-9_-]{2,15}){0,2}$/', $uid)) redirect_error(404, 'Not Found');

// 跳转层收敛（v1.20）：配置 $redirect_delegate_url 后，do.php 不再自行执行跳转
// 求值与计数，而是把请求代理给 Go 后端的 /r/:code（统一跳转实现、缓存、点击
// 队列与 SSE 发布）。代理失败（Go 不可用/超时/未安装 curl）时记录日志并回落
// 到下方本地逻辑，保证纯 PHP 或 Go 短暂故障时短链仍可访问。
// 可用 $redirect_delegate_url = '' 关闭；非 Docker 部署默认关闭。
$__dwzDelegateUrl = isset($redirect_delegate_url) ? trim((string) $redirect_delegate_url) : '';
if ($__dwzDelegateUrl !== '' && do_delegate_redirect_to_go($uid, $__dwzDelegateUrl)) {
    if (isset($DB) && is_object($DB)) $DB->close();
    exit();
}

$stmt = $DB->prepare('SELECT longurl, expire_at, status, password_hash FROM wjoy_log WHERE uid=? LIMIT 1');
if (!$stmt) redirect_error(500, 'Internal Server Error');
mysqli_stmt_bind_param($stmt, 's', $uid);
if (!mysqli_stmt_execute($stmt)) { mysqli_stmt_close($stmt); redirect_error(500, 'Internal Server Error'); }
mysqli_stmt_bind_result($stmt, $t_url, $expire_at, $status, $password_hash);
if (!mysqli_stmt_fetch($stmt)) { mysqli_stmt_close($stmt); redirect_error(404, 'Not Found'); }
mysqli_stmt_close($stmt);

// Soft-deleted links (admin/member) are disabled and stop being served.
// 与 Go 跳转路径对齐：禁用/已删除统一 410 +「这个短链已被停用」文案，
// 此前 PHP 返回 404「短链不存在」、Go 返回 410「已被停用」，同一短链两条
// 路径的状态码与用户看到的解释不一致。
if ((int)$status !== 1) redirect_error(410, '短链已禁用');

if (!empty($expire_at)) {
    $expires = strtotime($expire_at);
    if ($expires !== false && $expires <= time()) redirect_error(410, '短链已过期');
}

// 生效时间 / 访问次数上限（short_urls 为权威策略表；wjoy_log 无这些列）。
// 在密码校验前检查生效时间，避免未生效链接先暴露密码页；次数扣减放在
// 密码解锁与目标校验之后，密码页浏览不消耗额度。
$limitId = null;
$limitWorkspaceId = null;
$limitStartAt = null;
$limitMaxVisits = null;
$limitForwardQuery = null;
$limitOGTitle = null;
$limitOGDescription = null;
$limitOGImage = null;
$limitTitle = null;
$limitConvTrack = null;
$adminDb = isset($GLOBALS['ADMIN_DB']) ? $GLOBALS['ADMIN_DB'] : null;
if ($adminDb && !empty($adminDb->link)) {
    $limitStmt = $adminDb->prepare('SELECT id, workspace_id, start_at, max_visits, forward_query, og_title, og_description, og_image, title, conv_track FROM short_urls WHERE uid=? AND deleted_at IS NULL LIMIT 1');
    if ($limitStmt) {
        mysqli_stmt_bind_param($limitStmt, 's', $uid);
        if (mysqli_stmt_execute($limitStmt)) {
            mysqli_stmt_bind_result($limitStmt, $limitId, $limitWorkspaceId, $limitStartAt, $limitMaxVisits, $limitForwardQuery, $limitOGTitle, $limitOGDescription, $limitOGImage, $limitTitle, $limitConvTrack);
            if (!mysqli_stmt_fetch($limitStmt)) {
                $limitId = null; $limitWorkspaceId = null; $limitStartAt = null; $limitMaxVisits = null;
                $limitForwardQuery = null; $limitOGTitle = null; $limitOGDescription = null; $limitOGImage = null; $limitTitle = null; $limitConvTrack = null;
            }
        }
        mysqli_stmt_close($limitStmt);
    }
}
if (!empty($limitStartAt)) {
    $startTs = strtotime($limitStartAt);
    if ($startTs !== false && $startTs > time()) redirect_error(403, '短链尚未生效');
}

// 密码保护：未解锁前展示密码页，仅解锁成功才跳转/计数。
if (!empty($password_hash)) {
    if (!password_unlock_ok($uid)) {
        if (($_SERVER['REQUEST_METHOD'] ?? 'GET') === 'POST') {
            // 尝试限流：每个 IP + 短码 60 秒内最多 5 次，避免密码被离线暴力穷举。
            // 键里必须带 IP：只按 $uid 计数时，任何人 POST 5 次错密码就能让所有访客
            // 60 秒内解不开这条短链（可循环维持），Go 侧 redirect.go 一直是 IP+uid。
            // 限流器不可用时本分支选择拒绝（fail-closed）：`!== true` 同时覆盖「超限」
            // 与「故障」，不再依赖 false 的假值巧合。密码尝试属安全控制，被挡住不影响
            // 短链本身可用，所以不走 #18 的放行原则。
            $pwAllowed = function_exists('rate_limit')
                ? rate_limit('pwtry:' . real_ip() . ':' . $uid, 5, 60)
                : true;
            if ($pwAllowed !== true) {
                if (!headers_sent()) { http_response_code(429); header('Retry-After: 60'); }
                echo password_page_html($uid, '尝试次数过多，请稍后再试');
                exit;
            }
            $pw = isset($_POST['password']) && is_string($_POST['password']) ? $_POST['password'] : '';
            if (password_verify($pw, (string)$password_hash)) {
                set_password_unlock_cookie($uid);
                $back = rtrim($public_base_url, '/') . '/' . $uid;
                header('Location: ' . $back, true, 302);
                exit;
            }
            echo password_page_html($uid, '密码错误，请重试');
            exit;
        }
        echo password_page_html($uid, '');
        exit;
    }
}

// A5：已移除遗留的 base64 兼容分支。历史上被 base64 编码的旧数据应通过
// backend/migrations/php/legacy_schema.php 一次性清洗；在热路径上静默改写 302 目标会
// 导致跳转结果与库中记录不符（审计困难），且可绕过创建时的 SSRF 规则。
// 跳转不抓取目标，创建时已完成 SSRF/DNS 校验；此处跳过 DNS 解析以避免每次跳转的解析开销，
// 但始终拒绝云元数据地址（isPrivateHost 内部已在 skip_dns 下保留该分支）。
$validation = validate_long_url($t_url, true);
if (!$validation[0]) redirect_error(410, '短链目标无效');

// 访问次数上限：与 Go 侧 consumeVisit 使用同一条件 UPDATE，原子扣减；
// 未达上限的链接完全不写库（普通短链零额外开销）。
// 机器人访问不消耗额度（Go 侧同样跳过 consumeVisit），避免链接预览/监控探针
// 把一次性短链打满；明细仍以 is_bot=1 记录但不计数、不触发 link.clicked。
$isBotClick = analytics_click_is_bot();
if ($limitMaxVisits !== null && !$isBotClick) {
    $capStmt = $adminDb->prepare('UPDATE short_urls SET visit_count = visit_count + 1 WHERE uid=? AND deleted_at IS NULL AND max_visits IS NOT NULL AND visit_count < max_visits');
    $capOk = false;
    if ($capStmt) {
        mysqli_stmt_bind_param($capStmt, 's', $uid);
        if (mysqli_stmt_execute($capStmt) && mysqli_stmt_affected_rows($capStmt) > 0) $capOk = true;
        mysqli_stmt_close($capStmt);
    }
    if (!$capOk) redirect_error(410, '短链访问次数已达上限');
}

// 条件重定向规则（v1.16）：与 Go /r/:code 同一套求值语义（见 includes/link_rules.php
// 与共享契约用例 tests/contracts/redirect_rules_cases.json）；未配置规则、全部未命中
// 或规则表尚未迁移时保持默认长链，不影响普通跳转。目标地址在保存规则时已过
// SSRF 校验，这里再按短链目标同一规则复核一次（不解析 DNS）。
$redirectTarget = $t_url;
if (!empty($limitId)) {
    $ruleTarget = link_rule_target_for_request($adminDb, $limitId, $uid);
    if ($ruleTarget !== '') {
        $ruleValidation = validate_long_url($ruleTarget, true);
        if (!$ruleValidation[0]) redirect_error(410, '短链目标无效');
        $redirectTarget = $ruleTarget;
    }
}

// 查询参数透传（v1.19）：与 Go 侧一致，目标已有同名参数时保留目标值；PHP 路径
// 排除路由参数 uid（?uid=<短码> 仅供 do.php 自身路由，不属于访客查询串）。
if (!empty($limitForwardQuery) && isset($_GET) && is_array($_GET)) {
    $redirectTarget = append_forward_query($redirectTarget, $_GET, 'uid');
}

// 转化归因（v1.21）：开启 conv_track 且非机器人访问时生成 24 位点击标识并
// 追加到跳转目标（dwz_cid），同时写入 click_logs.click_id（Go 侧同语义）。
$clickId = '';
if (!empty($limitConvTrack) && !$isBotClick) {
    $clickId = bin2hex(random_bytes(12));
    $redirectTarget = append_tracking_param($redirectTarget, 'dwz_cid', $clickId);
}

// Open Graph 链接预览（v1.19）：配置了自定义 og_* 字段且访客为爬虫/预览抓取时
// 返回带 og:title / og:description / og:image / og:url 的 HTML 预览页（与 Go 侧
// 一致），普通浏览器继续 302；预览页不计点击、不消耗访问次数。
$ogTitleStr = $limitOGTitle === null ? '' : (string)$limitOGTitle;
$ogDescStr = $limitOGDescription === null ? '' : (string)$limitOGDescription;
$ogImageStr = $limitOGImage === null ? '' : (string)$limitOGImage;
if ($ogTitleStr !== '' || $ogDescStr !== '' || $ogImageStr !== '') {
    $uaRaw = isset($_SERVER['HTTP_USER_AGENT']) ? (string)$_SERVER['HTTP_USER_AGENT'] : '';
    if (analytics_is_bot_user_agent($uaRaw)) {
        if (!headers_sent()) {
            header('Content-Type: text/html; charset=utf-8');
            header('Cache-Control: no-store, private, max-age=0');
            header('X-Robots-Tag: noindex, nofollow');
        }
        echo link_preview_page_html($uid, $ogTitleStr, $ogDescStr, $ogImageStr, $redirectTarget, $limitTitle === null ? '' : (string)$limitTitle);
        if (isset($DB)) $DB->close();
        exit();
    }
}

// Send the redirect header first, then flush the response so the client gets
// the 302 immediately. Click analytics and webhooks run afterwards in the
// fastcgi background, so they never block the redirect hot path.
header('Cache-Control: no-store, private, max-age=0');
header('Pragma: no-cache');
header('Expires: 0');
// 短链跳转不向目标站点泄露来源页 Referer
header('Referrer-Policy: no-referrer');
// 短码是 302 跳板而非落地页，不应被搜索引擎索引（sitemap 也已移除短码）
header('X-Robots-Tag: noindex, nofollow');
header('Location: ' . $redirectTarget, true, 302);

if (function_exists('fastcgi_finish_request')) {
    fastcgi_finish_request();
}

// A6：点击计数收敛为单一来源。
// 原先热路径同时直写 wjoy_log.clicks 与（通过 record_click_analytics）写
// short_urls.clicks，再叠加 Go ClickQueue，同一访问可能被计多次、
// 且 clicks 与 click_logs 行数无法对账。
// 现在只调用 record_click_analytics()：它写入权威的 click_logs 明细并递增
// short_urls.clicks；wjoy_log.clicks 由 cron reconcileClicks 从
// short_urls.clicks 单向回填，不再由跳转路径直接自增。
record_click_analytics($uid, $limitWorkspaceId === null ? 0 : (int)$limitWorkspaceId, $clickId);

// Fire link.clicked webhook (best-effort) — bots excluded like Go ClickQueue.
if (!$isBotClick) {
    dispatch_webhook_event('link.clicked', array('uid' => $uid, 'short_url' => public_short_url($uid)));
}

$DB->close();
exit();

function redirect_error($status, $message) {
    global $DB;
    // 与 Go 跳转路径共用的错误页请求编号：nginx 通过 fastcgi_param 注入
    // $request_id；旧版反代未传时留空不显示。格式白名单避免反射注入。
    $req_id = '';
    if (isset($_SERVER['HTTP_X_REQUEST_ID'])) {
        $candidate = trim((string)$_SERVER['HTTP_X_REQUEST_ID']);
        if (preg_match('/^[A-Za-z0-9_-]{8,64}$/', $candidate)) $req_id = $candidate;
    }
    if (!headers_sent()) {
        http_response_code($status);
        // 与 Go 侧 renderErrorPage 使用同一套 CSS 变量 + prefers-color-scheme，
        // 保证两条跳转路径的品牌化错误页观感一致（含暗色适配）。
        header('Content-Type: text/html; charset=utf-8');
        header('Cache-Control: no-store');
        header('Referrer-Policy: no-referrer');
        header('X-Robots-Tag: noindex, nofollow');
    }

    // 按语义映射到访客可读的文案；「目标无效」面向站长，与「已过期」区分开。
    $map = array(
        403 => array('⏳', '这个短链尚未生效', '短链尚未到生效时间，请稍后再访问。'),
        410 => array('⏳', '这个短链已过期', '链接的有效期已结束。请联系分享者重新生成一条。'),
        404 => array('🔍', '短链不存在', '这个短码没有对应的链接，可能输入有误或已被删除。'),
        500 => array('🛠️', '服务暂时不可用', '服务器出了点问题，请稍后重试。'),
        503 => array('🛠️', '服务暂时不可用', '我们这边出了点问题，链接暂时没能打开。请稍后再试。'),
    );
    $page = isset($map[$status]) ? $map[$status] : array('⚠️', '链接暂时无法访问', '该链接当前不可访问。');
    if ($message === '短链已禁用') {
        $page = array('🚫', '这个短链已被停用', '分享者或平台已停用该链接。如有疑问请联系分享者。');
    } elseif ($message === '短链目标无效') {
        $page = array('⚠️', '这个短链暂时无法访问', '目标地址未通过安全检查（可能指向内网或非法站点）。如果这是你自己的链接，请重新创建。');
    } elseif ($message === '短链访问次数已达上限') {
        $page = array('🚫', '这个短链已达到访问次数上限', '该短链已达到分享者设置的访问次数上限。');
    } elseif ($message === '短链尚未生效') {
        $page = array('⏳', '这个短链尚未生效', '短链尚未到生效时间，请稍后再访问。');
    }
    $title = htmlspecialchars($page[1], ENT_QUOTES, 'UTF-8');
    $desc = htmlspecialchars($page[2], ENT_QUOTES, 'UTF-8');
    // 样式统一来自 assets/brand.css（与 Go 侧 renderErrorPage 同一份文本，
    // 且该文本的 sha256 是 nginx CSP style-src 的唯一内联白名单）。
    echo '<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">'
        . '<meta name="viewport" content="width=device-width,initial-scale=1">'
        . '<title>' . $title . ' - 短网址</title>'
        . '<meta name="robots" content="noindex">'
        . '<meta name="referrer" content="no-referrer">'
        . '<style>' . brand_page_css() . '</style></head>'
        . '<body class="brand-page"><div class="card">'
        . '<p class="icon">' . $page[0] . '</p>'
        . '<h1>' . $title . '</h1>'
        . '<p>' . $desc . '</p>'
        . '<div class="actions"><a class="btn" href="./">返回首页</a>'
        . '<a class="btn ghost" href="./#single">重新生成短链</a></div>'
        . ($req_id !== '' ? '<p class="trace">请求编号：' . htmlspecialchars($req_id, ENT_QUOTES, 'UTF-8') . '</p>' : '')
        . '<p class="slogan">短网址 · 一次生成，随处链接</p>'
        . '</div></body></html>';
    if (isset($DB)) $DB->close();
    exit();
}


/**
 * 将当前跳转请求代理给 Go 后端 /r/:code 并回放响应（v1.20 跳转层收敛）。
 * 返回 true 表示已完整回放响应（调用方应 exit）；返回 false 表示代理不可用，
 * 调用方回落到本地 PHP 求值逻辑。查询串保留原样并剔除路由参数 uid，与本地
 * PHP 查询透传语义一致；POST 表单（密码解锁）原样转发。
 *
 * 实现使用 PHP 内核的 http 流封装（file_get_contents + stream context），不依赖
 * curl 扩展 —— 生产 web 镜像只编译了 mysqli/opcache，避免为跳转代理额外引入
 * libcurl 与扩展编译依赖；ignore_errors=true 让 3xx/4xx/5xx 响应同样回放。
 */
function do_delegate_redirect_to_go($uid, $baseUrl) {
    $qs = isset($_SERVER['QUERY_STRING']) ? (string) $_SERVER['QUERY_STRING'] : '';
    $kept = array();
    if ($qs !== '') {
        foreach (explode('&', $qs) as $pair) {
            if ($pair === '') continue;
            $pos = strpos($pair, '=');
            $rawKey = $pos === false ? $pair : substr($pair, 0, $pos);
            if (urldecode($rawKey) === 'uid') continue;
            $kept[] = $pair;
        }
    }
    $target = rtrim($baseUrl, '/') . '/r/' . rawurlencode($uid) . (count($kept) > 0 ? '?' . implode('&', $kept) : '');
    $method = isset($_SERVER['REQUEST_METHOD']) ? strtoupper((string) $_SERVER['REQUEST_METHOD']) : 'GET';
    $headers = array('Accept: text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8', 'Connection: close');
    $forwardMap = array(
        'HTTP_ACCEPT_LANGUAGE' => 'Accept-Language',
        'HTTP_USER_AGENT' => 'User-Agent',
        'HTTP_REFERER' => 'Referer',
        'HTTP_X_REQUEST_ID' => 'X-Request-ID',
        'HTTP_COOKIE' => 'Cookie',
    );
    foreach ($forwardMap as $srv => $hdr) {
        if (!empty($_SERVER[$srv])) {
            $headers[] = $hdr . ': ' . str_replace(array("\r", "\n"), '', (string) $_SERVER[$srv]);
        }
    }
    $proto = isset($_SERVER['HTTP_X_FORWARDED_PROTO']) ? strtolower(trim((string) $_SERVER['HTTP_X_FORWARDED_PROTO'])) : '';
    if ($proto === '' && function_exists('dwz_is_https') && dwz_is_https()) $proto = 'https';
    if ($proto === 'http' || $proto === 'https') $headers[] = 'X-Forwarded-Proto: ' . $proto;
    if (function_exists('real_ip')) {
        $clientIp = real_ip();
        if ($clientIp !== '') {
            $headers[] = 'X-Forwarded-For: ' . $clientIp;
            $headers[] = 'X-Real-IP: ' . $clientIp;
        }
    }
    $http = array(
        'method' => $method,
        'header' => implode("\r\n", $headers),
        'ignore_errors' => true,
        'follow_location' => 0,
        'max_redirects' => 0,
        'protocol_version' => 1.1,
        'timeout' => 5.0,
    );
    if ($method === 'POST') {
        $http['content'] = http_build_query(isset($_POST) && is_array($_POST) ? $_POST : array());
        $http['header'] .= "\r\nContent-Type: application/x-www-form-urlencoded";
    }
    $context = stream_context_create(array('http' => $http));
    $respHeaders = array();
    $respBody = @file_get_contents($target, false, $context);
    // PHPStan 认为 http 流调用后 $http_response_header 必然存在且为数组；运行时连接失败
    // 时它可能未定义，仍需 isset 防护，因此忽略该行的两条静态告警。
    // @phpstan-ignore-next-line
    if (isset($http_response_header) && is_array($http_response_header)) {
        $respHeaders = $http_response_header;
    }
    $status = 0;
    if (count($respHeaders) > 0 && preg_match('#^HTTP/\S+\s+(\d{3})#', (string) $respHeaders[0], $m)) {
        $status = (int) $m[1];
    }
    if ($status === 0) {
        $lastErr = error_get_last();
        error_log('[dwz] do.php 跳转代理不可用，已回落本地 PHP 逻辑：' . (is_array($lastErr) ? (string) $lastErr['message'] : ''));
        return false;
    }
    if ($respBody === false) $respBody = '';
    if (!headers_sent()) {
        http_response_code($status);
        $skip = array('connection', 'keep-alive', 'transfer-encoding', 'content-length', 'server', 'date', 'x-powered-by', 'http/');
        $allow = array('location', 'set-cookie', 'content-type', 'cache-control', 'pragma', 'expires', 'referrer-policy', 'x-robots-tag', 'retry-after', 'x-request-id', 'x-content-type-options', 'etag');
        foreach ($respHeaders as $line) {
            $pos = strpos($line, ':');
            if ($pos === false) continue;
            $name = strtolower(trim(substr($line, 0, $pos)));
            if (in_array($name, $skip, true) || !in_array($name, $allow, true)) continue;
            header(substr($line, 0, $pos) . ':' . substr($line, $pos + 1), false);
        }
    }
    echo $respBody;
    return true;
}
