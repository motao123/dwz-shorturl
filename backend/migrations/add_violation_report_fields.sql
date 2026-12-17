-- migrate: after php/add_violation_reviews.sql
--
-- Public abuse-report intake fields on violation_reviews.
-- Existing rows (from automatic rule hits) keep NULLs; report.php fills uid/detail/contact.
-- Idempotent: each column is added only when absent (schema may already be upgraded
-- manually on long-lived deployments).
SET @schema = DATABASE();

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'uid');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN uid VARCHAR(16) NULL COMMENT ''reported short code'' AFTER url',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'detail');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN detail VARCHAR(500) NULL COMMENT ''reporter description'' AFTER reason',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'contact');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN contact VARCHAR(128) NULL COMMENT ''reporter contact (optional)'' AFTER detail',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND INDEX_NAME = 'idx_uid');
SET @sql = IF(@i = 0,
  'ALTER TABLE violation_reviews ADD KEY idx_uid (uid)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
