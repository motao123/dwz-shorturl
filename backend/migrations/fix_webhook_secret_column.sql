-- migrate: after add_p2_enhancements.sql
-- F3 repair migration.
--
-- On deployments created before the ordering fix, add_p2_enhancements.sql ran
-- before add_webhooks.sql: its ALTER saw no webhooks table and was skipped, yet
-- the version was recorded as applied. This file is new, so it still executes
-- there and adds the missing column; on fresh databases add_p2 already added
-- it and this is a no-op. Idempotent via information_schema.

SET @schema = DATABASE();
SET @col_exists = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'webhooks' AND COLUMN_NAME = 'secret_rotated_at');
SET @sql = IF(@col_exists = 0,
  'ALTER TABLE webhooks ADD COLUMN secret_rotated_at DATETIME(3) NULL COMMENT ''last signing secret rotation'' AFTER secret',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
