<?php
/*
 * Public-facing member authentication (login / register / logout).
 * Uses native PHP sessions with hardened cookie flags.
 * Requires the DB wrapper ($DB) to be available (include after api.inc.php).
 */
if (!defined('IN_CRONLITE')) exit();
require_once __DIR__ . '/member_security.php';

if (session_status() === PHP_SESSION_NONE) {
    // 站点强制 HTTPS；反向代理场景下以 X-Forwarded-Proto 判断，确保 cookie 带 Secure 标志。
    // 判定统一走 dwz_is_https()（#35），会员 token 与解锁 cookie 共用同一套逻辑，
    // 避免三处各写一份、只硬化了其中一处。
    session_set_cookie_params([
        'httponly' => true,
        'samesite' => 'Lax',
        'secure'   => dwz_is_https(),
        'path'     => '/',
    ]);
    session_name('dwz_member');
    session_start();
}

/* Current session member id, or 0 when not logged in. */
function member_id() {
    return isset($_SESSION['member_id']) ? (int)$_SESSION['member_id'] : 0;
}

/* Issue or clear the HttpOnly member JWT cookie shared with the Go member API.
   The token is never returned in JSON or exposed to JS storage; browsers send
   this cookie automatically on /member/api/* requests. Path=/, SameSite=Lax
   blocks cross-site POSTs, and Secure follows dwz_is_https() so a TLS
   terminating proxy does not silently drop it (#35). */
function member_set_token_cookie($token) {
    if (headers_sent()) return;
    $name = 'dwz_member_token';
    $base = array('path' => '/', 'domain' => '', 'secure' => dwz_is_https(), 'httponly' => true, 'samesite' => 'Lax');
    if ($token === '' || $token === null) {
        setcookie($name, '', $base + array('expires' => time() - 3600));
        unset($_COOKIE[$name]);
        return;
    }
    setcookie($name, (string)$token, $base + array('expires' => 0));
}

/* Drop only the member identity keys, keeping the session container (and its
   CSRF token) alive so the next request can still bootstrap cleanly. */
function member_clear_session_state() {
    unset($_SESSION['member_id'], $_SESSION['member_jti'], $_SESSION['member_token_version']);
}

/* Return the logged-in member row, or null. Verifies the per-device session
   row and token_version watermark so admin force-logout / single-device revoke
   takes effect in the PHP frontend as well as in the Go member API. */
function member_current($DB) {
    $id = member_id();
    if ($id <= 0 || !$DB || empty($DB->link)) return null;
    $stmt = $DB->prepare('SELECT id, username, email, status, email_verified, token_version, totp_enabled, created_at FROM members WHERE id=? AND status=1 LIMIT 1');
    if (!$stmt) return null;
    mysqli_stmt_bind_param($stmt, 'i', $id);
    if (!mysqli_stmt_execute($stmt)) { mysqli_stmt_close($stmt); return null; }
    $row = mysqli_fetch_assoc($stmt->get_result());
    mysqli_stmt_close($stmt);
    if (!$row) { member_clear_session_state(); return null; }
    if (isset($_SESSION['member_token_version']) && (int)$_SESSION['member_token_version'] !== (int)$row['token_version']) {
        member_clear_session_state();
        return null;
    }
    if (!empty($_SESSION['member_jti'])) {
        $sid = (string)$_SESSION['member_jti'];
        $stmt2 = $DB->prepare('SELECT revoked_at FROM member_sessions WHERE session_id=? AND member_id=? LIMIT 1');
        if (!$stmt2) {
            error_log('[dwz] member_sessions lookup failed: ' . mysqli_error($DB->link));
            member_clear_session_state();
            return null;
        }
        mysqli_stmt_bind_param($stmt2, 'si', $sid, $id);
        $active = false;
        if (mysqli_stmt_execute($stmt2)) {
            $res = mysqli_stmt_get_result($stmt2);
            $srow = $res ? mysqli_fetch_assoc($res) : null;
            $active = $srow && empty($srow['revoked_at']);
        }
        mysqli_stmt_close($stmt2);
        if (!$active) {
            member_clear_session_state();
            return null;
        }
    }
    return $row;
}

/* Persist one login device row. session_id is the JWT jti; last_active_at is
   refreshed by the Go member API on real requests. */
function member_record_session($DB, $memberId, $jti, $ip, $ua) {
    if (!$DB || empty($DB->link) || $jti === '') return;
    $memberId = (int)$memberId;
    $ip = substr((string)$ip, 0, 45);
    $ua = substr((string)$ua, 0, 255);
    $device = substr(member_device_name($ua), 0, 64);
    $stmt = $DB->prepare('INSERT INTO member_sessions (member_id, session_id, ip, user_agent, device, created_at, last_active_at) VALUES (?,?,?,?,?,NOW(),NOW()) ON DUPLICATE KEY UPDATE last_active_at=NOW()');
    if (!$stmt) {
        error_log('[dwz] member_sessions insert prepare failed: ' . mysqli_error($DB->link));
        return;
    }
    mysqli_stmt_bind_param($stmt, 'issss', $memberId, $jti, $ip, $ua, $device);
    if (!mysqli_stmt_execute($stmt)) {
        error_log('[dwz] member_sessions insert failed: ' . mysqli_stmt_error($stmt));
    }
    mysqli_stmt_close($stmt);
}

/* Make sure the current PHP session owns a member_sessions row and remembers
   the token_version watermark. Returns the session id (jti). Called when a
   login happened before this feature existed or from the default GET path. */
function member_sync_session($DB, $member) {
    $id = (int)$member['id'];
    $ver = (int)($member['token_version'] ?? 0);
    if (empty($_SESSION['member_jti'])) {
        $jti = bin2hex(random_bytes(16));
        $_SESSION['member_jti'] = $jti;
        member_record_session($DB, $id, $jti, real_ip(), isset($_SERVER['HTTP_USER_AGENT']) ? (string)$_SERVER['HTTP_USER_AGENT'] : '');
    }
    $_SESSION['member_token_version'] = $ver;
    return (string)$_SESSION['member_jti'];
}

/* Revoke every active device session of a member (used when token_version is
   bumped so the device list does not keep showing stale active rows). */
function member_revoke_all_sessions($DB, $memberId) {
    if (!$DB || empty($DB->link)) return;
    $stmt = $DB->prepare('UPDATE member_sessions SET revoked_at=NOW() WHERE member_id=? AND revoked_at IS NULL');
    if (!$stmt) return;
    $memberId = (int)$memberId;
    mysqli_stmt_bind_param($stmt, 'i', $memberId);
    mysqli_stmt_execute($stmt);
    mysqli_stmt_close($stmt);
}

/* Verify a second factor (TOTP code or one-time recovery code) when the member
   has 2FA enabled. Returns array('ok'=>bool, ...); a missing code yields
   code=10026 + required=true, a wrong code yields 10027. */
function member_check_second_factor($DB, $memberId, $totpCode = '', $recoveryCode = '') {
    $memberId = (int)$memberId;
    $totpCode = trim((string)$totpCode);
    $recoveryCode = trim((string)$recoveryCode);
    if ($memberId <= 0) return array('ok' => false, 'msg' => '请先登录', 'code' => 10015);
    $stmt = $DB->prepare('SELECT totp_enabled, totp_secret, totp_recovery_codes FROM members WHERE id=? AND status=1 LIMIT 1');
    if (!$stmt) return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    mysqli_stmt_bind_param($stmt, 'i', $memberId);
    if (!mysqli_stmt_execute($stmt)) {
        mysqli_stmt_close($stmt);
        return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    }
    $row = mysqli_fetch_assoc($stmt->get_result());
    mysqli_stmt_close($stmt);
    if (!$row || (int)$row['totp_enabled'] !== 1) return array('ok' => true);
    if ($totpCode === '' && $recoveryCode === '') {
        return array('ok' => false, 'required' => true, 'msg' => '请输入两步验证码或恢复码', 'code' => 10026);
    }
    if ($totpCode !== '') {
        $secret = member_totp_decrypt((string)$row['totp_secret']);
        if ($secret !== '' && member_totp_validate($totpCode, $secret)) return array('ok' => true);
    }
    if ($recoveryCode !== '') {
        $stored = (string)$row['totp_recovery_codes'];
        $next = member_recovery_consume_json($stored, $recoveryCode, $matched);
        if ($matched) {
            // Conditional update: only the request that wins the swap succeeds,
            // so a recovery code cannot be spent twice concurrently.
            $upd = $DB->prepare('UPDATE members SET totp_recovery_codes=? WHERE id=? AND totp_recovery_codes <=> ?');
            if ($upd) {
                mysqli_stmt_bind_param($upd, 'sis', $next, $memberId, $stored);
                $ok = mysqli_stmt_execute($upd);
                $affected = mysqli_stmt_affected_rows($upd);
                mysqli_stmt_close($upd);
                if ($ok && $affected === 1) return array('ok' => true);
            }
        }
    }
    return array('ok' => false, 'msg' => '两步验证码不正确', 'code' => 10027);
}

/* Return the logged-in member row, or null. */
function member_require_login($DB) {
    $member = member_current($DB);
    if ($member) return $member;
    if (!headers_sent()) {
        http_response_code(401);
        header('Content-Type: application/json; charset=utf-8');
    }
    echo json_encode(array('code' => 0, 'msg' => '请先登录后再使用', 'result' => 10015), JSON_UNESCAPED_UNICODE);
    if (isset($DB)) $DB->close();
    exit();
}

/* Register a new member. Returns array('ok'=>bool,'msg'=>string,'code'=>int). */
function member_register($DB, $username, $email, $password) {
    $username = trim((string)$username);
    $email = trim((string)$email);
    if (strlen($username) < 2 || strlen($username) > 32) return array('ok' => false, 'msg' => '用户名长度需为 2-32 位', 'code' => 10016);
    if (!preg_match('/^[A-Za-z0-9_\x{4e00}-\x{9fa5}]+$/u', $username)) return array('ok' => false, 'msg' => '用户名仅支持字母、数字、下划线或中文', 'code' => 10016);
    if (!filter_var($email, FILTER_VALIDATE_EMAIL)) return array('ok' => false, 'msg' => '邮箱格式不正确', 'code' => 10016);
    if (strlen((string)$password) < 8 || strlen((string)$password) > 64) return array('ok' => false, 'msg' => '密码长度需为 8-64 位', 'code' => 10016);
    if (!preg_match('/[A-Za-z]/', $password) || !preg_match('/[0-9]/', $password)) {
        return array('ok' => false, 'msg' => '密码需同时包含字母和数字', 'code' => 10016);
    }

    // Uniqueness checks.
    $stmt = $DB->prepare('SELECT id FROM members WHERE username=? OR email=? LIMIT 1');
    if (!$stmt) return array('ok' => false, 'msg' => '系统繁忙，请稍后再试', 'code' => 10003);
    mysqli_stmt_bind_param($stmt, 'ss', $username, $email);
    mysqli_stmt_execute($stmt);
    $exists = mysqli_fetch_assoc($stmt->get_result());
    mysqli_stmt_close($stmt);
    // 统一提示，避免通过注册接口枚举已存在的用户名/邮箱
    if ($exists) return array('ok' => false, 'msg' => '注册信息已被占用，请更换后重试', 'code' => 10017);

    $hash = password_hash((string)$password, PASSWORD_DEFAULT);
    $stmt = $DB->prepare('INSERT INTO members (username, email, password_hash) VALUES (?,?,?)');
    if (!$stmt) return array('ok' => false, 'msg' => '系统繁忙，请稍后再试', 'code' => 10003);
    mysqli_stmt_bind_param($stmt, 'sss', $username, $email, $hash);
    $ok = mysqli_stmt_execute($stmt);
    $errno = mysqli_stmt_errno($stmt);
    mysqli_stmt_close($stmt);
    if (!$ok) return array('ok' => false, 'msg' => $errno === 1062 ? '注册信息已被占用，请更换后重试' : '注册失败，请稍后再试', 'code' => $errno === 1062 ? 10017 : 10003);
    return array('ok' => true, 'msg' => '注册成功', 'code' => 1);
}

/* Log a member in. Returns array('ok'=>bool,'msg'=>string,'code'=>int).
   Members with 2FA enabled must also supply a TOTP code or a one-time recovery
   code in $totpCode / $recoveryCode. */
function member_login($DB, $username, $password, $ip, $totpCode = '', $recoveryCode = '') {
    $username = trim((string)$username);
    // 账号级失败锁定：同一用户名 15 分钟内最多 8 次失败，成功后清零。
    // 复用 rate_limit 文件机制，key 为 user:<username>。
    // `!== true` 是刻意的 fail-closed：这是防撞库的安全控制，限流器故障时宁可拒绝，
    // 不能静默失去锁定能力（#18；与 Go 侧 Redis fail-open 的差异由 #38 统一决策）。
    if (rate_limit('user:' . strtolower($username), 8, 900) !== true) {
        return array('ok' => false, 'msg' => '尝试次数过多，账号已临时锁定，请 15 分钟后再试', 'code' => 10021);
    }
    $stmt = $DB->prepare('SELECT id, username, password_hash, status, token_version, totp_enabled FROM members WHERE username=? LIMIT 1');
    if (!$stmt) return array('ok' => false, 'msg' => '用户名或密码错误', 'code' => 10018);
    mysqli_stmt_bind_param($stmt, 's', $username);
    mysqli_stmt_execute($stmt);
    $row = mysqli_fetch_assoc($stmt->get_result());
    mysqli_stmt_close($stmt);
    if (!$row) {
        // 用户不存在也执行一次空验证，抹平时间差，避免用户名枚举
        $dummy = '$2y$10$invalidinvalidinvalidinvalidinvalidinvalidinval';
        password_verify((string)$password, $dummy);
        return array('ok' => false, 'msg' => '用户名或密码错误', 'code' => 10018);
    }
    if (!password_verify((string)$password, $row['password_hash'])) {
        return array('ok' => false, 'msg' => '用户名或密码错误', 'code' => 10018);
    }
    if ((int)$row['status'] !== 1) return array('ok' => false, 'msg' => '账号已被禁用', 'code' => 10019);

    // 登录成功，清零该账号的密码失败计数
    rate_limit_reset('user:' . strtolower($username));

    // 两步验证：密码正确后仍需动态码或一次性恢复码。
    if ((int)($row['totp_enabled'] ?? 0) === 1) {
        $totpCode = trim((string)$totpCode);
        $recoveryCode = trim((string)$recoveryCode);
        if ($totpCode === '' && $recoveryCode === '') {
            return array('ok' => false, 'msg' => '请输入两步验证码', 'code' => 10026, 'totp_required' => true);
        }
        if (rate_limit('member.totp:' . strtolower($username), 8, 900) !== true) {
            return array('ok' => false, 'msg' => '两步验证尝试次数过多，请 15 分钟后再试', 'code' => 10021);
        }
        $sf = member_check_second_factor($DB, (int)$row['id'], $totpCode, $recoveryCode);
        if (empty($sf['ok'])) {
            return array('ok' => false, 'msg' => $sf['msg'], 'code' => $sf['code']);
        }
        rate_limit_reset('member.totp:' . strtolower($username));
    }

    session_regenerate_id(true);
    $_SESSION['member_id'] = (int)$row['id'];
    $_SESSION['member_jti'] = bin2hex(random_bytes(16));
    $_SESSION['member_token_version'] = (int)$row['token_version'];
    member_record_session($DB, (int)$row['id'], (string)$_SESSION['member_jti'], $ip, isset($_SERVER['HTTP_USER_AGENT']) ? (string)$_SERVER['HTTP_USER_AGENT'] : '');

    $ip = strlen((string)$ip) > 45 ? substr((string)$ip, 0, 45) : (string)$ip;
    $stmt = $DB->prepare('UPDATE members SET last_login_at=NOW(), last_login_ip=? WHERE id=?');
    if ($stmt) {
        mysqli_stmt_bind_param($stmt, 'si', $ip, $row['id']);
        mysqli_stmt_execute($stmt);
        mysqli_stmt_close($stmt);
    }
    return array('ok' => true, 'msg' => '登录成功', 'code' => 1);
}

/* Log the current member out. Revokes only this device's session row so other
   signed-in devices stay active; legacy PHP sessions without a jti fall back
   to bumping token_version so no stale token survives. */
function member_logout($DB = null) {
    $id = (int)member_id();
    $jti = isset($_SESSION['member_jti']) ? (string)$_SESSION['member_jti'] : '';
    if ($id > 0 && $DB && !empty($DB->link)) {
        if ($jti !== '') {
            $stmt = $DB->prepare('UPDATE member_sessions SET revoked_at=NOW() WHERE member_id=? AND session_id=? AND revoked_at IS NULL');
            if ($stmt) {
                mysqli_stmt_bind_param($stmt, 'is', $id, $jti);
                mysqli_stmt_execute($stmt);
                mysqli_stmt_close($stmt);
            }
        } else {
            $stmt = $DB->prepare('UPDATE members SET token_version = token_version + 1 WHERE id=?');
            if ($stmt) {
                mysqli_stmt_bind_param($stmt, 'i', $id);
                mysqli_stmt_execute($stmt);
                mysqli_stmt_close($stmt);
            }
            member_revoke_all_sessions($DB, $id);
        }
    }
    $_SESSION = array();
    if (ini_get('session.use_cookies')) {
        $p = session_get_cookie_params();
        setcookie(session_name(), '', time() - 42000, $p['path'], $p['domain'], $p['secure'], $p['httponly']);
    }
    session_destroy();
    // Also drop the Go-facing member JWT cookie: otherwise a browser that just
    // logged out would still authenticate /member/api/* until JWT expiry.
    member_set_token_cookie('');
}

/* Change the logged-in member's password after verifying the current one.
   Bumps token_version like logout does, so a stolen token stops working the
   moment the owner changes the password. The caller must re-issue a token
   because every previously issued JWT is invalidated by the bump. */
function member_change_password($DB, $currentPassword, $newPassword, $totpCode = '', $recoveryCode = '') {
    $id = (int)member_id();
    if ($id <= 0) return array('ok' => false, 'msg' => '请先登录', 'code' => 10015);
    // 与注册 / 重置密码同一套强度标准（8-64 位、字母 + 数字）。此前这里只要求
    // 6 位，同一账号体系里三处口径不一：注册时被拒的弱密码，改密反而能设进去。
    $newPassword = (string)$newPassword;
    if (strlen($newPassword) < 8 || strlen($newPassword) > 64 || !preg_match('/[A-Za-z]/', $newPassword) || !preg_match('/[0-9]/', $newPassword)) {
        return array('ok' => false, 'msg' => '密码需 8-64 位且同时包含字母和数字', 'code' => 10021);
    }

    $stmt = $DB->prepare('SELECT password_hash FROM members WHERE id=? AND status=1 LIMIT 1');
    if (!$stmt) return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    mysqli_stmt_bind_param($stmt, 'i', $id);
    if (!mysqli_stmt_execute($stmt)) {
        mysqli_stmt_close($stmt);
        return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    }
    mysqli_stmt_bind_result($stmt, $hash);
    $found = mysqli_stmt_fetch($stmt);
    mysqli_stmt_close($stmt);
    if (!$found || !password_verify((string)$currentPassword, (string)$hash)) {
        return array('ok' => false, 'msg' => '当前密码不正确', 'code' => 10022);
    }

    $sf = member_check_second_factor($DB, $id, $totpCode, $recoveryCode);
    if (empty($sf['ok'])) return $sf;

    $newHash = password_hash($newPassword, PASSWORD_DEFAULT);
    $stmt = $DB->prepare('UPDATE members SET password_hash=?, token_version=token_version+1 WHERE id=?');
    if (!$stmt) return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    mysqli_stmt_bind_param($stmt, 'si', $newHash, $id);
    $ok = mysqli_stmt_execute($stmt);
    mysqli_stmt_close($stmt);
    if ($ok) member_revoke_all_sessions($DB, $id);
    return $ok
        ? array('ok' => true, 'msg' => '密码已修改，请重新登录', 'code' => 1)
        : array('ok' => false, 'msg' => '修改失败，请稍后重试', 'code' => 10010);
}

function member_password_matches($DB, $password) {
    $id = (int)member_id();
    if ($id <= 0) return false;
    $stmt = $DB->prepare('SELECT password_hash FROM members WHERE id=? AND status=1 LIMIT 1');
    if (!$stmt) return false;
    mysqli_stmt_bind_param($stmt, 'i', $id);
    if (!mysqli_stmt_execute($stmt)) { mysqli_stmt_close($stmt); return false; }
    mysqli_stmt_bind_result($stmt, $hash);
    $found = mysqli_stmt_fetch($stmt);
    mysqli_stmt_close($stmt);
    return $found && password_verify((string)$password, (string)$hash);
}

/* Change the member's email. Verification is reset (the new address is not
   proven yet); the console's existing "resend verification" flow handles it. */
function member_change_email($DB, $password, $newEmail, $totpCode = '', $recoveryCode = '') {
    $id = (int)member_id();
    if ($id <= 0) return array('ok' => false, 'msg' => '请先登录', 'code' => 10015);
    $newEmail = strtolower(trim((string)$newEmail));
    if (!filter_var($newEmail, FILTER_VALIDATE_EMAIL)) {
        return array('ok' => false, 'msg' => '邮箱格式不正确', 'code' => 10023);
    }
    if (!member_password_matches($DB, $password)) {
        return array('ok' => false, 'msg' => '密码不正确', 'code' => 10022);
    }
    $sf = member_check_second_factor($DB, $id, $totpCode, $recoveryCode);
    if (empty($sf['ok'])) return $sf;

    $stmt = $DB->prepare('SELECT id FROM members WHERE email=? AND id<>? LIMIT 1');
    if (!$stmt) return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    mysqli_stmt_bind_param($stmt, 'si', $newEmail, $id);
    mysqli_stmt_execute($stmt);
    mysqli_stmt_store_result($stmt);
    $taken = mysqli_stmt_num_rows($stmt) > 0;
    mysqli_stmt_close($stmt);
    if ($taken) return array('ok' => false, 'msg' => '该邮箱已被使用', 'code' => 10024);

    $stmt = $DB->prepare('UPDATE members SET email=?, email_verified=0, verify_token="", verify_expires_at=NULL, token_version=token_version+1 WHERE id=?');
    if (!$stmt) return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    mysqli_stmt_bind_param($stmt, 'si', $newEmail, $id);
    $ok = mysqli_stmt_execute($stmt);
    mysqli_stmt_close($stmt);
    if ($ok) member_revoke_all_sessions($DB, $id);
    return $ok
        ? array('ok' => true, 'msg' => '邮箱已修改，请重新验证', 'code' => 1)
        : array('ok' => false, 'msg' => '修改失败，请稍后重试', 'code' => 10010);
}

/* Self-service account closure. We disable the account and stop every link it
   owns instead of hard-deleting rows: the click analytics and audit trail stay
   intact, and the admin console keeps its full cascade for GDPR-style erasure. */
function member_close_account($DB, $password, $totpCode = '', $recoveryCode = '') {
    $id = (int)member_id();
    if ($id <= 0) return array('ok' => false, 'msg' => '请先登录', 'code' => 10015);
    if (!member_password_matches($DB, $password)) {
        return array('ok' => false, 'msg' => '密码不正确', 'code' => 10022);
    }
    $sf = member_check_second_factor($DB, $id, $totpCode, $recoveryCode);
    if (empty($sf['ok'])) return $sf;

    $stmt = $DB->prepare('UPDATE members SET status=0, token_version=token_version+1 WHERE id=?');
    if (!$stmt) return array('ok' => false, 'msg' => '服务暂时不可用', 'code' => 10010);
    mysqli_stmt_bind_param($stmt, 'i', $id);
    $ok = mysqli_stmt_execute($stmt);
    mysqli_stmt_close($stmt);
    if (!$ok) return array('ok' => false, 'msg' => '注销失败，请稍后重试', 'code' => 10010);
    member_revoke_all_sessions($DB, $id);

    global $ADMIN_DB;
    if ($ADMIN_DB && !empty($ADMIN_DB->link)) {
        // 先收集名下短码：停用后要立即清掉 Go 侧跳转缓存，否则此前被访问过
        // 的短链在 Redis 里最长还能继续 302 一小时（与 PHP 路径的 404 不一致）。
        $uids = array();
        $stmt = $ADMIN_DB->prepare('SELECT uid FROM short_urls WHERE member_id=? AND deleted_at IS NULL');
        if ($stmt) {
            mysqli_stmt_bind_param($stmt, 'i', $id);
            if (mysqli_stmt_execute($stmt)) {
                $res = mysqli_stmt_get_result($stmt);
                if ($res) {
                    while ($row = mysqli_fetch_assoc($res)) {
                        if (!empty($row['uid'])) $uids[] = (string)$row['uid'];
                    }
                }
            }
            mysqli_stmt_close($stmt);
        }
        $stmt = $ADMIN_DB->prepare('UPDATE short_urls SET status=0 WHERE member_id=? AND deleted_at IS NULL');
        if ($stmt) {
            mysqli_stmt_bind_param($stmt, 'i', $id);
            mysqli_stmt_execute($stmt);
            mysqli_stmt_close($stmt);
        }
        $stmt = $ADMIN_DB->prepare('UPDATE wjoy_log SET status=0 WHERE uid IN (SELECT uid FROM short_urls WHERE member_id=?)');
        if ($stmt) {
            mysqli_stmt_bind_param($stmt, 'i', $id);
            mysqli_stmt_execute($stmt);
            mysqli_stmt_close($stmt);
        }
        foreach ($uids as $uid) {
            if (function_exists('invalidate_short_url_cache')) invalidate_short_url_cache($uid);
        }
    }
    return array('ok' => true, 'msg' => '账号已注销', 'code' => 1);
}
