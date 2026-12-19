-- migrate: after add_workspaces.sql
-- add_webhook_jobs.sql
-- Webhook 持久化投递队列：事件先落库再异步投递，进程重启 / 多实例部署下不丢事件。
--   pending    待投递（next_attempt_at 到期后由 worker 认领）
--   processing 已被实例认领（locked_until 租约到期后可被重新认领）
--   success    已成功（2xx）
--   failed     重试耗尽（可由管理台手动重试，创建新任务）

CREATE TABLE IF NOT EXISTS `webhook_jobs` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `workspace_id` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `webhook_id` BIGINT UNSIGNED NOT NULL,
  `event` VARCHAR(64) NOT NULL,
  `payload` LONGTEXT NOT NULL,
  `status` VARCHAR(16) NOT NULL DEFAULT 'pending',
  `attempts` INT NOT NULL DEFAULT 0,
  `max_attempts` INT NOT NULL DEFAULT 4,
  `next_attempt_at` DATETIME(3) NULL,
  `locked_until` DATETIME(3) NULL,
  `last_http_status` INT NOT NULL DEFAULT 0,
  `last_error` VARCHAR(480) NOT NULL DEFAULT '',
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  `finished_at` DATETIME(3) NULL,
  PRIMARY KEY (`id`),
  KEY `idx_webhook_jobs_due` (`status`, `next_attempt_at`),
  KEY `idx_webhook_jobs_workspace` (`workspace_id`, `created_at`),
  KEY `idx_webhook_jobs_webhook` (`webhook_id`, `created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
