-- migrate: after add_fine_grained_permissions.sql
-- add_stats_export_permission.sql
-- v1.0.0 移除了 stats.export，理由是"没有任何接口校验它"。现在 /admin/api/stats/export
-- 已真正实现并按此权限校验，重新加回这条权限并授予所有具备 stats.read 的内置角色，
-- 否则升级后该导出按钮对所有非超管都不可用。

INSERT INTO `permissions` (`resource`, `action`, `description`)
VALUES ('stats', 'export', 'Export analytics as CSV')
ON DUPLICATE KEY UPDATE `description` = VALUES(`description`);

INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT DISTINCT rp.`role_id`, p.`id`
FROM `role_permissions` rp
JOIN `permissions` granted ON granted.`id` = rp.`permission_id`
JOIN `permissions` p ON p.`resource` = 'stats' AND p.`action` = 'export'
WHERE granted.`resource` = 'stats' AND granted.`action` = 'read'
ON DUPLICATE KEY UPDATE `role_id` = VALUES(`role_id`);

-- super_admin 的中间件短路不依赖 role_permissions，但权限树需要这一行才能显示勾选。
INSERT INTO `role_permissions` (`role_id`, `permission_id`)
SELECT r.`id`, p.`id` FROM `roles` r
JOIN `permissions` p ON p.`resource` = 'stats' AND p.`action` = 'export'
WHERE r.`name` = 'super_admin'
ON DUPLICATE KEY UPDATE `role_id` = `role_id`;
