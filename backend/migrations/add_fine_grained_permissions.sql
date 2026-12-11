-- migrate: after seed_builtin_role_permissions.sql
-- add_fine_grained_permissions.sql
-- 拆分此前被复用的 RBAC 资源，让运营可以按职能独立授权：
--   webhooks  ← 原 api_keys（给 Webhook 权限不得不同时给 API Key 权限）
--   violations ← 原 audit（审核违规不得不同时给审计日志读权限）
--   members   ← 原 users（管理注册会员不得不同时给后台用户管理权限）
--   monitor   ← 原 stats（看系统监控不得不同时给统计权限）
--
-- 只新增不删除：旧资源权限保留，存量角色的既有授权不受影响；新权限按旧资源的
-- 授权范围镜像授予内置角色，避免升级后这些页面对所有非超管角色突然 403。

INSERT INTO `permissions` (`resource`, `action`, `description`) VALUES
('webhooks',   'create', 'Create webhooks'),
('webhooks',   'read',   'View webhooks and deliveries'),
('webhooks',   'revoke', 'Delete webhooks and retry deliveries'),
('violations', 'read',   'View violation review queue'),
('violations', 'update', 'Mark violations reviewed'),
('violations', 'delete', 'Delete violation reports'),
('members',    'read',   'View registered members'),
('members',    'update', 'Edit registered members'),
('members',    'delete', 'Delete registered members'),
('monitor',    'read',   'View system health'),
('monitor',    'update', 'Trigger maintenance tasks')
ON DUPLICATE KEY UPDATE `description` = VALUES(`description`);

-- super_admin（中间件本身短路，这里补齐是为了让权限树在 UI 上完整显示）
INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT r.`id`, p.`id` FROM `roles` r
JOIN `permissions` p ON p.`resource` IN ('webhooks', 'violations', 'members', 'monitor')
WHERE r.`name` = 'super_admin'
ON DUPLICATE KEY UPDATE `role_id` = `role_id`;

-- admin：与旧资源上的授权范围一致（webhooks 全量、违规读写、会员全量、监控读写）
INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT r.`id`, p.`id` FROM `roles` r
JOIN `permissions` p ON (
     (p.`resource` = 'webhooks'   AND p.`action` IN ('create', 'read', 'revoke'))
  OR (p.`resource` = 'violations' AND p.`action` IN ('read', 'update'))
  OR (p.`resource` = 'members'    AND p.`action` IN ('read', 'update', 'delete'))
  OR (p.`resource` = 'monitor'    AND p.`action` IN ('read', 'update'))
)
WHERE r.`name` = 'admin'
ON DUPLICATE KEY UPDATE `role_id` = `role_id`;

-- operator：违规审核读写 + 监控只读
INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT r.`id`, p.`id` FROM `roles` r
JOIN `permissions` p ON (
     (p.`resource` = 'violations' AND p.`action` IN ('read', 'update'))
  OR (p.`resource` = 'monitor'    AND p.`action` IN ('read'))
)
WHERE r.`name` = 'operator'
ON DUPLICATE KEY UPDATE `role_id` = `role_id`;

-- viewer：全部只读
INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT r.`id`, p.`id` FROM `roles` r
JOIN `permissions` p ON p.`resource` IN ('webhooks', 'violations', 'members', 'monitor')
  AND p.`action` = 'read'
WHERE r.`name` = 'viewer'
ON DUPLICATE KEY UPDATE `role_id` = `role_id`;

-- 旧资源里被替换掉的两个动作现在没有任何路由校验，留着就是 UI 上"勾了不起作用"
-- 的死权限（与 stats.export 同一种问题）。存量库在这里一并清掉。
DELETE rp FROM `role_permissions` rp
JOIN `permissions` p ON p.`id` = rp.`permission_id`
WHERE (p.`resource` = 'stats' AND p.`action` = 'update')
   OR (p.`resource` = 'audit' AND p.`action` = 'update');

DELETE FROM `permissions`
WHERE (`resource` = 'stats' AND `action` = 'update')
   OR (`resource` = 'audit' AND `action` = 'update');
