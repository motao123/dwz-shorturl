<?php
// 条件重定向规则求值（v1.16）——与 Go 侧 backend/internal/pkg/link_rules.go
// 保持同一套语义：设备 / 语言 / 国家 / IP(网段) / 查询参数条件 AND 组合，
// 按 (priority ASC, id ASC) 顺序求值，首条命中的启用规则生效；动作为 redirect
// （单一目标）或 ab（按权重 crc32(uid|ip) 确定性分流）；全部未命中回落默认长链。
// 两条跳转路径由 tests/contracts/redirect_rules_cases.json 共享用例互相钉死，
// 任何一边改动语义都会让 Go 单测或 PHP 单测失败。
//
// 本文件只做纯求值，不写库；规则读取由 link_rules_load_for_uid() 完成。

require_once __DIR__ . '/geoip_region.php';

/**
 * User-Agent → desktop / mobile / tablet。判定顺序与 Go DetectDevice 完全一致：
 * 先平板特征（ipad/tablet/...），再 Android 无 Mobile → 平板，再移动特征，最后桌面。
 */
function link_rule_detect_device($ua) {
    $lower = strtolower(trim((string)$ua));
    if ($lower === '') return 'desktop';
    foreach (array('ipad', 'tablet', 'playbook', 'kindle', 'silk/', 'nexus 7', 'nexus 9', 'nexus 10') as $tok) {
        if (strpos($lower, $tok) !== false) return 'tablet';
    }
    if (strpos($lower, 'android') !== false && strpos($lower, 'mobile') === false) return 'tablet';
    foreach (array('mobi', 'iphone', 'ipod', 'android', 'windows phone', 'blackberry', 'opera mini', 'iemobile', 'webos') as $tok) {
        if (strpos($lower, $tok) !== false) return 'mobile';
    }
    return 'desktop';
}

/**
 * 解析 Accept-Language 为可接受的规范化标签列表（小写、下划线转连字符；
 * 显式 q=0 或非法 q 的条目视为不可接受而跳过）。
 */
function link_rule_accept_languages($header) {
    $header = trim((string)$header);
    if ($header === '') return array();
    $accepted = array();
    foreach (explode(',', $header) as $part) {
        $fields = explode(';', $part);
        $tag = strtolower(trim($fields[0]));
        if ($tag === '') continue;
        $skip = false;
        $n = count($fields);
        for ($i = 1; $i < $n; $i++) {
            $f = strtolower(trim($fields[$i]));
            if (strpos($f, 'q=') === 0) {
                $raw = trim(substr($f, 2));
                if (!is_numeric($raw) || (float)$raw <= 0) {
                    $skip = true;
                    break;
                }
            }
        }
        if ($skip) continue;
        $accepted[] = str_replace('_', '-', $tag);
    }
    return $accepted;
}

/**
 * 语言条件：列表任一语言前缀命中 Accept-Language 任一可接受标签即通过。
 * 前缀匹配要求连字符边界："zh" 命中 "zh-CN"，不命中 "zhx"。
 */
function link_rule_match_language($header, $languages) {
    if (!is_array($languages) || count($languages) === 0) return true;
    $accepted = link_rule_accept_languages($header);
    if (count($accepted) === 0) return false;
    foreach ($languages as $want) {
        $w = str_replace('_', '-', strtolower(trim((string)$want)));
        if ($w === '') continue;
        foreach ($accepted as $tag) {
            if ($tag === $w || strpos($tag, $w . '-') === 0) return true;
        }
    }
    return false;
}

/**
 * IP 条件：精确地址或 CIDR 网段（IPv4 / IPv6）；IPv4-mapped IPv6 按 IPv4 匹配。
 */
function link_rule_ip_match($ip, $entries) {
    $ip = trim((string)$ip);
    if ($ip === '' || !is_array($entries)) return false;
    $v4mapped = str_repeat(chr(0), 10) . chr(255) . chr(255);
    $normalize = function ($bin) use ($v4mapped) {
        if ($bin === false) return false;
        if (strlen($bin) === 16 && substr($bin, 0, 12) === $v4mapped) return substr($bin, 12);
        return $bin;
    };
    $ipBin = $normalize(@inet_pton($ip));
    if ($ipBin === false) return false;
    $ipLen = strlen($ipBin);
    foreach ($entries as $entry) {
        $entry = trim((string)$entry);
        if ($entry === '') continue;
        if (strpos($entry, '/') !== false) {
            $parts = explode('/', $entry, 2);
            $netBin = $normalize(@inet_pton(trim($parts[0])));
            $bits = trim($parts[1]);
            if ($netBin === false || strlen($netBin) !== $ipLen || !preg_match('/^\d{1,3}$/', $bits)) continue;
            $bits = (int)$bits;
            $maxBits = $ipLen * 8;
            if ($bits < 0 || $bits > $maxBits) continue;
            $bytes = intdiv($bits, 8);
            if ($bytes > 0 && substr($ipBin, 0, $bytes) !== substr($netBin, 0, $bytes)) continue;
            $rem = $bits % 8;
            if ($rem === 0) return true;
            $mask = (0xff << (8 - $rem)) & 0xff;
            if ((ord($ipBin[$bytes]) & $mask) === (ord($netBin[$bytes]) & $mask)) return true;
        } else {
            $entryBin = $normalize(@inet_pton($entry));
            if ($entryBin === false) continue;
            if ($entryBin === $ipBin) return true;
        }
    }
    return false;
}

/**
 * 读取查询参数的全部值（不存在返回 null；标量归一为单元素数组）。
 */
function link_rule_query_values($query, $key) {
    if (!is_array($query) || !array_key_exists($key, $query)) return null;
    $vals = $query[$key];
    if (!is_array($vals)) $vals = array($vals);
    $out = array();
    foreach ($vals as $v) $out[] = is_scalar($v) ? (string)$v : '';
    return $out;
}

/**
 * 查询参数条件（AND）。操作符：eq / ne / contains / present / absent，
 * 语义与 Go MatchQuery 一致（集合见文件头注释）：
 *   eq       参数存在且任一值等于预期值
 *   ne       参数存在且没有任何值等于预期值
 *   contains 参数存在且任一值包含子串
 *   present  参数存在（值可为空）
 *   absent   参数不存在
 */
function link_rule_match_query($query, $conds) {
    if (!is_array($conds)) return true;
    foreach ($conds as $cond) {
        if (!is_array($cond)) return false;
        $key = isset($cond['key']) ? (string)$cond['key'] : '';
        $op = isset($cond['op']) ? strtolower(trim((string)$cond['op'])) : '';
        $value = isset($cond['value']) ? (string)$cond['value'] : '';
        $vals = link_rule_query_values($query, $key);
        if ($vals === null) {
            if ($op === 'absent') continue;
            return false;
        }
        switch ($op) {
            case 'present':
                break;
            case 'absent':
                return false;
            case 'eq':
                if (!in_array($value, $vals, true)) return false;
                break;
            case 'ne':
                if (in_array($value, $vals, true)) return false;
                break;
            case 'contains':
                $ok = false;
                foreach ($vals as $v) {
                    if (strpos($v, $value) !== false) { $ok = true; break; }
                }
                if (!$ok) return false;
                break;
            default:
                return false;
        }
    }
    return true;
}

/**
 * 单条规则的条件是否全部满足（条件间 AND；空条件恒真，用作兜底规则）。
 * $device / $country 为已归一化值（country 为大写或空串）。
 */
function link_rule_conditions_match($conditions, $ctx, $device, $country) {
    if (!is_array($conditions)) $conditions = array();

    $devices = isset($conditions['devices']) && is_array($conditions['devices']) ? $conditions['devices'] : array();
    if (count($devices) > 0) {
        $ok = false;
        foreach ($devices as $d) {
            if (strtolower(trim((string)$d)) === $device) { $ok = true; break; }
        }
        if (!$ok) return false;
    }

    $languages = isset($conditions['languages']) && is_array($conditions['languages']) ? $conditions['languages'] : array();
    if (count($languages) > 0) {
        $header = isset($ctx['accept_language']) ? (string)$ctx['accept_language'] : '';
        if (!link_rule_match_language($header, $languages)) return false;
    }

    $countries = isset($conditions['countries']) && is_array($conditions['countries']) ? $conditions['countries'] : array();
    if (count($countries) > 0) {
        if ($country === '') return false;
        $ok = false;
        foreach ($countries as $cc) {
            if (strtoupper(trim((string)$cc)) === $country) { $ok = true; break; }
        }
        if (!$ok) return false;
    }

    $ips = isset($conditions['ips']) && is_array($conditions['ips']) ? $conditions['ips'] : array();
    if (count($ips) > 0) {
        if (!link_rule_ip_match(isset($ctx['ip']) ? (string)$ctx['ip'] : '', $ips)) return false;
    }

    $queryConds = isset($conditions['query']) && is_array($conditions['query']) ? $conditions['query'] : array();
    if (count($queryConds) > 0) {
        $query = isset($ctx['query']) && is_array($ctx['query']) ? $ctx['query'] : array();
        if (!link_rule_match_query($query, $queryConds)) return false;
    }
    return true;
}

/**
 * A/B 权重分流：桶 = crc32(uid + "|" + ip) mod 权重和，按目标顺序累加命中。
 * 同一访客同一短链结果稳定（无状态、跨实例一致），与 Go PickABTarget 完全相同。
 * 权重 <=0 或地址为空的目标被跳过。
 */
function link_rule_pick_ab($uid, $ip, $targets) {
    if (!is_array($targets)) return '';
    $total = 0;
    foreach ($targets as $t) {
        if (!is_array($t)) continue;
        $u = isset($t['url']) ? trim((string)$t['url']) : '';
        $w = isset($t['weight']) ? (int)$t['weight'] : 0;
        if ($u === '' || $w <= 0) continue;
        $total += $w;
    }
    if ($total <= 0) return '';
    $crc = (int) sprintf('%u', crc32((string)$uid . '|' . (string)$ip));
    $bucket = $crc % $total;
    $acc = 0;
    foreach ($targets as $t) {
        if (!is_array($t)) continue;
        $u = isset($t['url']) ? trim((string)$t['url']) : '';
        $w = isset($t['weight']) ? (int)$t['weight'] : 0;
        if ($u === '' || $w <= 0) continue;
        $acc += $w;
        if ($bucket < $acc) return $u;
    }
    return '';
}

/**
 * 求值规则列表。$rules 为规则数组（conditions / targets 可为数组或 JSON 字符串，
 * 与数据库行解码后的结构兼容；enabled 缺省视为启用）。返回
 * array('target' => 命中的目标地址或 ''， 'rule_id' => 规则 ID 或 0)。
 */
function link_rule_evaluate($rules, $ctx) {
    $ordered = array();
    if (is_array($rules)) {
        foreach ($rules as $r) {
            if (!is_array($r)) continue;
            if (isset($r['conditions']) && is_string($r['conditions'])) {
                $decoded = json_decode($r['conditions'], true);
                $r['conditions'] = is_array($decoded) ? $decoded : array();
            }
            if (isset($r['targets']) && is_string($r['targets'])) {
                $decoded = json_decode($r['targets'], true);
                $r['targets'] = is_array($decoded) ? $decoded : array();
            }
            $ordered[] = $r;
        }
    }
    usort($ordered, function ($a, $b) {
        $pa = isset($a['priority']) ? (int)$a['priority'] : 100;
        $pb = isset($b['priority']) ? (int)$b['priority'] : 100;
        if ($pa !== $pb) return $pa < $pb ? -1 : 1;
        $ia = isset($a['id']) ? (int)$a['id'] : 0;
        $ib = isset($b['id']) ? (int)$b['id'] : 0;
        return $ia < $ib ? -1 : ($ia > $ib ? 1 : 0);
    });
    $ctx = is_array($ctx) ? $ctx : array();
    $device = link_rule_detect_device(isset($ctx['ua']) ? $ctx['ua'] : '');
    $country = strtoupper(trim(isset($ctx['country']) ? (string)$ctx['country'] : ''));
    foreach ($ordered as $rule) {
        if (isset($rule['enabled']) && !$rule['enabled']) continue;
        $conds = isset($rule['conditions']) && is_array($rule['conditions']) ? $rule['conditions'] : array();
        if (!link_rule_conditions_match($conds, $ctx, $device, $country)) continue;
        $action = isset($rule['action']) ? strtolower(trim((string)$rule['action'])) : '';
        $rid = isset($rule['id']) ? (int)$rule['id'] : 0;
        if ($action === 'redirect') {
            $url = isset($rule['target_url']) ? trim((string)$rule['target_url']) : '';
            if ($url === '') continue;
            return array('target' => $url, 'rule_id' => $rid);
        }
        if ($action === 'ab') {
            $url = link_rule_pick_ab(
                isset($ctx['uid']) ? (string)$ctx['uid'] : '',
                isset($ctx['ip']) ? (string)$ctx['ip'] : '',
                isset($rule['targets']) && is_array($rule['targets']) ? $rule['targets'] : array()
            );
            if ($url !== '') return array('target' => $url, 'rule_id' => $rid);
        }
    }
    return array('target' => '', 'rule_id' => 0);
}

/**
 * link_rules 表是否存在（每请求缓存一次）：滚动升级窗口里迁移尚未执行时
 * 回落到默认跳转，不让跳转热路径报错。
 */
function link_rules_table_exists($adminDb) {
    static $exists = null;
    if ($exists !== null) return $exists;
    if (!$adminDb || empty($adminDb->link)) return $exists = false;
    $res = @$adminDb->query("SHOW TABLES LIKE 'link_rules'");
    if (!$res) return $exists = false;
    $found = $res->num_rows > 0;
    $res->free();
    return $exists = $found;
}

/**
 * 读取一条短链已启用的规则行并解码为求值数组（按 priority, id 升序）。
 * 条件/分流目标 JSON 损坏的行会被跳过，不影响其余规则。
 */
function link_rules_load_for_uid($adminDb, $shortUrlId) {
    if (!$adminDb || empty($adminDb->link) || !$shortUrlId || !link_rules_table_exists($adminDb)) return array();
    $stmt = $adminDb->prepare('SELECT id, name, priority, conditions, action, target_url, targets FROM link_rules WHERE short_url_id = ? AND enabled = 1 ORDER BY priority ASC, id ASC');
    if (!$stmt) return array();
    $sid = (int)$shortUrlId;
    mysqli_stmt_bind_param($stmt, 'i', $sid);
    $rows = array();
    if (mysqli_stmt_execute($stmt)) {
        mysqli_stmt_bind_result($stmt, $rId, $rName, $rPriority, $rConditions, $rAction, $rTargetUrl, $rTargets);
        while (mysqli_stmt_fetch($stmt)) {
            $conds = json_decode((string)$rConditions, true);
            if (!is_array($conds)) $conds = array();
            $targets = json_decode((string)$rTargets, true);
            if (!is_array($targets)) $targets = array();
            $rows[] = array(
                'id' => (int)$rId,
                'name' => (string)$rName,
                'priority' => (int)$rPriority,
                'enabled' => true,
                'conditions' => $conds,
                'action' => (string)$rAction,
                'target_url' => (string)$rTargetUrl,
                'targets' => $targets,
            );
        }
    }
    mysqli_stmt_close($stmt);
    return $rows;
}

/**
 * do.php 跳转路径的规则求值入口：根据当前请求（UA、Accept-Language、真实 IP、
 * GeoIP 国家、查询串）与短链 ID 返回覆盖目标；未命中返回空串。
 * 注意：do.php 通过 ?uid=<短码> 路由，路由参数 uid 不属于访客查询串，须排除，
 * 否则 query 条件会把每条请求都看成带了 uid 参数。
 */
function link_rule_target_for_request($adminDb, $shortUrlId, $uid) {
    $rules = link_rules_load_for_uid($adminDb, $shortUrlId);
    if (count($rules) === 0) return '';
    $ip = function_exists('real_ip')
        ? real_ip()
        : (isset($_SERVER['REMOTE_ADDR']) ? (string)$_SERVER['REMOTE_ADDR'] : '');
    $query = (isset($_GET) && is_array($_GET)) ? $_GET : array();
    unset($query['uid']);
    $ctx = array(
        'uid' => (string)$uid,
        'ua' => isset($_SERVER['HTTP_USER_AGENT']) ? (string)$_SERVER['HTTP_USER_AGENT'] : '',
        'accept_language' => isset($_SERVER['HTTP_ACCEPT_LANGUAGE']) ? (string)$_SERVER['HTTP_ACCEPT_LANGUAGE'] : '',
        'ip' => $ip,
        'country' => function_exists('geoip_country_code') ? geoip_country_code($ip) : '',
        'query' => $query,
    );
    $result = link_rule_evaluate($rules, $ctx);
    return isset($result['target']) ? (string)$result['target'] : '';
}
