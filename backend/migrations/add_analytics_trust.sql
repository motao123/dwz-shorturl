-- migrate: after add_webhook_jobs.sql
-- add_analytics_trust.sql
-- 统计可信与隐私基线（v1.13）：
--   1) click_logs 增加 is_bot 标记：机器人 / 爬虫 / 链接预览 / 监控探针 / 无头浏览器
--      的访问仍保留明细行（is_bot=1）但不计入任何统计、short_urls.clicks、访问次数上限
--      与 link.clicked Webhook；所有统计查询统一以 is_bot = 0 过滤。
--   2) 配置项 analytics.filter_bots（默认开启）与 analytics.ip_storage_mode
--      （full / truncate / hash / none；默认 truncate 只保留 IPv4 /24、IPv6 /48 前缀）。

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'is_bot');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN is_bot TINYINT(1) NOT NULL DEFAULT 0 COMMENT ''1 = bot/crawler/preview click, excluded from stats and click counters'' AFTER country',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('analytics.filter_bots', 'true', 'bool', '统计过滤机器人：爬虫、链接预览、监控探针与无头浏览器访问不计入统计、访问次数上限与点击事件', 0),
('analytics.ip_storage_mode', 'truncate', 'string', '点击明细的访客 IP 存储方式：truncate 截断网段（默认，IPv4 /24、IPv6 /48）/ full 完整 / hash 哈希 / none 不保存', 0);
