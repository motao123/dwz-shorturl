-- migrate: after add_analytics_trust.sql
-- add_link_rules.sql
-- 条件重定向规则（v1.16）：
--   每条短链可配置 0..20 条规则，按 priority ASC, id ASC 依次求值，首条命中即生效；
--   无规则或全部未命中时跳转 short_urls.long_url。条件为 AND 组合：
--     devices   mobile / tablet / desktop（User-Agent 识别）
--     languages Accept-Language 前缀匹配（如 zh 匹配 zh-CN）
--     countries ISO 3166-1 alpha-2（GeoIP 国家解析，未启用 GeoIP 时不命中）
--     ips       精确 IP 或 CIDR 网段（IPv4 / IPv6）
--     query     查询参数 eq / ne / contains / present / absent
--   动作：redirect（单一目标 target_url）或 ab（targets JSON 权重分流，
--   同访客同链接按 crc32(uid|ip) 确定性粘滞）。Go /r/:code 与 PHP do.php
--   两条跳转路径共用同一套求值语义（契约用例 tests/contracts/redirect_rules_cases.json）。

CREATE TABLE IF NOT EXISTS `link_rules` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `short_url_id` BIGINT UNSIGNED NOT NULL,
  `workspace_id` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `name` VARCHAR(100) NOT NULL DEFAULT '',
  `priority` INT NOT NULL DEFAULT 100,
  `enabled` TINYINT(1) NOT NULL DEFAULT 1,
  `conditions` TEXT NOT NULL,
  `action` VARCHAR(16) NOT NULL DEFAULT 'redirect',
  `target_url` VARCHAR(2048) NOT NULL DEFAULT '',
  `targets` TEXT NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  KEY `idx_link_rules_short` (`short_url_id`, `enabled`, `priority`),
  KEY `idx_link_rules_workspace` (`workspace_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
