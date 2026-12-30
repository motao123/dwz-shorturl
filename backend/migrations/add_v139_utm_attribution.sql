-- migrate: after add_v138_notification_channels.sql
--
-- v1.39 UTM 投放分析：click_logs 增加 5 个 UTM 参数快照（来自本次跳转最终目标 URL，
-- 规则/A-B、额外路径与查询透传合并后的结果）。只写入新点击，不回填历史点击；
-- 旧点击的 UTM 字段为空，统计口径归入「未标记」，不会拿当前目标 URL 改写历史。
-- 所有列按「不存在才创建」实现，重复执行安全；不影响现有数据。
SET @schema = DATABASE();

-- --- click_logs.utm_source ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'utm_source');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN utm_source VARCHAR(128) NOT NULL DEFAULT '''' COMMENT ''utm_source snapshot of final redirect target (v1.39)'' AFTER click_id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- click_logs.utm_medium ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'utm_medium');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN utm_medium VARCHAR(128) NOT NULL DEFAULT '''' COMMENT ''utm_medium snapshot of final redirect target (v1.39)'' AFTER utm_source',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- click_logs.utm_campaign ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'utm_campaign');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN utm_campaign VARCHAR(128) NOT NULL DEFAULT '''' COMMENT ''utm_campaign snapshot of final redirect target (v1.39)'' AFTER utm_medium',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- click_logs.utm_term ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'utm_term');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN utm_term VARCHAR(128) NOT NULL DEFAULT '''' COMMENT ''utm_term snapshot of final redirect target (v1.39)'' AFTER utm_campaign',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- click_logs.utm_content ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'utm_content');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN utm_content VARCHAR(128) NOT NULL DEFAULT '''' COMMENT ''utm_content snapshot of final redirect target (v1.39)'' AFTER utm_term',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
