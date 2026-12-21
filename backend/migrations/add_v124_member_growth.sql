-- migrate: after add_v121_enterprise_growth.sql
-- add_v124_member_growth.sql
-- 会员中心增长能力对齐（v1.24）：
--   og_images.member_id：记录由会员中心上传的 Open Graph 预览图片所属会员，
--   用于按会员单独计配额（上限见 service.OGImageMaxPerMember），与管理员
--   工作区上传（member_id IS NULL，上限 200 张）分开统计；孤儿清理与公网只读
--   访问逻辑不变。

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'og_images' AND COLUMN_NAME = 'member_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE og_images ADD COLUMN member_id BIGINT UNSIGNED NULL AFTER created_by',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'og_images' AND INDEX_NAME = 'idx_og_images_member');
SET @sql = IF(@i = 0,
  'ALTER TABLE og_images ADD KEY idx_og_images_member (member_id, created_at)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
