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
TMPDIR_E2E="$(mktemp -d)"
# The compose file must live at the repo root: `build.context: .` and
# `dockerfile: deploy/docker/...` are resolved relative to the compose file.
COMPOSE_FILE="$ROOT/.e2e-compose.$$.yaml"
ADMIN_PASS="$(python3 -c 'import secrets;print(secrets.token_urlsafe(18))')"
trap 'docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" down -v --remove-orphans >/dev/null 2>&1 || true; rm -f "$COMPOSE_FILE"; rm -rf "$TMPDIR_E2E"' EXIT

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
docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" up -d --build >/dev/null

echo "== E2E: waiting for init =="
for i in $(seq 1 120); do
  state=$(docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" ps -a --format '{{.Name}} {{.Status}}' 2>/dev/null | grep -- '-init-' | head -1 || true)
  case "$state" in
    *"Exited (0)"*) break ;;
    *"Exited (1)"*|*"Exited (2)"*)
      echo "init failed:" >&2
      docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" logs init >&2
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
    docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" ps -a >&2 || true
    docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" logs --tail=60 >&2 || true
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

# P3-4：真实后端栈的浏览器端到端测试（Playwright）。
# 跑在真实 nginx + PHP + Go + MySQL + Redis 上：管理台登录建链并跟一次 302、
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
  # 管理员登录（10 次/分钟，Redis 桶）、会员登录（20 次/分钟，PHP 文件桶）等限流额度，
  # 而这些限流是产品正确行为、不应放宽。这里只在一次性隔离栈上清空两类限流桶，
  # 让浏览器 E2E 从干净配额开始；生产部署不受影响。
  echo "== E2E: 重置隔离栈限流额度（跨套件 IP 隔离） =="
  docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" exec -T redis \
    sh -c 'for k in $(REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli --scan --pattern "rl:*"); do REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli DEL "$k" >/dev/null; done'
  docker compose -p "$PROJECT" -f "$COMPOSE_FILE" --env-file "$TMPDIR_E2E/.env" exec -T frontend \
    sh -c 'rm -f /var/www/dwz/logs/ratelimit/*.rl'

  echo "== E2E: 真实后端 Playwright 端到端 =="
  BASE_URL="http://localhost:$PORT" ADMIN_PASSWORD="$ADMIN_PASS" \
    python3 tests/e2e/real_backend_e2e.py
fi
