<?php
/*
 * Member security primitives shared by the PHP login/sensitive-action paths:
 *   - TOTP (RFC 6238: SHA-1, 30s step, 6 digits, +/-1 step skew)
 *   - at-rest secret encryption compatible with Go pkg.MemberTotpEncrypt:
 *       AES-256-GCM, key = SHA-256("dwz-member-totp:" + member_secret),
 *       stored as "v1:" + base64(nonce[12] || ciphertext || tag[16])
 *   - one-time recovery codes: SHA-256 of normalized code in a JSON array
 *   - human-readable device label from a User-Agent
 */
if (!defined('IN_CRONLITE')) exit();

/* Decode an unpadded/upper-case base32 secret into raw key bytes. */
function member_base32_decode($secret) {
    $secret = strtoupper(preg_replace('/[^A-Z2-7]/i', '', (string)$secret));
    if ($secret === '') return '';
    $alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
    $bits = '';
    $len = strlen($secret);
    for ($i = 0; $i < $len; $i++) {
        $pos = strpos($alphabet, $secret[$i]);
        if ($pos === false) return '';
        $bits .= str_pad(decbin($pos), 5, '0', STR_PAD_LEFT);
    }
    $bytes = '';
    for ($i = 0; $i + 8 <= strlen($bits); $i += 8) {
        $bytes .= chr(bindec(substr($bits, $i, 8)));
    }
    return $bytes;
}

/* Compute the 6-digit TOTP for a time slice (30s counter). */
function member_totp_code($secret, $slice) {
    $key = member_base32_decode($secret);
    if ($key === '') return '';
    $counter = pack('N2', ((int)$slice >> 32) & 0xFFFFFFFF, (int)$slice & 0xFFFFFFFF);
    $hash = hash_hmac('sha1', $counter, $key, true);
    $offset = ord($hash[19]) & 0x0F;
    $value = ((ord($hash[$offset]) & 0x7F) << 24)
           | ((ord($hash[$offset + 1]) & 0xFF) << 16)
           | ((ord($hash[$offset + 2]) & 0xFF) << 8)
           | (ord($hash[$offset + 3]) & 0xFF);
    return str_pad((string)($value % 1000000), 6, '0', STR_PAD_LEFT);
}

/* Validate a 6-digit TOTP code with a +/-1 step window. */
function member_totp_validate($code, $secret, $skew = 1, $now = null) {
    $code = preg_replace('/\s+/', '', (string)$code);
    if (!preg_match('/^\d{6}$/', $code)) return false;
    $secret = trim((string)$secret);
    if ($secret === '' || member_base32_decode($secret) === '') return false;
    $now = $now === null ? time() : (int)$now;
    $slice = (int)floor($now / 30);
    for ($i = -$skew; $i <= $skew; $i++) {
        $expected = member_totp_code($secret, $slice + $i);
        if ($expected !== '' && hash_equals($expected, $code)) return true;
    }
    return false;
}

/* Derive the AES-256 key from the shared member_secret. */
function member_totp_crypto_key($memberSecret = null) {
    if ($memberSecret === null) {
        global $member_secret;
        $memberSecret = isset($member_secret) && is_string($member_secret) ? $member_secret : '';
    }
    if (!is_string($memberSecret) || $memberSecret === '') return '';
    return hash('sha256', 'dwz-member-totp:' . $memberSecret, true);
}

/* Encrypt a base32 TOTP secret (matches Go pkg.MemberTotpEncrypt). */
function member_totp_encrypt($plain, $memberSecret = null) {
    $plain = (string)$plain;
    $key = member_totp_crypto_key($memberSecret);
    if ($plain === '' || $key === '') return '';
    if (!function_exists('openssl_encrypt')) {
        error_log('[dwz] PHP openssl 扩展不可用，无法加密两步验证密钥');
        return '';
    }
    $iv = random_bytes(12);
    $tag = '';
    $cipher = openssl_encrypt($plain, 'aes-256-gcm', $key, OPENSSL_RAW_DATA, $iv, $tag);
    if ($cipher === false || strlen((string)$tag) !== 16) return '';
    return 'v1:' . base64_encode($iv . $cipher . $tag);
}

/* Decrypt a stored TOTP secret; returns '' on any failure (fail closed). */
function member_totp_decrypt($encoded, $memberSecret = null) {
    $encoded = (string)$encoded;
    $key = member_totp_crypto_key($memberSecret);
    if ($key === '' || strpos($encoded, 'v1:') !== 0) return '';
    if (!function_exists('openssl_decrypt')) return '';
    $raw = base64_decode(substr($encoded, 3), true);
    if ($raw === false || strlen($raw) < 12 + 16) return '';
    $iv = substr($raw, 0, 12);
    $tag = substr($raw, -16);
    $cipher = substr($raw, 12, -16);
    $plain = openssl_decrypt($cipher, 'aes-256-gcm', $key, OPENSSL_RAW_DATA, $iv, $tag);
    return $plain === false ? '' : (string)$plain;
}

/* Normalize a recovery code (uppercase, strip separators). */
function member_recovery_normalize($code) {
    return preg_replace('/[^A-Z0-9]/', '', strtoupper(trim((string)$code)));
}

function member_recovery_hash($code) {
    return hash('sha256', member_recovery_normalize($code));
}

/* Find and remove a matching recovery code from the stored JSON hash array. */
function member_recovery_consume_json($stored, $code, &$matched) {
    $matched = false;
    $normalized = member_recovery_normalize($code);
    if ($normalized === '') return (string)$stored;
    $list = json_decode((string)$stored, true);
    if (!is_array($list)) return (string)$stored;
    $want = member_recovery_hash($code);
    $idx = array_search($want, $list, true);
    if ($idx === false) return (string)$stored;
    $matched = true;
    array_splice($list, (int)$idx, 1);
    return json_encode(array_values($list));
}

function member_recovery_count($stored) {
    $list = json_decode((string)$stored, true);
    return is_array($list) ? count($list) : 0;
}

/* Short device label derived from User-Agent (kept in sync with Go pkg.DeviceNameFromUA). */
function member_device_name($ua) {
    $s = strtolower((string)$ua);
    if ($s === '') return '未知设备';
    if (strpos($s, 'micromessenger') !== false) return '微信';
    if (strpos($s, 'edg/') !== false) {
        if (strpos($s, 'iphone') !== false || strpos($s, 'ipad') !== false) return 'Edge · iOS';
        return 'Edge';
    }
    if (strpos($s, 'opr/') !== false || strpos($s, 'opera') !== false) return 'Opera';
    if (strpos($s, 'firefox') !== false) return 'Firefox';
    if (strpos($s, 'chrome') !== false || strpos($s, 'crios') !== false) {
        if (strpos($s, 'iphone') !== false) return 'Chrome · iPhone';
        if (strpos($s, 'ipad') !== false) return 'Chrome · iPad';
        if (strpos($s, 'android') !== false) return 'Chrome · Android';
        return 'Chrome';
    }
    if (strpos($s, 'safari') !== false) {
        if (strpos($s, 'iphone') !== false) return 'Safari · iPhone';
        if (strpos($s, 'ipad') !== false) return 'Safari · iPad';
        return 'Safari';
    }
    if (strpos($s, 'iphone') !== false) return 'iPhone';
    if (strpos($s, 'ipad') !== false) return 'iPad';
    if (strpos($s, 'android') !== false) return 'Android';
    if (strpos($s, 'windows') !== false) return 'Windows';
    if (strpos($s, 'mac os') !== false || strpos($s, 'macintosh') !== false) return 'macOS';
    if (strpos($s, 'linux') !== false) return 'Linux';
    return '浏览器';
}
