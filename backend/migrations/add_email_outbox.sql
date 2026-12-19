-- migrate: after add_admin_require_2fa.sql
-- add_email_outbox.sql
-- 邮件投递持久化 outbox：
--   pending/sending 行保存正文用于重试；终态（sent/failed）清空正文，避免长期保留
--   验证/重置链接等敏感内容。`kind` 区分业务来源，便于监控与审计筛选。

CREATE TABLE IF NOT EXISTS `email_deliveries` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `kind` VARCHAR(32) NOT NULL DEFAULT 'generic',
  `recipient` VARCHAR(255) NOT NULL,
  `subject` VARCHAR(255) NOT NULL DEFAULT '',
  `body` MEDIUMTEXT NULL,
  `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
  `attempts` INT NOT NULL DEFAULT 0,
  `max_attempts` INT NOT NULL DEFAULT 3,
  `last_error` VARCHAR(512) NOT NULL DEFAULT '',
  `next_attempt_at` DATETIME NULL,
  `sent_at` DATETIME NULL,
  `created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `idx_email_status_next` (`status`, `next_attempt_at`),
  KEY `idx_email_created` (`created_at`),
  KEY `idx_email_kind` (`kind`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
