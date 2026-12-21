-- migrate: after add_v126_member_extras.sql
-- add_v128_multiseg_paths.sql
-- 多段短码与额外路径转发（v1.28）：
--   1) short_urls.uid / wjoy_log.uid / violation_reviews.uid / conversions.uid
--      由 VARCHAR(16) 放宽到 VARCHAR(64)，容纳形如 promo/2026 的多段短码
--      （最多 3 段、每段 3-16 字符，总长上限 50）。
--   2) short_urls.forward_path：开启后 /<短码>/<额外路径> 会把额外路径追加到
--      跳转目标（默认关闭，行为与旧版一致）。
-- 每条 ALTER 都先查 information_schema，重复执行安全。

-- ---------- 1) 放宽 uid 列 ----------
ALTER TABLE short_urls MODIFY COLUMN uid VARCHAR(64) NOT NULL COMMENT 'short code';

SET @t = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'wjoy_log');
SET @sql = IF(@t > 0,
  'ALTER TABLE wjoy_log MODIFY COLUMN uid VARCHAR(64) NOT NULL COMMENT ''short code''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @t = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'violation_reviews');
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'violation_reviews' AND COLUMN_NAME = 'uid');
SET @sql = IF(@t > 0 AND @c > 0,
  'ALTER TABLE violation_reviews MODIFY COLUMN uid VARCHAR(64) NULL COMMENT ''reported short code''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @t = (SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'conversions');
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'conversions' AND COLUMN_NAME = 'uid');
SET @sql = IF(@t > 0 AND @c > 0,
  'ALTER TABLE conversions MODIFY COLUMN uid VARCHAR(64) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------- 2) 额外路径转发开关 ----------
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'forward_path');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN forward_path TINYINT(1) NOT NULL DEFAULT 0 AFTER forward_query',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
