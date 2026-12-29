# 开发与运维贡献指南

面向二次开发、测试与自建部署维护者。普通用户使用说明见 [README.md](README.md)，设计基线见 [DESIGN.md](DESIGN.md)，安全报告流程见 [SECURITY.md](SECURITY.md)。

## 架构速览

| 层 | 目录 | 说明 |
| --- | --- | --- |
| 公网前台（Go 单栈） | `backend/internal/handler/legacy_*.go`（历史 URL：`api.php`/`batch.php`/`member.php`/`report.php`/`do.php`/`index.php`/`sitemap.php`/`rum.php`/`stats.php`） | 短链创建/跳转/举报/会员会话/2FA/首页 SEO 渲染（内嵌 `web_index.html`，读 `system_configs` 动态替换）；v1.29 起 PHP 运行时已移除，历史 URL 保持兼容 |
| 核心服务（Go 1.26.12） | `backend/` | Gin + GORM + Redis；公开 API、会员 API、管理 API、跳转 `/r/:code`、定时任务、Webhook、备份状态读取；`cmd/migrate` 统一执行 MySQL 迁移（含 Go 原生 `legacy_schema`），`cmd/initdb` 负责一键初始化 |
| 管理台 / 会员中心（Vue 3） | `frontend/` | 管理台入口 `index.html`（`/admin/`），会员中心入口 `member.html`（`/member/`）；路由级懒加载，Element Plus 按需分包 |
| 部署 | `docker-compose.yml`（源码构建）、`docker-compose.deploy.yml`（GHCR 预构建镜像）、`deploy/` | 单库 compose 含 mysql/redis/init/backend/frontend（纯 Nginx）与每日自动备份 `backup`；宝塔/裸机见 README |
| CI | `.github/workflows/`、`.cnb.yml` | test-gate（Go/前端/浏览器回归/Lighthouse/部署脚本/Python SDK）、e2e（全栈 Compose；PR 命中路径、夜间、发布门禁）、release-pipeline（tag → E2E → GHCR 三镜像 → GitHub Release 串行）；发布见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)，运维见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) |

## 本地开发

```bash
# 后端（需要本地 MySQL 8 + Redis；配置 backend/configs/config.yaml）
cd backend
cp configs/config.example.yaml configs/config.yaml   # 填 database/public_db/redis/jwt
go run ./cmd/genkeys                                  # 生成 jwt.secret / jwt.member_secret
go run ./cmd/migrate -all -same-db                    # 单库初始化；分库去掉 -same-db
go run ./cmd/server                                   # :8080

# 前端（Vite dev server，代理 /admin/api 到 :8080）
cd frontend
npm ci
npm run dev                                           # http://localhost:5173

# 最省事：直接起完整栈（Docker）
cp .env.example .env                                  # 填 4 个必填项
docker compose -f docker-compose.deploy.yml up -d
docker compose -f docker-compose.deploy.yml logs init
```

公网前台（`/`、历史 `.php` 入口、`/member/`、`/api.html`）在 Docker Web 镜像内由 Nginx 托管静态文件并反代到 Go 后端提供（无 PHP）；本地调试 Go 后端 + Vite 即可覆盖全部入口，首页模板改动后执行 `node ops/build_assets.mjs` 同步 Go 内嵌副本。

## 测试矩阵

| 范围 | 命令 | 说明 |
| --- | --- | --- |
| Go | `cd backend && go vet ./... && go test ./...` | 含邮件超时/队列、会员安全、路由与迁移测试 |
| 前端单测/类型 | `cd frontend && npm test && npm run build` | `vue-tsc --noEmit` 包含在 build 内 |
| 浏览器回归 | `npm run build && python3 tests/ui/browser_regression.py` | mock API + 真实浏览器；覆盖桌面 1440/1280/2560、平板 850、移动 390，含 axe 无障碍与 CSP 检查 |
| 静态资源/模板 | `node ops/build_assets.mjs --check` | 校验 `assets/*.min.*`、品牌 CSS 与 Go 内嵌首页模板 `web_index.html` 未漂移 |
| 首屏体积/契约 | `node ops/check_version_sync.mjs`、`node ops/check_api_docs.mjs`、`node ops/check_bundle_size.mjs` | 版本同源、`api.html`↔`openapi.json`、会员/管理入口首屏 gzip 预算 |
| 全栈 E2E | `bash deploy/e2e.sh`（需 Docker） | 起隔离 compose，跑自检、smoke、历史前台兼容入口（`php_entry_test.py`）、会员安全、单栈 v129、真实后端 Playwright |
| 迁移/发布演练 | `bash deploy/ci_migrate_drill.sh`、`bash deploy/release_drill.sh` | 迁移幂等/修复、发布脚本 dry-run |
| 压测基线 / 恢复演练（可选） | `E2E_LOAD_TEST=1 E2E_RESTORE_DRILL=1 bash deploy/e2e.sh`（宿主需 `mysql`/`mysqldump`） | 隔离栈上跑 `tests/load/k6_baseline.js`（redirect 30 RPS + home 5 RPS，阈值即门禁）与 `deploy/e2e_restore_drill.sh`（备份→`restore.sh --check`→截断残档防护）；GitHub `e2e.yml` 默认开启（PR 命中高风险路径时自动跑，tag 发布时由 `release-pipeline` 强制先跑；路径见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)） |

新增页面/列表页时请同时在 `tests/ui/browser_regression.py` 补布局断言（至少覆盖桌面 1440 与移动 390；宽表再加 850 与 1280）。

## 版本与发布

完整发布门禁、失败处理、补发与回滚见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)。

1. 升级版本号（单一命令同步 package.json / package-lock 根版本 / README / 回归版本断言 / openapi.json / CHANGELOG 骨架）：
   ```bash
   node ops/bump_version.mjs 1.4.0
   ```
2. 补充 `CHANGELOG.md` 新版本小节与 README 升级提示；`node ops/check_version_sync.mjs` 必须通过。
3. 重新构建前端与测试：`cd frontend && npm run build && npm test`；`node ops/check_bundle_size.mjs`。
4. 提交并打 annotated tag：`git tag -a v1.4.0 -m "v1.4.0：..."`，推送 `master` 与标签到 cnb / github / gitee。
5. 推送 tag 后由 `release-pipeline` 串行执行：`e2e` 通过 → `docker-publish` 构建并推送 `ghcr.io/<owner>/dwz-shorturl-{init,backend,web}:vX.Y.Z`（三个镜像全部成功后推进 `latest`）→ `release` 校验并创建/更新 GitHub Release；任一环失败，后续不执行。`bash deploy/release.sh --dry-run` 可在本地预检；手工补发与回滚见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)。

> 只跟随发布的 tag，不要在 `master` 上直接升级生产库；迁移只向前，升级前先备份。

## 备份、恢复与演练

自托管运维的异地加密备份、监控告警、短信上线、匿名建链治理与故障排障见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md)。

- **Docker 一键部署（推荐）**：`docker-compose.deploy.yml` / `docker-compose.yml` 自带 `backup` 服务（`mysql:8.0` 自带 `mysqldump`），启动后立即备份一次、之后每 24h 备份 `dwz-<时间>.sql.gz` 到 `backup_data` 卷；`BACKUP_KEEP_DAYS`（默认 7）控制保留天数。`init` 把 `backup.dir` 写入 `/backups`，`backend` 只读挂载供监控页展示最近备份时间/大小/数量与告警。
- **源码/宝塔部署**：用 `deploy/backup.sh`（环境变量见脚本头）并配主机 cron：
  ```bash
  # 每日 03:00 备份
  0 3 * * * /www/server/dwz-admin/backup.sh >> /var/log/dwz-backup.log 2>&1
  ```
- **恢复**：`deploy/restore.sh --file /path/xxx.sql.gz`（会先自动备份当前库；`--yes` 跳过交互）；Docker 部署可把备份文件从 `backup_data` 卷拷出后执行。
- **恢复演练**：`deploy/restore.sh --check` 导入临时库比对表数量与关键行数并写 `restore_drill.json`；监控页会显示最近一次演练结果与是否过期（默认 30 天）。演练需具备 CREATE/DROP 权限的账号（业务账号通常没有，使用 root）。
- 监控页备份卡会在最新备份超过 `backup.max_age_hours`（默认 48h）或演练过期时显示告警。

## 布局与样式约定（摘要，详见 DESIGN.md）

- 卡片契约：列表卡片用 `.app-card`（内部 `.app-toolbar` / `.app-table-wrap` / `.app-pager` 自带内边距）；内容卡片必须加 `.app-card--content`（统一内边距）。`.app-page` 最大宽度 1680px 居中。
- 响应式断点（`frontend/src/composables/useResponsive.ts`）：`isCompact ≤1200`（四张宽表切换卡片视图）、`isNarrow ≤1366`（隐藏次要列，必须用 `v-if` 让 Element Plus 重算列宽，禁止 CSS `display:none` 隐藏表格列）、`isTablet ≤992`、`isMobile ≤640`。
- CSP 禁止内联 `style`/`on*`；样式统一写在 `frontend/src/styles/` 或 scoped SCSS，静态品牌页样式由 `node ops/build_assets.mjs` 生成带哈希的压缩资源并同步 Go 内嵌副本（改 `assets/brand.css` 后需同步 nginx CSP hash）。
