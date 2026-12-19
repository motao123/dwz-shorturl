-- migrate: after php/add_member_security.sql
-- add_workspaces.sql
-- 团队 / 多租户工作区：
--   workspaces / workspace_members 记录工作区与成员角色（owner / admin / member）。
--   短链、域名、API 密钥、Webhook、审计日志增加 workspace_id（默认 1 = 默认工作区），
--   升级前的全部存量数据自动归属默认工作区；存量管理员按角色自动加入默认工作区。

CREATE TABLE IF NOT EXISTS `workspaces` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `name` VARCHAR(64) NOT NULL,
  `description` VARCHAR(255) NOT NULL DEFAULT '',
  `owner_id` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `status` TINYINT NOT NULL DEFAULT 1,
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_workspaces_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `workspace_members` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `workspace_id` BIGINT UNSIGNED NOT NULL,
  `user_id` BIGINT UNSIGNED NOT NULL,
  `role` VARCHAR(16) NOT NULL DEFAULT 'member',
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_workspace_member` (`workspace_id`, `user_id`),
  KEY `idx_workspace_members_user` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT IGNORE INTO `workspaces` (`id`, `name`, `description`, `owner_id`, `status`) VALUES
(1, '默认工作区', '系统默认工作区，升级前的全部数据归属于此', 0, 1);

SET @schema = DATABASE();

-- short_urls.workspace_id
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'workspace_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN workspace_id BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT ''owning workspace'' AFTER id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'short_urls' AND INDEX_NAME = 'idx_short_urls_workspace');
SET @sql = IF(@i = 0, 'ALTER TABLE short_urls ADD INDEX idx_short_urls_workspace (workspace_id)', 'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- domains.workspace_id
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains' AND COLUMN_NAME = 'workspace_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE domains ADD COLUMN workspace_id BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT ''owning workspace'' AFTER id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'domains' AND INDEX_NAME = 'idx_domains_workspace');
SET @sql = IF(@i = 0, 'ALTER TABLE domains ADD INDEX idx_domains_workspace (workspace_id)', 'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- api_keys.workspace_id
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'api_keys' AND COLUMN_NAME = 'workspace_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE api_keys ADD COLUMN workspace_id BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT ''owning workspace'' AFTER id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'api_keys' AND INDEX_NAME = 'idx_api_keys_workspace');
SET @sql = IF(@i = 0, 'ALTER TABLE api_keys ADD INDEX idx_api_keys_workspace (workspace_id)', 'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- webhooks.workspace_id
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'webhooks' AND COLUMN_NAME = 'workspace_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE webhooks ADD COLUMN workspace_id BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT ''owning workspace'' AFTER id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'webhooks' AND INDEX_NAME = 'idx_webhooks_workspace');
SET @sql = IF(@i = 0, 'ALTER TABLE webhooks ADD INDEX idx_webhooks_workspace (workspace_id)', 'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- audit_logs.workspace_id
SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'audit_logs' AND COLUMN_NAME = 'workspace_id');
SET @sql = IF(@c = 0,
  'ALTER TABLE audit_logs ADD COLUMN workspace_id BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT ''workspace the action ran in'' AFTER id',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @i = (SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = @schema AND TABLE_NAME = 'audit_logs' AND INDEX_NAME = 'idx_audit_logs_workspace');
SET @sql = IF(@i = 0, 'ALTER TABLE audit_logs ADD INDEX idx_audit_logs_workspace (workspace_id, created_at)', 'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- 存量管理员加入默认工作区：超管 / 管理员为 owner，其余为 member。
INSERT IGNORE INTO `workspace_members` (`workspace_id`, `user_id`, `role`, `created_at`, `updated_at`)
SELECT 1, u.id,
  IF(EXISTS(
    SELECT 1 FROM `user_roles` ur JOIN `roles` r ON r.id = ur.role_id
    WHERE ur.user_id = u.id AND r.name IN ('super_admin', 'admin')
  ), 'owner', 'member'),
  NOW(), NOW()
FROM `users` u
WHERE u.deleted_at IS NULL;
