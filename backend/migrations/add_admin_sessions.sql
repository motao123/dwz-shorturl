-- migrate: after add_link_health.sql
-- add_admin_sessions.sql
-- 管理端登录会话（设备）管理 + 高风险操作二次验证策略开关。
--   admin_sessions 每个登录会话一行：session_id 写入 access/refresh JWT 的 sid 声明，
--   撤销后中间件立即拒绝该会话，刷新令牌也不能再换新令牌。
--   security.admin_step_up 默认关闭（不影响存量流程）；开启后修改配置、删除数据、
--   轮换密钥等敏感操作需先通过动态口令二次验证（10 分钟内免重复验证）。

CREATE TABLE IF NOT EXISTS `admin_sessions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `user_id` BIGINT UNSIGNED NOT NULL,
  `session_id` VARCHAR(64) NOT NULL,
  `access_jti` VARCHAR(64) NOT NULL DEFAULT '',
  `refresh_jti` VARCHAR(64) NOT NULL DEFAULT '',
  `ip` VARCHAR(45) NOT NULL DEFAULT '',
  `user_agent` VARCHAR(255) NOT NULL DEFAULT '',
  `device` VARCHAR(64) NOT NULL DEFAULT '',
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `last_active_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `expires_at` DATETIME NOT NULL,
  `revoked_at` DATETIME NULL,
  `revoked_by` BIGINT UNSIGNED NULL,
  `revoke_reason` VARCHAR(32) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_admin_sessions_sid` (`session_id`),
  KEY `idx_admin_sessions_user` (`user_id`, `revoked_at`, `expires_at`),
  KEY `idx_admin_sessions_expires` (`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('security.admin_step_up', 'false', 'bool', '高风险操作二次验证：开启后修改系统配置、删除数据、轮换密钥等敏感操作需先输入 6 位动态口令再次确认（10 分钟内有效）', 0);
