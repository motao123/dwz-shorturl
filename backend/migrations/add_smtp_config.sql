-- migrate: after add_site_seo_config.sql
-- add_smtp_config.sql
-- 邮件推送（SMTP）默认配置：后台「系统配置 → 邮件推送」可直接维护，保存后即时生效，
-- 优先于部署环境的 SMTP_* 环境变量 / config.yaml 静态配置。
-- 密码字段留空在这里，由管理员在后台填写（接口回显为掩码，写回掩码不会覆盖真值）。
-- INSERT IGNORE：不覆盖已经配置好的值。

INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('smtp.enabled',   'true',  'bool',   '邮件推送总开关：关闭后验证、找回密码、到期提醒与举报结果通知均不再发信', 0),
('smtp.host',      '',      'string', 'SMTP 服务器地址（如 smtp.exmail.qq.com）', 0),
('smtp.port',      '465',   'int',    'SMTP 端口（SSL 通常 465，STARTTLS 通常 587）', 0),
('smtp.ssl',       'true',  'bool',   '使用 SSL/TLS 加密连接（465 端口需开启；587 端口通常关闭后自动 STARTTLS）', 0),
('smtp.user',      '',      'string', '发信邮箱账号（同时作为 SMTP 登录用户名）', 0),
('smtp.password',  '',      'string', '发信邮箱密码或客户端授权码（保存后仅显示掩码）', 0),
('smtp.from',      '',      'string', '发件人邮箱地址（留空沿用发信账号）', 0),
('smtp.from_name', '短网址', 'string', '发件人显示名称', 0);
