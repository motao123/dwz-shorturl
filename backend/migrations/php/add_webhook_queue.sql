-- migrate: after php/add_violation_reviews.sql
--
-- 由统一迁移入口执行（连接默认库 = 公共库），不再包含 `USE <库名>`。
-- 异步 webhook 投递队列。
--
-- 背景：旧 PHP 跳转热路径（do.php）原先同步 curl 所有订阅者，最坏阻塞约 11s
-- （3 次重试 + 退避）。即使已把超时压到毫秒级，仍占用请求生命周期；在非
-- FastCGI SAPI 下会直接拖慢用户跳转。
--
-- 旧 PHP 前台改为只做一次 INSERT 入队（O(1)，无网络），由 worker 负责投递；
-- v1.29 单栈化后 Go 后端改用 webhook_jobs 持久化队列，本表仅为兼容历史库保留。
-- 投递结果仍写入 webhook_deliveries，保持后台可见性不变。
CREATE TABLE IF NOT EXISTS `webhook_queue` (
  `id`          BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  `webhook_id`  BIGINT UNSIGNED NOT NULL,
  `event`       VARCHAR(32)  NOT NULL,
  `payload`     LONGTEXT     NOT NULL COMMENT 'JSON payload (LONGTEXT, not JSON, so MySQL 5.7 / MariaDB accept a DEFAULT-free insert with zero migration risk)',
  `attempts`    INT          NOT NULL DEFAULT 0,
  `max_attempts` INT         NOT NULL DEFAULT 3,
  `next_retry_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `locked_at`   DATETIME(3)  NULL,
  `status`      TINYINT      NOT NULL DEFAULT 0 COMMENT '0=pending,1=success,2=failed',
  `last_error`  VARCHAR(255) NULL,
  `created_at`  DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at`  DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  KEY `idx_pending` (`status`, `next_retry_at`),
  KEY `idx_webhook` (`webhook_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
