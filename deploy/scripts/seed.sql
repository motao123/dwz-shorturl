-- Seed data for dwz-admin
-- Initial roles, permissions and system configs ONLY.
--
-- This file deliberately creates NO user account. A seeded administrator row
-- either ships a public placeholder hash (a broken login for everyone who runs
-- the seed) or a real hash (a credential committed to a public repository).
-- Create the first administrator explicitly instead:
--     go run ./cmd/createadmin --username admin --password '<your-password>'
-- (the Go init image cmd/initdb does the same on the single-DB compose path.)

USE dwz_admin;

-- Permissions
INSERT INTO permissions (resource, action, description) VALUES
('short_urls', 'read', '查看短链列表'),
('short_urls', 'create', '创建短链'),
('short_urls', 'update', '编辑短链'),
('short_urls', 'delete', '删除短链'),
('short_urls', 'export', '导出短链'),
('stats', 'read', '查看统计数据'),
('stats', 'export', '导出统计数据'),
('stats', 'update', '执行运维任务（清理/补分区）'),
('users', 'read', '查看用户列表'),
('users', 'create', '创建用户'),
('users', 'update', '编辑用户'),
('users', 'delete', '删除用户'),
('users', 'assign_roles', '分配角色'),
('roles', 'read', '查看角色列表'),
('roles', 'create', '创建角色'),
('roles', 'update', '编辑角色'),
('roles', 'delete', '删除角色'),
('configs', 'read', '查看系统配置'),
('configs', 'update', '修改系统配置'),
('audit', 'read', '查看审计日志'),
('api_keys', 'read', '查看API密钥'),
('api_keys', 'create', '创建API密钥'),
('api_keys', 'revoke', '吊销API密钥');

-- Roles
INSERT INTO roles (name, display_name, description, is_system) VALUES
('super_admin', '超级管理员', '拥有所有权限，不可删除', 1),
('admin', '管理员', '日常运营管理', 1),
('operator', '运营', '短链管理与统计查看', 1),
('viewer', '观察者', '只读权限', 1);

-- super_admin gets all permissions
INSERT INTO role_permissions (role_id, permission_id)
SELECT 1, id FROM permissions;

-- admin gets all except user delete and role delete
INSERT INTO role_permissions (role_id, permission_id)
SELECT 2, id FROM permissions
WHERE NOT (resource = 'users' AND action = 'delete')
  AND NOT (resource = 'roles' AND action = 'delete');

-- operator gets short_urls CRUD + stats read
INSERT INTO role_permissions (role_id, permission_id)
SELECT 3, id FROM permissions
WHERE (resource = 'short_urls')
   OR (resource = 'stats' AND action = 'read');

-- viewer gets all read permissions
INSERT INTO role_permissions (role_id, permission_id)
SELECT 4, id FROM permissions
WHERE action = 'read';

-- No administrator is seeded here. Run cmd/createadmin (or the cmd/initdb init image)
-- with a password you choose; it assigns the super_admin role to the account it
-- creates. See the header of this file for the exact command.

-- Default system configs
INSERT INTO system_configs (config_key, config_value, value_type, description, is_public) VALUES
('rate_limit.single_max', '20', 'int', '单条API每窗口最大请求数', 0),
('rate_limit.single_window', '60', 'int', '单条API限流窗口(秒)', 0),
('rate_limit.batch_max', '100', 'int', '批量API每窗口最大cost', 0),
('rate_limit.batch_window', '60', 'int', '批量API限流窗口(秒)', 0),
('short_url.max_custom_length', '8', 'int', '自定义短码最大长度', 0),
('short_url.min_custom_length', '6', 'int', '自定义短码最小长度', 0),
('short_url.allowed_expire_days', '[0,1,7,30,365]', 'json', '允许的有效期天数', 0),
('short_url.cache_ttl', '3600', 'int', 'Redis缓存TTL(秒)', 0),
('ssrf.enabled', 'true', 'bool', '是否启用SSRF防护', 0),
('stats.click_log_retention_days', '90', 'int', '点击日志保留天数', 0),
('site.name', 'DWZ 短网址', 'string', '站点名称（用于分享卡片站点名与结构化数据）', 1),
-- site.public_base_url 故意留空：种子数据里写上游维护者的域名，等于让每个新装
-- 实例默认把自己的短链指向别人的站点（#20）。部署后请在后台「系统配置」里填自己的域。
('site.public_base_url', '', 'string', '短链公开基础URL（部署后必须填写自己的域名）', 1),
('site.icp', '', 'string', 'ICP 备案号（如 陕ICP备xxxxxxxx号；留空则页脚不显示备案行）', 1),
('site.police_icp', '', 'string', '公安备案号（选填）', 1),
('site.contact_email', '', 'string', '联系/举报邮箱（页脚展示 mailto 链接，选填）', 1),
('site.copyright', '© 2020–2026 DWZ ShortURL', 'string', '页脚版权文案', 1),
('seo.title', 'DWZ 短网址 - 自托管链接管理与归因平台', 'string', '首页 title（同时用于 og:title / twitter:title 缺省值）', 1),
('seo.description', '面向国内团队的自托管链接管理与归因平台：短链生成、条件分流与 A/B、转化归因、二维码物料、个人主页、团队工作区与单点登录，一条命令私有化部署。', 'string', '首页描述（meta description / og:description / 结构化数据）', 1),
('seo.keywords', '短链接,短网址,自托管短链,链接管理,链接归因,短链平台,条件跳转,二维码生成,个人主页,网址缩短,营销短链,私有化部署', 'string', '首页关键词（meta keywords）', 1),
('seo.og_title', '', 'string', '分享标题（OG/Twitter，留空沿用 seo.title）', 1),
('seo.og_description', '', 'string', '分享描述（OG/Twitter，留空沿用 seo.description）', 1),
('seo.og_image', '/assets/og-cover.png', 'string', '分享卡片图片 URL 或站内路径（建议 1200×630）', 1),
('seo.robots', 'index, follow, max-image-preview:large', 'string', '首页 robots 指令', 1),
('seo.twitter_card', 'summary_large_image', 'string', 'Twitter Card 类型', 1),
('seo.baidu_verify', '', 'string', '百度站长验证 content 值（完整 codeva- 串）', 1),
('seo.google_verify', '', 'string', 'Google Search Console 验证 content 值', 1),
('seo.bing_verify', '', 'string', 'Bing Webmaster 验证 content 值', 1),
('seo.baidu_tongji_id', '', 'string', '百度统计 ID（留空不加载）', 1),
('seo.ga_id', '', 'string', 'Google Analytics Measurement ID（如 G-XXXXXXX）', 1),
('smtp.enabled', 'true', 'bool', '邮件推送总开关：关闭后验证、找回密码、到期提醒与举报结果通知均不再发信', 0),
('smtp.host', '', 'string', 'SMTP 服务器地址（如 smtp.exmail.qq.com）', 0),
('smtp.port', '465', 'int', 'SMTP 端口（SSL 通常 465，STARTTLS 通常 587）', 0),
('smtp.ssl', 'true', 'bool', '使用 SSL/TLS 加密连接（465 端口需开启；587 端口通常关闭后自动 STARTTLS）', 0),
('smtp.user', '', 'string', '发信邮箱账号（同时作为 SMTP 登录用户名）', 0),
('smtp.password', '', 'string', '发信邮箱密码或客户端授权码（保存后仅显示掩码）', 0),
('smtp.from', '', 'string', '发件人邮箱地址（留空沿用发信账号）', 0),
('smtp.from_name', '短网址', 'string', '发件人显示名称', 0),
('security.admin_require_2fa', 'false', 'bool', '强制管理员两步验证：开启后未绑定动态口令的管理员账号无法登录', 0);
