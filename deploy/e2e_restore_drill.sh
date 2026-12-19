#!/usr/bin/env bash
# ============================================================
# E2E 备份→恢复演练（宿主侧执行，对接一次性隔离栈的 MySQL）
#
# 与 CNB 的 deploy/ci_backup_drill.sh 同目的：证明 deploy/backup.sh 产出的
# dump 真的能被 deploy/restore.sh --check 导回并核对表数量。区别是本脚本
# 不启动临时 mysqld，而是连接 deploy/e2e.sh 隔离栈发布的 127.0.0.1 端口，
# 因此可在 GitHub Actions 的 ubuntu-latest 上直接跑（宿主已有 bash/flock/
# gzip，执行前只需安装 mysql/mysqldump 客户端）。
#
# 由 deploy/e2e.sh 在 E2E_RESTORE_DRILL=1 时调用；只用于一次性 E2E 栈，
# 切勿指向生产库。
#
# 环境变量：
#   DB_HOST       默认 127.0.0.1
#   DB_PORT       默认 18089（与 e2e.sh 暴露的端口一致）
#   DB_ROOT_PASS  必填（隔离栈 MySQL root 口令）
# ============================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DB_HOST="${DB_HOST:-127.0.0.1}"
DB_PORT="${DB_PORT:-18089}"
DB_ROOT_PASS="${DB_ROOT_PASS:?需要 DB_ROOT_PASS}"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

MYSQL_PWD="$DB_ROOT_PASS" mysql -h"$DB_HOST" -P"$DB_PORT" -uroot --protocol=TCP -e \
  "DROP DATABASE IF EXISTS dwz_drill_admin;
   DROP DATABASE IF EXISTS dwz_drill_public;
   CREATE DATABASE dwz_drill_admin CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
   CREATE DATABASE dwz_drill_public CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
MYSQL_PWD="$DB_ROOT_PASS" mysql -h"$DB_HOST" -P"$DB_PORT" -uroot --protocol=TCP dwz_drill_admin \
  < "$ROOT/backend/migrations/schema.sql"
MYSQL_PWD="$DB_ROOT_PASS" mysql -h"$DB_HOST" -P"$DB_PORT" -uroot --protocol=TCP dwz_drill_public \
  < "$ROOT/backend/migrations/public_schema.sql"

export DB_HOST DB_PORT
export DB_ADMIN_USER=root DB_ADMIN_PASS="$DB_ROOT_PASS" DB_ADMIN_NAME=dwz_drill_admin
export DB_PUBLIC_USER=root DB_PUBLIC_PASS="$DB_ROOT_PASS" DB_PUBLIC_NAME=dwz_drill_public
export BACKUP_DIR="$WORK/backups"
export RESTORE_DIR="$BACKUP_DIR"
export DRILL_STATUS_FILE="$BACKUP_DIR/restore_drill.json"
mkdir -p "$BACKUP_DIR"

echo "--- 备份（deploy/backup.sh）"
bash "$ROOT/deploy/backup.sh"
for f in "$BACKUP_DIR"/dwz_drill_admin-*.sql.gz "$BACKUP_DIR"/dwz_drill_public-*.sql.gz; do
  [ -s "$f" ] || { echo "备份产物缺失或为空：$f" >&2; exit 1; }
  gzip -t "$f"
done
echo "备份产物存在且 gzip 合法"

echo "--- 恢复演练（deploy/restore.sh --check）"
bash "$ROOT/deploy/restore.sh" --check
[ -s "$DRILL_STATUS_FILE" ] || { echo "恢复演练未写出状态文件：$DRILL_STATUS_FILE" >&2; exit 1; }
grep -q '"status"[[:space:]]*:[[:space:]]*"pass"' "$DRILL_STATUS_FILE" \
  || { echo "演练状态不是 pass：" >&2; cat "$DRILL_STATUS_FILE" >&2; exit 1; }
grep -q '"checked"[[:space:]]*:[[:space:]]*\["dwz_drill_admin","dwz_drill_public"\]' "$DRILL_STATUS_FILE" \
  || { echo "演练状态未覆盖两个演练库：" >&2; cat "$DRILL_STATUS_FILE" >&2; exit 1; }
if grep -qF -e "$DB_ROOT_PASS" -e "$WORK" "$DRILL_STATUS_FILE" || grep -qE '/tmp/|/home/|/var/' "$DRILL_STATUS_FILE"; then
  echo "演练状态文件包含口令或绝对路径：" >&2; cat "$DRILL_STATUS_FILE" >&2; exit 1
fi
echo "恢复演练 PASS（状态文件已生成且不含敏感信息）"

echo "--- 残档防护：截断的 dump 必须被拒绝"
printf 'CREATE TABLE t(id int);\n' | gzip -9 > "$WORK/truncated.sql.gz"
if bash "$ROOT/deploy/restore.sh" --admin-only --check --file="$WORK/truncated.sql.gz" >/dev/null 2>&1; then
  echo "截断 dump 被误判为有效备份" >&2
  exit 1
fi
echo "截断 dump 被正确拒绝"

echo "--- 隔离防护：--databases 格式 dump 带 USE 指令时也不能写入线上库"
PLAIN_ADMIN="$(ls "$WORK/backups"/dwz_drill_admin-*.sql.gz | sort | tail -1)"
{
  echo 'CREATE DATABASE IF NOT EXISTS `dwz_drill_admin`;'
  echo 'USE `dwz_drill_admin`;'
  gzip -dc "$PLAIN_ADMIN"
  echo 'CREATE TABLE leak_marker (id INT);'
} | gzip -9 > "$WORK/use-live.sql.gz"
bash "$ROOT/deploy/restore.sh" --admin-only --check --file="$WORK/use-live.sql.gz"
leak=$(MYSQL_PWD="$DB_ROOT_PASS" mysql -h"$DB_HOST" -P"$DB_PORT" -uroot --protocol=TCP -N -B -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='dwz_drill_admin' AND table_name='leak_marker'")
[ "$leak" = "0" ] || { echo "restore.sh --check 把 USE 语句后的内容写入了线上库（leak_marker 存在）" >&2; exit 1; }
echo "演练未写入线上库（USE 指令已隔离）"

echo "--- 加密备份 + 恢复演练（新增：AES-256 + .sha256）"
ENC_DIR="$WORK/backups-enc"
mkdir -p "$ENC_DIR"
ENC_KEY="dwz-e2e-encryption-key-2026"
BACKUP_ENCRYPTION_KEY="$ENC_KEY" BACKUP_DIR="$ENC_DIR" bash "$ROOT/deploy/backup.sh"
for f in "$ENC_DIR"/dwz_drill_admin-*.sql.gz.enc "$ENC_DIR"/dwz_drill_public-*.sql.gz.enc; do
  [ -s "$f" ] || { echo "加密备份产物缺失或为空：$f" >&2; exit 1; }
  [ -s "$f.sha256" ] || { echo "缺少校验和文件：$f.sha256" >&2; exit 1; }
  # 密文不应是明文 gzip 魔数（1f 8b）开头
  [ "$(head -c 2 "$f" | od -An -tx1 | tr -d ' \n')" != "1f8b" ] || { echo "加密备份仍是明文 gzip：$f" >&2; exit 1; }
done
if ls "$ENC_DIR"/*.sql.gz >/dev/null 2>&1; then echo "加密模式下不应出现明文 .sql.gz 备份" >&2; exit 1; fi
echo "加密产物存在、非明文且带 sha256 校验文件"

export BACKUP_ENCRYPTION_KEY="$ENC_KEY"
export BACKUP_DIR="$ENC_DIR" RESTORE_DIR="$ENC_DIR" DRILL_STATUS_FILE="$ENC_DIR/restore_drill.json"

if BACKUP_ENCRYPTION_KEY="" bash "$ROOT/deploy/restore.sh" --check >/dev/null 2>&1; then
  echo "未提供密钥却通过了加密备份演练" >&2; exit 1
fi
if BACKUP_ENCRYPTION_KEY="wrong-key" bash "$ROOT/deploy/restore.sh" --check >/dev/null 2>&1; then
  echo "错误密钥却通过了加密备份演练" >&2; exit 1
fi
BACKUP_ENCRYPTION_KEY="$ENC_KEY" bash "$ROOT/deploy/restore.sh" --check
grep -q '"status"[[:space:]]*:[[:space:]]*"pass"' "$DRILL_STATUS_FILE" \
  || { echo "加密备份演练状态不是 pass：" >&2; cat "$DRILL_STATUS_FILE" >&2; exit 1; }
echo "加密备份恢复演练 PASS（缺密钥/错密钥均被拒绝）"

ENC_ADMIN="$(ls "$ENC_DIR"/dwz_drill_admin-*.sql.gz.enc | sort | tail -1)"
cp "$ENC_ADMIN" "$WORK/tampered.sql.gz.enc"
cp "$ENC_ADMIN.sha256" "$WORK/tampered.sql.gz.enc.sha256"
printf 'x' >> "$WORK/tampered.sql.gz.enc"
if BACKUP_ENCRYPTION_KEY="$ENC_KEY" bash "$ROOT/deploy/restore.sh" --admin-only --check --file="$WORK/tampered.sql.gz.enc" >/dev/null 2>&1; then
  echo "篡改后的加密备份被误判为有效" >&2; exit 1
fi
echo "校验和不匹配的加密备份被正确拒绝"
