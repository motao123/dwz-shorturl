# 🔗 DWZ ShortURL

[English](README.en.md) | 简体中文

![短链服务](https://img.shields.io/badge/%E7%9F%AD%E9%93%BE%E6%9C%8D%E5%8A%A1-SHORT_URL-0B1220?style=for-the-badge&labelColor=0EA5E9)
![秒级生成](https://img.shields.io/badge/%E7%A7%92%E7%BA%A7%E7%94%9F%E6%88%90-FAST-0B1220?style=for-the-badge&labelColor=14B8A6)
![安全保护](https://img.shields.io/badge/%E5%AE%89%E5%85%A8%E4%BF%9D%E6%8A%A4-SECURE-0B1220?style=for-the-badge&labelColor=0F766E)
![二维码](https://img.shields.io/badge/%E4%BA%8C%E7%BB%B4%E7%A0%81-QR_CODE-0B1220?style=for-the-badge&labelColor=1D4ED8)

**⚡ 极简短链 · 🔐 安全分享 · 📊 可控触达**

DWZ ShortURL 是一个把长网址变成短链接的在线服务。浏览器中即可生成短链、下载二维码、管理链接；注册会员后还可批量生成、查看点击数据并开启两步验证保护账号。不同站点开放的功能可能略有差异，请以页面实际提示为准。

> 英文文档：[README.en.md](README.en.md)。管理台一体化（短链、域名、工作区、Webhook 队列、可信统计、账号安全与审计），支持 Docker Compose 一键部署与 Kubernetes Helm Chart，镜像支持 `linux/amd64` + `linux/arm64`。

## 🆕 v1.27.3 更新摘要

- **修复：`v127_test.py` 管理端导入样例去掉多余表头**：上一版本标签全栈 E2E 其余套件全部通过（含 selfcheck、迁移演练、`php_entry_test.py` 与 v121~v126），仅新增 `v127_test.py` 的「导入预览…逐行报错」一项失败（42 passed / 1 failed）：管理端通用 CSV 导入与预览按行解析、不跳表头（只有会员端才跳过模板表头），样例多了一行 `url,title,custom,expire_days` 表头导致 total=5；本版移除表头行、改为纯数据行（与 `v123_test.py` 写法一致）。产品接口行为正确，短码规则功能不变；旧版已废弃，请使用 v1.27.3。
- **修复（上一版本）：`php_entry_test.py` 举报非法短码格式样例适配新规则**：样例 `not-a-short-link` 为 16 位小写字母与连字符，在 v1.27 新规则下已属合法格式，举报接口按设计查库后返回 404（result 10026）；已改为真正不符合新规则的 `not a short link!`，并把 `do.php 畸形短码` 列表中的 `abc` 换成 2 位 `ab`。
- **修复（上一版本）：Web 容器 Nginx 的 `map` 块正则加引号**：新增的 Referrer-Policy `map` 正则 `~^/r/[a-z0-9][a-z0-9_-]{2,15}$` / `~^/[a-z0-9][a-z0-9_-]{2,15}$` 未加引号，Nginx 将 `{2,15}` 的 `{` 当成配置块起始符并报 `unexpected "{"`，导致 `web` 容器 nginx 启动失败；已为 map 正则 key 加引号（并同步前端容器 `location` 正则，新增 `TestNginxMapRegexKeysAreQuoted` 契约测试锁定）。
- **自定义短码规则统一升级**：自定义短码由旧的 6–8 位 `[a-z0-5]` 统一为 **3–16 位小写字母、数字、连字符或下划线**（`^[a-z0-9][a-z0-9_-]{2,15}$`，以字母或数字开头），并拒绝与站点顶层路由或目录同名的**系统保留路径**（`admin`、`member`、`api`、`bio`、`public`、`scim`、`assets`、`media`、`site`、`health`、`metrics`、`includes`、`migrations`、`logs`、`backend`、`frontend`、`deploy`、`docs`、`ops`）。管理台与会员中心表单、管理端 / 会员端 / 公开 API、导入与导入预览、PHP `api.php` / `do.php`、Nginx / Apache 短码重写、公开首页脚本与浏览器扩展、CLI / SDK / OpenAPI 与文档全部对齐；旧的 6–8 位短码与历史短链继续可用，无需数据库迁移。
- **迁移指南**：README 新增「从其他短链平台迁移（YOURLS / Kutt / Shlink / Bitly）」章节（中英文），覆盖导出、导入预览、短码映射、失败明细与核验步骤。
- **解析器 Fuzz 测试**：为短码校验 / 生成、条件跳转规则求值、第三方导入解析（CSV / JSON / SQL）新增 Go fuzz 目标，种子语料随 `go test` 常规执行。
- **测试与门禁**：新增 `tests/integration/v127_test.py`（管理台 / 会员端 / 导入预览 / PHP 前台四端规则一致性、双路径跳转与清理）并接入全栈 E2E；浏览器回归 253→256；PHP 函数测试 228 条断言；更新 YOURLS 导入与 v122/v123 用例以适配新规则；Go 覆盖率 50.8% → 51.1%（棘轮基线同步提升）；版本号 1.27.3（`frontend/package.json`、`package-lock.json`、`openapi.json`、Helm Chart）。
- **部署备注**：无新增数据库迁移与配置项；`web` 镜像内的 Nginx 短码正则与公开压缩资源 `assets/app.min.js` 随镜像更新，按常规更新 `init` / `backend` / `web` 镜像到 `v1.27.3` 并重启即可。自定义 Nginx / Apache 静态站点请同步 `nginx.example.conf` 与 `.htaccess` 中的新短码正则。

## 📸 界面预览

| 仪表盘 | 短链管理 |
|---|---|
| ![仪表盘](media/screenshots/dashboard.png) | ![短链管理](media/screenshots/short-urls.png) |
| **工作区成员** | **统计可信设置（Bot 过滤 / IP 脱敏）** |
| ![工作区成员](media/screenshots/workspace-members.png) | ![统计可信设置](media/screenshots/config-analytics.png) |
| **统计分析** | **Webhook 投递队列** |
| ![统计分析](media/screenshots/stats.png) | ![Webhook 投递队列](media/screenshots/webhook-jobs.png) |

## 🏗️ 架构总览

![架构总览](media/architecture.svg)

- **Go 后端（Gin 单二进制）**：管理 API、会员 API、公开 API v1、跳转网关 `/r/<code>`、点击队列、Webhook worker、定时任务、`/metrics` 与 `/health`。
- **Web 容器（Nginx + PHP-FPM）**：托管预构建的 Vue 管理台/会员中心资源、公开 PHP 页面（`index.php`、`do.php`、`api.php`、`batch.php`、`member.php`）、API 文档，并把 `/admin/api`、`/member/api`、`/public/api`、`/scim`、`/bio`、`/conv.js`、`/health`、`/metrics` 反代到 Go 后端。
- **MySQL 8（单库）+ Redis**：短链、点击明细分区分表、工作区、Webhook 队列、API 密钥、审计日志、配置与会员等；Redis 承担短链缓存、限流与令牌吊销；共享卷存放 `config.yaml`/`config.php`、GeoIP 数据与加密备份。

## 🚀 快速上手

### 🌐 生成第一条短链

1. 打开站点首页；若提示「仅注册使用」，先登录或注册。
2. 在 **目标网址** 粘贴完整长网址，需以 `http://` 或 `https://` 开头（忘记写协议会自动补全）。
3. 下方选项都可不填：🎯 **自定义短码**、🔑 **访问密码**、⏳ **有效期**（永久 / 1 天 / 7 天 / 30 天 / 1 年）。
4. 点击 **生成短链接**。弹窗中可 **复制**、**显示/隐藏二维码**、**下载二维码**、**再生成一条**、**访问短链**（会计入一次点击）。

> 📌 自定义短码需为 3–16 位小写字母、数字、连字符或下划线（以字母或数字开头），例如 `spring-sale`；`admin`、`member`、`api` 等系统保留路径不可用，被占用时请换一个。
> 💾 首页「最近生成」只保存在当前浏览器，可随时复制或点「清空」；重要短链请登录后保存到会员中心。

### 📦 批量生成

- 需要登录并完成邮箱验证；每行粘贴一个网址，单次上限以页面提示为准，结果逐条显示短链或失败原因。
- 首页批量工具使用随机短码、永久有效；需要密码、有效期、生效时间或自定义短码时，请单独创建。

## 🧭 常用操作

### 👤 注册、登录与找回密码

- **注册**：登录页切到「注册」，填写用户名（2–32 位）、邮箱、密码（8–64 位，需同时包含字母和数字），同意协议后提交；验证邮件 24 小时内有效，验证邮箱后解锁批量生成。
- **登录 / 找回密码**：登录页输入用户名和密码；忘记密码切到「忘记密码」填注册邮箱。收不到邮件先查垃圾邮件箱，仍收不到请联系站点管理员。

### 🎛️ 会员中心

- 🏠 **概览**：创建短链、查看即将到期提醒；未验证邮箱时可重新发送验证邮件。
- 🗂️ **我的短链**：搜索筛选；单条复制、编辑（目标地址 / 标题 / 分组 / 访问密码）、修改有效期、二维码、点击统计、删除；批量导出二维码、改分组、续期 30 天、删除；一键续期；CSV 导入导出。
- 📊 **数据中心**：查看点击概况与趋势。
- ⚙️ **账户设置**：两步验证、登录设备、修改密码 / 邮箱、注销账号。

在会员中心创建短链时，还可设置 **最大访问次数**（`1` 表示一次性）、**生效时间**（到点才可访问）、标题、分组和可用域名；v1.24 起还可设置 **查询参数透传**、**转化追踪**、**Open Graph 预览**（含预览图片本地上传）并为本人短链配置 **条件跳转规则**。v1.25 起导入支持先预览再确认与失败明细下载，并可在「转化」页签查看本人短链的转化归因数据。v1.26 起会员还可添加 **UTM 参数**（保存 / 套用个人预设）、在「数据中心」按近 7 / 30 / 90 天或自定义日期范围查看环比与浏览器分布并 **导出统计 CSV**，以及在「个人主页」页签管理自己的 `/bio/:slug` 公网主页。

- 📥 **CSV 导入**：拖拽或选择 CSV / TXT 文件，或直接粘贴；每行 `url,标题,自定义短码,有效期天数`（后三项可留空），可下载模板，失败行可「仅重试失败行」。
- 💾 **游客短链保存**：未登录时在首页生成的短链只属于当前浏览器；在同一浏览器登录后，会员中心「概览」会提示保存，点 **保存到我的短链** 即可收入账号。换设备或清除浏览器数据后记录无法找回。

### 🔐 两步验证与登录设备

1. 进入 **账户设置 → 两步验证**，点击 **开启两步验证**。
2. 用身份验证器 App 扫描页面二维码；无法扫码时复制密钥手动添加。
3. 输入当前登录密码和 6 位动态码完成开启。
4. **立即保存恢复码**：只显示一次，每个恢复码只能使用一次。

开启后，登录及修改密码、邮箱、注销账号等操作需输入 6 位动态码，手机不在身边时可用恢复码；可随时重新生成恢复码（旧码立即失效）或关闭两步验证。验证器和恢复码都丢失时请联系管理员重置。

在 **账户设置 → 登录设备** 可查看已登录设备，退出陌生单台设备或一次性「退出其他设备」；怀疑账号泄露时请同时修改密码。

### ⚙️ 账户变更

- **修改密码**：新密码 8–64 位且同时包含字母和数字；成功后所有设备退出登录，需用新密码重新登录。
- **修改邮箱**：输入当前密码和新邮箱；邮箱验证状态重置，需重新验证。
- **注销账号**：输入当前密码并在确认框输入 `DELETE`；账号立即无法登录、所有短链停止跳转且不可恢复，建议先导出数据。如有两步验证还需动态码或恢复码。

### 🚨 举报违规短链

通过页面底部 **违法信息举报** 进入举报页：填写被举报的短链或短码、违规类型、补充说明和联系方式（建议有效邮箱），提交后会得到一个 **16 位查询编号**。之后在同一页面输入编号即可查看处理状态与结论；结果只显示对外说明，不公开举报人隐私。留下有效邮箱且站点邮件通知可用时，处理结果也会尝试发送到邮箱。请勿提交虚假举报。

## 🛡️ 注意事项与常见问题

- 🔍 **短链打不开？** 可能是尚未到生效时间（403）、已过期 / 被停用 / 被删除 / 访问次数用完（410）、需要访问密码或短码输错。被核实违规的短链也会停止跳转。
- 🔑 **访问密码与有效期**：设了密码的短链要单独把密码告诉访客；过期或达到最大访问次数后会失效，修改有效期不会重置已用次数。
- 📦 **批量功能不可用？** 需要登录并验证邮箱；收不到验证邮件时先在会员中心重新发送，仍收不到请联系管理员。
- 📧 **收不到验证 / 重置密码邮件？** 检查垃圾邮件箱、确认邮箱无误后重试；站点未配置邮件服务时需联系管理员手动处理。
- 🔐 **手机丢失或收不到动态码？** 在登录页验证码输入框输入任意一个未用过的恢复码登录，再重新绑定或关闭两步验证；恢复码用尽请联系管理员重置。
- 💾 **游客短链找不到？** 用同一浏览器登录后，在会员中心「概览」点保存；换设备、换浏览器或清数据后无法找回。
- 🚪 **短链过期 / 停用 / 删除能恢复吗？** 过期或停用的短链不再跳转，未删除的可尝试修改有效期或联系管理员；已删除的无法自行恢复。
- 🔐 **账号安全**：不要复用重要密码；恢复码请离线保存；不要向他人透露密码、动态码或恢复码。
- ⚖️ **合法使用**：禁止传播违法、诈骗、侵权或恶意内容；违规短链会被停用，情节严重时账号可能被禁用或注销。目标网站内容与本站无关。
- ❓ **如何联系管理员？** 通过站点页脚举报入口、页面上的联系方式或你获取短链的渠道联系。

## 🔁 从其他短链平台迁移（YOURLS / Kutt / Shlink / Bitly）

如果你正在使用其他自托管或 SaaS 短链服务，可以按下面的步骤把现有短链迁到 DWZ ShortURL：

1. **导出数据**
   - **YOURLS**：用 `mysqldump` 或 phpMyAdmin 导出 `yourls_url` 表（`.sql`），或导出 CSV；导入时来源选择「YOURLS 导出」。
   - **Kutt**：导出链接 JSON（或 CSV）；来源选择「Kutt 导出」。
   - **Shlink**：导出 API JSON（`shortUrls.data` 结构）或 CSV；来源选择「Shlink 导出」。
   - **Bitly**：导出 CSV；来源选择「Bitly 导出」。
   - 其他工具可整理为通用 CSV / JSON：`url,title,custom,expire_days`。
2. **预览校验**：管理台进入「短链管理 → 导入」，选择导入来源后粘贴内容或选择本地文件（≤ 3 MB、单次最多 500 条），点击「预览校验」。预览不会写库，逐行返回可导入 / 复用已有（`duplicate`）/ 失败（`error`）及原因。
3. **短码映射**：
   - 来源中的 keyword / slug / Back half 会作为自定义短码导入；需符合 DWZ 短码规则（3–16 位小写字母、数字、连字符或下划线，且不是系统保留路径），**不合规的短码只会让该行回退为自动生成，不会导致整行失败**。
   - 想让旧短链原样继续可用：把原短链域名的 DNS / 反向代理指向 DWZ 即可（旧短码 `/<code>` 直接由 DWZ 跳转）；也可以新旧系统并行一段时间后逐步切换解析。
4. **确认导入**：结果页汇总成功 / 失败数量，可下载失败明细 CSV（UTF-8 BOM）逐条修复后重试。
5. **核验**：导入后在「短链管理」使用「链接健康巡检」抽查目标是否可达；需要长链查询参数透传、转化追踪或自定义预览时，可逐条编辑或后续批量调整。
6. **无法文件导入时**：Shlink / Kutt / Bitly 可在导入弹窗选择「远端 API 拉取」，填写服务地址与凭据直接拉取（仅允许公网地址、单次最多 500 条）；YOURLS 请使用 SQL / CSV 文件导入。

> 提示：升级到 v1.27 后自定义短码规则为 3–16 位小写字母、数字、连字符或下划线；`admin`、`member`、`api`、`bio`、`assets` 等顶层路径为系统保留路径，不能再用作新短码。旧版本已创建的短链不受影响。

## 🛠️ 自建部署（安装 / 更新 / 迁移）

> 普通用户可跳过本节。生产环境请使用发布标签（当前 `v1.27.3`），勿直接部署 `master`；迁移只向前，升级前先阅读 [CHANGELOG.md](CHANGELOG.md) 并备份数据库。

### 📋 环境准备

- 🐳 **Docker Compose（推荐）**：提前安装 Docker Engine 与 Docker Compose v2；其余运行时都在容器内，无需本机安装 Go / Node.js / PHP / MySQL / Redis；预构建镜像支持 `linux/amd64` 与 `linux/arm64`。
- ☸️ **Kubernetes**：使用仓库内 Helm Chart（`deploy/helm/dwz-shorturl`，对接外部 MySQL 8/Redis），见下文「Kubernetes（Helm Chart）」。
- 🧩 **源码 / 裸机部署**：提前安装 Go 1.26+（Docker 与 CI 使用 `1.26.12`）、Node.js `>=20 <25` 与 npm `>=10`、PHP 8.2+（启用 `mysqli`；两步验证需 `openssl`；Apache 兜底代理需 `curl`）、MySQL 8.0、Redis 7、Nginx + PHP-FPM（或 Apache + `mod_rewrite`）、`bash` / `mysql` / `mysqldump`。仅运行自动化测试时才需要 Python 3 + Playwright。

### 🐳 Docker Compose 一键部署（推荐，预构建镜像）

镜像已发布在 GitHub Container Registry（`ghcr.io/motao123/dwz-shorturl-init` / `-backend` / `-web`）。服务器只需 Docker Engine + Docker Compose v2，无需安装 Go / Node.js / PHP，也无需克隆源码或本地构建。

**一键脚本：**

```bash
# 在任意空目录执行（仅需 Docker Engine + Docker Compose v2）
bash <(curl -fsSL https://raw.githubusercontent.com/motao123/dwz-shorturl/master/deploy/docker-oneclick.sh) \
  --url=https://s.example.com --tag=v1.27.3
```

脚本会自动下载 `docker-compose.deploy.yml` 与 `.env` 模板，生成随机数据库 / Redis / 管理员密码和固定 `APP_SECRET_KEY`，拉取 `ghcr.io` 预构建镜像并启动服务，完成后打印管理员账号密码与访问地址。已克隆仓库时可直接运行 `bash deploy/docker-oneclick.sh --url=https://你的域名 --tag=v1.27.3`。

**等价手动步骤：**

```bash
cp .env.example .env    # 填 MYSQL_ROOT_PASSWORD / DB_PASSWORD / ADMIN_PASSWORD / REDIS_PASSWORD，建议设置 PUBLIC_BASE_URL 与固定 APP_SECRET_KEY
docker compose -f docker-compose.deploy.yml up -d
docker compose -f docker-compose.deploy.yml logs init
```

- 默认镜像标签为 `latest`；用 `--tag=vX.Y.Z` 或 `DWZ_IMAGE_TAG=vX.Y.Z` 固定版本，`DWZ_IMAGE_PREFIX` 可覆盖镜像仓库前缀。
- 入口：`/admin/`（账号为 `.env` 的 `ADMIN_USERNAME` / `ADMIN_PASSWORD`）、`/member/`、健康检查 `/health`。
- 配置邮件（推荐）：登录管理后台进入 **系统配置 → 邮件推送**，填写 SMTP 服务器、端口、SSL、发信邮箱与密码/授权码并保存，随后点击顶部「发送测试邮件」验证；保存即生效，无需重启容器。也可继续用 `.env` 的 `SMTP_*` 环境变量（后台配置优先于环境变量）。邮件服务用于会员邮箱验证、找回密码、短链到期提醒与举报处理结果通知；异步邮件走持久化 outbox（重启不丢、失败自动退避重试），可在「系统监控 → 邮件投递」查看 24 小时发送/失败统计与最近记录。未配置时可临时在管理后台手动验证会员邮箱应急。
- 忘记管理员密码：`.env` 设 `RESET_ADMIN_PASSWORD=1`，执行上面的 `--force-recreate` 命令，完成后改回 `0`。
- 已有独立管理库和公共库：使用 `deploy/docker-compose.yml`（`cp deploy/.env.example deploy/.env` 后 `docker compose -f deploy/docker-compose.yml up -d`）；该模板不含自动初始化容器，需准备两库并执行下方迁移。

### ☸️ Kubernetes（Helm Chart）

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

Chart 会创建 Secret、`config`/`geoip` 两个 PVC、init Job（Helm hook：迁移 + 创建管理员 + 下载 GeoIP）、backend/frontend Deployment 与 Service、可选 Ingress；全部 values 与注意事项（多节点集群需 `ReadWriteMany` 存储等）见 [deploy/helm/dwz-shorturl/README.md](deploy/helm/dwz-shorturl/README.md)。首次初始化后管理员初始密码在 Secret 中，按 `NOTES` 提示读取。

### 🧩 源码安装

1. 准备 MySQL 8、Redis 7，并创建 `utf8mb4` 数据库。
2. 配置后端与密钥：`cd backend && cp configs/config.example.yaml configs/config.yaml && go run ./cmd/genkeys`。填写 `config.yaml` 的 `database`、`public_db`（单库时库名和连接与 `database` 相同）、`redis`、`public.base_url`，并把 `genkeys` 输出填入 `jwt.secret` 和 `jwt.member_secret`（不能使用占位值或留空，否则服务拒绝启动）。
3. 配置前台：`cd .. && cp config.sample.php config.php`，填写数据库、`$public_base_url` 和与 `jwt.member_secret` 相同的 `$member_secret`；单库保持 `$admin_db_same_as_main = true`，分库改为 `false` 并填写 `$admin_db_*`；确保 `$rate_limit_dir` 可写。`config.php` 不要提交或对外暴露。
   - 全新空库也可运行 `php setup.php --host=127.0.0.1 --port=3306 --user=<用户> --pwd='<密码>' --db=<库名> --public-url=https://你的域名 --single-db` 生成 `config.php` 和初始表，并把打印的 `member_secret` 填入 `jwt.member_secret`。
4. 迁移并创建管理员（在 `backend/` 执行）：

   ```bash
   cd backend
   go run ./cmd/migrate -all -same-db    # 分库去掉 -same-db
   go run ./cmd/createadmin -username=admin -password='请换成强密码'
   ```

5. 构建前端并部署：`cd ../frontend && npm ci && npm run build`；将 `frontend/dist/` 按站点路径部署（管理台 `/admin/`、会员中心 `/member/`），PHP 前台与静态资源交给 Nginx + PHP-FPM（参考 `nginx.example.conf` 与 `deploy/docker/Dockerfile.web`）或 Apache（`.htaccess` 配合 `api_proxy.php`）。仅调试管理台时可 `npm run dev`（默认 `localhost:5173`，`/admin/api` 已代理到 `8080`）。
6. 启动后端：`cd ../backend && go run ./cmd/server`（默认监听 `:8080`，读取 `configs/config.yaml`）。

### 🔄 更新与迁移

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

脚本部署可简写为 `bash docker-oneclick.sh --tag=vX.Y.Z`（在克隆仓库中为 `bash deploy/docker-oneclick.sh --tag=vX.Y.Z`）。`pull_policy: always` 会自动拉取对应版本镜像，`init` 会重跑迁移并生成配置，已应用的迁移不会重复执行；确认日志无报错、后台可登录即可。若仍使用源码构建的 `docker-compose.yml`，改为 `git fetch --tags && git checkout vX.Y.Z` 后执行 `docker compose up -d --build --force-recreate`。

**源码 / 裸机更新：**

```bash
git fetch --tags && git checkout vX.Y.Z
cd backend
go run ./cmd/migrate -status
go run ./cmd/migrate -all -same-db    # 分库去掉 -same-db
```

迁移完成后再重启或发布程序：已配置 systemd 的服务器可运行 `DWZ_SERVER=... DWZ_USER=root DWZ_SSH_KEY=~/.ssh/id_rsa ./deploy.sh`（只发布代码与重启，不操作数据库）；手工方式是重新编译并重启后端、`cd frontend && npm ci && npm run build` 更新静态文件，改动样式资源后执行 `php migrations/build_assets.php` 重建压缩资源。

**老库一键迁移（可选）：** `ops/one_click_migrate.sh` 自动备份受影响表、执行迁移并重建静态资源，支持 `--dry-run`、`--skip-backup`、`--skip-assets`、`--baseline`：

```bash
DWZ_DB_USER=root DWZ_DB_PASS='密码' ./ops/one_click_migrate.sh \
  --public-db=<公共库> --admin-db=<管理库> --dry-run
```

确认后去掉 `--dry-run` 执行；库名留空时会自动读取 `config.php` / `config.yaml`。

**迁移命令**（在 `backend/` 目录执行）：

| 用途 | 命令 |
| --- | --- |
| 查看全部迁移及状态 | `go run ./cmd/migrate -status` |
| 预览待执行迁移 | `go run ./cmd/migrate -dry-run` |
| 全部迁移（分库 / 单库） | `go run ./cmd/migrate -all` / `go run ./cmd/migrate -all -same-db` |
| 只处理一个库 | `go run ./cmd/migrate -only public` 或 `-only admin` |
| 手工升级旧库补录版本（不执行 DDL） | `go run ./cmd/migrate -baseline` |

- 当 `public_db.dbname` 与 `database.dbname` 相同时会自动按单库处理；`-baseline` 仅用于缺少 `schema_migrations` 记录的旧库，空库使用会跳过迁移；从其他目录运行二进制可用 `-config`、`-migrations` 指定路径。

### 💾 备份与恢复

- **Docker 一键部署**：`docker-compose.deploy.yml` 内置 `backup` 服务（`dwz-backup`），启动后立即备份一次，之后每 24 小时自动 `mysqldump` 成 `dwz-<时间>.sql.gz`（设置加密密钥后为 `.sql.gz.enc` + `.sha256`）写入 `backup_data` 卷，按 `BACKUP_KEEP_DAYS`（默认 7 天）清理旧文件；`backend` 只读挂载 `/backups`，管理台「系统监控」展示最近备份时间、大小、数量、超期告警与邮件投递卡片。
- **加密与异地备份**：在 `.env` 设置 `BACKUP_ENCRYPTION_KEY`（建议 `openssl rand -hex 32`）后，Docker 备份服务与 `deploy/backup.sh` 均使用 AES-256 加密并生成 `.sha256` 校验文件，落盘前会解密回读校验；未设置时保持未加密 `.sql.gz` 兼容。加密后的 `.sql.gz.enc` 可安全同步到对象存储或另一台机器（例如主机 cron 用 `rclone sync` 同步备份目录）；**密钥必须与备份分离保管**，不要放在同一台机器或仓库中，丢失密钥将无法恢复。
- **手动备份**：`bash deploy/backup.sh`（主机部署，使用前按脚本头设置数据库账号与 `BACKUP_DIR`，可选 `BACKUP_ENCRYPTION_KEY`）或上方 `mysqldump` 命令。
- **恢复**：源码/宝塔环境执行 `bash deploy/restore.sh --file /path/xxx.sql.gz`（加密备份需先 `export BACKUP_ENCRYPTION_KEY=...`，脚本按相同密钥解密并核对 `.sha256`；默认先自动备份当前库并二次确认）；Docker 环境把备份文件拷出后导入，例如：
  ```bash
  docker compose -f docker-compose.deploy.yml cp backup:/backups/dwz-YYYYMMDD-HHMMSS.sql.gz .
  gunzip -c dwz-YYYYMMDD-HHMMSS.sql.gz | docker compose -f docker-compose.deploy.yml exec -T mysql sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot "$DB_NAME"'
  ```
- **恢复演练**：`bash deploy/restore.sh --check` 会把备份导入临时库并核对表数量与关键行数，写入 `restore_drill.json`（需具备 CREATE/DROP 权限的账号，如 root；加密备份需提供同一 `BACKUP_ENCRYPTION_KEY`，错密钥/缺密钥/校验和不匹配都会被拒绝）；详细步骤与开发/测试说明见 [CONTRIBUTING.md](CONTRIBUTING.md)。
- **监控告警**：`/metrics` 暴露点击队列（含 Bot 忽略计数）、Webhook 队列、邮件 outbox、备份与恢复演练新鲜度等指标；`deploy/prometheus/alert-rules.yml` 提供告警规则，`deploy/grafana/dwz-shorturl-dashboard.json` 提供可直接导入的 Grafana 面板（导入说明见 [deploy/grafana/README.md](deploy/grafana/README.md)）。


### 🧰 管理后台与开放接口（运维参考）

- **全局搜索**：登录后台按 `Ctrl+K` 可同时搜索功能页面与业务数据（短码 / 标题 / 目标 URL、会员用户名 / 邮箱、域名、举报查询编号 / 原因），结果按当前管理员权限过滤，点击直达对应列表并自动带入筛选条件。
- **通知中心**：顶栏铃铛汇总待审核违规、域名证书到期、Webhook 投递失败、待验证会员、已过期短链、失效短链与邮件投递失败；数量变化后重新出现未读角标，可一键全部已读。
- **账号安全**：右上角账号菜单提供「登录设备」与「两步验证」：可查看当前账号的活跃设备（设备名、IP、最近活动）并退出单台或其他设备，被下线设备的访问与刷新令牌立即失效；管理员可自助绑定/关闭动态口令（此前需其他超级管理员代办），绑定入口同样支持开启「系统配置 → 安全与访问」中的「强制管理员两步验证」。新增「高风险操作二次验证」开关（默认关闭）：开启后修改系统配置、删除数据、轮换密钥、重置密码等敏感操作会弹出动态口令验证，通过后 10 分钟内免重复验证；开启前需先为当前账号绑定动态口令，策略开启期间不可关闭自己的动态口令。用户管理页每行新增「登录设备」，可查看并强制下线其他管理员/注册用户的设备。
- **短链健康巡检**：每 2 小时自动检查一批启用中的短链目标地址（经 SSRF 防护客户端），连续 2 次失败或 404/410 标记为「目标失效」，仅在监控页/列表/待办中提示，**不会自动停用**；可在「短链管理」按目标状态筛选后人工复核停用或修复。
- **团队工作区（多租户隔离）**：短链、域名、API 密钥、Webhook（订阅/投递/队列）、审计日志与统计按工作区隔离。顶栏工作区切换器选择当前工作区，切换后请求自动携带 `X-Workspace-Id`；「用户与权限 → 工作区」可新建/编辑/停用工作区，并按用户名或邮箱添加成员、调整所有者/管理员/成员角色或移除成员。存量数据归属默认工作区（不可删除）；新建管理员自动加入创建者当前工作区；普通管理员只能访问自己所属工作区，越权请求返回 403。管理员/角色、系统配置、系统监控、公开注册用户与违规审核仍为系统级全局模块。
- **Webhook 持久化投递队列**：「Webhook 推送 → 投递队列」展示每条事件任务的待投递/投递中/已送达/重试耗尽状态，失败任务可手动重试；事件先落库再由后台 worker 投递（默认 4 并发、4 次尝试、30 秒/2 分钟/10 分钟退避），重启或多实例部署不丢事件。支持订阅事件：`link.created`、`link.clicked`、`link.updated`、`link.deleted`、`link.expired`、`link.health_broken`、`workspace.member_changed`。监控页同步展示队列卡片与告警指标。
- **多语言界面**：登录页与顶栏可切换 简体中文 / English（浏览器本地记忆）；当前覆盖登录页、导航壳层、账号安全弹窗、仪表盘、工作区管理与 Element Plus 组件语言包，其余业务页面回退简体中文，可在 `frontend/src/i18n/index.ts` 增量扩展。
- **统计可信与访客隐私**：「系统配置 → 数据与日志」可调整「过滤机器人访问」与「访客 IP 存储方式」。过滤开启（默认）时，搜索引擎爬虫、链接预览、监控探针与无头浏览器访问照常 302 跳转并保留明细，但不计入点击统计、短链点击计数、访问次数上限，也不会触发 `link.clicked` Webhook；IP 存储默认「截断网段」（IPv4 保留 /24、IPv6 保留 /48），可选完整保存、哈希伪匿名或不保存。Docker 一键部署首次启动会自动下载 ip2region 国家数据库到共享卷（`GEOIP_DB_URL` 可改为内网镜像，离线环境可提前放置），全新安装开箱即有国家/地区统计；也可用 `geoip.db_path` 指定已有数据库。
- **条件重定向与 A/B 分流**：在「短链管理」每行点击「条件跳转规则」图标，可按设备（手机/平板/桌面）、语言（Accept-Language 前缀，如 `zh` 命中 `zh-CN`）、国家/地区（ISO 两字母码，Docker 部署 GeoIP 开箱可用）、访客 IP/网段（IPv4/IPv6 CIDR）与查询参数（等于/不等于/包含/存在/不存在）配置规则，多条规则按优先级依次匹配、条件间为 AND；命中后可跳转到指定地址或做 **A/B 权重分流**（按 `crc32(uid|访客IP)` 确定性粘滞，同一访客稳定命中同一目标）。Go `/r/:code` 与 PHP `do.php` 两条跳转路径共用同一套求值语义，并由共享契约用例 `tests/contracts/redirect_rules_cases.json` 双向锁定；管理端接口为 `GET/PUT /admin/api/short-urls/:id/rules`，目标地址保存时经过与建链相同的 SSRF 校验，保存后立即失效跳转缓存。
- **企业单点登录（OIDC / SSO）**：管理端支持标准 OIDC 授权码 + PKCE 登录（发现文档 / JWKS 验签、RS/PS/ES 系列算法、密钥轮换自动刷新、issuer/audience/expiry/nonce 校验、`email_verified` 要求、state Cookie HMAC 签名与站内跳转白名单）。在「系统配置 → 安全与访问」填写 Issuer、Client ID / Secret 并开启后，登录页出现 SSO 按钮；回调地址为 `${PUBLIC_BASE_URL}/admin/api/auth/oidc/callback`。账号映射幂等：已绑定 (issuer, subject) 直接登录；同邮箱本地管理员自动绑定（已绑定其他身份则拒绝）；未匹配可选自动建号并授予默认角色（默认 `viewer`）；支持允许的邮箱域名白名单。接口：`GET /admin/api/auth/oidc/status`、`GET /admin/api/auth/oidc/login`、`GET /admin/api/auth/oidc/callback`。
- **实时分析（SSE）**：「统计分析」页顶部「实时访问」卡片通过 `GET /admin/api/stats/stream`（`stats.read`，按当前工作区隔离）实时展示新的非机器人点击与本次会话计数，支持暂停/继续；Go `/r/:code` 与 PHP `do.php` 两条跳转路径的点击都会经 Redis Pub/Sub 频道 `dwz:clicks` 推送，断线自动重连。
- **SDK、CLI 与在线调试**：除 JS SDK 外，新增零依赖的 Python SDK（`sdk/python/dwz_shorturl.py`）、Go SDK（独立模块 `sdk/go`）与命令行工具 `cli/dwz.py`（`create / batch / list / get / renew / delete / analytics overview|trend|top|countries|referrers|link`，支持 `--json` 与 `DWZ_BASE_URL` / `DWZ_API_KEY` 环境变量）；「API 文档」页底部提供**在线调试（Try it）**卡片，可选择公开 API v1 端点、填写 API 密钥后直接发起请求并查看 HTTP 状态与格式化响应。
- **三方短链导入器**：「短链管理 → 导入」支持按来源解析 Bitly / YOURLS / Kutt / Shlink 导出文件（CSV 或 JSON，字段别名与 Shlink `shortUrls.data` 嵌套结构兼容；YOURLS 另支持 mysqldump / phpMyAdmin 的 SQL 导出文件与本地文件选择），与通用 CSV/JSON 共用同一套校验、去重、限流与逐行错误报告；文件导入为「填写内容 → 预览校验（`POST /admin/api/short-urls/import/preview`，不写库）→ 导入结果（可下载失败明细 CSV）」三步向导；后端接口为 `POST /admin/api/short-urls/import`（可选 `source` 字段，`format` 可省略自动识别）。
- **查询参数透传与 Open Graph 自定义预览**：短链表单/接口支持 `forward_query`（把访客链接中的 `?` 参数合并进跳转目标，目标已有同名参数优先；PHP 路径排除路由参数 `uid`）以及 `og_title` / `og_description` / `og_image`（图片地址经 SSRF 校验）；配置后聊天软件与搜索引擎的链接预览爬虫会收到带 `og:*` / Twitter Card 的 HTML 预览页，普通访客仍 302 跳转，预览抓取不计点击也不消耗访问次数上限。
- **增长与运营体验**：新建/编辑短链表单内置 **UTM 构建器**（一键写入 `utm_source/medium/campaign/term/content`）；仪表盘新增可关闭的**新装引导**清单（建链、域名、两步验证、SMTP、API 密钥）；统计分析页支持**保存筛选 / 自定义报表**（命名保存粒度与日期范围，一键回填并导出 CSV）；提供 ShareX 预设 `integrations/sharex/dwz-shorturl.sxcu` 与 Chrome/Edge 浏览器扩展 `integrations/browser-extension/`。
- **国际化扩展**：管理台全视图接入运行时 DOM 翻译器（同一份英文词典覆盖全部业务页面的导航、按钮、表头、状态与表单常用文案，切换 English 后整页生效；`<code>`/`<pre>` 等代码块保持原样），词典累计 400+ 条。
- **开放 API 与 SDK**：公开 API 规范路径为 `/public/api/v1/*`（`X-DWZ-API-Version: v1`），旧 `/public/api/*` 兼容但带弃用响应头；在线文档见 `api.html`（英文版 `api.en.html`），机读契约 `openapi.json`，零依赖 JS SDK 位于 `sdk/dwz-shorturl.mjs`（类型声明 `sdk/dwz-shorturl.d.ts`，可用 `node --test tests/sdk/sdk_test.mjs` 验证）。新增只读统计接口 `/public/api/v1/analytics/{overview,trend,top,countries,referrer-types,links/:id}`（需 API Key 权限 `analytics.read`，数据按密钥所属工作区隔离，Top 结果脱敏）；公开创建接口响应新增 `id` 字段。升级后请为新集成使用 `/v1` 前缀。

## 🧩 相关页面

📜 [用户协议](terms.html) · 🛡️ [隐私政策](privacy.html) · 🚨 [违法信息举报](report.html) · 🧾 [变更记录](CHANGELOG.md) · 🛠️ [开发与运维指南](CONTRIBUTING.md) · 🌏 [English](README.en.md) · 🏗️ [架构图](media/architecture.svg) · ☸️ [Helm Chart](deploy/helm/dwz-shorturl/README.md) · 📈 [Grafana 面板](deploy/grafana/README.md)
