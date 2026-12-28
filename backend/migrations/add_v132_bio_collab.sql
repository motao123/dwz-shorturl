-- migrate: after add_v128_multiseg_paths.sql
--
-- v1.32 Bio 2.0 与协作能力：
--   1) bio_pages 增加主题配色 / 按钮样式 / 名片信息 / 社交图标 / 留资表单字段；
--   2) 新增 bio_leads 表（公网个人主页留资表单提交）；
--   3) short_urls 增加内部备注 notes。
-- 全部列/索引/表按「不存在才创建」实现，重复执行安全。
SET @schema = DATABASE();

-- --- bio_pages: accent_color / button_style ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'accent_color');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN accent_color VARCHAR(16) NOT NULL DEFAULT '''' COMMENT ''accent palette hex (whitelisted)''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'button_style');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN button_style VARCHAR(16) NOT NULL DEFAULT ''rounded'' COMMENT ''rounded / pill / square''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- bio_pages: contact card fields ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'company');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN company VARCHAR(100) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'role');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN role VARCHAR(100) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'location');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN location VARCHAR(100) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'contact_email');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN contact_email VARCHAR(120) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'contact_phone');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN contact_phone VARCHAR(40) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- bio_pages: socials / lead form ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'socials');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN socials VARCHAR(2048) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'lead_form_enabled');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN lead_form_enabled TINYINT(1) NOT NULL DEFAULT 0 COMMENT ''show lead capture form''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'lead_form_title');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN lead_form_title VARCHAR(100) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'bio_pages' AND COLUMN_NAME = 'lead_form_note');
SET @sql = IF(@c = 0,
  'ALTER TABLE bio_pages ADD COLUMN lead_form_note VARCHAR(255) NOT NULL DEFAULT ''''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- --- bio_leads ---
CREATE TABLE IF NOT EXISTS bio_leads (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  bio_page_id BIGINT UNSIGNED NOT NULL,
  workspace_id BIGINT UNSIGNED NOT NULL DEFAULT 1,
  member_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  name VARCHAR(100) NOT NULL DEFAULT '',
  email VARCHAR(120) NOT NULL DEFAULT '',
  phone VARCHAR(40) NOT NULL DEFAULT '',
  message VARCHAR(1000) NOT NULL DEFAULT '',
  ip VARCHAR(45) NOT NULL DEFAULT '',
  user_agent VARCHAR(255) NOT NULL DEFAULT '',
  created_at DATETIME(3) NULL,
  PRIMARY KEY (id),
  KEY idx_bio_leads_page (bio_page_id),
  KEY idx_bio_leads_workspace (workspace_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- --- short_urls.notes ---
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'notes');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN notes VARCHAR(500) NOT NULL DEFAULT '''' COMMENT ''internal memo''',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;
