-- migrate: after add_smtp_config.sql
-- add_admin_require_2fa.sql
-- 管理端强制两步验证策略：默认关闭，不影响存量部署；开启后未绑定 TOTP 的管理员
-- 无法仅凭密码登录，且禁止在策略开启期间解绑动态口令。

INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('security.admin_require_2fa', 'false', 'bool', '强制管理员两步验证：开启后未绑定动态口令的管理员账号无法登录，开启前当前管理员需先完成绑定', 0);
