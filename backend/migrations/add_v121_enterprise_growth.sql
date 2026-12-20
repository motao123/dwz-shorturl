-- migrate: after add_v120_features.sql
-- add_v121_enterprise_growth.sql
-- 企业身份与增长闭环（v1.21）：
--   1) SAML 2.0 单点登录：users 增加 saml_subject / saml_issuer 身份绑定；
--      saml_sp_keys 保存自动生成并跨实例共享的 SP 签名密钥与自签证书；配置项
--      security.saml_*（默认关闭）。
--   2) SCIM 2.0 用户/组供应：users / roles 增加 scim_external_id；配置项
--      security.scim_*（默认关闭，Bearer Token 鉴权）。
--   3) Link-in-bio 聚合主页：bio_pages / bio_links 两张表，公网 /bio/:slug SSR。
--   4) 转化归因与目标事件：short_urls.conv_track 开关、click_logs.click_id 点击
--      标识、conversions 事件表（按点击 ID 归因到短链与工作区）。

-- ---------- 1) SAML / SCIM 字段 ----------
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'saml_subject');
SET @sql = IF(@c = 0,
  'ALTER TABLE users ADD COLUMN saml_subject VARCHAR(255) NOT NULL DEFAULT '''' AFTER oidc_issuer',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'saml_issuer');
SET @sql = IF(@c = 0,
  'ALTER TABLE users ADD COLUMN saml_issuer VARCHAR(255) NOT NULL DEFAULT '''' AFTER saml_subject',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND INDEX_NAME = 'idx_users_saml');
SET @sql = IF(@i = 0,
  'ALTER TABLE users ADD KEY idx_users_saml (saml_issuer, saml_subject)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'scim_external_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE users ADD COLUMN scim_external_id VARCHAR(128) NOT NULL DEFAULT '''' AFTER saml_issuer',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND INDEX_NAME = 'idx_users_scim_external');
SET @sql = IF(@i = 0,
  'ALTER TABLE users ADD KEY idx_users_scim_external (scim_external_id)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'scim_user_name');
SET @sql = IF(@c = 0,
  'ALTER TABLE users ADD COLUMN scim_user_name VARCHAR(255) NOT NULL DEFAULT '''' AFTER scim_external_id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND INDEX_NAME = 'idx_users_scim_username');
SET @sql = IF(@i = 0,
  'ALTER TABLE users ADD KEY idx_users_scim_username (scim_user_name)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'roles' AND COLUMN_NAME = 'scim_external_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE roles ADD COLUMN scim_external_id VARCHAR(128) NOT NULL DEFAULT '''' AFTER description',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------- 2) SP 签名密钥（SAML Service Provider） ----------
CREATE TABLE IF NOT EXISTS `saml_sp_keys` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `key_pem` TEXT NOT NULL,
  `cert_pem` TEXT NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------- 3) 转化归因与目标事件 ----------
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'conv_track');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN conv_track TINYINT(1) NOT NULL DEFAULT 0 AFTER is_demo',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'click_logs' AND COLUMN_NAME = 'click_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE click_logs ADD COLUMN click_id VARCHAR(32) NOT NULL DEFAULT '''' AFTER referer',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'click_logs' AND INDEX_NAME = 'idx_click_logs_click_id');
SET @sql = IF(@i = 0,
  'ALTER TABLE click_logs ADD KEY idx_click_logs_click_id (click_id)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

CREATE TABLE IF NOT EXISTS `conversions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `workspace_id` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `short_url_id` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `uid` VARCHAR(16) NOT NULL DEFAULT '',
  `click_id` VARCHAR(32) NOT NULL DEFAULT '',
  `event_name` VARCHAR(64) NOT NULL,
  `value` DECIMAL(14,2) NOT NULL DEFAULT 0,
  `currency` VARCHAR(8) NOT NULL DEFAULT '',
  `url` VARCHAR(1024) NOT NULL DEFAULT '',
  `referrer` VARCHAR(512) NOT NULL DEFAULT '',
  `metadata` VARCHAR(1024) NOT NULL DEFAULT '',
  `ip` VARCHAR(45) NOT NULL DEFAULT '',
  `user_agent` VARCHAR(512) NOT NULL DEFAULT '',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  KEY `idx_conversions_workspace_time` (`workspace_id`, `created_at`),
  KEY `idx_conversions_uid` (`uid`),
  KEY `idx_conversions_click` (`click_id`),
  KEY `idx_conversions_event` (`event_name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------- 4) Link-in-bio 聚合主页 ----------
CREATE TABLE IF NOT EXISTS `bio_pages` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `workspace_id` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `slug` VARCHAR(48) NOT NULL,
  `title` VARCHAR(100) NOT NULL,
  `bio` VARCHAR(500) NOT NULL DEFAULT '',
  `avatar_url` VARCHAR(2048) NOT NULL DEFAULT '',
  `theme` VARCHAR(16) NOT NULL DEFAULT 'light',
  `published` TINYINT(1) NOT NULL DEFAULT 1,
  `views` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `created_by` BIGINT UNSIGNED NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_bio_pages_slug` (`slug`),
  KEY `idx_bio_pages_workspace` (`workspace_id`, `created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `bio_links` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `bio_page_id` BIGINT UNSIGNED NOT NULL,
  `title` VARCHAR(100) NOT NULL,
  `url` VARCHAR(2048) NOT NULL,
  `description` VARCHAR(255) NOT NULL DEFAULT '',
  `sort_order` INT NOT NULL DEFAULT 0,
  `clicks` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  KEY `idx_bio_links_page` (`bio_page_id`, `sort_order`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ---------- 5) 配置项 ----------
INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('security.saml_enabled', 'false', 'bool', '启用 SAML 2.0 企业单点登录：开启后管理端登录页显示 SAML 登录按钮', 0),
('security.saml_idp_metadata_url', '', 'string', 'SAML IdP 元数据地址（与 IdP Metadata XML 二选一）', 0),
('security.saml_idp_metadata_xml', '', 'string', 'SAML IdP Metadata XML 原文（离线环境使用；与元数据地址二选一）', 0),
('security.saml_sp_entity_id', '', 'string', 'SAML SP Entity ID（留空默认使用站点访问地址 + /admin/api/auth/saml/metadata）', 0),
('security.saml_display_name', '企业单点登录 (SAML)', 'string', '登录页 SAML 按钮显示名称', 0),
('security.saml_auto_create', 'true', 'bool', '首次 SAML 登录且邮箱未匹配本地账号时自动创建管理员账号', 0),
('security.saml_default_role', 'viewer', 'string', 'SAML 自动创建管理员的默认角色名（viewer / operator / admin）', 0),
('security.saml_allowed_domains', '', 'string', '允许 SAML 登录的邮箱域名（逗号分隔；留空不限制）', 0),
('security.saml_attr_email', 'email', 'string', 'SAML 断言中的邮箱属性名（默认 email，自动兼容常见命名）', 0),
('security.saml_attr_name', 'displayName', 'string', 'SAML 断言中的姓名属性名（默认 displayName）', 0),
('security.scim_enabled', 'false', 'bool', '启用 SCIM 2.0 用户/组自动供应（需同时配置 Bearer Token）', 0),
('security.scim_token', '', 'string', 'SCIM 2.0 Bearer Token（至少 16 位随机字符串；IdP 通过 Authorization: Bearer <token> 调用）', 0),
('security.scim_default_role', 'viewer', 'string', 'SCIM 新建用户的默认角色名（viewer / operator / admin）', 0);
