-- migrate: after add_growth_features.sql
-- add_v120_features.sql
-- 收尾增强（v1.20）：
--   1) short_urls.is_demo：演示数据标记。「一键生成示例短链」写入 is_demo=1，
--      清理接口只删除当前工作区的演示数据，不影响真实短链。
--   2) report_schedules：定时邮件报表（日/周/月），由 cron 到期生成概览 + 趋势 +
--      Top 链接邮件并通过既有邮件 outbox 投递。
--   3) utm_presets：工作区级 UTM 预设模板（来源/渠道/活动/术语/内容），
--      短链表单 UTM 构建器可一键套用。
--   4) og_images：短链 Open Graph 自定义预览图片的本地上传存储（小体积 BLOB），
--      通过 /public/og-images/:token 公网只读提供；未被任何短链引用且超过 24 小时
--      的图片由 cron 清理。

SET @c = (SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'short_urls' AND COLUMN_NAME = 'is_demo');
SET @sql = IF(@c = 0,
  'ALTER TABLE short_urls ADD COLUMN is_demo TINYINT(1) NOT NULL DEFAULT 0 AFTER og_image',
  'SELECT 1');
PREPARE stmt FROM @sql; EXECUTE stmt; DEALLOCATE PREPARE stmt;

CREATE TABLE IF NOT EXISTS `report_schedules` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `workspace_id` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `name` VARCHAR(64) NOT NULL,
  `frequency` VARCHAR(16) NOT NULL DEFAULT 'weekly',
  `recipients` VARCHAR(1024) NOT NULL,
  `enabled` TINYINT(1) NOT NULL DEFAULT 1,
  `last_run_at` DATETIME(3) NULL,
  `last_status` VARCHAR(255) NOT NULL DEFAULT '',
  `next_run_at` DATETIME(3) NOT NULL,
  `created_by` BIGINT UNSIGNED NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  KEY `idx_report_schedules_due` (`enabled`, `next_run_at`),
  KEY `idx_report_schedules_workspace` (`workspace_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `utm_presets` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `workspace_id` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `name` VARCHAR(64) NOT NULL,
  `source` VARCHAR(128) NOT NULL DEFAULT '',
  `medium` VARCHAR(128) NOT NULL DEFAULT '',
  `campaign` VARCHAR(128) NOT NULL DEFAULT '',
  `term` VARCHAR(128) NOT NULL DEFAULT '',
  `content` VARCHAR(128) NOT NULL DEFAULT '',
  `created_by` BIGINT UNSIGNED NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_utm_presets_workspace_name` (`workspace_id`, `name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `og_images` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `workspace_id` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `token` VARCHAR(48) NOT NULL,
  `mime` VARCHAR(32) NOT NULL,
  `size_bytes` INT UNSIGNED NOT NULL DEFAULT 0,
  `data` MEDIUMBLOB NOT NULL,
  `created_by` BIGINT UNSIGNED NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_og_images_token` (`token`),
  KEY `idx_og_images_workspace` (`workspace_id`, `created_at`),
  KEY `idx_og_images_created` (`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
