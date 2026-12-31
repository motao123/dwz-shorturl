# 更新日志

遵循 [SemVer](https://semver.org/lang/zh-CN/)。**只发布 tag**，`master` 不是发布渠道。
安全修复的披露方式见 [SECURITY.md](SECURITY.md)：按能力分组说明，不逐条列出可利用路径。

## v1.41.0 — 2026-12-31

**失效短链兜底重定向（参考 Shlink special redirects）**

- **域名兜底配置**：`domains` 新增 `fallback_invalid_url`（未知/畸形短码）、`fallback_expired_url`（已过期）、`fallback_exhausted_url`（访问次数耗尽）三列；`POST /admin/api/domains` 与 `PUT /admin/api/domains/{id}` 支持这三个字段（≤2048 字符、仅 http/https、不含账号密码；更新三态：省略不变 / 空串清除 / 非空替换；局部更新合并且校验失败整体不落库），域名列表/详情返回同名字段。管理台「添加/编辑域名」弹窗新增「失效兜底跳转」分区（含前端地址校验），域名列表展示已配置兜底摘要（如「兜底：无效码 / 过期」）。
- **跳转兜底**：未知名/畸形短码按请求 `Host`（忽略大小写与端口）匹配域名兜底，绑定域名的短链（`DomainID`）使用所属域名配置；命中后 302 跳转并带 `no-store` / `noindex` 隐私响应头，且不计点击。已停用、尚未生效、密码未验证、非法目标等原有门禁保持原错误页不触发兜底；留空或地址被篡改为非 http/https 时回落到默认 404/410。
- **缓存与兼容**：短链缓存补齐 `DomainID` 快照，避免缓存命中丢失域名归属；迁移 `add_v141_special_redirects.sql`（`schema_migrations` 61 条，幂等、不改存量数据）。OpenAPI 234 路径 / 293 操作（域名请求体新增三个字段）。
- **修复**：修正分区场景测试 `TestEndToEndScenario` 在月末日期（如 12 月 31 日）因 `time.AddDate` 溢出导致 `pname(now.AddDate(0,-1,0))` 与当月重名而失败的问题（改用月初锚定的 `pnameAhead`）。
- **测试与文档**：新增 `handler/redirect_fallback.go`、`handler/redirect_fallback_test.go`、`handler/domain_fallback_test.go`、`service/domain_fallback_test.go`、`tests/integration/v141_test.py`（接入 `deploy/e2e.sh`），浏览器回归补充域名兜底表单与请求断言（338 项全过）；`deploy/selfcheck.sh` 关键迁移 32/32 并新增域名兜底列检查；同步 README / README.en / ROADMAP / PRODUCT-STRATEGY / api.html / api.en.html。

## v1.40.0 — 2026-12-30

**链接多标签：工作区标签池 + 短链多对多、批量打标、标签筛选与标签管理（参考 Shlink / Dub）**

- **背景**：v1.39 调研把「链接多标签」列为下一项优先改进；本版把现有单值分组/会员分组字符串之外的标签能力补齐为可复用的工作区标签体系，同时保留原有 `category_id` 与 `group_name` 语义不变。
- **数据模型与迁移**：新增 `add_v140_link_tags.sql`（锚定 `add_v139_utm_attribution.sql`，`schema_migrations` 60 条）：`tags`（`workspace_id`、`name` 工作区内唯一、CSP 安全调色板 `color`、时间戳）与 `short_url_tags`（`short_url_id + tag_id` 复合主键、`tag_id` 索引）。不改动 RANGE 分区的 `short_urls`、不加外键；删标签只解除关联、不删短链，重复执行安全，历史短链初始无标签。
- **容量与校验**：标签名 trim 后 1–32 字符、不允许控制字符；工作区最多 200 个标签；每条短链最多 20 个标签；单次批量最多 200 条短链、添加/移除标签各最多 20 个且不可交集；颜色仅接受 `blue/green/orange/red/purple/cyan/pink/gray` 或空（前端以 CSS class 渲染，避免内联样式触发严格 CSP）。
- **API（管理台）**：新增 `GET/POST /admin/api/tags`、`PUT/DELETE /admin/api/tags/:id`、`POST /admin/api/short-urls/batch-tags`；创建/编辑短链支持 `tag_ids`（编辑三态：省略不改、空数组清空）；列表与导出支持 `tag_ids`（逗号分隔，多标签 AND）。标签读取复用 `short_urls.read`、维护复用 `short_urls.update`；写操作记审计 `tag_create/tag_update/tag_delete/short_url_batch_tags`。
- **API（会员端）**：新增 `GET/POST /member/api/tags`、`POST /member/api/links/batch-tags`；会员创建/编辑本人短链支持 `tag_ids`、列表支持 `tag_ids` 筛选。会员可在默认工作区标签池新建标签并给本人短链打标，但不能改名/删除共享标签；跨会员短链批量操作返回 404，不泄露归属。
- **短链响应与导出**：管理台/会员端列表、详情、创建、编辑、恢复等路径统一水合 `tags: [{id,name,color}]`；工作区隔离与软删除链接不计入标签关联数；管理台与会员端 CSV 导出末尾新增 `tags` 列（分号分隔，公式注入防护沿用统一实现）。
- **前端**：新增共享 `TagSelect`（多选/可输入即时新建/重名复用）、`TagChip`（调色板胶囊）与 `TagManagerDialog`（新建、改名/改色、删除与关联数展示）；管理台短链列表新增标签胶囊、更多筛选中的标签筛选、批量打标签、页头更多里的「标签管理」，新建/编辑表单支持标签；会员端创建/编辑表单、短链列表、批量操作与筛选接入标签。管理台新文案补齐英文词典，会员端补齐公共英文词典。
- **测试与门禁**：新增 Go 测试覆盖标签 CRUD/校验、创建/编辑/筛选/水合/工作区隔离、批量增删与 20 个上限、会员归属校验、CSV 标签列、管理员/会员 handler 端到端、路由匿名 401、迁移发现/顺序/内容、OpenAPI 标签端点与请求字段；`go test ./...`、`go vet ./...`、staticcheck、gofmt、前端 137 项单测/build/lint/format、全量浏览器回归 **334 项（0 失败、0 控制台错误）**（含管理台标签管理/筛选/批量打标/表单与会员端创建/筛选/批量断言、中英文、移动端、严格 CSP 与 axe 无障碍检查）、版本/API 产物/文档/脚本门禁通过；`deploy/selfcheck.sh` 关键迁移 31/31、新增 `tags/short_url_tags` 表检查；OpenAPI 234 路径 / 293 操作。
- **未纳入本版（后续借鉴项）**：Shlink 式按域名配置的失效短链兜底重定向（过期/耗尽/未知码，默认关闭）；Dub 式转化事件 `Idempotency-Key` 防重；标签专属分析、二维码扫码归因、UTM 的会员端/公开只读 API/CSV 导出；邮件 HTTP API 与导入续跑等依赖外部凭据或更大改造的项。
- **生产上线与验证（2026-12-30）**：PR #98 的 7 项 CI 全绿后 squash 合并 master `1e80e61`；annotated tag `v1.40.0`（对象 `b53500e` → commit `1e80e61`），三远端同步；`release-pipeline` run `52733970300` 成功，GitHub Release `2026-12-30T10:55:39Z`。升级前备份 DB（29,980B）/部署（18,601B）/监控配置（21,551B）与 `.env`；`init` 退出 0 并应用 `add_v140_link_tags.sql`，`schema_migrations=60`、`tags/short_url_tags` 表存在、UTM 5 列仍在；`/openapi.json` 1.40.0 / 234 路径 / 293 操作；`/admin/api/tags` 与 `/admin/api/short-urls/batch-tags` 未认证 401；升级前后 `member_secret` 哈希一致（未轮换），网关 `source=remote, channels=1`。以本机管理员会话完成真实标签 API 冒烟：创建两个标签与带标签短链 → 按标签筛选与关联数 → 批量添加 + 双标签 AND 筛选 → 标签改名同步到链接 → 删除标签仅解除关联且短链保留；随后清理临时标签/短链（`tags=0`、`short_url_tags=0`、`smoke_links=0`，审计保留）。完整记录见生产 `UPGRADE-NOTES.md`。

## v1.39.1 — 2026-12-30

**修复：未固定 `APP_SECRET_KEY` 时 `init` 每次重建都会轮换 JWT/会员密钥，导致会话、成员 TOTP、通知渠道密文与告警网关令牌失效**

- **根因**：旧部署 `.env` 中 `APP_SECRET_KEY` 为空（源码时代遗留）。`initdb` 在变量缺失时每次执行都随机生成新密钥并覆盖共享 `config.yaml` 的 `jwt.secret` / `jwt.member_secret`；升级 v1.39.0 后，已固定的告警网关令牌（由旧 `member_secret` 派生）被后台 401 拒绝，网关回退到缓存；同时 v1.38 创建的通知渠道 `config_enc`（旧密钥加密）无法解密。检查确认生产管理员/会员均未启用 TOTP，无 TOTP 锁死；通知渠道可用网关缓存中的明文快照恢复。
- **代码修复**：`cmd/initdb` 在 `APP_SECRET_KEY` 未提供时读取现有 `config.yaml` 的 `jwt.member_secret`（回退 `jwt.secret`）并沿用，仅在首次安装、配置不存在或现有值是不可用占位符时随机生成；显式提供 `APP_SECRET_KEY` 仍优先（支持有意的密钥轮换）。`.env.example`、README / README.en、OPERATIONS-RUNBOOK 2.3 补充固定密钥与升级前检查说明。
- **生产处置（2026-12-30）**：将当前 `member_secret` 写入生产 `.env` 的 `APP_SECRET_KEY`（root 600；备份 `.env.bak-pre-secretpin-20261230-165308`）；用网关缓存中的明文快照重新加密通知渠道「测试」；按当前密钥刷新 `/data/dwz/monitoring/alert_gateway.env` 令牌并重启网关。修复后 `GET /admin/api/notification-channels/gateway-config` 返回 200/code=0/channels=1，网关 `/health` 回到 `source=remote, channels=1`。**旧密钥不可恢复，升级前已签发的管理员/会员会话与密码保护短链 Cookie 已失效，需要重新登录；无 TOTP 账号受影响；通知渠道已恢复可用。**
- **测试**：`cmd/initdb` 新增现有密钥沿用（含 `jwt.member_secret` 优先、回退 `jwt.secret`、单双引号/注释/缺失场景）、占位值不沿用与显式 `APP_SECRET_KEY` 覆盖测试；Go test/vet/staticcheck、前端 137 项单测/build/lint/format、全量浏览器回归 320 项、API/产物/文档/版本门禁与 CI 通过。无数据库迁移（`schema_migrations` 仍 59）；`v1.39.0` tag 不移动。
- **生产 v1.39.0 上线记录**：迁移 `add_v139_utm_attribution.sql` 已应用（`schema_migrations=59`、`click_logs` 5 个 UTM 列存在）；`/openapi.json` 1.39.0 / 229 路径 / 285 操作；临时短链经真实 `/r/<code>` 跳转验证 `utm_source/medium/campaign/term/content` 全部写入 `click_logs`（`is_bot=0`、clicks+1），随后清理临时链接与点击；`/admin/api/stats/utm` 未认证 401、`/admin/stats` 页面 200。相关事件与恢复步骤记录于生产 `UPGRADE-NOTES.md`。

## v1.39.0 — 2026-12-30

**UTM 投放分析：把 UTM 构建器接上点击与转化归因复盘（参考 Dub / Umami）**

- **背景与选型**：对照 Shlink、Dub、Kutt、YOURLS、dnsmgr 等优秀开源项目，筛选出「链接多标签」「UTM 投放分析」「失效短链兜底」「转化事件幂等」等高价值可借鉴项；本版本优先落地 **UTM 投放分析**，补齐现有 UTM 构建器只“打标”不“复盘”的缺口（借鉴 Dub / Umami 的 UTM 归因模型与报表思路，非照搬其商业版实现）。
- **点击采集**：跳转管线在生成**最终目标 URL**（条件规则/A-B、额外路径转发、查询透传合并之后）时解析 `utm_source` / `utm_medium` / `utm_campaign` / `utm_term` / `utm_content`，随点击事件入队并写入 `click_logs`。只采集最终目标本身：未开启查询透传时，访客附在短链上的 `utm_*` 不会被误记为投放归因；值会 trim 并限制 128 字符；`/r/:code` 与历史 `/do.php` 共用同一管线，行为一致；Bot 点击仍保留 `is_bot=1` 并被统计口径排除。
- **数据与迁移**：新增 `add_v139_utm_attribution.sql`（锚定 `add_v138_notification_channels.sql`，`schema_migrations` 共 59 条）：`click_logs` 增加 5 个 `VARCHAR(128) NOT NULL DEFAULT ''` 列（幂等、兼容 RANGE 分区表）；**不回填历史点击**，旧点击与未带 UTM 的目标统一计入「未标记」。
- **统计 API**：新增 `GET /admin/api/stats/utm`（`stats.read`、工作区隔离；`date_from`/`date_to` 可选，未传默认近 30 天；`limit` 默认 8、最大 20）：按来源/媒介/活动/术语/内容五个维度返回点击、转化数与**按币种分组**的转化金额（不跨币种相加）；转化通过 `conversions.click_id = click_logs.click_id` 关联，日期范围按转化时间筛选，Bot 与其他工作区不会混入。
- **前端**：数据分析（点击分析）页新增「UTM 投放分析」卡片——来源 / 媒介 / 活动三列展示点击、转化、按币种转化金额，包含「未标记」行；顶部显示已标记点击/总点击/转化总数，随页面日期范围、刷新与保存筛选自动更新；移动端单列布局；中英文词条补齐；通过 `data-testid="stats-utm-card"` / `utm-sources` 等供回归定位。
- **测试**：新增 UTM 提取、最终目标采集（含 `forward_query` 与访客参数不采集）、点击队列快照持久化、UTM 归因统计（工作区/日期/Bot/旧点击/按币种/limit）Go 测试；`go test ./...`、`go vet ./...`、staticcheck、前端 137 项单测/build/lint/format、全量浏览器回归 320 项通过（含 UTM 卡片中文/英文/移动端断言与 axe 检查）、API/产物/文档/版本门禁与脚本检查通过；迁移注册表/顺序契约、路由匿名拒绝、`deploy/selfcheck.sh`（关键迁移 30/30、关键列 28/28）同步。
- **文档与门禁**：OpenAPI 更新为 229 条路径 / 285 个操作（新增 `/admin/api/stats/utm`）；README / README.en、DESIGN、SECURITY、ROADMAP、PRODUCT-STRATEGY、OPERATIONS-RUNBOOK、官网同步；版本 1.39.0（package/lock/Chart/OpenAPI/Issue/Workflow 示例/浏览器断言）。
- **未纳入本版（后续借鉴项）**：Shlink 式链接多标签（多对多、重命名/删除、批量标签与标签筛选）；Shlink 式按域名配置的失效短链兜底重定向（过期/耗尽/未知码，默认关闭）；Dub 式转化事件 `Idempotency-Key` 防重；UTM 的会员端/公开只读 API/CSV 导出、标签专属分析、二维码扫码归因；邮件 HTTP API 与导入续跑等依赖外部凭据或更大改造的项。以上均已列入后续迭代建议，不在本版宣称已具备。

## v1.38.0 — 2026-12-30

**通知设置：后台可视化配置监控告警渠道，告警网关动态拉取（参考 dnsmgr）**

- **后台「通知设置」**：系统分组新增「通知设置」（侧栏 5 组 15 项），支持可视化维护监控告警通知渠道：
  - 六类渠道：企业微信群机器人、钉钉群机器人、飞书群机器人、Telegram Bot、WxPusher、自定义 Webhook；按类型展示动态表单（Webhook 地址、@全体成员/@手机号、Bot Token/Chat ID/Topic ID、AppToken/UID/Topic ID、请求方式/Header/Content-Type/请求体模板）。
  - 渠道列表支持启用开关、行内测试发送、编辑、删除与二次确认；新增/编辑弹窗支持「保存」与「保存并测试」；移动端（≤640px）切换卡片视图；所有静态文案接入中英文词典。
  - 凭据脱敏：列表与编辑回显仅显示 `******`；保持 `******` 或留空表示不修改已保存凭据；渠道类型创建后不可修改；更新非敏感字段不会覆盖已存 URL/Token/敏感 Header。
  - 权限与审计：查看需 `configs.read`；新增、编辑、删除、测试与网关令牌需 `configs.update`，写操作沿用高风险操作二次验证（step-up）；测试发送按管理员限流 10 次/10 分钟；操作写入 `notification_channel_*` 审计（不记录凭据）。只读管理员看不到接入令牌与写操作。
  - 「告警网关接入（运维）」折叠区仅 `configs.update` 可见，按需显示/复制本地网关令牌、配置接口与 `ALERT_CONFIG_*` 环境变量片段。
- **后端与存储**：
  - 新增迁移 `add_v138_notification_channels.sql`（锚定 `add_v134_sms_hardening.sql`，`schema_migrations` 共 58 条）：创建 `notification_channels` 表，渠道 JSON 配置以 AES-256-GCM 密文存于 `config_enc`，密钥由部署 `jwt.member_secret` 派生（`SHA-256("dwz-notify-channel:" + member_secret)`），凭据不落明文、不入审计。
  - 新增 `/admin/api/notification-channels` 管理 API（GET/POST/PUT/DELETE、`/:id/test`、`/gateway-token`）与 `GET /admin/api/notification-channels/gateway-config`（Bearer 网关令牌，HMAC-SHA256 由 `jwt.member_secret` 派生，常量时间比较，按 IP 限流）。网关令牌不等同管理员会话，只返回已启用渠道的解密配置。
  - 测试/发送器覆盖六类渠道的负载格式与供应商错误解析；复用 SSRF 安全 HTTP 客户端并校验机器人域名白名单（企业微信/钉钉/飞书）；传输错误不回显含 Token/URL 的请求地址；更新/加密/解密/类型不可变等错误映射为明确 HTTP 状态。
- **告警网关联动（运维）**：`deploy/monitoring/alert_gateway.py` 支持通过 `ALERT_CONFIG_URL` + `ALERT_CONFIG_TOKEN` 从后台拉取已启用渠道（`ALERT_CONFIG_TTL` 默认 15 秒），并原子写入 root 600 缓存文件 `alert_channels.cache.json`；远程失败时依次使用缓存、本地 `alert_channels.json`，保证短链后台不可用或重启期间仍可发送 `DwzBackendDown` 等告警。远程成功返回空列表视为权威（停用全部渠道）；`/health` 增加 `source` 与 `cache_age_seconds` 且不泄露 Token/URL；`dwz-alert-gateway.service` 增加可选 `EnvironmentFile=-/data/dwz/monitoring/alert_gateway.env`；新增 `alert_gateway.env.example`。Alertmanager 仍投递到独立本地网关（`dwz-gateway`），不依赖短链后端存活。监控目录 README 与根目录运维手册同步接入步骤和缓存降级语义。
- **文档与门禁**：OpenAPI 更新为 228 条路径 / 284 个操作（新增通知渠道管理端点与 `gatewayBearer` 安全方案）；README / README.en、DESIGN、SECURITY、ROADMAP、OPERATIONS-RUNBOOK、`deploy/selfcheck.sh`（关键迁移 29/29 与通知渠道表）同步；官网与 Issue/Workflow 示例版本更新为 v1.38.0。
- **测试**：新增通知配置加解密、渠道服务（掩码/保留密文/校验/测试发送）、六类发送器、handler 权限与网关令牌、路由匿名拒绝、迁移注册表、OpenAPI 生成器与前端 API 契约测试；`go test ./...`、`go vet ./...`、前端 137 项单测 / build / lint / format、全量浏览器回归 318 项通过（含新增通知设置页创建/编辑/删除/测试成功与失败/掩码保留/网关令牌/英文切换/移动端卡片与 axe 无障碍检查）、API/文档/版本一致性门禁通过。
- **生产上线与验证（2026-12-30）**：PR #93 的 7 项 CI 全绿后 squash 合并为 `b244d79`，annotated tag `v1.38.0`（对象 `5d59d0e`），`release-pipeline` 完成 E2E → init/backend/web 三镜像 → `latest` → GitHub Release（多架构镜像与 `latest` 一致）。生产从 v1.37.0 升级：备份数据库/部署/监控配置后重建 init/backend/frontend；`init` 应用 `add_v138_notification_channels.sql`，`schema_migrations=58`、`notification_channels` 表存在、5 个应用容器健康、`/openapi.json` 版本 1.38.0。部署新网关并写入 root 600 的 `alert_gateway.env` 后 `/health` 为 `source=remote`、`channels=0`；另以一条临时自定义渠道完成「后台加密存储 → `gateway-config` 解密 → 网关远程拉取 → 本机模拟 Webhook 收到 firing 告警（含自定义 Header 与 body）」的全链路验证，随后删除临时渠道并确认 `notification_channels=0`、缓存清空且保持 600、`/health` 回到 `source=remote, channels=0`。**随后管理员已通过新页面新增真实 WxPusher 渠道「测试」，后台测试发送成功（审计 `sent:true`），网关已在 15 秒 TTL 内自动拉取（`source=remote, channels=1`）**；当日 13:27–13:28 经真实 Alertmanager 发送 `DwzV138RealChannelTest` firing/resolved，两次网关日志均 `channel=测试 type=wxpusher ok=True detail=ok`、`POST /alerts` 200，活动告警清空，真实值班送达链路端到端验证通过。
- **边界与后续**：本页仅管理监控告警通知渠道，验证码/找回密码等邮件仍走「系统配置」的 SMTP 设置；真实 WxPusher 渠道已可接收告警。后续待外部条件的项目（异地备份目标、0654 短信真实凭据、产品决策等）不在本版本范围。

## v1.37.0 — 2026-12-30

**公开只读管理台 Demo、工作区待办隔离与监控入口加固**

- **公开只读 Demo**：
  - 新增 `demo_readonly` 角色约定与后端 `DemoReadOnly` 中间件：持有该角色的账号除 `POST /admin/api/auth/logout` 外，所有非 GET/HEAD/OPTIONS 请求一律返回 403；自服务工作区创建、TOTP 绑定与会话管理同样被拒绝，不依赖各路由的权限点是否齐全。
  - `deploy/demo/readonly_demo.py` 幂等创建 / 校正只读角色、`demo` 账号与专用「只读演示工作区」（仅含 4 条示例短链与合成点击），通过现有 `demo/cleanup` + `demo/seed` 重建示例数据；不读写默认工作区的真实短链、统计与配置。
  - 演示账号只授予 `short_urls.read`、`short_urls.export`、`stats.read`、`stats.export`、`domains.read`、`api_keys.read`、`webhooks.read`，不授予配置、监控、管理员 / 角色、会员、违规审核与审计日志读取权限。
  - 前端在只读演示账号下显示「只读演示环境」横幅，隐藏登录设备 / 两步验证菜单、工作区写入口与首次引导；官网、README / README.en 与运维手册公布只读 Demo 入口、账号与边界。
- **工作区待办 / 通知隔离**：仪表盘待办与通知中心的域名证书、Webhook 失败、过期 / 失效短链计数改为按当前工作区统计；服务端统一按调用者权限过滤待办条目，工作台不再返回无权限模块的计数（工作区成员此前会看到全局计数）。全局模块（违规审核、会员、邮件 outbox）保持全局统计，并仅在具备对应权限时返回。
- **监控入口加固**：外层 Nginx 对公网 `1.xk7.cn/metrics` 与 `/metrics/*` 返回 404，本机 `127.0.0.1:8088/metrics` 继续供 Prometheus 抓取；运维手册补充外层反向代理部署必须在边缘限制 `/metrics` 的说明。
- **测试**：新增只读中间件、待办权限过滤与工作区计数隔离的 Go 测试；Go test/vet、前端单测 / build / lint / format、浏览器回归、CI 全栈 E2E 与发布门禁通过；生产只读 Demo 账号实测写入全部被拒、演示工作区与默认工作区数据互相隔离。无数据库迁移（`schema_migrations` 仍为 57）。

## v1.36.0 — 2026-12-29

**管理后台收尾：全部列表行操作统一、管理台英文覆盖补齐、文档与截图同步**

- **API 密钥 / Webhook / 违规审核行操作统一**：
  - API 密钥行内保留「白名单」，低频动作收进「更多」（轮换密钥、调用统计、吊销）；移动端卡片同步。
  - Webhook 行内保留「测试」，低频动作收进「更多」（轮换签名密钥、删除）；移动端卡片同步。
  - 违规审核行内保留「处理结果」，低频动作收进「更多」（标记已处理、删除）；移动端卡片同步。
  - 至此短链、域名、会员、管理员与角色、API 密钥、Webhook、违规审核全部采用「常用动作 + 更多」模式；桌面 1280 宽度下 API 密钥操作列调整为 160px，避免按钮被裁切。
- **管理台英文覆盖补齐**：
  - 新增 `frontend/src/i18n/admin-en-extra.json`（近 600 条），补齐配置项中文名/说明、规则与二维码弹窗、域名/会员/用户/角色/密钥/Webhook/审计/监控/统计/API 文档等页面的标签、按钮、表头、下拉项、提示与校验文案；扩展词典在英文模式启动时按需加载（`main.ts` 挂载前加载完成），不进入首屏入口包，入口 gzip 仍保持 164.4KB（预算 ≤165KB）。
  - 修复运行期 DOM 翻译器：新增子树现在同时翻译后代元素的 `placeholder` / `title` / `aria-label` / `alt`，此前只翻译文本节点，导致英文模式下大量占位符和无障碍名称仍为中文。
  - 主要列表页计数（短链、域名、违规记录、密钥、审计日志、配置项/分组、角色权限数等）改用 `t()` 占位符；通知中心未读数、配置项无障碍标签与邮件推送状态摘要改为 `t()` 生成。
- **文档与截图**：README / README.en 更新仪表盘、短链管理、数据分析、工作区成员、系统配置（业务域分组 / Bot 过滤）与 Webhook 投递队列截图；ROADMAP 当前版本同步到 v1.36.0 并记录 v1.35/v1.36 管理台收尾；DESIGN 补充动作分层与英文词典约定。版本号同步 OpenAPI、Helm、官网、Issue/Workflow 示例与浏览器回归。
- **测试**：浏览器回归新增 API 密钥/Webhook/违规审核行「更多」菜单断言与英文回归扫描；`go test ./...`、`go vet ./...`、前端 136 项单测/build/lint/format、全量浏览器回归、版本/API/文档一致性门禁与全栈 E2E 全部通过。无后端接口与数据库迁移变更（`schema_migrations` 仍为 57）。

## v1.35.0 — 2026-12-29

**管理后台信息架构与交互收敛：5 组 14 项导航、动作分层、配置与仪表盘精简**

- **导航重排**：侧栏由 6 组 17 项收敛为 5 组 14 项——工作台（仪表盘）、链接运营（短链管理、数据分析、个人主页、域名管理）、团队与合规（会员、管理员与角色、工作区、违规审核、审计日志）、系统（系统监控、系统配置）、开发者（API 密钥、Webhook）。命名统一为用户视角：用户管理并入「管理员与角色」、注册用户改为「会员」、统计分析/转化追踪合并为「数据分析」、Webhook 推送改为「Webhook」。旧路由 `/users`、`/roles`、`/stats`、`/conversions`、`/api-docs` 全部保留。
- **合并页面**：`/users` 与 `/roles` 共用「管理员与角色」页头，以「管理员账号 / 角色权限」二级页签切换；`/stats` 与 `/conversions` 共用「数据分析」页头，以「点击分析 / 转化分析」二级页签切换。页签与侧栏按权限显示；API 文档移出侧栏，在 API 密钥页与命令面板保留入口。面包屑、菜单激活态与命令面板均识别旧路由。
- **顶栏**：名不副实的「＋ 短链管理」按钮改为「＋ 新建」下拉，按权限提供新建短链、新建个人主页、新建 Webhook，分别直达对应列表并自动打开创建弹窗（`?new=1` 用后清理）；语言与主题收进「外观」菜单，保留原有切换能力与可访问名称。
- **短链管理页**：页头由 8 个常驻按钮收敛为「导入 / ＋ 新建短链 / 更多（导出 CSV、回收站）」，回收站提供「返回列表」；选中行后出现批量选择条（已选 N 项、批量修改、查找替换、二维码、批量删除、取消选择）。行内保留统计、规则、编辑与「更多」（访问短链、公开统计分享、检查目标、变更历史、删除/恢复），操作列收窄；移动端卡片同步为「复制 / 统计 / 编辑 / 更多」。健康状态、域名、日期范围收进「更多筛选」，已启用时自动展开并显示数量；去掉查询按钮，回车或修改筛选即查询，重置保留。顺带修复工具栏筛选下拉被全局 `width:auto` 覆盖而塌缩、占位符不可见的问题。
- **其他列表动作统一**：域名管理页头只留「添加域名」，批量启用/停用移入选择条；会员页标题改为「会员」，行内与移动端操作收敛为常用动作 + 「更多」；管理员与角色的重置密码、2FA、登录设备、删除等原有动作收敛到「更多」；违规审核的批量归档/删除移入选择条；Webhook 支持 `?new=1` 自动打开新建弹窗。
- **系统配置**：13 个配置组按基础站点、短链与会员、通知与短信、安全与限流、数据与运行 5 个业务域呈现，搜索与中文名称保持；页签收敛为「参数配置 / 变更历史」，保存/放弃修改仅在有改动时出现；「运维操作」整体迁至系统监控，配置历史回滚、邮件测试卡保留。
- **仪表盘**：新装引导由 5 步压缩为 3 步（创建短链、域名与安全、数据与集成），示例数据生成/清理收进引导头部「更多」菜单；移除 hero 的刷新按钮，保留快捷入口、待办、KPI 与图表。
- **i18n 与回归**：补齐新导航、按钮、页签、筛选与菜单英文词条；浏览器回归覆盖新导航与合并页、全局新建、选择条/更多菜单、筛选折叠、配置域/运维迁移、3 步引导与移动端无溢出；同步更新 README 的仪表盘、短链管理与数据分析截图。无后端接口与数据库迁移变更（`schema_migrations` 仍为 57）。

## v1.34.1 — 2026-12-29

**修复：会员前台「获取标题」对慢站点超时（lenghang.com 等）**

- **根因**：标题抓取使用固定 5 秒客户端超时；生产服务器到部分目标站点的首字节耗时可达 6–10 秒（如 `https://lenghang.com`），导致 `Get "https://...": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`，并把 Go 原始错误直接展示给会员。目标站点的网关 5xx（如 HTTP 522）响应正文也可能被误当页面标题。
- **抓取器调整**：单次标题抓取超时 5s → 12s；对网关/服务端 5xx（以及 429）自动重试一次（250ms 间隔）；超时不重试，避免等待时间翻倍；读取前校验 HTTP 状态码，不再解析错误页的 `<title>`；仍保留 SSRF 校验、最多 3 次重定向与 128 KB 正文上限。
- **可读错误**：超时返回 HTTP 504 /「目标网站响应超时，请稍后重试或手动填写标题」；上游 5xx 返回 502 /「目标网站暂时不可用（HTTP xxx）……」；4xx、无标题、标题超过 64 字返回 422；无法连接目标站点返回 502。URL/SSRF 校验错误保持原有 400 语义。
- **前端**：会员创建短链的「获取标题」按钮增加「获取中…」状态与说明提示；`fetchTitle` 对浏览器/代理层的原始超时与网络错误做兜底中文化；获取失败不阻塞创建，标题始终可手动填写。
- **测试与文档**：新增后端抓取器单测（标题提取、5xx 重试、超时分类、404 不重试、错误页标题不泄露、SSRF 前置校验）与 handler 状态码测试、会员端前端单测（成功、超时、网络异常）；同步 `v1.34.1` 版本与 README / 官网快速开始标签。

## v1.34.0 — 2026-12-29

**可信上线与聚焦：公开门面 / 隐私合规、短信安全加固、手机号找回与发布门禁**

- **公开门面与定位**：重写产品官网（`site/`），统一为「面向国内运营与市场团队的自托管活动短链与转化分析平台」；删除旧 PHP 双栈 / 双写对账 / 过期权限数等不实内容，改为 Go 单栈 + Vue 3 + Nginx + MySQL 8 + Redis（可选）架构；快速开始改用 `docker-oneclick.sh` 或根目录 `docker-compose.deploy.yml`（`v1.34.0`）；修复 3 个 404 文档链接；官网静态资源改为纯本地资源。README / README.en 顶部增加官网、在线体验、产品策略、路线图、运维手册、发布流程入口，并新增「产品方向与非目标」。
- **隐私与协议**：更新 `privacy.html` / `terms.html`（生效日期 2026-12-29），补充手机号与短信验证码、0654 短信服务商委托处理、手机号注册的 `sms_<手机号>@phone.invalid` 占位邮箱、手机号找回密码、Bio 留资与头像、转化事件、OG 图片、实际 Cookie 列表（`dwz_admin_token` / `dwz_admin_refresh` / `dwz_member` / `dwz_member_token` / `dwz_oidc_state` / `dwz_saml_state` / `dwz_plink_*` / `dwz_locale`）与本地存储说明；删除 `privacy@your-domain.com` 与 `abuse@your-domain.com` 占位邮箱，`report.html` 明确在线表单为统一受理通道并说明隐私请求提交方式。
- **产品与运维文档**：新增根目录 `PRODUCT-STRATEGY.md`（主 ICP、升级包/扩展分层、非目标、指标、10–15 家设计伙伴 90 天计划、待拍板商业化选项）、`ROADMAP.md`（Now / Next / Later 与冻结期）、`OPERATIONS-RUNBOOK.md`（备份与异地同步、恢复演练、监控告警、短信上线清单、匿名治理、容量边界、故障回滚）、`RELEASE-PROCESS.md`（门禁、发布列车、补发与回滚）；新增 Bug / 功能请求 Issue 模板与 PR 模板。
- **短信注册与传输安全**：`sms.api_url` 强制 HTTPS（仅 localhost / 回环地址允许 HTTP 用于本地测试），HTTP 客户端禁止重定向并做运行时二次校验；移除旧 HTTP IP 回退文案。短信发送改为同号每日上限 + 全站每日预算（`sms.global_daily_limit`，默认 500，`0` = 不限制）均以 Redis 原子预占、失败释放；新增 `ErrSMSGlobalBudget` 与 429 映射；验证码校验后条件原子消费（Redis Lua / 内存互斥），并发同码只有一个请求能建号；手机号唯一冲突返回明确文案。
- **手机号找回密码（v1.34）**：会员登录页「忘记密码」在短信可用时支持「邮箱找回 / 手机号找回」；新增 `/member.php` 动作 `send_reset_sms_code` 与 `reset_password_sms`：CSRF、IP 限流、手机号校验、未注册号码统一成功响应（不调网关、防枚举）、重置码独立存储且单次使用、成功后更新 bcrypt 密码哈希、清除 reset_token、递增 token_version 并吊销全部登录会话；不自动登录。前端新增独立倒计时、校验和可访问性标签。
- **配置保存联检与回滚保护**：`BatchUpdate` / 配置历史回滚在合并现有值与掩码解析后校验：注册方式仅支持 `email / both / phone`；启用短信必须提供合法 HTTPS URL、账号、密码、签名与含 `{code}` 的模板；数值在合法范围；强制手机号模式必须先完整启用短信。校验失败返回 400 / 42200 且不落库，避免“切到强制手机号模式后所有新注册不可用”或历史回滚绕过门禁。
- **可观测性**：`/metrics` 新增 `dwz_sms_sent_total`、`dwz_sms_send_failed_total`、`dwz_sms_budget_rejected_total`；告警规则新增 `DwzSMSSendFailed`、`DwzSMSBudgetExhausted`；管理台配置页新增全站预算说明并更新短信提示文案。
- **发布门禁**：新增 `release-pipeline.yml`，`push tag v*` 唯一自动入口：`e2e` → `publish` → `release` 串行且前序失败不启动后续；E2E 不再监听 tag，增加高风险路径的 PR 触发；`docker-publish` 只推版本标签，三镜像全部成功后由 `promote-latest` 统一把 `latest` 指向本次 tag，手工补发默认不动 `latest`；`release.yml` 使用显式 `publish_release` 输入，手动 dispatch 仅演练。`deploy/check_manifest.sh` 同步改为断言新接线。
- **数据与迁移**：新增 `add_v134_sms_hardening.sql`（锚定 `add_v133_sms_registration.sql`，幂等）：为 `members.phone` 增加 STORED 生成列 `phone_unique = NULLIF(phone, '')` 与唯一索引 `uniq_members_phone_unique`（空手机号不冲突；**升级前须先人工清理重复的非空手机号**，迁移不自动删改账号），新增 `sms.global_daily_limit=500` 并更新 `sms.api_url` 描述；`schema_migrations` 共 57 条。
- **其他修复**：孤儿 OG 图片清理同时检查 `bio_pages.avatar_url`，避免仅被个人主页头像引用的图片在 24 小时后被误删；`tests/integration/v133_test.py` 适配新的配置保存联检，并覆盖全站预算默认值；浏览器回归/配置页/图表产物版本同步至 `v1.34.0`。
- **测试与文档**：新增短信服务并发/预算/HTTPS/重定向/重置码测试、配置联检测试、手机号找回端到端与并发消费测试、指标测试、前端会员 API 测试；Go 全量、前端 vitest / build / lint / format、API 产物与文档一致性检查通过。发布动作为 tag → 全栈 E2E → 多架构镜像 → GitHub Release。

## v1.33.0 — 2026-12-29

**短信验证码注册与注册开关（0654 短信通道 3）**

- **短信服务配置**：管理后台「系统配置 → 短信服务」新增 9 项配置：`sms.enabled`（总开关）、`sms.api_url`（默认 `https://ffsms.0654.cn/api/v1/send`，0654 短信通道 3 发送接口）、`sms.account`、`sms.password`（接口密码，32 位 MD5 或明文均可，读取时仅显示掩码）、`sms.sign`（短信签名，自动加【】前缀）、`sms.template`（支持 `{code}` 与 `{minutes}` 占位符）、`sms.code_ttl`（默认 300 秒）、`sms.send_interval`（默认 60 秒）、`sms.daily_limit`（默认 10 条/手机号/天）。发送走 HTTP POST JSON（`account` / `pwd` / `mobiles` / `content`），按网关返回码给出中文失败原因（余额不足、账号密码不正确等）。
- **注册方式与注册开关**：新增 `member.registration_enabled`（开放前台注册，默认开启；关闭后登录页隐藏注册入口并拒绝注册请求）与 `member.registration_mode`（`email` 仅邮箱·默认 / `both` 邮箱或手机号均可 / `phone` 强制手机号注册）。强制手机号或开启短信服务前需先在后台配置短信账号与密码。
- **手机号注册流程**：`POST /member.php` 新增 `action=send_sms_code`（手机号 11 位校验、CSRF 校验、同号 60 秒冷却、每日上限、按 IP 限流 10 次/10 分钟；验证码 6 位数字存 Redis 5 分钟，错误 5 次作废；已注册手机号直接提示登录）；`action=register` 支持 `phone` / `sms_code` / `register_type=phone`，校验验证码后再查重创建账号，手机号注册用户 `phone_verified=1`、无需邮箱（数据库 `members.email` 唯一约束下存 `sms_<手机号>@phone.invalid` 合成地址，接口回显为空）；支持用手机号 + 密码登录。手机验证视为已完成邮箱验证，可直接使用批量生成。
- **前端**：会员登录/注册页根据 bootstrap 下发的 `registration_enabled` / `registration_mode` / `sms_available` / `sms_cooldown` 渲染：开放注册时显示「注册」页签；「邮箱或手机号均可」时提供「邮箱注册 / 手机号注册」切换；「强制手机号注册」时仅显示手机号 + 验证码 + 倒计时（60 秒）表单；短信服务未配置时给出中文提示；注册关闭时隐藏注册入口。会员中心账户设置区分「手机号已验证 / 邮箱已验证」并展示登录手机号。管理台配置页新增「短信服务」分组中文名与说明、「注册方式」下拉选项；注册用户列表对手机号注册账号展示手机号并标记已验证。
- **数据与迁移**：`backend/migrations/add_v133_sms_registration.sql`（`members` 新增 `phone`、`phone_verified` 与索引；`system_configs` 写入 11 项新配置，锚定 `add_v132_bio_collab.sql` 且幂等）。
- **修复**：修正分区扩展测试在月末日期（12 月 29–31 日）因 `time.AddDate` 溢出导致 `TestEnsureCreatesMissingMonthsUpToTarget` 等 3 项失败（改用月初锚定的 `pnameAhead`）。
- **测试与文档**：新增 `internal/service/sms_test.go`、`internal/handler/v133_sms_register_test.go`、`tests/integration/v133_test.py`（接入 `deploy/e2e.sh`）；同步 `api.html` / `api.en.html`、`README.md` / `README.en.md`、OpenAPI 版本号 1.33.0。

## v1.32.2 — 2026-12-28

**修复 v1.32 集成测试在「访问地址与公网基址不同」环境下的两条断言（补丁版）**

- `tests/integration/v132_test.py` 原断言硬编码 `BASE_URL` 作为公网页绝对地址前缀（留资表单 `action`、vCard 的 `URL:` 行），在 CNB 预览等「通过 `http://127.0.0.1:8686` 访问、但 `PUBLIC_BASE_URL` 为预览域名」的环境下必失败；公网页按配置的 `PUBLIC_BASE_URL` 输出绝对地址是正确行为（v1.31 的 v131 套件已在预览中验证同一约定）。现改为断言路径部分（`/bio/<slug>/lead` 与 `/bio/<slug>`），不再依赖访问地址与公网基址相同。功能代码无变化；版本号同步 1.32.2。

## v1.32.1 — 2026-12-28

**修复 v1.32.0 迁移顺序错误（补丁版）**

- 修复 `backend/migrations/add_v132_bio_collab.sql` 在全新数据库上执行失败的问题：该文件原声明 `-- migrate: after add_v131_marketing_loop.sql`，而 `add_v131_marketing_loop.sql` 锚定在 `add_site_seo_config.sql` 之后、实际排在 `add_v121_enterprise_growth.sql`（创建 `bio_pages` 表）之前，导致 v1.32 迁移在 `ALTER TABLE bio_pages` 处报 `Table 'bio_pages' doesn't exist`，Compose 初始化容器（init）退出码 1，全栈 E2E 无法启动。现改为 `-- migrate: after add_v128_multiseg_paths.sql`，解析后的顺序位于全部 v1.21+ 迁移之后。
- 在 `backend/internal/migration/registry_test.go` 的顺序契约中新增 `add_v121_enterprise_growth.sql → add_v132_bio_collab.sql` 断言，防止再次把依赖 `bio_pages` 的迁移挂到早于 v1.21 的位置；其余 v1.32.0 功能与接口不变；版本号同步 1.32.1。

## v1.32.0 — 2026-12-28

**Bio 2.0（社交图标 / 配色 / vCard 名片 / 留资表单）+ MCP 端点与 AI 辅助 + 协作能力（备注 / 变更历史 / 批量查找替换）**

- **Bio 2.0 外观与名片**：`bio_pages` 新增主题配色 `accent_color`（8 套白名单色板：品牌蓝 / 紫罗兰 / 玫红 / 琥珀 / 翠绿 / 青碧 / 墨黑 / 朱红）、按钮样式 `button_style`（圆角 / 胶囊 / 直角）、名片字段 `company` / `role` / `location` / `contact_email` / `contact_phone`；公网页 `/bio/:slug` 新增职位·公司行、所在地、邮箱/电话胶囊与「保存联系人」入口；样式以 CSS class 实现（严格 CSP 下无内联样式），`assets/bio.css` 追加 `?v=132` 缓存键。
- **社交图标**：`bio_pages.socials` 新增 JSON 社交列表（最多 10 个、每平台一次、14 个平台：网站 / GitHub / X / 微博 / 哔哩哔哩 / 知乎 / 抖音 / 小红书 / 微信 / 邮箱 / Telegram / YouTube / LinkedIn / RSS）；公网页以内联 SVG 图标渲染（无外部资源），微信渲染为不可点击的微信号徽章，邮箱自动规范为 `mailto:`。
- **vCard 名片**：新增公网 `GET /bio/:slug/vcard` 输出 vCard 3.0（`text/vcard`，附件 `{slug}.vcf`），包含姓名 / 昵称 / 公司 / 职位 / 电话 / 邮箱 / 地址 / 主页规范地址 / 链接列表 / 简介；实现 RFC 6350 转义与 75 字节折行（不切断 UTF-8 字符）。
- **留资表单（无脚本）**：`bio_pages` 新增 `lead_form_enabled` / `lead_form_title` / `lead_form_note`；开启后公网页渲染原生 `<form method="post">`（称呼、邮箱、电话、留言 + 隐藏蜜罐字段），提交后 303 跳回 `?lead=ok#lead` / `?lead=error#lead` 展示状态横幅；公网 `POST /bio/:slug/lead` 按 IP 限流（20 次/分钟），蜜罐命中假装成功不入库，需同时填写称呼与邮箱/电话之一；新增 `bio_leads` 表存储线索。
- **线索管理**：管理台 `GET /admin/api/bio-pages/:id/leads`（分页）、`GET .../leads/export`（CSV，带 BOM 与公式注入中和）、`DELETE .../leads/:leadId`；会员中心同构接口 `GET/DELETE/GET /member/api/bio-pages/:id/leads...`（仅本人主页）；Bio 列表新增 `lead_count` 列与「留资」入口/弹窗（查看、删除、导出 CSV）。
- **MCP 端点（AI 助手接入）**：新增 `POST /mcp`（JSON-RPC 2.0 over HTTP，无状态；复用现有 API Key 鉴权与按 Key 限流），支持 `initialize`、`notifications/initialized`、`ping`、`tools/list`、`tools/call`；提供 8 个工具：`create_short_link`（short_urls.create）、`list_short_links` / `get_short_link` / `list_domains` / `list_bio_pages`（short_urls.read）、`update_short_link`（short_urls.update）、`get_link_stats` / `get_workspace_overview`（analytics.read）；每个工具按 API Key 的 scope 校验（通配 `*` 全放行），数据限定在 Key 所属工作区；工具执行错误以 `isError` 文本返回，缺少权限返回 JSON-RPC `-32001`。
- **AI 可读文档**：根目录新增 `llms.txt`（部署时随静态清单发布，nginx/Apache 直接提供），概述项目能力、MCP 工具清单与公开 API 约定。
- **协作：链接备注**：`short_urls.notes`（≤500 字，仅管理台可见）；创建 / 编辑短链表单新增「内部备注」，编辑接口三态（省略不修改 / 空串清除）；列表关键词搜索覆盖备注。
- **协作：变更历史**：新增 `GET /admin/api/short-urls/:id/history`（工作区隔离，读取审计日志，最新在前）；短链列表行操作与移动端卡片新增「历史」弹窗（创建 / 编辑 / 删除 / 恢复 / 公开统计分享开关 / 批量替换）。修复创建映射遗漏 `interstitial_*` / `pixels` 的旧问题（此前新建表单里的中间页与像素配置保存后丢失，需要二次编辑才生效）。
- **协作：批量查找替换**：新增 `POST /admin/api/short-urls/batch-replace`（`short_urls.update` + step-up，单次 ≤200 条）：`dry_run=true` 返回匹配与替换前后预览；执行时在单个事务内重写目标地址与 `url_hash`，任一不合法或与已有链接撞哈希则整体回滚；跨工作区 ID 计入跳过不泄露；列表工具栏新增「查找替换」弹窗（先预览、通过校验后才能执行）。
- **迁移与测试**：新增迁移 `add_v132_bio_collab.sql`（`bio_pages` 11 个新列、`bio_leads` 表、`short_urls.notes`，重复执行安全）；新增 `bio_v132_test.go`、`link_collab_test.go`、`mcp_test.go` 单测与 `tests/integration/v132_test.py`（接入 `deploy/e2e.sh`）；前端 `shortUrls.spec.ts` 增补创建映射断言；同步更新 `openapi.json`（223 路径 / 277 操作）、`README.md` / `README.en.md`、`api.html` / `api.en.html`、nginx 示例与 `.htaccess`（`/mcp` 反代）。

## v1.31.2 — 2026-12-28

**修复 v1.31 集成测试标题夹具（补丁版）**

- `tests/integration/v131_test.py`：创建示例短链后通过 `PUT /admin/api/short-urls/:id` 写入标题「v131 规则与统计」，再断言公开统计页面展示该标题（创建接口本就不接收 `title`，此前测试误以为创建时可带标题，导致标签 E2E 与预览套件仅此 1 项断言失败）；同时为两条测试短链的目标地址带上本次运行后缀，避免在同一数据库上重跑时因 `url_hash` 去重复用旧短码导致断言取错短码。功能代码无变化。
- 同时移除 v1.31.1 合并时误入仓库根目录的临时 PR 说明文件 `.pr80.md`；版本号同步 1.31.2。

## v1.31.1 — 2026-12-28

**修复 v1.31.0 迁移顺序错误（补丁版）**

- 修复 `backend/migrations/add_v131_marketing_loop.sql` 在全新数据库上执行失败的问题：`short_urls.interstitial_enabled` 原先使用 `AFTER conv_track`，但 `conv_track` 列由后续迁移（v1.21 增长能力）才创建，导致迁移在 `Unknown column 'conv_track' in 'short_urls'` 处中断，Compose 初始化容器与全栈 E2E 无法启动。现改为无 `AFTER` 依赖的追加列（其余列仍按同一脚本中刚创建的相邻列排序）。
- 其余 v1.31.0 功能与接口不变；版本号同步 1.31.1。

## v1.31.0 — 2026-12-28

**营销闭环：规则 2.0（时间 / 来源 / 省市 / 系统浏览器）+ 跳转中间页与像素 + 二维码 2.0（SVG / PDF / 模板）+ 城市统计、AI 来源与公开只读统计页**

- **规则引擎 2.0**：条件跳转新增 `os`（iOS / Android / HarmonyOS / Windows / macOS / Linux）、`browsers`（Chrome / Safari / Edge / Firefox / Opera / IE 及微信 / 微博 / QQ / 支付宝 / 抖音 / 百度等内置浏览器）、`weekdays`（0=周日…6=周六）、`time_ranges`（本地时间 HH:MM，支持跨午夜）、`date_range`（YYYY-MM-DD 首尾包含）、`referers`（来源域名 / 子域匹配）、`provinces` / `cities`（GeoIP 省市级，自动忽略「省 / 市」等后缀）；所有新条件与原设备 / 语言 / 国家 / IP / 查询参数 / 加权 A/B 组合为 AND 语义，旧规则与共享契约用例保持兼容。
- **GeoIP 省市级**：`pkg.ParseRegion` 解析 ip2region `国家|区域|省份|城市|ISP`；`click_logs` 新增 `province` / `city`（迁移 `add_v131_marketing_loop.sql`），跳转规则与点击统计共享同一份缓存解析。
- **跳转中间页 + 像素信标**：`short_urls` 新增 `interstitial_enabled` / `interstitial_title` / `interstitial_message` / `interstitial_delay` / `pixels`；开启后真人访客先看到品牌化倒计时中间页（`meta refresh` + 立即继续按钮，**不执行任何脚本**），再跳转目标；机器人 / 链接预览仍直接 302。支持图片类像素：Meta Pixel、Google Analytics 4、百度统计与自定义图片地址（最多 10 个，禁止 `javascript:` / 非 http(s) URL）。nginx CSP 按 `X-Dwz-Policy` 切换：中间页 `script-src 'none'` + `img-src https: http: data:`，其余响应保持严格默认策略。
- **二维码 2.0**：批量导出支持 `format=png|svg|pdf`；SVG 支持 `shape=square|rounded|dots` 模块样式与 `template=plain|card|poster` 模板（标题 / 说明文案、中心 Logo 内嵌 data URI）；PDF 输出单页可打印版（内嵌高质量 JPEG）；ZIP 条目按格式使用 `.png` / `.svg` / `.pdf` 扩展名。
- **城市级统计与 AI 来源**：管理端与公开 API 新增 `.../stats/provinces`、`.../stats/cities`（近 30 天，工作区隔离）；链接统计返回 `provinces` / `cities`；CSV 导出补充省份 / 城市分布；来源分类新增「AI 助手」（ChatGPT / Perplexity / Claude / Gemini / 豆包 / Kimi / DeepSeek / 元宝 / 通义 等），优先于搜索引擎归类。
- **公开只读统计分享页**：新增 `POST /admin/api/short-urls/:id/public-stats` / `DELETE .../public-stats` 开启或关闭链接级分享（32 位十六进制随机 token，可重复开启复用）；公开访问 `GET /share/:token`（品牌化 SSR 页面，无脚本，使用原生 `<progress>` 条形图）与 `GET /public/api/v1/stats/share/:token`（脱敏 JSON）；关闭后立即 404；nginx 新增 `/share/` 反代并在短码路由中排除 `share` 前缀；分享页样式并入 `assets/brand.css`（CSP 哈希同步更新）。
- **管理台 / 会员界面**：规则编辑器支持新条件可视化配置（系统、浏览器、星期、时间段、日期范围、来源域名、省份、城市）；新建 / 编辑短链表单新增「跳转中间页与像素」配置；短链列表新增公开统计分享操作（开启并复制链接 / 关闭分享）；二维码弹窗新增格式、模板、模块样式与文案选项；统计页新增省份 / 城市分布卡片与 AI 来源图标。
- **测试与文档**：新增 `pkg` 规则匹配 / 客户端识别 / GeoIP / 来源分类 / 二维码 SVG·PDF 单测，服务层省市级统计、分享统计与工作区隔离单测，handler 中间页与像素校验单测；新增 `tests/integration/v131_test.py` 并接入 `deploy/e2e.sh`；同步更新 `openapi.json`、`README` / `README.en.md`、`api.html` / `api.en.html` 与 API SDK 产物。

## v1.30.0 — 2026-12-28

**定位与首屏体验升级：明确「面向国内团队的自托管链接管理与归因平台」，按三大场景重写入口，新手 3 分钟闭环，视觉刷新**

- **定位与三大场景**：公开首页、产品站、中英文 README 与 API 文档统一为「面向国内团队的自托管链接管理与归因平台」；首页 hero、核心能力（条件分流与 A/B、转化归因、二维码与物料、个人主页、团队与治理、安全与隐私）与场景区按 **运营活动投放 / 短信与线下物料 / 团队治理** 重写；默认 SEO 标题、描述、关键词与 JSON-LD（`legacy_home.go`、`index.html`、`add_site_seo_config.sql`、`seed.sql`）同步更新（已有库仍以 `system_configs` 现存值为准）。
- **新手 3 分钟闭环**：首页新增「三步上手」引导条（游客建链 → 注册并保存 → 查看数据看板）；首页建链结果弹窗新增游客保存提示与「登录并保存」入口（登录后自动隐藏，跳转会员中心概览认领）；会员端认领横幅与空状态文案补充数据看板指引。
- **示例数据与模板**：一键示例数据现在除 4 条带 `is_demo=1` 标记的示例短链外，还会生成近 7 天演示点击（国家 / 来源 / 设备分布，共 160+ 条）并同步 `short_urls.clicks`，仪表盘、趋势图与来源分布在点击后立即可见；清理示例数据会同时删除演示点击并保持幂等；短链管理与会员端短链空状态加入新建 / 示例 / 导入引导（新增共享 `EmptyState` 组件）；新建短链表单加入 **活动投放 / 短信触达 / 线下二维码 / 内容分享** 四个场景模板，一键预填有效期、参数透传、转化追踪与 UTM 构建器。
- **视觉刷新**：Bio 公网页样式重写（渐变背景、光环头像、渐变顶条、链接卡片箭头与悬浮反馈，完整支持 light / dark / auto 主题）；管理台仪表盘首屏新增定位横幅与快捷入口（新建短链 / 查看数据 / 刷新），统一引导卡片、指标卡与图表卡片的圆角与层次；API 文档页样式重写（吸顶导航、场景卡片、卡片化表格、强调式标题与暗色适配）；顺带修复 `api.en.html` 未纳入静态资源哈希注入（长期缓存旧 CSS）的问题，`ops/build_assets.mjs` 同步覆盖。
- **测试与门禁**：新增 `backend/internal/handler/demo_test.go`（示例数据点击历史、幂等与清理，保留真实短链）；新增 `tests/integration/v130_test.py`（首页定位与三大场景文案、资源构建、示例数据演示点击与清理）并接入 `deploy/e2e.sh`；浏览器回归 262/262（含首屏定位、场景模板、暗色、axe 无障碍与 CSP 断言；同步更新 README 仪表盘截图）、Lighthouse 门禁、Go 全量单测与覆盖率棘轮通过；无数据库迁移，无新增配置项。

## v1.29.2 — 2026-12-22

**修复：夜间定时 E2E 在 `v126_test.py` 的「今天」统计断言跨 UTC / Asia-Shanghai 日界失败**

- **现象**：v1.29.1 发布后首晚定时回归（run `50929617193`，`e2e` schedule，master `9549145`）在 `v126_test.py` 失败 3 项（54 passed / 3 failed）：会员概览自定义 `from/to`（今天，含点击）返回 `period_clicks=0`、上期对比与浏览器分布为空、统计 CSV 导出缺少当天数据；此前 14 个套件全部通过（含 v125），失败后整套件中止，后续 v127~v129 / 真实浏览器等未执行。
- **根因**：测试用 `datetime.date.today()` 取「今天」——GitHub runner 为 UTC（当时 23:57 UTC 得到 `2026-12-21`），而服务端容器时区为 `Asia/Shanghai`（Dockerfile 固定 TZ，实际已是 `2026-12-22` 07:57），点击落库日期是 12-22；测试传 `from=2026-12-21&to=2026-12-21` 自然查不到当天点击。夜跑 cron 为 UTC 18:00（北京时间次日 02:00），UTC 与上海日期必然差一天，因此每次夜跑都会命中；标签 E2E 在白天两地同一天，所以发布时通过。非产品回归。
- **修复**：`tests/integration/v126_test.py` 的 `today` 改为按 UTC+8（`Asia/Shanghai`）计算当天日期，与容器时区对齐；其余断言不变，无产品代码与数据库迁移变化。版本号同步 1.29.2（package / lock / OpenAPI / Helm Chart / 浏览器回归断言 / README）。
- **验证**：本地门禁、PR 六项检查、标签全栈 E2E（含 `v126_test.py` 57/57、`v127`~`v129`、真实后端与浏览器冒烟）、GHCR 多架构镜像、CNB verify/master 构建、CNB 预览环境全套集成测试重跑。

## v1.29.1 — 2026-12-21

**修复：v1.29.0 单栈化后 link_rules 集成测试仍按旧 PHP `real_ip()` 断言 `/do.php` 的精确访客 IP 分流**

- **现象**：v1.29.0 发布后在 CNB 预览环境运行 `tests/integration/link_rules_test.py` 稳定 35 passed / 2 failed：「PHP: iPad UA 命中 A/B 规则且符合 crc32(uid|访客IP) 确定性分流」与「PHP: 同一访客重复请求 A/B 目标稳定（粘滞）」。两条断言期望 `crc32(uid|203.0.113.5)` 对应的目标，而实际写入 `click_logs.ip` 的访客地址为代理观测地址（如 `172.19.0.0`），落在另一个权重桶。产品行为正确：`/do.php` 自 v1.29.0 起由 Go 统一处理，与 `/r/:code` 共用同一跳转管线。
- **根因**：旧 PHP 时代 `do.php` 通过 `real_ip()` 读取客户端自带的 `X-Forwarded-For`，测试可伪造 `203.0.113.5` 精确断言分桶；单栈后 nginx 按 `deploy/docker/snippets/dwz-proxy.conf` 统一以 `$remote_addr` 覆盖 `X-Forwarded-For`（防止伪造 IP 绕过限流），两条路径只能看到代理观测到的对端地址。原断言是旧实现的副作用而非产品回归（标签 E2E 中恰好落入同一 50% 权重桶而偶发通过）。
- **修复**：`tests/integration/link_rules_test.py` 的 `/do.php` A/B 断言改为「命中 A/B 规则、重复请求粘滞、属于配置目标、与 Go `/r/:code` 路径结果一致」，同步更新文件头与 `visit_php` 注释；删除不再使用的 `ab_expected()` 与 `zlib` 导入。精确的 `crc32(uid|ip)` 分桶公式改由 `backend/internal/pkg/link_rules_test.go` 新增的 `TestPickABTargetDeterministic` 锁定（50/50 与含空目标/零权重的 30/70 加权样例、粘滞性）。版本号同步 1.29.1（package / lock / OpenAPI / Helm Chart / 浏览器回归断言 / README），无生产代码与数据库迁移变化。
- **验证**：本地 Go 全量单测（含新增 A/B 确定性断言）与门禁、PR 六项检查、标签全栈 E2E（`link_rules_test.py` 37/37、`dual_stack_contract_test.py` 13/13 及其他套件全部通过）、GHCR 多架构镜像、CNB verify/master 构建、CNB 预览环境全套集成测试重跑。

## v1.29.0 — 2026-12-21

**Go 彻底单栈化：移除 PHP 运行时，历史 `.php` 公网入口全部由 Go 承接**

- **Go 侧等价重写（历史 URL 保持不变）**：`api.php`（单条建链 / 匿名一次性 `claim_token` / 会员 CSRF / 域名选择 / 有效期、生效时间、最大访问次数 / 违规拦截 / `txt` 输出 / 限流与 409/422 语义）、`batch.php`（登录 + 邮箱验证 + CSRF 门槛、逐条结果、同会员 URL 复用、超限结构化明细、批量密码）、`member.php`（签名会话 Cookie + 会话级 CSRF、注册/登录/注销/改密/改邮箱/注销账号、`my_links`、设备会话 `member_sessions` 与 JWT `jti`、2FA/恢复码、限流与账号锁定）、`report.php`（同源校验、蜜罐、10 次/小时限流、24h 去重、16 位查询编号、受理结果查询 JSON/HTML、隐私字段白名单）、`do.php`（复用 `/r/:code` 跳转管线，`uid` 不作为转发参数；多段短码、密码页/解锁 Cookie、访问上限、条件规则、查询透传、OG 预览、错误页与点击统计一致）、`index.php`（按 `system_configs.is_public` 渲染首页 SEO/OG/Twitter/JSON-LD/站长验证/统计脚本/版权备案，内嵌同步模板）、`sitemap.php`/`sitemap.xml`（动态 urlset）、`rum.php`（CWV 聚合、限流、8MB 轮转、恒 204）、`stats.php`（默认禁用 404；令牌保护开启后显示 wjoy_log 统计并脱敏 URL，新增 `stats.enabled`/`stats.token` 配置）。原 `includes/*` 逻辑（URL 校验与 SSRF 分类、违规词库、`public_short_url`、错误码文案、限制桶）逐项对齐；`api.php`/`batch.php` 仍写入 `short_urls` 并镜像 `wjoy_log`。
- **初始化 / 迁移 / 镜像 Go 化**：`deploy/docker/init.php` 移植为 `backend/cmd/initdb`（等待 MySQL、建库、生成 0644 `config.yaml`、下载 GeoIP、调用 `migrate -all`、创建/重置管理员并绑定 `super_admin`/默认工作区；校验 `DB_PASSWORD`、`ADMIN_PASSWORD`≥8、库名与可信代理）；init 镜像改为 `golang` 构建 + `alpine:3.20` 运行时，移除 PHP 8 CLI / mysqli；`backend/migrations/php/legacy_schema.php` 的数据依赖逻辑移植到 `internal/migration/legacy_schema.go`（缺列补齐、base64 旧链解码、`url_hash` 回填、数据无冲突时才建唯一索引），迁移注册键改为 `php/legacy_schema.sql`，`LegacyKeys` 把 `php/legacy_schema.php` / `legacy_schema.php` 识别为别名（既有库不重跑）；迁移工具移除 PHP 解释器 preflight/`applyPHP`/`runPHP`；Web 镜像改为纯 `nginx:alpine`（不再安装 PHP-FPM/supervisord，不再复制 PHP 源码、`includes/`、`migrations/` 或生成 `config.php`），Nginx 将 `/`、`/index.html`、历史 `.php` 入口、`/sitemap.xml` 全部反代 Go；`frontend/nginx.conf`、`nginx.example.conf`、`.htaccess`、Compose、Helm frontend（移除 `config.php` 等待/挂载）同步更新。
- **删除 PHP 源码与工具链**：删除根目录与 `includes/` 全部 PHP、`api_proxy.php`、`setup.php`、`config.sample.php`、`phpstan.neon`/`phpstan-baseline.neon`、`tests/php/`、`deploy/test_api_proxy_content_type.php`、`migrations/build_assets.php`、`migrations/webhook_worker.php`；静态资源构建改为 `ops/build_assets.mjs`（与旧压缩算法逐字节一致，同步 `assets/brand.css` → Go 内嵌副本与 `index.html` → `web_index.html`，校验 `assets/*.min.*` 与 `web_index.html` 漂移）；GitHub `test-gate` 移除 PHP 阶段并把 Python SDK 测试独立成 `sdk` job；CNB 流水线移除 PHP 语法/PHP 单测/PHPStan/api_proxy 阶段，前端阶段加入 `node ops/build_assets.mjs --check`；drill 镜像移除 php83 依赖（rev 8），`check_manifest.sh` 改为断言词库由 Go `go:embed` 且 drill 镜像不再装 PHP。
- **部署脚本与文档**：`deploy.sh` 只上传静态清单与 Go 二进制（不再上传 PHP/词库到 `/etc/dwz`）；`deploy/manifest.txt` 收敛为 10 个静态文件 + `assets/`、`site/`；`deploy/selfcheck.sh` 第 6 节改查后端 `config.yaml` 的 `jwt.member_secret` 与 `redis.addr`；`deploy/e2e.sh` 移除 PHP 文件限流桶清理并接入 `v129_test.py`；`ops/one_click_migrate.sh` 移除 PHP `config.php` 读取与 webhook worker/PHP 密钥提示；`deploy/release.sh`/`restore.sh`、种子与迁移 SQL 注释、`README.md`/`README.en.md`、`SECURITY.md`、`CONTRIBUTING.md`、Helm README 与产品站描述同步更新（历史版本段落保留原貌）。
- **测试与门禁**：新增 `backend/internal/handler/legacy_front_test.go`（会员全生命周期 / 2FA 与恢复码 / 限流与锁定、`api.php` 校验/去重/续期/配置开关/域名、`batch.php`、`report.php`、`do.php`、首页 SEO 渲染、sitemap、RUM、stats、辅助函数）、`cmd/initdb/main_test.go`、`internal/migration/legacy_schema_test.go`；更新 `brand_pages_contract_test.go`（新增首页内嵌模板一致性）、`migration/registry_test.go` 与迁移工具测试；新增 `tests/integration/v129_test.py`（单栈入口、首页配置热更新、sitemap、RUM、stats、方法门控、匿名建链与双路径跳转）；Go 覆盖率 51.3% → 54.6%；OpenAPI 版本 1.29.0 重新生成；无新增数据库迁移（沿用 53 个迁移版本，旧 `php/legacy_schema.php` 记录按别名兼容）。

## v1.28.1 — 2026-12-21

**修复：v1.28.0 标签全栈 E2E 中额外路径转发被完整短码格式校验拦截、短码格式错误文案未更新（v1.28.0 已废弃，请使用 v1.28.1）**

- **现象**：v1.28.0 标签全栈 E2E 中此前 17 个套件全部通过（自检、迁移演练 41 基线、`php_entry_test.py` 等），仅新增 `v128_test.py` 失败 8 项（38 passed / 8 failed）：① 带点号的额外路径 `/fwXXXX/docs/guide.html`、`/pwdXXXX/2026/07` 返回 404 —— `Redirect` 在解析前用完整短码格式（仅允许 `[a-z0-9_-]` 与 `/` 分段）校验了整条路径，点号与任意额外路径字符被直接拒绝（而纯字母额外路径 `/mktXXXX/other`、会员 `/memXXXX/docs` 反而通过，暴露了该缺陷）；② 「4 段短码被拒」断言提示包含「1-3 段」，但服务层 `ErrCustomCodeFormat` 文案仍是 v1.27 的「需为 3-16 位…」；③ 测试自身把多段密码短码第一段写成 2 位 `pw/`（新规则每段至少 3 位）。产品核心创建/跳转/会员/导入路径正常。
- **修复**：`pkg.IsPlausibleCodePath`（仅校验第一段）+ `Redirect` 仅在整条路径本身是合法短码格式时做精确查找、否则直接走前缀转发（额外路径允许 `.` 等任意路径字符）；`resolveWithForwardPath` 同样跳过非格式路径的精确查询；`ErrCustomCodeFormat` 文案更新为「需为 1-3 段、每段 3-16 位…」；`v128_test.py` 多段密码短码改用 `pwd/<suffix>`；补充 `TestIsPlausibleCodePath` 与带点号额外路径的单元断言。版本号同步 1.28.1（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart / 浏览器回归断言 / README）。
- **验证**：标签全栈 E2E（含 `v128_test.py`、Firefox / WebKit 真实栈冒烟、selfcheck、迁移演练、恢复演练与 k6）、GHCR 多架构镜像、CNB 构建与预览全部重跑。

## v1.28.0 — 2026-12-21（已废弃，请使用 v1.28.1）

**多段短码（1–3 段，如 `promo/2026`）、额外路径转发（`forward_path`）与 Firefox / WebKit 跨浏览器冒烟**

- **多段短码**：自定义短码格式由单段 3–16 位扩展为 **1–3 段、每段 3–16 位**（`^[a-z0-9][a-z0-9_-]{2,15}(/[a-z0-9][a-z0-9_-]{2,15}){0,2}$`，总长 ≤ 50），例如 `promo/2026`、`sale/2026/launch`。首段仍受系统保留路径名单约束（`admin/promo`、`member/xxx` 被拒绝），旧单段短码与自动生成短码全部继续有效；管理台 / 会员端 / 公开 API / 导入与导入预览 / PHP `api.php` / `do.php` / `report.php`、Nginx（Docker Web、前端容器、示例配置）与 `.htaccess`、公开首页脚本（`assets/app.js` 重建 `app.min.js`）、OpenAPI 与文档全部对齐。跳转路由由 `/r/:code` 改为 `/r/*code`，根路径 Nginx 正则允许短码后带额外路径并排除保留顶层路径（含子路径）。
- **额外路径转发 `forward_path`**：`short_urls` 新增布尔列，`LinkOptions` / `LinkUpdateOptions` 与三态更新语义（省略=不修改，true/false 显式设置）贯通管理台创建/编辑、会员中心创建/编辑（`POST /member/api/links`、`PUT /member/api/links/{id}`）与公开 API。开启后 `/<短码>/<额外路径>` 与 `/r/<短码>/<额外路径>` 会把额外路径追加到跳转目标路径（保留目标查询串与 fragment；再按 `forward_query` 合并访客查询串、按 `conv_track` 追加 `dwz_cid`），例如 `promo` → `https://e.test/base?x=1` 访问 `/promo/2026/report` 得到 `https://e.test/base/2026/report?x=1`。解析顺序：先精确匹配完整短码；未命中再按最长 `/` 前缀查找启用 `forward_path` 的短码并把剩余路径作为额外路径；未开启时额外路径返回 404 品牌错误页。多段短码的密码解锁 Cookie 名称用 `~` 替换 `/`（`dwz_plink_pw~2026`）。管理台「编辑短链」与会员中心创建/编辑新增「额外路径转发」开关。
- **迁移**：`backend/migrations/add_v128_multiseg_paths.sql`（锚点 `add_v126_member_extras.sql`）：`short_urls.uid`、`wjoy_log.uid`、`violation_reviews.uid`、`conversions.uid` 放宽为 `VARCHAR(64)`；`short_urls` 新增 `forward_path TINYINT(1) NOT NULL DEFAULT 0`（幂等，重复执行安全）。
- **跨浏览器冒烟**：`tests/ui/browser_regression.py` 支持 `UI_BROWSER=firefox|webkit` 与 `UI_SMOKE=1`（管理台仪表盘壳层/菜单/引导、短链列表、会员中心概览与数据中心页签），`tests/e2e/real_backend_e2e.py` 支持 `E2E_BROWSER` 与 `E2E_SMOKE=1`（真实栈登录页 → 管理员登录 → 仪表盘 → 短链列表 → 会员登录页 → 举报页）；GitHub `test-gate` 安装三引擎浏览器并在 Chromium 完整回归后运行 Firefox / WebKit 冒烟，`e2e.yml` 置 `E2E_CROSS_BROWSER=1` 在真实栈运行两引擎冒烟；CNB 浏览器回归阶段（Playwright 镜像自带三引擎）同样追加 Firefox / WebKit 冒烟。
- **测试与门禁**：Go 新增 `handler/redirect_forward_test.go`（`appendForwardPath`、`resolveWithForwardPath` 精确优先/前缀回退/关闭开关 404、通配路由端到端、解锁 Cookie 名称）并更新短码 / fuzz / 导入 / 路由测试；Go 覆盖率 51.1% → 51.3%（棘轮基线同步）。PHP 单测 228、PHPStan 0 error（多段规则同步到 `validate_custom_code` 等）。新增 `tests/integration/v128_test.py` 并接入 `deploy/e2e.sh`（多段短码创建与根路径/`/r/`/`do.php` 双路径、非法与保留路径、`forward_path` 追加/与查询透传叠加/精确优先/未开启 404/PUT 三态、多段密码解锁、会员端与导入预览、清理）。`deploy/selfcheck.sh` 关键迁移 27→28 并新增 `forward_path` 与 4 个 `uid` 64 位列校验；`deploy/ci_migrate_drill.sh` 基线 40→41、修复演练覆盖 `forward_path` 与 `uid` 列恢复。浏览器回归 256→259（Chromium 259/259 实测）+ WebKit 冒烟 3/3 本地实测（Firefox 由 CI Linux 验证）；vitest 125→126；OpenAPI 202 路径 / 255 操作并重新生成产物；中英文 README / SECURITY / API 文档新增 v1.28 章节；版本号 1.28.0（package / lock / OpenAPI / Helm Chart）。
- **升级备注**：应用迁移 `add_v128_multiseg_paths.sql`（升级重启 init 自动执行）；无新增配置项；`web` 镜像内 Nginx 短码/额外路径正则与 `assets/app.min.js` 随镜像更新；自行维护 Nginx / Apache 的部署请同步 `nginx.example.conf` 与 `.htaccess` 中的短码正则。

## v1.27.3 — 2026-12-21

**修复：v1.27.2 标签全栈 E2E 中新增 v127_test.py 的管理端导入预览样例误带表头行（v1.27.2 已废弃，请使用 v1.27.3）**

- **现象**：v1.27.2 标签全栈 E2E 中其余套件全部通过（含 selfcheck、迁移演练、`php_entry_test.py` 153/0、v121~v126），仅新增 `v127_test.py` 的「导入预览：新规则短码可导入、保留路径与非法短码逐行报错」一项失败（42 passed / 1 failed）：管理端通用 CSV 导入与预览按行解析、不跳过表头（只有会员端 `parseMemberImportRows` 跳过模板表头），样例多写了一行 `url,title,custom,expire_days` 表头，于是返回 total=5 / valid=1 / invalid=4。产品接口行为正确。
- **修复**：`tests/integration/v127_test.py` 的管理端导入预览与正式导入样例移除表头行，改为纯数据行（与 `v123_test.py` 的管理端 CSV 写法一致）；版本号同步 1.27.3（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart / 浏览器回归断言 / README），无功能与迁移变化。
- **验证**：标签全栈 E2E（含 `v127_test.py`、`php_entry_test.py`、selfcheck、迁移演练、恢复演练与 k6）、GHCR 多架构镜像、CNB 构建与预览全部重跑。

## v1.27.2 — 2026-12-21（已废弃，请使用 v1.27.3）

**修复：v1.27.1 标签全栈 E2E 中 PHP 入口测试的「举报：非法短链格式」样例在新规则下已属合法格式（v1.27.1 已废弃，请使用 v1.27.2）**

- **现象**：v1.27.1 标签全栈 E2E 中 `php_entry_test.py` 仅「举报：非法短链格式 -> 400」一项失败（152 passed, 1 failed）：该用例提交 `target="not-a-short-link"`，旧规则（6–8 位 `[a-z0-5]`）下格式非法返回 400；v1.27 新规则允许 3–16 位 `[a-z0-9_-]`，`not-a-short-link`（16 位小写字母与连字符）成为合法格式，于是走查库流程返回 404「未找到该短链」（result 10026）。产品行为符合新规则；nginx 启动、自检与其他已执行套件全部通过。
- **修复**：`tests/integration/php_entry_test.py` 的非法格式样例改为真正不符合新规则的 `not a short link!`（含空格与感叹号），并把 `do.php 畸形短码` 列表中的 `abc` 换成 2 位 `ab` 以保持用例语义准确。版本号同步 1.27.2（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart / 浏览器回归断言 / README），无功能与迁移变化。
- **验证**：标签全栈 E2E（含 `v127_test.py`、`php_entry_test.py`、selfcheck、迁移演练、恢复演练与 k6）、GHCR 多架构镜像、CNB 构建与预览全部重跑。

## v1.27.1 — 2026-12-21（已废弃，请使用 v1.27.2）

**修复：v1.27.0 标签全栈 E2E 中 Web 容器 Nginx 因 map 块内未加引号的 `{2,15}` 正则无法启动（v1.27.0 已废弃，请使用 v1.27.1）**

- **现象**：v1.27.0 标签全栈 E2E 在环境启动阶段失败：`frontend-1` 的 nginx 报 `nginx: [emerg] unexpected "{" in /etc/nginx/http.d/default.conf:36` 并退出（`gave up: nginx entered FATAL state`），全栈 E2E 后续用例未执行。原因是 `deploy/docker/web/nginx.conf` 的 `map $uri $dwz_referrer_policy` 中两条新短码正则 `~^/r/[a-z0-9][a-z0-9_-]{2,15}$` / `~^/[a-z0-9][a-z0-9_-]{2,15}$` 未加引号，`{2,15}` 的 `{` 在 map 块中被 Nginx 当作配置块起始符；旧值用重复字符类 `[a-z0-5][a-z0-5]…` 书写、没有花括号，因此此前未暴露该问题。
- **修复**：为 map 中两条正则 key 加引号（`"~^/r/[a-z0-9][a-z0-9_-]{2,15}$" "no-referrer";`），并同步为 `frontend/nginx.conf` 的短码 `location` 正则加引号保持一致；补充注释说明 map 正则 key 必须加引号；新增契约测试 `backend/internal/handler/nginx_conf_contract_test.go`（`TestNginxMapRegexKeysAreQuoted`）扫描 `map` 块，防止未加引号的 `{...}` 正则再次进入配置。版本号同步 1.27.1（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart / 浏览器回归断言 / README）。
- **验证**：标签全栈 E2E（含 `v127_test.py`、selfcheck、迁移演练、恢复演练与 k6）、GHCR 多架构镜像、CNB 构建与预览全部重跑；产品短码规则与其余 v1.27.0 功能不变。

## v1.27.0 — 2026-12-21（已废弃，请使用 v1.27.1）

**短码规则统一升级：自定义短码 3–16 位 `[a-z0-9_-]` + 系统保留路径保护；迁移指南与解析器 Fuzz 收口**

- **自定义短码规则统一**：自定义短码由旧的 6–8 位 `[a-z0-5]` 升级为 **3–16 位小写字母、数字、连字符或下划线**（`^[a-z0-9][a-z0-9_-]{2,15}$`，以字母或数字开头），并拒绝与站点顶层路由 / 目录重名的系统保留路径（`admin`、`member`、`api`、`bio`、`public`、`scim`、`assets`、`media`、`site`、`health`、`metrics`、`includes`、`migrations`、`logs`、`backend`、`frontend`、`deploy`、`docs`、`ops`）。此前服务端仅允许 6–8 位 `[a-z0-5]`，而管理台表单已宣称 3–16 位字母 / 数字 / 下划线 / 连字符，导致 `promo`、`spring-sale`、`2026campaign` 等普通短词无法作为自定义短码；管理台与会员中心表单、管理端 / 会员端 / 公开 API、批量创建与导入预览、PHP `api.php` / `do.php` / `report.php`、Nginx（Docker Web、前端容器、示例配置）/ Apache 短码重写、公开首页脚本（`assets/app.js` 与重建的 `app.min.js`）、浏览器扩展、CLI、SDK 类型注释、OpenAPI 与双语文档全部对齐。保留路径在创建入口返回 400 并提示「该短码为系统保留路径，请更换」（PHP `api.php` 为 422 / 10006），导入场景回退自动生成短码。旧的 6–8 位短码、自动生成的 6 位 base-32 短码与历史短链继续有效：Go `/r/:code` 与 PHP `do.php` 跳转层只校验字符 / 长度格式、不套用保留名单，历史短码（即使恰好与保留路径同名）仍可通过 `/r/<code>` 或 `do.php?uid=<code>` 解析；根路径的保留路径名由 Nginx 交还应用自身路由（`/admin`、`/member` 等）。无需数据库迁移。
- **迁移指南（路线图文档残余项）**：README 中英文新增「从其他短链平台迁移（YOURLS / Kutt / Shlink / Bitly）」章节，覆盖各平台导出方式与来源选择、导入预览、短码映射与回退规则、旧域名切换建议、失败明细 CSV 重试、健康巡检核验与远端 API 拉取说明。
- **解析器 Fuzz（路线图测试残余项）**：新增 Go fuzz 目标 `FuzzCustomCodeValidation`、`FuzzShortCodeGeneration`、`FuzzLinkRulesEvaluation`（`internal/pkg/fuzz_test.go`）与 `FuzzParseForeignImport`、`FuzzParseYourlsSQLDump`（`internal/service/fuzz_import_test.go`）；种子语料随常规 `go test` 执行，已用 `-fuzz` 短时运行验证无崩溃。
- **测试与门禁**：Go 新增 `service/custom_code_test.go`（规则、边界、保留路径、前缀放行、跳转格式门、外部导入推导）并更新 YOURLS SQL 测试（`promo` 现为合法短码）；PHP `tests/php/function_test.php` 更新 `validate_custom_code` 用例（228 条断言）；新增 `tests/integration/v127_test.py`（管理台 3/16 位与连字符/下划线/数字 6-9 创建、保留路径与非法格式拒绝、根路径与 `/r/` 双路径跳转、导入预览与正式导入、会员创建与会员导入预览、PHP `api.php` 建链与双路径、保留路径拒绝）并接入 `deploy/e2e.sh`；更新 `v122_test.py` / `v123_test.py` 的 YOURLS 非法 keyword 样例（改用 2 位 `xy` / `ab`）；Go 覆盖率 50.8% → 51.1%（棘轮基线同步提升至 51.1%）；浏览器回归 253→256（管理台表单保留路径与连字符短码校验、会员创建提交自定义短码）；版本号 1.27.0（`frontend/package.json`、`package-lock.json`、`openapi.json`、Helm Chart）；`api.html` / `api.en.html` 新增 v1.27 章节并更新参数说明与开放路由表。
- **升级备注**：无新增数据库迁移与配置项；`web` 镜像内 Nginx 短码正则与 `assets/app.min.js` 随镜像更新；自行维护 Nginx / Apache 配置的部署请同步 `nginx.example.conf` 与 `.htaccess` 中的短码重写正则（`[a-z0-9][a-z0-9_-]{2,15}`）。

## v1.26.1 — 2026-12-21

**修复：v1.26.0 标签全栈 E2E 中真实后端 Playwright 脚本仍断言会员数据中心为 3 张 KPI 卡（v1.26.0 已废弃，请使用 v1.26.1）**

- **现象**：v1.26.0 标签全栈 E2E 的其余 15 个套件（含自检、迁移演练、新增 `v126_test.py` 57/57、v125 28/28 等）全部通过，仅 `tests/e2e/real_backend_e2e.py` 的「会员端: 数据中心渲染 KPI 卡」一项失败：v1.26 数据中心为对齐管理台新增了「环比变化」KPI 卡（累计点击 / 周期内点击 / 环比变化 / 短链总数），页面实际渲染 `kpi=4`、空数据不崩且趋势区走空状态；脚本断言仍写死 `count() == 3`。产品代码无缺陷。
- **修复**：`tests/e2e/real_backend_e2e.py` 将该断言改为 4 张 KPI 卡并补充注释；版本号同步 1.26.1（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart / 浏览器回归断言 / README），无功能与迁移变化。
- **验证**：标签全栈 E2E（含 v126 57/57）、GHCR 多架构镜像、CNB 构建与预览全部重跑。

## v1.26.0 — 2026-12-21（已废弃，请使用 v1.26.1）

**会员中心体验对齐：会员个人主页（Link-in-bio）、会员级 UTM 预设与数据中心增强（7/30/90 天、自定义区间、上期对比、浏览器分布、CSV 导出）**

- **会员个人主页（Link-in-bio）**：新增 `GET/POST /member/api/bio-pages`、`GET/PUT/DELETE /member/api/bio-pages/{id}`（会员会话 + 同源校验 + 会员限流）。迁移 `add_v126_member_extras.sql` 为 `bio_pages` 增加 `member_id` 列与 `(member_id, created_at)` 索引：会员只能列出、读取、编辑、删除自己创建的主页，他人主页与不存在的主页统一返回 `404`；管理台 `/admin/api/bio-pages` 只操作 `member_id = 0` 的工作区主页，两侧列表与详情互不可见。主页短路径继续全站唯一（与管理台共享命名空间、冲突 `409`），链接目标经 SSRF 校验（每页最多 50 条），头像仅接受通过 `POST /member/api/og-images` 上传的本站图片地址。公网 `GET /bio/{slug}` 与 `/bio/{slug}/go/{id}` 行为不变（仅发布状态可访问、SSR 转义、主页访问与链接点击计数）。会员中心新增「个人主页」页签，复用抽取出的共享管理组件 `components/BioPagesManager.vue`（管理台与会员端各自注入 API 函数，权限边界全部在后端处理器）。
- **会员级 UTM 预设**：新增 `GET/POST /member/api/utm-presets`、`PUT/DELETE /member/api/utm-presets/{id}`，按 `utm_presets.member_id` 隔离且每人上限 100 个；同名检查限定在本人范围，不同会员与管理台工作区可各自使用相同预设名称（迁移把唯一索引由 `(workspace_id, name)` 调整为 `uk_utm_presets_scope_name (workspace_id, member_id, name)`）。管理台 `/admin/api/utm-presets` 仅读写 `member_id = 0` 的工作区预设，跨会员 / 跨作用域的修改与删除返回 `404`。会员中心创建区新增可折叠 UTM 构建器：填写 `utm_source/medium/campaign/term/content`、套用 / 保存 / 删除个人预设，并「写入目标网址」后随短链创建提交。
- **会员数据中心范围与对比**：`GET /member/api/overview` 在原有 `days=7|30` 之外支持 `days=90` 与自定义闭区间 `from`/`to`（`YYYY-MM-DD`，必须同时提供、开始不晚于结束、结束不晚于今天、最长 366 天，非法返回 `400`）。响应新增 `from`、`to`、`previous_clicks`（紧邻的等长上一周期点击）与 `change_percent`（上期为 0 时为 `null`，否则为保留 0.1 的百分比）；`trend` 按所选区间逐日返回，`browsers` 与来源类型 / 设备 / 国家地区一同聚合且均排除机器人点击。会员中心数据中心新增「近 90 天」、日期范围选择（禁选未来日期）、环比 KPI（含上期提示）、浏览器分布与自适应日期标签。
- **会员统计 CSV 导出**：新增 `GET /member/api/stats/export`（与概览共用 `days`/`from`/`to` 参数与区间校验），返回 `text/csv` 附件 `member_stats.csv`（UTF-8 BOM），包含统计区间、短链总数、累计 / 周期 / 上期点击、环比变化、逐日趋势、点击 Top 10、来源类型 / 访问设备 / 浏览器 / 国家地区分布；CSV 文本单元格经公式注入转义，仅含当前会员名下短链数据。会员中心数据中心提供「导出统计 CSV」按钮，沿用当前所选日期范围。
- **测试与门禁**：Go 新增 `service/member_overview_range_test.go`（SQLite：区间/趋势分桶/上期对比/机器人与其他会员隔离/非法区间）与 `handler/v126_member_extras_test.go`（会员个人主页 CRUD/跨会员与管理台隔离/公网 SSR/点击与访问计数；会员 UTM 预设 CRUD/同名隔离/跨作用域 404/上限 100；概览区间参数与 CSV 导出含公式注入转义），覆盖率 49.7% → 50.8%（棘轮基线 47.0% → 50.8%）；新增 `tests/integration/v126_test.py` 并接入 `deploy/e2e.sh`；`deploy/selfcheck.sh` 关键迁移 26→27 并新增 v1.26 字段与索引检查，`deploy/ci_migrate_drill.sh` 基线 39→40、修复演练覆盖 `bio_pages.member_id`、`utm_presets.member_id` 与作用域唯一索引；浏览器回归 243→253（会员端 UTM 保存/写入与创建、数据中心 KPI/环比/浏览器/90 天/CSV 导出、个人主页创建/列表/删除）；公开英文词典 595→697 条并重建 `assets/public-i18n.js`；OpenAPI 197 路径 / 245 操作 → 202 路径 / 255 操作并重新生成产物；版本号 1.26.0（`frontend/package.json`、`package-lock.json`、`openapi.json`、Helm Chart）。
- **升级备注**：应用迁移 `backend/migrations/add_v126_member_extras.sql`（升级重启 init 自动应用）；无新增配置项与 Nginx 变更（`/bio/`、`/member/api/` 已在既有反代范围内）。旧版自动生成的公网个人主页与工作区 UTM 预设保持 `member_id = 0`，升级后照常工作。

## v1.25.1 — 2026-12-21

**修复：v1.25.0 集成测试脚本的点击队列时序与预览断言错误导致标签 E2E 失败（v1.25.0 已废弃，请使用 v1.25.1）**

- **现象**：v1.25.0 标签全栈 E2E 中新增的 `tests/integration/v125_test.py` 有两处脚本问题导致 6 项失败：(1) 转化上报在 `/r/:code` 302 后立即 POST，异步点击队列尚未把点击写入 `click_logs`，服务端按设计返回 404 `click_id not found`；(2) 「预览与正式导入口径一致」用例断言批内首行（自动生成短码、导入前未知）的 `existing_uid` 必须等于空字符串，而接口按 `omitempty` 省略该字段。产品代码与管理端/其他套件均正常（同次 E2E 其余 13 套件与自检 42 项全部通过）。
- **修复**：`v125_test.py` 转化上报改为与管理端 `v121_test.py` 相同的重试等待（404 时每 0.4 秒重试，最多 25 次）后再断言；口径一致用例改为断言 `duplicate` 行的提示包含「第 1 行」且 `existing_uid`（缺省视为空）与首行自定义短码一致。版本号同步 1.25.1（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart / 浏览器回归断言），无功能与迁移变化。
- **验证**：标签全栈 E2E（含 v125 28/28）、GHCR 多架构镜像、CNB 构建与预览全部重跑。

## v1.25.0 — 2026-12-21（已废弃，请使用 v1.25.1）

**会员中心收尾：CSV 导入三步向导（预览校验 / 失败明细 CSV）与本人短链转化归因数据**

- **会员导入预览接口**：新增 `POST /member/api/links/import/preview`（会员会话 + 同源校验 + 会员限流），与 `POST /member/api/links/import` 共用 `parseMemberImportRows`（`url,title,custom,expire_days`；同时修复模板表头 `url,title` 曾被当作数据行报错的问题）、210000 字节内容上限与 `batch.max_urls` 行上限，**不写入任何数据**。`memberApiService.PreviewImportLinks` 逐行镜像 `createLink` 判定：URL/SSRF 校验、违规词库（`blocked` 报错 / 其余仅警示，预览不写 `violation_reviews`）、有效期与自定义短码策略（`ValidateCreatePolicy` 空 URL 调用）、本人已有短链按成员作用域 URL 哈希复用（短码为空或相同 → `duplicate` + `existing_uid`，不同 → 报错）、批内同 URL 复用首个可导入结果（同样校验自定义短码冲突）、批内/已有自定义短码占用；响应 `{total,valid,invalid,duplicate,rows,total_rows,processed,truncated}`，`rows[]` 含 `index/url/title/custom/expire_days/status/message/warning/existing_uid`。
- **会员中心导入向导**：导入弹窗升级为「填写内容 → 预览校验 → 导入结果」`el-steps` 步骤条；预览步展示汇总标签、逐行状态表（目标网址 / 短码或复用短码 / 校验说明）与截断警告；结果步展示成功/失败汇总、逐行结果、**下载失败明细 CSV**（复用 `utils/importErrors.ts` 客户端生成，UTF-8 BOM）与**仅重试失败行**（回到第一步并回填失败网址）；新增「返回修改」。
- **会员转化归因数据**：`ConversionHandler` 抽出共用作用域查询后新增 `GET /member/api/conversions` 与 `GET /member/api/conversions/summary`（会员会话），按 `short_urls.member_id` 过滤（他人短链不可见；管理员工作区接口行为不变），支持 `event`/`uid`/`keyword`/`date_from`/`date_to`/`page`/`per_page`，会员明细不返回访客 `ip` / `user_agent`（按列选取，隐私最小化）。
- **会员中心「转化」页签**：导航新增 `转化`，展示转化事件总数 / 转化价值合计 / 归因短链数 KPI、按事件与按短链汇总表、可筛选分页的转化明细（时间/事件名/短码/价值/页面地址/附加数据）与接入提示；日期范围使用 `el-date-picker` daterange。
- **测试与门禁**：Go 新增 `service/member_import_preview_test.go`（逐行状态、已有复用/冲突、批内 URL 与短码冲突、跨归属短码占用、截断、不落库、与 `ImportLinks` 口径一致、模板表头跳过）、`handler/member_import_preview_handler_test.go`、`handler/member_conversions_test.go`（SQLite：会员隔离、隐私字段省略、筛选分页、汇总、401、管理员接口回归），覆盖率 49.7%；集成测试新增 `tests/integration/v125_test.py`（28 项：预览状态/不落库/截断/参数校验、预览与正式导入口径一致、转化点击→上报→会员明细/汇总/筛选/跨会员隔离/401）并接入 `deploy/e2e.sh`；浏览器回归 237→243（导入向导预览/确认/失败明细 CSV/重试、转化页签 KPI/明细/筛选）；OpenAPI 197 路径 / 245 操作并重新生成产物；版本号 1.25.0（`frontend/package.json`、`package-lock.json`、`openapi.json`、Helm Chart）；`api.html` / `api.en.html` 新增 v1.25 章节。
- **升级备注**：无新增数据库迁移与配置项；按常规更新 `init` / `backend` / `web` 镜像到 `v1.25.0` 并重启即可。

## v1.24.0 — 2026-12-21

**会员中心增长能力对齐：查询参数透传 / Open Graph 预览与图片上传 / 转化追踪 / 条件跳转规则**

- **会员创建/编辑短链对齐增长能力**：`POST /member/api/links` 新增 `forward_query`、`og_title`、`og_description`、`og_image`、`conv_track`；`PUT /member/api/links/{id}` 以三态语义（省略=不修改，空串/`false` 显式提交才清空或关闭）接收同名字段。校验复用管理端同款 `validateOGFields`（标题 ≤120 字、描述 ≤255 字、图片地址 ≤2048 字符且经 SSRF 校验）；`memberApiService.createLink` / `UpdateLink` 落库对应字段，`LinkOptions` / `LinkUpdateOptions` 与管理台、公开 API 共用语义。
- **自托管 OG 图片地址校验修复**：`validateOGFields` 对本部署 `/public/og-images/<token>` 上传返回的地址（主机与 `PUBLIC_BASE_URL` 完全一致、token 为 48 位十六进制）跳过通用 SSRF 主机校验。此前在本地/内网部署（公开基址为 `localhost`/内网地址）下，控制台上传得到图片 URL 后再保存到短链会被「预览图片地址不可用」拒绝；公网域名部署同样受益，且不放宽任何其他内网地址（纯函数 `isOwnOGImageURLFor` 单独单测）。
- **会员 Open Graph 图片上传**：新增 `POST /member/api/og-images`（会员会话 + 同源校验 + 会员限流），复用 `DecodeOGImageDataURL` 校验（PNG/JPEG/WebP/GIF ≤512 KB，拒绝 SVG）；迁移 `add_v124_member_growth.sql` 为 `og_images` 增加 `member_id` 列与 `(member_id, created_at)` 索引，按会员单独计配额（`OGImageMaxPerMember = 50`），与管理员工作区配额（200 张，`member_id IS NULL`）隔离统计；公网只读 `GET /public/og-images/{token}` 与孤儿每日清理不变。
- **会员条件跳转规则**：新增 `GET/PUT /member/api/links/{id}/rules`，仅允许操作本人名下短链（他人/不存在统一 404，防枚举）；与管理端共用 `pkg.ValidateLinkRules`、目标 URL SSRF 校验与 `LinkRuleStore.Replace`（写库 + 失效跳转缓存）；Go `/r/:code` 与 PHP `do.php` 求值一致。会员路由 `/links/:uid/stats` 通配符统一为 `:id`（gin 不允许同前缀混用 `:uid` 与 `:id`）。
- **会员中心界面**：创建区新增「查询参数透传 / 转化追踪」开关与可展开的「链接预览（可选）」面板（标题/描述/图片 URL/上传按钮）；编辑弹窗（加宽至 520px）加入同组开关与 OG 字段并回显；短链「更多」菜单与移动端卡片新增「条件跳转规则」，复用改为注入 `loadRules` / `saveRules` 的共享 `LinkRulesDialog`（管理台与会员端分别传入各自 API）；补充 13 条公开英文词典并重建 `assets/public-i18n.js`，开关带 `aria-label` 通过 axe 无障碍检查。
- **测试与门禁**：Go 新增 `service/member_growth_test.go`、`handler/member_growth_test.go`、`handler/member_link_rules_test.go`、`handler/og_image_member_test.go`（覆盖率 49.1%，≥ 基线 47.0%）；集成测试新增 `tests/integration/v124_test.py`（31 项断言：会员透传/转化双栈、OG 预览、三态更新、会员规则所有权/SSRF/双栈生效、OG 上传/304/配额隔离/自托管 URL 保存）并接入 `deploy/e2e.sh`；浏览器回归 231→237（会员端创建载荷、OG 面板、规则弹窗、编辑回显）；`deploy/selfcheck.sh` 关键迁移 25→26 并新增 v1.24 列检查，`deploy/ci_migrate_drill.sh` 基线 38→39 且修复演练覆盖 `og_images.member_id`；OpenAPI 194 路径 / 242 操作并重新生成产物；版本号 1.24.0（`frontend/package.json`、`package-lock.json`、`openapi.json`、Helm Chart）。
- **升级备注**：应用迁移 `backend/migrations/add_v124_member_growth.sql`（升级重启 init 自动应用）；无新增配置项；会员规则与 OG 上传沿用既有 `/member/api` 反代与严格 CSP，无需额外 Nginx 配置。

## v1.23.1 — 2026-12-21

**修复：v1.23.0 集成测试脚本 Cookie 处理器引用错误导致标签 E2E 失败（v1.23.0 已废弃，请使用 v1.23.1）**

- **现象**：v1.23.0 标签全栈 E2E 新增的 `tests/integration/v123_test.py` 因 `urllib.cookiejar.HTTPCookieProcessor` 引用错误（标准库必须经 `urllib.request` 访问）在登录前抛出 `AttributeError`，导致 E2E 失败；产品代码与其余套件不受影响。
- **修复**：改为 `urllib.request.HTTPCookieProcessor(jar)`（与 v122 等既有套件一致）。版本号同步 1.23.1（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart / 浏览器回归断言），无功能与迁移变化。
- **验证**：标签全栈 E2E（含 v123 11/11）、GHCR 多架构镜像、CNB 构建与预览全部重跑。

## v1.23.0 — 2026-12-21（已废弃，请使用 v1.23.1）
## v1.23.0 — 2026-12-21

**导入向导（预览校验 → 确认导入 → 失败明细 CSV）与 Webhook 官方食谱**

- **导入预览接口**：新增 `POST /admin/api/short-urls/import/preview`（权限 `short_urls.create`），与 `POST /admin/api/short-urls/import` 接收完全相同的请求体（`format`/`content`/`source`/`domain_id`，非 `generic` 来源可省略 `format` 自动识别）并共用解析与 500 行上限，但**不写入任何数据**；服务层 `ShortUrlService.PreviewImport` 逐行镜像 `BatchImport`/`createWithTitle` 的判定：空 URL、SSRF/DNS 校验、违规词库（`blocked` 报错、正文扫描类仅警示）、有效期与自定义短码策略、域名有效性、已有短链（URL 相同且短码为空/相同 → `duplicate` 并返回 `existing_uid`；短码不同 → 报错）、批内同 URL 复用首次结果（首次失败则后续同 URL 行返回相同错误）、自定义短码被已有短链或较早可导入行占用。响应 `data` 为 `{total,valid,invalid,duplicate,rows}`，`rows[]` 含 `index/url/title/custom/status/message/warning/existing_uid`。
- **管理台三步向导**：导入弹窗（文件模式）改为「填写内容 → 预览校验 → 导入结果」`el-steps` 向导，预览步展示汇总（共/可导入/复用已有/失败）与逐行状态表（目标网址、短码/复用短码、校验说明），确认后才真正导入；结果步新增「下载失败明细 CSV」（`utils/importErrors.ts` 客户端生成，UTF-8 BOM，列：序号、目标网址、标题、自定义短码、错误信息，按后端 `"<行下标>: <原因>"` 关联预览行还原）与「返回修改」；远端 API 拉取保持一步直连导入。新增 20 条英文词典与向导样式。
- **Webhook 官方食谱**：新增 `integrations/webhooks/README.md`（事件信封、`data` 字段、`X-Webhook-Signature: sha256=<HMAC-SHA256(secret, rawBody)>` 的 Node/Python 校验示例）与零依赖转发器 `integrations/webhooks/relay.mjs`（接收并校验签名后格式化为一行消息，按目标构造 Slack / Discord / 飞书 / 钉钉 / 企业微信 / ntfy / stdout 消息体，先响应 200 再异步转发避免阻塞 DWZ 投递队列）；`tests/integrations/webhook_relay_test.mjs`（4 项）接入 GitHub 与 CNB 前端阶段。
- **测试与门禁**：Go 新增 `service/import_preview_test.go`（正常/重复/错误/批内复用/首次失败连带/空列表，断言预览不落库）；集成测试新增 `tests/integration/v123_test.py`（11 项：预览汇总与逐行状态、预览不创建短链、YOURLS SQL 预览、预览口径与正式导入一致、导入后再次预览回显 `existing_uid`、缺格式/空内容/超 500 行拒绝）并接入 `deploy/e2e.sh`；前端 vitest 123→125（`buildImportErrorCsv`）；浏览器回归 228→231（预览汇总、确认结果与失败 CSV 下载内容断言，mock 新增 import/preview 与 import 处理器）；OpenAPI 192 路径 / 239 操作（`/import` 与 `/import/preview` 均带 `ImportRequest` 请求体 schema）并重新生成产物；版本号 1.23.0（`frontend/package.json`、`package-lock.json`、`openapi.json`、Helm Chart）；`api.html` / `api.en.html` 新增 v1.23 章节。
- **升级备注**：无新增数据库迁移；按常规更新 `init` / `backend` / `web` 镜像到 `v1.23.0` 即可。

## v1.22.1 — 2026-12-21

**修复：SAML HTTP-POST 回退页在 Web Nginx 下被 server 级 CSP 拦截（v1.22.0 已废弃，请使用 v1.22.1）**

- **现象**：v1.22.0 标签全栈 E2E 实测发现，经 `deploy/docker/web/nginx.conf` 反代访问 `GET /admin/api/auth/saml/login`（IdP 仅提供 HTTP-POST）时，响应同时带上 server 级 CSP（`script-src 'self'` / `form-action 'self'`）与 Nginx 的 `Referrer-Policy`；浏览器会同时拦截自动提交脚本与发往 IdP 的表单提交，导致 HTTP-POST 绑定回退在生产 Web 入口实际不可用。直接访问 Go 后端与单元测试不受影响。
- **修复**：`deploy/docker/web/nginx.conf` 在 `/admin/api/` 之前新增精确匹配 `location = /admin/api/auth/saml/login`，通过在本层声明 `add_header`（X-Content-Type-Options / X-Frame-Options / HSTS）断开 server 级 `add_header` 继承，由 Go 处理器输出逐响应 CSP（`script-src 'nonce-…'` + `form-action <IdP 源>`）、`Referrer-Policy: no-referrer` 与 `Cache-Control: no-store`。其余 API 与静态路径的 CSP 保持不变。
- **验证**：`tests/integration/v122_test.py`（经 Nginx 断言 CSP / nonce / 响应头）24/24 通过；标签全栈 E2E、GHCR 三镜像（amd64 + arm64）、CNB 构建与预览全部重跑。版本号同步 1.22.1（`frontend/package.json` / `package-lock.json` / `openapi.json` / Helm Chart），无新增迁移。

## v1.22.0 — 2026-12-21（已废弃，请使用 v1.22.1）

**收尾完善：SAML HTTP-POST 绑定回退与跨站 Cookie 修复 / YOURLS SQL 导出文件导入 / 完整英文 API 参考**

- **SAML HTTP-POST 绑定回退**：`GET /admin/api/auth/saml/login` 在 IdP 元数据仅提供 HTTP-POST 单点登录端点时不再报错，改为返回自动提交的 HTML 表单页（`SAMLRequest` + `RelayState`）；响应头 `Content-Security-Policy: default-src 'none'; script-src 'nonce-<每响应随机>'; form-action <IdP 源>; base-uri 'none'; frame-ancestors 'none'`，`Referrer-Policy: no-referrer`、`Cache-Control: no-store`，所有表单值经 HTML 转义；同时提供 HTTP-Redirect 时仍优先原 302 路径。服务层 `SAMLAuthRequest` 增加 `PostFormURL` / `SAMLRequest` / `RelayState` 字段并校验端点必须是 http(s) URL。
- **SAML 状态 Cookie 跨站修复**：真实 IdP 的 HTTP-POST 断言回调是跨站 POST，`SameSite=Lax` Cookie 不会被携带；现在 HTTPS 下 `dwz_saml_state` 使用 `SameSite=None; Secure`（纯 HTTP 本地环境保留 `Lax`），设置与清除属性一致。此前仅在测试 IdP 同站回跳时可完整登录的问题由此修复。
- **YOURLS SQL 导出文件导入**：`POST /admin/api/short-urls/import` 支持 `{"source":"yourls","format":"sql","content":"…"}`，纯文本解析（不执行 SQL）mysqldump / phpMyAdmin 导出的 `<prefix>yourls_url` 表 `INSERT ... VALUES`：支持显式列清单或标准列顺序（keyword、url、title、timestamp、ip、clicks）、单/双引号字符串、反斜杠与双写引号转义、字符集前缀（`_binary` 等）、`NULL` 与多行 VALUES；安全跳过注释、DDL、LOCK/SET 及其它表（如 `yourls_options`）的 INSERT。`format` 省略时对 `source=yourls` 自动识别 SQL；非法自定义短码（不符合 6-8 位 `[a-z0-5]`）回退自动生成；`sql` 格式用于非 YOURLS 来源返回 400。管理台导入弹窗新增「SQL 导出文件」格式、更新 YOURLS 提示文案，并新增「选择本地文件」按钮（浏览器本地读取 `.csv/.json/.sql/.txt`，≤3 MB，不向第三方上传）。
- **完整英文 API 参考**：新增根目录 `api.en.html`（与 `api.html` 全部章节、表格、示例一一对应的完整英文翻译，正文无中文残留），两页声明 `hreflang` 双向替代关系并在顶栏互链；`sitemap.php` 收录 `api.en.html` 并以 `xhtml:link` 标注语言替代页；`api.html` 同步新增「收尾完善（v1.22）」章节并更新导入 / SAML 说明与 `openapi.json` 简介指向双语参考。公开 i18n 运行时（`ops/public_i18n_runtime.js` → `assets/public-i18n.js`）升级：按 `<html lang>` 识别页面语言，无存储偏好时不再误翻译英文页；存在 `link[rel=alternate][hreflang]` 时语言切换与已存偏好直接跳转到对应语言页面（普通页面保持词典翻译 + 刷新原逻辑）。
- **门禁**：`ops/check_api_docs.mjs` 扩展为同时校验 `api.html` 与 `api.en.html`——方法/路径引用均存在于 OpenAPI、公开路由两份文档全覆盖、中英文端点集合逐条一致、英文正文除顶栏「中文」链接外不得出现中文字符；`api.en.html` 加入 `deploy/manifest.txt` 与 `deploy/docker/Dockerfile.web`（部署清单 19 个文件）。
- **测试**：Go 新增 `service/yourls_sql_import_test.go`（标准列顺序、列清单、转义、字符集前缀、注解/其他表跳过、格式自动识别与 10+ 错误分支）并扩充 `service/saml_test.go`（POST-only IdP 回退、SAMLRequest 解码、无 SSO 绑定/非 http 端点拒绝）、`handler/saml_test.go`（POST 表单页内容/CSP nonce/form-action/HTML 转义/状态 Cookie、HTTPS 下 `SameSite=None; Secure`、半成品请求拒绝）；集成测试新增 `tests/integration/v122_test.py`（24 项断言：英文 API 页与双语互链、YOURLS SQL 导入与错误、SAML POST 回退与 Redirect 优先）并接入 `deploy/e2e.sh`；浏览器回归 227→228（版本断言 1.22.0，导入弹窗选择 YOURLS 后校验 SQL 格式与本地文件按钮）；OpenAPI 191 路径 / 238 操作并重新生成产物；版本号 1.22.0（`frontend/package.json`、`openapi.json`、Helm Chart）。
- **升级备注**：无新增数据库迁移；按常规更新 `init` / `backend` / `web` 镜像到 `v1.22.0` 即可。自定义 Nginx 静态站点需确认上传新增的 `api.en.html`（仓库默认 `nginx.example.conf` / 镜像已包含）。路线图明确不跟进的转化支付/分销、多数据库引擎、Mercure/RabbitMQ 与 AI 能力仍保持不排期，PHP 彻底单栈化仍为长期立项。

## v1.21.0 — 2026-12-20

**企业身份与增长闭环：SAML 2.0 SSO / SCIM 2.0 供应 / Link-in-bio 聚合主页 / 转化归因与目标事件**

- **SAML 2.0 单点登录**：新增 `security.saml_*` 配置项（启用开关、IdP 元数据地址或内联 XML、SP Entity ID、按钮显示名、自动建号、默认角色、邮箱域名白名单、邮箱/姓名属性名）。公开端点 `GET /admin/api/auth/saml/status`、`GET /admin/api/auth/saml/metadata`、`GET /admin/api/auth/saml/login`、`POST /admin/api/auth/saml/acs`；基于 `github.com/crewjam/saml` 校验签名断言（IdP 元数据证书、受众、时间条件、InResponseTo），状态与 RelayState 封存在 HMAC 签名 Cookie（HttpOnly + SameSite=Lax + 10 分钟）；SP 签名密钥对自动生成并持久化到 `saml_sp_keys`（跨实例稳定），IdP 元数据 10 分钟缓存并按内容哈希失效；账号映射/绑定/自动建号与会话 Cookie 与 OIDC 同语义（`users.saml_subject/saml_issuer`），审计 `admin_saml_login`；登录页按状态接口并列展示 OIDC 与 SAML 按钮。ACS 为跨站 POST 表单，路由注册在管理台同源中间件之外并单独按 IP 限流。
- **SCIM 2.0 用户/组自动供应**：`/scim/v2/*` 静态 Bearer Token 鉴权（`security.scim_enabled` + ≥16 位 `security.scim_token` + `security.scim_default_role`；默认关闭，Token 掩码；禁用返回 404、Token 错误返回 401 + `WWW-Authenticate`）。实现 `ServiceProviderConfig`、`Schemas`、`ResourceTypes`、`Users` 与 `Groups` 的列表（`filter` 支持 `eq`/`co`、`startIndex`/`count` 分页）、创建、读取、PUT、PATCH（`active`、`displayName`、`name`、`emails`、`userName`、`externalId`、`members` 与对象值形式）与删除。Users 映射管理员账号（`users.scim_external_id` / `scim_user_name`，随机密码不可密码登录，授予默认角色并加入默认工作区）；Groups 映射角色（新建 `scim_<slug>` 自定义角色默认无权限，成员写入 `user_roles`；系统角色不可删除），冲突返回 409。Nginx 新增 `/scim/` 反代。
- **Link-in-bio 聚合主页**：迁移新增 `bio_pages` / `bio_links`；管理端 `GET/POST /admin/api/bio-pages`、`GET/PUT/DELETE /admin/api/bio-pages/{id}`（工作区隔离、slug 全局唯一、最多 50 个链接、链接经 SSRF 校验、头像仅允许本地上传的 `/public/og-images/:token`、更新时按 id 对账保留点击数）；公网 `GET /bio/{slug}` 输出 Go 服务端渲染 HTML（全转义、OG 标签、canonical、外置 `assets/bio.css` 满足严格 CSP、未发布 404 品牌页），`GET /bio/{slug}/go/{id}` 计数并 302；管理台新增「个人主页」菜单与视图（链接排序/头像上传/主题/发布开关）；Nginx 新增 `/bio/` 反代。
- **转化归因与目标事件**：迁移新增 `short_urls.conv_track`、`click_logs.click_id`（含索引）与 `conversions` 表；短链创建/更新（管理端与公开 API）接受 `conv_track`，跳转时 Go `/r/:code` 与 PHP `do.php` 回落路径均对非机器人访客生成 24 位十六进制 `dwz_cid` 并追加/覆盖到目标 URL、随点击落库；新增 `GET /conv.js`（落地页脚本，暴露 `window.dwzTrack`）、`OPTIONS`/`POST /public/api/v1/conversions`（CORS、8KB 请求体上限、IP 限流、事件名/数值/币种/元数据校验，只归因到真实且未删除短链的人类点击，访客 IP 遵循 `analytics.ip_storage_mode`）；管理端 `GET /admin/api/conversions`（事件/短码/关键词/日期过滤与分页）与 `GET /admin/api/conversions/summary`（总量、按事件、按短链，工作区隔离）。管理台新增「转化追踪」视图（指标卡、筛选、汇总表、事件明细与接入代码复制）；Nginx 新增 `/conv.js` 反代。
- **配置与前端细节**：系统配置页补齐 13 项 SAML/SCIM 设置的中文标签/说明与 118 条英文词典（含敏感项掩码、SAML XML 多行输入）；修复管理台新建短链表单的提交映射遗漏 `forward_query` / `og_*`（以及新增的 `conv_track`）导致创建时勾选只在编辑后生效的问题；管理台运行期词典新增「个人主页 / 转化追踪」菜单与页面文案。
- **测试与门禁**：Go 新增 `service/saml_test.go`、`handler/saml_test.go`、`handler/scim_test.go`、`handler/bio_test.go`、`handler/conversion_test.go`、`repository/saml_test.go`、`pkg/tracking_test.go`、`service/runtime_config_v121_test.go`（测试库采用纯 Go SQLite 驱动 `github.com/glebarez/sqlite`，无 CGO；覆盖 SAML 元数据/登录跳转/账号映射、SCIM Users/Groups 全生命周期、个人主页 CRUD/公网渲染/点击/隔离、转化上报/汇总/校验/隐私策略）；coverage 基线升至 47.0%；Go 依赖新增 `github.com/crewjam/saml v0.5.0`。PHP 单测 214→221（`append_tracking_param`）；集成测试新增 `tests/integration/v121_test.py` 并接入 `deploy/e2e.sh`；浏览器回归 221→227（个人主页创建、转化追踪页、SAML 按钮、表单转化开关）；自检关键迁移 25/25 + v1.21 对象断言；迁移演练基线 38 并覆盖 v1.21 删列/删表/删配置恢复；OpenAPI 191 路径 / 238 操作并重新生成产物；`api.html` 新增 v1.21 章节、SECURITY 补充边界说明；`ops/check_bundle_size.mjs` 首屏预算 160→165KB（新增词典与界面后实测 161.0KB）。
- **全栈 E2E 发现并修复**：① SCIM 分组成员写入在 `Table("user_roles")` + map 上使用 `OnConflict` 时 MySQL 驱动生成空 `ON DUPLICATE KEY UPDATE` 导致 500，改为带 schema 的 `userRoleRow` 结构体 upsert；② Docker/独立前端 Nginx 的根路径短码代理 `proxy_pass .../r$uri` 未附加 `$is_args$args`，根路径短链的访客查询串（含 `dwz_cid`）会在代理层丢失，已补齐并保留查询透传与转化归因。
- **升级备注**：应用迁移 `backend/migrations/add_v121_enterprise_growth.sql`；SAML/SCIM 默认关闭，需在「系统配置 → 安全与访问」填写并开启；主 Nginx 需包含仓库内置的 `/scim/`、`/bio/`、`/conv.js` 反代段（自定义反代请参照 `nginx.example.conf`）。YOURLS 核心 API 无全量列举端点，仍通过导出文件导入；PHP 彻底单栈化仍为长期立项（本轮未变）。

## v1.20.1 — 2026-12-20

**修复：PHP 渲染首页时语言切换脚本被统计清理正则误删（v1.20.0 已废弃，请使用 v1.20.1）**

- **现象**：v1.20.0 在 CNB 预览实测发现 PHP 渲染的首页（`index.php` → `home_render_html`）在未配置百度统计 / Google Analytics 时输出缺少 `<script src="./assets/public-i18n.js" defer>`，首页右下角语言切换按钮不出现；直接静态输出的 404 / report / privacy / terms / api / site 页与会员中心 SPA 不受影响。
- **原因**：`home_render_html` 在统计 ID 为空时用正则 `<!-- Google Analytics -->.*?</body>` 删除统计脚本段，而 v1.20.0 把 `public-i18n.js` 标签放在 GA 注释之后，被同一正则一并吞掉。
- **修复**：将 `public-i18n.js` 移到 `assets/app.min.js` 之后、百度统计注释之前（同时保留对统计脚本块的清理）；`tests/php/function_test.php` 新增回归断言「未配置统计 ID 时仍保留 `app.min.js` 与 `assets/public-i18n.js`」（PHP 单测 213 → 214）。其余功能与 v1.20.0 完全一致，版本号同步 1.20.1。

## v1.20.0 — 2026-12-20（已废弃，请使用 v1.20.1）

**收尾增强：国际化收尾 / 开放能力补齐 / 报表与体验增强 / 双栈契约收敛**

- **公开前台与会员中心语言切换**：新增 `frontend/src/i18n/public-en.json` 公共英文词典与 `ops/build_public_i18n.mjs` 生成的 `assets/public-i18n.js` 运行时（DOM 文本、`placeholder`/`title`/`aria-label`/`alt`、`<title>`、meta description/og 标签、`html lang`、动态节点观察；右下角悬浮 `English / 中文` 切换，偏好写入 `localStorage` + Cookie `dwz_locale` 并刷新生效）。首页 `index.html`、`404.html`、`report.html`、`privacy.html`、`terms.html`、`api.html`、`site/index.html` 均已引入脚本；会员中心（`frontend/src/member/App.vue` 右下角切换 + `member/i18n.ts` 运行时 DOM 翻译 + Element Plus `en` 语言包）复用同一份词典。管理台 EN 词典新增 380+ 条（全部视图模板文案、配置长说明、新功能界面），`translateText` 接入 `request.ts` 对服务端错误消息做词典翻译；`ops/build_public_i18n.mjs --check` 进入双 CI 门禁。说明：管理台静态模板文案已全量覆盖，前端脚本内的动态 toast / 后端动态文案依赖词典命中；API 参考正文的深层说明仍以中文为主，代码示例与字段名保持英文。
- **开放能力余项**：Webhook 事件新增 `member.registered`（会员注册，PHP `member.php` 注册成功派发）与 `violation.reported`（违规举报提交，PHP `report.php` 入库后派发，载荷仅含 id/uid/reason/ticket）；前端事件下拉补齐 `system.partition_alert` / `system.partition_ok`。公开 API 新增 `GET /public/api/v1/analytics/clicks`（旧别名同时可用）分页返回本工作区人类点击明细（`is_bot=0`），支持 `uid`/`link_id`/`date_from`/`date_to`/`page`/`per_page`，响应为公开投影（IP 遵循 `analytics.ip_storage_mode`）。
- **远端 API 导入（P1-4 补齐）**：新增 `POST /admin/api/short-urls/import-remote`（`source=shlink|kutt|bitly`、`base_url`、`api_key`、可选 `max_items≤500`），服务端经 SSRF 校验与安全 HTTP 客户端自动分页拉取（Shlink `/rest/v3/short-urls`、Kutt `/api/v2/links`、Bitly `/v4/bitlinks`），复用既有字段别名解析、批内去重、逐行错误报告与导入限流；YOURLS 官方核心 API 不支持列出全部链接，保持文件导入并给出明确提示。管理台导入弹窗新增「导出文件 / 远端 API 拉取」模式切换。
- **报表与分析增强（P2-2 补齐）**：新增迁移 `add_v120_features.sql`（`short_urls.is_demo`、`report_schedules`、`utm_presets`、`og_images`）。统计页新增**对比上期**（`utils/statsCompare.ts` 计算上一周期、ECharts 第二序列与环比摘要）、**分享链接**（`utils/statsShare.ts` 将粒度与日期写入查询串，打开即还原筛选）、**定时邮件报表**（`GET/POST/PUT/DELETE /admin/api/report-schedules` + `POST .../{id}/run`，日/周/月 09:00 由 Cron `send_report_schedules` 每 10 分钟检查到期计划并通过邮件 outbox 发送概览 + 趋势 + Top 10 + 地域/来源 HTML 报表；无 SMTP 时记录原因并推进 `next_run_at`）。CSV 导出扩展国家/地区分布与来源类型分布两个维度。
- **OG 预览图片本地上传（P2-1 补齐）**：`POST /admin/api/og-images` 接收 `data:image/...;base64` 图片（PNG/JPEG/WebP/GIF，≤512 KB，校验魔数与尺寸，拒绝 SVG 与类型不符内容），存储 `og_images` 表并返回 `GET /public/og-images/{token}` 公网只读地址（`immutable` 缓存 + ETag 304 + `nosniff`）；Cron `cleanup_og_images` 每日清理未被任何短链（含回收站）引用且超过 24 小时的图片。短链表单 OG 图片输入框旁新增「上传图片」按钮。
- **UTM 预设模板**：`GET/POST/PUT/DELETE /admin/api/utm-presets` 管理工作区级命名预设（重名 409/400 校验、至少一个参数）；短链表单 UTM 构建器新增预设下拉与「保存为预设」。
- **新装体验（P2-4 补齐）**：`POST /admin/api/demo/seed` 幂等生成 4 条 `is_demo=1` 的示例短链（随机目标查询串避免与真实短链冲突），`DELETE /admin/api/demo/cleanup` 只清理当前工作区示例数据；仪表盘新装引导卡片新增「生成示例数据 / 清理示例数据」。`GET /admin/api/system/geoip-check` 探测 ip2region 数据库并用样例 IP 解析国家，系统监控页新增「GeoIP 数据库」卡片与「一键检测」。
- **双栈契约与跳转层收敛（P2-5）**：新增共享契约 `tests/contracts/dual_stack_cases.json`（10 组：普通跳转 / 查询透传开关 / 未生效 403 / 一次性上限 / Bot 不计数不消耗额度 / OG 预览 / 密码解锁完整流程 / 禁用 410 / 未知短码 404）与 `tests/integration/dual_stack_contract_test.py`：每条用例分别对 Go `/r/:code` 与 PHP `do.php?uid=` 新建短链并断言状态码、Location、响应体标记与最终点击计数一致。`do.php` 支持 `$redirect_delegate_url`（Docker `init.php` 默认 `http://backend:8080`）：配置后把请求代理给 Go `/r/:code`（保留除 `uid` 外的原始查询串、POST 密码表单、Cookie/UA/Referer/X-Request-ID 与真实访客 IP，回放状态码与安全响应头），Go 不可用或超时自动回落本地 PHP 逻辑；Go 侧解锁 Cookie 显式输出 `SameSite=Lax` 与 PHP 对齐。
- **CLI / SDK 补齐**：`cli/dwz.py` 新增 `export`（全量分页导出 CSV / JSON）、`import`（CSV / JSON 文件按 100 条分批调用批量接口）、`health`（`GET /health`，无需 API Key）、`analytics clicks` 与 `config get/set/unset/list`（本机配置文件 `~/.config/dwz-shorturl/config.json` 或 `DWZ_CONFIG_PATH`，优先级 参数 > 环境变量 > 配置文件 > 默认值，列表密钥脱敏、文件 0600）。Python SDK 新增 `analytics_clicks` / `health`；Go SDK 新增 `ClickRecord` / `ClicksResult` / `ClicksQuery` / `AnalyticsClicks`。
- **工程门禁（P1-7 补齐）**：新增 Prettier 3（`.prettierrc.json`、`npm run format:check`，前端 `src` 统一格式化）并接入 GitHub / CNB 前端阶段；新增 PHPStan 2.4 级别 5 配置 `phpstan.neon` 与 `phpstan-baseline.neon`（扫描 `includes/`、根入口脚本与 `deploy/docker/init.php`，60 处存量告警入基线），双 CI 均执行 PHPStan；`build_public_i18n.mjs --check` 同步纳入门禁。新增 `.gitignore` 忽略 `.tools/` 与临时文件。
- **集成模板（P2-3 补齐）**：新增 `integrations/ios-shortcuts/README.md`、`integrations/alfred/`（`dwz.sh` + 配置说明）、`integrations/n8n/dwz-shorturl-create.json`（可导入 Workflow）与 `integrations/zapier/README.md`，更新 `integrations/README.md`。
- **测试与文档**：Go 单测新增 `service/remote_import_test.go`（Shlink 分页与鉴权头、Kutt/Bitly 字段与认证头、500 上限截断、401 错误、SSRF 拒绝）、`service/og_image_test.go`（PNG 通过、SVG/类型不符/超限拒绝、token 校验）、`service/report_schedule_test.go`（收件人解析、下次发送时间、报表 HTML 转义与内容）、`handler/geoip_check_test.go`（缺失/损坏数据库探测），`cmd/openapi` 路由映射补充 `report-schedules` / `utm-presets` 并重新生成 `openapi.json`（172 路径 / 208 操作）与生成产物；PHP 语法与 PHPStan 全过；Python SDK/CLI 测试 7→9 用例（clicks/health/export/import/config），Go SDK 测试补 `AnalyticsClicks`；前端 vitest 117→123（`statsCompare` / `statsShare`），`vue-tsc` / ESLint / Prettier 全过；新增 `tests/integration/completion_test.py` 与 `tests/integration/dual_stack_contract_test.py` 接入 `deploy/e2e.sh`；自检 24/24 迁移 + v1.20 对象断言，迁移演练基线 36→37 并覆盖删列/删表恢复；`api.html` 增补点击明细与 v1.20 章节，中英文 README、SECURITY、CHANGELOG 与版本号同步 1.20.0。

## v1.19.0 — 2026-12-20

**增长体验（查询透传 / OG 预览 / UTM / 新装引导 / 自定义报表）+ 管理台全视图英文覆盖 + ShareX/浏览器扩展**

- **查询参数透传**：迁移 `add_growth_features.sql` 为 `short_urls` 增加 `forward_query`、`og_title`、`og_description`、`og_image`；`POST/PUT /admin/api/short-urls`（及公开创建接口）支持新字段与三态更新。Go 侧 `pkg.AppendForwardQuery` 与 PHP `append_forward_query` 实现同一合并语义（目标已有同名参数时保留目标值、非法输入原样忽略），Go `/r/:code` 与 PHP `do.php`（排除路由参数 `uid`）双栈一致。
- **Open Graph 自定义预览**：Go `renderLinkPreviewPage` 与 PHP `link_preview_page_html` 在链接配置 `og_*` 且 UA 命中机器人/链接预览规则时返回 200 HTML 预览页（`og:title/og:description/og:image/og:url` + Twitter Card，全部转义、不内嵌外链图片、不消耗访问次数/不计点击），普通浏览器继续 302；`og_image` 经 `service.ValidateURL` SSRF 校验，长度上限 120/255/2048。
- **管理台体验**：短链表单内置 UTM 构建器（`utils/utm.ts` 纯函数，写入/覆盖五个 utm 参数并保留其它查询串与 fragment）；表单新增透传开关与三个 OG 字段；仪表盘新增可「不再提示」的新装引导清单（本地偏好持久化）；统计页新增保存筛选 / 自定义报表预设（`utils/reportPresets.ts` localStorage 命名保存粒度与日期范围、回填并配合 CSV 导出）；`api/short-urls.ts` 类型同步。
- **国际化扩展**：`i18n/index.ts` 新增运行时 DOM 翻译器（`translateDomNode` / `installDomTranslator`，跳过 `script/style/code/pre/textarea/[data-no-i18n]`，MutationObserver 覆盖动态渲染）并由 `App.vue` 挂载，同一份 EN 词典新增 315 条管理台业务页面高频文案（导航、按钮、表头、状态、表单、国家/地区、新装引导、UTM/OG 字段等），英文模式下全部视图的常见界面元素即时切换。
- **客户端集成产物**：新增 `integrations/sharex/dwz-shorturl.sxcu`（ShareX 自定义上传器）与 `integrations/browser-extension/`（Manifest V3 扩展：设置页存储服务地址/API 密钥，弹窗带入当前标签页 URL、创建短链并复制结果）及 `integrations/README.md` 使用说明。
- **测试与文档**：Go 新增 `pkg/forward_query_test.go` 与 `handler/growth_test.go`（OG 预览转义/回退/无图 summary）；PHP 单测 202 → 213（透传合并、目标优先、fragment、uid 排除、OG 转义与回退）；新增 `tests/integration/experience_test.py`（真实栈：透传 Go/PHP 双路径、关闭透传、OG 双路径预览页、普通浏览器 302、SSRF 拒绝内网图片、清空 OG 恢复 302）接入 `deploy/e2e.sh`；前端 vitest 112 → 117（UTM/报表预设）；浏览器回归 216 → 221（新装引导展示与「不再提示」、UTM 构建器写入与透传/OG 表单项、报表预设保存写入 localStorage）；自检 23/23 迁移 + 4 列断言，迁移演练基线 36 条并覆盖删列恢复；`api.html`/中英文 README/SECURITY/CHANGELOG 同步；版本号同步 1.19.0。

## v1.18.0 — 2026-12-20

**开放生态：Python / Go SDK、命令行工具、在线调试 Try-it 与三方短链导入器**

- **三方短链导入器**：`POST /admin/api/short-urls/import` 新增可选 `source`（`generic` 默认 / `bitly` / `yourls` / `kutt` / `shlink`），非通用来源由 `service/foreign_import.go` 解析：CSV 表头与 JSON 字段大小写/空格/下划线/连字符归一（Bitly `long_url/Long URL/Link` + `Title` + `Back half`；YOURLS `keyword/url/title`；Kutt `target` + `customurl/slug` + `description`；Shlink `longUrl/shortCode/title`，支持 `shortUrls.data` 嵌套 JSON 及 CSV 从 `Short URL` 末段推导短码）；`format` 省略时按内容自动识别 JSON/CSV；不合法或冲突的自定义短码回退自动生成；逐行复用既有 SSRF 校验、短码规则、批内去重、限流与逐行错误报告。管理台「短链管理 → 导入」弹窗新增「导入来源」下拉（自动切换默认格式与字段说明），`api/short-urls.ts` 透传 `source`。
- **SDK 与命令行工具**：新增零第三方依赖 Python SDK `sdk/python/dwz_shorturl.py`（`DwzShortUrlClient` + `DwzApiError`，覆盖创建/批量/列表/详情/续期/删除与 6 个只读统计接口，携带 `X-API-Key` 与 `X-DWZ-API-Version: v1`）；命令行工具 `cli/dwz.py`（`create / batch / list / get / renew / delete / analytics overview|trend|top|countries|referrers|link`，支持 `--json`、`DWZ_BASE_URL` / `DWZ_API_KEY` 环境变量、退出码与错误输出）；新增 Go SDK 独立模块 `sdk/go`（包 `github.com/motao123/dwz-shorturl/sdk/go/dwz`，仅标准库，`NewClient` / `WithHTTPClient`，`*APIError` 携带 HTTP 状态、业务码与 data，覆盖全部短链与只读统计方法）。CI 接入：GitHub `test-gate` 的 Go job 增加 Go SDK 测试、PHP job 增加 Python SDK/CLI 测试；CNB Go 阶段同步运行 Go SDK 测试。
- **在线调试 Try-it**：「API 文档」页新增交互式调试卡片：选择公开 API v1 端点（创建/列表/详情/删除/统计概览/Top/单链统计）、填写 API 密钥（仅存本机 localStorage）、路径参数、查询串与 JSON 请求体，直接经 `fetch` 发起真实请求并展示 HTTP 状态与格式化响应体；新增 `data-testid`（`tryit-endpoint/apikey/path/query/body/send/status/result`）。
- **测试与文档**：Go 新增 `service/foreign_import_test.go`（四种来源 CSV/JSON、BOM、带逗号引号标题、Shlink 嵌套结构、自定义短码推导与非法丢弃、缺列/结构错误/非法格式）；`sdk/go/dwz/client_test.go` 覆盖全部端点、请求头、查询串与 `*APIError`；`tests/sdk/python_test.py` 覆盖 Python SDK 与 CLI 子进程（创建/列表/统计/删除、403/404 错误、缺失密钥退出码、`--api-key` 覆盖环境变量）；浏览器回归新增 3 项（导入来源 5 项下拉、Try-it 发送并展示响应、携带 X-API-Key 调用规范公开接口）213 → 216；覆盖率基线 41.5% → 42.0%；`api.html`、中英文 README 与 CHANGELOG 同步；版本号同步 1.18.0。

## v1.17.2 — 2026-12-20

- **修复条件重定向集成测试 A/B 用例对 `X-Forwarded-For` 的错误假设（测试稳定性，产品逻辑无变更）**：Docker 的 nginx 按 `deploy/docker/snippets/dwz-proxy.conf` 把 `X-Forwarded-For` 覆写为 `$remote_addr`，Go 跳转路径始终看到代理观测到的客户端 IP，因此 v1.16.0 起 `link_rules_test.py` 中「按测试伪造的 XFF 计算 crc32(uid|ip)」的断言存在约 50% 随机失败（v1.17.1 标签流水线 E2E 被该偶发失败拦截，v1.17.1 与 v1.17.2 产品代码一致）。现改为：Go 路径断言命中 A/B 规则、目标属于配置集合且重复请求稳定粘滞（精确的 crc32 公式由共享契约矩阵与 Go/PHP 单测逐条锁定）；PHP 路径按其真实访客 IP（`real_ip()` 可还原 XFF）继续精确断言 crc32 分流公式与粘滞。版本号同步 1.17.2。

## v1.17.1 — 2026-12-20

- **修复 v1.17.0 的 OIDC 用户字段列名映射错误（E2E 发现）**：`model.User` 新增的 `OIDCSubject` / `OIDCIssuer` 未写显式列名标签，GORM 默认命名策略把连续大写缩写拆成 `o_id_c_subject` / `o_id_c_issuer`，与迁移 `add_oidc.sql` 创建的 `oidc_subject` / `oidc_issuer` 不一致，导致管理端创建/查询用户时 MySQL 报 `Unknown column 'o_id_c_subject'`（v1.17.0 标签流水线 E2E 失败，v1.17.0 发布产物已废弃，请使用 v1.17.1）。现为两字段补充 `column:oidc_subject` / `column:oidc_issuer` 标签；版本号同步 1.17.1。

## v1.17.0 — 2026-12-20

**企业单点登录（OIDC/SSO）与实时分析 SSE（事件流双栈推送）**

- **管理端 OIDC / SSO 登录**：新增迁移 `add_oidc.sql`（`users` 增加 `oidc_subject` / `oidc_issuer` 及组合索引 `idx_users_oidc`；新增 9 项 `security.oidc_*` 配置，默认关闭）。新增 `service/oidc.go`（发现文档与 JWKS 内存缓存 10 分钟、授权码 + PKCE S256、RS256/384/512·PS256·ES256/384/512 验签、未知 kid 自动刷新 JWKS、校验 issuer/audience/expiry(60s leeway)/nonce、要求 `email_verified`；幂等账号映射：已绑定 (issuer, subject) 直接登录、同邮箱本地账号自动绑定且已绑定其他身份时拒绝、未匹配时按开关自动建号并授予默认角色（默认 `viewer`）、邮箱域名白名单、同名用户名自动加后缀；随机密码哈希使 SSO 账号不可密码登录）、`repository/oidc.go`（事务化建号 + 授角）、`handler/oidc.go`（`GET /admin/api/auth/oidc/status|login|callback`，state/nonce/verifier/redirect 封存在 HMAC 签名的 HttpOnly Cookie，`/admin` 站内跳转白名单防开放重定向，回调复用登录设备会话记录与 HttpOnly 会话 Cookie，写审计 `admin_oidc_login`，失败跳回登录页带 `oidc_error` 提示）。`RuntimeConfig.OIDCSettings()` 实时读取配置；配置页新增 9 项中文标签/说明（`oidc_client_secret` 自动掩码）；登录页按公开状态接口展示「使用 {名称} 登录」SSO 按钮并支持 `oidc_error` 提示。
- **实时分析 SSE**：`GET /admin/api/stats/stream`（`stats.read`，按 `X-Workspace-Id` 当前工作区过滤）基于 Redis Pub/Sub 频道 `dwz:clicks` 推送非机器人点击（`event: ready` + `event: click` + 20s 心跳，`X-Accel-Buffering: no` 即时刷新；未配置 Redis 返回 503，未登录 401）。Go `ClickQueue` 新增 `SetOnHumanClick` 回调由 `main.go` 发布事件（仅人类点击）；PHP `record_click_analytics` 通过最小 RESP 客户端发布同一频道/载荷（`do.php` 读取 `workspace_id` 后传入），双栈实时流一致。管理台「统计分析」页新增「实时访问」卡片（本次会话计数、最近 30 条点击、连接状态灯、暂停/继续），`utils/clickStream.ts` 以 fetch 流式读取 + 指数退避自动重连实现。
- **测试**：Go 新增 `service/oidc_test.go`（httptest 模拟 IdP：发现/PKCE/令牌交换/验签/nonce/过期/未验证邮箱/JWKS 密钥轮换/自动建号幂等/邮箱绑定/冲突拒绝/域名白名单/关闭自动建号/禁用账号/用户名冲突）与 `handler/oidc_test.go`（state 签名篡改/开放重定向/完整登录→回调流程/各类失败跳转/无 Redis 降级），`runtime_config_test` 覆盖 OIDC 配置解析；新增 `tests/integration/realtime_stream_test.py`（真实栈：未登录 401、ready、Go 与 PHP 双路径点击推送、机器人不推送、清理）接入 `deploy/e2e.sh`；浏览器回归新增 3 项（未登录态 SSO 按钮、实时卡片收到推送、暂停/继续）210 → 213；前端 vitest 新增 `clickStream.spec.ts` 3 项（109 → 112）；自检 22/22 迁移 + 2 列 + 9 配置项，迁移演练基线 35 条并覆盖删列/配置恢复；OpenAPI 159 路径 / 191 操作与生成产物同步；`api.html` 新增 OIDC 与实时分析流章节，中英文 README / SECURITY 更新；版本号同步为 1.17.0。

## v1.16.0 — 2026-12-20

**条件重定向规则与 A/B 分流（Go + PHP 双栈一致 + 共享契约矩阵）**

- **规则模型与存储**：新增迁移 `add_link_rules.sql`（`link_rules` 表：`short_url_id/workspace_id/name/priority/enabled/conditions/action/target_url/targets`，按 (priority, id) 求值，随 `add_analytics_trust.sql` 之后执行）；每条短链 0–20 条规则，条件为 AND 组合——设备（`mobile/tablet/desktop`，User-Agent 识别）、语言（`Accept-Language` 前缀匹配并识别 `q=0` 显式拒绝）、国家/地区（ISO 3166-1 alpha-2，读取 GeoIP 数据库；GeoIP 未启用时不命中）、访客 IP（精确地址或 IPv4/IPv6 CIDR，IPv4-mapped IPv6 归一）、查询参数（`eq/ne/contains/present/absent`）；动作支持单一跳转（`redirect`）与 **A/B 权重分流**（`ab`，按 `crc32(uid + "|" + 访客IP) mod 权重和` 确定性粘滞，无状态、跨实例一致）。
- **Go 侧**：新增 `pkg/link_rules.go`（纯函数求值引擎 `EvaluateLinkRules` + 结构校验/归一化 `ValidateLinkRules`，含上限、语言/国家/IP/查询条件校验）与 `handler/link_rule.go`（`LinkRuleStore`：Redis `linkrules:<uid>` 缓存 5 分钟 + 保存后立即失效、事务化全量替换；`LinkRuleHandler` 暴露 `GET/PUT /admin/api/short-urls/:id/rules`，按工作区隔离、读取需 `short_urls.read`、保存需 `short_urls.update`，全部目标 URL 经 `service.ValidateURL` SSRF 校验，写审计日志 `link_rule_update`）；`RedirectHandler` 在密码校验与访问次数原子扣减之后、入队点击事件之前求值覆盖目标（国家通过点击队列同一 GeoIP 解析器获取）；`main.go`/`router.go` 完成装配与路由注册。
- **PHP 侧**：新增 `includes/link_rules.php`（与 Go 完全一致的求值实现、规则行读取与 `do.php` 入口 `link_rule_target_for_request`，升级窗口表不存在时自动回落默认跳转）与 `includes/geoip_region.php`（纯 PHP ip2region v1 读取器 + 与 Go 相同的 114 条中文国名→ISO 映射）；`do.php` 读取 `short_urls.id` 并在跳转前按规则覆盖目标（查询条件排除路由参数 `uid`，最终目标再做一次不解析 DNS 的合法性复核）；`api.inc.php` 新增 `$geoip_db_path` 默认值，`deploy/docker/init.php` 生成 `config.php` 时写入该路径，`docker-compose.yml` / `docker-compose.deploy.yml` 的 web 容器只读挂载 `geoip_data:/app/data`。
- **双栈契约测试矩阵**：新增 `tests/contracts/redirect_rules_cases.json`（58 条用例：设备/语言/国家/IP/CIDR 含 IPv6 与 v4-mapped/查询参数全部操作符/多条件 AND/优先级与同优先级排序/禁用与未知动作跳过/兜底规则/A/B 50-50、10-90、三目标、零权重跳过与粘滞校验），Go 单测 `TestRedirectRulesContract` 与 PHP 单测（`tests/php/function_test.php`）加载同一份用例逐条断言目标、规则 ID 与是否命中；PHP 单测同时覆盖 GeoIP 映射与未配置数据库回落。
- **管理台 UI**：新增 `components/LinkRulesDialog.vue`（规则卡片：名称、优先级、启用开关、设备多选、语言/国家/地区/IP 标签输入、查询参数条件行、跳转地址 / A/B 目标与权重行、校验提示与规则计数）；`ShortUrlList.vue` 操作列新增「条件跳转规则」图标与移动端「规则」按钮，保存后关闭并提示；新增 API 类型与 `listShortUrlRules` / `saveShortUrlRules`。
- **测试与文档**：新增 `tests/integration/link_rules_test.py`（真实栈：Go `/r/:code` 与 PHP `/do.php?uid=` 对设备/语言/查询参数/兜底规则逐条一致性、A/B 双栈命中同一目标且符合 crc32 公式、规则更新即时生效与清空回落默认长链、非法协议/设备/结构 400、跨工作区 404、结束时清理短链与临时工作区）并接入 `deploy/e2e.sh`；浏览器回归新增 7 项（弹窗空态、添加规则、设备与参数条件、A/B 分流、保存载荷、回显、校验拦截与清空）203 → 210；自检 21/21 迁移 + `link_rules` 表断言，迁移演练基线 34 条并覆盖删表恢复；`api.html` 新增条件重定向规则章节，中英文 README、SECURITY 与 CHANGELOG 更新；版本号同步为 1.16.0。

## v1.15.0 — 2026-12-20

**开放平台：只读统计 API（analytics.read）与 Webhook 生命周期事件扩展**

- **公开只读统计 API**：新增 `/public/api/v1/analytics/*`（旧 `/public/api/*` 别名保留并带弃用响应头）：`overview`（短链数/累计点击/今日新增/今日点击/活跃率）、`trend`（`granularity=hour|day|month`，`days` 或 `date_from/date_to`）、`top`（Top N 脱敏投影：id/uid/short_url/long_url/title/clicks/status/expire_at/created_at）、`countries`、`referrer-types`、`links/:id`（单链统计；跨工作区返回 404）。全部需要 API Key 持有新 scope **`analytics.read`**（独立范围，不被 short_urls.* 隐含、也不隐含 short_urls 权限），数据始终按密钥所属工作区隔离；管理台「API 密钥」权限选项同步新增「读取统计数据」。公开创建短链响应新增 `id` 字段便于直接查询单链统计；`api.html` 增补只读统计接口章节与示例。
- **Webhook 生命周期事件扩展**：订阅事件从 2 种扩展到 7 种——新增 `link.updated`（管理端编辑短链后）、`link.deleted`（管理端/公开 API 删除短链后）、`link.expired`（整点 `mark_expired` 任务标记过期后逐条派发，载荷含 expire_at）、`link.health_broken`（健康巡检首次由非失效转为失效时派发，载荷含 http_status/error/final_url）、`workspace.member_changed`（工作区成员添加/改角色/移除，载荷含 action/user_id/role）。全部走现有持久化队列（租约/退避/重试/告警），按链接或工作区归属路由到对应工作区订阅者；`CronService` 新增 `SetWebhookDispatchHook` 由 `main.go` 接线；前端订阅事件选项与投递记录/队列标签同步。
- **测试与文档**：新增 `tests/integration/open_platform_test.py`（分析接口返回与工作区隔离/脱敏、缺 scope 403、无 Key 401、旧别名弃用头、创建响应 id、`link.updated`/`link.deleted` 入队及载荷 uid、清理测试 API Key/Webhook/短链）接入 `deploy/e2e.sh`；Go 新增 analytics scope 独立性与 cron webhook 钩子单测；OpenAPI/前端生成产物与 JS SDK 同步重新生成；README（中英）、`api.html` 与 CHANGELOG 更新；版本号同步 1.15.0。

## v1.14.0 — 2026-12-20

**国际化文档与部署形态升级：英文 README / 界面截图 / 架构图 + 多架构镜像 / Helm Chart / Grafana 面板**

- **英文文档与产品展示**：新增完整英文版 [README.en.md](README.en.md)（中英文 README 顶部互链，`ops/bump_version.mjs` 同步更新两处发布标签示例）；新增 `media/architecture.svg` 架构总览图；基于真实运行栈抓取 10 张管理台界面截图（`media/screenshots/`：登录、仪表盘、短链管理、统计分析、工作区与成员弹窗、Webhook 投递队列、系统监控、统计可信配置），README 增加「界面预览」与「架构总览」章节。
- **多架构镜像（amd64 + arm64）**：`backend/Dockerfile`、`deploy/docker/Dockerfile.entrypoint` 使用 `--platform=$BUILDPLATFORM` + `TARGETOS/TARGETARCH` 交叉编译 Go 二进制（避免 arm64 QEMU 编译），`Dockerfile.web` 的 Node 构建阶段使用原生架构；`.github/workflows/docker-publish.yml` 增加 QEMU 步骤并将平台改为 `linux/amd64,linux/arm64`，init/backend/web 三镜像同时发布两种架构，支持 Apple Silicon、ARM 服务器与 NAS。
- **Helm Chart**：新增 `deploy/helm/dwz-shorturl`（Chart 1.14.0 / appVersion 1.14.0）：Secret、`config`/`geoip` 两个 PVC、init Job（`post-install,post-upgrade` hook：迁移 + 创建管理员 + 下载 GeoIP）、backend/frontend Deployment 与 Service、可选 Ingress，并带 `values.yaml`、`NOTES.txt` 与中文使用说明；backend/frontend 通过 initContainer 等待共享 PVC 中的配置文件，`config.yaml`/`config.php` 仍由 `init.php` 统一生成以保证与 Compose 行为一致。为支持集群内代理链，`init.php` 新增 `TRUSTED_PROXIES`（JSON 数组，默认沿用原值），同时写入 `config.yaml` 的 `public.trusted_proxies` 与 `config.php` 的 `$trusted_proxies`。
- **Grafana 面板**：新增 `deploy/grafana/dwz-shorturl-dashboard.json`（服务健康、点击队列/丢弃/Bot 忽略、Webhook 队列积压与 24h 结果、邮件 outbox、备份与演练新鲜度等面板，内置 `DS_PROMETHEUS` 数据源变量）及导入说明与指标对照表。
- **文档更新**：中文 README 增加界面预览、架构总览、Kubernetes（Helm）部署小节与监控面板说明；英文 README 覆盖功能亮点、架构、Compose/Helm/源码部署、升级迁移、备份恢复与安全说明；版本同步为 1.14.0。

## v1.13.2 — 2026-12-20

- **修复 E2E 集成测试未带浏览器 UA 导致 v1.13.1 标签流水线失败**：v1.13 默认开启机器人过滤后，`tests/integration/f1_f4_test.py`（F10 访问次数上限）与 `tests/integration/php_entry_test.py`（do.php 点击计数）仍使用 Python urllib 默认 UA（`Python-urllib/...`）访问短链，被识别为机器人而不消耗访问上限/不计数，导致断言失败；产品行为符合预期。现两个集成测试的请求助手在未显式指定 UA 时默认携带真实浏览器 UA（显式 UA 的用例不受影响），其余集成/浏览器 E2E 断言不变。版本号同步 1.13.2。

## v1.13.1 — 2026-12-20

- **修复 Docker 一键部署 init 生成的 config.yaml 缺少换行**：v1.13.0 在 `deploy/docker/init.php` 写入 GeoIP 配置段时误将 `"geoip:\n"` 写成 `"geoip://n"`，导致生成的 config.yaml 中 `geoip:` 与 `db_path:` 被拼成同一行，Docker Compose 部署的 backend 读取配置会失败。现修正 `"geoip:\n"` 为正常换行，全新安装与升级部署均可正常生成配置并启用 GeoIP 国家解析；建议直接使用 v1.13.1（v1.13.0 的 Docker 部署产物不要使用）。真实栈 E2E 的 init→backend 健康检查已覆盖该路径。

## v1.13.0 — 2026-12-20

**统计可信与隐私基线（Bot 过滤 / IP 脱敏 / GeoIP 开箱即用）+ 质量门禁升级**

- **Bot 过滤**：新增迁移 `add_analytics_trust.sql`：`click_logs` 增加 `is_bot` 列，`system_configs` 新增 `analytics.filter_bots`（默认开启）与 `analytics.ip_storage_mode`（默认 `truncate`）。新增 `pkg/botdetect.go`（爬虫 / 链接预览 / 监控探针 / 无头浏览器 / 脚本 HTTP 客户端 UA 规则；空 UA 视为机器人）；Go `ClickQueue` 将机器人访问记为 `is_bot=1` 且不计入 `short_urls.clicks`、不触发 `link.clicked` Webhook、不消耗 `max_visits` 访问上限（`RedirectHandler` 在原子扣减前判断），并新增 `dwz_clicks_bot_ignored_total` 指标；PHP `do.php` 与 `record_click_analytics()` 同步实现相同过滤与上限跳过（迁移未执行时自动回落到旧列集合）。管理端（概览/趋势/Top/国家/来源/单链）与会员端统计、按时间窗口 TopN 查询统一加 `is_bot = 0`；「系统配置 → 数据与日志」提供中文开关与说明。
- **访客 IP 存储策略**：新增 `pkg/privacy.go`，`analytics.ip_storage_mode` 支持 `truncate`（默认：IPv4 保留 /24、IPv6 保留 /48）、`full`（完整保存）、`hash`（以 `member_secret` 为密钥的 HMAC 伪匿名 `h:<32 hex>`）、`none`（不保存）；国家解析仍使用原始 IP，落库前按策略脱敏；Go 与 PHP 行为一致，配置页提供下拉选项与说明。
- **GeoIP 开箱即用**：`deploy/docker/init.php` 首次启动自动下载 ip2region v1 数据库（约 8.3MB）到新的共享卷 `geoip_data:/app/data` 并写入 `geoip.db_path`（可用 `GEOIP_DB_URL` 覆盖为内网镜像；下载失败仅告警不阻断部署）；服务端在 `geoip.db_path` 为空时自动探测 `/app/data/ip2region.db` 与 `data/ip2region.db`；`docker-compose.yml`、`docker-compose.deploy.yml`、`config.example.yaml` 与 `.env.example` 同步说明。
- **质量门禁升级**：GitHub 与 CNB 双 CI 的 Go 阶段改为 `go test -race ./... -coverprofile=coverage.out` + `staticcheck ./...` + 覆盖率棘轮（`ops/check_go_coverage.sh` / `ops/go-coverage-baseline.txt`，基线 38.9%，只升不降；GitHub 额外上传覆盖率产物）；前端新增 ESLint 9 flat 配置（`eslint.config.js`、`npm run lint --max-warnings=0`，覆盖 TypeScript 与 Vue SFC）。修复全部 18 处 staticcheck 告警（清理未使用函数/字段/类型、verify 工具冗余赋值、结构体转换）。
- **测试与文档**：Go 新增机器人识别、IP 脱敏、运行时配置与点击策略单测；PHP 单测 111 → 129；新增 `tests/integration/analytics_trust_test.py`（真实栈验证机器人不计统计、浏览器计数一致、开关即时生效、IP 模式不破坏计数并清理测试短链）接入 `deploy/e2e.sh`；自检基线 20/20 迁移 + `click_logs.is_bot` 列 + 2 配置项；迁移演练基线 33 条并覆盖删列/删配置修复；版本同步为 1.13.0。

## v1.12.2 — 2026-12-19

- **修复全新安装默认工作区没有成员**：迁移 `add_workspaces.sql` 会把存量用户回填进默认工作区（id=1），但全新安装时迁移执行早于首个管理员创建（`deploy/docker/init.php` 一键部署或 `cmd/createadmin` 建号），迁移回填看不到这个账号，导致默认工作区成员数为 0、管理台成员弹窗显示「暂无成员」。现三层修复：①`init.php` 创建管理员后以 `owner` 身份写入 `workspace_members`；②`cmd/createadmin` 创建管理员后将其加入默认工作区（owner），写入失败会明确报错；③后端启动时执行一次自愈 `EnsureDefaultWorkspaceMembers`——仅在默认工作区成员数为 0 时按迁移同一规则回填（超管/管理员为 owner，其余为 member），默认工作区不可能合法地变为空（最后一名所有者不可移除、默认工作区不可删除），因此该自愈不会恢复已被主动移除的成员，同时修复已升级但仍为空成员的环境。
- **测试**：Go 新增 `EnsureDefaultWorkspaceMembers`（空工作区仅回填一次、已有成员工作区不触碰）与 createadmin 默认工作区成员（成功/写入失败报错）单测；`tests/integration/workspace_webhook_test.py` 新增默认工作区成员列表含初始管理员（owner）及 `member_count` 一致性断言；版本号同步为 1.12.2（package.json / package-lock / README / OpenAPI / 浏览器回归版本断言）；无数据库结构变更。

## v1.12.1 — 2026-12-19

- **修复工作区成员列表缺少用户名/邮箱/昵称**：`WorkspaceRepo.ListMembers` 此前的 JOIN 查询直接 Scan 到 `model.WorkspaceMember`，而展示字段标记为 `gorm:"-"`，导致管理台成员弹窗只显示 `#用户ID` 与角色、修改角色/移除仍可用但无法辨认成员。现改为专用行结构显式扫描 `wm.* + u.username/email/display_name` 并映射回模型；`ListActiveByUser` 同样改为显式行结构扫描，确保普通管理员的 `my_role` 与所有者/管理员操作按钮正确回显。
- **修复迁移演练在空库上的误报**：`deploy/ci_migrate_drill.sh` 断言「存量管理员已加入默认工作区」时假设库中存在 users；全新空库运行迁移时成员回填为 0 属正常，导致 CNB 流水线误报失败。现改为校验「所有存量用户均已加入默认工作区（缺失数为 0）」并在修复演练后复核。
- **其他**：版本号同步为 1.12.1（package.json / package-lock / README / OpenAPI / 浏览器回归版本断言）；无数据库结构变更。

## v1.12.0 — 2026-12-19

**Webhook 持久化投递队列、团队工作区（多租户隔离）与中英文双语基础**

- **Webhook 持久化投递队列**：新增迁移 `add_webhook_jobs.sql` 创建 `webhook_jobs` 表。事件不再直接起 goroutine 发送，而是先按订阅者落库（携带所属工作区）再由 4 个后台 worker 认领投递：认领租约 45 秒，进程崩溃后租约到期可被任意实例重新认领；失败按 30 秒 / 2 分钟 / 10 分钟退避，最多尝试 4 次；每次实际 HTTP 尝试仍写入 `webhook_deliveries`。新增 `GET /admin/api/webhooks/jobs`（按状态 / 事件 / Webhook 筛选）与 `POST /admin/api/webhooks/jobs/:id/retry`（仅失败任务可重试，重置为待投递并唤醒 worker）；管理台「Webhook 推送」新增「投递队列」页签（支持地址栏 `?tab=jobs` 直达）。监控页新增「Webhook 投递队列」卡片（待投递 / 投递中 / 近 24 小时成功与失败 / 最近失败任务）与 `GET /admin/api/monitor/webhooks`；`/metrics` 新增 `dwz_webhook_jobs_pending/processing/failed_24h/success_24h`；`alert-rules.yml` 新增投递失败与队列积压两条告警；待办与通知中心新增「Webhook 投递队列失败」；定时任务 `cleanup_webhook_jobs` 每日清理 30 天前的终态任务。
- **团队 / 多租户工作区**：新增迁移 `add_workspaces.sql`：`workspaces`、`workspace_members`（`owner / admin / member`），为 `short_urls / domains / api_keys / webhooks / audit_logs` 增加 `workspace_id`（默认 1）与索引，存量数据自动归属默认工作区并把存量管理员按角色加入（超管/管理员为所有者，其余为成员）。新增 `GET/POST /admin/api/workspaces`、`PUT/DELETE /admin/api/workspaces/:id`、`GET/POST /admin/api/workspaces/:id/members`、`PUT/DELETE /admin/api/workspaces/:id/members/:uid`；请求通过 `X-Workspace-Id` 选择工作区，`WorkspaceContext` 中间件逐请求校验成员关系（非成员 / 已停用返回 403，超级管理员可访问任意启用工作区，无工作区归属按 403 处理）。短链、域名、API 密钥、Webhook 订阅/投递/队列、审计日志、统计概览/趋势/Top/国家与来源分布、全局搜索中的短链与域名均按工作区隔离；公开 API 密钥继承所属工作区，会员/PHP 前台入口默认归属默认工作区；新建管理员自动加入创建者当前工作区。工作区管理页支持新建/编辑/停用、按用户名或邮箱添加成员、调整角色与移除；至少保留一名所有者、默认工作区不可删除、管理员不可授予/修改所有者、仅所有者或超级管理员可停用工作区。系统级模块（管理员与角色、系统配置、系统监控、公开注册用户、违规审核）保持全局共享，不随工作区切换。管理台顶栏新增工作区切换器（切换后整页刷新并携带新工作区请求头）。
- **国际化（中英文双语基础）**：新增轻量 `frontend/src/i18n`（`zh-CN` 默认 / `en-US`，localStorage 记忆，同步 `html lang` 与 Element Plus 语言包）；登录页与管理台顶栏新增语言切换按钮（切换后整页刷新）。已翻译范围：管理台导航壳层（侧栏菜单/分组、顶栏搜索、通知中心、账号菜单、登录设备与两步验证弹窗）、登录页、仪表盘（指标卡、待办工作台按条目 key 翻译、趋势图）、工作区管理页；其余业务页面按中文原文回退，可在 `i18n/index.ts` 字典中增量补齐。
- **测试与文档**：Go 新增工作区服务（创建/成员规则/解析/越权/最后所有者保护）、工作区中间件、Webhook 队列（按工作区分发入队、成功/退避/耗尽、跨工作区重试拒绝、队列摘要与指标）单测；新增 `tests/integration/workspace_webhook_test.py`（真实栈验证工作区隔离、普通管理员访问边界、成员移除即时失效、默认工作区保护与队列接口）并接入 `deploy/e2e.sh`；浏览器回归 190 → 203 项（工作区切换/新建/成员管理、Webhook 队列页签与失败重试、监控队列卡、中英文切换与待办翻译）；自检基线 19 项迁移 + `workspaces/workspace_members/webhook_jobs` 表 + 5 张业务表 `workspace_id` 列；迁移演练基线 32 条并覆盖删表/删列后修复；OpenAPI 重新生成（142 条路径 / 173 个操作，生成器识别 `scoped` 与 `workspaces` 路由组），`api.html` 补充团队工作区与 Webhook 持久化队列章节；`deploy/prometheus/alert-rules.yml` 新增 2 条告警规则。

## v1.11.0 — 2026-12-19

**管理端账号安全加固：登录设备管理、自助两步验证与高风险操作二次验证（补齐 P0-1）**

- **管理员登录设备（会话）管理**：新增迁移 `add_admin_sessions.sql` 创建 `admin_sessions` 表。登录时新签发的 access/refresh 令牌携带 `sid` 声明并记录设备名、IP、User-Agent；`Auth` 中间件逐请求校验会话行（存储异常按 fail-closed 返回 503），撤销后该设备访问令牌立即 401、刷新令牌也不能再换新令牌。新增 `GET /admin/api/auth/sessions`、`DELETE /admin/api/auth/sessions/:id`、`POST /admin/api/auth/sessions/revoke-others`；退出登录同步标记当前会话下线。账号菜单新增「登录设备」弹窗，可查看全部活跃设备并退出指定设备或其他设备。管理员可在「用户管理 → 登录设备」查看并强制下线其他管理员/用户设备：`GET /admin/api/users/:id/sessions`、`DELETE /admin/api/users/:id/sessions`、`DELETE /admin/api/users/:id/sessions/:sid`（沿用权限等级保护，写入审计日志）；禁用、改密、改角色、删除账号时同步作废其设备记录。旧版无 `sid` 的存量令牌保持兼容，升级不会踢出在线管理员。
- **管理员自助两步验证**：账号菜单新增「两步验证」弹窗，管理员可自行扫码绑定或输入动态码关闭当前账号的两步验证（此前只能由其他超级管理员在用户管理中代为绑定）。新增 `GET /admin/api/auth/totp`、`POST /admin/api/auth/totp/provision`、`POST /admin/api/auth/totp/enable`、`DELETE /admin/api/auth/totp`（关闭需当前动态码；开启强制两步验证或高风险操作二次验证策略期间禁止关闭，避免自锁）。
- **高风险操作二次验证（step-up）**：新增配置项 `security.admin_step_up`（默认关闭，可在「系统配置 → 安全与访问」开关；开启前要求当前操作者已绑定动态口令）。开启后，修改/回滚系统配置、测试发信、用户/角色/API 密钥/Webhook 的增删改与密钥轮换、删除短链/域名/违规记录、会员状态与设备重置等敏感路由若未携带有效 `X-Admin-Step-Up` 凭据，返回 HTTP `428` + `code 42800` + `data.step_up_required=true`。新增 `POST /admin/api/auth/step-up` 校验动态口令并签发 10 分钟短期凭据（绑定当前管理员、不落库，只保存在页面内存）；前端请求拦截器自动弹出动态口令输入框、换取凭据并重放原请求，有效期内后续敏感请求自动携带，退出登录即清除；多个并发敏感请求共享同一个验证弹窗。`auth_step_up`、`admin_session_revoke`、`admin_totp_enable` 等操作写入审计日志。
- **测试与文档**：Go 新增 JWT sid/step-up、会话服务、鉴权中间件会话校验、step-up 中间件、自助两步验证与配置策略守卫单测；新增 `tests/integration/admin_security_test.py`（真实栈覆盖设备列表/单台下线/退出其他设备/退出登录、管理员强制下线他人设备、自助两步验证与登录校验、428 凭据重放与策略自锁保护）并接入 `deploy/e2e.sh`；自检基线 17 项迁移 + `admin_sessions` 表 + `security.admin_step_up` 配置项，迁移演练基线 30 条并覆盖删表/删配置后修复；浏览器回归 177 → 190 项（账号菜单、设备弹窗、退出其他设备、2FA 绑定与关闭、428 弹窗自动重放与凭据复用、管理员强制下线用户设备）；OpenAPI 重新生成（135 条路径 / 162 个操作），`api.html` 补充管理端账号安全接口说明。

## v1.10.1 — 2026-12-19

- **修复同页带筛选跳转不生效**：在管理台已是目标页面时（例如在短链列表中用命令面板或通知中心跳到 `/admin/short-urls?keyword=…` 或 `?health=broken`），Vue Router 复用列表组件实例，列表的「URL → 筛选」还原只在挂载时执行，导致地址栏已变但筛选未生效。`AdminLayout` 的 `navigateAdmin()` 对同路径跳转改为整页导航（不同路径保持 SPA 跳转），确保 URL 上关键词 / 健康状态立即作用到列表；浏览器回归新增同页命令面板跳转断言（175 → 176 项）。

## v1.10.0 — 2026-12-19

- **短链健康巡检与风险闭环（P1-5）**：新增定时任务 `check_link_health`（每 2 小时一批，SSRF 防护客户端 + 并发上限 + 超时/响应体上限），记录目标 URL 的 `health_status / health_http_status / health_error / health_final_url / health_fail_count / health_checked_at`；连续失败 2 次或 404/410 判定为失效，**只观测不自动停用**。管理台「系统监控」新增「短链健康巡检」卡片（启用数、正常/待观察/失效/未巡检计数、最近失效清单、立即巡检按钮）；「短链管理」新增目标状态筛选与行内健康徽标，待办与通知中心新增「失效短链」告警。
- **全局搜索与通知中心（P1-6）**：新增 `GET /admin/api/search?q=`，按 RBAC 权限分组返回短链 / 注册用户 / 域名 / 违规审核结果（≤5 条/组），`Ctrl+K` 命令面板在本地页面匹配之外支持业务数据防抖搜索，点击结果带 `keyword=` 跳转并自动还原列表筛选；新增 `GET /admin/api/notifications` 与顶栏通知中心铃铛（未读角标、全部已读、点击条目直达处理页）；待办新增「失效短链」「邮件投递失败」两项；注册用户 / 域名 / 违规审核列表支持从地址栏还原关键词。
- **API 版本化与 OpenAPI 驱动产物（P1-7）**：公开 API 新增规范前缀 `/public/api/v1/*`（响应头 `X-DWZ-API-Version: v1`），旧 `/public/api/*` 保持兼容并返回 `Deprecation: true`、`X-DWZ-API-Deprecated: true` 与 `Link: rel="successor-version"`；OpenAPI 中旧路径标记 `deprecated`。新增 `ops/gen_api_artifacts.mjs` 从 `openapi.json` 生成前端接口元数据/类型（`frontend/src/api/generated/openapi.ts`）与零依赖 JS SDK（`sdk/dwz-shorturl.mjs` + `.d.ts`），`ops/check_api_artifacts.mjs` 接入 CI 校验同步，新增 SDK Node 测试与 Vitest 接口清单断言。
- **迁移与测试**：新增 `add_link_health.sql`（幂等列/索引）；自检基线 16 项迁移 / 23 个关键列，迁移演练基线 29 条并模拟旧库缺列自动回填；浏览器回归 158 → 175 项（健康卡/筛选徽标、通知中心、命令面板业务搜索、移动端溢出）；真实后端 E2E 新增 v1/旧路径响应头、健康卡、通知中心与全局搜索断言。

## v1.9.1 — 2026-12-19

- **修复恢复演练的线上库隔离缺陷**：Compose `backup` 服务使用 `mysqldump --databases`，dump 头部自带 `CREATE DATABASE` / `USE \`线上库\``；此前 `deploy/restore.sh --check` 把这些语句直接导入临时库，会被 `USE` 切回线上库，使演练变成真实覆盖。现在导入临时库前会剥离库级语句，由 `mysql -D <临时库>` 决定落点，确保演练全程不触碰线上库。
- **回归防护**：`deploy/e2e_restore_drill.sh` 新增带 `USE` 指令的 `--databases` 格式 dump 演练，断言退出成功且线上库未出现 marker 表；预览环境实测加密备份演练通过，演练前后 SMTP 配置与邮件投递记录保持不变。

## v1.9.0 — 2026-12-19

**P0 可靠性、可观测与安全底座（无破坏性接口变更）**
- **管理端强制两步验证策略**：新增配置项「强制管理员两步验证」（默认关闭）。开启后未绑定动态口令的管理员账号无法仅凭密码登录（返回 403 与明确提示）；开启前强制校验当前操作者已绑定动态口令（批量保存与历史回滚两条路径均校验），策略开启期间禁止解绑动态口令，避免自锁。
- **邮件投递持久化 outbox**：新增 `email_deliveries` 表与后台 worker。异步邮件（到期提醒等）先落库再发送，进程重启后自动恢复处理；失败按 30 秒 / 1 分钟 / 2 分钟…退避重试最多 3 次；同步发送（验证邮箱、找回密码、举报反馈、测试邮件）记录终态与失败原因；终态清空邮件正文，收件人在监控接口中脱敏；终态记录 30 天自动清理。业务类型写入 `kind`（`verification` / `password_reset` / `expiry_reminder` / `violation_feedback` / `test_mail`）。新增 `GET /admin/api/monitor/mail` 与管理台监控页「邮件投递」卡片（待发送、近 24 小时发送/失败、最近记录与失败原因）。
- **备份加密与完整性**：`deploy/backup.sh` 与 Compose `backup` 服务支持 `BACKUP_ENCRYPTION_KEY`（AES-256-CBC，PBKDF2 20 万次），产物 `.sql.gz.enc` 并生成同名 `.sha256`，加密后回读校验；`deploy/restore.sh` 支持解密恢复/演练，缺密钥、错密钥或校验和不匹配一律拒绝；备份状态读取器识别加密备份。加密备份可安全同步异地/对象存储，密钥需分离保管。
- **可观测性与告警**：`/metrics` 新增 `dwz_mail_outbox_pending`、`dwz_mail_failed_24h`、`dwz_mail_sent_24h`、`dwz_mail_last_sent_timestamp_seconds`，以及仅在显式配置备份目录时导出的 `dwz_backup_last_success_timestamp_seconds`、`dwz_restore_drill_passed`、`dwz_restore_drill_last_success_timestamp_seconds`；`deploy/prometheus/alert-rules.yml` 新增邮件失败/积压、备份陈旧、恢复演练缺失或失败四类告警。
- **迁移与文档**：新增迁移 `add_admin_require_2fa.sql`、`add_email_outbox.sql`；同步种子数据、`selfcheck.sh`（关键迁移 15 项 / 配置项 / outbox 表）、`ci_migrate_drill.sh`（28 条迁移基线）、迁移注册表顺序断言与 OpenAPI；更新 `.env.example`、README 与 SECURITY。
- **测试**：Go 新增强制 2FA 登录策略、配置保存/回滚守卫、outbox 持久化/重试/重启恢复/脱敏、监控邮件接口、指标与加密备份识别单测；浏览器回归 151 → 158 项（邮件投递卡片、失败告警、脱敏、2FA 配置项）；E2E 恢复演练追加加密备份、缺密钥/错密钥拒绝与篡改校验和拒绝。

## v1.8.0 — 2026-12-19

**邮件推送（SMTP）后台可视化配置与测试发信**
- 系统配置页新增「邮件推送」分组与顶部状态卡：可维护邮件推送开关、SMTP 服务器、端口、SSL 加密、发信邮箱账号、邮箱密码/客户端授权码、发件人邮箱与显示名称；密码使用密码框，后端只回显掩码，留空保持原值、写回掩码不会覆盖真值。
- 新增「发送测试邮件」按钮（`POST /admin/api/configs/mail/test`，需配置修改权限）：用当前已保存的 SMTP 配置立即发一封探测邮件，可指定收件人（留空发给发信邮箱），失败时返回具体 SMTP 错误原因；每管理员 10 分钟最多 5 次并记录审计日志。
- SMTP 配置不再依赖重启容器：发信时动态解析后台配置，保存后立即生效；未在后台配置时继续沿用 `SMTP_*` 环境变量 / `config.yaml` 静态配置（升级零改动）。
- 会员邮箱验证、找回密码、短链到期提醒与举报处理结果通知共用这一条 SMTP 通道。
- 新增迁移 `add_smtp_config.sql`（8 项默认配置 `INSERT IGNORE`），同步种子数据、`selfcheck.sh`（关键迁移 13 项、配置 8 项）、`ci_migrate_drill.sh` 与迁移注册表顺序断言。
- 测试：Go 新增后台 SMTP 配置解析、动态发信与测试发信接口单测；浏览器回归 146 → 151 项（邮件分组中文名与无键名泄漏、密码框不回显、状态卡、测试发信调用与移动端不溢出）。

## v1.7.0 — 2026-12-19

管理后台整体重设计：系统配置页重写为中文业务设置界面，界面不再暴露内部键名与技术标识，全站统一去英文眉标与按钮视觉（无数据库迁移、无接口变更）。

### 系统配置页重写
- **隐藏内部配置键与类型**：设置项只展示中文名称（如站点名称、联系邮箱、首页标题、分享描述）、业务说明与输入控件；不再出现 `site.contact_email`、`string`、`site.*` 分组前缀等技术标识。历史记录、恢复确认、校验提示与运维操作均使用同一套中文名称；说明中引用的内部键名自动替换为中文名称，并内置面向运营的说明文案。
- **交互重做**：新增设置搜索（按名称 / 说明过滤并显示匹配数量）；设置项按业务分组（站点信息、SEO 与分享、短链规则、批量生成、会员与接口、安全与访问、限流策略、数据与日志等）以卡片呈现；布尔设置使用开关并显示「已开启 / 已关闭」，枚举设置使用下拉，长文本使用多行输入；未保存项带侧边标记与「未保存」标签；顶部动作统一为「刷新 / 放弃修改 / 保存更改（数量）」。
- **变更历史与运维操作**：历史表格与移动端卡片展示中文设置名与可读值（布尔值转为已开启/已关闭、空值显示未设置），操作按钮改为「恢复此值 / 确认恢复」；运维卡片隐藏内部任务标识，高风险操作使用「谨慎操作」标签。

### 管理台整体重设计
- **登录页重写**：改为纯色分栏（左侧品牌介绍与能力要点、右侧登录表单），移除渐变光斑、悬浮示例短链与英文眉标；保留用户名 / 密码 / 两步验证码、错误提示与移动端单列布局。
- **框架与导航**：品牌统一为「DWZ 短网址 · 管理后台」；侧栏分组标签与菜单项重排（中文无衬线、统一圆角与选中态）；顶栏搜索行与命令面板不再展示内部路由路径，只显示功能名称与所属分组；用户菜单文案中文化。
- **去英文技术眉标**：移除全部管理台页面标题下的英文全大写副标题（OVERVIEW / CONFIGS / SHORT URLS 等）及仪表盘指标卡英文小标，改为中文说明；统计、审计、Webhook 页面残留的 BY CLICKS / RECENT 20 / DETAIL / PAYLOAD / RESPONSE 等改为中文；仪表盘卡片改为中文标签 + 大数字，图例改为纯色。
- **按钮与全局细节**：统一 8px 圆角与 600 字重，主按钮移除阴影，NProgress 改为品牌主色无发光；补齐 DESIGN.md「管理台界面约定（v1.7.0）」。

### 测试
- 浏览器回归 143 → 146 项：新增配置页不暴露内部键名/类型（含 `site.contact_email`、`string`）、命令面板不展示路由路径、历史记录显示中文名称等断言；同步更新配置历史恢复按钮与弹窗文案；亮色/暗色 axe 与 390px 移动端检查全部通过。

## v1.6.0 — 2026-12-19

限流窗口语义跨语言统一、k6 压测基线与 GitHub 侧备份恢复演练接入 E2E 门禁（无数据库迁移）。

### 限流语义统一（PHP ↔ Go）
- **固定窗口统一为「首次请求锚定」**：Go `pkg.RateLimiter` 此前每次请求都刷新 Redis TTL（被拒重试会把窗口无限顺延，与 PHP 文件锁口径不一致）。现在仅在计数器没有过期时间时写入 TTL（`Counter.TTL` 判定 `<0`），窗口从本轮首次请求起算、到期整桶清零；后续请求（含被拒重试）不再续期。
- **保留 B8 自愈**：发现无 TTL 的计数器（丢失 EXPIRE / 旧键）立即补设窗口 TTL，不会变成永久封禁；超额请求继续退还本次 cost，不占用同窗口后续合法请求额度（与 PHP 被拒不写计数一致）。
- **PHP `rate_limit()` 对齐**：`max <= 0` 与 Go `AllowN` 一致按不限流处理（不创建桶文件）；头注释写明固定窗口 / 超额不退让 / cost<=0 按 1 计等跨语言契约，改一处需同步另一处。
- **测试**：Go 新增 `TestAllowN_FixedWindow_TTLAnchoredOnFirstRequest`（连打被拒不延长 TTL）与 `TestAllowN_RepairsMissingTTL`（丢 TTL 自愈且计数不清零），全部 Counter 测试替身补齐 `TTL`；PHP 单测新增 12 项覆盖固定窗口、超限不扣费、窗口过期重置、cost、`rate_limit_reset` 与 `max<=0` 不限流。

### 压测基线（k6）
- 新增 `tests/load/k6_baseline.js`：`setup` 用管理员登录建一条唯一短链并预热，两个只读场景并发压测——`redirect`（`GET /<uid>`，30 RPS、15s，期望 302）与 `home`（`GET /`，5 RPS、15s，期望 200）；阈值即门禁（checks >99%、`http_req_failed` <1%、redirect p95<400ms / p99<1000ms、home p95<1000ms）。
- `deploy/e2e.sh` 新增可选阶段 `E2E_LOAD_TEST=1`：压测前重置隔离栈限流桶，`docker run --network <project>_dwz-net grafana/k6:latest` 以 `http://frontend` 为基址执行脚本，任一阈值超限即非零退出。

### GitHub E2E 恢复演练
- 新增 `deploy/e2e_restore_drill.sh`：在隔离栈真实 MySQL 上创建两个演练库并导入 `schema.sql` / `public_schema.sql`，执行 `deploy/backup.sh` 产出双库 dump，再以 `deploy/restore.sh --check` 导回临时库比对表数量，断言 `restore_drill.json` 为 `pass`、覆盖两库且不含口令/绝对路径，并验证截断 dump 被拒绝。
- `deploy/e2e.sh` 新增可选阶段 `E2E_RESTORE_DRILL=1`：临时 compose override 把隔离栈 MySQL 暴露到 `127.0.0.1:$E2E_DRILL_DB_PORT`（默认 18089），复用宿主 `flock/gzip` 与 MySQL 客户端执行演练；`deploy/e2e.sh` 抽取 `dc()` / `reset_rate_limits()` helper，compose 调用统一走该封装。
- GitHub `e2e.yml` 自动安装 `default-mysql-client`（缺失时）并以 `E2E_RESTORE_DRILL=1`、`E2E_LOAD_TEST=1` 跑完整 E2E；`test-gate.yml` 与 `.cnb.yml` 两处 shellcheck 清单纳入 `deploy/e2e.sh`、`deploy/e2e_restore_drill.sh`。

### 其他
- 清理 `backend/internal/pkg/violation.go` 过期 TODO 注释：正文深度检测已由 `CronService.scanViolationsDeep`（`ScanPageBody`，每 6 小时轮换批次、SSRF-safe、仅入审核队列不自动封禁）异步实现，同步路径只做 URL 规则检查。
- 文档：`CONTRIBUTING.md` 补充可选 E2E 阶段与 k6 基线/恢复演练入口；`SECURITY.md` 增加限流窗口行为变化说明。

## v1.5.0 — 2026-12-19

会员登录凭据彻底迁移到 HttpOnly + SameSite Cookie，JavaScript 不再接触会员 JWT（无数据库迁移）。

### 安全
- **会员 JWT 仅存 HttpOnly Cookie**：`member.php` 的注册、登录与默认会话响应不再在 JSON 中返回 `token` 字段，会员令牌只通过 `dwz_member_token`（`HttpOnly`、`SameSite=Lax`、`Path=/`，HTTPS 或 `X-Forwarded-Proto: https` 下带 `Secure`）下发；注册/登录成功即写入 Cookie，不再依赖后续默认 GET。`member_logout()` 统一清除该 Cookie，登出、修改密码、修改邮箱、注销账号都会让浏览器立即失去会员 API 凭证。
- **前端零令牌存储**：`frontend/src/member/api.ts` 移除 `sessionStorage` 中的 `dwz_member_token` 以及 `X-Member-Token` 请求头注入（普通请求、CSV 导出、二维码 ZIP 导出一并对齐），所有会员端请求仅依赖同源 Cookie；`fetchSession()` 不再返回 token，退出登录时清空缓存的 CSRF token，避免登出后重新登录复用失效 CSRF。
- **Go 鉴权与 CSRF 边界**：`MemberAuth` 的 Cookie 读取成为浏览器主通道（`X-Member-Token` / `Authorization: Bearer` 保留给非浏览器 API 客户端）；会员写接口由既有 `RequireSameSiteOrigin`（Origin/Referer 同源校验）+ `SameSite=Lax` 双重防护跨站请求。
- **OpenAPI 与公共文档**：`openapi.json` 新增 `memberCookie` 安全方案并与 `memberJWT` 组成 OR 关系（浏览器 Cookie / API 客户端 Bearer），会员路由描述与 401/429 失败响应同步更新；`api.html` 鉴权表与会员安全接口说明同步。

### 兼容性说明
- `/member.php` 的注册、登录、默认会话 JSON 响应不再包含 `token`；第三方脚本如仍从 JSON 读取令牌，请改为携带会话 Cookie，或从登录响应的 `Set-Cookie: dwz_member_token=...` 提取后以 `Authorization: Bearer` 调用 `/member/api/*`。

### 测试
- Go 单测：新增 `TestMemberAuthReadsHttpOnlyCookie`（仅凭 Cookie 鉴权并校验跨语言 Cookie 名）与 `TestMemberAuthRejectsMissingOrEmptyCookie`（缺 Cookie / 空 Cookie fail-closed 401）。
- 集成测试：`php_entry_test.py`、`member_security_test.py`、`f1_f4_test.py` 改为 CookieJar 驱动会员 API，断言响应 JSON 不含 `token`、Cookie 属性（HttpOnly / SameSite=Lax / Path=/ / 明文无 Secure）、登出及改密/改邮箱/注销后 Cookie 清除且旧令牌 401。
- 浏览器 E2E 与回归：真实后端 E2E 断言 `sessionStorage` 无令牌、`document.cookie` 不可读、Cookie 为 HttpOnly + SameSite=Lax，退出后 Cookie 清除、重新登录后重新下发；浏览器回归 mock 不再返回 token 并新增 `sessionStorage` 无令牌断言。

## v1.4.0 — 2026-12-19

界面响应式收口、首屏性能优化、邮件发送可靠性、Docker 自动备份与工程门禁补齐（无数据库迁移）。

### 视觉样式与响应式
- **API 文档网格**：`.docs-grid` 从 `repeat(auto-fit, minmax(280px, 1fr))` + `.wide (1/-1)` 改为显式两列（≤900px 单列），彻底消除 1440/1920/2560 下“两张说明卡占左侧 2 列、右侧空 1/3/5 列”的空轨道；`.app-page` 增加 `max-width: 1680px` 居中，超宽屏不再把表格/代码块拉到 2284px。
- **宽表响应式**：移除全局 `.el-table .col-secondary { display:none }`（隐藏 td 但 colgroup 仍保留宽度，850px 下操作列被压至 104px 而 5 个按钮需 154px 被裁切）；新增 `isCompact`（≤1200px，四张宽表切卡片视图）与 `isNarrow`（≤1366px，`v-if` 隐藏次要列并让 Element Plus 重算列宽）。实测 850/1024/1200 卡片视图、1201/1280/1366 表格零溢出、操作列不被裁切；1440/1367 完整列无溢出。
- **卡片契约**：`.app-card--pad` 更名为 `.app-card--content`（列表卡片 `.app-card` 靠子元素撑开、内容卡片必须带 `--content`），并写入 `DESIGN.md`。

### 性能
- **前端分包**：移除 Vite `manualChunks` 对 `element-plus` 的整包合并，Rollup 按实际引用拆包；`member.html` 不再预加载 926KB/300KB(gzip) 的管理台组件包，首屏入口 gzip 约 74KB（原 ~330KB），管理台入口约 99KB；新增 `ops/check_bundle_size.mjs` 预算门禁（会员 ≤130KB、管理台 ≤160KB）。
- **首页渲染缓存**：`index.php` 将 SEO 渲染抽为纯函数 `includes/home_render.php`，按「公开配置哈希 + 模板/渲染器 mtime」缓存最终 HTML 到系统临时目录（原子写入、最多保留 8 份，配置变更即失效）。`tests/php/function_test.php` 新增 8 项渲染/转义断言。

### 可靠性与运维
- **邮件发送**：`EmailService` 的 SMTP 对话统一 8s 截止时间（dial + TLS 握手 + 收发共享 deadline，STARTTLS 与隐式 TLS 统一走自定义客户端），请求路径不再可能挂到系统 TCP 超时；新增有界异步队列 `Enqueue`（2 worker、最多 3 次重试、队列上限 256），到期提醒改用异步队列；新增 `email_test.go` 覆盖超时、header 注入、队列重试与队列满。
- **Docker 自动备份**：`docker-compose.yml` 与 `docker-compose.deploy.yml` 新增 `backup` 服务（`mysql:8.0`），启动即备份一次、每 24h `mysqldump`（校验 `Dump completed` + gzip 校验 + 原子 rename）到 `backup_data` 卷，按 `BACKUP_KEEP_DAYS`（默认 7）清理旧备份；`init` 按 `BACKUP_DIR` 写入 `backup.dir=/backups`，`backend` 只读挂载供监控页展示。README/CONTRIBUTING 补充备份、恢复与演练说明。

### 工程化与文档
- 新增 `ops/bump_version.mjs`（单一命令同步 package.json / package-lock 根版本 / README / 浏览器回归版本断言 / openapi.json / CHANGELOG 骨架）与 `ops/check_version_sync.mjs`；`ops/check_api_docs.mjs` 校验 `api.html` 中 `METHOD /path` 全部存在于 OpenAPI 且 5 条公开 API 全覆盖；上述检查与首屏体积门禁均接入 GitHub `test-gate` 与 CNB 前端阶段。
- 新增 `CONTRIBUTING.md`（架构、本地开发、测试矩阵、发布流程、备份恢复演练、布局约定）；README 增补备份/恢复章节与开发指南链接；`DESIGN.md` 增补卡片与响应式断点契约。
- 浏览器回归 126 → 142 项：新增 1440/2560 文档网格几何、1280 四表列宽/操作按钮、850 卡片视图等 16 项布局守卫。


## v1.3.3 — 2026-12-19

- 发布信息与文档同步：README 部署标签示例更新至 `v1.3.3`；运行时行为与 `v1.3.2` 一致（无功能变更）。
- 用于验证「部署上一版本（`v1.3.2`）时检测到最新版本（`v1.3.3`）并提示手动拉取更新」的升级提醒流程。

## v1.3.2 — 2026-12-19

布局样式修复：内容型卡片内边距、列表页宽表列宽适配与 API 文档移动端溢出。

### 修复
- **内容卡片贴边**：系统监控页全部卡片与 API 文档页卡片缺少内边距，标题、键值与代码块直接贴到卡片边框。新增通用 `.app-card--pad`（桌面 `20px 22px`、≤640px `14px 12px`）并应用到监控页骨架/状态卡/版本与更新/备份/分区/定时任务及 API 文档全部卡片；API 文档代码块右侧为悬浮复制按钮留白，避免遮挡首行命令。
- **列表页表格被裁切**：短链管理、注册用户、API 密钥、违规审核四张表在 1440 桌面宽度下超出内容区，被固定右侧「操作」列覆盖，最后几列（创建时间、注册时间、状态、备注/时间等）被截断。收紧列宽与操作按钮间距后，四张表在 1440 / 1366 宽度下完整显示全部列且无横向滚动；同步骨架占位列宽。
- **公共 API 文档移动端横向溢出**：`api.html` 全部表格包入 `.table-wrap` 支持局部横向滚动，行内 `code` 允许断行，窄屏页面不再出现横向溢出；重新生成 `assets/api.min.css` 与内容哈希。

### 测试
- 浏览器回归新增 6 项布局守卫（监控/文档卡片内边距、文档代码块不贴边、违规/API 密钥/注册用户/短链表格桌面宽无横向裁切）→ 126 项全部通过。
- 纯前端样式与公共页样式修复，无数据库迁移。

## v1.3.1 — 2026-12-18

- 发布信息与文档同步：README 中的部署标签示例更新至 `v1.3.1`；运行时行为与 `v1.3.0` 一致（无功能变更）。
- 修复 `frontend/package-lock.json` 中部分第三方依赖的 `version` 元数据被早先版本号批量替换误改的问题（依据已安装版本/解析地址恢复，运行时代码不变）。
- 用于验证「部署上一版本（`v1.3.0`）时检测到最新版本（`v1.3.1`）并提示手动拉取更新」的升级提醒流程。

## v1.3.0 — 2026-12-18

管理台布局修复与站点 SEO 配置补齐。

### 修复
- **弹窗遮罩/居中异常**：`.app-page` 入场动画此前带 `transform`，会成为固定定位包含块，把 Element Plus 的 `.el-overlay` 限制在内容高度内——弹窗遮罩只盖住上半屏、底部露出未遮罩空白且弹窗位置偏上。改为纯透明度动画后，所有管理台/会员端弹窗的遮罩覆盖完整视口并正确居中。
- **系统监控页排版**：状态卡改为桌面端 4 列、中等屏 2 列、移动端 1 列；「版本与更新」改为整行宽卡，手动更新命令以独立命令块展示并支持复制，不再在窄列中逐字折行；键值行长文本可换行，不再撑破卡片。
- **静态页品牌**：首页静态回退值、404、API 文档与 Web App Manifest 去除上游品牌残留，统一为可配置的站点名称/版权。

### 新增：站点信息与 SEO 设置
- 新增迁移 `backend/migrations/add_site_seo_config.sql`（幂等，`INSERT IGNORE`），为 `system_configs` 种入 18 项公开配置（`site.name` / `site.icp` / `site.police_icp` / `site.contact_email` / `site.copyright` / `seo.title` / `seo.description` / `seo.keywords` / `seo.og_title` / `seo.og_description` / `seo.og_image` / `seo.robots` / `seo.twitter_card` / `seo.baidu_verify` / `seo.google_verify` / `seo.bing_verify` / `seo.baidu_tongji_id` / `seo.ga_id`）。
- 管理台「系统配置」新增置顶的「站点信息」「SEO 与分享」分组，长描述/关键词使用多行输入；保存即生效并通过配置变更历史留痕。
- 首页 `index.php` 读取上述配置动态输出：`title`、`meta description`、`meta keywords`、`robots`、canonical、Open Graph、Twitter Card、WebApplication JSON-LD、百度/Google/Bing 站长验证、百度统计/GA（留空不加载脚本）、页脚版权/ICP/公安备案/联系邮箱（留空自动移除占位），并对所有输出做 HTML 转义。
- 分库种子 `deploy/scripts/seed.sql` 同步上述默认配置；`deploy/selfcheck.sh` 检查迁移 12 项与 18 项 SEO/站点配置，`deploy/ci_migrate_drill.sh` 覆盖配置行缺失后的修复演练。

## v1.3.0 — 2026-12-18

管理台布局修复与站点 SEO 配置补齐。

### 修复
- **弹窗遮罩/居中异常**：`.app-page` 入场动画此前带 `transform`，会成为固定定位包含块，把 Element Plus 的 `.el-overlay` 限制在内容高度内——弹窗遮罩只盖住上半屏、底部露出未遮罩空白且弹窗位置偏上。改为纯透明度动画后，所有管理台/会员端弹窗的遮罩覆盖完整视口并正确居中。
- **系统监控页排版**：状态卡改为桌面端 4 列、中等屏 2 列、移动端 1 列；「版本与更新」改为整行宽卡，手动更新命令以独立命令块展示并支持复制，不再在窄列中逐字折行；键值行长文本可换行，不再撑破卡片。
- **静态页品牌**：首页静态回退值、404、API 文档与 Web App Manifest 去除上游品牌残留，统一为可配置的站点名称/版权。

### 新增：站点信息与 SEO 设置
- 新增迁移 `backend/migrations/add_site_seo_config.sql`（幂等，`INSERT IGNORE`），为 `system_configs` 种入 18 项公开配置（`site.name` / `site.icp` / `site.police_icp` / `site.contact_email` / `site.copyright` / `seo.title` / `seo.description` / `seo.keywords` / `seo.og_title` / `seo.og_description` / `seo.og_image` / `seo.robots` / `seo.twitter_card` / `seo.baidu_verify` / `seo.google_verify` / `seo.bing_verify` / `seo.baidu_tongji_id` / `seo.ga_id`）。
- 管理台「系统配置」新增置顶的「站点信息」「SEO 与分享」分组，长描述/关键词使用多行输入；保存即生效并通过配置变更历史留痕。
- 首页 `index.php` 读取上述配置动态输出：`title`、`meta description`、`meta keywords`、`robots`、canonical、Open Graph、Twitter Card、WebApplication JSON-LD、百度/Google/Bing 站长验证、百度统计/GA（留空不加载脚本）、页脚版权/ICP/公安备案/联系邮箱（留空自动移除占位），并对所有输出做 HTML 转义。
- 分库种子 `deploy/scripts/seed.sql` 同步上述默认配置；`deploy/selfcheck.sh` 检查迁移 12 项与 18 项 SEO/站点配置，`deploy/ci_migrate_drill.sh` 覆盖配置行缺失后的修复演练。

## v1.2.2 — 2026-12-18

- 发布信息与文档同步：README 中的部署标签示例更新至 `v1.2.2`；运行时行为与 `v1.2.1` 一致（无功能变更）。
- 用于验证「部署上一版本（`v1.2.1`）时检测到最新版本（`v1.2.2`）并提示手动拉取更新」的升级提醒流程。

## v1.2.1 — 2026-12-18

- 管理台「系统监控 → 版本与更新」检测到新版本时显示醒目提示「请手动拉取更新」，同时给出 Docker 镜像部署与源码部署命令并支持一键复制；已是最新时不显示。
- 举报页面移除国家级举报通道入口及相关引导文案。

## v1.2.0 — 2026-12-18

运营闭环与质量工程：批量二维码导出（自定义样式）、举报处理结果反馈（查询编号 / 回填 / 可选邮件通知）、监控页备份与恢复演练展示；管理台移动端收尾、三端视觉规范收敛、CSP 收紧（移除 `style-src 'unsafe-inline'`）、OpenAPI schema 细化、发布流程自动化、axe / Lighthouse 质量门禁与真实后端 Playwright E2E。

### 功能 — 批量二维码导出（P2-1）
- 管理台短链列表与会员中心可勾选多条短链批量生成二维码并打包下载（ZIP，每条短链一个 PNG，文件名即短码）。
- 接口：`POST /admin/api/short-urls/qrcodes`（权限点 `short_urls.read`）、`POST /member/api/links/qrcodes`（仅本人名下短链，非本人的 id 静默忽略且不泄露存在性）。响应 `application/zip` + `Content-Disposition: attachment`。
- 自定义样式：`size` 128–1024（默认 320）、`margin` 0–10（默认 2）、`foreground`/`background`（`#RRGGBB`，两者不得相同）、`level`（`L/M/Q/H`，默认 `M`）、可选中心 `logo`。非法样式一律 `422`。
- 中心 Logo 只接受请求体内联的 PNG/JPEG/GIF（data URL 或裸 base64，≤256KB、≤2048×2048，`Content-Type` + `image.DecodeConfig` 双重校验）；**不存在任何远程抓取逻辑**，`logo` 传 `http(s)://` 直接拒绝，不新增 SSRF 面。
- 数量与限流：单次最多 50 条（去重后计），按管理员计费复用 `rate_limit.batch_*` 预算（每链 1 个 token），超限 `429`。
- 前端共用 `QRCodeBatchDialog`：尺寸/边距/纠错级别/前后景色/Logo 与**本地实时预览**，Logo 只在本机读取不上传第三方；提交前用与后端同源的 `utils/qrCode.ts` 预校验。
- 导出动作写审计日志（`short_url_qr_export`）。
- 单测：Go `pkg/qrcode_test.go`、`service/qrcode_test.go`、`handler/qrcode_test.go`（13 类非法参数、上限、限流、ZIP 条目安全、会员越权隔离、路由权限绑定）；前端 `utils/__tests__/qrCode.spec.ts`、`api/__tests__/qrcodes.spec.ts`。

### 功能 — 举报处理结果反馈（P2-2）
- 违规审核处理完成后可回填对外可见的处理结果与说明，举报人凭查询编号自查，另可选邮件通知。
- 新增列（幂等迁移 `add_violation_feedback.sql`）：`ticket`（16 位 base32 查询编号，`uniq_ticket`）、`feedback_result`（`removed`/`dismissed`/`need_info`）、`feedback_note`、`feedback_at`、`notify_status`（`pending`/`sent`/`failed`/`skipped`）、`notify_at`、`notify_error`。对外反馈与内部 `note` 严格分离，内部备注永不外泄。
- 管理端 `PUT /admin/api/violations/:id/feedback`（`violations.update`）写入对外结果并可选触发通知，写操作记审计日志（`violation_feedback`）；`GET /admin/api/violations/notification-status`（`violations.read`）告知 SMTP 是否可用。
- 举报人查询：PHP `GET /report.php?ticket=<编号>`（`format=json` 回 JSON），按 IP 限流 30 次/10 分钟；**只返回处理结论与对外说明，不返回举报人 IP、联系方式、详细说明与内部备注**；格式非法与查不到统一 404，避免变成编号枚举探针。
- Go 侧 `GET /public/api/report-status?ticket=...`（同样限流、同样脱敏），供纯 Go 部署使用。
- 可选邮件通知：`report.php` 提交时响应回传查询编号（HTML 结果页显式提示「请妥善保存」）；回填时勾选才发，受 SMTP 配置与「同一举报 24 小时只通知一次」+ 每管理员 30 次/小时限流控制；**发送在后台协程执行，失败只记录 `notify_status=failed`/`notify_error`，不影响审核主流程**。仅裸邮箱形式的联系方式会被当成收件人（含换行的值直接拒绝，防邮件头注入）。
- 管理台违规列表新增「反馈 / 通知」列与「回填处理结果」弹窗（结果、对外说明、是否邮件通知；SMTP 未配置或举报人无可用邮箱时写明原因并禁用勾选）。
- 迁移与门禁同步：`install.sql`、`deploy/scripts/init_public_db.sql`、`cmd/verify` schema guard（4 列）、`deploy/selfcheck.sh`（关键迁移 10→11 项、关键列 13→17 项）、`deploy/ci_migrate_drill.sh`（列断言 + 存量库删除重建演练）、迁移注册表测试（顺序契约 + DDL 断言）。
- 单测：Go `service/violation_feedback_test.go`、`handler/violation_feedback_test.go`；PHP `tests/php/function_test.php` 20 项；`tests/integration/php_entry_test.py` 举报查询闭环；前端 `utils/__tests__/violationFeedback.spec.ts`、`api/__tests__/violations.spec.ts`。

### 功能 — 监控页备份与恢复演练展示（P2-3）
- 系统监控页新增「备份与恢复演练」卡片：最近备份时间与相对年龄、最近备份大小、备份数量与合计大小、覆盖库、新鲜度阈值、最近恢复演练结果与演练时间；缺失/过期/演练失败时给出明确告警横幅，卡片标题旁有状态标签（正常 / 需关注 / 需处理）。
- 后端 `GET /admin/api/monitor/backup`（权限点 `monitor.read`），数据也并入 `GET /admin/api/monitor` 的 `backup` 字段，只读主机检查，不触发任何 DDL 或写操作。
- **只展示派生事实**：备份目录与状态文件的绝对路径（`backup.dir`、`drill_status_file`）永不出现在响应里；最新备份只回文件名，不回乡路径。
- 数据来源遵循部署约定：`deploy/backup.sh` 产出的 `<db>-<YYYYMMDD>-<HHMMSS>.sql.gz`（`.part` 中间档被忽略），以及新增的 **`deploy/restore.sh --check` 演练状态文件** `<备份目录>/restore_drill.json`（单行 JSON：`status`/`at`/`duration_seconds`/`checked`/`message`；原子写入，只记录最近一次整体演练，`--file` 定点验证不改写它，避免把整体演练结论洗白）。也兼容旧的 `key=value` 单行文件。
- 告警口径：备份目录不可读 / 没有备份 / 最近备份超过 `backup.max_age_hours`（默认 48）/ 演练失败 → `critical`；尚未有演练记录 / 演练结果超过 `backup.drill_max_age_days`（默认 30）→ `warning`。
- 新增配置项 `backup.dir`、`backup.drill_status_file`、`backup.max_age_hours`、`backup.drill_max_age_days`（`config.example.yaml` 已补），空值走部署默认值 `/www/server/dwz-admin/backups`。
- 单测：Go `service/backup_test.go`（健康/目录缺失/空目录/备份过期/演练失败与过期/演练缺失/`key=value` 回退/文件名解析/默认值，含「响应不含绝对路径」断言）与 `handler/backup_status_test.go`（卡片响应、告警与路径脱敏、无读值器时 200 返回 null、路由权限绑定）；前端 `utils/__tests__/backupStatus.spec.ts`（12 项）与 `api/__tests__/monitor.spec.ts`；UI 回归 `tests/ui/browser_regression.py` 新增 6 项卡片断言（含「不展示备份目录绝对路径」）。
- 门禁：`deploy/selfcheck.sh` 增加演练状态文件检查；`deploy/ci_backup_drill.sh` 断言演练确实写出状态文件、内容为 pass 且不含口令或绝对路径；`openapi.json` 重新生成（新增 `/admin/api/monitor/backup`）。

### 功能 — 管理台剩余页面移动端适配（P3-1）
- 用户、域名、注册用户、系统配置（含变更历史）、统计、监控六个管理台页面补齐 ≤640px 布局：用户/域名/注册用户切换为卡片视图（保留骨架屏与空态），系统配置的变更历史改为可回滚卡片、统计页筛选条铺满与图表收窄、监控页栅格单列 + 键值行纵向排布。
- 卡片视图保留全部关键信息与行操作（用户：编辑/重置密码/2FA/删除；域名：勾选 + 编辑/检测/删除，勾选后批量启用/停用可用；注册用户：禁用/验证邮箱/重置密码/登录设备/重置 2FA/删除）。
- 头部批量按钮在窄屏换行铺满，不再被挤出视口；工具栏筛选宽度改由类名（`.toolbar-search` / `.toolbar-select`）表达。
- `tests/ui/browser_regression.py` 73 → 95 项：上述六页卡片视图、关键内容与操作可见、无横向溢出、监控栅格单列、头部按钮不溢出。

### 样式 — 三端视觉规范收敛（P3-2）
- 新增语义令牌 `--dwz-good-soft` / `--dwz-warn-soft` / `--dwz-warn-line` / `--dwz-bad-soft`、深色块 `--dwz-ink-block` / `--dwz-ink-block-2`；暗色下 `--dwz-good/warn/bad` 与前台 `assets/tokens.css` 同值（`#3ccb97` / `#f5a524` / `#f97066`），页面不再各写一份。
- 圆角统一 8 / 12 / 14（管理台 `--dwz-radius-*` 与前台 `--radius-*` 同值）；前台新增 `--code-block-*`、`--invert-*` 令牌，代码块与联系区块不再硬编码颜色。
- 删除冗余的 `html.dark` 局部覆盖（状态条、账号图标、审计异常横幅、验证横幅等改由令牌驱动）；`--radius-lg` 由 18 收敛为 14，卡片圆角三端一致。

### 安全 — 收紧 CSP，移除 `style-src 'unsafe-inline'`（P3-3）
- 品牌页（短链错误页 / 密码页 / 举报结果页 / 404）样式统一到单一来源 `assets/brand.css`：Go 侧 `go:embed` 同一份文本（`internal/handler/brand_page.css`，由 `build_assets.php` 同步并有测试锁定），PHP 侧 `brand_page_css()` 读取同一文件，nginx CSP 的 `style-src` 以该内容 sha256 作**唯一**内联白名单。
- `404.html` / `report.html` / `stats.php` 的 `<style>` 抽取为 `assets/brand.min.css` 与 `assets/stats.min.css`；首页与 `site/index.html` 的内联 `style` 属性改为类名。
- 管理台 / 会员中心模板移除 21 处内联 `style`，改用 `.u-*` 尺寸与间距工具类（窄屏收敛为铺满）。
- **Vue + Element Plus 无需放开 `unsafe-inline`**：其动态尺寸（对话框宽、popper 定位、表格列宽）走 CSSOM（`el.style.x`），CSP 只拦 `style` 属性与 `<style>` 元素、不拦 CSSOM；回归在收紧后的 CSP 响应头下跑完整流程，无控制台错误。
- nginx CSP 增加 `object-src 'none'`；`deploy/selfcheck.sh`（新增 4 项）与 `deploy/smoke_test.sh`（新增 4 项）断言无 `unsafe-inline`、`style-src` 只允许 brand hash、`script-src` 仅 `'self'`、`object-src 'none'`。
- 测试：Go `brand_pages_contract_test.go` 重写为「三端同一份文本 + hash 与 nginx 一致」；PHP `tests/php/function_test.php` 63 → 95 项（品牌页共享样式、Go 副本一致、nginx hash、静态页无内联 `<style>`、首页无内联 style）；浏览器回归 95 → 99 项（收紧 CSP 下桌面/移动端零违规、模板无内联 style）。

### 运维 — 发布流程自动化（P3-6）
- 新增 `deploy/release.sh`（本地与 CI 复用）：`--dry-run` 只打印计划与校验结果、不产生外部写入；正式执行会创建/更新 GitHub Release。四步校验任一失败即非零退出 ——
  1) **版本一致性**：`frontend/package.json` 的 `version` == `openapi.json` 的 `info.version` == `CHANGELOG.md` 对应 tag 段落，且目标 tag 形如 `vX.Y.Z` 并与版本号相等；本地 tag 必须是 **annotated tag**（轻量 tag 直接判失败）；
  2) **三远端一致性**：`cnb` / `github` / `gitee` 的 `master`、annotated tag 对象（tag object）与 `^{}` 解引用 commit 三者逐一对齐；远端 tag 缺 `^{}` 解引用（即轻量 tag）单独报错；
  3) **CI 汇总**：GitHub Actions（`gh run list --commit`）与 CNB（`cnb build get-build-logs --sha`）按**工作流/构建取最近一次**结论（历史失败只提示不算失败），工具或远端不可用时**明确打印跳过原因**而非静默当成功；
  4) **GitHub Release**：说明取自 `CHANGELOG.md` 对应版本段落，已存在走 `gh release edit`、不存在走 `gh release create --notes-file --verify-tag`，不重复创建。
- 远端地址按 `git remote -v` 的 URL 域名自动识别，可用 `DWZ_REMOTE_CNB` / `DWZ_REMOTE_GITHUB` / `DWZ_REMOTE_GITEE` 覆盖成远端名或仓库 URL；**不含任何硬编码令牌**（凭据全部来自 `gh` / `cnb` / `git` 自身）。另有 `--local-only`（只做本地校验）、`--skip-ci`、`--skip-release`、`--strict`、`--print-notes=vX.Y.Z` 开关，`-h` 打印全部用法。
- 新增 `.github/workflows/release.yml`：tag `v*` 推送后自动跑同一套校验并创建/更新 GitHub Release（`permissions: contents: write` + `GITHUB_TOKEN`，`fetch-depth: 0` 以读取 annotated tag 对象，发布说明经 `deploy/release.sh --print-notes` 提取）；`workflow_dispatch` 可指定 tag 做只校验不发布的演练。cnb / gitee 属可选镜像：配了仓库 Variables 才核验，不配则打印跳过原因。
- 新增 `deploy/release_drill.sh` 演练（31 项断言，不联网）：临时裸仓库 + 假 `gh` 覆盖三远端一致、单远端轻量 tag、单远端 master 漂移、tag 与版本号不一致、CHANGELOG 缺段落、`--print-notes` 裁剪、无 `gh` 只打印计划、有 `gh` 的 dry-run 不写入且不改工作区、Release 已存在走 `edit` 不重复创建、Release 不存在走 `create --notes-file`、远端缺失时 `--strict` 判失败等场景。
- 门禁接线：CNB `.cnb.yml` 两条 `deploy-gate`（PR 与 master）与 GitHub `test-gate.yml` 的 `deploy-gate` 均加入 `release.sh` / `release_drill.sh` 的 `bash -n` + `shellcheck --severity=warning`，并跑 `release_drill.sh` 与 `release.sh --local-only --dry-run`；`deploy/check_manifest.sh` 新增发布接线断言（dry-run 闸门存在、`^{commit}` 与 `refs/tags/<tag>^{}` 解引用未被删、无内联令牌、Release 工作流的 `push tag v*` 触发/`contents: write`/`fetch-depth: 0`/`--print-notes` 齐备、双平台各 2 处调用）。
- `README.md` 新增「发布流程（维护者）」一节（四步校验、开关表、远端解析与凭据说明、发版顺序）并在 CI 工作流表登记 `release.yml`。
- 不变量：本批次**不改动** Go / 前端 / PHP 测试与既有 CI 门禁；发布脚本只读版本号与 CHANGELOG，不生成、不改写 `openapi.json` 与静态资源。

### 文档 / 契约 — OpenAPI schema 细化（P3-5）
- `backend/cmd/openapi` 改用 `go/ast` 解析 `router.go`：修复集合路由（`group.GET("", …)`）被行正则静默丢弃的缺陷，**17 个列表 / 创建端点**（`/admin/api/short-urls`、`/admin/api/configs`、`/admin/api/users` 等）首次进入规范（107 → 117 path、123 → 140 operation）。
- 请求体 schema 取自 handler 请求结构体的 `json` tag 与 `binding` 规则（`required` → `required`，`min=/max=` → `minLength`/`maxLength`/`minimum`/`maximum`，`email`/`url` → `format`，`oneof=` → `enum`）；query 参数取自 `c.Query`/`c.DefaultQuery`、`pkg.ParsePagination` 与包级辅助函数（`parseShortUrlFilters` 由 List/Export 共享）。
- 响应结构取自 `model` / `service` 结构体（分页信封、数组、`{sessions:[…]}` 包装、`time.Time` → `date-time`）；规范**不含**任何密钥 / 哈希字段（有测试断言）。
- 每个端点声明 `security` 与所需权限点 / API Key scope；新增 `components.securitySchemes`（`adminCookie` / `memberJWT` / `apiKey`）与 `components.schemas`（`Error` / `Paginated` / `PHPShortUrlResult` / `PHPBatchRow`）；错误响应按 handler 实际 `pkg.Fail` 状态码逐个生成。
- `api.html` 新增「机读规范」「鉴权方案」「公共响应信封」「通用 Query 参数」「管理台短链接口的字段」五节，与 `openapi.json` 同源；新增测试断言文档里写的字段与 Query 参数都出现在规范中。

### 测试 / 质量门禁 — axe、Lighthouse 与真实后端 Playwright E2E（P3-4）

**axe 无障碍检查**
- `tests/ui/browser_regression.py` 新增「axe 无障碍扫描」段落：管理台（登录 / 仪表盘 / 短链列表 / 注册用户 / 系统配置 / 系统监控，含**暗色模式**下的仪表盘与系统配置）与会员端（登录 / 概览 / 账户设置）共 11 个页面状态注入 `axe-core` 4.14 并断言 **critical + serious 违规节点数为 0**（回归 99 → 112 项）。暗色单独扫一遍是必要的：语义色在暗底上是另一套值，亮色过不代表暗色过。
- `axe-core` 走 `frontend` 的 devDependency（随 `package-lock.json` 锁版本），**离线可复现，不依赖外网 CDN**；注入用 `page.evaluate` 而不是 `add_script_tag`，因此不会在严格 CSP 下多出一条内联脚本违规（回归里有专门断言）。
- `frontend/src/utils/a11y.ts`（Element Plus 分页条数下拉的 `aria-label` 补救）配 `utils/__tests__/a11y.spec.ts`（4 项，前端单测 102 → 106）。
- 豁免清单 `AXE_EXEMPTIONS`（`rule → 允许节点上限 + 原因`）当前为空，且**只允许 moderate/minor 级别**：critical/serious 出现即失败，豁免超额同样判失败。
- 检查出的问题**全部修复**（不是靠豁免绕过）：
  - Element Plus 的 `:root { --el-color-primary: #409eff }` 在产物里加载更晚，把 `index.scss` 里的 `--el-color-primary: var(--dwz-petrol)` 整段盖了回来 —— 运行时按钮实际是默认蓝白字（对比度 2.78:1）。改用 `html:root:not(.dark)` 提升特异性，并把 `success/warning/danger/error/info` 换成与 `--dwz-good/warn/bad` 同族的可读值（前景色与自身 light-9 浅底组合均 ≥ 4.5:1）。
  - 占位符文字 `--el-text-color-placeholder` 默认 `#a8abb2`（白底 2.3:1）改为 `#6b7280`（4.8:1）；新增 `--dwz-text-dim-strong` 供压在浅底上的小字号（配置项类型标签，原 4.44:1 → 5.7:1）；`--dwz-amber-deep` 由 `#d13a23` 收敛为 `#c9331c`（在 `--dwz-coral-soft` 上 4.8:1），待办角标由 `--dwz-amber` 改用 `--dwz-amber-deep`。
  - 侧栏菜单的 `el-menu-item-group`（渲染 `<li><div/><ul><li role=menuitem>`）嵌在 `<ul role=menubar>` 里构成 `aria-required-children` / `aria-required-parent`（1+14 节点），改为 `role="presentation"` 的分组标题与菜单项同级。
  - 筛选用的 `el-select` / 配置项 `el-input` 补 `aria-label`；`el-pagination` 的每页条数下拉（Element Plus 不接受外部 `aria-label`）由 `frontend/src/utils/a11y.ts` 的窄作用域 MutationObserver 补齐；按钮 `aria-label` 与可见文案对齐（`label-content-name-mismatch`）。
  - 会员端数据中心的周期切换原本标成 `role="tablist"` 但没有对应 tabpanel，改为 `role="radiogroup"`。
  - 会员端登录页补 `<main>` 地标（Lighthouse `landmark-one-main`）；登录页两处低对比小字（管理台页脚 `#9cb1b6`、会员端副标题 `#9aa7aa`）改用令牌。
  - 暗色模式两处（只有单独扫暗色才会暴露）：`--dwz-petrol` 在暗色是浅蓝 `#6ea0ff`，配白字仅 2.58:1 —— `html.dark` 下把 `--el-color-white` / `--el-button-text-color` 改为深墨 `#0b1017`（7.25:1），`quick-btn` 前景改跟 `--el-color-white`；配置项类型标签写死的浅底 `#eef3f4` 改用 `color-mix(currentColor 12%)`，否则暗色下浅底配浅字掉到 1.64:1。

**Lighthouse 门禁**
- 新增 `tests/lighthouse/`：`quality-gate.mjs`（门禁本体）+ `static-server.mjs`（本地静态服务，与浏览器回归同一套 SPA 路由；API 路径统一回 401 而不是回落 index.html，否则前端路由守卫会误判为已登录、转去审 403 页）+ 独立的 `package.json` / `package-lock.json`（`lighthouse` 13.x 装在 `tests/lighthouse` 下，与 `frontend` 的依赖和 `npm audit` 隔离）。
- 目标页面：管理台登录页 / 管理台仪表盘 / 会员端登录页。**硬门禁** `accessibility ≥ 95`、`best-practices ≥ 93`；`performance ≥ 70`、`seo ≥ 80` 为观察阈值（静态站点分数易抖动，不设 0 分阈值也不卡 90+）。
- Chromium 自动探测（`CHROME_PATH`/`CHROME` → `PLAYWRIGHT_BROWSERS_PATH` 下的 `chromium-*` → PATH 上的 chrome/chromium），找不到以 **exit 2** 明确报错并给出安装命令，**不静默跳过**；支持 `LH_REPORT_DIR` / `LH_SUMMARY_FILE` 落盘完整 JSON 与摘要，`LH_MIN_*` 覆盖阈值。
- 本轮实测：accessibility 91 → 100、best-practices 96~100（修复前 `color-contrast` 与 `landmark-one-main` 均为 0 分）。

**真实后端 Playwright E2E**
- 新增 `tests/e2e/real_backend_e2e.py`（26 项），`BASE_URL` 指向真实运行的 Compose 栈（nginx + PHP + Go + MySQL + Redis），已接入 `deploy/e2e.sh` 末尾（缺 Playwright 以 exit 2 明确提示，`E2E_SKIP_BROWSER=1` 可显式跳过）。
- 覆盖：管理台登录 → 创建短链（接口 200 + 短码）→ 列表可见 → 真跟一次 302 跳到目标地址；收紧后的 CSP 与关键安全响应头在位；会员注册 → 自动登录 → 概览指标卡 → 创建短链 → 我的短链可见 → 数据中心（空数据不崩）→ 账户设置 → 退出后再登录；举报表单提交 → 拿到查询编号 → 凭编号查到处理状态 → 无编号 GET 回到表单页；全程零未预期控制台错误（4xx 白名单只有 `auth/me` 的未登录 401、无 SMTP 的验证邮件 400、站点根 favicon 404 三条，且各自写明原因）。
- 用户名 / 邮箱 / 目标 URL 都带时间戳 + 随机后缀，可重复运行（已实测连续两次全绿）。
- **真实栈抓到的缺陷**：`/member/api/overview` 在会员没有任何点击数据时把 `trend`/`top`/`referrer_types`/`devices`/`browsers`/`countries` 序列化成 `null`（Go nil 切片），会员端数据中心 `overview.trend.length` 直接 TypeError 白屏 —— mock 回归永远看不到这个问题。已在 `member_api.go` 的构造点初始化为空切片，并补 `internal/service/member_overview_test.go`（锁 JSON 形状 + 锁构造点）防止回退。
- 举报提交用真实存在的短码（脚本建链后取其短码），避免 `report.php` 的「短链不存在」分支误判。

**CI 接入**
- GitHub `test-gate.yml`：新增独立 `lighthouse` job（构建前端 → `tests/lighthouse` 的 `npm ci` → 用 Playwright 预装的 Chromium 跑门禁 → 上传报告 artifact）；前端 job 的浏览器回归现在也断言 axe。
- GitHub `e2e.yml`：跑 `deploy/e2e.sh` 前显式安装 Python Playwright + Chromium（脚本内部的真实后端 E2E 需要真浏览器）。
- CNB `.cnb.yml`（PR 与 master 两条流水线同步）：test-gate 新增两个 stage —— 「浏览器回归与 axe 无障碍门禁」（`mcr.microsoft.com/playwright/python`，自带与版本匹配的 Chromium）与「Lighthouse 质量门禁」（`mcr.microsoft.com/playwright`，自带 Node 24 + Chromium），两者复用前端 stage 产出的 `frontend/dist` 与 `axe-core`，并在脚本开头自检产物存在（缺则明确报错，不假通过）。
- **修复（PR #80 test-gate 红）**：`mcr.microsoft.com/playwright/python:v1.63.0-noble` **不含 Python `playwright` 包**（官方文档：镜像只有浏览器与系统依赖，包需自行安装），stage 里 `python3 tests/ui/browser_regression.py` 直接 `ModuleNotFoundError: No module named 'playwright'`。两处浏览器回归 stage 现改为 `pip install --break-system-packages playwright==1.63.0`（与镜像标签同版本，版本不一致会去找不存在的浏览器 revision 而报 `Executable doesn't exist`），并加一条自检：包可导入 + 版本 == `/ms-playwright/.docker-info` 的 `driverVersion` + `p.chromium.executable_path` 真实存在，任一不满足就点名报错退出。`deploy/check_manifest.sh` 新增断言：两处 stage 各有一条 `pip install ... playwright==`，且包版本与镜像标签一致（防回退）。
- 文档：README 补「无障碍（axe）与 Lighthouse 门禁」「真实后端 Playwright E2E」两节（含本地运行命令、阈值表、环境缺依赖时的退出码约定）与 CI 表格。

## v1.1.6 — 2026-12-17

会员账号安全：两步验证（TOTP + 一次性恢复码）与登录设备/会话管理，Go 会员 API 与 PHP 前台共享同一套会话及二次验证策略。

### 功能
- **会员两步验证（TOTP）**：会员中心「账户设置」新增安全面板。`GET /member/api/security/totp` 查看状态；`POST .../provision` 获取密钥与 `otpauth://` URI（含二维码）；`POST .../enable` 校验当前密码 + 6 位动态码后启用并一次性返回 8 个恢复码（`XXXXX-XXXXX`）；`POST .../disable`、`POST .../recovery-codes` 需当前密码 + 动态码/恢复码。密钥使用 AES-256-GCM 加密落库（密钥由共享 `member_secret` 派生，Go/PHP 双向互通），恢复码仅存 SHA-256 哈希，单个恢复码一次性消费且并发下条件更新防重放。
- **登录与敏感操作校验**：开启 2FA 后，PHP `member.php` 登录在密码正确后要求动态码或恢复码（缺失返回 `401` + `data.totp_required=true` / `result 10026`，错误返回 `10027`，独立限流 8 次/15 分钟）；修改密码、修改邮箱、注销账号同样要求二次验证，缺码返回 `422/10026`。静态首页登录页（会员中心 `/member/login`）自动展开验证码/恢复码输入框；首页会话（`member.php` 默认 GET）与会员 API 一致校验会话状态。
- **登录设备与会话管理**：新增 `member_sessions` 表，每次登录签发独立 `jti` 写入会员 JWT 并在 `member_sessions` 记录 IP / UA / 设备 / 活跃时间。会员端 `GET /member/api/security/sessions`、`DELETE .../sessions/:id`、`POST .../sessions/revoke-others` 可查看设备、退出单设备、退出其他设备；PHP 单设备登出仅吊销当前会话行（不再连带踢出其他设备，旧会话仍按 `token_version` 兜底）。Go `MemberAuth` 对带 `jti` 的令牌强制校验活跃会话（已吊销 401、存储故障 503 fail-closed），旧版无 `jti` 令牌兼容至过期；`cmd/verify` 等内部工具令牌不受影响。
- **会话清理与隐私**：夜间清理任务新增 `cleanup_member_sessions`，删除已吊销或 180 天无活跃的 `member_sessions` 记录；`privacy.html` 补充两步验证与登录设备留存说明。
- **管理端**：会员列表新增「两步验证」列与登录设备/重置两步验证操作；`GET /admin/api/members/:id/sessions`（`members.read`）、`DELETE .../sessions`（全部强制下线，同时提升 `token_version`）、`DELETE .../sessions/:sid`、`POST .../totp/reset`（`members.update`），写操作记审计日志（`member_session_revoke` / `member_sessions_revoke` / `member_totp_reset`）。会员被禁用/删除时同步吊销全部会话。

### 迁移
- 新增 `php/add_member_security.sql`（挂在 `php/zz_single_db_scope_fixups.sql` 之后，幂等）：`members` 增加 `totp_secret`、`totp_enabled`、`totp_recovery_codes`、`totp_enabled_at`；新建 `member_sessions`（`session_id` 唯一、会员+活跃时间索引）。`install.sql` 与 `deploy/scripts/init_public_db.sql` 同步。

### 测试 / 门禁
- 新增 `tests/integration/member_security_test.py`（接入 `deploy/e2e.sh`）：覆盖设备列表/单设备退出/退出其他设备/PHP 单设备登出/管理员查看与强制下线（单台与全部）/PHP 会话同步失效、TOTP 开启（密码与验证码校验）、PHP 登录 `totp_required`、动态码、恢复码大小写容错与不可重放、剩余数量、敏感操作改密二次验证、恢复码重新生成与旧码失效、关闭与管理员重置。
- Go 新增 `pkg/member_totp_test.go`、`middleware/member_auth_test.go`、`service/member_security_test.go`；PHP `tests/php/function_test.php` 新增 RFC 6238 向量、窗口容错、恢复码一次性、设备名与加密往返断言（本地无 openssl 时自动跳过加密段）。
- `tests/ui/browser_regression.py` 64 → 67 项：会员安全面板与登录设备卡片渲染、移动端账户设置无横向溢出；版本断言同步 1.1.6。
- `deploy/selfcheck.sh` 关键迁移 10 项 / 关键列 13 项；`ci_migrate_drill.sh` 修复演练新增删除/重建会员安全列与会话表；`cmd/verify` schema guard 新增列/表；迁移注册表测试补齐顺序与 DDL 断言；`openapi.json` 按 1.1.6 重新生成。

## v1.1.5 — 2026-12-17

短链访问控制：生效时间（定时生效）与最大访问次数 / 一次性链接，Go/PHP 双路径共享同一策略与原子计数。

### 功能
- **生效时间 `start_at`**：短链可设置未来生效时间；未到时间 Go 与 PHP 跳转均返回 `403` + 品牌错误页「这个短链尚未生效」（不要求先解锁密码，避免泄露密码页）；为空立即生效；必须早于过期时间。管理台新建/编辑、会员中心创建、管理端 API 与 PHP `api.php` 单条建链均支持。
- **最大访问次数 `max_visits`**：1–1000000（填 `1` 即一次性链接）；未达上限前正常 302，达到上限后双路径返回 `410` +「这个短链已达到访问次数上限」。两条跳转路径共享 `short_urls.visit_count`，使用同一条件 `UPDATE ... WHERE visit_count < max_visits` 原子扣减，并发不超发；未设置上限的短链零额外写库。管理台编辑可修改上限（不能小于已访问次数）或填 0/清空恢复不限次数，历史计数保留。
- **界面**：管理台短链表单新增「生效时间」（日期时间选择）与「最大访问次数」；编辑按三态提交（未改不发送、清空发送 `""`/`0`）。列表点击列显示 `访问 已用/上限`；会员端创建表单新增对应两个选填项。
- **接口契约**：`POST /admin/api/short-urls`、`POST /public/api/short-urls`、`POST /member/api/links` 接受 `start_at`、`max_visits`；`PUT /admin/api/short-urls/:id` 接受 `start_at`（`""` 清除）与 `max_visits`（`0` 清除）；`api.php` 单条接受两个字段。`batch.php` 批量与导入暂不支持（文档已注明）。`api.html` 同步补充。

### 迁移
- 新增 `add_link_limits.sql`（挂在 `add_missing_columns.sql` 之后，幂等）：`short_urls` 增加 `start_at DATETIME NULL`、`max_visits INT UNSIGNED NULL`、`visit_count INT UNSIGNED NOT NULL DEFAULT 0`。旧短链默认立即生效、不限次数。

### 门禁 / 测试
- `tests/integration/f1_f4_test.py` 42 → 61 项：新增上限内跳转、超限 410、PHP/Go 共享计数、降低上限被拒、清除上限恢复、一次性链接跨路径消耗、非法 `max_visits`、未来生效双路径 403、清除生效恢复、生效晚于过期与格式非法被拒。
- `tests/integration/php_entry_test.py` 121 → 130 项：新增 PHP `api.php` 非法参数 422、后台落库校验、未生效双路径 403、清除后首次 PHP 302、随后 Go 410。
- `deploy/selfcheck.sh` 关键迁移 9 项 / 关键列 8 项；`ci_migrate_drill.sh` 旧库修复演练新增删除并重加三列；`cmd/verify` schema guard 新增三列；迁移注册表测试新增顺序断言；Go 新增 `pkg/link_window_test.go`、`handler/link_limits_test.go` 与错误页新类型断言；错误页请求编号测试保持覆盖。
- `openapi.json` 按 1.1.5 版本重新生成。

## v1.1.4 — 2026-12-17

部署自检、后台版本与更新提示、请求编号全链路可见，不可逆操作确认与移动端覆盖补齐，隐私留存口径与安全响应头收口。

### 运维 / 可用性
- 新增 `deploy/selfcheck.sh` 部署自检命令：检查容器与健康状态、`/health` 与关键页面、安全响应头（HSTS 仅 HTTPS）、API `no-store`、关键迁移与列、Redis PING、PHP `config.php` 的 `member_secret` / `$redis_*`、SMTP 配置、备份目录与最近备份时间；输出 PASS/WARN/FAIL，仅 FAIL 时非零退出。`deploy/e2e.sh` 每次全栈验证自动执行。
- 管理台「系统监控」新增「版本与更新」卡片：展示当前构建版本与 GitHub 最新发布 tag（`GET /admin/api/monitor/update-check`，后端缓存 6 小时，单次固定外网请求、超时 4 秒、失败不缓存且不阻塞监控页；可通过 `DWZ_UPDATE_REPO` 覆盖仓库，仅提示不自动升级）。
- 请求编号全链路可见：nginx `$request_id` 统一注入 Go 代理头与 PHP `fastcgi_param`；Go/PHP 品牌错误页在访客可见位置显示「请求编号」，前端 API 错误提示自动附带 `（请求编号 …）`，便于按截图对照日志。

### 安全 / 隐私
- API 响应统一 `Cache-Control: no-store`（`/admin/api/*`、`/member/api/*`、`/public/api/*`）。
- HSTS 改为按协议条件输出：仅在 HTTPS（含外层可信代理标记 https）响应发送，明文 HTTP 不再输出；CSP 暂保留 `style-src 'unsafe-inline'`（评估结论：待移除组件内联样式后再收紧）。
- 不可逆操作统一走 `confirmDanger`（红色确认按钮、禁止点遮罩误关）：补齐角色删除、API Key 吊销/轮换、Webhook 删除/轮换、违规记录删除/批量删除、短链删除/恢复、批量操作确认与会员端删除/批量删除。
- `privacy.html` 新增留存期限表：点击明细（含 IP/UA/Referer）默认 90 天、审计日志（操作/IP/UA）默认 180 天、违法举报记录不超过 180 天，并写明后台可配置；修正审计日志页硬编码「保留 90 天」为「默认保留 180 天（可配置）」。

### 样式 / 移动端
- 角色管理、API Key、Webhook、审计日志四个管理台表格页新增 ≤640px 卡片视图（保留关键信息与全部操作，审计详情可折叠展开）。
- 统一管理台视觉基线：按钮/输入框圆角、对话框视口宽度上限、空态间距与焦点环；全局 `:focus-visible` 与 `prefers-reduced-motion` 沿用。

### 测试
- `tests/ui/browser_regression.py` 59 → 64 项：新增监控版本卡、角色/API Key/Webhook/审计日志移动端卡片断言。
- `tests/integration/php_entry_test.py` 119 → 121 项：PHP 与 Go 两条错误页均断言展示 32 位请求编号且与 `X-Request-ID` 响应头一致。
- `deploy/smoke_test.sh` 26 → 35 项：补全首页安全响应头、HTTP 下不发送 HSTS、API `no-store` 与 nginx 请求编号透传断言。
- 后端单测：`pkg.CheckLatestRelease` 解析/缓存/失败不缓存/过期、`RequestID` API `no-store`、错误页请求编号。

## v1.1.3 — 2026-12-17

举报闭环、双路径状态码统一、OpenAPI 机读规范同步、管理台移动端与无障碍改进，以及 CI 依赖漏洞/浏览器回归门禁。

### 功能
- **违法举报闭环**：`report.html` 增加在线举报表单，`report.php` 校验短链（支持完整短链、`/r/<code>`、`/do.php?uid=` 与裸短码）后写入 `violation_reviews`（`source=report`，新增 `uid` / `detail` / `contact` 字段与索引），支持 JSON/品牌化 HTML 两种响应；按 IP 限流 10 次/小时、同 IP 同短码 24 小时去重、隐藏蜜罐防刷、跨站 Origin 拒绝；管理台「违规审核」新增来源标签、被举报短码、举报详情与联系方式列，并新增移动端卡片视图。
- **`api.html` / `openapi.json` 文档同步**：`cmd/openapi` 扩展为同时生成 Go 路由与 PHP 前台入口（`api.php` / `batch.php` / `do.php` / `report.php`）的 OpenAPI 3.0 规范，自动声明路径参数、请求体与错误响应，版本号取自 `frontend/package.json`；`openapi.json` 随站点对外提供（`/openapi.json`），CI 生成后与仓库文件 diff，漂移即阻断。

### 修复 / 一致性
- PHP `do.php` 对禁用 / 已删除短链由 404「短链不存在」改为 410「这个短链已被停用」，与 Go 跳转路径的状态码和文案完全一致；集成测试由宽松断言收紧为精确断言。

### 样式 / 体验 / 无障碍
- 管理台移动端：≤640px 侧栏改为抽屉覆盖层（遮罩/菜单点击自动收起），工具栏与表单单列化；短链列表与违规审核新增移动端卡片视图（保留勾选、批量计数与全部行操作），表单栅格在窄屏折为单列。
- 无障碍：管理台新增「跳到主内容」链接与 `#main-content` 主内容地标、主导航 aria-label、按钮可访问名称校验；侧栏页脚版本号改为构建期注入（此前硬编码 v1.1.0）；危险操作（配置回滚、删除用户/域名/注册用户）统一走 `confirmDanger`（红色确认按钮、禁止点遮罩误关、区分取消与关闭）。
- 响应头：nginx 新增 `Cross-Origin-Opener-Policy: same-origin`、`X-Permitted-Cross-Domain-Policies: none`；管理台/会员中心入口 HTML 设 `Cache-Control: no-cache`，带内容哈希的静态资源保持 30 天缓存，避免发布后旧入口引用已删除 chunk。

### 安全 / 供应链 / CI
- GitHub `test-gate` 新增 Go `govulncheck`、前端 `npm audit`、`openapi.json` 一致性检查，并在 frontend job 中安装 Playwright 后自动运行 59 项浏览器回归；CNB `test-gate` 同步加入 `govulncheck`、`npm audit` 与 `openapi.json` 一致性检查。
- 浏览器回归从本地 `.workbuddy/verify` 迁移进仓库 `tests/ui/browser_regression.py`（路径/浏览器可配置，不再依赖本机绝对路径），新增管理台无障碍、移动抽屉侧栏、移动短链卡片与举报字段渲染断言（48 → 59 项）。

### 迁移
- 新增 `add_violation_report_fields.sql`：为 `violation_reviews` 幂等添加 `uid` / `detail` / `contact` 列与 `idx_uid` 索引；`deploy/ci_migrate_drill.sh` 与迁移注册表契约测试同步覆盖。

## v1.1.2 — 2026-12-17

测试补强与构建供应链加固：补齐 PHP 前台入口 HTTP 级集成测试并修复其发现的两处缺陷，固定 Go 工具链到 1.26.12，全栈 E2E 接入 GitHub Actions 自动执行。

### 安全 / 修复
- 会员在 PHP 入口注销账号后，其名下短链在 Go 跳转路径上不再最长 1 小时仍从 Redis 缓存返回 302：`deploy/docker/init.php` 生成的 `config.php` 写入 Redis 连接信息，注销时同步停用短链并直接 `DEL shorturl:<uid>`（`includes/function.php` 的 `invalidate_short_url_cache`，Redis 不可达时仅记日志、由缓存 TTL 兜底）。既有部署可在 `config.php` 手动补 `$redis_host` / `$redis_port` / `$redis_password` 启用（见 `config.sample.php`）。
- 统一短链跳转页的 `Referrer-Policy`：nginx 不再用全局 `strict-origin-when-cross-origin` 覆盖 PHP 发出的 `no-referrer`，改为按路径映射 `/do.php` 与 `/[code]`、`/r/:code` 输出 `no-referrer`，避免响应里出现冲突的双头。

### 测试
- 新增 `tests/integration/php_entry_test.py`（104 项）并接入 `deploy/e2e.sh`：经 nginx + PHP-FPM + Go 对 `member.php` / `api.php` / `batch.php` / `do.php` 做 HTTP 级集成验证，覆盖会话与 Cookie 属性（HttpOnly、SameSite、仅 HTTPS 时 Secure）、CSRF 与限流、注册/登录/改密/改邮箱/注销及旧令牌吊销、游客 `claim_token` 只在首次创建返回且仅以 SHA-256 落库、密码短链双路径解锁与 Cookie 互通、过期 410 / 禁用删除停止跳转双路径一致、批量去重/超限/密码、点击计数与注销联动停用短链。

### 构建 / 供应链
- Docker 构建镜像、CNB 流水线与 GitHub Actions 统一固定 Go 工具链到 **1.26.12**（`golang:1.26.12-alpine` / `golang:1.26.12`），README 同步最低版本要求。低于 1.26.12 的工具链（如本地 1.26.2、setup-go 缓存的 1.26.11）会被 `govulncheck` 命中标准库已知漏洞，1.26.12 下扫描结果为 `No vulnerabilities found`。
- 新增 `.github/workflows/e2e.yml`：在带 Docker 的 GitHub 托管 runner 上执行 `deploy/e2e.sh`（手动 / 每日夜间 / `v*` 标签触发），补上 CNB 构建阶段无 Docker daemon 无法运行全栈 E2E 的缺口。

## v1.1.1 — 2026-12-17

审计发现的高/中/低危项收口（F1–F9）：短链归属凭证、默认部署下的密码短链跳转、全新部署的 Webhook 迁移、Webhook 投递的 SSRF 防护，以及会话吊销精度、TLS 反代 Cookie、CSV 导出与权限点粒度。

### 安全 / 修复
- **游客短链认领改为凭证校验**：匿名前台建链时服务端签发一次性 `claim_token`（仅存 SHA-256 哈希于 `short_urls.claim_token_hash`），只返回给创建它的浏览器；会员认领必须同时提交 `uid` 与 `claim_token`（`POST /member/api/links/claim` 请求体改为 `{"links":[{uid, claim_token}]}`）。仅 `source=web` 且无归属的游客短链可认领，管理员 / API Key 创建的短链一律不可认领，认领成功后立即清空令牌哈希。旧版仅凭公开短码认领的请求被拒绝（400）。**旧版本地已生成的游客短链没有令牌，不再支持认领。**
- **密码保护短链在默认 Docker 部署下解锁后不再 404**：`/r/:code` 与 `/:code` 都经 nginx 代理到 Go 后端，解锁成功后的 302 目标在两种入口下都可正常跳转；同步更新 `deploy/smoke_test.sh` 断言双路径。
- **全新部署 Webhook 功能可用**：`add_webhooks.sql` 建表直接包含 `secret_rotated_at`，`add_p1_p2_enhancements.sql` 改挂在 `add_webhooks.sql` 之后（此前 P1/P2 链被提前到基础建表之前，导致 ALTER 被静默跳过）；新增幂等修复迁移 `fix_webhook_secret_column.sql` 为既有库补列。
- **Webhook 投递改为 SSRF-safe 客户端**：在拨号层拒绝私有/回环/链路本地地址（含 DNS 重绑定），并对重定向逐跳校验；创建、投递、重试与 ping 均受同一约束。
- 新建用户、改密后同一秒内的首次登录不再被会话吊销水位线误判为「会话已失效」：`iat`/`exp` 与水位线都改为毫秒精度，水位线的 +1s 余量收到 +1ms。升级前写下的秒级水位线会被识别并换算，存量会话不受影响。
- 反向代理终止 TLS 的部署下，管理员会话 cookie 与密码解锁 cookie 的 `Secure` 判定统一走一处（`pkg.RequestIsHTTPS`），且只采信可信代理传来的 `X-Forwarded-Proto`；docker 内置 nginx 不再用 `$scheme` 覆盖外层传入的协议头（PHP 侧同步透传）。
- 所有 CSV 导出的公式注入防护收敛为一份实现（`pkg.CSVSafeCell` / `pkg.CSVGuardPrefix`）：统计导出的标题与审计导出的 IP/User-Agent 此前未中和 `= + - @` 前缀。
- API Key 的轮换 / IP 白名单与 Webhook 的 ping / 重放 / 密钥轮换不再复用 `create` 权限点：新增 `api_keys.update`、`webhooks.update` 两个权限点，内置 admin 角色按原有能力镜像授予（升级后行为不变），operator/viewer 仍拿不到。

### 迁移
- 新增 `add_guest_claim_token.sql`（`short_urls.claim_token_hash`）、`fix_webhook_secret_column.sql`（`webhooks.secret_rotated_at`）、`add_api_key_webhook_update_permissions.sql`（`api_keys.update` / `webhooks.update` 权限点与 admin 授权）；升级需先执行 `cmd/migrate` 再重启 Go 服务。

### 门禁 / 测试
- `tests/integration/f1_f4_test.py` 常驻集成套件经 nginx + PHP + Go 全栈验证：游客短链认领令牌（缺失/错误令牌拒绝、管理员与 API Key 短链不可认领）、密码短链解锁后跳转、全新部署 Webhook 建列与创建、内网地址订阅创建/投递拦截；`deploy/e2e.sh` 自动执行。
- test-gate 新增「真实迁移顺序门禁」（`deploy/ci_migrate_drill.sh`）：空库上跑真实的 `cmd/migrate`（顺序由迁移注册表决定，不再是写死的手工 import），再断言那批「顺序错了就会被静默跳过」的列与权限点真的存在，并验证二次执行幂等。
- drill 镜像补 `php83` + `php83-mysqli`，门禁得以跑全量迁移（含 `php/*` 公共库脚本）。
- `deploy/check_manifest.sh` 增加接线断言：两条流水线都调用迁移门禁、Go 阶段确实构建了 `verify-bin/migrate`、镜像里确实装了 php。
- 新单测：JWT 毫秒精度与秒级旧 token 兼容、吊销水位线毫秒比较、`RequestIsHTTPS`、CSV 公式中和（含两个导出 handler 的行为断言）、API Key/Webhook 权限点绑定与种子授权。
- `tests/integration/f1_f4_test.py` 扩充到 42 项，覆盖 F1–F8。
- `cmd/verify` 支持在同一数据库上幂等重跑：显式重置违规审核种子 ID，清理上次运行创建的测试链接 / API Key / Webhook 后重建；CNB `verify/p1p2` 流水线连续执行两次验证（覆盖种子清理与重放路径）。
- 补齐路由与 handler 单测：`router.Setup` 路由接线与匿名访问拒绝矩阵（router 覆盖率 0% → 96.9%）、配置读取脱敏 / 部分更新保留元数据 / 历史脱敏 / 回滚状态映射、管理员登录 Cookie 属性 / 刷新 Cookie 回退 / 登出清理 / `/auth/me`、认领接口拒绝旧版仅 uid 负载（handler 覆盖率 10.0% → 17.3%）。
- `verify/p1p2` 流水线改为构建并执行真实 `cmd/migrate`（移除手工 `mysql < migrations/*.sql` 列表），`check_manifest.sh` 禁止回退；真实迁移门禁新增「存量库修复演练」：模拟旧库缺 `secret_rotated_at` / `claim_token_hash` / 新权限点后重跑迁移，断言补齐且幂等。

## v1.1.0 — 2026-12-16

本轮按用户 / 管理员 / 开发三方视角收口，重点是与部署可用性和授权粒度有关的缺口。

### 用户
- 源码部署不再因 `member_secret` 缺失导致会员中心全部 401：`config.example.yaml` 补齐该键，服务端启动时对空值/占位值直接拒绝启动，新增 `cmd/genkeys` 一次性生成 PHP/Go 共享密钥，`setup.php` 自动打印可粘贴的 YAML 行。
- 会员中心新增账号设置：修改密码、修改邮箱（验证状态归零并作废会话）、注销账号（停用账号 + 停止名下全部短链 + 保留统计与审计）。均需密码确认，注销额外要求输入 `DELETE`。
- 无 SMTP 的自建部署：管理员可在「注册用户」页手动验证邮箱，解锁批量生成。

### 管理员
- 违规检测增加页面正文深度扫描：SSRF-safe 抓取 + 关键词匹配，每 6 小时轮换扫描一批存活短链，命中写入违规审核队列（不自动封禁，避免误伤）。运维页可手动触发 `scan_violations_deep`。
- RBAC 拆分被复用的资源：`webhooks`/`violations`/`members`/`monitor` 各有独立权限点，不再与 `api_keys`/`audit`/`users`/`stats` 绑定；旧死权限由迁移清理。
- 统计导出恢复：`stats.export` 重新可用，按当前筛选导出概览/趋势/Top50 的 CSV。
- 审计日志新增保留期与清理任务（默认 180 天，可在系统配置调整）。

### 开发 / 安全
- 管理台令牌从 `localStorage` 迁到 HttpOnly + SameSite=Lax Cookie；Bearer 仍兼容脚本调用。管理 API 增加 Origin/Referer 同源校验；刷新失败时排队请求改为 reject 而非带空 token 重放。
- 新增 `cmd/openapi`：从 `router.go` 直接生成 OpenAPI 路径清单，避免 API 文档与路由漂移。
- 新增 `deploy/e2e.sh`：一键拉起隔离的 Docker Compose 栈、等待初始化、跑 23 项冒烟断言、自动拆栈删卷，全程无交互；`deploy/smoke_test.sh` 可对任意已部署实例单独执行。
- 新增迁移：`add_fine_grained_permissions.sql`、`add_stats_export_permission.sql`、`add_audit_log_retention.sql`。
- 修复登录页会话探测触发的无限重定向：`/auth/me` 等认证态接口 401 不再触发整页跳转，已在登录页时 `hardLogout()` 直接返回。
- 修复三处前后端请求体契约不一致：新建短链（`long_url`/`uid` → `url`/`custom`）、系统配置（`items` → `configs`）、API 密钥（`permissions` 数组 → JSON 字符串、`expires_days` → RFC3339 `expires_at`）；三处均补了契约单测。
- 移除管理台/会员中心的外部字体 CDN 与内联兜底脚本，消除加固部署 CSP 下的控制台错误；沿用 CSS 系统字体回退。
- 前端依赖升级到无已知漏洞版本（axios / vue / follow-redirects / source-map-js 及构建期 minimatch），`npm audit` 归零。
- 会员侧写操作（删除 / 改目标 / 改有效期 / 续期）补齐跳转缓存失效：此前已删或已改的短链在 `/r/:code` 上最多仍按旧值跳 1 小时，与 `do.php` 结果不一致。
- 会员侧建链与改链补齐后台治理开关：违规拦截与审核入库、有效期白名单、自定义短码开关与格式校验（此前只作用于管理端与公开 API）。
- 会员侧生成的短码首次尝试也带随机盐，不再由 `md5(url + scope)` 确定性推导。
- 建链 / 改链 / 批量建链的响应补齐 `has_password`：此前只有列表与详情推导该字段，新建或编辑后返回 false，编辑页因此不显示"保留现有密码 / 清除密码"。

### 运维 / 部署（第二轮）
- `/health` 语义化：管理库不可达时返回 **503**（此前恒 200，编排层的探针形同虚设），响应体收敛为 `{"status":"ok"}`，不再向公网暴露连接池计数与 Redis 错误原文；详细诊断留在 `/metrics` 与需鉴权的 `/admin/api/monitor`。`backend/Dockerfile` 补 `HEALTHCHECK`。
- Go 侧 `http.Server` 补 `ReadHeaderTimeout`/`ReadTimeout`/`WriteTimeout`/`IdleTimeout` 与 `MaxHeaderBytes`（此前零超时，裸机部署可被 Slowloris 拖住）；全局中间件把请求体上限收到 4 MiB（`Content-Length` 与 chunked 都拦），不再只依赖 nginx 的 `client_max_body_size`。
- Redis 驱逐策略由 `allkeys-lru` 改为 `noeviction`：`jwt:revoked_before:*`/`jwt:blacklist:*`/`rl:*` 与跳转缓存共用同一实例，内存吃紧时被 LRU 驱逐等于「被禁用账号的旧令牌复活、限流桶清零」；启动时若检测到非 `noeviction` 会打告警。
- cron 任务加 MySQL `GET_LOCK` 跨副本互斥（锁名按任务区分，非阻塞跳过）：此前第二个 backend 副本会重复发到期提醒邮件、并发踩同一批行。
- 移除 `stats_hourly` 死表：`aggregate_stats` / `cleanup_stats` 每 10 分钟写入、每夜清理，但全仓没有任何查询读它（统计一律直查 `click_logs`）。任务、后台入口、`analytics.stats_hourly_retention_days` 配置项与表本体一并删除（`drop_stats_hourly.sql`）。
- 前端一键部署容器去掉 `seccomp:unconfined`（pid 落 tmpfs 后不再需要），回收被放宽的容器隔离。
- 会员改密强度对齐注册/重置：8-64 位且含字母数字（此前只要求 6 位，同一账号体系三套标准）。
- 批量条数统一由 `batch.max_urls` 决定：管理端 / 公开 API / 会员 API（含 CSV 导入）四处同源，`/member/api/summary` 下发 `batch_max_urls`，前端不再硬编码 100。
- CSV 导出统一带 UTF-8 BOM（管理端短链导出、会员导出此前没有，Excel 打开中文列乱码）；`RenewIfExpired` 续期后同步 `wjoy_log`（此前只改管理库，PHP 路径仍判过期返 410）。
- 删除死配置 `deploy/nginx/default.conf`（无任何构建加载）、死代码 `PickDomain/PickAvailable`；`DESIGN.md` 对齐实际两套 token（墨青 `#0e6e75` + Manrope/JetBrains Mono），不再描述第三套 Shadcn 配色。
- 管理台补齐首屏骨架屏：角色、域名、API 密钥、系统配置四处从 `v-loading` 遮罩改为骨架占位（与 `DESIGN.md` 加载态规范一致）。
- `.env.example` 必填项标注改为 4 项（原来写 3 项却标了 1/3~4/4）；`README` 批量条数改为「由 `batch.max_urls` 配置」。

- 真机跑通项（本轮实测修掉的 3 个上线阻塞）：
  - `click_logs` 月度分区补建此前**必然失败**：`TO_DAYS(?)` 用占位符绑值，MySQL 8.0 与 MariaDB 10.11 都报 `Error 1564 This partition function is not allowed`；同时边界日期用错了 layout（`"2006-01-01"` 会把日号与偏移量拼进字面量，1 月 1 日渲染成 `2027-02-02`）。现改为校验后的 `YYYY-MM-DD` 字面量（边界正则二次校验），cron / 运维页两条入口都能正常补出月份分区。
  - 运维页手动触发 `/admin/api/monitor/run-task` **会死锁**：`CronService.RunTask` 全程持有 `s.mu`，而任务体内部（`notePartitionRun`/`markRun`/`partitionSnapshot`）再次取同一把锁 —— 触发 `ensure_partitions` 后该 goroutine 卡死，随后所有 `/admin/api/monitor*` 请求一起阻塞。现改用独立的 `runMu` 串行化手工触发，状态锁不再跨任务体持有；`lastRuns` 改走 `markRun`。
  - 后台停用/删除短链后**两条跳转路径仍会短暂不一致**：`short_url.go` 的 legacy 兜底（`wjoy_log`）把 `status` 写死为 1，导致已删/已停用的短链在缓存失效后又被 Go 路径判为可跳（`/r/:code` 302 而 `do.php` 404），并把错误快照重新写回 Redis 一小时；另外 `Update` 只在改有效期时才同步 `wjoy_log.status`，纯 `status=0` 的停用要等 30 分钟对账才生效。现 legacy 兜底读取并沿用真实 `status`，`Update`/批量改状态都即时同步 `wjoy_log`。

### 升级注意
- 本轮新增迁移（含 `drop_stats_hourly.sql`，会删 `stats_hourly` 表与那条配置）必须在重启 Go 服务前执行；`jwt.member_secret` 现在为必填，源码部署请先运行 `cmd/genkeys` 并同步 PHP `config.php`。
- 管理台登录改为 Cookie 会话，升级后需重新登录；已签发的 localStorage 令牌不再被前端使用。
- Redis 需为 `noeviction`（compose 已改）；已有实例请自行 `CONFIG SET maxmemory-policy noeviction`。
- 若你自建 nginx 按过 `deploy/nginx/default.conf`，请改用根目录 `nginx.example.conf` 或 `deploy/docker/web/nginx.conf`。

## v1.0.0 — 2026-09-21

首个正式发布。此前该项目没有建立发布线（零 tag），部署方只能跟踪 `master` ——
本次把当前已验证的主干定为 v1.0.0，此后升级以 tag 为准。

### 鉴权与会话

- 管理台与会话生命周期收口：登录凭据分型（刷新令牌不再能当访问令牌用）、登出即作废、
  禁用账号/改角色/重置密码/删号**即时**作废已签发会话。
- 吊销存储不可用时按"拒绝"处理（503），不再降级为"当作没吊销"。
- 会员侧令牌走 HttpOnly cookie，并新增 API 同源校验。
- Cookie 与跳转地址不再写死站点根路径，子目录部署可用。

### 权限与归属

- 内置角色 `admin` / `operator` / `viewer` 有了最小权限种子（旧版本里它们一条权限都没有，
  受限账号登录后处处 403，实际迫使所有人用超管）。
- 权限位真正参与校验；API Key 具备 scope 与归属约束，跨账号读取/吊销他人密钥被堵住。
- 低权限账号不能再通过"改更高权限账号的密码/2FA"实现提权。
- 移除 `stats.export` 这条无接口校验的死权限。

### 限流、配额与风控

- 限流键统一命名空间并区分故障态；密码保护短链的尝试次数按 IP+短码限流。
- 会员建链总量上限（可后台调整）、批量操作上限由服务端下发，前端不再静默截断。
- 违规域名/关键词规则支持不重编译生效；云元数据地址与内网目标在建链阶段即被拒。

### 部署与运维

- 迁移体系单一事实来源，新增迁移文件无需改代码；迁移加分布式锁避免并发踩踏。
- 一键部署与备份/恢复脚本可用并纳入 CI 演练；`deploy/restore.sh` 提供恢复路径。
- 后台日志支持 JSON 格式输出以对接采集；健康探针区分"未配置/掉线/正常"三态。
- 敏感配置读取失败不再静默降级为放行。

### 后台与前台体验

- 列表页分页/筛选/批量/导出契约统一，CSV 导出与列表共用同一套筛选解析（此前两者可能不一致）。
- 修复"编辑管理员会静默清空其角色"这一自毁式交互。
- 暗色适配、对比度、键盘可达性等无障碍问题成批修正；受密码保护页跟随系统主题。

### 升级注意

1. 迁移只向前：打上本版本迁移的库**不要**退回更早代码运行。
2. 配了 Redis 的部署，在 Redis 不可达期间后台接口会返回 503（有意的安全取向）。
3. 生产请固定 tag：`git clone --branch v1.0.0` 或 `git checkout v1.0.0`，步骤见 README「版本与升级」。

### 本版本没有做的事

如实记录，避免被当作已覆盖：

- 未做 docker-compose 全栈端到端冒烟（维护机器无 docker 环境）；容器路径由 CI 静态门禁 +
  分步演练覆盖，不等于一次真实起栈验证。
- 与真实 Redis / MySQL 交互的行为（分布式锁竞争、吊销水位线读写、级联删除）在 CI 中不被覆盖，
  需要部署方在自己的环境里确认。
- 少量性能与数据规模相关项在缺乏真实数据基线前刻意不动，理由见 SECURITY.md 与代码内注释。
