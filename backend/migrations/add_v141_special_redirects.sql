-- migrate: after add_v140_link_tags.sql
--
-- v1.41 失效短链兜底重定向（参考 Shlink special redirects）：
-- domains 增加三个可选兜底地址，仅在「未知/格式错误短码」「已过期」「访问次数耗尽」时
-- 302 到对应地址；留空保持原有 404/410 错误页（默认关闭）。
-- 停用、尚未生效与目标地址非法等场景不触发兜底；兜底跳转不计入点击统计。
-- 所有列按「不存在才创建」实现，重复执行安全；不影响现有域名与短链。
SET @schema = DATABASE();

-- --- domains.fallback_invalid_url ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains' AND COLUMN_NAME = 'fallback_invalid_url');
SET @sql = IF(@c = 0,
  'ALTER TABLE domains ADD COLUMN fallback_invalid_url VARCHAR(2048) NOT NULL DEFAULT '''' COMMENT ''v1.41 special redirect for unknown/invalid short codes'' AFTER link_count',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- domains.fallback_expired_url ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains' AND COLUMN_NAME = 'fallback_expired_url');
SET @sql = IF(@c = 0,
  'ALTER TABLE domains ADD COLUMN fallback_expired_url VARCHAR(2048) NOT NULL DEFAULT '''' COMMENT ''v1.41 special redirect for expired short links'' AFTER fallback_invalid_url',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- domains.fallback_exhausted_url ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains' AND COLUMN_NAME = 'fallback_exhausted_url');
SET @sql = IF(@c = 0,
  'ALTER TABLE domains ADD COLUMN fallback_exhausted_url VARCHAR(2048) NOT NULL DEFAULT '''' COMMENT ''v1.41 special redirect for exhausted visit-cap links'' AFTER fallback_expired_url',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
