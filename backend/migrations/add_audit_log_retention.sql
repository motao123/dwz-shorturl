-- migrate: after add_stats_export_permission.sql
-- add_audit_log_retention.sql
-- 审计日志此前没有清理任务，长期运行会无限增长。保留期比统计明细更长（180 天），
-- 因为审计记录是证据；管理员可在「系统配置」页调整。INSERT IGNORE 保证重跑不覆盖
-- 管理员已改过的值。

INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`)
VALUES ('analytics.audit_log_retention_days', '180', 'int', '审计日志保留天数：夜间清理任务删除更早的记录（1-3650）', 0);
