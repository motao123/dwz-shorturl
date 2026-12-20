<?php
// GeoIP 国家解析（ip2region v1 数据库）与「中文国名 → ISO 3166-1 alpha-2」映射。
//
// 与 Go 侧 backend/internal/pkg/geoip.go 保持同一份映射与读取逻辑，供 PHP 跳转
// 路径（do.php）的条件重定向 country 条件使用。数据库路径由 config.php 的
// $geoip_db_path 配置（Docker 一键部署由 init.php 写入 /app/data/ip2region.db，
// 并把 geoip_data 卷只读挂载到 web 容器）；留空、文件缺失或非 IPv4 地址时返回
// 空串（country 条件不命中，不影响默认跳转）。纯 PHP 实现，不依赖额外扩展。

/**
 * ip2region 中文国名 → ISO 3166-1 alpha-2（与 backend/internal/pkg/geoip.go 的
 * countryNameToCode 同步维护；贪多不误少，未知返回空串）。
 */
function geoip_country_name_to_code($country) {
    static $map = array(
        '中国' => 'CN', '内网IP' => 'CN', '中国香港' => 'HK', '中国澳门' => 'MO', '中国台湾' => 'TW',
        '美国' => 'US', '日本' => 'JP', '韩国' => 'KR', '朝鲜' => 'KP', '新加坡' => 'SG',
        '英国' => 'GB', '德国' => 'DE', '法国' => 'FR', '意大利' => 'IT', '西班牙' => 'ES',
        '俄罗斯' => 'RU', '乌克兰' => 'UA', '荷兰' => 'NL', '比利时' => 'BE', '瑞士' => 'CH',
        '瑞典' => 'SE', '挪威' => 'NO', '芬兰' => 'FI', '丹麦' => 'DK', '波兰' => 'PL',
        '奥地利' => 'AT', '葡萄牙' => 'PT', '希腊' => 'GR', '爱尔兰' => 'IE', '捷克' => 'CZ',
        '澳大利亚' => 'AU', '新西兰' => 'NZ', '加拿大' => 'CA', '墨西哥' => 'MX',
        '印度' => 'IN', '印度尼西亚' => 'ID', '马来西亚' => 'MY', '泰国' => 'TH', '越南' => 'VN',
        '菲律宾' => 'PH', '巴基斯坦' => 'PK', '孟加拉国' => 'BD', '斯里兰卡' => 'LK',
        '尼泊尔' => 'NP', '缅甸' => 'MM', '柬埔寨' => 'KH', '老挝' => 'LA',
        '巴西' => 'BR', '阿根廷' => 'AR', '智利' => 'CL', '秘鲁' => 'PE', '哥伦比亚' => 'CO',
        '埃及' => 'EG', '南非' => 'ZA', '尼日利亚' => 'NG', '肯尼亚' => 'KE',
        '直布罗陀' => 'GI', '冰岛' => 'IS', '匈牙利' => 'HU', '罗马尼亚' => 'RO', '保加利亚' => 'BG',
        '克罗地亚' => 'HR', '塞尔维亚' => 'RS', '斯洛伐克' => 'SK', '斯洛文尼亚' => 'SI',
        '立陶宛' => 'LT', '拉脱维亚' => 'LV', '爱沙尼亚' => 'EE', '卢森堡' => 'LU',
        '摩纳哥' => 'MC', '马耳他' => 'MT', '塞浦路斯' => 'CY', '巴拿马' => 'PA',
        '哥斯达黎加' => 'CR', '乌拉圭' => 'UY', '厄瓜多尔' => 'EC', '委内瑞拉' => 'VE',
        '古巴' => 'CU', '牙买加' => 'JM', '多米尼加' => 'DO', '波多黎各' => 'PR',
        '摩洛哥' => 'MA', '阿尔及利亚' => 'DZ', '突尼斯' => 'TN', '利比亚' => 'LY',
        '埃塞俄比亚' => 'ET', '坦桑尼亚' => 'TZ', '乌干达' => 'UG', '加纳' => 'GH',
        '科特迪瓦' => 'CI', '喀麦隆' => 'CM', '安哥拉' => 'AO', '莫桑比克' => 'MZ',
        '赞比亚' => 'ZM', '津巴布韦' => 'ZW', '博茨瓦纳' => 'BW', '纳米比亚' => 'NA',
        '斐济' => 'FJ', '巴布亚新几内亚' => 'PG', '约旦' => 'JO', '伊拉克' => 'IQ',
        '科威特' => 'KW', '卡塔尔' => 'QA', '巴林' => 'BH', '阿曼' => 'OM', '黎巴嫩' => 'LB',
        '阿富汗' => 'AF', '格鲁吉亚' => 'GE', '亚美尼亚' => 'AM', '阿塞拜疆' => 'AZ',
        '白俄罗斯' => 'BY', '摩尔多瓦' => 'MD', '波黑' => 'BA', '北马其顿' => 'MK',
    );
    $country = trim((string)$country);
    if ($country === '' || $country === '0') return '';
    if (isset($map[$country])) return $map[$country];
    // 兜底：ip2region 对部分境外 IP 直接用英文国名；两位代码原样返回大写。
    $upper = strtoupper($country);
    return strlen($upper) === 2 ? $upper : '';
}

/**
 * 解析 ip2region 原始结果串（"国家|省份|城市|ISP"）中的国家代码。
 */
function geoip_country_code_from_region($region) {
    $region = trim((string)$region);
    if ($region === '') return '';
    $parts = explode('|', $region);
    return geoip_country_name_to_code($parts[0]);
}

/**
 * 查询访客 IP 的国家码（ISO alpha-2）；未配置数据库 / 非 IPv4 / 查不到返回空串。
 * 文件句柄按数据库路径进程内缓存（PHP 每请求重置静态变量），仅 ~20 次 seek。
 */
function geoip_country_code($ip) {
    global $geoip_db_path;
    $ip = trim((string)$ip);
    if ($ip === '' || empty($geoip_db_path) || !is_string($geoip_db_path)) return '';
    if (!filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4)) return '';
    $path = $geoip_db_path;
    static $handles = array();
    if (!array_key_exists($path, $handles)) {
        $fh = @fopen($path, 'rb');
        if (!$fh) {
            $handles[$path] = false;
            return '';
        }
        $header = fread($fh, 8);
        if ($header === false || strlen($header) < 8) {
            fclose($fh);
            $handles[$path] = false;
            return '';
        }
        $h = unpack('Vfirst/Vlast', $header);
        if ($h['first'] <= 0 || $h['last'] <= $h['first']) {
            fclose($fh);
            $handles[$path] = false;
            return '';
        }
        $handles[$path] = array(
            'fh' => $fh,
            'first' => $h['first'],
            'blocks' => intdiv($h['last'] - $h['first'], 12) + 1,
        );
    }
    $db = $handles[$path];
    if ($db === false) return '';
    $ipBin = @inet_pton($ip);
    if ($ipBin === false || strlen($ipBin) !== 4) return '';
    $unpacked = unpack('Nip', $ipBin);
    if (!is_array($unpacked) || !isset($unpacked['ip'])) return '';
    $ipLong = (int)$unpacked['ip'];
    $lo = 0;
    $hi = $db['blocks'] - 1;
    $region = null;
    while ($lo <= $hi) {
        $mid = intdiv($lo + $hi, 2);
        if (fseek($db['fh'], $db['first'] + $mid * 12) !== 0) break;
        $buf = fread($db['fh'], 12);
        if ($buf === false || strlen($buf) < 12) break;
        $b = unpack('Vstart/Vend/Vpacked', $buf);
        if ($ipLong < $b['start']) {
            $hi = $mid - 1;
        } elseif ($ipLong > $b['end']) {
            $lo = $mid + 1;
        } else {
            $len = ($b['packed'] >> 24) & 0xff;
            $pos = $b['packed'] & 0xffffff;
            if ($len >= 4) {
                if (fseek($db['fh'], $pos + 4) === 0) {
                    $raw = fread($db['fh'], $len - 4);
                    $region = ($raw === false) ? '' : $raw;
                }
            }
            break;
        }
    }
    if ($region === null || $region === '') return '';
    return geoip_country_code_from_region($region);
}
