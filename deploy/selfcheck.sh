#!/usr/bin/env bash
# ============================================================
# DWZ 短网址 · 部署自检
#
# 用法（在运行中的 compose 部署目录执行）：
#   bash deploy/selfcheck.sh
#   COMPOSE_PROJECT=xxx COMPOSE_FILE=... ENV_FILE=... BASE_URL=... bash deploy/selfcheck.sh
#
# 覆盖：容器状态、HTTP 健康与关键页面、安全响应头（HSTS 条件输出）、
#       API Cache-Control: no-store、数据库迁移与新增列、Redis、后端 config.yaml
#       的会员密钥/Redis 配置、SMTP 配置、备份目录与最近备份时间。
# 输出 PASS / WARN / FAIL；仅存在 FAIL 时退出码为 1（WARN 不阻断，例如未配置
# SMTP 或尚未产生备份）。不输出任何口令、密钥或连接串。
# ============================================================
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

PASS=0; WARN=0; FAIL=0
pass() { echo "  [PASS] $*"; PASS=$((PASS + 1)); }
warn() { echo "  [WARN] $*"; WARN=$((WARN + 1)); }
fail() { echo "  [FAIL] $*"; FAIL=$((FAIL + 1)); }

if ! command -v docker >/dev/null 2>&1; then
  echo "未找到 docker，无法执行部署自检" >&2
  exit 2
fi

COMPOSE_FILE="${COMPOSE_FILE:-}"
if [ -z "$COMPOSE_FILE" ]; then
  if [ -f docker-compose.yml ]; then
    COMPOSE_FILE="docker-compose.yml"
  elif [ -f deploy/docker-compose.yml ]; then
    COMPOSE_FILE="deploy/docker-compose.yml"
  else
    echo "找不到 docker-compose.yml（当前目录：$ROOT）" >&2
    exit 2
  fi
fi
ENV_FILE="${ENV_FILE:-.env}"
PROJECT_ARGS=()
[ -n "${COMPOSE_PROJECT:-}" ] && PROJECT_ARGS+=(-p "$COMPOSE_PROJECT")
ENV_ARGS=()
[ -f "$ENV_FILE" ] && ENV_ARGS+=(--env-file "$ENV_FILE")
dc() { docker compose "${PROJECT_ARGS[@]}" -f "$COMPOSE_FILE" "${ENV_ARGS[@]}" "$@"; }

envval() {
  local key="$1" def="${2:-}" line=""
  if [ -f "$ENV_FILE" ]; then
    line=$(grep -E "^${key}=" "$ENV_FILE" | tail -1 | cut -d= -f2- || true)
  fi
  line="${line%\"}"; line="${line#\"}"; line="${line%\'}"; line="${line#\'}"
  if [ -n "$line" ]; then printf '%s' "$line"; else printf '%s' "$def"; fi
}

echo "== DWZ 部署自检 =="
echo "compose: $COMPOSE_FILE | project: ${COMPOSE_PROJECT:-<default>} | env: $ENV_FILE"

# ---------- 1. 配置文件权限 ----------
if [ -f "$ENV_FILE" ]; then
  perm=$(stat -c '%a' "$ENV_FILE" 2>/dev/null || stat -f '%Lp' "$ENV_FILE" 2>/dev/null || echo "")
  case "$perm" in
    600|400) pass ".env 权限为 $perm" ;;
    "") warn "无法读取 .env 权限，请确认仅属主可读" ;;
    *) warn ".env 权限为 $perm，建议 chmod 600（含数据库/管理员口令）" ;;
  esac
else
  warn "未找到环境文件 $ENV_FILE（若通过系统环境变量提供配置可忽略）"
fi

# ---------- 2. 容器与健康状态 ----------
running_ok=1
for svc in mysql redis backend frontend; do
  cid=$(dc ps -q "$svc" 2>/dev/null | head -1 || true)
  if [ -z "$cid" ]; then
    fail "服务 $svc 未创建/未运行"
    running_ok=0
    continue
  fi
  state=$(docker inspect -f '{{.State.Status}}' "$cid" 2>/dev/null || echo unknown)
  # 容器刚起来时 Docker healthcheck 可能仍是 starting（首个探测周期未到）；
  # 等待最多 60 秒让它收敛为 healthy/unhealthy，避免把「启动中」误判为故障。
  health=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$cid" 2>/dev/null || echo unknown)
  if [ "$state" = "running" ] && [ "$health" = "starting" ]; then
    for _ in $(seq 1 60); do
      sleep 1
      health=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$cid" 2>/dev/null || echo unknown)
      [ "$health" = "starting" ] || break
    done
  fi
  if [ "$state" = "running" ] && { [ "$health" = "healthy" ] || [ "$health" = "none" ]; }; then
    pass "服务 $svc 运行中（health=$health）"
  else
    fail "服务 $svc 状态异常（state=$state health=$health）"
    running_ok=0
  fi
done
init_cid=$(dc ps -a -q init 2>/dev/null | head -1 || true)
if [ -n "$init_cid" ]; then
  init_code=$(docker inspect -f '{{.State.ExitCode}}' "$init_cid" 2>/dev/null || echo unknown)
  if [ "$init_code" = "0" ]; then
    pass "初始化容器 init 已成功退出（exit=0）"
  else
    fail "初始化容器 init 退出码 $init_code（查看：docker compose logs init）"
  fi
else
  warn "未找到 init 容器记录（非一键 compose 部署可忽略）"
fi

# ---------- 3. HTTP 健康、页面与安全响应头 ----------
HTTP_PORT=$(envval HTTP_PORT 80)
BASE_URL="${BASE_URL:-http://127.0.0.1:${HTTP_PORT}}"
if [ "$running_ok" -eq 1 ]; then
  if curl -fsS --max-time 6 "$BASE_URL/health" 2>/dev/null | grep -q '"status":"ok"'; then
    pass "GET /health 返回 200 且 status=ok"
  else
    fail "GET $BASE_URL/health 不可用或未返回 ok"
  fi
  for p in /admin/ /member/; do
    code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 6 "$BASE_URL$p" 2>/dev/null || echo 000)
    if [ "$code" = "200" ]; then pass "GET $p -> 200"; else fail "GET $p -> $code（期望 200）"; fi
  done

  headers=$(curl -sS -D - -o /dev/null --max-time 6 "$BASE_URL/" 2>/dev/null | tr -d '\r' || true)
  for h in "X-Content-Type-Options" "X-Frame-Options" "Content-Security-Policy" "Referrer-Policy" \
           "Cross-Origin-Opener-Policy" "X-Permitted-Cross-Domain-Policies"; do
    if printf '%s\n' "$headers" | grep -qi "^$h:"; then
      pass "首页响应头包含 $h"
    else
      fail "首页响应头缺少 $h"
    fi
  done
  if printf '%s\n' "$BASE_URL" | grep -q '^https://'; then
    if printf '%s\n' "$headers" | grep -qi '^Strict-Transport-Security:'; then
      pass "HTTPS 响应发送 Strict-Transport-Security"
    else
      fail "HTTPS 响应缺少 Strict-Transport-Security"
    fi
  else
    if printf '%s\n' "$headers" | grep -qi '^Strict-Transport-Security:'; then
      fail "明文 HTTP 响应不应发送 HSTS（应仅在 HTTPS 时输出）"
    else
      pass "明文 HTTP 响应未发送 HSTS（按协议条件输出正常）"
    fi
  fi

  # P3-3：CSP 已收紧，style-src 不得再包含 'unsafe-inline'（内联 style 属性与
  # <style> 元素都被拦；品牌页仅凭 assets/brand.css 的 sha256 放行）。
  csp_line=$(printf '%s\n' "$headers" | grep -i '^content-security-policy:' | head -1)
  if printf '%s' "$csp_line" | grep -qi "unsafe-inline"; then
    fail "CSP 仍包含 unsafe-inline（P3-3 要求 style-src 收紧）"
  elif printf '%s' "$csp_line" | grep -qE "style-src 'self'(' sha256-[A-Za-z0-9+/]{43}=)?"; then
    pass "CSP style-src 已收紧（无 unsafe-inline）"
  else
    fail "CSP style-src 不符合预期：$csp_line"
  fi
  if printf '%s' "$csp_line" | grep -qi "script-src 'self'"; then
    pass "CSP script-src 仅允许 'self'"
  else
    fail "CSP script-src 未限制为 'self'：$csp_line"
  fi
  if printf '%s' "$csp_line" | grep -qi "object-src 'none'"; then
    pass "CSP 禁止 object-src"
  else
    fail "CSP 缺少 object-src 'none'"
  fi

  api_out=$(curl -sS -D - -o /dev/null --max-time 6 "$BASE_URL/admin/api/auth/me" 2>/dev/null | tr -d '\r' || true)
  api_code=$(printf '%s\n' "$api_out" | awk 'NR==1{print $2}')
  if [ "$api_code" = "401" ] && printf '%s\n' "$api_out" | grep -qi '^cache-control:.*no-store'; then
    pass "管理 API 未登录返回 401 且带 Cache-Control: no-store"
  elif printf '%s\n' "$api_out" | grep -qi '^cache-control:.*no-store'; then
    pass "管理 API 带 Cache-Control: no-store（HTTP $api_code）"
  else
    fail "管理 API 缺少 Cache-Control: no-store"
  fi
else
  warn "跳过 HTTP 检查（服务未全部运行）"
fi

# ---------- 4. 数据库迁移与关键列 ----------
if cid=$(dc ps -q mysql 2>/dev/null | head -1) && [ -n "$cid" ]; then
  db_q() {
    dc exec -T -e DWZ_SQL="$1" mysql sh -c \
      'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql --default-character-set=utf8mb4 -uroot -N -B "$MYSQL_DATABASE" -e "$DWZ_SQL"' 2>/dev/null | tr -d '\r' || true
  }
  mig=$(db_q "SELECT COUNT(*) FROM schema_migrations WHERE version IN ('add_webhooks.sql','add_p1_p2_enhancements.sql','add_p2_enhancements.sql','fix_webhook_secret_column.sql','add_guest_claim_token.sql','add_api_key_webhook_update_permissions.sql','add_violation_report_fields.sql','add_violation_feedback.sql','add_audit_log_retention.sql','add_link_limits.sql','php/add_member_security.sql','add_site_seo_config.sql','add_smtp_config.sql','add_admin_require_2fa.sql','add_email_outbox.sql','add_link_health.sql','add_admin_sessions.sql','add_workspaces.sql','add_webhook_jobs.sql','add_analytics_trust.sql','add_link_rules.sql','add_oidc.sql','add_growth_features.sql','add_v120_features.sql','add_v121_enterprise_growth.sql','add_v124_member_growth.sql','add_v126_member_extras.sql','add_v128_multiseg_paths.sql','add_v138_notification_channels.sql','add_v139_utm_attribution.sql','add_v140_link_tags.sql','add_v141_special_redirects.sql')")
  if [ "$mig" = "32" ]; then
    pass "关键迁移均已记录（32/32）"
  else
    fail "关键迁移缺失（$mig/32）：请运行 backend/cmd/migrate -config <backend config> -migrations backend/migrations"
  fi
  notify_tbl=$(db_q "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='notification_channels'")
  if [ "$notify_tbl" = "1" ]; then
    pass "通知渠道表已创建（1/1）"
  else
    fail "缺少 notification_channels 表：请运行迁移 add_v138_notification_channels.sql"
  fi
  tag_tbls=$(db_q "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN ('tags','short_url_tags')")
  if [ "$tag_tbls" = "2" ]; then
    pass "链接标签表已创建（2/2）"
  else
    fail "缺少 tags / short_url_tags 表（$tag_tbls/2）：请运行迁移 add_v140_link_tags.sql"
  fi
  fb_cols=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='domains' AND COLUMN_NAME IN ('fallback_invalid_url','fallback_expired_url','fallback_exhausted_url')")
  if [ "$fb_cols" = "3" ]; then
    pass "域名失效兜底列齐全（3/3）"
  else
    fail "缺少域名失效兜底列（$fb_cols/3）：请运行迁移 add_v141_special_redirects.sql"
  fi
  cols=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND ((TABLE_NAME='webhooks' AND COLUMN_NAME='secret_rotated_at') OR (TABLE_NAME='short_urls' AND COLUMN_NAME IN ('claim_token_hash','start_at','max_visits','visit_count','health_status','health_http_status','health_error','health_final_url','health_fail_count','health_checked_at')) OR (TABLE_NAME='violation_reviews' AND COLUMN_NAME IN ('uid','detail','contact','ticket','feedback_result','feedback_note','notify_status')) OR (TABLE_NAME='members' AND COLUMN_NAME IN ('totp_secret','totp_enabled','totp_recovery_codes','totp_enabled_at')) OR (TABLE_NAME='member_sessions' AND COLUMN_NAME='session_id') OR (TABLE_NAME='click_logs' AND COLUMN_NAME IN ('utm_source','utm_medium','utm_campaign','utm_term','utm_content')))")
  if [ "$cols" = "28" ]; then
    pass "Webhook/游客认领/举报反馈/链接限制/健康巡检/会员两步验证与会话/UTM 快照字段齐全（28/28）"
  else
    fail "关键列缺失（$cols/28）：请执行迁移"
  fi
  seo_cfg=$(db_q "SELECT COUNT(*) FROM system_configs WHERE config_key IN ('site.name','site.icp','site.police_icp','site.contact_email','site.copyright','seo.title','seo.description','seo.keywords','seo.og_title','seo.og_description','seo.og_image','seo.robots','seo.twitter_card','seo.baidu_verify','seo.google_verify','seo.bing_verify','seo.baidu_tongji_id','seo.ga_id')")
  if [ "$seo_cfg" = "18" ]; then
    pass "站点信息与 SEO 配置项齐全（18/18）"
  else
    fail "站点/SEO 配置缺失（$seo_cfg/18）：请运行迁移 add_site_seo_config.sql"
  fi
  smtp_cfg=$(db_q "SELECT COUNT(*) FROM system_configs WHERE config_key IN ('smtp.enabled','smtp.host','smtp.port','smtp.ssl','smtp.user','smtp.password','smtp.from','smtp.from_name')")
  if [ "$smtp_cfg" = "8" ]; then
    pass "邮件推送配置项齐全（8/8）"
  else
    fail "邮件推送配置缺失（$smtp_cfg/8）：请运行迁移 add_smtp_config.sql"
  fi
  sec_2fa=$(db_q "SELECT COUNT(*) FROM system_configs WHERE config_key='security.admin_require_2fa'")
  if [ "$sec_2fa" = "1" ]; then
    pass "强制管理员两步验证配置项齐全（1/1）"
  else
    fail "强制管理员两步验证配置缺失：请运行迁移 add_admin_require_2fa.sql"
  fi
  mail_tbl=$(db_q "SELECT COUNT(*) FROM information_schema.tables WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='email_deliveries'")
  if [ "$mail_tbl" = "1" ]; then
    pass "邮件投递 outbox 表已创建"
  else
    fail "缺少 email_deliveries 表：请运行迁移 add_email_outbox.sql"
  fi
  admin_sessions_tbl=$(db_q "SELECT COUNT(*) FROM information_schema.tables WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='admin_sessions'")
  if [ "$admin_sessions_tbl" = "1" ]; then
    pass "管理员登录会话表已创建"
  else
    fail "缺少 admin_sessions 表：请运行迁移 add_admin_sessions.sql"
  fi
  step_up_cfg=$(db_q "SELECT COUNT(*) FROM system_configs WHERE config_key='security.admin_step_up'")
  if [ "$step_up_cfg" = "1" ]; then
    pass "高风险操作二次验证配置项齐全（1/1）"
  else
    fail "高风险操作二次验证配置缺失：请运行迁移 add_admin_sessions.sql"
  fi
  ws_tbls=$(db_q "SELECT COUNT(*) FROM information_schema.tables WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN ('workspaces','workspace_members','webhook_jobs')")
  if [ "$ws_tbls" = "3" ]; then
    pass "工作区与 Webhook 投递队列表已创建（3/3）"
  else
    fail "缺少工作区/Webhook 队列数据表（$ws_tbls/3）：请运行迁移 add_workspaces.sql、add_webhook_jobs.sql"
  fi
  ws_cols=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND COLUMN_NAME='workspace_id' AND TABLE_NAME IN ('short_urls','domains','api_keys','webhooks','audit_logs')")
  if [ "$ws_cols" = "5" ]; then
    pass "业务表工作区归属字段齐全（5/5）"
  else
    fail "工作区归属字段缺失（$ws_cols/5）：请运行迁移 add_workspaces.sql"
  fi
  trust_col=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='click_logs' AND COLUMN_NAME='is_bot'")
  if [ "$trust_col" = "1" ]; then
    pass "点击日志机器人标记字段已创建（is_bot）"
  else
    fail "缺少 click_logs.is_bot 列：请运行迁移 add_analytics_trust.sql"
  fi
  trust_cfg=$(db_q "SELECT COUNT(*) FROM system_configs WHERE config_key IN ('analytics.filter_bots','analytics.ip_storage_mode')")
  if [ "$trust_cfg" = "2" ]; then
    pass "统计可信与隐私配置项齐全（2/2）"
  else
    fail "统计可信/隐私配置缺失（$trust_cfg/2）：请运行迁移 add_analytics_trust.sql"
  fi
  rules_tbl=$(db_q "SELECT COUNT(*) FROM information_schema.tables WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='link_rules'")
  if [ "$rules_tbl" = "1" ]; then
    pass "条件重定向规则表已创建（link_rules）"
  else
    fail "缺少 link_rules 表：请运行迁移 add_link_rules.sql"
  fi
  oidc_cols=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='users' AND COLUMN_NAME IN ('oidc_subject','oidc_issuer')")
  if [ "$oidc_cols" = "2" ]; then
    pass "管理员 OIDC 身份绑定字段已创建（oidc_subject / oidc_issuer）"
  else
    fail "缺少 users.oidc_subject/oidc_issuer 列（$oidc_cols/2）：请运行迁移 add_oidc.sql"
  fi
  oidc_cfg=$(db_q "SELECT COUNT(*) FROM system_configs WHERE config_key LIKE 'security.oidc\_%'")
  if [ "$oidc_cfg" = "9" ]; then
    pass "企业单点登录配置项齐全（9/9）"
  else
    fail "OIDC 配置项缺失（$oidc_cfg/9）：请运行迁移 add_oidc.sql"
  fi
  growth_cols=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='short_urls' AND COLUMN_NAME IN ('forward_query','og_title','og_description','og_image')")
  if [ "$growth_cols" = "4" ]; then
    pass "短链查询透传与 OG 预览字段已创建（4/4）"
  else
    fail "缺少 short_urls 透传/OG 字段（$growth_cols/4）：请运行迁移 add_growth_features.sql"
  fi
  demo_col=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='short_urls' AND COLUMN_NAME='is_demo'")
  v120_tbls=$(db_q "SELECT COUNT(*) FROM information_schema.tables WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN ('report_schedules','utm_presets','og_images')")
  if [ "$demo_col" = "1" ] && [ "$v120_tbls" = "3" ]; then
    pass "定时报表/UTM 预设/OG 图片本地上传与示例数据标记已创建（1 列 + 3 表）"
  else
    fail "缺少 v1.20 数据对象（is_demo=$demo_col/1，新表 $v120_tbls/3）：请运行迁移 add_v120_features.sql"
  fi
  v121_cols=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND ((TABLE_NAME='users' AND COLUMN_NAME IN ('saml_subject','saml_issuer','scim_external_id','scim_user_name')) OR (TABLE_NAME='roles' AND COLUMN_NAME='scim_external_id') OR (TABLE_NAME='short_urls' AND COLUMN_NAME='conv_track') OR (TABLE_NAME='click_logs' AND COLUMN_NAME='click_id'))")
  v121_tbls=$(db_q "SELECT COUNT(*) FROM information_schema.tables WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN ('saml_sp_keys','conversions','bio_pages','bio_links')")
  v121_cfg=$(db_q "SELECT COUNT(*) FROM system_configs WHERE config_key LIKE 'security.saml\_%' OR config_key LIKE 'security.scim\_%'")
  if [ "$v121_cols" = "7" ] && [ "$v121_tbls" = "4" ] && [ "$v121_cfg" = "13" ]; then
    pass "SAML/SCIM 身份字段、SP 密钥/转化/个人主页表与配置项已创建（7 列 + 4 表 + 13 项）"
  else
    fail "缺少 v1.21 数据对象（列 $v121_cols/7，表 $v121_tbls/4，配置 $v121_cfg/13）：请运行迁移 add_v121_enterprise_growth.sql"
  fi
  v124_col=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='og_images' AND COLUMN_NAME='member_id'")
  if [ "$v124_col" = "1" ]; then
    pass "会员 OG 图片归属字段已创建（og_images.member_id）"
  else
    fail "缺少 og_images.member_id 列：请运行迁移 add_v124_member_growth.sql"
  fi
  v126_cols=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND ((TABLE_NAME='bio_pages' AND COLUMN_NAME='member_id') OR (TABLE_NAME='utm_presets' AND COLUMN_NAME='member_id'))")
  v126_idx=$(db_q "SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='utm_presets' AND INDEX_NAME='uk_utm_presets_scope_name'")
  if [ "$v126_cols" = "2" ] && [ "$v126_idx" = "3" ]; then
    pass "会员个人主页/UTM 预设归属字段与作用域唯一约束已创建（2 列 + 1 索引）"
  else
    fail "缺少 v1.26 数据对象（member_id 列 $v126_cols/2，作用域唯一索引列 $v126_idx/3）：请运行迁移 add_v126_member_extras.sql"
  fi
  v128_col=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='short_urls' AND COLUMN_NAME='forward_path'")
  v128_uid=$(db_q "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND COLUMN_NAME='uid' AND CHARACTER_MAXIMUM_LENGTH >= 64 AND ((TABLE_NAME='short_urls') OR (TABLE_NAME='wjoy_log') OR (TABLE_NAME='violation_reviews') OR (TABLE_NAME='conversions'))")
  if [ "$v128_col" = "1" ] && [ "$v128_uid" = "4" ]; then
    pass "多段短码与额外路径转发字段已创建（forward_path + 4 个 uid 列放宽到 64）"
  else
    fail "缺少 v1.28 数据对象（forward_path=$v128_col/1，uid 64 位列 $v128_uid/4）：请运行迁移 add_v128_multiseg_paths.sql"
  fi
else
  warn "未找到 mysql 容器，跳过数据库迁移检查"
fi

# ---------- 5. Redis ----------
if cid=$(dc ps -q redis 2>/dev/null | head -1) && [ -n "$cid" ]; then
  pong=$(dc exec -T redis sh -c 'REDISCLI_AUTH="$REDIS_PASSWORD" redis-cli ping' 2>/dev/null | tr -d '\r' || true)
  if [ "$pong" = "PONG" ]; then pass "Redis PING 返回 PONG"; else fail "Redis 不可用或密码不匹配"; fi
else
  warn "未找到 redis 容器，跳过 Redis 检查"
fi

# ---------- 6. 后端 config.yaml 关键配置（v1.29 单栈化后 PHP 已移除） ----------
if cid=$(dc ps -q backend 2>/dev/null | head -1) && [ -n "$cid" ]; then
  member_secret_line=$(dc exec -T backend sh -c 'grep -m1 -E "^[[:space:]]+member_secret:" /app/configs/config.yaml 2>/dev/null' 2>/dev/null | tr -d '\r' || true)
  member_secret_val=${member_secret_line#*:}
  member_secret_val=$(printf '%s' "$member_secret_val" | tr -d ' "[:space:]')
  if [ -n "$member_secret_val" ]; then
    pass "config.yaml 已配置 jwt.member_secret"
  elif [ -n "$member_secret_line" ]; then
    fail "config.yaml 缺少 jwt.member_secret（会员 JWT 与密码短链解锁 Cookie 将无法签发）"
  else
    warn "无法读取后端 /app/configs/config.yaml（非一键部署可忽略）"
  fi
  redis_addr_line=$(dc exec -T backend sh -c 'awk "/^redis:/{f=1;next} f&&/^[^ ]/{f=0} f&&/^[[:space:]]+addr:/{print; exit}" /app/configs/config.yaml 2>/dev/null' 2>/dev/null | tr -d '\r' || true)
  redis_addr_val=${redis_addr_line#*:}
  redis_addr_val=$(printf '%s' "$redis_addr_val" | tr -d ' "[:space:]')
  if [ -n "$redis_addr_val" ]; then
    pass "config.yaml 已配置 Redis（限流/跳转缓存/实时流可用）"
  elif [ -n "$redis_addr_line" ]; then
    warn "config.yaml 的 redis.addr 为空：限流与跳转缓存将退化"
  fi
else
  warn "未找到 backend 容器，跳过后端配置检查"
fi

# ---------- 7. SMTP ----------
smtp_host="${SMTP_HOST:-$(envval SMTP_HOST "")}"
if [ -z "$smtp_host" ] && cid=$(dc ps -q backend 2>/dev/null | head -1) && [ -n "$cid" ]; then
  # 从后端实际读取的 config.yaml 中找 smtp 段的 host；模板生成的是 host: "xxx" / host: ""
  smtp_line=$(dc exec -T backend sh -c \
    'sed -n "/^smtp:/,/^[a-zA-Z_]/p" /app/configs/config.yaml 2>/dev/null | grep -E "^[[:space:]]+host:[[:space:]]*\"?[^\"[:space:]]" | head -1' || true)
  if [ -n "$smtp_line" ]; then
    smtp_host="configured"
  fi
fi
if [ -n "$smtp_host" ]; then
  pass "SMTP 已配置（找回密码/邮箱验证邮件可用）"
else
  warn "SMTP 未配置：忘记密码与验证邮件不可用（如需启用请在 .env 填写 SMTP_HOST/SMTP_USER/SMTP_PASSWORD）"
fi

# ---------- 8. 备份目录与最近备份 ----------
BACKUP_DIR="${BACKUP_DIR-/www/server/dwz-admin/backups}"
if [ -z "$BACKUP_DIR" ]; then
  warn "未指定备份目录（BACKUP_DIR 为空），跳过备份检查"
elif [ -d "$BACKUP_DIR" ]; then
  latest=$(ls -t "$BACKUP_DIR"/*.sql.gz 2>/dev/null | head -1 || true)
  if [ -n "$latest" ] && [ -f "$latest" ]; then
    mtime=$(stat -c '%Y' "$latest" 2>/dev/null || stat -f '%m' "$latest" 2>/dev/null || echo 0)
    now=$(date +%s)
    age_h=$(( (now - mtime) / 3600 ))
    size=$(du -h "$latest" 2>/dev/null | cut -f1 | tr -d ' ')
    if [ "$age_h" -le 48 ]; then
      pass "最近备份 $(basename "$latest")（${size}，约 ${age_h} 小时前）"
    else
      warn "最近备份 $(basename "$latest") 已 ${age_h} 小时未更新（${size}），请检查定时备份任务"
    fi
  else
    warn "备份目录 $BACKUP_DIR 为空：尚未产生 .sql.gz 备份（deploy/backup.sh）"
  fi
else
  warn "备份目录 $BACKUP_DIR 不存在：请按 README 配置 deploy/backup.sh 与定时任务"
fi

# ---------- 8b. 恢复演练状态文件（P2-3） ----------
# 后台「系统监控」的备份卡片读这份文件展示最近一次演练结果。缺失时卡片会
# 给出「尚未找到恢复演练记录」的提醒（不是失败），所以这里只做 WARN 级检查。
DRILL_STATUS_FILE="${DRILL_STATUS_FILE:-$BACKUP_DIR/restore_drill.json}"
if [ -n "$BACKUP_DIR" ] && [ -f "$DRILL_STATUS_FILE" ]; then
  if grep -q '"status"[[:space:]]*:[[:space:]]*"pass"' "$DRILL_STATUS_FILE" 2>/dev/null; then
    pass "最近恢复演练结果为通过（restore_drill.json）"
  else
    warn "最近恢复演练结果不是通过：请查看 $DRILL_STATUS_FILE 并重新运行 deploy/restore.sh --check"
  fi
elif [ -n "$BACKUP_DIR" ] && [ -d "$BACKUP_DIR" ]; then
  warn "未找到恢复演练状态文件：请运行 deploy/restore.sh --check（后台监控卡片会提示「尚未找到恢复演练记录」）"
fi

# ---------- 9. 版本信息（仅供参考） ----------
ver=$(grep -m1 '"version"' frontend/package.json 2>/dev/null | sed -E 's/.*"version"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/' || true)
[ -n "$ver" ] && pass "代码版本 v$ver"

echo "----------------------------------------"
echo "自检结果：$PASS 项通过，$WARN 项提醒，$FAIL 项失败"
if [ "$FAIL" -gt 0 ]; then
  exit 1
fi
exit 0
