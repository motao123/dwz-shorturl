-- migrate: after add_ops_config_catalog.sql
-- add_site_seo_config.sql
-- 站点信息与 SEO 默认配置：is_public=1 供 Go 首页渲染（/、/index.php）直接读取并写入
-- 首页 title/description/keywords/OG/Twitter/结构化数据/验证码/统计与页脚备案信息。
-- INSERT IGNORE：不覆盖管理员已经保存过的值。

INSERT IGNORE INTO `system_configs` (`config_key`, `config_value`, `value_type`, `description`, `is_public`) VALUES
('site.name',              'DWZ 短网址', 'string', '站点名称（用于分享卡片站点名与结构化数据）', 1),
('site.icp',               '', 'string', 'ICP 备案号（如 陕ICP备xxxxxxxx号；填官网备案号，留空则页脚不显示备案行）', 1),
('site.police_icp',        '', 'string', '公安备案号（如 陕公网安备xxxxxxxxxxxxxx号，选填）', 1),
('site.contact_email',     '', 'string', '联系/举报邮箱（页脚展示 mailto 链接，选填）', 1),
('site.copyright',         '© 2020–2026 DWZ ShortURL', 'string', '页脚版权文案', 1),
('seo.title',              'DWZ 短网址 - 自托管链接管理与归因平台', 'string', '首页 title（同时用于 og:title / twitter:title 缺省值）', 1),
('seo.description',        '面向国内团队的自托管链接管理与归因平台：短链生成、条件分流与 A/B、转化归因、二维码物料、个人主页、团队工作区与单点登录，一条命令私有化部署。', 'string', '首页描述（meta description / og:description / 结构化数据）', 1),
('seo.keywords',           '短链接,短网址,自托管短链,链接管理,链接归因,短链平台,条件跳转,二维码生成,个人主页,网址缩短,营销短链,私有化部署', 'string', '首页关键词（meta keywords）', 1),
('seo.og_title',           '', 'string', '分享标题（OG/Twitter，留空沿用 seo.title）', 1),
('seo.og_description',     '', 'string', '分享描述（OG/Twitter，留空沿用 seo.description）', 1),
('seo.og_image',           '/assets/og-cover.png', 'string', '分享卡片图片 URL 或站内路径（建议 1200×630）', 1),
('seo.robots',             'index, follow, max-image-preview:large', 'string', '首页 robots 指令（如 index, follow 或 noindex, nofollow）', 1),
('seo.twitter_card',       'summary_large_image', 'string', 'Twitter Card 类型（summary_large_image / summary）', 1),
('seo.baidu_verify',       '', 'string', '百度站长验证 content 值（完整 codeva- 串，留空不输出）', 1),
('seo.google_verify',      '', 'string', 'Google Search Console 验证 content 值（留空不输出）', 1),
('seo.bing_verify',        '', 'string', 'Bing Webmaster 验证 content 值（留空不输出）', 1),
('seo.baidu_tongji_id',    '', 'string', '百度统计 ID（留空不加载统计脚本）', 1),
('seo.ga_id',              '', 'string', 'Google Analytics Measurement ID（如 G-XXXXXXX，留空不加载）', 1);
