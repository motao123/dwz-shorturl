#!/usr/bin/env bash
# 将生产备份卷中的加密备份同步到异地（rclone，默认只增不删）。
#
# 依赖：
#   - 运行在 docker compose 的 backup_data 卷所在宿主机；
#   - Docker 可拉取 rclone/rclone:${RCLONE_IMAGE_TAG}；
#   - 已配置 rclone remote / 对象存储凭据（root 600 文件）。
#
# 配置（环境变量，或从 OFFSITE_ENV_FILE 读取，默认 /data/dwz/offsite/offsite.env）：
#   OFFSITE_RCLONE_REMOTE   必填，例如 s3dwz:dwz-backups/compose
#   OFFSITE_RCLONE_CONFIG   可选，rclone 配置文件路径（S3/OSS/COS 等需要）
#   BACKUP_VOLUME           默认 dwz-shorturl_backup_data
#   RCLONE_IMAGE_TAG        默认 1.68.2
#   OFFSITE_LOG_FILE        默认 /data/dwz/offsite/offsite-sync.log
#   OFFSITE_LOCK_FILE       默认 /data/dwz/offsite/offsite-sync.lock
#
# 测试用（非生产）：OFFSITE_TEST_MOUNT_DIR=/data/dwz/offsite/test-target
# 会把该目录挂到容器的 /offsite-test，可把 OFFSITE_RCLONE_REMOTE 设为 /offsite-test
# 验证复制逻辑，不涉及任何外部网络。
#
# 只同步 *.sql.gz.enc、对应的 *.sha256 与 restore_drill.json；不推送明文备份，
# 不删除远端已有文件（远端保留策略由对象存储生命周期/版本控制负责）。
set -euo pipefail

ENV_FILE="${OFFSITE_ENV_FILE:-/data/dwz/offsite/offsite.env}"
if [ -f "$ENV_FILE" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
fi

OFFSITE_REMOTE="${OFFSITE_RCLONE_REMOTE:-}"
if [ -z "$OFFSITE_REMOTE" ]; then
  echo "offsite: OFFSITE_RCLONE_REMOTE 未配置（参考 /data/dwz/offsite/offsite.env.example）" >&2
  exit 2
fi

BACKUP_VOLUME="${BACKUP_VOLUME:-dwz-shorturl_backup_data}"
RCLONE_IMAGE_TAG="${RCLONE_IMAGE_TAG:-1.68.2}"
RCLONE_IMAGE="rclone/rclone:${RCLONE_IMAGE_TAG}"
RCLONE_CONFIG="${OFFSITE_RCLONE_CONFIG:-}"
TEST_MOUNT_DIR="${OFFSITE_TEST_MOUNT_DIR:-}"
LOG_FILE="${OFFSITE_LOG_FILE:-/data/dwz/offsite/offsite-sync.log}"
LOCK_FILE="${OFFSITE_LOCK_FILE:-/data/dwz/offsite/offsite-sync.lock}"

mkdir -p "$(dirname "$LOG_FILE")" "$(dirname "$LOCK_FILE")"
exec 9>"$LOCK_FILE"
if ! flock -n 9; then
  echo "offsite: 上一次同步仍在运行，跳过" >&2
  exit 0
fi

log() {
  printf '[%s] %s\n' "$(date '+%F %T %Z')" "$*" | tee -a "$LOG_FILE"
}

# 统一构造 docker run 参数：备份卷只读挂载；rclone 配置与测试目标按需挂载。
DOCKER_ARGS=(--rm --network host -v "${BACKUP_VOLUME}:/backups:ro")
RCLONE_OPTS=()
if [ -n "$RCLONE_CONFIG" ]; then
  if [ ! -f "$RCLONE_CONFIG" ]; then
    log "ERROR rclone 配置文件不存在：$RCLONE_CONFIG"
    exit 2
  fi
  DOCKER_ARGS+=(-v "${RCLONE_CONFIG}:/config/rclone/rclone.conf:ro")
  RCLONE_OPTS+=(--config /config/rclone/rclone.conf)
fi
if [ -n "$TEST_MOUNT_DIR" ]; then
  mkdir -p "$TEST_MOUNT_DIR"
  DOCKER_ARGS+=(-v "${TEST_MOUNT_DIR}:/offsite-test:rw")
fi

INCLUDES=(--include '*.sql.gz.enc' --include '*.sql.gz.enc.sha256' --include 'restore_drill.json')

log "START target=${OFFSITE_REMOTE} volume=${BACKUP_VOLUME} image=${RCLONE_IMAGE}"
if ! docker run "${DOCKER_ARGS[@]}" "$RCLONE_IMAGE" copy /backups "$OFFSITE_REMOTE" \
  "${INCLUDES[@]}" ${RCLONE_OPTS[@]+"${RCLONE_OPTS[@]}"} --log-level INFO --stats-one-line --stats 5s 2>&1 | tee -a "$LOG_FILE"; then
  log "ERROR rclone copy 失败"
  exit 1
fi

# 一次性核对源/远端包含的文件（--one-way 忽略远端历史保留的额外文件）。
if ! docker run "${DOCKER_ARGS[@]}" "$RCLONE_IMAGE" check /backups "$OFFSITE_REMOTE" \
  "${INCLUDES[@]}" ${RCLONE_OPTS[@]+"${RCLONE_OPTS[@]}"} --one-way --log-level ERROR 2>&1 | tee -a "$LOG_FILE"; then
  log "ERROR rclone check 失败"
  exit 1
fi
log "OK offsite sync completed (copy + one-way check)"
