-- migrate: after add_v124_member_growth.sql
-- add_v126_member_extras.sql
-- 会员中心体验对齐（v1.26）：
--   1) bio_pages.member_id：会员中心创建的个人主页归属会员（0 = 管理台
--      工作区主页），公网 /bio/:slug 与管理台/会员端列表互不混用。
--   2) utm_presets.member_id：会员级 UTM 预设归属会员（0 = 管理台工作区预设），
--      唯一约束从 (workspace_id, name) 调整为 (workspace_id, member_id, name)，
--      让不同会员与管理台可以各自使用相同的预设名称。

-- ---------- 1) 会员个人主页 ----------
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'member_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN member_id BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER workspace_id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'bio_pages' AND INDEX_NAME = 'idx_bio_pages_member');
SET @sql = IF(@i = 0,
  'ALTER TABLE bio_pages ADD KEY idx_bio_pages_member (member_id, created_at)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------- 2) 会员级 UTM 预设 ----------
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'utm_presets' AND COLUMN_NAME = 'member_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE utm_presets ADD COLUMN member_id BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER workspace_id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'utm_presets' AND INDEX_NAME = 'idx_utm_presets_member');
SET @sql = IF(@i = 0,
  'ALTER TABLE utm_presets ADD KEY idx_utm_presets_member (member_id, created_at)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'utm_presets' AND INDEX_NAME = 'uk_utm_presets_workspace_name');
SET @sql = IF(@i > 0,
  'ALTER TABLE utm_presets DROP INDEX uk_utm_presets_workspace_name',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'utm_presets' AND INDEX_NAME = 'uk_utm_presets_scope_name');
SET @sql = IF(@i = 0,
  'ALTER TABLE utm_presets ADD UNIQUE KEY uk_utm_presets_scope_name (workspace_id, member_id, name)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
