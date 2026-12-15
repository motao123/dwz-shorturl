-- migrate: after drop_unused_stats_export_permission.sql
-- drop_stats_hourly.sql
--
-- 删掉 `stats_hourly` 表与 `analytics.stats_hourly_retention_days` 配置项。
--
-- 背景：cron 每 10 分钟把点击明细聚合成小时缓存写进这张表、每天夜里按保留期
-- 清理它，但全仓没有任何查询读过它 —— 仪表盘与统计页全部直接查 `click_logs`
-- 聚合（见 backend/internal/service/stats.go）。留着的后果是每台部署持续产生
-- 无用的写入与磁盘占用，同时给运维一个「已经在优化报表」的错觉。
--
-- 两个任务（aggregate_stats / cleanup_stats）已从 CronService 与后台任务列表移除，
-- 这里只负责把已经建出来的表与配置行清掉。
--
-- 幂等：DROP TABLE IF EXISTS 与按主键 DELETE 都可重复执行。

DROP TABLE IF EXISTS `stats_hourly`;

DELETE FROM `system_configs`
WHERE `config_key` = 'analytics.stats_hourly_retention_days';
