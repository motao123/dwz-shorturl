-- migrate: after add_oidc.sql
-- add_growth_features.sql
-- 增长与体验能力（v1.19）：
--   1) short_urls.forward_query：查询参数透传。开启后访客访问短链时携带的查询串
--      会合并到最终跳转目标（目标已有同名参数时保留目标值）。Go /r/:code 与 PHP
--      do.php 实现同一语义（PHP 侧排除路由参数 uid）。
--   2) short_urls.og_title / og_description / og_image：自定义链接预览（Open Graph）。
--      非空时对链接预览爬虫（Telegram/微信/WhatsApp/Slack/Googlebot 等）返回包含
--      og:title / og:description / og:image / og:url 的 HTML 预览页，普通浏览器仍 302。

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'forward_query');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN forward_query TINYINT(1) NOT NULL DEFAULT 0 AFTER visit_count',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'og_title');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN og_title VARCHAR(120) NOT NULL DEFAULT '''' AFTER forward_query',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'og_description');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN og_description VARCHAR(255) NOT NULL DEFAULT '''' AFTER og_title',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'og_image');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN og_image VARCHAR(2048) NOT NULL DEFAULT '''' AFTER og_description',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
