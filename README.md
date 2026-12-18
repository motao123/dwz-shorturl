<div align="center">

# 🔗 DWZ ShortURL 短网址平台

**一次生成，随处链接 —— 高性能、高安全、可运营的企业级短链接服务**

![PHP](https://img.shields.io/badge/PHP-8.x-777BB4?style=flat-square&logo=php&logoColor=white)
![Go](https://img.shields.io/badge/Go-1.26.12-00ADD8?style=flat-square&logo=go&logoColor=white)
![Vue3](https://img.shields.io/badge/Vue-3.x-42B883?style=flat-square&logo=vuedotjs&logoColor=white)
![Element Plus](https://img.shields.io/badge/Element_Plus-2.x-409EFF?style=flat-square&logo=element&logoColor=white)
![MySQL](https://img.shields.io/badge/MySQL-8.0-4479A1?style=flat-square&logo=mysql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-7-FF4438?style=flat-square&logo=redis&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-16A34A?style=flat-square)

**🖥️ 项目官网 · GitHub Pages：<https://motao123.github.io/dwz-shorturl/>**

</div>

---

## ✨ 这是什么？

DWZ 短网址平台是一套 **PHP 前台 + Go 核心 + Vue3 管理台** 的三层混合架构短链接系统，从普通短链生成到企业级安全管控、流量洞察、自动化运维全覆盖：

- 🚀 **双引擎跳转**：`do.php`（PHP 轻量前台）与 `/r/:code`（Go 高性能网关）双路径，Nginx 智能分流
- 🛡️ **企业级安全**：SSRF 双向防护、2FA (TOTP)、JWT 刷新令牌、链接密码保护、违规内容检测
- 📊 **多维分析**：GeoIP 地域分布（自研 ip2region 读取器）、Referer 来源归类、时段热力图
- 🏢 **运营后台**：RBAC 4 级角色 22 权限点、审计日志、API 密钥、Webhook、域名池负载均衡
- 🔧 **自动化运维**：schema_migrations 版本管理、点击队列背压、双写对账 Cron、自动分区、定时备份

---

## 🏗️ 系统架构

```
                  ┌─────────────┐   ┌─────────────┐   ┌─────────────┐
                  │  ☁️ 访客浏览器 │   │  🎛️ 管理后台  │   │  👤 会员中心  │
                  │  PHP 首页     │   │  Vue3 + EP   │   │  Vue3 SPA   │
                  └──────┬──────┘   └──────┬──────┘   └──────┬──────┘
                         │                  │                  │
                         ▼                  ▼                  ▼
                  ┌────────────────────────────────────────────────┐
                  │              🌐 Nginx 反向代理                  │
                  └───┬──────────────┬────────────────┬───────────┘
                      │ /do.php      │ /admin/api     │ /r/:code
                      ▼              ▼                ▼
               ┌────────────┐  ┌──────────────────────────┐  ┌──────────────┐
               │  PHP 前台   │  │   ⚙️ Go 后端 (Gin + GORM)  │  │  跳转网关     │
               │ 限流/SSRF  │  │ JWT/RBAC/2FA/Cron/Webhook │  │ GeoIP/Referer│
               └─────┬──────┘  └────┬────┬────┬────┬──────┘  └──────┬───────┘
                     │              │    │    │    │                │
                     ▼              ▼    ▼    ▼    ▼                ▼
               ┌────────┐    ┌────────┐ ┌──────┐ ┌────────┐  ┌──────────┐
               │ MySQL  │◄──►│ MySQL  │ │ Redis│ │MySQL   │  │ ip2region│
               │wjoy_log│ 双写│ dwz    │ │JWT黑名│ │click_  │  │ GeoIP 库 │
               │ 对账    │     │ admin  │ │单/限流│ │logs 分区│  └──────────┘
               └────────┘    └────────┘ └──────┘ └────────┘
```

**双写对账机制**：PHP 前台写 `wjoy_log`，Go 后台写 `short_urls`，由 Cron 任务定期对账合并，点击计数双向校准 —— 前后台数据永远一致。

---

## 🎯 功能矩阵

### 🧩 前台用户端（PHP + 原生 JS）

| 能力 | 说明 |
|------|------|
| ⚡ 单条/批量生成 | 单条秒出，批量条数由后台 `batch.max_urls` 配置（默认 100，上限 1000），实时计数 |
| 🎨 自定义短码 | 6–8 位 `a-z0-5`，可续期、可回收 |
| 📱 本地二维码 | 不依赖第三方服务，隐私无忧 |
| 🔁 原子去重 | `url_hash` 唯一索引，**同一会员内**同 URL 复用短码（不同会员各建一条，互不影响） |
| ⏰ 有效期管理 | 永久/1/7/30/365 天，过期返回 410 |
| 🎯 链接访问控制 | 生效时间（未到时间 403「尚未生效」）+ 最大访问次数 / 一次性链接（达到上限 410「达到访问次数上限」，双路径共享原子计数）；管理台可编辑/清除，会员端创建时可设置 |
| 📊 点击统计 | 独立 Token 统计页，总量/Top10/最近 20 |
| 👤 账号设置 | 修改密码 / 修改邮箱（验证状态重置）/ 注销账号（停号 + 停名下短链，保留统计审计），均需密码确认 |
| 🚨 违法举报 | `report.html` 在线表单提交到 `report.php`：校验短链、按 IP 限流（10 次/小时）、同 IP 同短码 24h 去重、蜜罐防刷；直接写入后台「违规审核」队列（`source=report`），管理端可见短码/目标地址/举报详情/联系方式 |

### 🎛️ 管理后台（Go + Vue3 + Element Plus）

| 能力 | 说明 |
|------|------|
| 🔐 认证体系 | JWT 双令牌 + Redis 登出黑名单 + **TOTP 2FA**；管理台令牌走 HttpOnly Cookie + 同源校验 |
| 👥 RBAC 权限 | 4 级角色、独立资源权限点（含 webhooks/violations/members/monitor）、树形授权 |
| 🔗 短链管理 | 列表/搜索/筛选/分页/CRUD/批量/**CSV 导出**/**批量二维码导出（ZIP）**/回收站恢复；支持设置生效时间与最大访问次数（一次性），列表展示已访问/上限 |
| 📈 数据统计 | ECharts 概览卡片/趋势折线/Top10 柱状，按当前筛选**导出 CSV** |
| 🛰️ 域名池 | 多域名短链 + 负载均衡 + DNS/SSL 健康检测 |
| 🧾 审计日志 | 全操作记录 + JSON 详情 + 多维筛选 |
| 🔑 API 密钥 | SHA-256 哈希存储、用量统计、吊销管理 |
| 📡 Webhook | link.created/clicked/expired/deleted 事件投递 + 重试 |
| 🚨 违规检测 | 菠菜/仿冒/恶意关键词库，blocked/review/passed 三态；**正文深度扫描**每 6 小时轮换复检存量短链，命中进审核队列（不自动封禁） |
| 🧹 日志治理 | 审计日志保留期（默认 180 天，可调）+ 夜间清理任务 |
| 🖥️ 实时监控 | 系统健康面板（DB 连接池/Redis/Goroutine） |

### 🛡️ 安全体系

| 防线 | 实现 |
|------|------|
| **SSRF 防护** | DNS 解析 + 拨号层私网/元数据地址阻断（`169.254.169.254` 等） |
| **链接密码** | 共享 HMAC Cookie 校验，访问需输入密码 |
| **限流** | 单 IP 窗口限流，Redis/文件双实现，支持可信代理 |
| **输入校验** | 短码正则、URL 协议白名单、Go 侧深度校验 |
| **凭据隔离** | 生产配置 `config.yaml`/`config.php` 全部 gitignored，密钥轮换支持 |

### 🔧 自动化运维

| 能力 | 说明 |
|------|------|
| 🗃️ **schema_migrations** | 单一迁移入口 `cmd/migrate` + 版本表，覆盖 PHP 侧与 Go 侧全部迁移，幂等可重跑 |
| ⚖️ **对账 Cron** | `short_urls` ↔ `wjoy_log` 双写对账、点击计数校准 |
| 📦 **分区维护** | `click_logs` 按月自动分区、始终超前 2 个月；状态可查（`GET /monitor/partitions`）、失败告警（webhook `system.partition_alert`）、幂等自愈 |
| 💾 **定时备份** | `deploy/backup.sh` mysqldump（原子落盘 + 完整性校验 + 串行锁 + 失败告警）|
| ♻️ **备份恢复/演练** | `deploy/restore.sh --check` 真导入临时库比对表数，证明备份可恢复；结果写入 `restore_drill.json` |
| 🩺 **备份健康看板** | 监控页「备份与恢复演练」卡片（`GET /admin/api/monitor/backup`，`monitor.read`）：最近备份时间/大小/数量、演练结果与告警；**不暴露备份目录绝对路径** |
| 📨 **Webhook 异步队列** | PHP 跳转入队（O(1)）+ `migrations/webhook_worker.php` 后台投递，指数退避重试 |
| 🎨 **静态资源构建** | `php migrations/build_assets.php` 压缩 CSS/JS 并注入内容哈希版本号，零 npm 依赖 |
| 📋 **迁移工具** | 目录扫描自动发现迁移，`-status` / `-dry-run` / `-all` / `-baseline` / `-config` 全参数 |

---

## 🧱 技术栈

| 层 | 技术 |
|----|------|
| 前台 | PHP 8 + MySQL + 原生 JS（零依赖） |
| 核心 | Go 1.26.12+ · Gin · GORM · Redis |
| 管理台 | Vue 3 · TypeScript · Element Plus · Pinia · ECharts |
| 分析 | 自研 ip2region v1 读取器 + ISO 国家映射 + Referer 分类器 |
| 测试 | Go `go test ./...` · 前端 `vitest` + Vue Test Utils · 迁移注册表契约测试 |
| 构建 | Vite 6 双入口分包 · Element Plus 样式按需引入 · 静态资源内容哈希 |
| 部署 | Nginx · systemd · Docker Compose · GitHub Actions |

---

## 🚀 快速开始

### 一键 Docker 部署（推荐，单库模式）

只需填 4 个密码，起来就能用 —— **不需要建两个数据库，也不需要跑 setup.php**：

```bash
# 生产部署请固定到发布标签（见下方「版本与升级」），不要直接跑 master
git clone --branch v1.2.0 https://github.com/motao123/dwz-shorturl.git
cd dwz-shorturl
cp .env.example .env      # 填 MYSQL_ROOT_PASSWORD / DB_PASSWORD / ADMIN_PASSWORD / REDIS_PASSWORD
docker compose up -d
docker compose logs init  # 看初始化结果，会打印管理台地址与登录账号
```

然后浏览器打开 `http://<主机IP>/admin/`，用 `.env` 里的 `ADMIN_USERNAME` / `ADMIN_PASSWORD` 直接登录。

一个 `up -d` 自动完成四件事：

| 步骤 | 说明 |
|---|---|
| ① 建库建表 | 单个数据库，管理表（`short_urls`/`users`…）与公共表（`wjoy_log`/`members`…）同库 |
| ② 执行迁移 | 统一入口 `cmd/migrate` 跑完全部迁移并记录 `schema_migrations`，幂等可重跑 |
| ③ 生成配置 | 自动生成后端 `config.yaml` 与前台 `config.php`，密钥同源、互相对得上 |
| ④ 创建管理员 | 用你给的 `ADMIN_PASSWORD` 建号并授予 `super_admin`，**不留任何默认口令** |

忘记管理台密码时：把 `.env` 里 `RESET_ADMIN_PASSWORD=1`，然后 `docker compose up -d --force-recreate init`。

> 进阶：需要单独拆分数据库/Redis/前后端时，用 `deploy/docker-compose.yml`（分库部署，行为与旧版一致）。

##### 邮件配置（可选，但强烈建议）

不配置 SMTP 的后果是**功能静默不可用**：

- 会员「忘记密码」发不出重置邮件 → 等于死路；
- 注册验证邮件发不出去 → 而批量生成要求邮箱已验证 → **批量功能对自助部署者永久不可用**。

在 `.env` 里补上这几项（其余按需）：

```ini
SMTP_HOST=smtp.qq.com          # 任意 SMTP 服务商
SMTP_PORT=465                  # 465=隐式 TLS，587=STARTTLS
SMTP_USER=noreply@example.com  # 完整邮箱地址
SMTP_PASSWORD=你的SMTP授权码    # 注意是授权码，不是邮箱登录密码
SMTP_FROM=noreply@example.com  # 留空则复用 SMTP_USER
SMTP_FROM_NAME=短网址
SMTP_SSL=true
```

改完执行 `docker compose up -d --force-recreate init` 让 init 重新生成 `config.yaml`（会打印 `📧 SMTP 已配置` 或未配置提醒）。

源码部署则在 `backend/configs/config.yaml` 里填写同名的 `smtp:` 段（见 `config.example.yaml`）。未配置时接口会返回「邮件服务未配置，请联系管理员」，而不是笼统的发送失败。

**没有 SMTP 的自建部署**：到管理台「注册用户」页，对目标会员点「手动验证邮箱」即可解锁批量生成；忘记密码则由管理员在列表中直接重置。请在通过其他途径核实邮箱归属后再点验证——这一步绕过了邮件回路，等于把信任决定交给了管理员。

##### 单库 vs 分库

| | 单库（`docker-compose.yml`） | 分库（`deploy/docker-compose.yml`） |
|---|---|---|
| 数据库数量 | **1 个**，管理表与公共表同库 | 2 个（管理库 + 公共库） |
| 配置项 | 只填主库连接，`admin_db_*` 自动复用 | 需要分别配置两套连接 |
| 初始化 | `init` 容器全自动 | 手工跑迁移 + `setup.php` |
| 适用 | 绝大多数自建场景、宝塔/单机、Docker | 已有独立两库、多站点共用公共库 |

单库模式由 `$admin_db_same_as_main = true`（PHP）与 `public_db.dbname == database.dbname`（Go）表达；迁移工具识别到两者同名时会自动进入单库模式（也可用 `-same-db` 显式指定）。

### Docker Compose 分库部署

```bash
git clone --branch v1.2.0 https://github.com/motao123/dwz-shorturl.git
cd dwz-shorturl
cp deploy/.env.example deploy/.env   # 填写数据库/Redis/JWT 配置
docker compose -f deploy/docker-compose.yml up -d
```

### 本地开发

```bash
# 1. 后端（Go）
cd backend
cp configs/config.example.yaml configs/config.yaml   # 填数据库/Redis 配置
go run ./cmd/genkeys   # 生成 PHP/Go 共享密钥：把输出的两行分别粘贴到
                       # configs/config.yaml 的 jwt: 段与 config.php
go run ./cmd/server    # jwt.secret / jwt.member_secret 留空或用占位值会直接拒绝启动

# 2. 前端管理台（Vue3）
cd frontend
npm install
npm run dev        # http://localhost:5173

# 3. 数据库迁移（统一入口：backend/cmd/migrate）
cd backend
go run ./cmd/migrate -status -migrations ../backend/migrations   # 查看全部迁移及状态
go run ./cmd/migrate -all -migrations ../backend/migrations      # 执行管理库 + 公共库全部迁移
go run ./cmd/migrate -all -migrations ../backend/migrations -dry-run   # 只看会执行什么

# 老库升级（推荐）：一条命令完成全部上线迁移
#   备份 → 统一迁移工具 → 静态资源构建
#   幂等，可重复执行；库名留空时会自动从 config.php / config.yaml 读取
DWZ_DB_USER=root DWZ_DB_PASS='密码' ./ops/one_click_migrate.sh --public-db=<公共库> --admin-db=<管理库>

# 只想看会执行什么、不落库：
DWZ_DB_USER=root DWZ_DB_PASS='密码' ./ops/one_click_migrate.sh --public-db=<公共库> --admin-db=<管理库> --dry-run

# 若目标库此前是手工升级的（schema 已到位但没有版本记录），先补录一次：
cd backend && go run ./cmd/migrate -baseline -migrations ../backend/migrations

# 4. PHP 前台（需 PHP 8 + mysqli）
#    注意：迁移工具会在执行任何 DDL 之前先检查 PHP 解释器与 mysqli 扩展，
#    缺失时直接报错退出（而不是跑到一半才崩，留下半迁移的库）。
#    单库部署（推荐）：--single-db 让 config.php 直接复用主库连接，
#    不需要再配第二套 admin_db_*，也没有跨库权限/COLLATE 问题。
php setup.php --host=127.0.0.1 --port=3306 \
  --user=dwz --pwd='密码' --db=dwz \
  --public-url=https://localhost --single-db

#    分库部署（已有独立两库时）：不加 --single-db，随后编辑 config.php 填 admin_db_*
#    setup.php 会自动生成随机 member_secret 并在末尾打印对应的 YAML 行，复制到
#    backend/configs/config.yaml 的 jwt.member_secret；用 genkeys 自行生成亦可。

# 5. 创建管理员账号（重要：库表基线不再预置任何默认口令）
cd backend
go run ./cmd/createadmin -username=admin -password='你的强密码'
# 忘记密码时重置：
go run ./cmd/createadmin -username=admin -password='新密码' -reset
```

> ⚠️ 安全提示：`backend/migrations/schema.sql` **不会**创建带默认密码的 `admin`。
> 历史版本曾预置一个固定 bcrypt 哈希，等于给每个全新部署留了一把公开可用的
> 钥匙；现已移除，并由 `cmd/createadmin` / 一键部署的 `init.php` 按你提供的
> 密码建号。仓库内另有回归测试 `TestNoHardcodedAdminCredentialInSchema` 守住这一点。

### 部署到服务器

```bash
DWZ_SERVER=your.host DWZ_USER=root DWZ_PASS='密码' ./deploy.sh
```

一键完成：交叉编译 Go 二进制 → 构建 Vue → 上传 PHP/前端 dist → 重启服务。

> `deploy.sh` 只负责发布代码，**不碰数据库**。数据库侧的上线动作由
> `ops/one_click_migrate.sh` 一条命令完成（见上），两者互不依赖。

#### 三条部署路径怎么选

| 路径 | Web Server | 前台 PHP | 管理台 / 会员中心接口 | 说明 |
|---|---|---|---|---|
| **Docker**（推荐） | 容器内 nginx | ✅ | ✅ 开箱可用 | `docker compose up -d` 已配好全部反代，见上文 |
| **nginx / 宝塔** | nginx | ✅ | ⚠️ **需手工配 4 段反代** | 未配则接口全 404，规则见仓库根 `nginx.example.conf` |
| **Apache** | Apache + .htaccess | ✅ | ⚠️ **需启用 mod_rewrite** | 默认走 `api_proxy.php` 兜底，开箱可用 |

#### Apache 部署（含共享虚拟主机）

`.htaccess` 已内置 Go 接口转发规则，默认走 `api_proxy.php` 兜底（curl 转发到 `127.0.0.1:8080`），**共享虚拟主机无需 `mod_proxy` 即可使用管理台与会员中心接口**。要求：

1. Apache 开启 `AllowOverride All`（至少允许 `FileInfo`）与 `mod_rewrite`；
2. PHP ≥ 8.0 且启用 `mysqli`、`curl` 扩展；
3. Go 后端已启动在 `127.0.0.1:8080`；若地址不同，设置环境变量 `DWZ_BACKEND`。

> 若主机**禁用了 `allow_url_fopen` 之外的一切网络能力**（极少数严格共享主机），或**纯 PHP 形态**（不起 Go 后端），请把 `.htaccess` 中「方案 B」整段注释掉。此时前台 `do.php` / `api.php` / `batch.php` / `member.php` 完全可用，仅管理台「域名池」与会员中心接口不可用。
>
> 若主机启用了 `mod_proxy`，建议改用 `.htaccess` 里的「方案 A」原生反代，少一次 PHP 往返。

**症状自查**：管理台「域名池」下拉框为空、短链永远落在主域名、会员中心登录后接口 404 —— 都指向接口未转发，请先确认上表第 3 列的配置。

### 迁移体系（单一事实来源）

全部迁移集中在 `backend/migrations/`，由 `backend/cmd/migrate` 执行并把版本写入
`schema_migrations`。**清单由目录扫描产出，不再有硬编码数组**：新增迁移文件无需改任何
`.go` 代码。

| 目录 | 版本号 | 目标库 |
|---|---|---|
| `backend/migrations/*.sql` | 文件名（如 `schema.sql`） | 管理库（`short_urls` / `users` / `roles` …） |
| `backend/migrations/php/*` | `php/` 前缀（如 `php/scope_url_hash.sql`） | 公共库（`wjoy_log` / `members` / `webhook_queue` …） |

**执行顺序由文件自己声明**，不依赖目录字典序：

- `schema.sql` / `public_schema.sql` 等基线文件在 Go 里按固定序列排定；
- 其余文件在 SQL 或 PHP 注释里写一行 `-- migrate: after <版本号>`，即插到该锚点之后；
- 没有任何声明的文件仍会被发现、排在最后，并在 `-status` 与执行日志中标记 `unclassified`，
  提醒补位置 —— 新迁移永远不会被静默忽略。

库名不再写死在迁移脚本里：脚本内用 `{{PUBLIC_DB}}` / `{{ADMIN_DB}}` 占位符，
执行时按当前配置注入，因此不再需要「先把 `USE` 的库名改对」这一步。

常用命令：

```bash
cd backend
go run ./cmd/migrate -status -migrations ../backend/migrations   # 全部迁移及已应用/待应用状态
go run ./cmd/migrate -all     -migrations ../backend/migrations  # 两库全部迁移 + 口径校验
go run ./cmd/migrate -only public -migrations ../backend/migrations   # 只处理公共库
go run ./cmd/migrate -baseline -migrations ../backend/migrations  # 手工升级过的库补录版本（不执行 DDL）
go run ./cmd/migrate -same-db -all -migrations ../backend/migrations  # 单库部署：两个角色解析到同一个库
```

**单库模式**：当 `config.yaml` 里 `public_db.dbname` 与 `database.dbname` 相同时，
工具自动判定为单库（等价于显式加 `-same-db`），此时两组迁移都写入那一个库，
版本只记在一张 `schema_migrations` 里 —— 不会出现「一边显示已应用、另一边显示待应用」。
实测覆盖：全新单库安装 → 19 张表 + 1 视图全部落库、幂等重跑 `no pending migrations`、
分库安装行为不变。

> `-baseline` 用于生产库「schema 已经手工改过、但没有 `schema_migrations` 记录」的场景：
> 它只把文件标记为已应用，**不执行任何 DDL**，避免重跑时冲突。
>
> 💡 跨库迁移（同时读写公共库与管理库）通过 `{{ADMIN_DB}}` 占位符引用管理库，
> 两个库的建库字符集不一致时脚本内已显式 `COLLATE`，不会出现
> `ERROR 1267 Illegal mix of collations`。
>
> 💡 部分迁移是 PHP 脚本（如 `php/legacy_schema.php`，需先扫描数据再决定能否建唯一索引），
> 迁移工具会调用 `php` 解释器执行它们并同样记入 `schema_migrations`；
> 可用 `DWZ_PHP_BIN` 指定解释器路径。

### 一条命令完成上线迁移

`ops/one_click_migrate.sh` 把老库升级需要的运维动作收敛成一条命令：

| 步骤 | 动作 |
|---|---|
| 0 | 检查两库连通性、确认库名存在 |
| 1 | 备份 `wjoy_log` 与 `short_urls` 到 `backups/migrate-<时间戳>/`（表不存在时跳过，适配首次安装） |
| 2 | 调用统一迁移工具 `backend/cmd/migrate` 执行全部待应用迁移（`url_hash` 作用域化、`webhook_queue`、`members`、`violation_reviews`、老库 `url_hash` 补列与清洗……） |
| 3 | 构建静态资源并注入内容哈希版本号 |

额外开关：`--baseline`（把目录内全部迁移标记为已应用，不执行 DDL）、`--skip-backup`、`--skip-assets`。

特点：

- **幂等**：中途失败可直接重跑；已完成的迁移记录在 `schema_migrations`，不会重复执行；
- **单一迁移入口**：迁移清单、顺序与版本记录全部由 `backend/cmd/migrate` 决定，脚本不再自己拼 `mysql < xxx.sql`；
- **零手工替换**：库名从 `config.php` / `backend/configs/config.yaml` 自动读取，也可 `--public-db=` / `--admin-db=` 显式指定；库名经 `{{PUBLIC_DB}}` / `{{ADMIN_DB}}` 占位符注入；
- **密码不落命令行**：通过 `MYSQL_PWD` 环境变量传给 mysql/mysqldump，`ps` 与 shell history 不可见；
- **有 `--dry-run`**：先看清要执行什么，再决定是否落库。

```bash
# 先干跑一遍确认
DWZ_DB_USER=root DWZ_DB_PASS='密码' ./ops/one_click_migrate.sh \
  --public-db=1_xk7_cn --admin-db=dwz_admin --dry-run

# 确认无误后正式执行
DWZ_DB_USER=root DWZ_DB_PASS='密码' ./ops/one_click_migrate.sh \
  --public-db=1_xk7_cn --admin-db=dwz_admin
```

> ⚠️ 第 2 步会重写哈希并重建唯一索引。脚本已自动备份，但仍建议挑流量低谷执行，
> 并确保跑的时候没有其他进程在写库。

### 后台任务（cron）

PHP 前台的 webhook 投递、静态资源构建均为可选增强，按需启用：

```bash
# 1) Webhook 异步投递队列（每分钟消费一批；也可 --loop 常驻）
php migrations/webhook_worker.php
#    Docker 一键部署无需手动 —— deploy/docker/web/supervisord.conf 里已有常驻
#    webhook-worker 进程，PHP 跳转路径入队后由它投递。

# 2) 构建静态资源（压缩 + 内容哈希版本注入 index.html/api.html/stats.php）
php migrations/build_assets.php

# 3) CI/发布前校验产物是否最新（不写文件，过期则非零退出）
php migrations/build_assets.php --check
```

> 💡 `webhook_queue` 表由 `backend/migrations/php/add_webhook_queue.sql` 创建；未建表时程序会自动退化为同步投递并在 `logs/php_error.log` 告警，功能不中断。

Go 后端的常驻任务（无需手工启用，随 `cmd/server` 启动）新增两项：

| 任务 | 频率 | 说明 |
|------|------|------|
| `scan_violations_deep` | 每 6 小时 | 对存活短链分批抓取目标页正文，关键词命中写入违规审核队列；不自动封禁。游标轮换覆盖全量存量 |
| `cleanup_audit_logs` | 每天 03:45 | 按 `analytics.audit_log_retention_days`（默认 180）清理过期审计日志 |

两项都可在管理台「系统配置 → 运维操作」手动触发，设置页开关由 `system_configs` 下发。

---

## ✅ 端到端验证

```bash
# 全自动：拉起隔离的 Docker Compose 栈 → 等初始化 → 部署自检 → 冒烟断言 → 集成测试 → 拆栈删卷
bash deploy/e2e.sh

# 只对已部署实例执行（需要 admin 密码）
BASE_URL=http://localhost:8088 ADMIN_PASSWORD='你的密码' bash deploy/smoke_test.sh
```

备份健康看板（P2-3）：监控页的「备份与恢复演练」卡片读取部署约定的备份目录与演练状态文件，展示最近备份时间/大小/数量与最近一次恢复演练结果，缺失、过期或演练失败时给出告警。相关配置在 `backend/configs/config.yaml` 的 `backup` 段：`dir`（默认 `/www/server/dwz-admin/backups`）、`drill_status_file`（默认 `<dir>/restore_drill.json`）、`max_age_hours`（默认 48）、`drill_max_age_days`（默认 30）。演练状态文件由 `deploy/restore.sh --check` 自动写出，无需手工维护；接口只返回派生事实，**不会** 返回备份目录的绝对路径。备份目录不在 backend 容器内时卡片会显示「备份目录不存在或不可读」，此时按需挂载该目录或调整 `backup.dir`。

部署自检（`deploy/selfcheck.sh`）：在运行中的部署目录执行 `bash deploy/selfcheck.sh`，检查容器/健康状态、`/health` 与 `/admin/`、`/member/`、安全响应头（HTTPS 才发 HSTS）、CSP 无 `unsafe-inline`（`style-src` 仅带品牌页样式 hash、`script-src 'self'`、`object-src 'none'`）、API `Cache-Control: no-store`、关键迁移与列、Redis PING、PHP `config.php` 的 `member_secret` / `$redis_*`、SMTP、备份目录与最近备份时间、恢复演练状态文件；输出 PASS/WARN/FAIL（WARN 如未配置 SMTP、尚无备份、未补 `$redis_host` 不阻断；FAIL 退出码 1）。

冒烟覆盖（39 项）：健康检查、登录与 HttpOnly Cookie、`/auth/me`、权限种子、建链、Go/PHP 双路径跳转（含 `/r/:code`）、深度扫描与审计清理任务、统计 CSV 导出（含 BOM）、手动验证邮箱路由、首页、SPA 入口 `Cache-Control: no-cache`、安全响应头齐全、HTTP 不发送 HSTS、API `no-store` 与 nginx 请求编号、CSP 无 `unsafe-inline`（`style-src` 仅带品牌页样式 hash、`script-src 'self'`、`object-src 'none'`）。`deploy/e2e.sh` 还会运行 `deploy/selfcheck.sh` 与两套 HTTP 级集成测试：`tests/integration/f1_f4_test.py`（61 项）经 nginx + PHP + Go 验证游客短链认领令牌、密码短链解锁跳转、全新部署 Webhook 建表列与内网目标拦截、同秒登录不被会话水位线误杀、反代下 Cookie 的 Secure 判定、CSV 导出防公式注入、API Key/Webhook 更新类操作的权限粒度、生效时间（403）与最大访问次数/一次性（410，双路径共享原子计数、清除恢复、参数校验）；`tests/integration/php_entry_test.py`（130 项）直接打 PHP 前台五个入口（`member.php` / `api.php` / `batch.php` / `do.php` / `report.php`），覆盖会话 Cookie 属性、CSRF 与限流、注册/登录/改密/改邮箱/注销、游客认领令牌只随首次创建返回且仅以哈希落库、密码短链双路径解锁与 Cookie 互通、过期/禁用/删除双路径一致（统一 410）、批量去重与超限报错、注销联动停用短链并即时失效跳转缓存、违法举报校验/入库/去重/蜜罐/限流及管理端可见、PHP 与 Go 错误页展示与响应头一致的请求编号、PHP `api.php` 建链的生效时间/最大访问次数落库与双路径执行。test-gate 里另有一道 `deploy/ci_migrate_drill.sh`：起空库跑**真实的** `cmd/migrate`（顺序由迁移注册表决定，不是写死的手工 import），再断言那些「顺序错了就会被静默跳过」的列与权限点确实存在。`deploy/e2e.sh` 使用独立项目名与端口（默认 18088），不影响正在运行的实例。

浏览器回归在 `tests/ui/browser_regression.py`（112 项，Playwright + mock API，覆盖管理台、会员端、暗色主题、监控版本与更新卡、用户/域名/注册用户/系统配置/统计/监控与角色/API Key/Webhook/审计/短链/违规审查移动端卡片、无障碍基础断言，**axe 无障碍扫描**（P3-4），以及**在收紧后的 CSP 响应头下**跑完整流程并断言零 style/script 违规）：

```bash
cd frontend && npm ci && npm run build && cd ..
python3 -m pip install playwright && python3 -m playwright install chromium
python3 tests/ui/browser_regression.py
```

### 无障碍（axe）与 Lighthouse 门禁（P3-4）

**axe**：`browser_regression.py` 末尾的「axe 无障碍扫描」段落对管理台（登录 / 仪表盘 / 短链列表 / 注册用户 / 系统配置 / 系统监控）与会员端（登录 / 概览 / 账户设置）共 11 个页面状态（含暗色模式）注入 `axe-core` 并断言 **critical + serious 违规节点为 0**。`axe-core` 来自 `frontend` 的 devDependency（`frontend/node_modules/axe-core/axe.min.js`，随 `package-lock.json` 锁版本），**不依赖外网 CDN**；注入走 `page.evaluate`（不是 `add_script_tag`），因此不会在严格 CSP 下产生一条内联脚本违规。豁免清单 `AXE_EXEMPTIONS` 为空且只允许 moderate/minor 级别，登记时必须写「原因 + 数量上限」，超出上限同样判失败。

**Lighthouse**：`tests/lighthouse/quality-gate.mjs` 对构建产物（`frontend/dist`）起本地静态服务（`tests/lighthouse/static-server.mjs`，与浏览器回归同一套 SPA 路由语义、API 路径一律 401 而不是回落 index.html），用 `lighthouse` 检查管理台登录页 / 管理台仪表盘 / 会员端登录页：

| 类别 | 阈值 | 性质 |
|------|------|------|
| `accessibility` | ≥ 95 | 硬门禁（与 P3-3/P3-4 直接相关） |
| `best-practices` | ≥ 93 | 硬门禁 |
| `performance` | ≥ 70 | 观察阈值：静态站点，只防断崖式劣化，不卡 90+ |
| `seo` | ≥ 80 | 观察阈值 |

```bash
cd frontend && npm run build && cd ..
cd tests/lighthouse && npm ci && cd ../..
# CHROME_PATH 不设时会自动探测（Playwright 预装目录 → PATH 上的 chrome/chromium）
CHROME_PATH=/usr/bin/chromium node tests/lighthouse/quality-gate.mjs
# 可选：LH_REPORT_DIR=/tmp/lh LH_SUMMARY_FILE=/tmp/lh-summary.json 落盘完整报告与摘要
# 可选：LH_MIN_ACCESSIBILITY=98 覆盖阈值；LH_REPORT_DIR 之外的变量见脚本头部注释
```

门禁跑在**真实浏览器**里，不是静态检查：本轮它抓到并修掉的问题包括 Element Plus 的 `:root` 默认调色板盖回设计令牌（运行时按钮取到 `#409eff`、白字对比度只有 2.78:1，管理台 `--el-color-primary` 明明写了 `var(--dwz-petrol)`）、会员端登录页整页没有 `<main>` 地标、登录页页脚 10px 说明文字用 `#9cb1b6`（2.2:1）。

> 环境缺 Node 依赖或缺 Chromium 时，`quality-gate.mjs` 以 **exit 2** 退出并打印该装什么 —— 它不会「静默通过」。两个 CI 平台都把这一步排成独立 job/stage，所以缺环境是红灯而不是绿。

**真实后端 Playwright E2E**（`tests/e2e/real_backend_e2e.py`，26 项）：与上面两份 mock/静态回归不同，这份跑在**真实运行的 Compose 栈**上（nginx + PHP + Go + MySQL + Redis），`BASE_URL` 指向它即可：

```bash
BASE_URL=http://localhost:18088 ADMIN_PASSWORD=<管理员密码> \
  python3 tests/e2e/real_backend_e2e.py
# 已内置在 deploy/e2e.sh 末尾（真栈起好后自动跑）；要跳过设 E2E_SKIP_BROWSER=1
```

覆盖：管理台登录 → 创建短链 → 列表可见 → 短链跳转生效（真跟一次 302）→ 收紧后 CSP/安全响应头在位 → 会员注册/登录 → 会员中心概览 → 创建短链 → 数据中心（空数据不崩）→ 账户设置 → 退出再登录 → 举报提交拿到查询编号并自查状态 → 全程零未预期控制台错误。用户名/邮箱/目标 URL 都带时间戳 + 随机后缀，可重复运行。它在本轮真实抓到一个**只有接真后端才暴露**的缺陷：`/member/api/overview` 在会员还没有点击数据时把 `trend`/`top`/… 序列化成 `null`（Go 的 nil 切片），会员端数据中心 `overview.trend.length` 直接 TypeError 白屏 —— 已在 `backend/internal/service/member_api.go` 的构造点初始化成空切片，并补 `TestMemberOverviewEmptyFieldsAreArraysNotNull` 锁住 JSON 形状。

CSP 已收紧为 `style-src 'self' 'sha256-<assets/brand.css 的哈希>'`（无 `unsafe-inline`）：品牌页（短链错误页 / 密码页 / 举报结果页 / 404）的样式统一来自 `assets/brand.css`，Go 侧 `go:embed` 同一份文本、PHP 侧 `brand_page_css()` 读取同一文件、nginx 以该内容 sha256 作唯一内联白名单；管理台与会员中心不做内联样式（Vue/Element Plus 的动态尺寸走 CSSOM，不受 CSP 限制）。改 `assets/brand.css` 后运行 `php migrations/build_assets.php` 同步 Go 副本，并同步 `deploy/docker/web/nginx.conf` 的 hash（Go/PHP 两侧测试会拦住漂移）。

---

## 🔐 短链去重作用域（url_hash）

`url_hash` 存的是 `MD5(long_url + 0x1F + scope_key)`，唯一索引语义为「**同一 owner 作用域内唯一**」，而非「URL 全局唯一」：

| scope_key | 含义 | 去重行为 |
|---|---|---|
| `w:0` | 匿名请求 / 历史遗留数据 | 沿用旧的全局语义，同一 URL 只保留一条 |
| `m:<member_id>` | 会员创建的短链 | 同一会员内同一 URL 复用一条；**不同会员各自独立**，可分别设置有效期与访问密码 |

对比改造前（裸 `MD5(url)` 全局唯一）：

- ✅ 同一 URL 可以按会员分别建链，会员各自管自己的有效期/密码；
- ✅ 业务键带上作用域后，哈希空间被区分，不同 URL 不会再因 MD5 碰撞而互相阻塞；
- ✅ 匿名路径行为不变，线上已有数据语义平滑。

> ⚠️ PHP (`includes/function.php` 的 `url_scope_hash()`)、Go (`urlHash()`) 与 SQL (`MD5(CONCAT(url, 0x1F, scope))`) 三处实现必须保持一致，否则同一条短链在两条跳转路径上会落到不同行。迁移脚本 `backend/migrations/php/scope_url_hash.sql` 负责把历史行重写为同一口径。

---

## 🏷️ 版本与升级

本项目按 [SemVer](https://semver.org/lang/zh-CN/) 用 git tag 发布，**`master` 不是发布渠道**：
它随时可能包含未走完验证的中间提交，而数据库迁移是向前不可逆的。

| 你想要的 | 应该做什么 |
|---|---|
| 生产部署 | `git clone --branch vX.Y.Z`，或已有仓库 `git fetch --tags && git checkout vX.Y.Z` |
| 跟进修复 | 只跟随**已发布的 tag**，升级前读 [CHANGELOG.md](CHANGELOG.md) 对应条目 |
| 开发/贡献 | 基于 `master`，PR 里说明验证方式 |

升级三步（顺序不能颠倒，迁移必须先于重启）：

```bash
git fetch --tags && git checkout v1.2.0
bash ops/one_click_migrate.sh --dry-run   # 先看会执行什么，不落库
bash ops/one_click_migrate.sh             # 迁移自带 GET_LOCK 串行保护，可与在线服务共存
```

想逐条核对每个迁移文件的状态，用迁移二进制（配置读 `backend/configs/config.yaml`）：

```bash
cd backend && go build -o migrate ./cmd/migrate && ./migrate -status
```

- 迁移是**幂等且只向前**的：升级不需要 dump/restore，但**降级不被支持** —— 打了新迁移的库不要退回旧 tag 运行。
- 本轮升级注意（v1.2.0）：先运行 `backend/cmd/migrate` 落 `add_violation_feedback.sql`（`violation_reviews` 新增 `ticket` / `feedback_result` / `feedback_note` / `feedback_at` / `notify_status` / `notify_at` / `notify_error` 列与 `uniq_ticket` 唯一索引），再重启服务并同步静态资源；自定义 nginx 需同步收紧后的 CSP（移除 `style-src 'unsafe-inline'`，仅在白名单放行与 `assets/brand.css` 内容一致的 sha256，并加 `object-src 'none'`）、代理新增的 `report.php?ticket=` 查询入口与 `POST /admin/api/short-urls/qrcodes` / `POST /member/api/links/qrcodes` 等接口，并同步 `assets/brand.min.css` / `assets/stats.min.css` 与改写后的管理台 / 会员中心模板；监控页备份与恢复演练卡读取 `backup.dir` / `backup.drill_status_file` / `backup.max_age_hours` / `backup.drill_max_age_days`（默认 `/www/server/dwz-admin/backups` 与 `<备份目录>/restore_drill.json`，由 `bash deploy/restore.sh --check` 写入），升级后可运行 `bash deploy/selfcheck.sh` 核对（关键迁移 11 项 / 关键列 17 项）。
- 历史版本注意（v1.1.6）：先运行 `backend/cmd/migrate` 落 `php/add_member_security.sql`（`members` 新增 `totp_secret` / `totp_enabled` / `totp_recovery_codes` / `totp_enabled_at`，新增 `member_sessions` 表），再重启 Go 服务；升级后旧会员令牌仍可用至过期或下次登录，建议会员在「账户设置 → 两步验证」重新打开安全设置。两步验证密钥使用共享的 `jwt.member_secret` / PHP `$member_secret` 加密存储（PHP 侧需要 openssl 扩展，官方 PHP 镜像已内置）。
- 历史版本注意（v1.1.5）：先运行 `backend/cmd/migrate` 落 `add_link_limits.sql`（`short_urls` 新增 `start_at`、`max_visits`、`visit_count` 列）；旧短链默认立即生效、不限次数。新增/编辑接口支持 `start_at`（`YYYY-MM-DD HH:MM:SS` 或 RFC3339）与 `max_visits`（1–1000000；更新时 `max_visits=0` 清除上限、`start_at=""` 清除生效时间）；PHP `api.php` 单条建链支持这两个字段，`batch.php` 批量与导入暂不支持。
- 历史版本注意（v1.1.4）：无新增数据库迁移；新增 `deploy/selfcheck.sh`（排查可运行 `bash deploy/selfcheck.sh`）；新增监控更新检查接口 `GET /admin/api/monitor/update-check`（后端访问 GitHub Releases，缓存 6 小时，可用 `DWZ_UPDATE_REPO` 覆盖仓库，不自动升级）；错误页与 API 错误提示开始展示请求编号（nginx 自动注入，自定义反代请透传 `X-Request-ID` 并保留 `$request_id` 语义）；HSTS 仅在 HTTPS 响应输出，自定义反代若需 HSTS 请按协议条件添加；不可逆操作确认框改为统一危险样式（无接口变化）；隐私政策补充日志留存期限（点击 90 天 / 审计 180 天，可配置）。
- 历史版本注意（v1.1.3）：先运行 `backend/cmd/migrate` 落 `add_violation_report_fields.sql`（违规审核表新增 `uid`/`detail`/`contact` 列与索引）；新增 `report.php` / `openapi.json`，源码部署请同步这两个文件（`deploy.sh` 已按清单自动带上）；内置 nginx 增加 `report.php` 路由、SPA 入口 `no-cache` 与 `Cross-Origin-Opener-Policy` / `X-Permitted-Cross-Domain-Policies` 响应头，自定义反代请同步。禁用/已删除短链的 PHP 跳转由 404 改为 410 +「这个短链已被停用」，与 Go 路径一致。
- 历史版本注意（v1.1.2）：无新增数据库迁移；若希望会员在 PHP 入口注销账号时立即清掉 Go 侧跳转缓存，请在 PHP `config.php` 补 `$redis_host` / `$redis_port` / `$redis_password`（一键部署新生成的 config.php 已自动写入；旧配置未补时缓存最长仍按 1 小时 TTL 过期）。内置 nginx 的 `Referrer-Policy` 改为按路径映射，自定义反代请同步 `/r/:code` 与 `/do.php` 的 `no-referrer`。
- 历史版本注意（v1.1.1）：先运行 `backend/cmd/migrate` 落 `add_guest_claim_token` / `fix_webhook_secret_column` / `add_api_key_webhook_update_permissions` 等迁移，再重启 Go 服务；`/r/:code` 入口需要内置 nginx 的新配置（自定义反代请同步代理该路径）；旧版本地已生成的游客短链没有认领令牌，将不再支持认领。
- 历史版本注意（v1.1.0）：源码部署必须配置 `jwt.member_secret`（空值会拒绝启动）；管理台登录改为 Cookie 会话，升级后需重新登录一次。
- 备份请在升级前单独做一次：`bash deploy/backup.sh`，恢复演练脚本 `deploy/restore.sh`。
- 安全修复**只随 tag 发布**。如果你在用旧版本而无法升级，请通过 [SECURITY.md](SECURITY.md) 的渠道联系，说明你受影响的版本号。

### 发布流程（维护者）

发布动作收在一条脚本里 `deploy/release.sh`，**本地与 CI 共用同一份判断**
（GitHub Actions `.github/workflows/release.yml` 只负责触发与凭据）：

```bash
# 1) 先干跑：只打印计划与校验结果，不产生任何外部写入
bash deploy/release.sh --dry-run
# 2) 确认无误再正式执行（创建/更新 GitHub Release）
bash deploy/release.sh
```

脚本做四件事，任一失败即非零退出：

| 步骤 | 校验内容 |
|---|---|
| 版本一致性 | `frontend/package.json` == `openapi.json` 的 `info.version` == `CHANGELOG.md` 对应版本段落；tag（`vX.Y.Z`）与版本号一致，且必须是 **annotated tag**（`git tag -a`） |
| 三远端一致性 | `cnb` / `github` / `gitee` 三个远端的 `master`、annotated tag 对象、`^{}` 解引用 commit 逐一对齐 |
| CI 汇总 | GitHub Actions（`gh run list`）与 CNB（`cnb build get-build-logs`）该 commit 的构建状态；**工具或远端不可用时明确标注跳过原因**，不静默当成功 |
| GitHub Release | 用 `gh release create --notes-file` 创建，说明取自 `CHANGELOG.md` 对应版本段落；已存在则 `edit`（不重复创建） |

常用开关：

| 参数 | 作用 |
|---|---|
| `--dry-run` | 只打印计划与校验结果，不写外部状态；没有 `gh` 时也能量计划 |
| `--tag=vX.Y.Z` | 指定 tag（默认 `v<frontend/package.json version>`） |
| `--local-only` | 只做本地校验（版本号 / CHANGELOG 段落 / 本地 tag），不联网 |
| `--skip-ci` / `--skip-release` | 分别跳过 CI 汇总 / Release 动作（离线演练用） |
| `--strict` | 把"跳过项"（远端未配置、工具缺失）也算失败，CI 上可打开 |
| `--print-notes=vX.Y.Z` | 只把该版本的 CHANGELOG 段落打到 stdout（CI 提取发布说明用） |

远端解析：按 `git remote -v` 的 URL 域名自动识别（`cnb.cool` / `github.com` /
`gitee.com`），也可用 `DWZ_REMOTE_CNB` / `DWZ_REMOTE_GITHUB` / `DWZ_REMOTE_GITEE`
覆盖成远端名或仓库 URL。**脚本不含任何硬编码令牌**：GitHub 侧走 `gh` 自身的
凭据（`GH_TOKEN` 或 `gh auth login`），CNB 侧走 `cnb` CLI 的登录态，git 侧走
git 自身的凭据。

演练（不联网、用临时裸仓库 + 假 `gh` 覆盖 31 项断言）：

```bash
bash deploy/release_drill.sh
```

正式发一版的顺序：

```bash
# 1) 先把版本号与 CHANGELOG 段落改好（package.json / openapi.json / CHANGELOG.md）
# 2) 打 annotated tag 并推到三个远端
git tag -a v1.1.7 -m "release v1.1.7"
git push cnb v1.1.7 && git push github v1.1.7 && git push gitee v1.1.7
# 3) 干跑确认三远端一致 → 正式执行（或让 CI 的 release.yml 自动做）
bash deploy/release.sh --dry-run && bash deploy/release.sh
```

> tag `v*` 推送到 GitHub 后，`.github/workflows/release.yml` 会自动重跑同一套
> 校验（三远端一致性 + CHANGELOG 提取）并创建/更新 GitHub Release，幂等可重入。
> 想一并核验 cnb / gitee 时，在仓库 Variables 里配 `DWZ_REMOTE_CNB` /
> `DWZ_REMOTE_GITEE`（值为仓库 URL）；不配则打印跳过原因。

---

## 📖 文档

| 文档 | 说明 |
|------|------|
| [📘 API 文档](api.html) | 前台接口完整说明 + 错误码 + curl 示例；机读规范 [openapi.json](openapi.json)（Go 路由 + PHP 前台入口，含请求/响应 schema、鉴权方案与错误模型；CI 校验同步） |
| [🖥️ 项目官网](https://motao123.github.io/dwz-shorturl/) | GitHub Pages 宣传站（由 Actions 自动构建，Vercel 极简浅色设计语言，见 site/DESIGN.md） |

> 面向运营的部署与使用手册、审计与逐批验收记录等内部文档不在本仓库分发。
> 需要安全问题时请走 [SECURITY.md](SECURITY.md) 里的私下披露渠道；版本与变更见 [CHANGELOG.md](CHANGELOG.md)。

---

## 🚦 CI / CD 工作流

### GitHub Actions

| 工作流 | 触发 | 作用 |
|--------|------|------|
| `test-gate.yml` | push `master` / PR | Go vet/单测 + `govulncheck`、`openapi.json` 一致性、PHP 8.2 全量语法、前端单测/构建 + `npm audit` + Playwright 浏览器回归（管理台 + 会员端，含 **axe 无障碍扫描**）、**Lighthouse 质量门禁**（`lighthouse` job）、部署脚本与清单门禁（含发布脚本演练 `deploy/release_drill.sh`） |
| `e2e.yml` | 手动 / 每日夜间 / tag `v*` | 在带 Docker 的 runner 上执行 `deploy/e2e.sh`：整栈启动、冒烟与集成测试，末尾跑**真实后端 Playwright E2E**（`tests/e2e/real_backend_e2e.py`） |
| `release.yml` | tag `v*` 推送 / 手动 | 发布自动化：三远端一致性核验 + 从 CHANGELOG 提取发布说明 + 创建/更新 GitHub Release（`deploy/release.sh`） |
| `pages.yml` | push 到 `site/` 或手动 | 构建宣传站并发布到 GitHub Pages |

> 首次启用：仓库 **Settings → Pages → Source 选择 "GitHub Actions"**，之后每次 push `site/` 目录修改都会自动重新发布。

### CNB 云原生构建

| 流水线 | 触发 | 作用 |
|--------|------|------|
| `dependency-risk-check` | PR | **增量**依赖风险门禁：只拦本次 PR 新引入的 High/Critical 漏洞与高风险 License，存量告警不阻断 |
| `test-gate` | PR / push `master` | Go / PHP / 前端单测与构建、部署脚本与清单门禁，以及 P3-4 的**浏览器回归（含 axe）**与 **Lighthouse 质量门禁**两个独立 stage |

> P3-4 新增的两个 stage 用 Playwright 官方镜像（`mcr.microsoft.com/playwright/python` 与 `.../playwright`），**镜像自带版本匹配的 Chromium**，不在 CI 里现装浏览器。注意 Python 版镜像**不含** Python `playwright` 包（官方文档明说包要单独装），所以该 stage 会先 `pip install playwright==1.63.0`（与镜像标签同版本，版本不一致会找不到对应 revision 的浏览器），再自检「包能导入 + Chromium 存在」才跑回归。CNB 的 test-gate 流水线里 Go/PHP/前端/回归/Lighthouse 各 stage 共享同一份工作区，所以浏览器回归与 Lighthouse 直接复用前端 stage 产出的 `frontend/dist`（以及前端 stage `npm ci` 装好的 `axe-core`）。

配套机制：

- **依赖自动升级** `.github/dependabot.yml`：每周对 Go / npm minor+patch 分组提 PR（major 需人工评估）；
- **仓库级扫描降噪** `.scanignore` + `.cnb/security/code_scan_config.yml`：排除第三方代码、构建产物、示例配置等确定无攻击面路径。

> 降噪范围见 `.scanignore` 与 `.cnb/security/code_scan_config.yml` 内的注释；
> 存量告警如何分类、以及"为什么某类告警只记录不阻断"的判断标准见 [SECURITY.md](SECURITY.md)。
> `dependency-risk-check` 对所有分支的 PR 生效（含 `master` 与 `auto/*` 特性分支）。

### 本地自查

提交前先跑一遍，避免 CI 往返：

```bash
# Go：构建 / 静态检查 / 单测
cd backend && go build ./... && go vet ./... && go test ./...

# 前端：构建 / 单测 / 依赖漏洞
cd frontend && npm run build && npm test && npm audit

# PHP：语法检查 + 静态资源产物是否最新
# ⚠️ 顺序很重要：首次需先 build 生成 assets/*.min.css|min.js 与版本号，再 check；
#    只跑 --check 会因为没有产物而失败（这不是代码问题）。
php migrations/build_assets.php          # 首次 / 改动 assets 下的源文件后
php -l api.php && php migrations/build_assets.php --check   # 提交前校验

# 端到端（需要 Docker，自动起栈/拆栈，约 1-2 分钟）
bash deploy/e2e.sh

# 辅助工具
cd backend && go run ./cmd/genkeys      # 生成 PHP/Go 共享 member_secret
cd backend && go run ./cmd/openapi > ../openapi.json   # 生成 OpenAPI（Go 路由 + PHP 前台入口 + 由 handler/model 结构体推出的 schema），改动路由/结构体/版本后需重跑
```

> 单测覆盖：统计参数与点击计数、短链批量下标对齐、迁移注册表契约、GeoIP/SSRF/限流、分区维护；
> 前端覆盖列表页 composable（分页筛选/批量操作/竞态防护）。

---

## 🤝 参与贡献

- 🐛 提 Bug：打开 [Issues](https://github.com/motao123/dwz-shorturl/issues)
- 💡 提需求：说明业务场景 + 期望效果
- 🔀 提交代码：Fork → 分支 → PR，遵循既有代码风格
- ✅ 提交前自检：跑通上面的 [本地自查](#本地自查) 命令，PR 描述里说明验证方式
- 📚 改动约定：架构/迁移/分区等机制性变更，请同步更新 README 与 [CHANGELOG.md](CHANGELOG.md)

---

## 📄 许可证

[MIT License](LICENSE) · 作者：**陌涛**

使用与转载请保留署名与项目说明。生产部署请使用强密码并妥善保管数据库凭据：管理台密码由 `ADMIN_PASSWORD`（Docker）或 `setup.php` 交互输入设置，**基线 schema 不预置任何默认口令**；忘记时用 `RESET_ADMIN_PASSWORD=1` 重启 init 容器，或运行 `go run ./cmd/createadmin -reset` 重置。

<div align="center">

**⭐ 如果这个项目帮到了你，欢迎 Star 支持！**

</div>
