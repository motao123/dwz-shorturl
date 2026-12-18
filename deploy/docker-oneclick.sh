#!/usr/bin/env bash
# ============================================================
# DWZ 短网址 · 预构建镜像一键部署（无需克隆源码、无需构建）
#
# 前置要求：Docker Engine + Docker Compose v2（本机无需 Go / Node.js / PHP）
#
# 用法：
#   # 方式 1：空目录下载脚本运行（会从 GitHub 拉取 compose 与 .env 模板）
#   mkdir dwz-shorturl && cd dwz-shorturl
#   curl -fsSLO https://raw.githubusercontent.com/motao123/dwz-shorturl/master/deploy/docker-oneclick.sh
#   bash docker-oneclick.sh --url=https://s.example.com
#
#   # 方式 2：已克隆仓库
#   bash deploy/docker-oneclick.sh [--url=...] [--tag=v1.2.0]
#
# 参数：
#   --url=<地址>   对外访问地址（写入 PUBLIC_BASE_URL；默认 http://localhost，
#                  正式对外部署请改成你的域名或地址）
#   --tag=<版本>   镜像版本（默认 latest；可指定发布标签如 v1.2.0）
#   --dir=<目录>   部署目录（默认当前目录）
#
# 脚本行为：
#   1. 检查 docker / docker compose
#   2. 准备 docker-compose.deploy.yml 与 .env.example（缺失时下载）
#   3. 首次运行自动生成随机数据库密码、Redis 密码、管理员密码与 APP_SECRET_KEY
#      （写入 .env，权限 600，不覆盖已有 .env）
#   4. docker compose up -d 启动预构建镜像，等待 /health 就绪并打印管理员信息
#
# 环境变量覆盖：DWZ_PUBLIC_URL / DWZ_IMAGE_TAG / DWZ_RAW_BASE
# ============================================================
set -euo pipefail

RAW_BASE="${DWZ_RAW_BASE:-https://raw.githubusercontent.com/motao123/dwz-shorturl/master}"
TARGET_DIR="${PWD}"
URL_OPT=""
IMAGE_TAG="${DWZ_IMAGE_TAG:-}"
PUBLIC_URL=""
RECREATE_INIT=0

while [ $# -gt 0 ]; do
  case "$1" in
    --url=*) URL_OPT="${1#*=}" ;;
    --tag=*) IMAGE_TAG="${1#*=}" ;;
    --dir=*) TARGET_DIR="${1#*=}" ;;
    -h|--help) sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "[ERR] 未知参数：$1（使用 --help 查看用法）" >&2; exit 2 ;;
  esac
  shift
done

if ! command -v docker >/dev/null 2>&1; then
  echo "[ERR] 未找到 docker。请先安装 Docker Engine：https://docs.docker.com/engine/install/" >&2
  exit 1
fi
if ! docker compose version >/dev/null 2>&1; then
  echo "[ERR] 未找到 docker compose（需要 Docker Compose v2）。请升级 Docker 或安装 compose 插件。" >&2
  exit 1
fi

SCRIPT_PATH="${BASH_SOURCE[0]:-$0}"
SCRIPT_DIR=""
if [ -f "$SCRIPT_PATH" ]; then
  SCRIPT_DIR="$(cd "$(dirname "$SCRIPT_PATH")" 2>/dev/null && pwd || true)"
fi
REPO_DIR=""
if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/../docker-compose.deploy.yml" ]; then
  REPO_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
fi

mkdir -p "$TARGET_DIR"
cd "$TARGET_DIR"

fetch_file() { # $1 = 仓库内相对路径；若仓库目录存在则复制，否则下载到当前目录
  local rel="$1" dst
  dst="$(basename "$rel")"
  [ -f "$dst" ] && return 0
  if [ -n "$REPO_DIR" ] && [ -f "$REPO_DIR/$rel" ]; then
    cp "$REPO_DIR/$rel" "$dst"
    return 0
  fi
  echo "[..] 下载 $rel ..."
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --connect-timeout 15 "$RAW_BASE/$rel" -o "$dst"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -T 20 -t 3 -O "$dst" "$RAW_BASE/$rel"
  else
    echo "[ERR] 缺少 $rel，且系统既没有 curl 也没有 wget；请先 git clone 仓库后运行 bash deploy/docker-oneclick.sh" >&2
    exit 1
  fi
}

rand_hex() { # $1 = 随机字节数，输出 2N 位十六进制
  local bytes="${1:-16}"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex "$bytes"
  elif [ -r /dev/urandom ]; then
    od -An -N"$bytes" -tx1 /dev/urandom | tr -d ' \n'
  else
    echo "[ERR] 无法生成随机密码（缺少 openssl 与 /dev/urandom）" >&2
    exit 1
  fi
}

set_env() { # $1 = key, $2 = value；就地替换 .env 中同名项，不存在则追加
  KEY="$1" VALUE="$2" awk '
    BEGIN { k = ENVIRON["KEY"]; v = ENVIRON["VALUE"] }
    index($0, k "=") == 1 { print k "=" v; done = 1; next }
    { print }
    END { if (!done) print k "=" v }
  ' .env > .env.tmp
  mv .env.tmp .env
}

fetch_file docker-compose.deploy.yml
fetch_file .env.example

GENERATED=0
ADMIN_USERNAME_SHOWN="admin"
ADMIN_PASSWORD_SHOWN=""
if [ ! -f .env ]; then
  cp .env.example .env
  chmod 600 .env
  GENERATED=1
  MYSQL_ROOT_PASSWORD="$(rand_hex 16)"
  DB_PASSWORD="$(rand_hex 16)"
  ADMIN_PASSWORD="$(rand_hex 12)"
  REDIS_PASSWORD="$(rand_hex 16)"
  APP_SECRET_KEY="$(rand_hex 32)"
  set_env MYSQL_ROOT_PASSWORD "$MYSQL_ROOT_PASSWORD"
  set_env DB_PASSWORD "$DB_PASSWORD"
  set_env ADMIN_PASSWORD "$ADMIN_PASSWORD"
  set_env REDIS_PASSWORD "$REDIS_PASSWORD"
  set_env APP_SECRET_KEY "$APP_SECRET_KEY"
  PUBLIC_URL="${URL_OPT:-${DWZ_PUBLIC_URL:-http://localhost}}"
  set_env PUBLIC_BASE_URL "$PUBLIC_URL"
  ADMIN_PASSWORD_SHOWN="$ADMIN_PASSWORD"
else
  if [ -n "$URL_OPT" ]; then
    set_env PUBLIC_BASE_URL "$URL_OPT"
    RECREATE_INIT=1
  fi
  PUBLIC_URL="$URL_OPT"
  if [ -z "$PUBLIC_URL" ]; then
    PUBLIC_URL="$(grep -E '^PUBLIC_BASE_URL=' .env 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d ' "\r' || true)"
  fi
  PUBLIC_URL="${PUBLIC_URL:-http://localhost}"
  ADMIN_USERNAME_SHOWN="$(grep -E '^ADMIN_USERNAME=' .env 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d ' "\r' || true)"
  ADMIN_USERNAME_SHOWN="${ADMIN_USERNAME_SHOWN:-admin}"
fi

if [ -n "$IMAGE_TAG" ]; then
  export DWZ_IMAGE_TAG="$IMAGE_TAG"
  RECREATE_INIT=1
fi

COMPOSE_FILE="docker-compose.deploy.yml"
echo "[..] 启动容器（首次运行会拉取 ghcr.io 镜像，请耐心等待）..."
if [ "$RECREATE_INIT" = 1 ]; then
  docker compose -f "$COMPOSE_FILE" up -d --force-recreate init backend frontend
else
  docker compose -f "$COMPOSE_FILE" up -d
fi

HTTP_PORT="$(grep -E '^HTTP_PORT=' .env 2>/dev/null | tail -n 1 | cut -d= -f2- | tr -d ' "\r' || true)"
HTTP_PORT="${HTTP_PORT:-80}"

if command -v curl >/dev/null 2>&1; then
  printf '[..] 等待初始化与健康检查'
  READY=0
  for _ in $(seq 1 60); do
    if curl -fsS --max-time 2 "http://127.0.0.1:${HTTP_PORT}/health" >/dev/null 2>&1; then
      READY=1
      break
    fi
    printf '.'
    sleep 2
  done
  printf '\n'
  if [ "$READY" = 1 ]; then
    echo "[OK] 服务已就绪（/health 正常）"
  else
    echo "[!] 120 秒内未检测到 /health，可能仍在初始化或启动失败。请查看日志："
    echo "    cd $TARGET_DIR && docker compose -f $COMPOSE_FILE logs init"
  fi
else
  echo "[!] 未找到 curl，跳过健康检查；请执行：cd $TARGET_DIR && docker compose -f $COMPOSE_FILE logs init"
fi

BASE_URL="${PUBLIC_URL%/}"
echo
echo "==================== 部署信息 ===================="
echo "部署目录  : $TARGET_DIR"
echo "对外地址  : $PUBLIC_URL"
echo "管理后台  : ${BASE_URL}/admin/"
echo "会员中心  : ${BASE_URL}/member/"
echo "健康检查  : ${BASE_URL}/health"
if [ "$GENERATED" = 1 ]; then
  echo "管理员账号: ${ADMIN_USERNAME_SHOWN}"
  echo "管理员密码: ${ADMIN_PASSWORD_SHOWN}"
  echo "（以上密码已写入 $TARGET_DIR/.env，请妥善保存）"
else
  echo "管理员账号与密码：沿用已有 .env（$TARGET_DIR/.env 中的 ADMIN_USERNAME / ADMIN_PASSWORD）"
fi
echo "初始化日志: cd $TARGET_DIR && docker compose -f $COMPOSE_FILE logs init"
echo "==================================================="

if printf '%s' "$PUBLIC_URL" | grep -Eq 'localhost|127\.0\.0\.1'; then
  echo
  echo "[提示] 当前 PUBLIC_BASE_URL=$PUBLIC_URL 仅适合本机访问。对外部署请改为真实域名或公网地址后重新执行："
  echo "       cd $TARGET_DIR && bash $0 --url=https://你的域名"
  echo "       （或编辑 .env 后执行 docker compose -f $COMPOSE_FILE up -d --force-recreate init backend frontend）"
fi
