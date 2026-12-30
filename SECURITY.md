# 安全策略

## 支持哪些版本

| 版本 | 支持状态 |
|---|---|
| 最新发布 tag（见 [CHANGELOG.md](CHANGELOG.md)） | ✅ 接受安全问题报告与修复 |
| 更早的 tag | ⚠️ 只在维护者有时间时回溯修复，不承诺 |
| `master` | ❌ 不作为发布渠道；它是随时可能含中间状态的开发线 |

**只随 tag 发布修复**。因此生产部署请固定到某个 tag 而不是跟踪 `master` ——
理由写在这里：数据库迁移向前不可逆，跟踪开发线意味着某次升级会把你的库推到
一个没有对应代码回退路径的状态上。

## 报告一个安全问题

**请不要开公开 Issue，也不要在群里贴复现步骤。** 本项目曾把一份逐条列出缺陷与
修法的审计文档直接提交进公开仓库，结果是：即便后来把它从历史里抹掉，那些细节
在被公开的时间窗内已经无法收回。这份经历决定的现在的流程 —— 细节先私下走，
修完并发版之后，再把可公开的部分写进 CHANGELOG。

1. **首选：GitHub 私有漏洞报告** —— 在 <https://github.com/motao123/dwz-shorturl/security/advisories/new>
   提交。该入口需要维护者在仓库 *Settings → Security → Private vulnerability reporting*
   里开启；若页面提示未开启，请走第 2 步。
2. **兜底：**在本仓库开一个**只写一句"安全问题，请私下联系"的空 Issue**（不要写
   组件名、不要写复现步骤、不要写版本号细节），并在评论里 @ 维护者 `motao123`，
   由维护者主动通过 Issue 私信或另建渠道与你接续。
3. 有条件的话请附：**受影响版本号**、触发所需的**最小配置**（是否 Docker、是否单库
   模式、是否配了 Redis），以及修复验证方式。复现代码可以后补，不必写在 Issue 里。

## 处理节奏

维护者是单人业余维护，**不承诺响应时限**，但可以承诺两件事：

- 收到后会先确认"是否已修复、影响哪个版本区间"，再讨论修复；
- 修复发版后，会在 CHANGELOG 里以**能力分组**的方式披露（例如"鉴权与会话"），
  而不是逐条列出可利用路径。需要更多技术细节时，请在修复确认后向维护者索取。

## 加固类变更会带来的行为变化（部署前值得知道）

这些是有意的取舍，不是 bug，写在这里免得被当成回归：

- **UTM 投放分析的数据边界（v1.39.0）**：`click_logs` 的 5 个 UTM 快照仅在跳转时从**最终目标 URL**解析（规则/A-B、额外路径、查询透传与 `dwz_cid` 合并之后），不从未开启查询透传的访客短链参数采集，避免伪造投放归因；每个值 trim 后截断到 128 字符，不新增手机号、邮箱等 PII。迁移不回填历史点击，旧点击按「未标记」统计。`GET /admin/api/stats/utm` 需要 `stats.read`、按当前工作区的短链范围过滤并排除 `is_bot=1` 的点击；转化仅通过 `conversions.click_id = click_logs.click_id` 且同工作区关联，金额按币种分别求和、不跨币种相加；该接口不暴露访客 IP、User-Agent 或原始 Referer。本功能不改变跳转状态码、缓存、密码页与拦截逻辑，也不新增外部请求。
- **链接多标签的权限与数据边界（v1.40.0）**：标签为工作区级共享数据（名称 1–32 字符、工作区最多 200 个、每条短链最多 20 个、调色板仅允许固定颜色键），不包含访客 IP、User-Agent、Referer 等 PII；`GET /admin/api/tags` 需要 `short_urls.read`，创建/改名/删除与 `POST /admin/api/short-urls/batch-tags` 需要 `short_urls.update`；管理台标签列表、筛选与关联计数均按当前工作区隔离，只统计未软删除短链。会员端仅可查看默认工作区标签池、新建标签并对**本人短链**批量添加/移除标签（跨会员短链返回 404，不泄露归属）；会员不能改名/删除共享标签。短链创建/编辑/列表的 `tag_ids` 会校验标签属于同一工作区；删除标签只删除 `short_url_tags` 关联、不删除短链，也不触达跳转/缓存。批量操作先整体校验、再在事务内落库；CSV 导出中的标签名沿用统一公式注入转义。本功能不新增外部请求，不改变跳转、限流或鉴权路径。
- **通知设置与告警网关安全边界（v1.38.0）**：通知渠道配置（群机器人 Webhook URL、Telegram Bot Token、WxPusher AppToken、自定义 Webhook URL 与敏感 Header）以 AES-256-GCM 密文存放于 `notification_channels.config_enc`，密钥由部署 `jwt.member_secret` 派生；管理 API 列表与编辑回显只返回 `******`，更新时保持 `******` 或留空保留原密文，渠道类型不可修改，凭据不写入审计日志或错误消息。查看渠道需 `configs.read`，新增/编辑/删除/测试与读取网关令牌需 `configs.update`，写操作沿用高风险操作二次验证（step-up）；测试发送按管理员限流 10 次/10 分钟。测试发送器复用 SSRF 安全 HTTP 客户端（拒绝回环/内网/元数据地址与不安全重定向），企业微信/钉钉/飞书仅允许官方域名白名单，传输错误只返回脱敏原因而不回显含 Token 的 URL。本地告警网关令牌由 `jwt.member_secret` 经 HMAC-SHA256 独立派生（与管理员/会员会话密钥域分离），`GET /admin/api/notification-channels/gateway-config` 位于管理员 Cookie 鉴权之外但必须以 `Authorization: Bearer` 常量时间比较通过，按 IP 限流，仅返回已启用渠道的解密配置；令牌可在后台仅向 `configs.update` 展示，`jwt.member_secret` 轮换后旧令牌立即失效。告警网关远程配置请求不跟随重定向、不使用环境代理、限制响应体积，缓存与 `alert_gateway.env` 均为 root 600；日志与 `/health` 不输出令牌或凭据。真实外部渠道凭据由运维通过后台填写，不应提交到代码仓库或生产 `UPGRADE-NOTES`。
- **配了 Redis 却连不上时，后台接口会返回 503**（不是放行）。登出、禁用账号、改密、
  改角色的吊销记录都存在 Redis 里；"读不到就当没吊销"等于把吊销存储打挂即可绕过。
  没有配置 Redis 的部署不受影响，此时该能力按未启用处理。
- **禁用账号、改角色、重置密码、删号会立刻作废该账号已签发的全部会话**，
  在线用户会被要求重新登录。
- **会员 API 校验同源**，非本站来源的跨域调用会被拒绝。
- **管理台令牌改为 HttpOnly Cookie**，不再写入 localStorage；管理 API 同样校验
  Origin/Referer 同源。升级后需要重新登录一次，旧的前端令牌不再被消费；使用
  Bearer 调用的脚本客户端不受影响（无 Origin 头的非浏览器请求照常放行）。
- **会员令牌改为 HttpOnly + SameSite=Lax Cookie**（`dwz_member_token`）。
  `member.php` 的注册/登录/默认会话 JSON 响应不再返回 `token`，会员中心前端也不再把
  令牌写入 `sessionStorage`；会员写接口继续由 Origin/Referer 同源校验保护。登出、
  改密、改邮箱、注销账号会同时清除该 Cookie。依赖 JSON 中 `token` 字段的第三方脚本
  需改为携带 Cookie，或从登录响应的 `Set-Cookie` 提取后以 `Authorization: Bearer` 调用。
- **查询参数透传与 Open Graph 预览安全边界（v1.19.0）**：`og_image` 在保存前经过与创建短链相同的 `service.ValidateURL` SSRF 校验（仅 http/https、拒绝内嵌凭据、拒绝解析到内网/环回/链路本地/云元数据地址的域名），防止把预览图片地址当作 SSRF 探针；`og_title` / `og_description` / `og_image` 在 HTML 预览页中全部经 HTML 实体转义输出，外部图片 URL 只出现在 `<meta>` 标签中而不会以 `<img>` 内嵌（保持 CSP `img-src 'self' data:` 不放宽），响应带 `Cache-Control: no-store` 与 `X-Robots-Tag: noindex, nofollow`。`forward_query` 仅合并访客查询串中目标 URL 尚未定义的参数（目标已有同名参数保持原值，避免覆盖目标自有参数），非法目标/查询串原样忽略不会破坏跳转；PHP `do.php` 额外排除内部路由参数 `uid`。预览页仅在链接配置了 `og_*` 字段且请求 UA 命中机器人/链接预览规则时返回，不记录点击也不消耗访问次数上限。
- **SAML 2.0 / SCIM 2.0 身份供应安全边界（v1.21.0）**：SAML 采用 HTTP-Redirect AuthnRequest（IdP 元数据仅提供 HTTP-POST 时回退为带逐响应 nonce CSP、`form-action` 限定 IdP 源的自动提交表单页，`script-src 'nonce-…'` 仅授权提交脚本）+ HTTP-POST 断言回调，SP 签名密钥对首次使用时自动生成并保存在 `saml_sp_keys`（跨实例/重启稳定），IdP 元数据支持 URL 或内联 XML（2MB 上限、仅 http/https、10 分钟缓存并按内容哈希失效）；回调时校验 HMAC 签名状态 Cookie（`dwz_saml_state`，HttpOnly、仅限 `/admin/api/auth/saml`、10 分钟过期；HTTPS 下 `SameSite=None; Secure` 以便跨站 POST 回调携带，纯 HTTP 本地环境回退 `SameSite=Lax`）中的 RelayState、InResponseTo、过期时间，断言签名/条件/受众由 goxmldsig 按 IdP 元数据证书校验；邮箱匹配本地账号时仅在尚未绑定其他 SAML 身份时建立绑定（已绑定他人拒绝，防止接管），自动建号默认 `viewer`、随机密码哈希不可密码登录，可配邮箱域名白名单；ACS 跨站 POST 注册在管理台同源中间件之外并单独按 IP 限流（30 次/分钟）。SCIM 默认关闭，必须同时配置 `security.scim_enabled=true` 与 ≥16 位 `security.scim_token`（配置接口按敏感键掩码返回，Bearer 比较使用常量时间），状态接口/配置页面不泄露明文 Token；禁用时端点返回 404，Token 缺失/错误返回 401 + `WWW-Authenticate`。SCIM Users 创建的管理员同样使用随机密码并加入默认工作区（`member`）+ 默认角色；SCIM Groups 仅创建无权限的自定义角色（`scim_<slug>`）并通过 `user_roles` 维护成员，系统内置角色禁止删除；跨站调用需携带 Bearer Token，不受 Cookie CSRF 影响。SAML/SCIM 关键配置变更均写入审计日志（值不落审计表）。
- **转化追踪与个人主页安全边界（v1.21.0）**：`conv_track` 点击标识仅为随机 24 位十六进制，不包含用户/短链信息，且仅对非机器人访客生成；`/public/api/v1/conversions` 不接受任意点击 ID 伪造归因，必须匹配 `click_logs.click_id` 且 `is_bot=0`、短链未删除，事件名/数值/币种/元数据均白名单校验并限制请求体 8KB 与 IP 限流 120 次/分钟；转化记录 IP 遵循 `analytics.ip_storage_mode`；脚本 `/conv.js` 仅使用 `sendBeacon`/`fetch` 向同源上报，不读取 Cookie。`/conv.js` 与 `/bio/*` 与转化明细均在 `SECURITY.md` 所述严格 CSP 下运行（无内联脚本/样式，头像仅允许本站上传图片地址，避免外链图片泄露访客 IP）；个人主页链接经 SSRF 校验、更新/删除按工作区隔离；SCIM/长文本配置项在审计与配置历史中不记录密钥值。
- **公开只读 Demo 与工作区待办隔离（v1.37.0）**：`demo_readonly` 账号只持有 `short_urls.read/export`、`stats.read/export`、`domains.read`、`api_keys.read`、`webhooks.read`，且后端 `DemoReadOnly` 中间件对持有该角色的账号拒绝除 `POST /admin/api/auth/logout` 外的所有非 GET/HEAD/OPTIONS 请求（涵盖工作区创建、TOTP 绑定、会话撤销等没有独立权限点的自服务路由）；演示工作区与默认工作区隔离，只含示例短链与合成点击，不授予配置、监控、管理员/角色、会员、违规审核或审计权限。`/admin/api/todo` 与 `/admin/api/notifications` 现在按当前工作区统计域名证书、Webhook 失败、过期/失效短链，并按调用者权限过滤条目，避免工作区成员读到其他工作区的待办计数。外层 Nginx 需对公网 `/metrics` 返回 404；容器内 `deploy/docker/web/nginx.conf` 的 allow/deny 在反代后看到的是代理 IP，不能单独依赖它阻断公网抓取。
- **多段短码与额外路径转发安全边界（v1.28.0）**：自定义短码格式扩展为 1–3 段、每段 3–16 位 `[a-z0-9_-]`（首字符字母或数字，总长 ≤ 50），保留路径名单只校验第一段（`admin/xxx`、`member/xxx` 等一律拒绝），避免多段短码绕过顶层路径遮蔽保护；跳转路径（Go `/r/*code`）只接受匹配该格式的路径段，其余字符（`.`、`%`、空白、`..` 等）在进入解析前即被拒绝，不会把任意路径拼进查询或文件系统访问。`forward_path` 开启后，短码之后的额外路径段只追加到该短链「已通过创建时 SSRF / 协议 / 凭据校验」的目标 URL 的路径部分（保留目标原有查询串与 fragment，不改变 scheme/host），因此不会产生开放重定向到新主机的风险，也不解析 DNS；额外路径受 Nginx 路由与 Go 格式校验双重约束，`forward_path` 关闭时额外路径返回 404。多段短码的密码解锁 Cookie 名称用 `~` 替换 `/`（仍为 HMAC-SHA256 签名 + HttpOnly/SameSite=Lax/Secure 语义），不会因路径分隔符产生非法 Cookie 名。迁移 `add_v128_multiseg_paths.sql` 仅放宽 `uid` 列长度并新增布尔开关；管理台 / 会员端 / 公开 API 的 `forward_path` 更新沿用三态语义与原有权限、CSRF、工作区隔离校验。本次未新增对外配置项。

- **自定义短码规则与保留路径保护（v1.27.0）**：自定义短码统一为 3–16 位 `[a-z0-9_-]`（以字母或数字开头），管理端 / 会员端 / 公开 API、批量与导入预览、历史兼容的 `api.php` / `do.php` 入口使用同一份校验规则（Go `pkg.CustomCodePattern` / `IsReservedShortCode`，Nginx / Apache 短码重写与公开首页脚本同步）。新增顶层保留路径黑名单（`admin`、`member`、`api`、`bio`、`public`、`scim`、`assets`、`site`、`health`、`metrics`、`includes`、`migrations`、`logs`、`backend`、`frontend`、`deploy`、`docs`、`ops`、`media`），防止自定义短码与站点自身路由重名造成路径遮蔽或跳转劫持；创建时命中返回 400 并提示保留路径，导入场景回退自动生成短码。跳转层（`/r/:code` 与 `/do.php`）只做字符集 / 长度格式校验而不套用保留名单，确保旧版本已创建的短链（包含历史上合法但与保留路径同名的短码）仍可通过 `/r/<code>` 或 `do.php?uid=` 解析；Docker Web 的 Nginx 根路径正则排除保留名，把 `/admin`、`/member` 等交还应用自身路由；正则仅允许 `[a-z0-9_-]`，不含 `/`、`.`、`%` 或空白，保持路径组件不可注入。本次未新增配置项或数据库迁移。
- **单栈化后的公网兼容入口安全边界（v1.29.0）**：历史 `.php` 入口现由 Go 实现，沿用同等安全约束——`member.php` 的会话 Cookie 为 HMAC-SHA256 签名载荷（HttpOnly、SameSite=Lax、HTTPS 下 Secure），修改类 action 必须携带会话级 CSRF；会员 JWT 与 `member_sessions` 行（`jti`）绑定，注销/改密/改邮箱/注销账号/管理员强制下线会立即吊销会话；TOTP 密钥使用 `member_secret` 派生的 AES-256-GCM 加密存储，恢复码仅存 SHA-256 哈希且一次性消费（条件更新防并发重放）；匿名建链的 `claim_token` 只随首次创建返回并仅以 SHA-256 落库。`api.php`/`batch.php`/`report.php`/`member.php` 均按 IP / 账号使用 Redis 固定窗口限流，账号锁定与两步验证尝试计数采用 fail-closed；举报查询只返回对外白名单字段（不泄露举报人 IP、联系方式与内部备注），非法/不存在编号统一 404，蜜罐字段命中不入库；`/stats.php` 默认禁用，启用时必须配置非空令牌且常量时间比较；`/rum.php` 不接收 Cookie/明文 IP 且恒 204。跳转 `/do.php` 复用 `/r/:code` 管线（同源 SSRF/违规拦截、密码解锁 HMAC Cookie 与限流）。会话与审计不记录口令、令牌明文或密码哈希。
- **会员个人主页 / UTM 预设 / 数据中心安全边界（v1.26.0）**：会员个人主页（`/member/api/bio-pages`）、会员 UTM 预设（`/member/api/utm-presets`）、概览与统计导出（`/member/api/overview`、`/member/api/stats/export`）全部要求会员会话，沿用会员路由组的同源校验与会员限流。个人主页按 `bio_pages.member_id = 当前会员` 限定列表与读写，跨会员访问、修改、删除统一 404（不泄露资源是否存在）；管理台个人主页与 UTM 预设查询固定附加 `member_id = 0`，与会员数据池双向隔离，跨作用域修改/删除返回 404。个人主页短路径全站唯一（与管理台共享命名空间），链接目标复用 `service.ValidateURL`（SSRF/协议/凭据校验，每页上限 50 条），头像仅接受 `POST /member/api/og-images` 上传产生的本站 `/public/og-images/<token>` 地址；公网 `/bio/{slug}` 仅返回已发布页面并对全部用户输入做 HTML 转义，统计与点击仍只作用于公开路由。会员 UTM 预设按 `member_id` 隔离并限制每人 100 个，名称唯一约束为 `(workspace_id, member_id, name)`。数据中心查询固定以当前会员名下未删除短链 ID 为范围，自定义日期区间校验格式、顺序、不晚于今天与 ≤366 天（非法 400，避免超长区间资源消耗）；统计与导出排除机器人点击，CSV 文本单元格经 `CSVSafeCell` 防护公式注入并带 UTF-8 BOM，接口不返回其他会员的任何数据。新增审计/日志不记录密码、令牌或访客原始 IP；本次未新增对外配置项。

- **会员导入预览与转化数据安全边界（v1.25.0）**：`POST /member/api/links/import/preview` 与会员导入同样要求会员会话、同源校验、会员限流与邮箱已验证；预览只做只读校验（URL/SSRF 校验、违规规则以 `CheckURLViolation` 判定而不调用会写 `violation_reviews` 的路径、自定义短码/有效期策略以空 URL 调用 `ValidateCreatePolicy`、按成员作用域 URL 哈希与全局短码查询），不写入任何短链、违规审核或缓存。会员转化接口 `GET /member/api/conversions` 与 `/member/api/conversions/summary` 由会员会话鉴权（未登录 401），查询固定以 `short_url_id IN (SELECT id FROM short_urls WHERE member_id = ?)` 限定为当前会员名下短链（管理员/其他会员/已删除归属不匹配的短链均不可见，跨会员测试覆盖）；会员明细按列选取，明确不返回访客 `ip` 与 `user_agent`，日期与分页参数沿用管理端校验与上限（`per_page ≤ 100`）。
- **会员中心增长能力安全边界（v1.24.0）**：会员创建/编辑短链的 `forward_query` / `og_*` / `conv_track` 与管理台、公开 API 使用同一套 `validateOGFields` 校验（标题 ≤120 字、描述 ≤255 字、图片地址 ≤2048 字符并走 `service.ValidateURL` SSRF 校验）；唯一豁免是本部署自己上传的 `/public/og-images/<token>` 地址（要求 token 为 48 位十六进制且主机与 `PUBLIC_BASE_URL` 完全一致），避免本地/内网部署的自托管图片被通用主机校验误杀，其他内网地址仍被拒绝。`POST /member/api/og-images` 要求会员会话、同源校验与会员限流，复用 `DecodeOGImageDataURL`（PNG/JPEG/WebP/GIF ≤512 KB、魔数与声明类型一致、拒绝 SVG）；图片按 `member_id` 单独计配额（50 张），不计入管理员工作区配额；公网 `GET /public/og-images/{token}` 只读、带 `X-Content-Type-Options: nosniff` 与长期 immutable 缓存。`GET/PUT /member/api/links/{id}/rules` 先按 `member_id` 校验短链归属（他人/不存在统一 404，不泄露存在性，也不接受 JSON 校验错误回显），再复用 `pkg.ValidateLinkRules`、目标 URL 的 `service.ValidateURL` 校验与 `LinkRuleStore.Replace`（事务替换 + 失效跳转缓存）；规则数量、A/B 权重、SSRF 边界与管理端完全相同，会员写操作不写管理审计日志但受同源与会员限流约束。
- **企业单点登录（OIDC / SSO）安全边界（v1.17.0）**：采用授权码 + PKCE（S256）流程，state、nonce、PKCE verifier 与登录后跳转目标封存在 HMAC-SHA256 签名的 HttpOnly、SameSite=Lax Cookie（仅限回调路径、10 分钟过期），回调时校验 state 与签名；ID Token 必须通过发现文档给出的 JWKS 验签（支持 RS256/384/512、PS256、ES256/384/512，未知 kid 时自动刷新一次 JWKS 以支持密钥轮换），并校验 `iss`、`aud`（必须包含配置的 Client ID）、过期时间（60 秒时钟偏移容差）与 `nonce`；要求 `email` 非空且 `email_verified` 不为 false。邮箱匹配本地管理员时仅在本地账号尚未绑定其他外部身份时建立 `(issuer, subject)` 绑定（已绑定其他身份拒绝，防止账号接管）；自动建号默认授予 `viewer` 角色（可配置），随机密码哈希使新账号无法走密码登录；可配置允许的邮箱域名白名单。`security.oidc_client_secret` 在配置接口中按敏感键掩码返回（`******`）。登录后跳转仅允许 `/admin` 下的站内路径（拒绝绝对 URL、`//`、反斜杠与换行），避免开放重定向。OIDC 登录成功与密码登录一样记录登录设备会话并写入审计日志 `admin_oidc_login`。
- **实时分析 SSE 的鉴权与隔离（v1.17.0）**：`GET /admin/api/stats/stream` 位于管理员鉴权与权限中间件之后（需要有效管理员会话与 `stats.read` 权限，未登录返回 401），并按请求工作区过滤 Redis Pub/Sub 事件——管理员只能看到当前工作区的点击；流事件只含 `uid`、`short_url`、`at`，不含访客 IP、User-Agent 或 Referer。机器人点击不进入 `dwz:clicks` 频道。推送通道建议部署在内网 Redis；如 Redis 暴露公网请启用密码与访问控制。
- **条件重定向规则的目标地址与边界（v1.16.0）**：规则的新增/修改走管理端 `PUT /admin/api/short-urls/:id/rules`（需 `short_urls.update` 权限，按工作区隔离，跨工作区返回 404）；每条规则的全部目标 URL（单一跳转与 A/B 目标）在保存前都经过与创建短链相同的 `service.ValidateURL` 校验（仅允许 http/https、拒绝内嵌凭据、拒绝解析到内网/环回/链路本地/云元数据地址的域名），因此规则不能被用来绕过 SSRF 防护；PHP `do.php` 在跳转前还会对最终命中的目标再做一次不解析 DNS 的 `validate_long_url` 复核。规则数量上限 20 条/链、A/B 目标 10 个、优先级 0–1000；A/B 分流仅按 `crc32(uid|访客IP)` 计算桶位，不存储访客标识。管理端界面与规则接口仅对持有对应权限的管理员开放。
- **访问统计的机器人过滤与 IP 脱敏（v1.13.0）**：`analytics.filter_bots` 默认开启，UA 命中爬虫 / 链接预览 / 监控探针 / 无头浏览器 / 脚本客户端规则的请求仍正常 302 跳转并写入 `click_logs`（`is_bot=1`），但不计入任何统计查询、`short_urls.clicks`、`max_visits` 访问上限与 `link.clicked` Webhook，避免链接预览或监控探针污染数据、耗尽一次性短链额度。`analytics.ip_storage_mode` 默认 `truncate`：点击明细仅保存 IPv4 /24 或 IPv6 /48 前缀（国家解析仍按原始 IP 在内存完成后再脱敏）；可选 `full`（恢复完整保存）、`hash`（以 `member_secret` 为密钥的 HMAC-SHA256 伪匿名，跨部署不可关联）或 `none`（不保存）。两项规则在 Go `/r/:code` 与 PHP `do.php` 两条跳转路径一致执行；历史数据默认 `is_bot=0`。
- **团队工作区隔离边界（v1.12.0）**：短链、域名、API 密钥、Webhook（订阅/投递/队列）、审计日志、统计与搜索中的短链/域名按 `workspace_id` 隔离。管理端每个业务请求由 `WorkspaceContext` 中间件解析 `X-Workspace-Id` 并校验调用者成员关系：非成员、已停用或不存在的工作区统一返回 403（不泄露存在性）；超级管理员可切换任意启用工作区。服务层在读取/修改/删除/导出/统计查询中强制带上工作区条件，跨工作区记录按不存在处理（404/空结果）；公开 API 密钥只能操作所属工作区的数据，会员/PHP 前台入口固定归属默认工作区。默认工作区不可删除；工作区停用后其数据立即不可访问；成员被移除后下一个请求即被拒绝。管理员账号/角色、系统配置、监控、公开会员与违规审核仍为系统级共享模块，不视为租户隔离范围。
- **Webhook 持久化队列与 SSRF 边界（v1.12.0）**：事件先写 `webhook_jobs` 再由 worker 投递；租约 45 秒内不重复投递，进程崩溃后过期租约可被重新认领；每次尝试仍受既有 SSRF 防护客户端约束（拨号层拒绝回环/内网/元数据地址，重定向逐跳校验）。队列接口按工作区隔离，失败任务重试需 `webhooks.update` 与高风险操作二次验证（开启策略时），监控摘要不返回任务请求载荷；终态任务保留 30 天后清理。
- **管理端登录设备会话与令牌绑定（v1.11.0）**：新签发的管理员 access/refresh JWT 携带 `sid` 声明并写入 `admin_sessions`；`Auth` 中间件先校验通用吊销，再按 `sid` 校验设备会话行，撤销后该设备访问令牌立即 401，刷新令牌也无法续期；会话存储不可用时 fail-closed 返回 503（不是放行）。登录设备只展示当前账号名下的活跃记录，查看/强制下线其他管理员的设备需 `users.read` / `users.update` 并受权限等级保护；旧版无 `sid` 的令牌继续有效直至自然过期。退出登录、禁用、改密、改角色、删除账号会同步作废设备记录并写入审计日志。
- **高风险操作二次验证（v1.11.0，`security.admin_step_up`，默认关闭）**：开启前要求当前操作者已绑定动态口令；开启后敏感管理操作（配置修改/回滚/测试发信、用户/角色/API 密钥/Webhook 变更与密钥轮换、删除类操作、会员状态与设备重置等）必须携带有效 `X-Admin-Step-Up` 短期凭据，否则返回 HTTP 428 + `step_up_required`。凭据由 `POST /admin/api/auth/step-up` 动态口令校验后签发，绑定当前管理员、10 分钟有效、不落库不写 Cookie，仅保存在前端内存，退出登录即清除；动态口令校验按管理员限流（5 分钟 10 次），策略开启期间禁止关闭自己的动态口令。该策略是登录 2FA 之外的纵深防护，不能替代 HTTPS 与短口令防爆破。
- **管理员强制两步验证策略**：新增配置项 `security.admin_require_2fa`（默认关闭）。
  开启后未绑定 TOTP 的管理员账号无法仅凭密码登录（返回 403 与明确提示）；开启操作
  （含历史回滚恢复为开启）会校验操作者本人已绑定动态口令，避免把管理员锁在门外；
  策略开启期间禁止解绑动态口令。需先为管理员绑定 TOTP 后再开启。
- **邮件投递 outbox**：异步邮件先写入 `email_deliveries`（pending/sending 行暂存正文
  用于重试）；到达终态（sent/failed）立即清空正文，仅保留脱敏监控所需元数据，终态
  记录 30 天后自动清理。`GET /admin/api/monitor/mail` 需 `monitor.read` 权限，返回的
  收件人已脱敏且不包含邮件正文；测试发信与配置修改权限保持 `configs.update` 限制。
- **短链健康巡检的 SSRF 边界与只读策略（P1-5）**：目标探测复用 SSRF 防护客户端（拨号层拒绝
  回环/内网/元数据地址，重定向逐跳校验并限制跳数），单次超时 5 秒且只读取 32KB 响应即丢弃；
  结果仅用于观测，不自动停用短链，避免单次网络抖动或目标站短暂故障导致误封。巡检由
  `monitor.read` 权限读取，手工触发 `check_link_health` 需 `monitor.update` 并写入审计日志。
- **全局搜索与通知中心的权限过滤（P1-6）**：`GET /admin/api/search` 对短链/会员/域名/违规
  审核四组结果分别校验 `short_urls.read` / `members.read` / `domains.read` / `violations.read`
  权限（超级管理员除外），查询使用参数化 LIKE 并转义 `% _ \` 通配符，最多返回 5 条/组；
  `GET /admin/api/notifications` 同样按条目所需权限过滤，不返回未授权资源计数。
- **公开 API 版本化迁移策略（P1-7）**：`/public/api/v1/*` 为规范契约并返回
  `X-DWZ-API-Version: v1`；旧 `/public/api/*` 兼容期内保持相同鉴权与 scope 校验，响应附加
  `Deprecation: true` 与 `Link: rel="successor-version"` 提示迁移目标路径。SDK 仅使用 v1 前缀。
- **备份加密密钥与校验**：设置 `BACKUP_ENCRYPTION_KEY` 后备份以 AES-256-CBC（PBKDF2
  20 万次）加密为 `.sql.gz.enc` 并生成 `.sha256` 校验文件；恢复/演练遇到缺密钥、
  错密钥或校验和不匹配会直接拒绝。密钥不会写入备份文件或仓库，必须与加密备份分离
  保管并准备轮换/托管方案；`.sha256` 只校验完整性，不提供保密性。
- **邮件推送（SMTP）可在管理后台维护**。`smtp.password` 与其他 SMTP 参数存放在
  `system_configs` 中，`GET /admin/api/configs` 与变更历史只回显 `******`，把掩码
  原样提交回来不会覆盖真实密码；修改需 `configs.update` 权限。保存后立即生效并优先于
  `SMTP_*` 环境变量 / `config.yaml`。测试发信接口要求同样的权限，按管理员限流
  （10 分钟 5 次）并写入审计日志。数据库与 `.env` 仍应限制为仅运维可读。
- **限流窗口统一为固定窗口（首次请求锚定）**。Go Redis 限流器不再在每次请求时刷新
  TTL：窗口从本轮首次请求开始计时，持续重试不会把窗口无限顺延；超额请求退还本次
  额度且不占用后续合法请求预算。`max <= 0` 按不限流处理（v1.29 起旧 PHP 文件限流器
  已移除，会员/公开/举报/密码尝试等所有桶统一由 `pkg.RateLimiter` 提供）。
- **`jwt.member_secret` 现在是必填项**。留空或使用占位值会直接拒绝启动：它用于签发
  会员 JWT 与密码解锁 Cookie，缺失会导致会员中心全部 401、带密码的短链无法解锁。
  源码部署用 `cd backend && go run ./cmd/genkeys` 生成后填入 `config.yaml`。
- **CSP 已移除 `style-src 'unsafe-inline'`**（P3-3）。品牌页（短链错误页 / 密码页 /
  举报结果页）内联的 `<style>` 是 `assets/brand.css` 的原文，仅凭它的 sha256 在白名单里
  放行；其余页面样式全部外置为 `.min.css`。自定义模板若在页面里写内联 `style="…"`
  或 `<style>`，会被浏览器拦掉——改用类名（管理台见 `DESIGN.md` 的 `.u-*` 工具类）。
  改 `assets/brand.css` 后必须运行 `node ops/build_assets.mjs` 同步 Go 内嵌副本，并
  更新 `deploy/docker/web/nginx.conf` 的 hash（Go 契约测试会拦住漂移）。
- **`stats.export` 权限已随统计导出接口一起恢复**（v1.0.0 曾因"有权限位但无接口校验"
  而移除）。`/admin/api/stats/export` 现在按该权限校验，迁移会把权限授给所有已有
  `stats.read` 的角色。

## 如果敏感文档已经进了公开仓库

本文档开头提到的这次泄露，彻底清理**不是**"删掉文件再提交一次"就结束了。
git 的历史、开放中的合并请求快照都还指向旧内容，只删工作区文件等于没删。
下面是实际走过一次的完整处置顺序（本地能做的与只能由平台做的分开列）。

**先确认暴露面，别凭感觉判断。** 只要有一个 ref 还指着旧提交，
匿名用户一条命令就能取到全文：

```bash
git init . && git remote add origin <仓库地址>
git fetch --depth 1 origin refs/pull/<编号>/head
git cat-file -p FETCH_HEAD:path/to/secret.md | wc -l   # 非 0 即仍可读
```

**本地能做的（维护者自己就能完成）：**

1. `git filter-repo` 重写全部 `refs/heads/*` 与 `refs/tags/*`，把文件从每一次提交里拔掉；
2. 强推分支与 tag，并逐条确认重写后各分支的最终 SHA 是预期值——**不要**顺手重新发布 tag，
   已发布的 tag 被重写会让下游的校验失败；
3. 把文件名敏感词补进 `deploy/internal_docs_pattern`（**唯一真源**），
   让 `.gitignore` 与 CI 的「内部文档入库检查」门禁都从它取词——
   防止同类文档再次进入版本管理。**只写 `docs/` 是不够的**：改名或换目录即可绕过，
   这正是当初的泄露形状。真源加词后 `deploy/check_manifest.sh` 会断言
   `.gitignore` 对「每个敏感词 × 每个文档后缀」都有对应 glob，改一处不同步就红。

**只能由平台侧做的（客户端与 CI 凭据都做不到，已实测穷尽）：**

4. 删除承载旧快照的 `refs/pull/*`（每个合并请求有 `head` / `merge` / `status` 三条）；
   `refs/pull/*` 是平台保护的命名空间，普通分支接口一律 `not found`，
   连推送/删除 hook 也直接 `hook declined`；
5. 在仓库后端执行 `git gc --prune=now`。**这一步不能省**——删除 ref 只是让对象不可达，
   不 GC 的话 `git cat-file -e <旧SHA>:<路径>` 依然命中；
6. 判定标准以"匿名 fetch 取不到"为准，而不是"页面上看不见了"。

**两点易踩的坑：**

- 只有**确实含该文件的那几个 PR**需要处理，不要按"PR 全量删除"去发起操作，
  那会连带清掉仍在被引用的历史，收益为零还有反作用；
- 转私有仓库只是临时止血，一旦公开暴露面就原样恢复。

### 转交平台管理员的话术

请求里要写清三件事，否则容易被当成普通的"删分支"工单退回：
受控文件的**文件名模式**、承载它的确切的 **ref 列表（含 `status`）**、
以及**删 ref 后必须执行 GC**。附上上面那段匿名 `cat-file` 的复现输出作为依据。
