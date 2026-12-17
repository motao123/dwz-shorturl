-- migrate: after add_missing_columns.sql
-- Link scheduling (start_at) and visit caps (max_visits / visit_count).
-- Idempotent: every column is added only when absent so existing databases
-- upgraded manually or re-running a partial migration stay safe.
SET @schema = DATABASE();

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'start_at');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN start_at DATETIME NULL COMMENT ''link active from; NULL = immediately'' AFTER expire_at',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'max_visits');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN max_visits INT UNSIGNED NULL COMMENT ''max redirects; NULL=unlimited; 1=one-time'' AFTER clicks',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'visit_count');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN visit_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT ''redirects already consumed'' AFTER max_visits',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
