-- migrate: after php/zz_single_db_scope_fixups.sql
--
-- 会员两步验证（TOTP）与登录设备/会话管理。
--   members.totp_secret         加密后的 base32 TOTP 密钥（仅启用时非空）
--   members.totp_enabled        1=已开启两步验证
--   members.totp_recovery_codes 一次性恢复码哈希（JSON 数组，明文只展示一次）
--   members.totp_enabled_at     开启时间
--   member_sessions             每次登录一个会话（session_id = 会员 JWT 的 jti）
--
-- 全部幂等：已有列/表时跳过，可重复执行。
SET @schema = DATABASE();

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND COLUMN_NAME = 'totp_secret');
SET @sql = IF(@c = 0,
  'ALTER TABLE members ADD COLUMN totp_secret VARCHAR(255) NULL COMMENT ''encrypted base32 TOTP secret'' AFTER token_version',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND COLUMN_NAME = 'totp_enabled');
SET @sql = IF(@c = 0,
  'ALTER TABLE members ADD COLUMN totp_enabled TINYINT NOT NULL DEFAULT 0 COMMENT ''1=two-factor enabled'' AFTER totp_secret',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND COLUMN_NAME = 'totp_recovery_codes');
SET @sql = IF(@c = 0,
  'ALTER TABLE members ADD COLUMN totp_recovery_codes TEXT NULL COMMENT ''JSON array of hashed one-time recovery codes'' AFTER totp_enabled',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'members' AND COLUMN_NAME = 'totp_enabled_at');
SET @sql = IF(@c = 0,
  'ALTER TABLE members ADD COLUMN totp_enabled_at DATETIME NULL COMMENT ''two-factor enabled time'' AFTER totp_recovery_codes',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

CREATE TABLE IF NOT EXISTS `member_sessions` (
  `id`             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `member_id`      INT UNSIGNED    NOT NULL,
  `session_id`     VARCHAR(64)     NOT NULL COMMENT 'member JWT jti',
  `ip`             VARCHAR(45)     NOT NULL DEFAULT '',
  `user_agent`     VARCHAR(255)    NOT NULL DEFAULT '',
  `device`         VARCHAR(64)     NOT NULL DEFAULT '',
  `created_at`     DATETIME        NOT NULL,
  `last_active_at` DATETIME        NOT NULL,
  `revoked_at`     DATETIME        NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uniq_session_id` (`session_id`),
  KEY `idx_member_sessions_member` (`member_id`),
  KEY `idx_member_sessions_active` (`member_id`, `revoked_at`, `last_active_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
