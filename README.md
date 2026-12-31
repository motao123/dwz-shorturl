# 🔗 DWZ ShortURL

[English](README.en.md) | 简体中文

[![test-gate](https://github.com/motao123/dwz-shorturl/actions/workflows/test-gate.yml/badge.svg?branch=master)](https://github.com/motao123/dwz-shorturl/actions/workflows/test-gate.yml)
[![release](https://img.shields.io/github/v/release/motao123/dwz-shorturl?display_name=tag&logo=github)](https://github.com/motao123/dwz-shorturl/releases)
![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)
![Vue 3](https://img.shields.io/badge/Vue-3-42B883?logo=vue.js&logoColor=white)
![Docker amd64 / arm64](https://img.shields.io/badge/Docker-linux%2Famd64%20%7C%20arm64-2496ED?logo=docker&logoColor=white)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

**官网**：[产品官网](https://1.xk7.cn/site/) · **只读 Demo**：[后台只读演示](https://1.xk7.cn/admin/login)（账号 `demo` / 密码 `DwzDemo#2026`） · **产品文档**：[产品策略](PRODUCT-STRATEGY.md) · [路线图](ROADMAP.md) · [运维手册](OPERATIONS-RUNBOOK.md) · [发布流程](RELEASE-PROCESS.md)

> **先看再装**：不想先部署？打开[后台只读 Demo](https://1.xk7.cn/admin/login)（账号 `demo` / 密码 `DwzDemo#2026`）浏览仪表盘、短链、数据分析、域名、API 密钥与 Webhook 页面；演示仅使用示例数据，写操作均已禁用。也可打开[公开首页](https://1.xk7.cn/)；界面截图见[界面预览](#界面预览)，三分钟上手路径见[三分钟体验路径](#2-三分钟体验路径)。

**面向国内运营与市场团队的自托管活动短链与转化分析平台。**

把活动、短信与线下物料的长网址变成可管理、可定向、可归因的短链接：Go 单二进制 + Vue 管理台/会员中心 + MySQL/Redis，一条 Docker Compose 命令即可私有化上线。

> 不是只会「把网址变短」的工具：条件跳转、加权 A/B、转化归因、实时统计、个人主页、团队工作区、企业单点登录、Webhook 与开放 API 全部内置，数据完全保存在你自己的服务器上。

**目录**：[为什么选它](#为什么选-dwz-shorturl) · [产品方向与非目标](#产品方向与非目标) · [功能全览](#功能全览) · [界面预览](#界面预览) · [快速上手](#快速上手) · [部署](#部署) · [更新与迁移](#更新与迁移) · [备份与监控](#备份与监控) · [平台迁移](#从其他短链平台迁移) · [架构总览](#架构总览) · [API 与集成](#api-与集成) · [会员与访客](#会员中心与访客功能) · [常见问题](#常见问题) · [参与贡献](#参与贡献) · [相关链接](#相关链接)

## 为什么选 DWZ ShortURL

- **部署省心**：预构建多架构镜像（`linux/amd64` / `linux/arm64`），一条一键脚本或 `docker compose up -d` 即可上线；也提供 Helm Chart 与源码部署。init 容器自动建库、执行迁移、创建管理员并下载 GeoIP，开箱即用。
- **Go 彻底单栈**：v1.29 起移除 PHP 运行时——短链、跳转、首页、历史 `.php` 兼容入口（`do.php` / `api.php` / `member.php` 等）、定时任务、Webhook worker 全部运行在一个 Go 服务里，Web 容器只跑 Nginx。
- **跳转能力拉满**：1–3 段自定义短码、额外路径转发、密码保护、生效时间、有效期、最大访问次数（`1` 即一次性）、查询参数透传、Open Graph 预览；条件规则支持设备/语言/国家/访客 IP/查询参数，以及 **v1.31 新增**的系统/浏览器/星期/时间段/日期范围/来源域名/省份/城市，并可做加权 A/B 分流；还可选开启**跳转中间页与图片像素**（Meta / GA4 / 百度统计 / 自定义图片）。
- **增长闭环**：转化事件（事件名/金额/币种/元数据）、UTM 构建器与预设、个人主页（`/bio/:slug`，v1.32 支持配色与按钮样式、社交图标、vCard 名片下载与无脚本留资表单）、实时访问 SSE、定时邮件报表、CSV 导出与只读统计 API。
- **AI 与协作**：MCP 端点 `POST /mcp` 让 AI 助手按 API Key 权限建链、查统计；链接支持内部备注、变更历史与批量查找替换（先预览后执行、单事务回滚）。
- **团队级治理**：多工作区隔离、角色权限（RBAC）、审计日志、两步验证与恢复码、登录设备管理、高风险操作二次验证、OIDC / SAML 单点登录与 SCIM 2.0 用户/组同步。
- **安全与合规**：SSRF 防护、防伪造 `X-Forwarded-For`、限流桶、Bot 过滤、访客 IP 三档隐私模式（截断/哈希/不存）、违规举报与审核、链接健康巡检（只提示不自动停用）；短信验证码默认关闭，启用后通过 0654 短信通道 3 发送，接口强制 HTTPS、禁止重定向，并受同号冷却、每号每日上限与全站每日预算约束。
- **开发者友好**：234 条 OpenAPI 路径（293 个操作）、中英双语 API 文档、JS/Python/Go SDK、CLI、Webhook 持久化投递队列、Prometheus 指标与 Grafana 面板。
- **中文优先**：完整的简体中文界面与文档，支持 简体中文 / English 切换；支持 YOURLS / Kutt / Shlink / Bitly 文件导入，以及 Shlink / Kutt / Bitly 远端 API 拉取。

**三大场景**：
- **运营活动投放**：按设备 / 地区 / 语言 / 查询参数配置条件分流与加权 A/B，配合 UTM 构建器、转化金额归因与活动短链的生效 / 失效时间，让每次投放可复盘。
- **短信与线下物料**：1–3 段品牌短码、自定义颜色与 Logo 的二维码及批量导出、批量导入导出与有效期管理，短信、海报与包装共用一套链接。
- **团队治理**：多工作区隔离、RBAC 角色权限、OIDC / SAML 单点登录与 SCIM 2.0、操作审计、Webhook 投递队列、账号两步验证与高风险操作二次验证。

**适合谁**：做活动投放与短信/广告短链的运营与市场团队、需要线下二维码物料的门店与创作者、要在内网集中治理链接的企业、想自托管短链服务的开发者。

## 产品方向与非目标

DWZ ShortURL 聚焦**国内运营与市场团队的自托管活动短链与转化分析**：围绕「活动短链 → 条件分流 / A/B → 二维码与短信 / 线下物料 → 转化记录 → UTM 与复盘」做深，而不是继续堆叠模块。团队治理（工作区、RBAC、审计、OIDC / SAML / SCIM、Webhook、2FA）作为升级包按需启用；Bio 2.0 留资与 MCP / 开放 API 作为扩展能力。

**当前非目标**：未来 90 天冻结新模块；不做插件系统、多数据库支持；在决策前不扩大广告平台转化回传，也不在宣传中宣称已接入广告平台回传。完整判断、指标与设计伙伴计划见 [PRODUCT-STRATEGY.md](PRODUCT-STRATEGY.md)，版本节奏见 [ROADMAP.md](ROADMAP.md)，运维与短信上线清单见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md)。

## 功能全览

| 模块 | 主要能力 |
| --- | --- |
| 短链与跳转 | 1–3 段自定义短码（如 `promo/2026`）、额外路径转发 `forward_path`、多域名、密码保护、生效时间、有效期、最大访问次数、查询参数透传、OG/Twitter 预览、二维码自定义（尺寸/颜色/容错级别/Logo，v1.31 支持 SVG 矢量 / PDF 打印 / 卡片与海报模板 / 方角·圆角·圆点样式）与批量 ZIP 导出；`/r/:code`、`/<短码>` 与历史 `.php` 入口共用同一跳转管线；可选跳转中间页（倒计时 + 立即继续，无脚本）与图片像素信标；v1.32 新增内部备注（可搜索）、变更历史与批量查找替换（dry-run 预览 + 单事务执行）；v1.40 新增**链接多标签**（工作区标签池、多对多、每条最多 20 个、创建/编辑/批量打标/按标签筛选、标签改名与删除、CSV 带标签列）；v1.41 新增**失效短链兜底重定向**（按域名配置「无效/不存在短码」「已过期」「访问次数耗尽」三个可选兜底地址，异常时 302 跳转且不计点击；停用、未生效、密码与非法目标等门禁场景保持原错误页，留空仍为 404/410）。 |
| 条件跳转与 A/B | 设备（手机/平板/桌面）、语言、国家/地区、访客 IP 或 CIDR 网段、查询参数（等于/不等于/包含/存在/不存在）；v1.31 新增操作系统（iOS/Android/HarmonyOS 等）、浏览器与内置浏览器（微信/微博/QQ/支付宝/抖音/百度…）、星期 / 时间段（可跨午夜）/ 日期范围、来源域名、GeoIP 省份 / 城市；多条规则按优先级匹配；命中后可跳转到固定地址或按权重做 A/B 分流（确定性、同一访客稳定命中）；保存前 SSRF 校验，改动即时失效跳转缓存。 |
| 转化与增长 | 转化事件 API（事件名、金额、币种、元数据、URL、来源）、会员与管理员转化归因视图、UTM 构建器与个人/管理员预设、自定义 OG 预览图（支持本地上传）、社交分享预览、查询透传。 |
| 数据分析 | 点击明细（时间、来源、设备、浏览器、操作系统、国家/地区）、Bot 过滤、访客 IP 隐私模式、GeoIP 开箱即用（国家 + 省份 / 城市）、AI 来源识别（ChatGPT / Perplexity / Claude / 豆包 / Kimi / DeepSeek 等）、近 7/30/90 天与自定义日期区间环比、实时访问（SSE）、保存筛选与自定义报表、CSV 导出、定时邮件报表、只读开放分析 API、**公开只读统计分享页**（链接级开关，`/share/:token` 与 JSON 接口）、**UTM 投放分析**（v1.39：点击时快照最终目标 UTM，按来源/媒介/活动聚合点击与按币种转化金额，未标记与旧点击单列）。 |
| 个人主页 | `/bio/:slug` 公网主页（SSR、无脚本）：头像、简介、链接卡片与点击统计、`light` / `dark` / `auto` 主题；v1.32 新增 8 套配色色板与 3 种按钮样式、职位/公司/所在地/邮箱/电话名片、14 个平台社交图标（内联 SVG）、`/bio/:slug/vcard` 联系人下载、留资表单（蜜罐 + 限流，管理台/会员中心查看与 CSV 导出）；管理台与会员中心均可创建管理。 |
| 会员中心 | 游客短链、我的短链（复制、编辑、二维码、点击统计、批量改分组/续期/删除、v1.40 多标签创建/编辑/批量打标/按标签筛选、CSV 导入导出）、导入预览三步向导、数据中心、个人主页、两步验证与恢复码、登录设备、修改密码/邮箱、注销账号；v1.33 支持手机号 + 短信验证码注册（0654 短信通道 3 可配置）、注册开关与「仅邮箱 / 邮箱或手机号 / 强制手机号」三种注册方式；v1.34 支持通过注册邮箱或已绑定手机号找回密码。 |
| 团队与企业 | 多工作区（短链、域名、API 密钥、Webhook、审计与统计按工作区隔离）、RBAC 角色权限、管理员与会员双体系、审计日志、全局搜索（`Ctrl+K`）、通知中心、OIDC / SAML 单点登录、SCIM 2.0、管理员两步验证与高风险操作 step-up。 |
| 安全与治理 | 违规词库拦截、举报页（16 位查询编号）、违规审核、URL 分类、目标健康巡检（每 2 小时检查，失效仅提示不自动停用）、短链停用、敏感配置脱敏、速率限制、CSRF 与签名会话、账号锁定；短信接口强制 HTTPS、禁止重定向，手机号唯一，注册/找回共享同号冷却、每号日限与全站每日预算（`sms.global_daily_limit`，默认 500，0 = 不限）。 |
| 开放与集成 | OpenAPI 234 条路径 / 293 个操作（`/public/api/v1/*`）、API Key 权限与工作区隔离、**MCP 端点 `/mcp`**（JSON-RPC 2.0，8 个工具：建链 / 查询 / 更新 / 统计 / 域名 / 个人主页）与 `llms.txt`、Webhook 持久化队列、JS/Python/Go SDK、CLI、在线 Try it、ShareX 预设、Chrome/Edge 浏览器扩展、Prometheus `/metrics`、Grafana 面板与告警规则。 |
| 部署与运维 | Docker Compose 一键/手动部署、Helm Chart、源码部署；Go `initdb` 自动建库/迁移/GeoIP/管理员；AES-256 加密备份与校验、每日自动备份、恢复脚本与恢复演练、迁移只向前（支持 `-status` / `-dry-run` / `-baseline`）。 |

## 界面预览

只读 Demo：[后台只读演示](https://1.xk7.cn/admin/login)（账号 `demo` / 密码 `DwzDemo#2026`）；公开站点：[1.xk7.cn](https://1.xk7.cn/)。以下截图位于 `media/screenshots/`。

| 仪表盘 | 短链管理 |
| --- | --- |
| ![仪表盘](media/screenshots/dashboard.png) | ![短链管理](media/screenshots/short-urls.png) |
| **工作区成员** | **系统配置（业务域分组 / Bot 过滤）** |
| ![工作区成员](media/screenshots/workspace-members.png) | ![系统配置](media/screenshots/config-analytics.png) |
| **数据分析** | **Webhook 投递队列** |
| ![数据分析](media/screenshots/stats.png) | ![Webhook 投递队列](media/screenshots/webhook-jobs.png) |

## 在线只读 Demo

不想先部署？可直接登录 [只读管理台 Demo](https://1.xk7.cn/admin/login)：

- 账号：`demo`
- 密码：`DwzDemo#2026`

演示使用独立「只读演示工作区」的内置示例数据（4 条示例短链与近 7 天合成点击），可浏览仪表盘、短链管理、数据分析、个人主页、域名、API 密钥、Webhook 与工作区页面。`demo_readonly` 角色仅授予读取 / 导出权限，后端中间件会拒绝除退出登录外的一切写请求；演示账号看不到默认工作区中的真实短链、统计与系统配置。只读边界、重置方式见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) 第 8 节。请勿在演示环境中提交真实业务数据或敏感信息。

## 快速上手

### 1. 60 秒启动（预构建镜像）

服务器只需 Docker Engine 与 Docker Compose v2，无需安装 Go / Node.js / PHP，也无需克隆源码：

```bash
# 在任意空目录执行；脚本会下载 compose 与 .env 模板、生成随机密码并启动服务
bash <(curl -fsSL https://raw.githubusercontent.com/motao123/dwz-shorturl/master/deploy/docker-oneclick.sh) \
  --url=https://s.example.com --tag=v1.41.0
```

脚本结束会打印管理员账号密码与访问地址。启动后可访问：

- `/` 公开首页（游客可直接建链、看二维码）
- `/admin/` 管理后台（账号为 `.env` 中的 `ADMIN_USERNAME` / `ADMIN_PASSWORD`）
- `/member/` 会员中心
- `/health` 健康检查，`/api.html` / `/api.en.html` 中英文 API 文档

> 已克隆仓库可直接运行 `bash deploy/docker-oneclick.sh --url=https://你的域名 --tag=v1.41.0`。默认镜像标签为 `latest`，生产环境请始终用 `--tag=vX.Y.Z` 固定版本。

### 2. 三分钟体验路径

1. 打开 `/admin/` 登录，在「短链管理 → 新建」粘贴长网址，按需填写自定义短码（1–3 段，如 `promo/2026`）、选择域名、设置密码/有效期/最大访问次数。
2. 需要按设备/地区/语言/IP/查询参数分流或做 A/B 测试时，点击列表中的「条件跳转规则」图标配置规则并保存，改动即时生效。
3. 在列表中生成二维码（可调尺寸、颜色、容错级别并上传 Logo，支持批量导出 ZIP），在「数据分析 → 点击分析」查看实时访问、来源、设备与国家分布；「转化分析」查看转化事件与短链归因。
4. 访问 `/member/`：普通用户注册后可管理自己的短链、导入导出、查看数据中心并创建 `/bio/:slug` 个人主页；首页游客建链后登录可一键保存到账号。

### 3. 邮件与自有域名（可选）

- **邮件推送**：登录管理后台进入「系统配置 → 邮件推送」填写 SMTP 并点击「发送测试邮件」，保存即生效无需重启；也可用 `.env` 的 `SMTP_*` 环境变量（后台配置优先）。邮件用于邮箱验证、找回密码、短链到期提醒与举报结果通知，异步发送走持久化 outbox（重启不丢、失败退避重试）。
- **自定义域名**：在「域名管理」添加域名，系统会异步检查 DNS 与 SSL 证书状态；把域名的 DNS 或反向代理指向本服务（参考 `nginx.example.conf` 或 `.htaccess`），即可在创建短链时选择该域名。

## 部署

### 环境准备

- 🐳 **Docker Compose（推荐）**：Docker Engine + Docker Compose v2；预构建镜像支持 `linux/amd64` 与 `linux/arm64`，无需本机安装 Go / Node.js / MySQL / Redis。
- ☸️ **Kubernetes**：使用仓库内 Helm Chart（`deploy/helm/dwz-shorturl`），对接外部 MySQL 8 与 Redis。
- 🧩 **源码 / 裸机**：Go 1.26+（Docker 与 CI 使用 `1.26.12`）、Node.js `>=20 <25` 与 npm `>=10`、MySQL 8.0、Redis 7、Nginx（或 Apache + `mod_proxy` / `mod_rewrite`）、`bash` / `mysql` / `mysqldump`。仅运行自动化测试需要 Python 3 + Playwright。

### Docker Compose（推荐）

镜像发布在 GitHub Container Registry：`ghcr.io/motao123/dwz-shorturl-init` / `-backend` / `-web`。

```bash
cp .env.example .env    # 填写 MYSQL_ROOT_PASSWORD / DB_PASSWORD / ADMIN_PASSWORD / REDIS_PASSWORD，建议设置 PUBLIC_BASE_URL 与固定 APP_SECRET_KEY
docker compose -f docker-compose.deploy.yml up -d
docker compose -f docker-compose.deploy.yml logs init
```

- 固定版本：`DWZ_IMAGE_TAG=vX.Y.Z`（或一键脚本 `--tag=vX.Y.Z`）；`DWZ_IMAGE_PREFIX` 可覆盖镜像仓库前缀。
- 分库部署：使用 `deploy/docker-compose.yml`（`cp deploy/.env.example deploy/.env` 后 `docker compose -f deploy/docker-compose.yml up -d`）；该模板不包含自动初始化容器，需要自备管理库与公共库并执行迁移。
- 忘记管理员密码：在 `.env` 设 `RESET_ADMIN_PASSWORD=1`，执行 `docker compose -f docker-compose.deploy.yml up -d --force-recreate init`，完成后改回 `0`。
- GeoIP：init 容器首次启动会下载 `ip2region.db` 到 `geoip_data` 卷；内网/离线环境可用 `GEOIP_DB_URL` 指定内网镜像或提前放置数据库文件，下载失败不阻断启动（国家统计为空）。

### Kubernetes（Helm Chart）

`deploy/helm/dwz-shorturl` 提供应用层一键部署（backend / frontend / 一次性 init Job，可选 Ingress），对接集群内或托管 MySQL 8 与 Redis：

```bash
helm upgrade --install dwz deploy/helm/dwz-shorturl \
  --namespace dwz --create-namespace \
  --set database.host=mysql.dwz.svc.cluster.local --set database.password='<db-password>' \
  --set redis.host=redis.dwz.svc.cluster.local \
  --set admin.password='<AdminPassword123>' --set appSecretKey="$(openssl rand -hex 32)" \
  --set publicBaseUrl='https://s.example.com' \
  --set ingress.enabled=true --set ingress.host='s.example.com'
```

Chart 会创建 Secret、`config` / `geoip` 两个 PVC、init Job（Helm hook：迁移 + 创建管理员 + 下载 GeoIP）、backend/frontend Deployment 与 Service 以及可选 Ingress；全部 values 与注意事项（多节点集群需 `ReadWriteMany` 存储等）见 [deploy/helm/dwz-shorturl/README.md](deploy/helm/dwz-shorturl/README.md)。首次初始化后的管理员初始密码在 Secret 中，按 `NOTES` 提示读取。

### 源码安装

1. 准备 MySQL 8、Redis 7，并创建 `utf8mb4` 数据库。
2. 配置后端与密钥：`cd backend && cp configs/config.example.yaml configs/config.yaml && go run ./cmd/genkeys`；填写 `config.yaml` 的 `database`、`public_db`（单库时库名与连接同 `database`）、`redis`、`public.base_url`，并把 `genkeys` 输出填入 `jwt.secret` 与 `jwt.member_secret`（不能留占位值，否则服务拒绝启动）。
3. 可选：修改过 `assets/` 或 `index.html` 后，在仓库根执行 `node ops/build_assets.mjs` 重建压缩资源并同步 Go 内嵌首页模板与品牌页 CSS。
4. 迁移并创建管理员（在 `backend/` 执行）：

   ```bash
   go run ./cmd/migrate -all -same-db    # 分库去掉 -same-db
   go run ./cmd/createadmin -username=admin -password='请换成强密码'
   ```

5. 构建前端：`cd ../frontend && npm ci && npm run build`；把 `frontend/dist/` 按站点路径部署到 `/admin/` 与 `/member/`，其余静态文件按 `deploy/manifest.txt` 放到站点根目录，并按 `nginx.example.conf`（或 `.htaccess`）把首页、历史 `.php` 入口、短链与后端 API 反代到 Go 后端。仅调试管理台可 `npm run dev`（默认 `5173`，已代理 `/admin/api` 到 `8080`）。
6. 启动后端：`cd ../backend && go run ./cmd/server`（默认监听 `:8080`，读取 `configs/config.yaml`）。

## 更新与迁移

> ⚠️ 固定顺序：**先备份 → 再迁移 → 最后启动新版本**；只从发布标签升级，迁移只向前，不支持降级。

先备份数据库（Docker 单库示例；源码部署可用 `deploy/backup.sh` 或自己的方案）：

```bash
docker compose -f docker-compose.deploy.yml exec -T mysql sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysqldump --single-transaction --quick --databases "$MYSQL_DATABASE"' > dwz-backup-$(date +%Y%m%d-%H%M%S).sql
```

**Docker Compose 更新（预构建镜像）：**

```bash
# 在部署目录执行（docker-compose.deploy.yml 所在目录）
DWZ_IMAGE_TAG=vX.Y.Z docker compose -f docker-compose.deploy.yml up -d --force-recreate init backend frontend
docker compose -f docker-compose.deploy.yml logs init
```

脚本部署可简写为 `bash docker-oneclick.sh --tag=vX.Y.Z`。`pull_policy: always` 会自动拉取对应版本镜像，`init` 会重跑迁移并生成配置，已应用的迁移不会重复执行；确认日志无报错、后台可登录即可。**升级前请确认 `.env` 已固定 `APP_SECRET_KEY`**：自密钥沿用修复版本起，即使漏填，`init` 也会沿用现有 `config.yaml` 的 JWT 密钥而不再轮换；但显式固定最稳妥——该密钥变化会使旧登录会话、密码保护短链、成员 TOTP、通知渠道密文与告警网关令牌失效。若仍使用源码构建的 `docker-compose.yml`，改为 `git fetch --tags && git checkout vX.Y.Z` 后执行 `docker compose up -d --build --force-recreate`。

**源码 / 裸机更新：**

```bash
git fetch --tags && git checkout vX.Y.Z
cd backend
go run ./cmd/migrate -status
go run ./cmd/migrate -all -same-db    # 分库去掉 -same-db
```

迁移完成后再重启或发布程序：已配置 systemd 的服务器可运行 `DWZ_SERVER=... DWZ_USER=root DWZ_SSH_KEY=~/.ssh/id_rsa ./deploy.sh`（只发布静态前台/二进制并重启，不操作数据库）；手工方式是重新编译并重启后端、`cd frontend && npm ci && npm run build` 更新静态文件，改动样式或首页模板后执行 `node ops/build_assets.mjs`。

**老库一键迁移（可选）：** `ops/one_click_migrate.sh` 自动备份受影响表、执行迁移并重建静态资源，支持 `--dry-run`、`--skip-backup`、`--skip-assets`、`--baseline`：

```bash
DWZ_DB_USER=root DWZ_DB_PASS='密码' ./ops/one_click_migrate.sh \
  --public-db=<公共库> --admin-db=<管理库> --dry-run
```

确认后去掉 `--dry-run` 执行；库名留空时会自动读取 `backend/configs/config.yaml`。

**迁移命令**（在 `backend/` 目录执行）：

| 用途 | 命令 |
| --- | --- |
| 查看全部迁移及状态 | `go run ./cmd/migrate -status` |
| 预览待执行迁移 | `go run ./cmd/migrate -dry-run` |
| 全部迁移（分库 / 单库） | `go run ./cmd/migrate -all` / `go run ./cmd/migrate -all -same-db` |
| 只处理一个库 | `go run ./cmd/migrate -only public` 或 `-only admin` |
| 手工升级旧库补录版本（不执行 DDL） | `go run ./cmd/migrate -baseline` |

- 当 `public_db.dbname` 与 `database.dbname` 相同时自动按单库处理；`-baseline` 仅用于缺少 `schema_migrations` 记录的旧库，空库使用会跳过迁移；从其他目录运行二进制可用 `-config`、`-migrations` 指定路径。

## 备份与监控

- **自动备份**：`docker-compose.deploy.yml` 内置 `backup` 服务（`dwz-backup`），启动后立即备份一次，之后每 24 小时 `mysqldump` 到 `backup_data` 卷，按 `BACKUP_KEEP_DAYS`（默认 7 天）清理；管理台「系统监控」展示最近备份时间、大小、数量、超期告警与邮件投递卡片。
- **加密与异地备份**：在 `.env` 设置 `BACKUP_ENCRYPTION_KEY`（建议 `openssl rand -hex 32`）后，备份使用 AES-256 加密并生成 `.sha256` 校验文件，写入前解密回读校验；加密备份可安全同步到对象存储或另一台机器。**密钥必须与备份分开保管**，丢失密钥将无法恢复。
- **手动备份与恢复**：`bash deploy/backup.sh` 手动备份；源码/宝塔环境执行 `bash deploy/restore.sh --file /path/xxx.sql.gz`（加密备份需先 `export BACKUP_ENCRYPTION_KEY=...`，默认先自动备份当前库并二次确认）。Docker 环境把备份文件从 `backup:/backups/` 拷出后导入即可：
  ```bash
  docker compose -f docker-compose.deploy.yml cp backup:/backups/dwz-YYYYMMDD-HHMMSS.sql.gz .
  gunzip -c dwz-YYYYMMDD-HHMMSS.sql.gz | docker compose -f docker-compose.deploy.yml exec -T mysql sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot "$DB_NAME"'
  ```
- **恢复演练**：`bash deploy/restore.sh --check` 会将备份导入临时库并核对表数量与关键行数，结果写入 `restore_drill.json`（需具备 CREATE/DROP 权限的账号）。
- **监控告警**：`/metrics` 暴露点击队列、Webhook 队列、邮件 outbox、备份与恢复演练新鲜度等指标；`deploy/prometheus/alert-rules.yml` 提供告警规则，`deploy/grafana/dwz-shorturl-dashboard.json` 提供可直接导入的 Grafana 面板（见 [deploy/grafana/README.md](deploy/grafana/README.md)）。
- **通知设置（v1.38）**：在管理后台「通知设置」可视化维护监控告警通知渠道——企业微信群机器人、钉钉群机器人、飞书群机器人、Telegram Bot、WxPusher 或自定义 Webhook；支持启用开关、编辑、删除、行内测试与「保存并测试」，凭据 AES-256-GCM 加密保存且界面仅显示 `******`。本地告警网关（`deploy/monitoring/alert_gateway.py`）使用独立派生令牌从后台拉取已启用渠道并缓存，后台不可用或重启期间仍可用缓存发送 `DwzBackendDown` 等告警；真实外部渠道需填写自己的 Webhook/Token 后实测，邮件验证码/找回密码仍由「系统配置」的 SMTP 管理。

备份与恢复演练、监控告警接收人、短信上线清单与匿名建链治理的完整步骤见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md)。

## 从其他短链平台迁移

1. **导出**：YOURLS 可导出 `yourls_url` 表的 SQL（`mysqldump` / phpMyAdmin）或 CSV；Kutt / Shlink 导出 JSON 或 CSV；Bitly 导出 CSV；其他工具整理为通用 `url,title,custom,expire_days` CSV / JSON。
2. **预览**：进入「短链管理 → 导入」，选择来源（YOURLS / Kutt / Shlink / Bitly 或通用格式），粘贴内容或选择本地文件（≤ 3 MB、单次最多 500 条），点击「预览校验」。预览不写库，逐行返回可导入 / 复用已有（`duplicate`）/ 失败（`error`）及原因；确认导入后可下载失败明细 CSV。
3. **短码映射**：来源中的 keyword / slug / Back half 会作为自定义短码导入，需符合 DWZ 规则（1–3 段、每段 3–16 位小写字母/数字/连字符/下划线，首段不能是系统保留路径）；不合规只会回退为自动短码，不会让整行失败。若想让旧短链原样可用，把原域名 DNS / 反代指向 DWZ 即可（`/<code>` 直接由 DWZ 处理）。
4. **远端拉取**：Shlink / Kutt / Bitly 在导入弹窗选择「远端 API 拉取」，填写服务地址与凭据直接拉取（仅允许公网地址，单次最多 500 条）；YOURLS 用 SQL / CSV 文件导入。
5. **核验**：导入后在「短链管理」使用「链接健康巡检」抽查目标可达性；需要透传、转化追踪或自定义预览可逐条编辑或批量调整。

> 提示：自 v1.28 起自定义短码支持 1–3 段（如 `promo/2026`）；`admin`、`member`、`api`、`bio`、`assets` 等为保留首段。旧版本已创建的短链不受影响。

## 架构总览

![架构总览](media/architecture.svg)

- **Go 后端（Gin 单二进制）**：管理 API、会员 API、公开 API v1、跳转网关 `/r/<code>`、点击队列、Webhook worker、定时任务、`/metrics` 与 `/health`。
- **Web 容器（纯 Nginx）**：托管预构建的 Vue 管理台/会员中心、API 文档与静态页面，并把首页 `/`、历史 `.php` 入口、`/sitemap.xml`、`/r/<code>`、`/<短码>`、`/admin/api`、`/member/api`、`/public/api`、`/scim`、`/bio`、`/conv.js`、`/health`、`/metrics` 反代到后端。
- **MySQL 8（单库）+ Redis**：短链、点击明细分区分表、工作区、Webhook 队列、API 密钥、审计日志、系统配置与会员等；Redis 承担短链缓存、限流与令牌吊销；共享卷存放 `config.yaml`、GeoIP 与加密备份。

**管理后台要点**：侧栏按职能分为 5 组 15 项——工作台、链接运营、团队与合规、系统、开发者；管理员与角色、点击分析/转化分析以二级页签合并，API 文档在 API 密钥页与命令面板进入。顶栏「＋ 新建」按权限直达新建短链、个人主页与 Webhook；列表页把批量动作收进选择条、低频动作收进行内「更多」，短链页的高级筛选按需展开，系统配置按 5 个业务域分组、运维操作归入系统监控，监控告警渠道在「通知设置」可视化配置。支持 `Ctrl+K` 全局搜索（按当前管理员权限过滤短链、会员、域名、举报编号并直达）、通知中心（违规审核、证书到期、投递失败、待验证会员、过期/失效短链）、账号安全（登录设备管理、自助 TOTP、高风险操作 step-up）、多工作区切换、Webhook 投递队列与手动重试、通知设置与测试发送、UTM 投放分析与转化归因复盘、统计可信与隐私设置、条件规则编辑、实时访问（SSE）、在线 Try it、保存筛选与自定义报表、全视图英文切换等。

**条件规则明细**（管理端接口 `GET/PUT /admin/api/short-urls/:id/rules`）：条件支持设备、语言（`Accept-Language` 前缀）、国家/地区（ISO 两字母码，Docker 部署自动下载 ip2region）、访客 IP/CIDR、查询参数（等于/不等于/包含/存在/不存在），v1.31 增加操作系统、浏览器 / 内置浏览器、星期、时间段（可跨午夜）、日期范围、来源域名（后缀匹配）、省份 / 城市（自动忽略「省 / 市」后缀）；多条件为 AND、多规则按优先级匹配；动作支持固定跳转与加权 A/B（`crc32(uid|访客IP)` 确定性粘滞，同一访客稳定命中同一目标）。`/r/:code`、`/<短码>` 与历史 `do.php` 共用同一份求值实现，避免入口行为分叉。

**营销闭环补充（v1.31）**：链接可选择开启**跳转中间页**（`interstitial_enabled` / 标题 / 提示语 / 1–30 秒倒计时），真人访客先看到无脚本的品牌倒计时页再跳转，机器人仍直接 302；中间页可配置最多 10 个图片像素信标（Meta Pixel / Google Analytics / 百度统计 / 自定义图片地址）。短链可一键开启**公开只读统计分享**（`POST/DELETE /admin/api/short-urls/:id/public-stats`），分享链接 `/share/:token` 与 `GET /public/api/v1/stats/share/:token` 仅展示脱敏统计，关闭即失效。

**企业登录与目录同步**：OIDC（授权码 + PKCE，发现文档/JWKS 验签、密钥轮换自动刷新、issuer/audience/nonce 校验、state Cookie 签名；回调 `${PUBLIC_BASE_URL}/admin/api/auth/oidc/callback`）、SAML（HTTP-Redirect / HTTP-POST 绑定）、SCIM 2.0（`/scim/v2/Users`、`/scim/v2/Groups`），账号映射幂等并支持邮箱域名白名单与默认角色。

## API 与集成

- **API 文档**：中文 [api.html](api.html)、英文 [api.en.html](api.en.html)，机读契约 [openapi.json](openapi.json)；在线调试（Try it）在 API 文档页底部。
- **公开 API**：规范前缀 `/public/api/v1/*`（请求头 `X-DWZ-API-Version: v1`），旧 `/public/api/*` 兼容并带弃用响应头。只读分析接口位于 `/public/api/v1/analytics/{overview,trend,top,countries,referrer-types,links/:id}`（需 `analytics.read` 权限，按密钥所属工作区隔离）。
- **SDK 与 CLI**：零依赖 JS SDK（`sdk/dwz-shorturl.mjs` + `sdk/dwz-shorturl.d.ts`）、Python SDK（`sdk/python/dwz_shorturl.py`）、Go SDK（独立模块 `sdk/go`）、命令行工具 `cli/dwz.py`：

  ```bash
  export DWZ_BASE_URL=https://s.example.com
  export DWZ_API_KEY=...
  python3 cli/dwz.py create https://example.com/promo --custom promo/2026
  python3 cli/dwz.py analytics overview
  ```

- **Webhook**：支持订阅 `link.created`、`link.clicked`、`link.updated`、`link.deleted`、`link.expired`、`link.health_broken`、`workspace.member_changed`；事件先落库再由后台 worker 投递（默认 4 并发、最多 4 次尝试、30 秒/2 分钟/10 分钟退避），管理台「Webhook 投递队列」可查看状态并手动重试。
- **浏览器与桌面集成**：ShareX 预设 [integrations/sharex/dwz-shorturl.sxcu](integrations/sharex/dwz-shorturl.sxcu)、Chrome/Edge 浏览器扩展 [integrations/browser-extension](integrations/browser-extension)。
- **MCP（AI 助手）**：`POST /mcp` 提供 JSON-RPC 2.0 over HTTP 的 MCP 端点（无状态），复用 API Key 鉴权（`X-API-Key` 或 `Authorization: Bearer`）与按 Key 限流，工具按 scope 校验并限定在 Key 所属工作区；支持的客户端把 `https://<你的域名>/mcp` 与 API Key 填入 MCP 配置即可。AI 可读摘要见 [`llms.txt`](llms.txt)。

  ```bash
  curl -s https://s.example.com/mcp -H "X-API-Key: $DWZ_API_KEY" -H 'Content-Type: application/json' \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_short_link","arguments":{"long_url":"https://example.com/promo"}}}'
  ```

## 会员中心与访客功能

- **注册与登录**：用户名 2–32 位，密码 8–64 位且同时包含字母和数字；注册后验证邮件 24 小时内有效，验证邮箱后解锁批量生成（手机号验证同样视为已验证）。忘记密码可在登录页通过注册邮箱或已绑定手机号找回；手机号找回需站点已启用短信服务（v1.34）。
- **短信注册（v1.33）**：后台「系统配置 → 短信服务」配置 0654 短信通道 3 的账号 / 密码 / 签名后，可在「注册方式」选择仅邮箱、邮箱或手机号均可、强制手机号注册；关闭「开放前台注册」后登录页隐藏注册入口并拒绝注册。手机号注册需 6 位短信验证码（默认 5 分钟有效、60 秒重发间隔、每号每日 10 条上限，错误 5 次作废），验证通过即视为已验证，可直接使用批量生成，并支持用手机号 + 密码登录。短信服务默认关闭；启用短信服务或选择强制手机号模式前，需先完整配置接口地址（HTTPS）、账号、密码、签名与含 `{code}` 的模板；「邮箱或手机号」模式下短信未配置时，手机号注册与找回不可用，邮箱路径不受影响。
- **手机号找回密码与短信加固（v1.34）**：登录页「忘记密码」支持邮箱找回与手机号找回（短信验证码 + 新密码）；手机号找回在验证 6 位验证码后设置新密码，成功后旧密码失效并吊销该账号已有会话，需用新密码重新登录。注册与找回共享同号冷却、每号每日上限与全站每日预算 `sms.global_daily_limit`（默认 500，`0` 为不限），验证码分开存储且单次使用；`sms.api_url` 强制 HTTPS（仅 localhost / 回环地址允许 HTTP 用于本地测试），不再提供 HTTP 回退并禁止重定向；`members.phone` 唯一约束由迁移 `add_v134_sms_hardening.sql` 落地。
- **会员中心**：概览（快捷建链、到期提醒、未验证邮箱重发）、我的短链（搜索、编辑、二维码、点击统计、批量改分组/续期/删除、CSV 导入导出）、数据中心（近 7/30/90 天或自定义区间、环比、浏览器分布、CSV 导出）、个人主页、账户设置。
- **会员建链选项**：最大访问次数（`1` 即一次性）、生效时间、标题、分组、可用域名、查询参数透传、转化追踪、OG 预览（含上传预览图）、条件跳转规则、UTM 参数与个人预设；导入支持先预览再确认与失败明细下载。
- **两步验证与登录设备**：账户设置中扫码开启 TOTP，开启时一次性展示恢复码（每个只能使用一次）；登录、改密、改邮箱、注销需动态码或恢复码；可查看并退出单台或全部其他设备。
- **游客短链**：未登录时首页生成的短链只保存在当前浏览器「最近生成」；同一浏览器登录后可在会员中心「概览」一键「保存到我的短链」，换设备或清浏览器数据无法找回。
- **举报违规短链**：页面底部「违法信息举报」填写短链或短码、违规类型、说明与联系方式，提交后获得 16 位查询编号，可在举报页查询处理状态；不公开举报人隐私。

## 常见问题

- **短链打不开？** 可能尚未到生效时间（403）、已过期/被停用/已删除/访问次数用完（410）、需要访问密码，或短码有误、已因违规被停止跳转。
- **访问密码与有效期**：设了密码的短链需单独告知访客密码；过期或达到最大访问次数后失效，修改有效期不会重置已用次数。
- **批量功能不可用？** 需要登录并完成邮箱或手机号验证；收不到邮件先在会员中心重发或让管理员在后台验证/配置 SMTP。
- **邮件收不到 / 忘记密码？** 先检查垃圾邮件箱；登录页「忘记密码」可用注册邮箱或已绑定手机号找回。站点未配置 SMTP 时邮箱找回不可用，未启用短信服务时手机号找回不可用；此时需联系管理员处理。
- **收不到短信验证码？** 请确认站点已启用短信服务、手机号填写正确，并注意同号 60 秒重发间隔、每号每日上限与全站每日预算；短信发送依赖第三方网关，未收到时可稍后重试或联系管理员，忘记密码仍可改用注册邮箱找回。
- **手机丢失、收不到动态码？** 在验证码输入框填写任意一个未使用的恢复码登录，再重新绑定或关闭两步验证；恢复码用尽联系管理员重置。
- **过期或停用的短链能恢复吗？** 过期/停用后不再跳转，未删除的可修改有效期或联系管理员；已删除无法恢复。
- **账号安全与合法使用**：不要复用重要密码，恢复码离线保存，不向他人透露密码/动态码/恢复码；禁止传播违法、诈骗、侵权内容，违规短链会被停用，情节严重时账号可能被禁用或注销。

## 参与贡献

欢迎提交 Issue 与 Pull Request。请通过 [Issue 模板](https://github.com/motao123/dwz-shorturl/issues/new/choose) 提交 Bug 报告或功能建议；安全漏洞请按 [SECURITY.md](SECURITY.md) 私下披露，不要直接开公开 Issue；界面与交互基线见 [DESIGN.md](DESIGN.md)。开发、测试与发布流程详见 [CONTRIBUTING.md](CONTRIBUTING.md) 与 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)，日常运维见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md)。

**设计伙伴计划**：面向国内运营 / 市场团队开放 10–15 个名额、90 天共创，重点验证「活动短链 → 条件分流 → 转化记录 → 复盘」闭环。计划说明、验证指标与待决策问题见 [PRODUCT-STRATEGY.md](PRODUCT-STRATEGY.md)；申请请通过功能建议模板并选择「设计伙伴计划申请」。

```bash
# 后端单测（Go 1.26+）
cd backend && go test ./...

# 前端单测与构建（Node.js >=20 <25）
cd frontend && npm ci && npm test && npm run build
```

CI 在 GitHub Actions 与 CNB 双平台运行：Go 竞态测试、覆盖率棘轮、staticcheck、govulncheck、Helm lint、前端 lint/format/vitest/构建、Python SDK 测试与 Lighthouse。发布以 tag 为唯一入口：推送 `vX.Y.Z` 后先运行全栈 Compose E2E（25 个集成套件 + 真实浏览器 + Firefox/WebKit 冒烟 + 恢复演练 + k6）；E2E 失败不产出镜像。E2E 通过后才构建并推送多架构镜像，三个镜像全部成功后才推进 `latest` 并创建 GitHub Release；镜像阶段部分失败时，已成功的版本标签可能已推送，`latest` 不推进、Release 不创建（`promote-latest` 等边界详见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)）。

## 版本与发布

当前发布版本：`v1.41.0`。**只发布 tag**，`master` 不是发布渠道；升级请使用发布标签并遵循「先备份 → 再迁移 → 最后启动」。发布流程为 tag → E2E → 镜像 → Release，门禁与回滚说明见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)；完整变更见 [CHANGELOG.md](CHANGELOG.md)。

## 相关链接

📜 [用户协议](terms.html) · 🛡️ [隐私政策](privacy.html) · 🚨 [违法信息举报](report.html) · 🧾 [变更记录](CHANGELOG.md) · 🧭 [产品策略](PRODUCT-STRATEGY.md) · 🗺️ [路线图](ROADMAP.md) · 🛠️ [运维手册](OPERATIONS-RUNBOOK.md) · 🚦 [发布流程](RELEASE-PROCESS.md) · 🔧 [开发指南](CONTRIBUTING.md) · 🔐 [安全策略](SECURITY.md) · 🌏 [English](README.en.md) · 🏗️ [架构图](media/architecture.svg) · ☸️ [Helm Chart](deploy/helm/dwz-shorturl/README.md) · 📈 [Grafana 面板](deploy/grafana/README.md) · 📚 [API 文档](api.html)

## License

[MIT](LICENSE) © 2026 陌涛 (motao123)
