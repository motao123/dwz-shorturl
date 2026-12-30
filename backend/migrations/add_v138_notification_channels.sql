-- migrate: after add_v134_sms_hardening.sql
--
-- v1.38 通知设置：后台可视化维护告警通知渠道（企业微信/钉钉/飞书群机器人、
-- Telegram、WxPusher、自定义 Webhook）。
-- 渠道配置（含 Webhook URL/Token/Header 等敏感字段）以 AES-256-GCM 密文存于
-- config_enc，密钥由部署的 jwt.member_secret 派生；凭证不落明文、不进审计。
-- 使用 IF NOT EXISTS，重复执行安全；不影响既有数据。
CREATE TABLE IF NOT EXISTS `notification_channels` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `name` varchar(64) NOT NULL,
  `type` varchar(32) NOT NULL,
  `enabled` tinyint(1) NOT NULL DEFAULT 1,
  `config_enc` text NOT NULL,
  `created_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  KEY `idx_notification_channels_type` (`type`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
