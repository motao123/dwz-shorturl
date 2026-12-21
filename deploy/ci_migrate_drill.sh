#!/usr/bin/env bash
# ============================================================
# CNB「真实迁移顺序」门禁脚本（PR 与 master 两条流水线共用）。
#
# 为什么需要：F3 是一条「迁移顺序」缺陷 —— add_p2_enhancements.sql 挂在
# drop_stats_hourly.sql 后面，整条链被插到 base 文件之前，于是它给 webhooks
# 加的 secret_rotated_at 在全新库里被静默跳过（表还不存在），新部署的
# Webhook 功能直接 400。旧验证流水线**手工按固定顺序 mysql < 各个文件**，
# 这个顺序是写死在 .cnb.yml 里的，天然不可能发现顺序错乱。
#
# 这里改为：起一个空的 MariaDB，跑真实的 `cmd/migrate`（顺序由迁移注册表决定，
# 与生产执行路径完全一致），再断言那些「顺序错了就会缺」的列与权限确实存在。
# 只看 `migrate` 的退出码不够 —— 被跳过的 ALTER 不会报错，只会少一列。
# ============================================================
set -e

MYSQL_SOCK=/run/mysqld-migrate/mysqld.sock
MYSQL_PID=/run/mysqld-migrate/mysqld.pid
cleanup() {
  if [ -f "$MYSQL_PID" ]; then
    kill "$(cat "$MYSQL_PID")" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

MIGRATE_BIN="${MIGRATE_BIN:-./verify-bin/migrate}"
if [ ! -x "$MIGRATE_BIN" ]; then
  echo "缺少 migrate 二进制：$MIGRATE_BIN（由 Go 阶段 go build ./cmd/migrate 产出）"
  exit 1
fi

for bin in mysql mysqladmin mysqld mariadb-install-db; do
  command -v "$bin" >/dev/null || { echo "演练环境缺少 $bin（drill 镜像依赖不全）"; exit 1; }
done

DRILL_DB_PASS="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
export DRILL_DB_PASS

# 用独立端口 / socket / 数据目录：同一 stage 里可能已经有 mysqld 占着 3306
# （「备份→恢复演练」刚跑完，且它的 root 口令是本脚本不知道的随机值）。
# 自己起一个就不会相互踩，也不必去猜别人的口令。
MYSQL_DATA=/var/lib/mysql-migrate
MYSQL_PORT="${MIGRATE_DRILL_PORT:-3307}"
mkdir -p /run/mysqld-migrate /tmp/mysql-migrate-logs
# 数据目录每次重建：上一轮跑完 root 口令是本轮不知道的随机值，复用旧目录会
# 直接在第一条 mysql 语句上 "Access denied"（演练要的是「空库」，本来也该重建）。
rm -rf "$MYSQL_DATA"
mkdir -p "$MYSQL_DATA"
chown -R mysql:mysql /run/mysqld-migrate "$MYSQL_DATA" /tmp/mysql-migrate-logs

if mysqld --version 2>&1 | grep -qi 'mariadb'; then
  timeout 90 mariadb-install-db --user=mysql --datadir="$MYSQL_DATA" --skip-test-db >/dev/null || true
else
  timeout 90 mysqld --initialize-insecure --user=mysql --datadir="$MYSQL_DATA" || true
fi
test -d "$MYSQL_DATA/mysql"

nohup mysqld --skip-networking=0 --user=mysql --datadir="$MYSQL_DATA" \
  --socket="$MYSQL_SOCK" --pid-file="$MYSQL_PID" \
  --port="$MYSQL_PORT" --bind-address=127.0.0.1 \
  --character-set-server=utf8mb4 --collation-server=utf8mb4_unicode_ci \
  >/tmp/mysql-migrate-logs/mysqld.log 2>&1 &

for i in $(seq 1 60); do
  if mysqladmin --socket="$MYSQL_SOCK" -uroot ping >/dev/null 2>&1; then break; fi
  [ "$i" -eq 60 ] && { echo "MySQL 未能在 120s 内就绪"; tail -n 50 /tmp/mysql-migrate-logs/mysqld.log; exit 1; }
  sleep 2
done

# 迁移工具走 TCP 连 127.0.0.1；MariaDB 会把 127.0.0.1 反解成 localhost 匹配账号，
# 所以两个 host 都要给上同一口令。改口令语法 MariaDB 与 MySQL 8 不同，按 flavor 分流。
if mysqld --version 2>&1 | grep -qi 'mariadb'; then
  LOCALHOST_AUTH="IDENTIFIED VIA mysql_native_password USING PASSWORD('${DRILL_DB_PASS}')"
else
  LOCALHOST_AUTH="IDENTIFIED BY '${DRILL_DB_PASS}'"
fi
mysql --socket="$MYSQL_SOCK" -uroot -e "
  CREATE USER IF NOT EXISTS 'root'@'127.0.0.1' IDENTIFIED BY '${DRILL_DB_PASS}';
  GRANT ALL PRIVILEGES ON *.* TO 'root'@'127.0.0.1' WITH GRANT OPTION;
  ALTER USER 'root'@'127.0.0.1' IDENTIFIED BY '${DRILL_DB_PASS}';
  ALTER USER 'root'@'localhost' ${LOCALHOST_AUTH};
  FLUSH PRIVILEGES;
  CREATE DATABASE dwz_migrate CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"

export MYSQL_PWD="$DRILL_DB_PASS"
MYSQL="mysql -h127.0.0.1 -P${MYSQL_PORT} -uroot --protocol=TCP --batch --skip-column-names dwz_migrate"

CONF=/tmp/migrate-config.yaml
cat > "$CONF" <<CONF
database:
  host: 127.0.0.1
  port: ${MYSQL_PORT}
  user: root
  password: "${DRILL_DB_PASS}"
  dbname: dwz_migrate
  charset: utf8mb4
public_db:
  host: 127.0.0.1
  port: ${MYSQL_PORT}
  user: root
  password: "${DRILL_DB_PASS}"
  dbname: dwz_migrate
  charset: utf8mb4
CONF

echo "--- 真实 migrate（顺序由迁移注册表决定）"
# 跑全量：管理库 + php/* 公共库脚本（v1.29 起全部是 SQL，legacy_schema 由
# Go 原生实现执行，不再需要 PHP 解释器）。
# 单库模式下 admin 与 public 指向同一个 schema，php/* 的跨库占位符也一起被覆盖。
"$MIGRATE_BIN" -config "$CONF" -migrations backend/migrations

echo "--- 断言：顺序错了就会缺的列真的在"
fail=0
assert_col() {
  local table="$1" column="$2"
  local n
  n=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='$table' AND COLUMN_NAME='$column'")
  if [ "$n" != "1" ]; then
    echo "缺少列 $table.$column（迁移顺序或注册表有问题）"
    fail=1
  else
    echo "  列 $table.$column 存在"
  fi
}
# F3：add_p2_enhancements.sql 给 webhooks 加的两列
assert_col webhooks secret_rotated_at
assert_col short_urls health_status
assert_col webhooks secret
# F1：游客认领令牌
assert_col short_urls claim_token_hash
assert_col short_urls start_at
assert_col short_urls max_visits
assert_col short_urls visit_count
# P1/P2：域名证书监控、API Key 白名单、短链分组
assert_col domains ssl_expire_at
assert_col api_keys allowed_ips
assert_col short_urls group_name
# php/* 侧（公共库）的表与 Go 原生 legacy_schema 迁移：全量迁移才会被建出来
assert_col members token_version
assert_col members totp_secret
assert_col members totp_enabled
assert_col members totp_recovery_codes
assert_col members totp_enabled_at
assert_col member_sessions session_id
assert_col short_urls health_status
assert_col short_urls health_http_status
assert_col short_urls health_error
assert_col short_urls health_final_url
assert_col short_urls health_fail_count
assert_col short_urls health_checked_at
assert_col wjoy_log url_hash
assert_col violation_reviews reviewed
assert_col violation_reviews uid
assert_col violation_reviews detail
assert_col violation_reviews contact
# P2-2: 举报处理结果反馈（查询编号、对外的处理结果/说明、通知状态）
assert_col violation_reviews ticket
assert_col violation_reviews feedback_result
assert_col violation_reviews feedback_note
assert_col violation_reviews notify_status
assert_col webhook_queue status
# 站点/SEO 默认配置（配置行而不是列）：迁移后必须存在
seo_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key IN ('site.name','site.icp','site.police_icp','site.contact_email','site.copyright','seo.title','seo.description','seo.keywords','seo.og_title','seo.og_description','seo.og_image','seo.robots','seo.twitter_card','seo.baidu_verify','seo.google_verify','seo.bing_verify','seo.baidu_tongji_id','seo.ga_id')")
[ "$seo_cfg" = "18" ] || { echo "站点/SEO 配置项缺失（$seo_cfg/18）：add_site_seo_config.sql 未生效"; fail=1; }
smtp_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key IN ('smtp.enabled','smtp.host','smtp.port','smtp.ssl','smtp.user','smtp.password','smtp.from','smtp.from_name')")
[ "$smtp_cfg" = "8" ] || { echo "邮件推送配置项缺失（$smtp_cfg/8）：add_smtp_config.sql 未生效"; fail=1; }
cfg_2fa=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key='security.admin_require_2fa'")
[ "$cfg_2fa" = "1" ] || { echo "强制两步验证配置缺失（$cfg_2fa/1）：add_admin_require_2fa.sql 未生效"; fail=1; }
mail_tbl=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='email_deliveries'")
[ "$mail_tbl" = "1" ] || { echo "email_deliveries 表缺失：add_email_outbox.sql 未生效"; fail=1; }
admin_sess_tbl=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='admin_sessions'")
[ "$admin_sess_tbl" = "1" ] || { echo "admin_sessions 表缺失：add_admin_sessions.sql 未生效"; fail=1; }
ws_tbls=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('workspaces','workspace_members','webhook_jobs')")
[ "$ws_tbls" = "3" ] || { echo "工作区/Webhook 队列表缺失（$ws_tbls/3）：add_workspaces.sql / add_webhook_jobs.sql 未生效"; fail=1; }
rules_tbl=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='link_rules'")
[ "$rules_tbl" = "1" ] || { echo "link_rules 表缺失：add_link_rules.sql 未生效"; fail=1; }
oidc_cols=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='users' AND COLUMN_NAME IN ('oidc_subject','oidc_issuer')")
[ "$oidc_cols" = "2" ] || { echo "users OIDC 绑定字段缺失（$oidc_cols/2）：add_oidc.sql 未生效"; fail=1; }
oidc_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key LIKE 'security.oidc\\_%'")
[ "$oidc_cfg" = "9" ] || { echo "OIDC 配置项缺失（$oidc_cfg/9）：add_oidc.sql 未生效"; fail=1; }
growth_cols=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='short_urls' AND COLUMN_NAME IN ('forward_query','og_title','og_description','og_image')")
[ "$growth_cols" = "4" ] || { echo "短链透传/OG 字段缺失（$growth_cols/4）：add_growth_features.sql 未生效"; fail=1; }
# v1.20：示例数据标记 + 定时报表 / UTM 预设 / OG 图片三张表
assert_col short_urls is_demo
v120_tables=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('report_schedules','utm_presets','og_images')")
[ "$v120_tables" = "3" ] || { echo "v1.20 新表缺失（$v120_tables/3）：add_v120_features.sql 未生效"; fail=1; }
# v1.21：SAML/SCIM 身份字段 + SP 密钥/转化/个人主页表 + 配置项
v121_cols=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND ((TABLE_NAME='users' AND COLUMN_NAME IN ('saml_subject','saml_issuer','scim_external_id','scim_user_name')) OR (TABLE_NAME='roles' AND COLUMN_NAME='scim_external_id') OR (TABLE_NAME='short_urls' AND COLUMN_NAME='conv_track') OR (TABLE_NAME='click_logs' AND COLUMN_NAME='click_id'))")
[ "$v121_cols" = "7" ] || { echo "v1.21 身份/转化字段缺失（$v121_cols/7）：add_v121_enterprise_growth.sql 未生效"; fail=1; }
v121_tables=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('saml_sp_keys','conversions','bio_pages','bio_links')")
[ "$v121_tables" = "4" ] || { echo "v1.21 新表缺失（$v121_tables/4）：add_v121_enterprise_growth.sql 未生效"; fail=1; }
v121_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key LIKE 'security.saml\\_%' OR config_key LIKE 'security.scim\\_%'")
[ "$v121_cfg" = "13" ] || { echo "v1.21 SAML/SCIM 配置项缺失（$v121_cfg/13）：add_v121_enterprise_growth.sql 未生效"; fail=1; }
v124_col=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='og_images' AND COLUMN_NAME='member_id'")
[ "$v124_col" = "1" ] || { echo "v1.24 会员 OG 图片归属字段缺失（$v124_col/1）：add_v124_member_growth.sql 未生效"; fail=1; }
v126_cols=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND ((TABLE_NAME='bio_pages' AND COLUMN_NAME='member_id') OR (TABLE_NAME='utm_presets' AND COLUMN_NAME='member_id'))")
[ "$v126_cols" = "2" ] || { echo "v1.26 会员主页/UTM 预设归属字段缺失（$v126_cols/2）：add_v126_member_extras.sql 未生效"; fail=1; }
v126_idx=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='utm_presets' AND INDEX_NAME='uk_utm_presets_scope_name'")
[ "$v126_idx" = "3" ] || { echo "v1.26 UTM 预设作用域唯一索引缺失（$v126_idx/3）：add_v126_member_extras.sql 未生效"; fail=1; }
v128_col=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='short_urls' AND COLUMN_NAME='forward_path'")
[ "$v128_col" = "1" ] || { echo "v1.28 额外路径转发字段缺失（$v128_col/1）：add_v128_multiseg_paths.sql 未生效"; fail=1; }
v128_uid=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND COLUMN_NAME='uid' AND CHARACTER_MAXIMUM_LENGTH >= 64 AND TABLE_NAME IN ('short_urls','wjoy_log','violation_reviews','conversions')")
[ "$v128_uid" = "4" ] || { echo "v1.28 uid 列未放宽到 64（$v128_uid/4）：add_v128_multiseg_paths.sql 未生效"; fail=1; }
for tbl in short_urls domains api_keys webhooks audit_logs; do
  assert_col "$tbl" workspace_id
done
ws_default=$($MYSQL -e "SELECT COUNT(*) FROM workspaces WHERE id=1 AND status=1")
[ "$ws_default" = "1" ] || { echo "默认工作区缺失：add_workspaces.sql 未生效"; fail=1; }
# 空库没有存量 users，成员回填自然为 0；只要存在用户，就必须都已加入默认工作区。
ws_missing=$($MYSQL -e "SELECT COUNT(*) FROM users u LEFT JOIN workspace_members wm ON wm.user_id=u.id AND wm.workspace_id=1 WHERE u.deleted_at IS NULL AND wm.id IS NULL")
[ "$ws_missing" = "0" ] || { echo "存量管理员未加入默认工作区（$ws_missing 个）"; fail=1; }
assert_col webhook_jobs payload
assert_col webhook_jobs locked_until
step_up_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key='security.admin_step_up'")
[ "$step_up_cfg" = "1" ] || { echo "高风险操作二次验证配置缺失（$step_up_cfg/1）：add_admin_sessions.sql 未生效"; fail=1; }
assert_col admin_sessions session_id
assert_col admin_sessions revoke_reason

echo "--- 断言：权限点与角色授权与 router 一致"
assert_perm() {
  local resource="$1" action="$2"
  local n
  n=$($MYSQL -e "SELECT COUNT(*) FROM permissions WHERE resource='$resource' AND action='$action'")
  [ "$n" = "1" ] || { echo "缺少权限点 $resource.$action"; fail=1; }
}
assert_perm api_keys update
assert_perm webhooks update
assert_perm webhooks read
assert_perm monitor update

# admin 必须拿到 update（F8：升级前它靠 create 就能轮换，改绑后不能变成 403）
n=$($MYSQL -e "SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id WHERE r.name='admin' AND p.resource IN ('api_keys','webhooks') AND p.action='update'")
[ "$n" = "2" ] || { echo "admin 未拿到 api_keys.update/webhooks.update（实际 $n 条）"; fail=1; }
# 只读角色不该拿到写权限
n=$($MYSQL -e "SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id WHERE r.name='viewer' AND p.action IN ('update','create','revoke') AND p.resource IN ('api_keys','webhooks')")
[ "$n" = "0" ] || { echo "viewer 拿到了 API Key/Webhook 的写权限（$n 条）"; fail=1; }

echo "--- 断言：迁移全部记录在案且无未分类项"
recorded=$($MYSQL -e "SELECT COUNT(*) FROM schema_migrations")
[ "$recorded" -ge 41 ] || { echo "schema_migrations 只记录了 $recorded 条：迁移可能没真的执行"; fail=1; }

# 再跑一次必须是无操作（幂等）：重复执行不能报错，也不能重复写数据
echo "--- 幂等：第二次 migrate 应为 no pending migrations"
out=$("$MIGRATE_BIN" -config "$CONF" -migrations backend/migrations 2>&1)
echo "$out" | grep -q "no pending migrations" || { echo "第二次 migrate 不是无操作："; echo "$out"; fail=1; }

# ------------------------------------------------------------
# 存量库修复演练：模拟升级前的历史库状态，再跑一次真实 migrate。
#   * 旧部署 add_p2 早于 add_webhooks 被静默跳过 → webhooks 缺 secret_rotated_at
#   * 旧部署没有 F1 的 claim_token_hash
#   * 旧部署没有 F8 的 api_keys.update / webhooks.update 权限点
# 删除对应列/权限/迁移记录后重跑，修复迁移必须补回且幂等。
# ------------------------------------------------------------
echo "--- 存量库修复演练（模拟旧库缺列/缺权限后升级）"
$MYSQL -e "
  ALTER TABLE webhooks DROP COLUMN secret_rotated_at;
  ALTER TABLE short_urls DROP COLUMN claim_token_hash;
  ALTER TABLE short_urls DROP COLUMN start_at;
  ALTER TABLE short_urls DROP COLUMN max_visits;
  ALTER TABLE short_urls DROP COLUMN visit_count;
  ALTER TABLE members DROP COLUMN totp_secret, DROP COLUMN totp_enabled, DROP COLUMN totp_recovery_codes, DROP COLUMN totp_enabled_at;
  DROP TABLE member_sessions;
  ALTER TABLE violation_reviews DROP COLUMN ticket, DROP COLUMN feedback_result, DROP COLUMN feedback_note, DROP COLUMN notify_status;
  DELETE rp FROM role_permissions rp JOIN permissions p ON p.id = rp.permission_id
    WHERE p.resource IN ('api_keys','webhooks') AND p.action = 'update';
  DELETE FROM permissions WHERE resource IN ('api_keys','webhooks') AND action = 'update';
  ALTER TABLE short_urls DROP INDEX idx_short_urls_health, DROP COLUMN health_status, DROP COLUMN health_http_status, DROP COLUMN health_error, DROP COLUMN health_final_url, DROP COLUMN health_fail_count, DROP COLUMN health_checked_at;
  DROP TABLE admin_sessions;
  DROP TABLE IF EXISTS link_rules;
  ALTER TABLE users DROP COLUMN oidc_subject, DROP COLUMN oidc_issuer;
  ALTER TABLE short_urls DROP COLUMN forward_query, DROP COLUMN og_title, DROP COLUMN og_description, DROP COLUMN og_image;
  ALTER TABLE short_urls DROP COLUMN is_demo;
  ALTER TABLE short_urls DROP COLUMN forward_path;
  ALTER TABLE short_urls MODIFY COLUMN uid VARCHAR(16) NOT NULL COMMENT 'short code';
  ALTER TABLE wjoy_log MODIFY COLUMN uid VARCHAR(16) NOT NULL COMMENT 'short code';
  DROP TABLE IF EXISTS report_schedules;
  DROP TABLE IF EXISTS utm_presets;
  DROP TABLE IF EXISTS og_images;
  ALTER TABLE users DROP COLUMN saml_subject, DROP COLUMN saml_issuer, DROP COLUMN scim_external_id, DROP COLUMN scim_user_name;
  ALTER TABLE roles DROP COLUMN scim_external_id;
  ALTER TABLE short_urls DROP COLUMN conv_track;
  ALTER TABLE click_logs DROP COLUMN click_id;
  DROP TABLE IF EXISTS saml_sp_keys;
  DROP TABLE IF EXISTS conversions;
  DROP TABLE IF EXISTS bio_pages;
  DROP TABLE IF EXISTS bio_links;
  DROP TABLE IF EXISTS webhook_jobs;
  DROP TABLE IF EXISTS workspace_members;
  DROP TABLE IF EXISTS workspaces;
  ALTER TABLE click_logs DROP COLUMN is_bot;
  ALTER TABLE short_urls DROP COLUMN workspace_id;
  ALTER TABLE domains DROP COLUMN workspace_id;
  ALTER TABLE api_keys DROP COLUMN workspace_id;
  ALTER TABLE webhooks DROP COLUMN workspace_id;
  ALTER TABLE audit_logs DROP COLUMN workspace_id;
  DELETE FROM system_configs WHERE config_key IN ('site.name','seo.title','security.admin_require_2fa','security.admin_step_up','analytics.filter_bots','analytics.ip_storage_mode') OR config_key LIKE 'smtp.%' OR config_key LIKE 'security.oidc\\_%' OR config_key LIKE 'security.saml\\_%' OR config_key LIKE 'security.scim\\_%';
  DELETE FROM schema_migrations WHERE version IN (
    'fix_webhook_secret_column.sql',
    'add_guest_claim_token.sql',
    'add_api_key_webhook_update_permissions.sql',
    'add_link_limits.sql',
    'php/add_member_security.sql',
    'add_violation_feedback.sql',
    'add_site_seo_config.sql',
    'add_smtp_config.sql',
    'add_admin_require_2fa.sql',
    'add_email_outbox.sql',
    'add_link_health.sql',
    'add_admin_sessions.sql',
    'add_workspaces.sql',
    'add_webhook_jobs.sql',
    'add_analytics_trust.sql',
    'add_link_rules.sql',
    'add_oidc.sql',
    'add_growth_features.sql',
    'add_v120_features.sql',
    'add_v121_enterprise_growth.sql',
    'add_v124_member_growth.sql',
    'add_v126_member_extras.sql',
    'add_v128_multiseg_paths.sql'
  );"

"$MIGRATE_BIN" -config "$CONF" -migrations backend/migrations >/tmp/migrate-repair.log 2>&1 || {
  echo "存量库修复迁移失败："; cat /tmp/migrate-repair.log; fail=1;
}
assert_col webhooks secret_rotated_at
assert_col short_urls claim_token_hash
assert_perm api_keys update
assert_perm webhooks update
seo_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key IN ('site.name','seo.title')")
[ "$seo_cfg" = "2" ] || { echo "修复迁移后站点/SEO 配置未恢复（$seo_cfg/2）"; fail=1; }
assert_col admin_sessions session_id
assert_col short_urls workspace_id
assert_col domains workspace_id
assert_col api_keys workspace_id
assert_col webhooks workspace_id
assert_col audit_logs workspace_id
assert_col webhook_jobs locked_until
ws_tbls=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('workspaces','workspace_members','webhook_jobs')")
[ "$ws_tbls" = "3" ] || { echo "修复迁移后工作区/队列数据表未恢复（$ws_tbls/3）"; fail=1; }
assert_col click_logs is_bot
trust_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key IN ('analytics.filter_bots','analytics.ip_storage_mode')")
[ "$trust_cfg" = "2" ] || { echo "修复迁移后统计可信/隐私配置未恢复（$trust_cfg/2）"; fail=1; }
rules_tbl=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='link_rules'")
[ "$rules_tbl" = "1" ] || { echo "修复迁移后 link_rules 表未恢复"; fail=1; }
oidc_cols=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='users' AND COLUMN_NAME IN ('oidc_subject','oidc_issuer')")
[ "$oidc_cols" = "2" ] || { echo "修复迁移后 users OIDC 绑定字段未恢复（$oidc_cols/2）"; fail=1; }
oidc_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key LIKE 'security.oidc\\_%'")
[ "$oidc_cfg" = "9" ] || { echo "修复迁移后 OIDC 配置项未恢复（$oidc_cfg/9）"; fail=1; }
growth_cols=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='short_urls' AND COLUMN_NAME IN ('forward_query','og_title','og_description','og_image')")
[ "$growth_cols" = "4" ] || { echo "修复迁移后短链透传/OG 字段未恢复（$growth_cols/4）"; fail=1; }
# v1.21 的 conv_track 位于 v1.20 is_demo 之后：修复演练必须同时恢复 v1.20 对象，
# 否则 add_v121 的 AFTER is_demo 会失败（CNB 迁移演练实际捕获）。
v120_tables=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('report_schedules','utm_presets','og_images')")
[ "$v120_tables" = "3" ] || { echo "修复迁移后 v1.20 新表未恢复（$v120_tables/3）"; fail=1; }
assert_col short_urls is_demo
v121_cols=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND ((TABLE_NAME='users' AND COLUMN_NAME IN ('saml_subject','saml_issuer','scim_external_id','scim_user_name')) OR (TABLE_NAME='roles' AND COLUMN_NAME='scim_external_id') OR (TABLE_NAME='short_urls' AND COLUMN_NAME='conv_track') OR (TABLE_NAME='click_logs' AND COLUMN_NAME='click_id'))")
[ "$v121_cols" = "7" ] || { echo "修复迁移后 v1.21 字段未恢复（$v121_cols/7）"; fail=1; }
v121_tables=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name IN ('saml_sp_keys','conversions','bio_pages','bio_links')")
[ "$v121_tables" = "4" ] || { echo "修复迁移后 v1.21 新表未恢复（$v121_tables/4）"; fail=1; }
assert_col og_images member_id
assert_col bio_pages member_id
assert_col utm_presets member_id
assert_col short_urls forward_path
v128_uid=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND COLUMN_NAME='uid' AND CHARACTER_MAXIMUM_LENGTH >= 64 AND TABLE_NAME IN ('short_urls','wjoy_log','violation_reviews','conversions')")
[ "$v128_uid" = "4" ] || { echo "修复迁移后 v1.28 uid 列仍未放宽到 64（$v128_uid/4）"; fail=1; }
v126_idx=$($MYSQL -e "SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='utm_presets' AND INDEX_NAME='uk_utm_presets_scope_name'")
[ "$v126_idx" = "3" ] || { echo "修复迁移后 v1.26 作用域唯一索引未恢复（$v126_idx/3）"; fail=1; }
ws_default=$($MYSQL -e "SELECT COUNT(*) FROM workspaces WHERE id=1 AND status=1")
[ "$ws_default" = "1" ] || { echo "修复迁移后默认工作区未恢复"; fail=1; }
ws_missing=$($MYSQL -e "SELECT COUNT(*) FROM users u LEFT JOIN workspace_members wm ON wm.user_id=u.id AND wm.workspace_id=1 WHERE u.deleted_at IS NULL AND wm.id IS NULL")
[ "$ws_missing" = "0" ] || { echo "修复迁移后仍有存量管理员未加入默认工作区（$ws_missing 个）"; fail=1; }
step_up_cfg=$($MYSQL -e "SELECT COUNT(*) FROM system_configs WHERE config_key='security.admin_step_up'")
[ "$step_up_cfg" = "1" ] || { echo "修复迁移后高风险操作二次验证配置未恢复（$step_up_cfg/1）"; fail=1; }
n=$($MYSQL -e "SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id WHERE r.name='admin' AND p.resource IN ('api_keys','webhooks') AND p.action='update'")
[ "$n" = "2" ] || { echo "修复迁移后 admin 未重新拿到 update 权限（$n 条）"; fail=1; }
n=$($MYSQL -e "SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id WHERE r.name='viewer' AND p.action IN ('update','create','revoke') AND p.resource IN ('api_keys','webhooks')")
[ "$n" = "0" ] || { echo "修复迁移后 viewer 误得写权限（$n 条）"; fail=1; }
out=$("$MIGRATE_BIN" -config "$CONF" -migrations backend/migrations 2>&1)
echo "$out" | grep -q "no pending migrations" || { echo "修复后第二次 migrate 不是无操作："; echo "$out"; fail=1; }

if [ "$fail" -ne 0 ]; then
  echo "真实迁移顺序门禁失败"
  exit 1
fi
echo "真实迁移顺序门禁通过"
