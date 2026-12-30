# DWZ 短网址 · 设计基线

> 本文件曾长期是自动生成的设计体系模板（Shadcn 黑白色板 + Geist/Fira Code 字体），与仓库里
> 真正生效的样式早已漂移（"按文档改"必然改错文件）。现在这里只记录**事实**：两套 token 的
> 唯一来源、三端共用的语义色与圆角口径、以及内联样式的替代方案。

## Token 事实表（唯一来源）

| 载体 | 文件 | 主要 token | 用于 |
| --- | --- | --- | --- |
| 管理台 / 会员中心 | `frontend/src/styles/index.scss` | `--dwz-petrol`（主操作）、`--dwz-amber`（强调）、`--dwz-ink` / `--dwz-text`（文字）、`--dwz-paper` / `--dwz-surface`（底/面）、`--dwz-line`（描边）、`--dwz-good/warn/bad` + `-soft` / `--dwz-warn-line` | Vue3 管理台与会员中心（`frontend/`） |
| 主站 / 文档页 / 统计页 / 品牌页 | `assets/tokens.css`、`assets/brand.css` | `--ink`、`--brand` / `--accent`、`--surface`、`--line`、`--success` / `--warning` / `--danger`（+ `-soft` / `--warning-line`）、`--code-block-*`、`--invert-*`；品牌页另有 `--pg-*` | `index.html`、`api.html`、`stats.php`、`404.html`、错误页/密码页/举报结果页 |

- 字体：管理台与前台共用系统字体栈（`--dwz-font-body` / `--font-sans`：MiSans → HarmonyOS Sans SC → Manrope → PingFang SC 回退）；短码/数字 `JetBrains Mono`（`--dwz-font-mono` / `--font-mono`）。
- 两套 token 命名不同（`--dwz-*` 与裸名 `--ink/--brand`），因为服务两套构建产物，互不 import。**新增页面请沿用所在产物的那一套，不要跨用**。
- **三端语义色与圆角已对齐（P3-2）**：成功 `#12805c` / 警告 `#b54708` / 危险 `#d92d20`（暗色 `#3ccb97` / `#f5a524` / `#f97066`，两端同值）；圆角 8 / 12 / 14（管理台 `--dwz-radius-*` 与前台 `--radius-*` 同值）。暗色语义色由令牌自动切换，页面不再写 `html.dark .xxx { background: #... }` 这类私有覆盖。
- 无障碍基线：WCAG 2.2 AA、键盘可达、`:focus-visible` 可见；管理台/会员端暗色由 `html.dark` 覆写，前台暗色由 `prefers-color-scheme` 覆写。

## 尺寸工具类（替代内联 style）

模板里禁止写内联 `style` 属性：CSP 已收紧为 `style-src 'self' 'sha256-<assets/brand.css>'`，内联属性会被浏览器拦掉（Vue/Element Plus 通过 CSSOM 写入的 `--el-*` 变量不受影响）。一次性尺寸/间距统一走 `frontend/src/styles/index.scss` 的 `.u-*` 工具类：

| 类 | 作用 | 窄屏（≤640px） |
| --- | --- | --- |
| `.u-w-full` | `width: 100%` | 不变 |
| `.u-w-120` … `.u-w-260` | 固定宽度（120/130/140/160/180/200/250/260px） | 收敛为 `100%` |
| `.u-pt-16` / `.u-mt-8..14` / `.u-ml-6..8` / `.u-mr-3..4` | 间距 | 不变 |
| `.u-fs-12` / `.u-dim` | 字号 / 次要文字色 | 不变 |

新增尺寸需求请优先复用上表；确需新值时在 `index.scss` 的同一段追加，不要在模板里写回内联样式。

## 加载态规范（骨架屏 / 遮罩 / 静默刷新）

> 实现载体：`frontend/src/components/TableSkeleton.vue`、`frontend/src/components/CardSkeleton.vue`、
> `frontend/src/styles/index.scss`（`.sk-block` / `.dwz-silent*`）。

### 背景与目标

改造前：列表与卡片一律使用 `v-loading` 整块遮罩，首屏是"空白 + 转圈"，数据到达后布局整体跳动（CLS 明显）；
监控页 30s 轮询每次都用遮罩覆盖整表后重绘，形成**周期性闪烁**。

目标：首屏用骨架屏稳定布局；二次加载与轮询用局部指示，不遮罩内容、不阻塞交互。

### 设计 Token

| Token | 亮色 | 暗色 | 用途 |
| --- | --- | --- | --- |
| `--dwz-skeleton-bg` | `#e3eaed` | `#1d2d34` | 骨架占位块底色 |
| `--dwz-skeleton-bg-strong` | `#d5e0e4` | `#24363d` | 强调占位块（可选） |
| `--dwz-skeleton-shine` | `rgba(255,255,255,.65)` | `rgba(255,255,255,.07)` | 单向微光 |
| `--dwz-skeleton-alt` | `#fafcfc` | `#16262d` | 骨架斑马纹 |

- 占位块圆角 `4px`，与 `.sk-block` 一致；微光周期 `1.35s ease-in-out`。
- 微光以 `background-position` 实现，**只改变绘制不改变布局**，因此数据到达时不会产生位移。

### 判定规则：何时用骨架屏 / 何时用 loading 遮罩 / 何时静默

1. **首屏加载（该区块尚无任何数据）→ 骨架屏。**
   用在容器内部原位渲染，**禁止**同时叠加 `v-loading` 遮罩（避免遮罩层级叠加与点击穿透）。
2. **二次加载（已有数据，仅内容替换）→ 静默刷新。**
   翻页、排序、筛选、手动刷新、轮询一律默认静默：保留上一帧数据，顶部显示 2px 进度条（`.dwz-silent__bar`），数字类字段用 `.dwz-silent-value.is-refreshing` 淡入。
   理由：已有数据时遮罩会让用户看到"闪白"，而等待期间点击又会被遮罩吞掉。
3. **写操作（提交中）→ `v-loading` 遮罩或按钮 `loading`。**
   表单提交、弹窗内操作、删除确认等**必须阻断重复提交**，此时遮罩是正确选择。
4. **图表 / 无稳定尺寸的容器 → `v-loading` 遮罩。**
   图表高度依赖数据，骨架无法保证同尺寸，强行骨架反而制造跳动。

一句话：**空白首屏用骨架，有内容用静默，要阻断用遮罩。**

### 必须遵守的实现约束

- **尺寸对齐**：骨架行数必须等于当前分页 `page-size`（上限 20 行）；骨架列宽必须与真实列 `width`/`min-width` 对齐（列容器用 `minmax()` 表达 `min-width`）。
  不应出现"骨架 8 行 → 真实数据 20 行"这类高度突变。
- **切换方式**：骨架与真实内容之间用 `v-if` / `v-show` 切换，切换前后容器高度变化必须为 0。
- **不确定态表达**：骨架容器必须带 `role="status"`、`aria-busy="true"`、`aria-label`，并提供 `.sk-sr` 屏幕阅读器文案。
- **禁止遮罩叠加**：不得在同一容器上同时出现骨架与 `v-loading`；嵌套遮罩会导致用户误点下层控件。
- **加载中禁用交互**：分页器在加载中必须 `:disabled="isBusy"`（`isBusy = loading || refreshing`），并在容器上以 `.is-loading { pointer-events: none }` 兜底。
- **轮询必须清理定时器**：`setInterval` 需在 `onBeforeUnmount` 中 `clearInterval`；并加在途请求守卫，防止慢请求叠加（本仓库采用模块内 `inFlight` Promise）。
- **轮询失败不清空数据**：静默刷新失败时保留上一帧数据，仅提示错误，避免整页闪空。
- **动效降级**：`@media (prefers-reduced-motion: reduce)` 下必须关闭微光与进度条动画，改为静态占位块与静态进度条，信息不丢失。

### 组件 API

```vue
<!-- 表格骨架 -->
<TableSkeleton :rows="20" :widths="['44px', 'minmax(140px,1fr)', '90px']" :header="true" />

<!-- 卡片骨架 -->
<CardSkeleton :lines="3" title-width="84px" :icon="true" />
```

### 迁移指引（既有 `v-loading` 列表）

1. 新增 `refreshing` / `initialized` 两个状态，`showSkeleton = loading && !initialized`。
2. `loadData(silent = initialized.value)`：`silent` 时置 `refreshing` 而非 `loading`；**必须在 `catch` 中判断 `silent`**，静默失败不得清空 `rows`（`loadData` 会被分页器直接调用，禁止用可选参数接收页码）。
3. 分页器事件改为 `@current-change="() => loadData()"`，避免事件对象被当作 `silent` 传入。
4. 模板中 `v-loading` 换成 `TableSkeleton v-if="showSkeleton"` + `el-table v-show="!showSkeleton"`，并加 `.dwz-silent__bar`。
5. `onMounted(() => loadData(false))` 保证首屏走骨架分支。

### 反模式

- ❌ 首屏用 `v-loading` 全屏遮罩，加载完成再整体撑开（CLS）。
- ❌ 骨架行数写死 8 行而分页是 20 条。
- ❌ 轮询时调用非静默 `loadData()`，导致整表周期性闪烁。
- ❌ 静默刷新失败时清空列表，用户看到"闪一下空了"。
- ❌ 在骨架容器上再套一层 `v-loading`。

### QA 清单

- [ ] 首屏（清缓存强刷）看到骨架，且骨架高度 = 数据到达后高度，Network 慢速 3G 下无跳动。
- [ ] 翻页 / 排序 / 筛选不出现整块遮罩闪白，仅顶部进度条。
- [ ] 监控页停留 90s（≥3 次轮询），定时任务表无整表闪烁，数字变化以淡入呈现。
- [ ] 加载中快速点击分页器与操作按钮，无重复请求、无误触。
- [ ] 系统开启"减少动态效果"后，微光与进度条停止动画，占位块仍可见。
- [ ] 暗色模式下骨架对比度可辨（占位块与卡片底有明显区分）。
- [ ] `npm run build` 通过。

## 卡片与响应式布局契约（v1.4.0）

- **卡片两分法**：列表卡片 `.app-card`（内部 `.app-toolbar` / `.app-table-wrap` / `.app-pager` 自带内边距）与内容卡片 `.app-card--content`（统一 `20px 22px`，≤640px `14px 12px`）。新增内容页必须加 `.app-card--content`，不要依赖基础类 padding。
- **页面限宽**：`.app-page { max-width: 1680px; margin-inline: auto }`，避免 1920/2560 宽屏把表格、图表与代码块拉成超长行。
- **API 文档网格**：`.docs-grid` 显式 `repeat(2, minmax(0, 1fr))`（≤900px 单列）。禁止再使用 `repeat(auto-fit, minmax(...))` 叠加 `.wide { grid-column: 1/-1 }`——宽屏会生成空轨道，两张说明卡靠左、右侧大片空白。
- **断点（`useResponsive.ts` 与 CSS `@media` 同值）**：
  - `>1366`：完整表格列；
  - `1201–1366`（`isNarrow`）：隐藏次要列（短链：分组/创建时间；会员：注册时间；API 密钥：最近使用；违规：来源/举报详情/备注），**必须用 `v-if` 让 Element Plus 重新计算列宽**，禁止 CSS `display:none` 隐藏 `th/td`；
  - `≤1200`（`isCompact`）：短链/会员/API 密钥/违规四张宽表切换已有卡片视图；
  - `≤992`（`isTablet`）：管理台侧栏折叠为抽屉；`≤640`（`isMobile`）：紧凑排版。
- **回归守卫**：`tests/ui/browser_regression.py` 在 1440 / 1280 / 2560 / 850 / 390 宽度断言卡片内边距、网格占满、列宽不溢出、操作按钮不被裁切。

## 管理台界面约定（v1.7.0）

- **界面不暴露内部实现细节**：管理台可见文案不得出现内部配置键名、值类型、定时任务标识、接口路由路径（如 `site.contact_email`、`string`、`/configs`、`scan_violations_deep`）。系统配置页通过中文名称与业务说明呈现全部设置项，历史记录、恢复确认与运维操作使用同一套中文名称；说明中若引用内部键名需映射为对应中文名。命令面板只显示功能名称与所属分组。
- **中文优先、去英文眉标**：页面标题不再使用 `CONFIGS · 全局参数`、`OVERVIEW · 运营全景` 等英文全大写眉标；指标卡、图表副标题、弹窗快照标签等一律使用简洁中文。
- **管理台视觉基线**：浅色中性底 + 白色卡片 + 细边框；主操作使用单一品牌色，按钮统一 8px 圆角、无阴影光效；侧栏分组标签使用正文无衬线字体，不再使用等宽全大写。登录页采用左信息右表单的纯色分栏（不使用渐变、光斑、悬浮示例数据）。
- **可访问性**：按钮优先使用可见文本作为可访问名称，不要给已有清晰文案的按钮再设置与可见文本不一致的 `aria-label`（会触发 axe `label-content-name-mismatch`）；纯图标按钮必须提供 `aria-label`。

## 管理台信息架构与动作分层（v1.35.0）

- **侧栏 5 组 15 项**：工作台（仪表盘）；链接运营（短链管理、数据分析、个人主页、域名管理）；团队与合规（会员、管理员与角色、工作区、违规审核、审计日志）；系统（系统监控、系统配置、通知设置）；开发者（API 密钥、Webhook）。分组标题与菜单文案面向运营角色命名，不出现内部模块名或权限点（`通知设置` 为 v1.38 新增）。
- **合并页面与旧路由**：`/users` 与 `/roles` 共用「管理员与角色」页头，页内 `.section-tab` 切换「管理员账号 / 角色权限」；`/stats` 与 `/conversions` 共用「数据分析」页头，切换「点击分析 / 转化分析」。旧路由全部保留，菜单激活态与面包屑按路径别名归并到合并页标题；仅具备 `users.read` 或 `roles.read` 之一时，「管理员与角色」菜单仍可见并指向有权限的页面。
- **API 文档入口**：`/api-docs` 移出侧栏，保留路由；API 密钥页页头与命令面板（隐藏页条目）提供入口，仍按 `api_keys.read` 过滤。
- **顶栏**：唯一主新建入口为「＋ 新建」下拉，按 `short_urls.create` / `webhooks.create` 显示新建短链、新建个人主页、新建 Webhook；跳转带 `?new=1`，列表页自动打开创建弹窗并用 `router.replace` 清理该参数（保留其它 query）。语言与主题收进「外观」弹层，内部保留 `data-testid="locale-toggle"` 与 `aria-label="切换主题"` 供回归定位。
- **动作分层**：页头只保留主操作与「更多」；批量动作只在有勾选时渲染选择条（短链、域名、违规审核），未选中不占位。列表行保留高频动作与「更多」菜单；短链桌面行内固定保留 `data-testid="short-url-rules-{id}"`，移动端卡片常驻按钮不超过「复制 / 统计 / 编辑 / 更多」。短链页高级筛选默认折叠，已启用条件时自动展开并在「更多筛选」上显示数量；不再提供查询按钮，回车或条件变化即查询。
- **系统配置与监控**：配置项按基础站点、短链与会员、通知与短信、安全与限流、数据与运行 5 个业务域聚合，搜索只保留匹配分组；页签仅「参数配置 / 变更历史」，放弃修改与保存仅在存在改动时出现；运维操作整体迁入系统监控（`data-testid="ops-card"`），配置历史回滚与邮件测试保留。
- **仪表盘**：新装引导 3 步（创建第一条短链、配置域名与访问安全、查看数据与集成）；示例数据生成/清理收进引导头部「更多」菜单；首屏 hero 不再放刷新按钮，保留 `dash-hero`、`dash-new-link`、`dash-go-stats` 与待办/KPI/图表。
- **回归定位约定**：新增入口使用语义化 `data-testid`（`global-create`、`appearance-trigger`、`onboarding-more`、`more-filters`、`short-url-more`、`short-url-batch-bar`、`ops-card` 等）；菜单项数量、页签、选择条与旧路由相关断言在 `tests/ui/browser_regression.py` 同步维护。

## 动作统一与英文覆盖约定（v1.36.0）

- **全列表行操作统一**：API 密钥行内保留「白名单」、Webhook 行内保留「测试」、违规审核行内保留「处理结果」，其余低频/危险动作均收进「更多」；桌面与移动端卡片共用同一命令分发与二次确认。API 密钥操作列 160px，避免 1280 宽度下按钮被裁切。
- **管理台英文词典分层**：导航/壳层与首批核心页面词条保留在 `frontend/src/i18n/index.ts`，其余页面、配置项名称/说明与弹窗文案集中维护在 `frontend/src/i18n/admin-en-extra.json`；该扩展词典仅在英文模式启动时按需加载（应用挂载前完成合并），不增加首屏入口包体积，新增文案不再无限制膨胀主文件。
- **DOM 翻译器**：英文模式下新增子树必须同时翻译文本节点与后代元素的 `placeholder` / `title` / `aria-label` / `alt`；动态计数与可访问名称优先用 `t('模板 {n}', { n })` 生成，不依赖对完整中文句子的精确匹配。
- **覆盖边界**：界面静态标签、按钮、表头、提示与无障碍名称应翻译；用户输入、业务数据与第三方返回的地名/邮件主题保持原值。浏览器回归在英文模式下扫描主要管理台页面，除数据值外不出现残留中文 UI 控件。

## 只读 Demo 与工作区待办隔离（v1.37.0）

- **只读演示账号**：`demo_readonly` 是公开只读 Demo 的角色契约名称。`DemoReadOnly` 中间件在认证后拒绝所有非 GET/HEAD/OPTIONS 请求（仅放行 `POST /admin/api/auth/logout`），覆盖工作区创建、TOTP 绑定、会话撤销等没有独立权限点的自服务写入路由；前端仅以 `roles.includes('demo_readonly')` 展示只读横幅，并隐藏工作区写入口、首次引导、登录设备与两步验证菜单。
- **数据边界**：只读演示工作区独立于默认工作区，仅含 `demo/seed` 生成的示例短链与合成点击。演示角色只授予 `short_urls.read/export`、`stats.read/export`、`domains.read`、`api_keys.read`、`webhooks.read`；不开放配置、监控、管理员 / 角色、会员、违规审核与审计。重置执行 `deploy/demo/readonly_demo.py`（cleanup + seed，并撤销演示会话）。
- **待办与通知隔离**：`TodoService.Summary(workspaceID)` 只按工作区统计域名证书、Webhook 失败、过期 / 失效短链，全局模块保持全局计数；`/admin/api/todo` 与 `/admin/api/notifications` 统一按调用者权限过滤条目（工作台保留有权限的 0 值行，通知中心只展示 >0 项）。新增工作区级统计项必须带 `workspace_id` 条件；新增待办 key 必须同时补 `notificationPermission` 映射。
- **公网 `/metrics`**：`deploy/docker/web/nginx.conf` 的 allow/deny 看到的是反代来源 IP；存在外层反向代理时，必须在外层 Nginx 对公网精确拒绝 `/metrics`（`location = /metrics { return 404; }`），本机抓取仍走 `127.0.0.1:8088/metrics`。

## 通知设置与告警联动（v1.38.0）

- **页面定位**：系统分组新增「通知设置」（`/notification-settings`，权限 `configs.read`），集中管理监控告警渠道；验证码、找回密码等邮件通知仍归属「系统配置 → 邮件推送」，不在此页重复。
- **列表与操作**：桌面端表格展示渠道名称、类型、启用状态、更新时间与操作；≤640px 切换移动端卡片。`configs.read` 只读，`configs.update` 才显示新增、启用开关、测试发送、编辑、删除与网关接入；测试发送按管理员限流 10 次/10 分钟，测试失败直接展示后端返回的具体原因。
- **渠道表单**：按类型动态呈现字段——企业微信/钉钉/飞书为群机器人 Webhook 地址（钉钉/飞书可选 @ 配置）；Telegram 为 Bot Token / Chat ID / Topic ID；WxPusher 为 AppToken / UID / Topic ID；自定义 Webhook 为 URL / 方法 / Content-Type / Header / 请求体模板。弹窗底部固定「取消 / 保存 / 保存并测试」，保存并测试先落库再以已保存配置发送一条测试消息。
- **凭据约定**：列表与编辑回显仅显示 `******`；更新时保留 `******` 或留空表示不修改已保存凭据，写入新值才替换；渠道类型创建后不可修改。后端以 `jwt.member_secret` 派生密钥做 AES-256-GCM 加密存储；页面、审计日志、错误消息均不回显明文凭据。
- **告警网关接入**：折叠区仅 `configs.update` 可见，按需获取 64 位十六进制网关令牌，展示配置接口与 `ALERT_CONFIG_URL` / `ALERT_CONFIG_TOKEN` 片段；用于配置本地 `dwz-alert-gateway.service`。令牌由 `jwt.member_secret` 经 HMAC-SHA256 派生，不等同管理员会话，只可读取已启用渠道配置。
- **告警链路口径**：Alertmanager → 本地 `dwz-alert-gateway` 保持不变；网关优先以 Bearer 令牌从后台拉取已启用渠道（默认 TTL 15 秒），并缓存到 root 600 文件。后台故障或重启时使用缓存/本地 `alert_channels.json` 兜底，保证 `DwzBackendDown` 仍可发送；远程成功返回空列表是权威结果，不降级到旧本地文件。
- **可访问性与回归**：新增入口使用 `data-testid`（`notify-add`、`notify-test-{id}`、`notify-edit-{id}`、`notify-delete-{id}`、`notify-gateway-toggle` 等）；英文文案进入 `admin-en-extra.json`；浏览器回归覆盖创建/编辑/删除、测试成功与失败、掩码保留、网关令牌、英文切换与移动端卡片。

## UTM 投放分析（v1.39.0）

- **借鉴来源**：对照 Dub / Umami 的 UTM 归因模型与报表，把现有 UTM 构建器从“写入参数”补到“按来源/媒介/活动复盘点击与转化”。不照搬其商业版分析页面，也不新增外部服务。
- **采集口径**：只在跳转管线生成**最终目标 URL**（条件规则/A-B、额外路径转发、查询透传合并后）时解析 `utm_source` / `utm_medium` / `utm_campaign` / `utm_term` / `utm_content`，随点击事件入队并写入 `click_logs` 的 5 个快照列。未开启 `forward_query` 时，访客附在短链上的 `utm_*` 不属于投放归因，不采集；每个值 trim 并限制 128 字符。`/r/:code` 与 `/do.php` 共用同一管线。
- **历史与去重口径**：迁移 `add_v139_utm_attribution.sql` 不回填旧点击；旧点击与目标不含 UTM 的点击显示为「未标记」，不拿当前目标 URL 改写历史。Bot 点击仍以 `is_bot=1` 记录，但点击、转化统计一律排除。
- **统计接口**：`GET /admin/api/stats/utm`（`stats.read`，工作区隔离）。`date_from` / `date_to` 可选，未传默认近 30 天；`limit` 默认 8、最大 20，对五个维度分别取 Top N。返回 `total_clicks` / `tagged_clicks` / `untagged_clicks` / `total_conversions` 以及 `sources`、`mediums`、`campaigns`、`terms`、`contents` 行；每行含 `label`、`clicks`、`conversions`、`values`（币种 → 金额，按币种分别求和，不跨币种相加）。转化通过 `conversions.click_id = click_logs.click_id` 关联，按转化时间过滤。
- **页面**：数据分析（点击分析）页新增「UTM 投放分析」卡片，展示来源/媒介/活动三列（点击、转化、转化金额），包含「未标记」行；顶部显示已标记点击/总点击/转化总数。卡片跟随页面日期范围、刷新与保存筛选自动刷新；≤1100px 单列；移动端不横向溢出；中英文词条补齐。
- **边界**：首版只做管理台点击/转化复盘；会员端、公开只读 API、CSV 导出、标签专属分析、二维码来源归因与跨触点归因列为后续。UTM 分析不改跳转行为、不新增 PII、不访问外部服务。

## 链接多标签（v1.40.0）

- **借鉴来源**：对照 Shlink / Dub 的标签模型，为短链补齐多对多标签、标签管理、批量打标与标签筛选；保留原有 `category_id`（URL 分类）与会员端 `group_name` 单值分组，不改写旧语义、不回填旧数据。
- **数据模型**：`tags`（`workspace_id` + `name` 唯一、`color` 调色板键、时间戳）与 `short_url_tags`（`short_url_id` + `tag_id` 复合主键、`tag_id` 索引）。不改动 RANGE 分区的 `short_urls`，关联表不加外键；删标签只删除关联，删短链（软删）保留关联，回收站恢复后标签仍在。`add_v140_link_tags.sql` 锚定 v1.39 迁移，`schema_migrations` 60 条。
- **工作区与权限**：标签是工作区级共享池，管理台按当前工作区隔离（`short_urls.read` 读取、`short_urls.update` 维护）；会员端面向默认工作区（会员短链所在工作区）：可查看标签池、新建标签、给本人短链添加/移除标签，但不能改名/删除共享标签，跨会员短链批量操作返回 404。每条短链最多 20 个标签，每个工作区最多 200 个标签，标签名 1–32 字符。颜色只存调色板键（`blue/green/orange/red/purple/cyan/pink/gray` 或空），前端以 CSS class 渲染，不产生内联样式。
- **API 契约**：管理台 `GET/POST /admin/api/tags`、`PUT/DELETE /admin/api/tags/:id`、`POST /admin/api/short-urls/batch-tags`；会员端 `GET/POST /member/api/tags`、`POST /member/api/links/batch-tags`。管理台创建/编辑短链与会员端创建/编辑支持 `tag_ids`（编辑三态：省略不改、空数组清空）；管理台与会员端列表/导出支持 `tag_ids` 逗号分隔、多标签 AND；批量打标 `{ids, add_tag_ids?, remove_tag_ids?}`，同一标签不可同时添加与移除，结果为 `{updated, added, removed}`。所有批量操作先整体校验再在事务内落库，失败不会半写。
- **读取与导出**：管理台/会员端列表、详情、创建、编辑、恢复等响应统一水合 `tags: [{id,name,color}]`；列表页标签以胶囊展示在短码列（不新增表格列，避免 1280/1366 宽度溢出），移动端卡片同步展示。CSV 导出末尾新增 `tags` 列（分号分隔），公式注入防护沿用统一实现。标签关联数只统计同工作区未删除短链。
- **前端交互**：共享 `TagSelect` 支持多选、筛选与输入新标签即时创建（重名复用已有标签，并发重名回退为复用）；`TagManagerDialog` 提供新建、行内改名/改色、删除与关联数展示；管理台列表的标签筛选位于「更多筛选」内并计入高级筛选计数，批量条新增「批量打标签」；会员端创建/编辑/筛选/批量操作接入同一选择器。管理台新增文案补齐英文词典，会员端补齐公共英文词典。
- **边界**：首版只提供标签维度筛选与 CSV 导出；标签专属分析报表、二维码扫码归因、公开只读 API 的标签暴露不在本版。标签名属于工作区内的组织数据（非 PII），随工作区备份/导出；删除标签不触达短链跳转与缓存。

## 管理台新增交互约定（v1.10.0）

- **通知中心**：顶栏铃铛按钮的 `aria-label` 必须包含未读数字（若显示角标），满足
  `label-content-name-mismatch`；面板条目点击后标记该项「已读」（`localStorage` 以 `key:count`
  签名保存，数量变化重新计未读），提供「全部已读」。
- **命令面板**：输入 ≥2 字符后防抖 220ms 请求 `/admin/api/search`，本地页面结果在前、业务分组在后；
  Enter 优先进入首个页面结果，其次首个业务结果；业务条目展示标题、副标题与可选徽标，不显示内部路由/主键。
- **监控卡片**：短链健康巡检卡片与备份/邮件卡片同宽（`.wide`），展示统计 `dl.kv` 与最近失效清单；
  所有新按钮带明确可访问名称，动作按钮置于卡片标题右侧（`.health-run { margin-left:auto }`）。
- **列表健康徽标**：短链列表不新增列宽（避免 1280/1366 溢出），健康状态以内联徽标（圆点 + 中文状态 +
  HTTP 状态码）挂在目标 URL 下方；移动端卡片同步展示。

## 管理端账号安全交互约定（v1.11.0）

- **账号菜单**：右上角用户菜单固定包含「登录设备」「两步验证」「退出登录」三项；两个弹窗沿用 Element Plus
  标准对话框（`el-dialog`，`append-to-body`），标题分别为「登录设备」与「两步验证」，底部只保留「关闭」。
- **设备列表**：每行展示设备名、IP、User-Agent、最近活动与登录时间；当前设备用内联徽标标注且不提供「退出」，
  其他设备提供危险色「退出」；顶部提供「刷新」与「退出其他设备」，文案统一为「退出」/「强制下线」。
- **两步验证**：未开启时展示二维码、可复制的密钥与 6 位动态码输入；已开启时只展示关闭入口与风险说明，关闭需
  输入当前动态码并二次确认；策略开启期间的拒绝信息由后端返回并原样提示。
- **高风险操作二次验证**：开启策略后敏感请求返回 HTTP 428 + `data.step_up_required`，请求拦截器统一弹出
  `ElMessageBox.prompt`（标题「高风险操作二次验证」）收集 6 位动态口令并自动重放原请求；凭据只保存在页面内存，
  有效期内请求自动携带 `X-Admin-Step-Up`，退出登录清除；不要在页面里展示凭据本身或写入 localStorage。


## 管理台工作区与多语言约定（v1.12.0）

- **工作区切换器**：顶栏面包屑右侧固定为工作区切换器（`data-testid="workspace-switcher"`，可见文本为当前工作区名称）；下拉列出可访问工作区（当前项带「当前工作区」标记）与「管理工作区」入口。≤992px 隐藏切换器文字/按钮，移动端通过侧栏「工作区」菜单进入管理页。切换工作区写入 `localStorage.dwz_workspace_id` 并整页刷新，确保所有页面以新工作区重新拉取数据。
- **工作区管理页**：卡片网格（`repeat(auto-fill, minmax(320px, 1fr))`，≤640px 单列），每张卡片展示名称、角色与成员数、说明、当前标记与操作（切换 / 成员 / 编辑 / 删除）；成员弹窗固定宽度 `min(660px, 94vw)`，移动端成员行纵向排列。
- **国际化**：界面文案通过 `t('简体中文原文')` 取词，`zh-CN` 直接返回原文，`en-US` 查 `frontend/src/i18n/index.ts` 的英文字典；新增界面文案应同步补充英文字典。切换语言写入 `localStorage.dwz_locale` 并整页刷新；语言按钮的 `aria-label` 必须包含可见文本（如 `EN · 切换语言`）以满足 axe `label-content-name-mismatch`。
- **Webhook 投递队列**：列表页签按状态着色（待投递 info / 投递中 warning / 已送达 success / 重试耗尽 danger），失败行提供重试按钮；监控卡片与队列页签共享后端状态定义，不展示超出工作区范围或全量请求载荷。
