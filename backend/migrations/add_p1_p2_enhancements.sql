-- migrate: after add_webhooks.sql
-- 注意：必须排在 add_webhooks.sql（以及 base 里的 add_domains.sql）之后。
-- 之前挂在 drop_stats_hourly.sql 后面，导致整条 P1/P2 链被插到 base 文件之前，
-- add_p2 执行时 webhooks 表还不存在，secret_rotated_at 被静默跳过（F3）。
-- P1/P2 enhancements:
--   1. domains.ssl_expire_at / last_checked_at  — TLS certificate expiry monitoring
--   2. system_config_histories                  — config change history & rollback
--   3. short_urls.api_key_id                    — ownership of links created via public API
-- Idempotent: every ALTER checks information_schema first.

SET @schema = DATABASE();

-- ---------- domains: ssl_expire_at / last_checked_at ----------
SET @tbl_exists = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains');

SET @col_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains' AND COLUMN_NAME = 'ssl_expire_at'));
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE domains ADD COLUMN ssl_expire_at DATETIME(3) NULL COMMENT ''TLS certificate NotAfter'' AFTER ssl_status',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @col_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains' AND COLUMN_NAME = 'last_checked_at'));
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE domains ADD COLUMN last_checked_at DATETIME(3) NULL COMMENT ''last DNS/SSL check time'' AFTER ssl_expire_at',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------- system_config_histories ----------
CREATE TABLE IF NOT EXISTS `system_config_histories` (
  `id`         BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `config_key` VARCHAR(64) NOT NULL,
  `old_value`  TEXT NOT NULL,
  `new_value`  TEXT NOT NULL,
  `updated_by` BIGINT UNSIGNED NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  KEY `idx_key_created` (`config_key`, `created_at`),
  KEY `idx_created_at` (`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------- short_urls.api_key_id ----------
SET @tbl_exists = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls');
SET @col_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'api_key_id'));
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE short_urls ADD COLUMN api_key_id BIGINT UNSIGNED NULL COMMENT ''API key that created this link'' AFTER source',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @idx_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND INDEX_NAME = 'idx_api_key'));
SET @sql = IF(@idx_exists = 0,
  'ALTER TABLE short_urls ADD KEY idx_api_key (api_key_id)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
