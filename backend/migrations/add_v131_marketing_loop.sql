-- migrate: after add_site_seo_config.sql
--
-- v1.31 营销闭环：
--   1) click_logs 增加 GeoIP 省 / 市（供城市级统计与省市条件规则使用）；
--   2) short_urls 增加跳转中间页与像素配置（interstitial_* / pixels）；
--   3) short_urls 增加公开只读统计分享 token（public_stats_token）。
-- 全部列/索引按「不存在才创建」实现，重复执行安全。
SET @schema = DATABASE();

-- --- click_logs.province / city ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'province');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN province VARCHAR(64) NOT NULL DEFAULT '''' COMMENT ''GeoIP province'' AFTER country',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'city');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN city VARCHAR(64) NOT NULL DEFAULT '''' COMMENT ''GeoIP city'' AFTER province',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND INDEX_NAME = 'idx_click_logs_province');
SET @sql = IF(@i = 0,
  'ALTER TABLE click_logs ADD KEY idx_click_logs_province (province)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND INDEX_NAME = 'idx_click_logs_city');
SET @sql = IF(@i = 0,
  'ALTER TABLE click_logs ADD KEY idx_click_logs_city (city)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- short_urls interstitial / pixels ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'interstitial_enabled');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN interstitial_enabled TINYINT(1) NOT NULL DEFAULT 0 COMMENT ''show interstitial page before redirect'' AFTER conv_track',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'interstitial_title');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN interstitial_title VARCHAR(120) NOT NULL DEFAULT '''' AFTER interstitial_enabled',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'interstitial_message');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN interstitial_message VARCHAR(255) NOT NULL DEFAULT '''' AFTER interstitial_title',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'interstitial_delay');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN interstitial_delay SMALLINT UNSIGNED NOT NULL DEFAULT 3 AFTER interstitial_message',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'pixels');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN pixels VARCHAR(4096) NOT NULL DEFAULT '''' AFTER interstitial_delay',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'public_stats_token');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN public_stats_token VARCHAR(64) NOT NULL DEFAULT '''' AFTER pixels',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND INDEX_NAME = 'idx_short_urls_public_stats_token');
SET @sql = IF(@i = 0,
  'ALTER TABLE short_urls ADD KEY idx_short_urls_public_stats_token (public_stats_token)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
