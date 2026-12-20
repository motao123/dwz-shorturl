-- migrate: after add_link_rules.sql
-- add_oidc.sql
-- 管理端 OIDC / SSO 登录（v1.17）：
--   1) users 增加 oidc_subject / oidc_issuer：把外部 IdP 身份（issuer + subject）绑定到
--      本地管理员账号。首次 SSO 登录按邮箱匹配已有账号并绑定（已绑定其他身份则拒绝），
--      未匹配且开启自动建号时创建账号并授予 security.oidc_default_role 角色。
--   2) 配置项 security.oidc_*（默认关闭）：启用开关、Issuer、Client ID / Secret、
--      Scopes、按钮显示名、自动建号、默认角色与允许的邮箱域名。

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'oidc_subject');
SET @sql = IF(@c = 0,
  'ALTER TABLE users ADD COLUMN oidc_subject VARCHAR(255) NOT NULL DEFAULT '''' AFTER display_name',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'oidc_issuer');
SET @sql = IF(@c = 0,
  'ALTER TABLE users ADD COLUMN oidc_issuer VARCHAR(255) NOT NULL DEFAULT '''' AFTER oidc_subject',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND INDEX_NAME = 'idx_users_oidc');
SET @sql = IF(@i = 0,
  'ALTER TABLE users ADD KEY idx_users_oidc (oidc_issuer, oidc_subject)',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('security.oidc_enabled', 'false', 'bool', '启用企业单点登录（OIDC）：开启后管理端登录页显示 SSO 登录按钮', 0),
('security.oidc_issuer', '', 'string', 'OIDC Issuer，例如 https://accounts.example.com（自动读取 /.well-known/openid-configuration）', 0),
('security.oidc_client_id', '', 'string', 'OIDC Client ID', 0),
('security.oidc_client_secret', '', 'string', 'OIDC Client Secret（机密客户端必填；公开客户端可留空，仅用 PKCE）', 0),
('security.oidc_scopes', 'openid profile email', 'string', 'OIDC 请求的 scope（空格分隔，必须包含 openid 与 email）', 0),
('security.oidc_display_name', '企业单点登录', 'string', '登录页 SSO 按钮显示名称', 0),
('security.oidc_auto_create', 'true', 'bool', '首次 SSO 登录且邮箱未匹配本地账号时自动创建管理员账号', 0),
('security.oidc_default_role', 'viewer', 'string', 'SSO 自动创建管理员的默认角色名（viewer / operator / admin）', 0),
('security.oidc_allowed_domains', '', 'string', '允许 SSO 登录的邮箱域名（逗号分隔，如 example.com,corp.example.com；留空不限制）', 0);
