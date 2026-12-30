-- migrate: after add_v139_utm_attribution.sql
--
-- v1.40 链接多标签：工作区级标签（tags）+ 链接与标签多对多（short_url_tags）。
-- 每条短链可挂多个标签（最多 20 个），标签可在工作区内创建、改名、删除，并按标签筛选/批量打标。
-- 不修改 short_urls（RANGE 分区表）结构；关联表不加外键，删除链接/标签时由应用层清理。
-- 使用 IF NOT EXISTS，重复执行安全；不影响既有数据（旧短链初始无标签）。
CREATE TABLE IF NOT EXISTS `tags` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `workspace_id` bigint unsigned NOT NULL DEFAULT 1,
  `name` varchar(32) NOT NULL,
  `color` varchar(16) NOT NULL DEFAULT '',
  `created_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_tags_workspace_name` (`workspace_id`, `name`),
  KEY `idx_tags_workspace` (`workspace_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `short_url_tags` (
  `short_url_id` bigint unsigned NOT NULL,
  `tag_id` bigint unsigned NOT NULL,
  `created_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`short_url_id`, `tag_id`),
  KEY `idx_short_url_tags_tag` (`tag_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
