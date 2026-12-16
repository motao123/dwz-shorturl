-- migrate: after add_fine_grained_permissions.sql
-- add_api_key_webhook_update_permissions.sql
-- F8：API Key / Webhook 的「更新类」操作此前复用 create 权限点，粒度过粗：
-- 只被授予「创建」的角色也能轮换密钥、改 IP 白名单、重放投递、重发密钥。
-- 这里新增 update 动作，并把路由改绑到它；内置角色按原有授权范围镜像授予
-- （admin 原来就有 create，等价于能干这些事，升级后行为不变），
-- operator / viewer 依旧拿不到。

INSERT INTO `permissions` (`resource`, `action`, `description`) VALUES
('api_keys', 'update', 'Rotate API keys and edit their IP allow-list'),
('webhooks', 'update', 'Test, retry and rotate secrets of webhooks')
ON DUPLICATE KEY UPDATE `description` = VALUES(`description`);

-- super_admin（中间件短路，这里补齐只为权限树完整）
INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT r.`id`, p.`id` FROM `roles` r
JOIN `permissions` p ON (
     (p.`resource` = 'api_keys' AND p.`action` = 'update')
  OR (p.`resource` = 'webhooks' AND p.`action` = 'update')
)
WHERE r.`name` = 'super_admin'
ON DUPLICATE KEY UPDATE `role_id` = `role_id`;

-- admin：原先靠 create 就能轮换/重发，升级后保持同等能力
INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT r.`id`, p.`id` FROM `roles` r
JOIN `permissions` p ON (
     (p.`resource` = 'api_keys' AND p.`action` = 'update')
  OR (p.`resource` = 'webhooks' AND p.`action` = 'update')
)
WHERE r.`name` = 'admin'
ON DUPLICATE KEY UPDATE `role_id` = `role_id`;
