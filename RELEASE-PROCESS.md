# 发布流程（v1.34 起）

本文件面向维护者与发布负责人，说明 tag 发布的完整门禁、发布前检查、发布节奏、版本规范、手工补发与回滚。
自托管的备份/恢复、监控告警、短信上线与常见故障命令见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md)；本地开发与测试矩阵见 [CONTRIBUTING.md](CONTRIBUTING.md)。

> **适用范围**：v1.34.0 及之后。v1.34 起，`e2e.yml`、`docker-publish.yml`、`release.yml` 不再各自监听 `push tag`，tag 发布的唯一自动入口是 `release-pipeline.yml`。
>
> **核心原则**：只发布 tag；tag 必须依次通过「整栈 E2E → 镜像发布 → GitHub Release」，任一步失败，后续步骤都不会启动。不要为了赶时间手工绕过门禁。

## 1. 门禁总览

```
PR / push master
  ├─ GitHub test-gate.yml（Go race/staticcheck/govulncheck、前端、浏览器回归、
  │                        Lighthouse、部署脚本与发布脚本演练）
  ├─ CNB .cnb.yml（deploy-gate、test-gate、PR 增量依赖风险检查；不产出镜像/Release）
  └─ GitHub e2e.yml（pull_request 命中 paths 时跑整栈 E2E；另有每日 02:00 定时）

合入 master、版本号与 CHANGELOG 就绪
  └─ git tag -a vX.Y.Z -m "vX.Y.Z：..." && 推送到各远端
        │
        ▼
release-pipeline.yml（唯一自动入口：on.push.tags = v*）
  1. e2e       uses ./.github/workflows/e2e.yml
       └─ 成功
  2. publish   needs: e2e，uses ./.github/workflows/docker-publish.yml
               with: tag=github.ref_name, update_latest=true
       └─ 成功
  3. release   needs: publish，uses ./.github/workflows/release.yml
               with: tag=github.ref_name, publish_release=true
```

对应文件：[.github/workflows/release-pipeline.yml](.github/workflows/release-pipeline.yml)、[.github/workflows/e2e.yml](.github/workflows/e2e.yml)、[.github/workflows/docker-publish.yml](.github/workflows/docker-publish.yml)、[.github/workflows/release.yml](.github/workflows/release.yml)。

### 1.1 各阶段做什么

| 阶段 | 执行内容 | 产出 / 写入 |
| --- | --- | --- |
| `e2e` | `deploy/e2e.sh` 起隔离 Docker Compose 栈（MySQL + Redis + Go + Nginx）；集成套件、真实后端 Playwright、Firefox/WebKit 冒烟、恢复演练（`backup.sh` → `restore.sh --check`）、k6 基线（阈值即门禁） | 无外部产物；失败则整条流水线终止 |
| `publish` | 检出该 tag；多架构（`linux/amd64` + `linux/arm64`）构建并推送 `ghcr.io/<owner>/dwz-shorturl-{init,backend,web}:vX.Y.Z`；三个镜像全部成功后，`promote-latest` 用 `docker buildx imagetools create` 把三个镜像的 `latest` 指向本 tag | GHCR 版本标签；成功后 `latest` 推进；失败则不推进 `latest` |
| `release` | 校验 annotated tag、版本一致性（`frontend/package.json`、`openapi.json`、`CHANGELOG.md`）、三远端一致性（已配置的远端）；用 `deploy/release.sh` 创建或更新 GitHub Release，发布说明取自 CHANGELOG | GitHub Release（幂等：已存在则 edit） |

`e2e` 在 tag 发布时无条件运行，不受路径过滤影响；`e2e.yml` 同时保留 `schedule`（每日 `0 18 * * *` UTC，即 02:00 Asia/Shanghai）和 `workflow_dispatch`。

### 1.2 失败即零产物（准确边界）

| 失败位置 | 镜像版本标签 | `latest` | GitHub Release |
| --- | --- | --- | --- |
| E2E 失败 / 被取消 | 不创建 | 不变 | 不创建 |
| 任一镜像构建失败 | 已成功的镜像可能已推送部分版本标签 | 不变（`promote-latest` 需整个矩阵成功） | 不创建（`needs: publish`） |
| `promote-latest` 失败 | 三个版本标签已存在 | 不变或部分已更新（见下） | 不创建 |
| `release` 失败 | 已存在 | 已指向本 tag | 不创建/不更新（可重跑 failed job） |

- **E2E 失败 = 零镜像、零 Release**：`publish` 与 `release` 都通过 `needs` 依赖前一阶段，不会启动。
- **镜像阶段失败**：`publish` 矩阵 `fail-fast: false`，三个镜像会各自尝试；因此可能留下部分 `:vX.Y.Z` 版本标签。版本标签是幂等的，修复后重跑 `publish` 即可补齐；`latest` 不会被部分成功的镜像单独推进。
- **`promote-latest` 已逐个更新三个镜像的 `latest`**：极端情况下（例如前两个成功、第三个失败）`latest` 可能出现短暂不一致。此时版本标签与 `latest` 都可能处于半完成状态；修复后重跑 `publish`（或手工补发并显式 `update_latest=true`）即可收敛。发布流水线运行期间不要并发执行手工补发（同一 tag 的并发组会串行化，但不要依赖它来"抢跑"）。
- **不要声称"任何失败都绝对零写入"**：准确承诺是「E2E 失败不会产生镜像与 Release」「镜像全部成功前不推进 `latest`」「Release 不会在镜像成功前创建」。发布阶段失败后的残留版本标签属于可重跑、可审计的中间态。

### 1.3 `latest` 语义

- `latest` 不是"最新提交"，而是**最近一次通过完整发布门禁（E2E + 三个镜像全部成功）并由 `promote-latest` 推进的 tag**。
- 发布流水线固定传 `update_latest: true`；手工补发（`workflow_dispatch`）默认 `update_latest: false`，补发旧版本**不会**把 `latest` 回退。
- `latest` 通过 buildx `imagetools` 对三个镜像做 manifest 引用重定向，不重新构建、不改版本标签；`promote-latest` 失败时不会影响已推送的版本标签。
- **仅当 tag 是当前最新版本时**才可手工勾选 `update_latest=true`。把旧 tag 重新走 `release-pipeline`（例如为补发而推旧 tag）会推进 `latest` 甚至回退它——不要这样做，补发请走手工 `docker-publish`。
- 生产环境始终固定版本：Compose 用 `DWZ_IMAGE_TAG=vX.Y.Z`，一键脚本用 `--tag=vX.Y.Z`，Helm 用 `image.tag=vX.Y.Z`。`latest` 只适合试用/非关键环境，**不要用 `latest` 作为回滚手段**。

### 1.4 手工入口与门禁边界

| 入口 | 触发 | 会写什么 | 是否经过 E2E | 用途 |
| --- | --- | --- | --- | --- |
| `release-pipeline` | push tag `v*` | 镜像 + `latest` + Release | 是（串行） | 正常发布，唯一自动入口 |
| `e2e` | `workflow_dispatch` / `schedule` / PR 命中 paths / 被流水线调用 | 无 | — | 手工预检、夜间回归、PR 门禁、发布门禁 |
| `docker-publish` | `workflow_dispatch`（tag 必填） | 指定 tag 的镜像；`latest` 仅当 `update_latest=true` | **否（break-glass）** | 补发镜像、发布阶段失败重跑；执行前必须确认该 tag 的 E2E 已通过并有记录 |
| `release` | `workflow_dispatch`（tag 必填） | **不写外部状态，只演练** | 否 | 发布前演练校验与提取说明 |

- 手工 `docker-publish` 会跳过 E2E，因此它只用于**补发/恢复**，不能替代正常发布；补发前在 Actions 里确认该 tag commit 的 `release-pipeline`/`e2e` 运行结论为成功。
- 手工 `release` **永远不会创建 Release**：它没有 `publish_release` 输入（解析为假），只做校验和 `--print-notes` 演练。真正的 Release 只能由 `release-pipeline` 在镜像成功后创建，或由维护者按第 6 节重跑失败的 `release` 作业 / 本地执行脚本。
- 手工补发会产生与流水线相同的版本标签；如果该 tag 从未通过 E2E，请先手动跑 `e2e` 并在补发记录中注明例外原因。

### 1.5 是否存在绕过路径

- `.cnb.yml` 只有 `**` 的 `pull_request`（deploy-gate / test-gate / dependency-risk-check）与 `master` 的 `push`（deploy-gate / test-gate），以及 `verify/p1p2` 分支的验证流水线；**没有 tag 触发、没有镜像构建/推送、没有 GitHub Release**。CNB 只做门禁，不产出发布物，不构成绕过。
- `.github/workflows/pages.yml` 只在 `master` 的 `site/**` 改动或手动触发时发布宣传站（GitHub Pages），与短链应用镜像/Release 无关。
- 三个子工作流（e2e / docker-publish / release）的 `push.tags` 已全部删除；新增流水线时也不要再给它们加回 tag 触发。唯一例外是已在上表明确说明的手工 `workflow_dispatch` 入口。

## 2. PR 门禁与 E2E 路径

`e2e.yml` 的 `pull_request.paths` 覆盖高风险改动（与 `.github/workflows/e2e.yml` 保持一致）：

| 路径 | 覆盖原因 |
| --- | --- |
| `backend/**` | Go 服务、迁移、鉴权、跳转、队列 |
| `frontend/**` | 管理台/会员端源码、`frontend/nginx.conf`、构建配置 |
| `assets/**`、`*.html`、`openapi.json` | Web 镜像打包的静态页、品牌资源与 API 契约 |
| `deploy/**` | `deploy/e2e*.sh`、`deploy/docker/**`、备份/恢复脚本、compose、演练脚本等（也包含 Helm/Prometheus 配置，宁可多跑） |
| `docker-compose*.yml` | 整栈编排 |
| `tests/integration/**`、`tests/e2e/**`、`tests/load/**` | E2E 实际执行的测试与 k6 基线 |
| `.github/workflows/e2e.yml`、`.github/workflows/release-pipeline.yml` | 门禁/流水线自身的修改 |

注意事项：

- GitHub 的 `paths` 是"任一改动文件命中即触发"；纯文档/站点改动（如 README、`site/**`、本文件）不会触发 PR E2E，这是有意的成本控制。**维护者仍需判断风险**：涉及运行时的改动若未命中任何 path，应先手动触发 `e2e`（或补充 path 过滤）再合入。
- PR 上反复推送会取消同 PR 的旧 E2E（`cancel-in-progress` 仅对 `pull_request` 为真）；tag 发布、定时与手动运行一律排队不取消，发布门禁的 E2E 必须完整跑完。
- PR 的 E2E 不是每个 PR 的 required check；合并前请确认命中路径的 PR 已绿，或已手动跑过 E2E。
- 夜间定时 E2E 是兜底回归，不替代发布时 E2E。

## 3. 发布前检查

发布责任人应在打 tag 前逐项确认：

### 3.1 版本与文档

- [ ] 用脚本升级版本号（`node ops/bump_version.mjs X.Y.Z`），同步 `frontend/package.json`、`frontend/package-lock.json` 根版本、`openapi.json`、回归版本断言、`CHANGELOG.md` 骨架等；按 [CONTRIBUTING.md](CONTRIBUTING.md) 补充 CHANGELOG 段落与 README 升级提示。
- [ ] `node ops/check_version_sync.mjs` 通过；`cd frontend && npm run build && npm test`、`node ops/check_bundle_size.mjs` 通过。
- [ ] `bash deploy/release.sh --local-only --dry-run` 通过（本地版本 / CHANGELOG 段落 / tag 自洽）。
- [ ] 目标 tag 必须形如 `vX.Y.Z`，且与 `frontend/package.json` 的版本号完全一致（`v${version}`）；`CHANGELOG.md` 存在 `## vX.Y.Z — YYYY-MM-DD` 段落；`openapi.json` 的 `info.version` 一致。
- [ ] 若本次改动涉及 API/行为，README/README.en、`api.html` / `api.en.html`、OpenAPI 等已同步（由对应 PR 完成）。

### 3.2 迁移与升级测试

- [ ] 新增迁移挂在正确的锚点上（`-- migrate: after ...`），且幂等；`cmd/migrate` 的注册表顺序测试通过。
- [ ] **全新库**与**从上一个发布版本升级**两条路径都测过：在隔离/预发环境用上一个 tag 的备份升级到候选版本，确认 `init` / `cmd/migrate` 日志无错误、迁移数量符合预期、页面与核心流程正常。
- [ ] 不要修改已发布的迁移文件；修复只能新增迁移或恢复备份（见第 7 节）。历史教训：v1.31.1、v1.32.1 都是全新库迁移顺序问题导致 E2E 无法启动，现已由 PR E2E（`backend/**` 命中）+ tag 门禁覆盖。
- [ ] v1.34 的 `add_v134_sms_hardening.sql` 会为 `members.phone` 增加唯一约束；升级前必须按 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) 的「短信上线清单」检查并人工清理重复手机号，否则迁移会在建唯一索引处失败。迁移不会自动删除/修改账号数据。
- [ ] 升级前已备份并验证可恢复（见 3.3）。

### 3.3 备份与回滚预案

- [ ] 升级前已完成一次数据库备份，放在**独立于待升级主机/磁盘**的位置（或至少已同步到异地），并确认 `BACKUP_ENCRYPTION_KEY` 可用（加密备份）与 `.sha256` 校验通过。
- [ ] 最近一次恢复演练通过（`deploy/restore.sh --check`），或明确知道如何做恢复演练；恢复步骤见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md)。
- [ ] 记录当前生产镜像 tag、配置变更与回滚步骤；如本次启用短信，先完成 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) 的短信上线清单。
- [ ] 确认监控告警接收人可达（Prometheus/Alertmanager 由运维自建，见运维手册），不要在没有任何告警通知的情况下发布。

### 3.4 门禁与 tag 推送

- [ ] 目标 commit 上 GitHub `test-gate`、CNB `deploy-gate`/`test-gate`、PR E2E（或手动 E2E）均为绿。
- [ ] 目标 tag 指向 `master` 顶端；annotated tag（`git tag -a`），不要轻量 tag。
- [ ] 若配置了 `DWZ_REMOTE_CNB` / `DWZ_REMOTE_GITEE`，三个远端的 `master`、tag 对象、解引用 commit 必须一致；先在本地跑 `bash deploy/release.sh --dry-run` 核对（需 `gh` 凭据与各远端访问权限）。未配置的远端会被明确标注跳过；当前工作流未加 `--strict`，跳过不会让 `release` 失败，但也不能当作"三端一致"的证据。
- [ ] 推送 tag 到 GitHub 后，在 Actions 观察 `release-pipeline` 串行完成；期间不要手工补发同一 tag。

```bash
# 示例：打完 tag 后把 master 与 tag 推到三个远端（远端名按本地实际配置）
git checkout master
git pull --ff-only
git tag -a vX.Y.Z -m "vX.Y.Z：变更摘要"
git push github master vX.Y.Z
git push cnb master vX.Y.Z
git push gitee master vX.Y.Z
```

> 推送顺序不影响门禁：只有 GitHub 上的 tag push 会触发 `release-pipeline`。若任一远端 tag 或 commit 不一致，`release` 阶段的三远端校验会失败（不创建 Release），镜像可能已经推送——届时按第 6 节处理，而不是删 tag 硬重来。

## 4. 发布列车与补丁节奏（建议做法）

以下是建议的维护节奏，具体排期由维护者确定；关键不是日期，而是"不绕过门禁、不制造废弃版本"。

- **发布列车**：固定节奏（建议每周或每两周一次）集中发布已合入并过门禁的变更；发车前按第 3 节检查，一次只发一个版本。不要每天零散打 tag。
- **补丁版本**：仅用于生产缺陷/安全修复，范围最小化（例如只改迁移锚点或一条断言）；仍必须走完整 E2E 门禁，版本号递增 patch，例如 `v1.34.0` → `v1.34.1`。v1.31.1 / v1.32.1 就是迁移顺序修复的补丁范例。
- **不移动、不复用已推送的 tag**：版本标签、annotated tag 对象、三远端一致性和 Release 幂等都建立在"tag 不可变"之上。发布失败时优先修复并递增 patch，而不是 `git tag -f` 重推同一版本。
- **废弃版本**：如果某个 tag 已推送但确认不应发布，不要静默删除；在 CHANGELOG / Release 中说明原因与替代版本，并确保 `latest` 与文档指向正确版本。v1.34 起 E2E 失败不会再产出镜像/Release，从源头减少废弃版本。
- **发布冻结**：发布列车发车前，`master` 只合入已通过 PR 门禁且经评审的变更；发布窗口内不合并高风险迁移/依赖升级。
- **补发节奏**：补发镜像/Release 属于例外操作，不是常规发布路径；补发后按 6.2 记录原因与对应 E2E 证据。

## 5. 版本与 tag 规范

- 版本号遵循 SemVer（`MAJOR.MINOR.PATCH`），tag 为 `v` + 版本号（如 `v1.34.0`）；必须与 `frontend/package.json` 的 `version`、`openapi.json` 的 `info.version`、`CHANGELOG.md` 的 `## vX.Y.Z` 段落一致。
- tag 必须是 **annotated tag**（`git tag -a vX.Y.Z -m "..."`）；轻量 tag 会被 `release.yml` 的本地 tag 自证与 `deploy/release.sh` 拒绝。
- `docker-publish` 会再次校验 tag 形如 `^v[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.-]+)?$`；`release.sh` 要求 tag 与版本号完全一致。**不要推送不符合 `vX.Y.Z` 的 `v*` tag**：它会让 E2E 白跑，并在镜像阶段失败（不产出镜像/Release）。
- 镜像标签即 tag 名：`ghcr.io/<owner>/dwz-shorturl-{init,backend,web}:vX.Y.Z`。多架构镜像包含 `linux/amd64` 与 `linux/arm64`。
- tag 指向的 commit 应为 `master` 顶端（`release.sh` 若发现不是会告警，请确认是有意为之并说明原因）。
- 三个远端（GitHub / CNB / Gitee）应保持相同 `master` 与相同 annotated tag；只推 GitHub 会被识别为远端缺失并在非 strict 模式下跳过，不能算"三端一致"。

## 6. 失败处理、重跑与手工补发

### 6.1 失败时先判断阶段

| 现象 | 处理 |
| --- | --- |
| `e2e` 失败（基础设施抖动/超时） | 确认是临时基础设施问题（如 runner/网络抖动）后，在该 run 上 **Re-run failed jobs**；若为代码/迁移问题，不要靠重跑掩盖：修复后发 patch 版本（新 tag） |
| `e2e` 失败（代码/迁移缺陷） | 修复合入 `master`，递增 patch 版本，重新走完整流程；该 tag 不产出任何镜像与 Release（E2E 失败即零产物） |
| `publish` 部分失败 | 修复合入后重跑该 run 的 failed jobs；或按 6.2 手工补发同一 tag。注意 `release` 在 `publish` 成功前不会启动 |
| `promote-latest` 失败 | 三个版本标签已存在；重跑 failed jobs 或手工以 `update_latest=true` 补发（仅当该 tag 是最新版本） |
| `release` 失败（校验/网络/gh） | 镜像与 `latest` 已就绪；修复后重跑该 run 的 `release` 作业，或按 6.3 补建 Release |
| tag 推送后想撤回 | 不要删除/覆盖已产出的镜像与 Release；发 patch 版本并在 CHANGELOG/Release 说明。若确认 E2E 失败且零产物，仍建议递增 patch 版本，避免三远端 tag 漂移 |

> GitHub 的 "Re-run failed jobs" 只会重跑失败作业及其下游；如果 `publish` 矩阵部分失败，重跑会重新执行整个 `publish` 工作流（版本标签幂等）。如果流水线被取消，按失败处理并确认是否已产生部分镜像。

### 6.2 手工补发镜像

适用场景：镜像发布阶段部分失败、registry 临时故障、发布后需要为旧 tag 补镜像。**手工入口不跑 E2E**，执行前必须确认该 tag 的 E2E 结论为成功（在 Actions 中查看该 tag commit 的 `release-pipeline`/`e2e` 运行），并在发布记录中注明。

```bash
# 示例：补发 v1.34.0 的三个镜像，不移动 latest（默认）
gh workflow run docker-publish.yml -f tag=v1.34.0 -f update_latest=false
gh run watch

# 仅当 v1.34.0 是当前最新版本、且确实要把 latest 一起推进时才加：
gh workflow run docker-publish.yml -f tag=v1.34.0 -f update_latest=true
```

- 也可以在 GitHub Actions 页面手动 Run workflow（workflow 选 `docker-publish`），默认不勾选 "同时把 latest 指向该 tag"。
- 手工补发不会创建/更新 GitHub Release；Release 的补建见 6.3。
- 手工补发同样受 tag 格式校验与同一 tag 并发组保护；如果该 tag 的发布流水线仍在运行，请等它结束，不要并行补发。
- 验证：`docker buildx imagetools inspect ghcr.io/<owner>/dwz-shorturl-backend:v1.34.0`（以及 init/web）；只有显式 `update_latest=true` 才检查 `:latest` 是否指向预期 digest。

### 6.3 补建/更新 GitHub Release

- 首选：在该 tag 对应的 `release-pipeline` run 中 **Re-run failed jobs**（或重跑 `release` 作业）。这仍走 `deploy/release.sh` 的幂等逻辑（已存在则 edit、不存在则 create）。
- 或者由有权限的维护者在完整检出（`fetch-depth: 0`、annotated tag 存在）的环境本地执行：
  ```bash
  git fetch --tags
  GH_TOKEN=... bash deploy/release.sh --tag=vX.Y.Z --skip-ci
  ```
- **手动 dispatch `release.yml` 只演练，不会创建 Release**；这是刻意设计，防止误操作。
- 不要在 GitHub 页面手工创建 Release 来绕过校验；Release 说明与 CHANGELOG/三远端一致性由脚本保证。

## 7. 回滚

### 7.1 原则

- **迁移只向前**：`cmd/migrate` 没有 down 迁移，不支持直接降级数据库；不要手工改 `schema_migrations` 或删除迁移记录来"降级"。
- **优先 forward-fix**：能通过小范围修复解决的问题，发 patch 版本（走完整门禁）比回滚数据库更安全、数据损失更小。
- **应用镜像回退 ≠ 数据回退**：把 `DWZ_IMAGE_TAG` 指回旧版本只在数据库 schema 仍兼容旧代码时可行；已执行的新迁移可能已改表结构/数据，旧代码不保证能跑。不要把它当作常规回滚手段。
- **需要数据回退时恢复备份**：恢复升级前备份会丢失备份之后的写入；先评估损失并留证（日志、当前镜像 tag、升级时间点）。恢复步骤与命令见 [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) 的「备份与恢复」。

### 7.2 场景与动作

| 场景 | 建议动作 |
| --- | --- |
| 新版本功能缺陷、数据兼容 | 修复合入 `master` → 发 patch（如 `v1.34.1`）→ 等 `latest`/镜像就绪后按固定版本升级 |
| 新迁移在全新库/升级路径失败，站点无法启动 | 以升级前备份恢复数据库；应用镜像固定回升级前 tag；修复迁移并补发 patch；恢复前确认 `init`/迁移日志以定位问题 |
| 新版本导致数据错误/不可逆变更 | 停止写入（停 backend/frontend 或维护页），保留现场，恢复升级前备份；恢复完成后再启动旧版本并验证；记录数据丢失窗口 |
| 镜像/Release 产物错误但数据库正常 | 用旧 tag 的固定镜像；GitHub Release 可补发说明。不要删除已发布镜像 tag；发 patch 修复 |
| `latest` 被误推进 | 不要直接改 `latest` 标签为"回滚"手段；生产固定版本即可；如需修正 `latest`，在确认目标版本后由维护者手工 `docker-publish ... update_latest=true` 明确执行并记录 |

恢复演练（`deploy/restore.sh --check`）应定期执行，并确保恢复步骤在真实备份上验证过；演练结果会体现在管理台监控卡片与指标中（`dwz_restore_drill_passed` 等）。

## 8. 工作流维护须知（可复用工作流语义）

修改 `.github/workflows/` 前请先读这些已核对的事实，避免把门禁改坏（参考 GitHub 文档 [Reuse workflows](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows) 与 [Reusing workflow configurations](https://docs.github.com/en/actions/reference/workflows-and-actions/reusing-workflow-configurations)）：

1. **可复用工作流里的 `github` 上下文属于调用方**。`release.yml` 被 `release-pipeline` 以 `workflow_call` 调用时，`github.event_name` 是调用方的事件（tag push → `push`），不是 `'workflow_call'`；事件负载也与调用方相同。因此：
   - 不要写 `if: github.event_name == 'workflow_call'`（永远不会成立）；
   - 判断"是否真正创建 Release"使用显式输入 `publish_release`（默认 `false`，只有 `release-pipeline` 在 `needs: publish` 成功后传 `true`）；手动 dispatch 不提供该输入，因此只演练。
   - 输入统一用 `inputs.tag` / `inputs.update_latest` / `inputs.publish_release`，不要用 `github.event.inputs.tag`（push 调用方没有 `event.inputs`）。
2. **`GITHUB_TOKEN` 与权限**：被调用工作流自动获得 `github.token` / `secrets.GITHUB_TOKEN`，权限取调用方作业与本工作流声明的交集，只能降不能升。`release-pipeline` 顶层声明 `contents: write`、`packages: write`，再按作业下传：`e2e` 仅 `contents: read`，`publish` 为 `contents: read` + `packages: write`，`release` 仅 `contents: write`。不要把顶层权限当作各子工作流的默认授权；调用作业的 `permissions` 就是上限。
3. **不需要 `secrets: inherit`**：本流水线不使用自定义 secret；`GITHUB_TOKEN` 自动可用，`vars.DWZ_REMOTE_CNB` / `vars.DWZ_REMOTE_GITEE` 等仓库变量在 `vars` 上下文自动可见。加 `secrets: inherit` 会把仓库全部 secret 暴露给子工作流，违反最小权限，不要加。若未来确实需要自定义 secret，再显式传入。
4. **并发组用不同的字面量前缀**：`release-pipeline-...`、`e2e-...`、`docker-publish-...`、`release-...`。可复用工作流里 `github.workflow` 是调用方名字；如果 caller 与 callee 都拼 `${{ github.workflow }}-${{ github.ref }}`，会落入同一并发组，GitHub 会判定死锁并取消运行。同一 tag 的发布由 caller 保证串行（`cancel-in-progress: false`）；子工作流保留自己的并发组是为了手工入口/PR 的安全，且与 caller 不冲突。
5. **不要给子工作流加回 `push.tags` 触发**，否则又会绕过 E2E。新增发布物（如新镜像、新制品）时应加在 `release-pipeline` 的 `needs` 链上，而不是另起一个 tag 触发的工作流。
6. **`workflow_call` 与 `workflow_dispatch` 同名输入语义**：`docker-publish` 的 `update_latest` 在两个触发器下默认都是 `false`；`release` 的 `publish_release` 只定义在 `workflow_call` 下（手动触发没有该输入，读取为假）。给可复用工作流增加必填输入时，要同步调用方 `with`，否则运行会因缺输入失败。
7. **改完必须静态校验**：
   ```bash
   python -c "import yaml,pathlib; [yaml.safe_load(p.read_text(encoding='utf-8')) for p in pathlib.Path('.github/workflows').glob('*.yml')]"
   actionlint .github/workflows/e2e.yml .github/workflows/docker-publish.yml .github/workflows/release.yml .github/workflows/release-pipeline.yml
   bash deploy/check_manifest.sh   # 钉住 tag→E2E→镜像→Release 接线，并禁止子工作流重新监听 push tag
   ```
   同时人工核对触发条件、`needs` 链、权限、`inputs` 引用与并发组。静态校验不能替代一次真实运行；首次启用/改动后，应在不破坏生产的前提下用演练或非生产 tag 验证（按团队流程执行，不要用正式版本号试错）。
8. **`deploy/release.sh` 是发布判断的唯一实现**：版本一致性、三远端一致性、CHANGELOG 提取、Release 创建/更新都在脚本里。工作流只负责触发、权限与凭据；不要在 YAML 里重写一份判断逻辑。

## 9. 相关文件

- [.github/workflows/release-pipeline.yml](.github/workflows/release-pipeline.yml) — tag 发布串行门禁
- [.github/workflows/e2e.yml](.github/workflows/e2e.yml) — 整栈 E2E（复用 / PR 路径 / 定时 / 手动）
- [.github/workflows/docker-publish.yml](.github/workflows/docker-publish.yml) — 三镜像发布与 `latest` 推进
- [.github/workflows/release.yml](.github/workflows/release.yml) — GitHub Release 创建/演练
- [deploy/release.sh](deploy/release.sh) — 发布校验与 Release 脚本（本地/CI 共用）
- [deploy/e2e.sh](deploy/e2e.sh) — E2E 入口
- [OPERATIONS-RUNBOOK.md](OPERATIONS-RUNBOOK.md) — 备份恢复、监控告警、短信上线、匿名治理、容量与排障
- [CHANGELOG.md](CHANGELOG.md) — 版本变更与发布说明来源
