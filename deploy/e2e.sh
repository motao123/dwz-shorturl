#!/usr/bin/env bash
# Fully automated end-to-end verification from a clean stack:
#   bash deploy/e2e.sh
# Starts an isolated Docker Compose project, waits for init, runs smoke_test.sh,
# then tears everything down (including volumes). No prompts. Exit code = test result.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

PROJECT="dwz-e2e-$$"
PORT="${E2E_PORT:-18088}"
DRILL_DB_PORT="${E2E_DRILL_DB_PORT:-18089}"
TMPDIR_E2E="$(mktemp -d)"
# The compose file must live at the repo root: `build.context: .` and
# `dockerfile: deploy/docker/...` are resolved relative to the compose file.
COMPOSE_FILE="$ROOT/.e2e-compose.$$.yaml"
ADMIN_PASS="$(python3 -c 'import secrets;print(secrets.token_urlsafe(18))')"

# Optional stages (off by default so local runs stay fast):
#   E2E_RESTORE_DRILL=1  publish MySQL to 127.0.0.1:$DRILL_DB_PORT and run
#                        deploy/e2e_restore_drill.sh (needs host mysql/mysqldump)
#   E2E_LOAD_TEST=1      pull grafana/k6 and run tests/load/k6_baseline.js
EXTRA_COMPOSE_ARGS=()
if [ "${E2E_RESTORE_DRILL:-0}" = "1" ]; then
  cat > "$TMPDIR_E2E/drill-compose.yaml" <<EOF
services:
  mysql:
    ports:
      - "127.0.0.1:${DRILL_DB_PORT}:3306"
EOF
  EXTRA_COMPOSE_ARGS=(-f "$TMPDIR_E2E/drill-compose.yaml")
fi

dc() {
  docker compose -p "$PROJECT" -f "$COMPOSE_FILE" \
    ${EXTRA_COMPOSE_ARGS[@]+"${EXTRA_COMPOSE_ARGS[@]}"} \
    --env-file "$TMPDIR_E2E/.env" "$@"
}

reset_rate_limits() {
  # 套件共用同一来源 IP（127.0.0.1）：集成/浏览器用例会按设计耗尽举报提交、
  # 管理员登录、会员登录等限流额度，而这些限流是产品正确行为、不应放宽。
  # 单栈化后所有限流桶都在 Redis 的 rl:* 键里；这里只在一次性隔离栈上清空它们，
  # 让下一阶段从干净配额开始。
  dc exec -T redis \
    sh -c 'for k in $(REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli --scan --pattern "rl:*"); do REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli DEL "$k" >/dev/null; done'
}

cleanup_e2e() {
  dc down -v --remove-orphans >/dev/null 2>&1 || true
  rm -f "$COMPOSE_FILE"
  rm -rf "$TMPDIR_E2E"
}
trap cleanup_e2e EXIT

# container_name is pinned in the shipped compose file; strip it so the E2E
# project can run alongside a real deployment.
sed -E '/^[[:space:]]*container_name:/d' docker-compose.yml > "$COMPOSE_FILE"

cat > "$TMPDIR_E2E/.env" <<EOF
MYSQL_ROOT_PASSWORD=$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')
DB_PASSWORD=$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')
REDIS_PASSWORD=$(python3 -c 'import secrets;print(secrets.token_urlsafe(24))')
ADMIN_PASSWORD=$ADMIN_PASS
APP_SECRET_KEY=$(python3 -c 'import secrets;print(secrets.token_hex(32))')
DB_NAME=dwz_e2e
DB_USER=dwz
ADMIN_USERNAME=admin
ADMIN_EMAIL=admin@localhost
PUBLIC_BASE_URL=http://localhost:$PORT
HTTP_PORT=$PORT
RESET_ADMIN_PASSWORD=0
SMTP_HOST=
SMTP_PORT=465
SMTP_USER=
SMTP_PASSWORD=
SMTP_FROM=
SMTP_FROM_NAME=DWZ
SMTP_SSL=true
EOF

echo "== E2E: building isolated stack (project=$PROJECT, port=$PORT) =="
if ! dc up -d --build >/dev/null; then
  echo "== E2E: compose up 失败，输出 init 容器日志 ==" >&2
  dc ps -a >&2 || true
  dc logs init >&2 || true
  exit 1
fi

echo "== E2E: waiting for init =="
for i in $(seq 1 120); do
  state=$(dc ps -a --format '{{.Name}} {{.Status}}' 2>/dev/null | grep -- '-init-' | head -1 || true)
  case "$state" in
    *"Exited (0)"*) break ;;
    *"Exited (1)"*|*"Exited (2)"*)
      echo "init failed:" >&2
      dc logs init >&2
      exit 1 ;;
  esac
  [ "$i" -eq 120 ] && { echo "init timeout" >&2; exit 1; }
  sleep 1
done

echo "== E2E: waiting for backend =="
for i in $(seq 1 60); do
  if curl -fsS "http://localhost:$PORT/health" >/dev/null 2>&1; then break; fi
  [ "$i" -eq 60 ] && {
    echo "backend timeout" >&2
    dc ps -a >&2 || true
    dc logs --tail=60 >&2 || true
    exit 1
  }
  sleep 1
done

echo "== E2E: deploy self-check =="
COMPOSE_PROJECT="$PROJECT" COMPOSE_FILE="$COMPOSE_FILE" ENV_FILE="$TMPDIR_E2E/.env" \
  BASE_URL="http://localhost:$PORT" BACKUP_DIR="" bash deploy/selfcheck.sh

BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" bash deploy/smoke_test.sh
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" python3 tests/integration/f1_f4_test.py
# PHP 前台入口（member.php / api.php / batch.php / do.php）的 HTTP 级集成测试；
# 传 compose 项目信息以便脚本对隔离栈的 MySQL 做必要的有效期/哈希落库断言。
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" \
  DWZ_E2E_PROJECT="$PROJECT" DWZ_E2E_COMPOSE_FILE="$COMPOSE_FILE" DWZ_E2E_ENV_FILE="$TMPDIR_E2E/.env" \
  python3 tests/integration/php_entry_test.py
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" \
  python3 tests/integration/member_security_test.py

# 管理端账号安全：登录设备、自助两步验证、高风险操作二次验证（428 → step-up）。
echo "== E2E: 重置隔离栈限流额度（管理员安全套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/admin_security_test.py

# 团队工作区隔离 + Webhook 持久化投递队列（v1.12.0）。
echo "== E2E: 重置隔离栈限流额度（工作区与队列套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/workspace_webhook_test.py

# 统计可信与隐私基线（v1.13）：Bot 过滤、IP 存储策略与配置即时生效。
echo "== E2E: 重置隔离栈限流额度（统计可信套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/analytics_trust_test.py

# 开放平台（v1.15）：只读统计 API（analytics.read 范围/工作区隔离）与 Webhook 生命周期事件。
echo "== E2E: 重置隔离栈限流额度（开放平台套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/open_platform_test.py

# 条件重定向规则（v1.16）：设备/语言/国家/查询参数条件 + A/B 权重分流，Go/PHP 双栈一致。
echo "== E2E: 重置隔离栈限流额度（条件重定向规则套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/link_rules_test.py

# 增长体验（v1.19）：查询参数透传 + Open Graph 自定义预览（Go/PHP 双栈一致）。
echo "== E2E: 重置隔离栈限流额度（增长体验套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/experience_test.py

# 收尾增强（v1.20）：点击明细公开 API、UTM 预设、OG 图片上传、示例数据、定时报表、GeoIP 检测。
echo "== E2E: 重置隔离栈限流额度（收尾增强套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/completion_test.py

# 双栈共享契约（v1.20）：同一组用例分别打 Go /r/:code 与 PHP do.php，断言状态/跳转/计数一致。
echo "== E2E: 重置隔离栈限流额度（双栈契约套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/dual_stack_contract_test.py

# 企业身份与增长闭环（v1.21）：SAML 元数据/登录跳转、SCIM 用户与分组、Link-in-bio、转化归因。
echo "== E2E: 重置隔离栈限流额度（企业身份与增长闭环套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v121_test.py

# 收尾完善（v1.22）：完整英文 API 参考页、YOURLS SQL 导出文件导入、SAML HTTP-POST 绑定回退。
echo "== E2E: 重置隔离栈限流额度（收尾完善套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v122_test.py

# 导入向导预览校验（v1.23）：预览不落库、逐行状态、与正式导入口径一致。
echo "== E2E: 重置隔离栈限流额度（导入预览套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v123_test.py

# 会员中心增长能力对齐（v1.24）：会员透传/OG/转化、会员条件规则、会员 OG 图片上传。
echo "== E2E: 重置隔离栈限流额度（会员增长能力套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v124_test.py

# 会员中心收尾（v1.25）：会员导入预览（不落库/口径一致）与本人短链转化归因数据。
echo "== E2E: 重置隔离栈限流额度（会员收尾套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v125_test.py

# 会员中心体验对齐（v1.26）：会员个人主页、会员级 UTM 预设、数据中心范围/对比与 CSV 导出。
echo "== E2E: 重置隔离栈限流额度（会员体验对齐套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v126_test.py

# 短码规则统一（v1.27）：自定义短码 3-16 位 [a-z0-9_-]、保留路径拒绝，四端（管理台/会员/导入/PHP）一致。
echo "== E2E: 重置隔离栈限流额度（短码规则统一套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v127_test.py

# 多段短码与额外路径转发（v1.28）：seg/xxxxxx 与 sale/xxxxxx/launch 双路径 302、forward_path 路径追加、
# 精确多段优先、多段密码解锁、会员端与导入预览、结束清理。
echo "== E2E: 重置隔离栈限流额度（多段短码与路径转发套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v128_test.py

# Go 单栈化（v1.29）：历史 PHP 入口（/、/index.php、/sitemap.*、/rum.php、/stats.php 等）
# 全部由 Go 处理后端；验证首页渲染、sitemap、RUM、方法门控与建链双路径。
echo "== E2E: 重置隔离栈限流额度（Go 单栈化套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v129_test.py

# 定位与首屏体验（v1.30）：首页新定位与三大场景、示例数据带演示点击、清理幂等。
echo "== E2E: 重置隔离栈限流额度（定位与体验升级套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v130_test.py

# 营销闭环（v1.31）：中间页+像素、规则 2.0、二维码 SVG/PDF、省市统计+AI 来源、公开统计分享。
echo "== E2E: 重置隔离栈限流额度（营销闭环套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v131_test.py

# Bio 2.0 + MCP + 协作（v1.32）：社交/配色/vCard/留资、备注与批量替换与历史、/mcp JSON-RPC。
echo "== E2E: 重置隔离栈限流额度（Bio 2.0 / MCP / 协作套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v132_test.py

# 短信验证码注册 + 注册开关（v1.33）：配置目录、bootstrap 设置、关闭注册、三种注册方式的拒绝/恢复路径。
echo "== E2E: 重置隔离栈限流额度（短信注册套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v133_test.py

# 失效短链兜底重定向（v1.41）：域名三个兜底地址、未知短码/次数耗尽 302、门禁不触发兜底、清空恢复 404。
echo "== E2E: 重置隔离栈限流额度（失效兜底跳转套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/v141_test.py

# 实时分析 SSE（v1.17）：未登录 401、管理员收到 ready、Go/PHP 双路径点击推送、机器人不推送。
echo "== E2E: 重置隔离栈限流额度（实时分析流套件） =="
reset_rate_limits
BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" ADMIN_USERNAME="${ADMIN_USERNAME:-admin}" \
  python3 tests/integration/realtime_stream_test.py

# P3-4：真实后端栈的浏览器端到端测试（Playwright）。
# 跑在真实 nginx + Go + MySQL + Redis（v1.29 起无 PHP）上：管理台登录建链并跟一次 302、
# 会员注册登录建链看概览、举报提交与查询、以及收紧后的 CSP 下零控制台错误。
# 缺 Playwright 时脚本以 2 退出并打印安装命令 —— 这里**不静默跳过**：
# 端到端门禁"看起来通过"比"红"更危险（见 .cnb.yml 里同类教训）。
if [ "${E2E_SKIP_BROWSER:-0}" = "1" ]; then
  echo "== E2E: 跳过真实后端浏览器 E2E（E2E_SKIP_BROWSER=1） =="
else
  if ! python3 -c 'import playwright' >/dev/null 2>&1; then
    echo "缺少 Python Playwright（真实后端浏览器 E2E 需要）：" >&2
    echo "  python3 -m pip install playwright && python3 -m playwright install --with-deps chromium" >&2
    exit 2
  fi
  # 套件共用同一来源 IP（127.0.0.1）：前面的集成测试会按设计耗尽举报提交（10 次/小时）、
  # 管理员登录（10 次/分钟）、会员登录（20 次/分钟）等限流额度（全部在 Redis 桶），
  # 而这些限流是产品正确行为、不应放宽。这里只在一次性隔离栈上清空两类限流桶，
  # 让浏览器 E2E 从干净配额开始；生产部署不受影响。
  echo "== E2E: 重置隔离栈限流额度（跨套件 IP 隔离） =="
  reset_rate_limits

  echo "== E2E: 真实后端 Playwright 端到端 =="
  BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" \
    python3 tests/e2e/real_backend_e2e.py

  # 跨浏览器冒烟（v1.28）：Firefox / WebKit 各跑一遍真实栈核心路径（登录/仪表盘/列表/会员登录页/举报页）。
  # 由 e2e.yml 置 E2E_CROSS_BROWSER=1 开启（需要已安装 firefox / webkit 浏览器）。
  if [ "${E2E_CROSS_BROWSER:-0}" = "1" ]; then
    for _browser in firefox webkit; do
      echo "== E2E: 真实后端跨浏览器冒烟（$_browser） =="
      reset_rate_limits
      BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" \
        E2E_BROWSER="$_browser" E2E_SMOKE=1 python3 tests/e2e/real_backend_e2e.py || exit 1
    done
  fi
fi

# 备份→恢复演练（可选；GitHub Actions e2e.yml 置 E2E_RESTORE_DRILL=1）：
# 在隔离栈的真实 MySQL 上证明备份能被恢复（CNB 侧由 deploy/ci_backup_drill.sh 覆盖）。
if [ "${E2E_RESTORE_DRILL:-0}" = "1" ]; then
  echo "== E2E: 备份→恢复演练（隔离栈 MySQL @ 127.0.0.1:$DRILL_DB_PORT） =="
  for bin in mysql mysqldump mysqladmin flock gzip; do
    command -v "$bin" >/dev/null 2>&1 || {
      echo "缺少宿主命令 $bin（恢复演练需要 MySQL 客户端）；Ubuntu 可安装 default-mysql-client" >&2
      exit 2
    }
  done
  ROOT_PW="$(sed -n 's/^MYSQL_ROOT_PASSWORD=//p' "$TMPDIR_E2E/.env")"
  for i in $(seq 1 30); do
    if MYSQL_PWD="$ROOT_PW" mysqladmin -h127.0.0.1 -P"$DRILL_DB_PORT" -uroot --protocol=TCP ping >/dev/null 2>&1; then
      break
    fi
    [ "$i" -eq 30 ] && { echo "宿主侧连不上隔离栈 MySQL 127.0.0.1:$DRILL_DB_PORT" >&2; exit 1; }
    sleep 1
  done
  DB_HOST=127.0.0.1 DB_PORT="$DRILL_DB_PORT" DB_ROOT_PASS="$ROOT_PW" \
    bash deploy/e2e_restore_drill.sh
fi

# k6 压测基线（可选；GitHub Actions e2e.yml 置 E2E_LOAD_TEST=1）：
# 只压只读热路径（redirect 30 RPS + home 5 RPS，各 15s），阈值见脚本 thresholds。
if [ "${E2E_LOAD_TEST:-0}" = "1" ]; then
  echo "== E2E: 重置隔离栈限流额度（压测干净配额） =="
  reset_rate_limits
  echo "== E2E: k6 压测基线（redirect 30 RPS + home 5 RPS，15s） =="
  docker run --rm --network "${PROJECT}_dwz-net" \
    -v "$ROOT/tests/load:/scripts:ro" \
    -e BASE_URL=http://frontend \
    -e ADMIN_USERNAME=admin \
    -e ADMIN_PASSWORD="$ADMIN_PASS" \
    grafana/k6:latest run /scripts/k6_baseline.js
fi
