#!/usr/bin/env bash
# ============================================================
# CNB「备份→恢复演练」阶段脚本（PR 与 master 两条流水线共用）。
# 在 stage 容器内启动临时 MariaDB，跑 deploy/backup.sh 出 dump，
# 再用 deploy/restore.sh --check 验证可恢复性与残档防护。
# ============================================================
set -e
# CI 演练用的一次性 MySQL 口令。仅在本 stage 的临时数据库内使用，
# 不对应任何真实环境；以变量形式出现，避免被敏感信息扫描当成硬编码凭据。
DRILL_DB_PASS="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
export DRILL_DB_PASS
# 运行期预检：镜像里必须同时有 mysqld 与 mysqldump。CNB 以 dockerfile 声明
# 构建环境时按内容缓存镜像，缓存命中就沿用旧层 —— 依赖包改了、镜像没跟着
# 更新时，backup.sh 只会抛一句没头没尾的 "command not found"。这里先自证
# 环境，缺什么直接红并打印诊断（DRILL_ENV_REV 已 +1 表示依赖变更）。
echo "--- 演练环境自检"
for bin in mysql mysqladmin mysqldump mysqld mariadb-install-db gzip bash; do
  if ! command -v "$bin" >/dev/null 2>&1; then
    echo "演练环境缺少 $bin：镜像未按 deploy/docker/drill/Dockerfile 重建"
    echo "（该镜像被缓存时不会自动跟着 Dockerfile 变化重建；确认 DRILL_ENV_REV 已 +1）"
    exit 1
  fi
done
mysql --version
mysqld --version
echo "演练环境自检通过"

# 这里**不通过容器跑 MySQL，也不做任何端口映射/容器名解析**，
# 而是在本 stage 容器内直接起一个 mysqld —— 因为备份/恢复脚本就在
# 这个容器里执行，连 127.0.0.1:3306 必须由它自己监听。
#
# 为什么会走到这一步（三轮 CI 实测结论，别再回退成容器方案）：
#   1) `-p 33061:3306` + 从容器连 127.0.0.1:33061 → 2002 (115 EINPROGRESS)；
#   2) 改用 `--network host`（容器内 127.0.0.1:3306 可达）后，
#      stage 容器**不是** host netns（CNB 构建容器有自己的 netns），
#      它看到的 127.0.0.1 是它自己，所以仍然连不上。
# 一句话：MySQL 在别的 netns 里，"连 127.0.0.1 由谁监听"就对不上。
# 容器内直起 mysqld 则天然满足脚本的连接方式，也不再需要 docker-in-docker
# 拉 mysql 镜像（少一次 ~25s 的镜像拉取）。
# 说明：这与生产部署方式无关（生产是 docker compose），只是把 MySQL 放在
# 与脚本同一个 netns 里，保证演练测的是备份/恢复链路本身。
echo "=== 启动 MySQL（stage 容器内）"
mkdir -p /run/mysqld /var/lib/mysql /tmp/mysql-logs
chown -R mysql:mysql /run/mysqld /var/lib/mysql /tmp/mysql-logs
# root@127.0.0.1 需要 TCP 登录（--protocol=TCP 走的就是 TCP，不走 socket）。
# 只创建 root@localhost 会得到 "Access denied for user 'root'@'127.0.0.1'"。
mysql_create_root() {
  mysql --socket=/run/mysqld/mysqld.sock -uroot -e "
    CREATE USER IF NOT EXISTS 'root'@'127.0.0.1' IDENTIFIED BY '${DRILL_DB_PASS}';
    GRANT ALL PRIVILEGES ON *.* TO 'root'@'127.0.0.1' WITH GRANT OPTION;
    ALTER USER 'root'@'localhost' IDENTIFIED VIA mysql_native_password USING PASSWORD('${DRILL_DB_PASS}');
    FLUSH PRIVILEGES;"
}
# 初始化数据目录。必须按**服务端 flavor** 分流：
#   - MariaDB（Alpine 的 `mariadb` 包，本镜像就是它）**没有**
#     `--initialize-insecure` —— 那是 MySQL 8 专属参数，用了会
#     "unknown option '--initialize-insecure'" 后立即 Abort
#     （实测该 stage 0.4s 红）。MariaDB 用 `mariadb-install-db`。
#   - MySQL 才用 `--initialize-insecure`。
# 判据取 `mysqld --version` 的实际输出，不再靠"包名想当然"。
init_datadir() {
  [ -d /var/lib/mysql/mysql ] && return 0
  echo "初始化数据目录（约 20-30s）..."
  # timeout 兜底：mariadb-install-db 在主机名反查不出去的环境里会
  # 空转不退出（不报错、不产出系统表），把 stage 直接耗到平台超时、
  # 日志一片空白 —— 比报错更难查。本机复现过：不加 timeout 时它一直
  # 处于 R 状态且无子进程。90s 足够正常初始化，超时不 abort（只提示），
  # 由下面的系统表断言决定成败。
  if mysqld --version 2>&1 | grep -qi 'mariadb'; then
    echo "检测到 MariaDB 服务端，使用 mariadb-install-db"
    timeout 90 mariadb-install-db --user=mysql --datadir=/var/lib/mysql --skip-test-db >/dev/null \
      || echo "（mariadb-install-db 未在 90s 内正常结束，检查是否产出系统表）"
  else
    echo "检测到 MySQL 服务端，使用 --initialize-insecure"
    timeout 90 mysqld --initialize-insecure --user=mysql --datadir=/var/lib/mysql \
      || echo "（--initialize-insecure 未在 90s 内正常结束）"
  fi
  # 不论走哪条路，都断言系统表真的产出了（超时/静默失败会在这里被拦住，
  # 而不是拖到 60s 后一句"连不上"）。
  if [ ! -d /var/lib/mysql/mysql ]; then
    echo "初始化未产出系统表，data 目录内容如下："
    ls -la /var/lib/mysql | head -20
    exit 1
  fi
}

init_datadir
# ⚠️ Alpine 的 mariadb 包在 /etc/my.cnf.d/mariadb-server.cnf 里**默认写死
# \`skip-networking\`**（Alpine aports main/mariadb/APKBUILD 里可查）——
# 于是 mysqld 只开 unix socket，TCP 完全不监听。日志里表现为
# "ready for connections ... port: 0"，而 socket ping 却是通的：
# 第 6 轮 CI 就是这样 —— 初始化过了、socket 就绪了，宿主侧 TCP 自检
# 却连不上 127.0.0.1:3306，白白耗掉 60s 才失败。
# 命令行显式 \`--skip-networking=0\` 覆盖配置文件里的开关，强制开 TCP。
# --pid-file 显式给：MariaDB 的默认 pid 路径是从 socket 目录推导的，
# socket 目录不存在/不可写时会 "can't create PID file" 然后直接 segfault
# （本机复现：报完 PID file 错就 signal 11）。显式给出即可与该推导解耦。
nohup mysqld --skip-networking=0 --user=mysql --datadir=/var/lib/mysql \
  --socket=/run/mysqld/mysqld.sock --pid-file=/run/mysqld/mysqld.pid \
  --port=3306 --bind-address=127.0.0.1 \
  --character-set-server=utf8mb4 --collation-server=utf8mb4_unicode_ci \
  >/tmp/mysql-logs/mysqld.log 2>&1 &
echo "等待 MySQL 就绪..."
READY=0
for i in $(seq 1 60); do
  if mysqladmin --socket=/run/mysqld/mysqld.sock -uroot ping >/dev/null 2>&1; then echo "就绪(${i}s)"; READY=1; break; fi
  sleep 2
done
if [ "$READY" -ne 1 ]; then
  echo "MySQL 未能在 120s 内就绪"
  tail -n 50 /tmp/mysql-logs/mysqld.log
  exit 1
fi
# TCP 端口自证：socket 通了**不代表** TCP 在听。Alpine 的 mariadb 默认
# 带了 skip-networking，socket ping 照样 OK 但 TCP 是 0 端口。这里直接
# 断言端口已监听，把问题定位到"没开 TCP"这一层，而不是拖到 60s 超时后
# 只留一句"宿主侧连不上 127.0.0.1:3306"。
if ! grep -qiE 'port:[[:space:]]*3306' /tmp/mysql-logs/mysqld.log; then
  echo "mysqld 未监听 TCP 3306（日志无 'port: 3306'，多半是被 skip-networking 关了）"
  grep -iE 'port:|networking' /tmp/mysql-logs/mysqld.log | tail -5
  exit 1
fi
mysql_create_root

# 自证连通性：**宿主侧进程**（backup.sh/restore.sh 所处位置）用 TCP 直连。
# 这条断言把"服务端起来了"与"脚本真的连得上"分开 —— 前两轮 CI 的失败
# 都是两者不一致，却拖到 backup.sh 才以一句 2002 暴露。
echo "--- 宿主到 MySQL 连通性自检"
for i in $(seq 1 30); do
  if MYSQL_PWD="$DRILL_DB_PASS" mysql -h127.0.0.1 -P3306 -uroot --protocol=TCP -N -B -e 'SELECT 1' >/dev/null 2>&1; then
    echo "宿主侧连通 OK（127.0.0.1:3306）"; break
  fi
  if [ "$i" -eq 30 ]; then
    echo "宿主侧连不上 127.0.0.1:3306"
    tail -n 50 /tmp/mysql-logs/mysqld.log
    exit 1
  fi
  sleep 2
done

# 建两个库并灌入真实 schema（用仓库里的迁移文件，不用假数据）。
MYSQL_PWD="$DRILL_DB_PASS" mysql -h127.0.0.1 -P3306 -uroot --protocol=TCP -e "CREATE DATABASE dwz_admin CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci; CREATE DATABASE dwz_public CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
MYSQL_PWD="$DRILL_DB_PASS" mysql -h127.0.0.1 -P3306 -uroot --protocol=TCP dwz_admin < backend/migrations/schema.sql
MYSQL_PWD="$DRILL_DB_PASS" mysql -h127.0.0.1 -P3306 -uroot --protocol=TCP dwz_public < backend/migrations/php/add_webhook_queue.sql

export DB_HOST=127.0.0.1 DB_PORT=3306
export DB_ADMIN_USER=root DB_ADMIN_PASS="$DRILL_DB_PASS" DB_ADMIN_NAME=dwz_admin
export DB_PUBLIC_USER=root DB_PUBLIC_PASS="$DRILL_DB_PASS" DB_PUBLIC_NAME=dwz_public
export BACKUP_DIR=/tmp/dwz-backups
mkdir -p "$BACKUP_DIR"

echo "--- 备份"
# 显式断言备份成功且真的产出了两份非空 dump。
# #55 教训：backup.sh 历史上会把失败当成功返回 0，只靠 "脚本没报错"
# 判定备份成功等于没验；这里用产物存在性做二次兜底。
#
# ⚠️ 第 7 轮真跑曾在这里"两库都备份成功、然后没有然后了"并返回 1：
# backup.sh 末尾的备份轮转用了 GNU 专属的 `find -printf`，而本 stage 的
# drill 镜像是 **Alpine**，busybox `find` 不认 `-printf` → 非 0 退出，
# 报错又被脚本里的 2>/dev/null 吞掉。已改为 `find … -exec stat -c '%Y %n' {} +`
# （GNU/busybox 语义一致），并在部署门禁加了禁止 `-printf` 的静态断言。
# 所以：**本 stage 的脚本必须同时兼容 GNU 与 busybox 工具链**。
bash deploy/backup.sh
ls -la "$BACKUP_DIR"
for f in "$BACKUP_DIR"/dwz_admin-*.sql.gz "$BACKUP_DIR"/dwz_public-*.sql.gz; do
  [ -s "$f" ] || { echo "备份产物缺失或为空：$f"; exit 1; }
  gzip -t "$f" || { echo "备份产物 gzip 校验失败：$f"; exit 1; }
done
echo "备份成功：两份 dump 均非空且 gzip 合法"

echo "--- 恢复演练（必须 PASS）"
bash deploy/restore.sh --check
# P2-3：演练结束必须留下状态文件，后台监控卡片读它展示「最近恢复演练结果」。
# 没写出来 = 卡片永远显示「尚未找到演练记录」，属于静默失效，所以在这里断言。
DRILL_STATUS="$BACKUP_DIR/restore_drill.json"
if [ ! -s "$DRILL_STATUS" ]; then
  echo "恢复演练未写出状态文件 $DRILL_STATUS（监控页备份卡片会永远显示无演练记录）"; exit 1
fi
grep -q '"status"[[:space:]]*:[[:space:]]*"pass"' "$DRILL_STATUS" \
  || { echo "演练状态文件内容不是 pass："; cat "$DRILL_STATUS"; exit 1; }
grep -q '"at"[[:space:]]*:[[:space:]]*"' "$DRILL_STATUS" \
  || { echo "演练状态文件缺少时间戳："; cat "$DRILL_STATUS"; exit 1; }
# 状态文件绝不能夹带口令或备份目录的绝对路径（它会被后台接口读出去）。
if grep -qiE 'password|secret|/tmp/|/www/|/var/|/home/' "$DRILL_STATUS"; then
  echo "演练状态文件包含敏感内容（口令或绝对路径）："; cat "$DRILL_STATUS"; exit 1
fi
echo "演练状态文件已生成且不含敏感信息"

echo "--- 残档防护 A：显式指定截断的 dump 必须被拒（非 0 退出）"
printf 'CREATE TABLE t(id int);\n' | gzip -9 > /tmp/truncated.sql.gz
if bash deploy/restore.sh --admin-only --check --file=/tmp/truncated.sql.gz 2>/dev/null; then
  echo "截断的 dump 被当成有效备份 -> 失败"; exit 1
fi
echo "截断 dump 已被正确拒绝"

echo "--- 残档防护 B：目录里最新的 dump 是残档时，必须跳过它用完整的那个"
# 造一个 mtime 最新的截断残档，放在与完整 dump 同一个目录。
cp /tmp/truncated.sql.gz "$BACKUP_DIR/dwz_admin-20990101-000000.sql.gz"
touch "$BACKUP_DIR/dwz_admin-20990101-000000.sql.gz"
bash deploy/restore.sh --admin-only --check
echo "残档已被跳过，演练用的是完整 dump"

