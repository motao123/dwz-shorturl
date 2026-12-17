-- migrate: after add_violation_report_fields.sql
--
-- 举报处理结果反馈（P2-2）：审核完成后回填处理结果，举报人凭查询编号自查，
-- 可选邮件通知举报人。
--
--   ticket           举报查询编号（report.php 写入时生成，随机、不可枚举）
--   feedback_result  处理结果代码：removed / dismissed / need_info
--   feedback_note    对外可见的处理说明（与内部 note 分开，避免内部备注外泄）
--   feedback_at      回填时间
--   notify_status    邮件通知状态：''（未通知）/ pending / sent / failed / skipped
--   notify_at        通知尝试时间
--   notify_error     通知失败/跳过的原因（对外不返回）
--
-- 幂等：每列/索引都先查 information_schema，存在即跳过。
SET @schema = DATABASE();

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'ticket');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN ticket VARCHAR(32) NULL COMMENT ''reporter query ticket'' AFTER contact',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND INDEX_NAME = 'uniq_ticket');
SET @sql = IF(@i = 0,
  'ALTER TABLE violation_reviews ADD UNIQUE KEY uniq_ticket (ticket)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'feedback_result');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN feedback_result VARCHAR(32) NOT NULL DEFAULT '''' COMMENT ''removed|dismissed|need_info'' AFTER ticket',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'feedback_note');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN feedback_note VARCHAR(500) NOT NULL DEFAULT '''' COMMENT ''outward feedback note'' AFTER feedback_result',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'feedback_at');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN feedback_at DATETIME NULL AFTER feedback_note',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'notify_status');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN notify_status VARCHAR(16) NOT NULL DEFAULT '''' COMMENT ''|pending|sent|failed|skipped'' AFTER feedback_at',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'notify_at');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN notify_at DATETIME NULL AFTER notify_status',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'notify_error');
SET @sql = IF(@c = 0,
  'ALTER TABLE violation_reviews ADD COLUMN notify_error VARCHAR(255) NOT NULL DEFAULT '''' AFTER notify_at',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
