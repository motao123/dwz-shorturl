-- migrate: after add_p1_p2_enhancements.sql
-- P2 enhancements:
--   1. api_keys.allowed_ips          — optional IP / CIDR allow-list per key
--   2. webhooks.secret_rotated_at    — signing secret rotation timestamp
--   3. short_urls.group_name         — member-side link grouping
-- Idempotent: every ALTER checks information_schema first.

SET @schema = DATABASE();

-- ---------- api_keys.allowed_ips ----------
SET @tbl_exists = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'api_keys');
SET @col_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'api_keys' AND COLUMN_NAME = 'allowed_ips'));
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE api_keys ADD COLUMN allowed_ips TEXT NULL COMMENT ''comma separated IP/CIDR allow-list; empty=any'' AFTER permissions',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------- webhooks.secret_rotated_at ----------
SET @tbl_exists = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'webhooks');
SET @col_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'webhooks' AND COLUMN_NAME = 'secret_rotated_at'));
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE webhooks ADD COLUMN secret_rotated_at DATETIME(3) NULL COMMENT ''last signing secret rotation'' AFTER secret',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------- short_urls.group_name ----------
SET @tbl_exists = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls');
SET @col_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'group_name'));
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE short_urls ADD COLUMN group_name VARCHAR(64) NULL COMMENT ''member link group/tag'' AFTER title',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @idx_exists = IF(@tbl_exists = 0, 1, (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND INDEX_NAME = 'idx_member_group'));
SET @sql = IF(@idx_exists = 0,
  'ALTER TABLE short_urls ADD KEY idx_member_group (member_id, group_name)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
