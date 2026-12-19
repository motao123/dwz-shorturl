-- migrate: after add_email_outbox.sql
-- add_link_health.sql
-- 短链健康巡检：记录目标 URL 最近一次检查结果（HTTP 状态、错误、最终地址）。
-- 只做观测与人工复核辅助，不自动停用短链；列全部按存在性动态添加，可重复执行。

SET @schema = DATABASE();

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'health_status');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN health_status VARCHAR(16) NOT NULL DEFAULT ''unknown'' COMMENT ''unknown/healthy/warning/broken'' AFTER reminder_sent_at',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'health_http_status');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN health_http_status INT NOT NULL DEFAULT 0 COMMENT ''last HTTP status code (0 = network error / not checked)'' AFTER health_status',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'health_error');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN health_error VARCHAR(255) NOT NULL DEFAULT '''' COMMENT ''last failure reason (empty when healthy)'' AFTER health_http_status',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'health_final_url');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN health_final_url VARCHAR(1024) NOT NULL DEFAULT '''' COMMENT ''final URL after redirects'' AFTER health_error',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'health_fail_count');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN health_fail_count INT NOT NULL DEFAULT 0 COMMENT ''consecutive failed checks'' AFTER health_final_url',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'health_checked_at');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN health_checked_at DATETIME NULL COMMENT ''last health check time'' AFTER health_fail_count',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND INDEX_NAME = 'idx_short_urls_health');
SET @sql = IF(@i = 0,
  'ALTER TABLE short_urls ADD INDEX idx_short_urls_health (health_status, health_checked_at)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
