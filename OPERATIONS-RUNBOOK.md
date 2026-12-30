# 运维手册（自托管）

面向自托管 dwz-shorturl 的运维/值班人员：备份与恢复、监控告警、短信上线、匿名建链治理、容量边界与常见故障。
发布门禁、版本节奏与回滚决策见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)；本地开发与测试见 [CONTRIBUTING.md](CONTRIBUTING.md)。

> **先看清默认边界**：本仓库提供可自托管的软件、脚本与配置样例，**不是托管服务**。以下能力默认**没有**自动完成，需要运维补齐：
>
> | 能力 | 仓库默认现状 | 你需要补齐 |
> | --- | --- | --- |
> | 备份 | Compose 自带 `backup` 服务，备份写入**本机** `backup_data` 卷，默认保留 7 天；Helm **不调度**备份 | 设置加密密钥、把备份同步到异地、定期恢复演练；Helm 用外部备份方案 |
> | 监控 | 后端暴露 `/metrics`，仓库提供 Prometheus 配置、告警规则与 Grafana 面板 JSON；Compose **不包含** Prometheus/Alertmanager/Grafana | 自行部署 Prometheus + Alertmanager，配置**可达的接收人**并实测通知 |
> | 高可用 | Compose 为单机 MySQL + Redis；Helm 依赖外部 MySQL/Redis，应用默认 1 副本 | 按业务等级选择托管数据库/多副本/故障转移；本手册不把它当作高可用方案 |
> | 成本护栏 | 短信有全站日预算（默认 500）与同号限额；点击队列有容量上限 | 配好告警、灰度与回滚；不要认为默认已接入监控 |

---

## 1. 部署形态与健康检查

| 形态 | 入口 | 关键事实 |
| --- | --- | --- |
| Docker Compose（推荐） | 根目录 `docker-compose.deploy.yml`（预构建 GHCR 镜像，`deploy/docker-oneclick.sh` 自动生成 `.env`）；`docker-compose.yml` 为源码构建 | `mysql`、`redis`、一次性 `init`（建表/迁移/配置/管理员）、`backend`、`frontend`、`backup`。`init` 退出码非 0 时后续服务不会启动 |
| Helm | `deploy/helm/dwz-shorturl` | 应用层 + init Job（迁移/建管理员/GeoIP）；MySQL/Redis 外部提供；**不调度备份**；详见 chart 的 [README.md](deploy/helm/dwz-shorturl/README.md) |
| 源码/裸机（宝塔等） | `deploy.sh`、`deploy/backup.sh`、`deploy/restore.sh` | 需自行部署 MySQL/Redis/Nginx 与 systemd/cron；备份与恢复脚本可独立使用 |

常用自检：

```bash
# Compose 运行状态与初始化日志（init 必须成功退出）
docker compose -f docker-compose.deploy.yml ps
docker compose -f docker-compose.deploy.yml logs --tail=100 init

# 站点健康检查；返回 200 表示后端与数据库可用（503 表示数据库不可达）
curl -fsS https://s.example.com/health

# 在仓库检出目录对运行中的 Compose 栈做自检（默认找 docker-compose.yml，预构建部署显式指定）
COMPOSE_FILE=docker-compose.deploy.yml bash deploy/selfcheck.sh

# 按发布标签升级（先读 RELEASE-PROCESS.md；不要直接跑 master）
# .env 里固定 DWZ_IMAGE_TAG=vX.Y.Z 后：
docker compose -f docker-compose.deploy.yml pull
docker compose -f docker-compose.deploy.yml up -d --force-recreate init backend frontend
docker compose -f docker-compose.deploy.yml logs init
```

日志入口（Compose）：

```bash
docker compose -f docker-compose.deploy.yml logs --tail=200 backend
docker compose -f docker-compose.deploy.yml logs --tail=200 init
docker compose -f docker-compose.deploy.yml logs --tail=200 backup
docker compose -f docker-compose.deploy.yml logs --tail=200 mysql
docker compose -f docker-compose.deploy.yml logs --tail=200 redis
docker compose -f docker-compose.deploy.yml logs --tail=100 frontend
```

`deploy/backup.sh` 与 `deploy/restore.sh` 失败时除 stderr 外还会尝试写 syslog（`logger -t dwz-backup` / `dwz-restore`）；源码部署可在 `/var/log/syslog`、`journalctl` 中查。管理台「系统监控」可查看备份、恢复演练、邮件与投递状态，以及部分运行态信息。

---

## 2. 备份、恢复与演练

### 2.1 Compose 自动备份（默认）

`docker-compose.deploy.yml` 的 `backup` 服务（容器名 `dwz-backup`，镜像 `mysql:8.0`）：

- `init` 成功且 MySQL 健康后启动；**启动后立即备份一次，之后每 24 小时一次**（`sleep 86400`，从容器启动时间算起，不是固定凌晨 3 点）。
- 备份 `mysqldump --databases "$DB_NAME"` 到 `backup_data` 卷的 `/backups/`，文件名 `${DB_NAME}-YYYYMMDD-HHMMSS.sql.gz`；设置 `BACKUP_ENCRYPTION_KEY` 时产物为 `.sql.gz.enc`，并写同名 `.sha256` 校验文件。
- 失败路径包括 dump 非零退出、缺少 `Dump completed`、gzip 校验失败、加密/解密回读校验失败；失败不会把半成品改名为最终文件。**但 Compose 备份服务本身不负责告警**，需要看日志/指标（见第 3 节）。
- 保留策略：`BACKUP_KEEP_DAYS` 默认 **7 天**，按文件 mtime 删除超过 N 天的文件（Compose 使用 `find -mtime +N`，不是"保留最近 N 份"）。本机卷默认最多保留约 7 天，且**主机/磁盘损坏时本机备份一起丢失**。
- `backend` 只读挂载 `backup_data`，`BACKUP_DIR=/backups` 由 `init` 写入配置，因此管理台「系统监控 → 备份」与 `/metrics` 的备份指标可用（`dwz_backup_last_success_timestamp_seconds` 等）。

日常检查：

```bash
cd /path/to/dwz-shorturl
docker compose -f docker-compose.deploy.yml logs --tail=80 backup
docker compose -f docker-compose.deploy.yml exec backup ls -lh /backups
docker compose -f docker-compose.deploy.yml exec backup df -h /backups
```

- 想**立即触发一次备份**（不改变配置）：`docker compose -f docker-compose.deploy.yml restart backup`。重启后循环会先执行一次备份；请随后看日志确认 `[backup] ok ...`，不要在已有备份正在写时中断（必要时先看日志）。
- 修改了 `.env` 的 `BACKUP_*` 变量后，需要重建容器让环境生效：`docker compose -f docker-compose.deploy.yml up -d --force-recreate backup`（`restart` 不会重新读取 `.env`）。
- 备份中不包含 `.env`、`app_config` 卷（JWT/会员密钥、SMTP 等配置）、`geoip_data`、`mysql_data` 原始文件。**异地容灾时请另外安全备份 `.env` 与必要配置**，并把 `APP_SECRET_KEY` 纳入密钥托管；丢失 `APP_SECRET_KEY` 会使已有登录会话与密码保护短链失效。
- 把备份文件从卷拷出（做异地同步/抽查时）：

```bash
sudo mkdir -p /srv/backups/dwz
docker compose -f docker-compose.deploy.yml cp backup:/backups/. /srv/backups/dwz/
ls -lh /srv/backups/dwz/
```

### 2.2 源码/裸机：`deploy/backup.sh`

`deploy/backup.sh` 同时备份管理库与公共库（分库模式；单库模式下两库同名会自动跳过第二份），主要环境变量：

| 变量 | 说明 |
| --- | --- |
| `DB_HOST` / `DB_PORT` | 数据库地址，默认 `127.0.0.1:3306` |
| `DB_ADMIN_USER` / `DB_ADMIN_PASS` / `DB_ADMIN_NAME` | 管理库账号/密码/库名（默认库名 `dwz_admin`） |
| `DB_PUBLIC_USER` / `DB_PUBLIC_PASS` / `DB_PUBLIC_NAME` | 公共库账号/密码/库名（默认库名 `1_xk7_cn`） |
| `BACKUP_DIR` | 备份目录，默认 `/www/server/dwz-admin/backups` |
| `KEEP` | **每个库**保留份数（默认 7，两库合计最多约 14 份；与 Compose 的"天数"语义不同） |
| `BACKUP_ENCRYPTION_KEY` | 可选；设置后输出 `.sql.gz.enc` 与 `.sha256` |

特性：口令走 `MYSQL_PWD` 不出现在 argv；dump 先写 `.part`，校验完成标记/gzip/可读性后原子改名；`flock` 防并发；失败清理残档并写 syslog；每库独立按份数轮转。依赖 `mysqldump`、`gzip`、`flock`、`sha256sum`（或 `shasum`），启用加密还需 `openssl`。

```bash
# 每日 03:00 备份（示例，凭据放仅 root 可读的环境文件，不要写进 crontab 明文）
# 0 3 * * * . /etc/dwz/backup.env && /www/server/dwz-admin/backup.sh >> /var/log/dwz-backup.log 2>&1
```

源码部署要让管理台显示备份状态，需在 `backend/configs/config.yaml` 设置 `backup.dir` 指向同一备份目录（`backup.max_age_hours` 默认 48，`backup.drill_max_age_days` 默认 30）；否则 `/metrics` 不会导出 `dwz_backup_*` / `dwz_restore_drill_*`，相关告警也不会触发（详见 3.5）。

### 2.3 加密与密钥管理

- 设置 `BACKUP_ENCRYPTION_KEY` 后，备份使用 `openssl enc -aes-256-cbc -pbkdf2 -iter 200000 -salt` 加密；**密钥必须与备份分开保管**（不要放在同一主机同一磁盘、不要上传到对象存储同一桶）。建议用密码管理器/密钥托管保存，并记录密钥版本。
- 生成密钥示例：`openssl rand -hex 32`。写入 `.env` 后限制权限 `chmod 600 .env`。
- **固定 `APP_SECRET_KEY`**：`APP_SECRET_KEY` 派生 `jwt.secret` / `jwt.member_secret`，进而影响管理员/会员会话、密码保护短链 Cookie、成员 TOTP 密文、通知渠道 `config_enc` 与告警网关令牌。升级前确认 `.env` 中已显式固定（root 600）并纳入密钥托管；v1.39.1 起 `init` 在变量缺失时会沿用现有 `config.yaml` 的密钥而不再静默轮换，但首次安装或配置卷丢失后仍会重新生成，显式固定最稳妥。
- **密钥丢失 = 加密备份不可恢复**。密钥轮换没有内置重加密：旧备份必须保留旧密钥；换密钥后新备份用新密钥，直到旧备份全部过期/清理。不要把密钥变更和旧密钥销毁同时进行。
- `.sha256` 用于检测传输损坏/截断，不是对抗恶意篡改的签名；对勒索软件/误删，应使用对象存储版本控制、不可变桶/保留策略与最小权限账号。
- 未设置密钥时产物是明文 `.sql.gz`，**不要**把未加密备份同步到不受信任的存储，也不要把明文备份留在共享目录。

### 2.4 把加密备份同步到异地

目标：即使主机/磁盘/机房丢失，也能从独立位置恢复；默认本机 7 天保留不能替代异地备份。建议流程：

1. 备份完成（看 `backup` 日志 `[backup] ok ...`）→ 从卷拷出到宿主机暂存目录（2.1 的命令）。
2. 用 rclone / rsync / 云厂商工具把 `.sql.gz.enc` 与 `.sha256` 同步到**独立故障域**（另一机器/对象存储）。
3. 异地保留**独立于本机 7 天**：例如每日保留 30–90 天 + 每月 1 份保留 12 个月（用对象存储生命周期/版本控制，或 restic/borg 快照）。
4. 至少每季度从异地下载一份，**解密 + 校验 + 恢复演练**；没验证过的异地备份不能算备份。

**rclone 同步到对象存储（S3 / OSS / COS 等，示例）**：

```bash
# 一次性：rclone config 创建 remote（例如 s3dwz），凭据限制为只写/列该前缀；配置文件权限 600
# 方案 A：直接同步已加密的备份文件（推荐；备份本身已是 AES-256）
rclone copy /srv/backups/dwz/ s3dwz:my-dwz-backups/ \
  --include '*.sql.gz.enc' --include '*.sha256' \
  --min-age 2m \
  --log-file /var/log/dwz-offsite.log --log-level INFO
```

- 用 `rclone copy`（只增不删），配合桶版本控制/生命周期；**不要直接 `rclone sync` 到"唯一"异地副本**——本地保留只有 7 天，`sync` 会把异地超过 7 天的文件也删掉（除非你明确要镜像并另做版本/快照）。
- `--min-age 2m` 避开刚写入/正在写的文件；`.part` 中间文件不在 include 内，不会被同步。
- 对象存储侧建议：私有桶、阻止公共访问、开启版本控制与生命周期、仅授予该前缀的写/列权限、独立凭据；服务端加密可选。若担心存储方可见性，可在 rclone 之上再加一层 crypt（需另管 crypt 密钥；备份文件本身已加密，仍必须保护 `BACKUP_ENCRYPTION_KEY`）。
- 不要用未加密的 `.sql.gz` 走公网对象存储。

**SFTP / 另一台机器（rsync 示例）**：

```bash
# 仅同步加密备份与校验文件；备份机到异地机走专用备份账号 + 仅密钥认证 + 限制目录
rsync -az --include '*/' --include '*.sql.gz.enc' --include '*.sha256' --exclude '*' \
  -e "ssh -i /root/.ssh/dwz_backup_ed25519 -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes" \
  /srv/backups/dwz/ backup@offsite.example:/srv/backups/dwz/

# 或仍用 rclone 的 sftp remote（在 rclone config 中配好 host/user/key_file）
rclone copy /srv/backups/dwz/ sftp:backups/dwz/ \
  --include '*.sql.gz.enc' --include '*.sha256' --min-age 2m
```

**定时任务示例**（脚本 `/usr/local/bin/dwz-offsite-sync.sh`，`chmod 700`）：

```bash
#!/usr/bin/env bash
set -euo pipefail
cd /opt/dwz
mkdir -p /srv/backups/dwz
docker compose -f docker-compose.deploy.yml cp backup:/backups/. /srv/backups/dwz/
rclone copy /srv/backups/dwz/ s3dwz:my-dwz-backups/ \
  --include '*.sql.gz.enc' --include '*.sha256' --min-age 2m
```

```cron
# 以 backup 服务实际启动时间往后推 30–60 分钟执行；每天一次即可覆盖每日备份
30 3 * * * /usr/local/bin/dwz-offsite-sync.sh >> /var/log/dwz-offsite-sync.log 2>&1
```

校验异地备份（在测试环境/隔离目录；`.sha256` 与备份文件放在同一目录）：

```bash
cd /srv/restore-test
# 从异地取回最新 .sql.gz.enc 与 .sha256 后：
sha256sum -c dwz-YYYYMMDD-HHMMSS.sql.gz.enc.sha256
export BACKUP_ENCRYPTION_KEY='...'
bash deploy/restore.sh --check --admin-only --file=dwz-YYYYMMDD-HHMMSS.sql.gz.enc
```

> 若备份未加密：先启用 `BACKUP_ENCRYPTION_KEY` 并确认新备份可恢复，再把历史明文备份移出共享存储/按保留策略清理。

#### 2.4.1 Compose 一键脚本（`deploy/backup_offsite.sh`）

仓库提供把「Compose 备份卷 → 异地 rclone remote」的自动化脚本，适合标准 `docker compose` 部署；它不复制明文 `.sql.gz`，不删除远端历史，且不会触碰主业务：

- 配置：`/data/dwz/offsite/offsite.env`（root 600，模板 `deploy/offsite.env.example`）+ `/data/dwz/offsite/rclone.conf`（root 600，rclone remote 凭据，只授予目标前缀写/列权限）。`OFFSITE_RCLONE_REMOTE` 例如 `s3dwz:my-dwz-backups/compose`。
- 脚本：`deploy/backup_offsite.sh`（安装位置 `/data/dwz/dwz-shorturl/deploy/backup_offsite.sh`）以只读方式挂载 `dwz-shorturl_backup_data` 卷，用 `rclone/rclone:1.68.2` 容器执行 `rclone copy` 与 `rclone check --one-way`，同步 `*.sql.gz.enc`、`*.sql.gz.enc.sha256` 与 `restore_drill.json`。
- 定时：`deploy/systemd/dwz-offsite-sync.service` 与 `.timer`（每天 14:30，示例；按 `dwz-backup` 实际启动时间顺延 30–60 分钟），**先配置目标并手工跑通一次再 `systemctl enable --now dwz-offsite-sync.timer`**。
- 本地演练：`OFFSITE_TEST_MOUNT_DIR=/data/dwz/offsite/test-target OFFSITE_RCLONE_REMOTE=/offsite-test OFFSITE_LOG_FILE=/data/dwz/offsite/test-sync.log OFFSITE_LOCK_FILE=/data/dwz/offsite/test-sync.lock deploy/backup_offsite.sh` 可验证复制、校验与锁逻辑（不是异地副本，演练后清理测试目录）。
- 校验：脚本失败退出非 0；日志 `/data/dwz/offsite/offsite-sync.log`，锁文件 `offsite-sync.lock`（`flock`）。远端取回后仍需按本节上方步骤做 `sha256sum -c`、解密与 `restore.sh --check`；对象存储侧配置版本控制/生命周期，不要用 `rclone sync` 删除历史。
- 生产现状（2026-12-30）：脚本与 systemd 单元已部署到 `/data/dwz/offsite` / `/data/dwz/dwz-shorturl/deploy`，并用本地暂存目标完成复制+校验演练（3 个文件；目标 `sha256sum -c` 通过）；**异地目标未提供，`offsite.env` 未创建、timer 未启用，因此尚无异地副本**。详见 `/data/dwz/offsite/README.md`。

### 2.5 Helm 的备份

Helm Chart **不会创建备份 CronJob**，也不备份外部 MySQL/Redis。`values.yaml` 的 `backup.dir` / `backup.encryptionKey` 只用于让 `deploy/backup.sh` 等脚本与后端读取；`backup.dir` 默认为空。可选做法：

- 使用托管 MySQL 的自动备份 + 时间点恢复（PITR），并定期演练恢复到临时实例；
- 使用平台/CSI 快照（如 Velero）并确认与 MySQL 一致性（通常需要停写或使用数据库层备份，文件系统快照不保证事务一致）；
- 在集群内创建 CronJob，挂载仓库脚本并执行 `deploy/backup.sh` 到 PVC/对象存储，再复制到异地；
- 无论哪种方式，都要独立配置异地副本、保留策略与恢复演练。若不用仓库的备份脚本/不设置 `backup.dir`，`/metrics` 不会导出备份/演练指标，`DwzBackupStale` 与 `DwzRestoreDrillNotHealthy` 不会触发——请用外部监控覆盖。

### 2.6 恢复演练：`restore.sh --check`

`deploy/restore.sh --check` 会把最新（或 `--file` 指定）的 dump 导入临时库，比对表数量并清理临时库，**不触碰线上库**；结果写入 `$RESTORE_DIR/restore_drill.json`（默认在备份目录），管理台与指标读取该文件。演练需要 `CREATE DATABASE` / `DROP` 权限；业务账号通常没有，使用 root 或专用演练账号（如 `DB_ADMIN_USER=root`）。加密备份需提供同一个 `BACKUP_ENCRYPTION_KEY`。

源码/宿主机方式（分库部署示例，库名/账号按实际替换）：

```bash
cd /path/to/dwz-shorturl
export DB_HOST=127.0.0.1 DB_PORT=3306
export DB_ADMIN_USER=root DB_ADMIN_PASS='***' DB_ADMIN_NAME=dwz_admin
export DB_PUBLIC_USER=root DB_PUBLIC_PASS='***' DB_PUBLIC_NAME=1_xk7_cn
export BACKUP_DIR=/srv/backups/dwz RESTORE_DIR=/srv/backups/dwz
export BACKUP_ENCRYPTION_KEY='***'    # 仅加密备份需要；未加密备份不要设置
bash deploy/restore.sh --check
```

- 单库部署（两个库名相同）：加 `--admin-only`，只演练一个库；或把两个库名都设成同一值。
- 只想验证某个特定 dump：`--check --file=/path/xxx.sql.gz.enc`；注意带 `--file` 的定点验证**不会**改写整体演练状态（`restore_drill.json`），避免用单文件验证"洗白"整体演练结论。
- 失败信息同时写 syslog；退出码非 0。常见失败：备份不完整/被截断、密钥不对、权限不足、备份目录不可写。**演练失败要当故障处理**，不要只调大过期阈值。

Compose 方式（在仓库检出目录执行；使用 `backup` 服务的一次性容器，保留 `backup_data` 卷、网络、`BACKUP_ENCRYPTION_KEY` 等环境，便于把演练状态写回真实卷）：

```bash
cd /path/to/dwz-shorturl
docker compose -f docker-compose.deploy.yml run --rm --no-deps \
  --name dwz-restore-drill \
  --entrypoint bash \
  -v "$PWD:/repo" -w /repo \
  backup -c 'DB_ADMIN_USER=root DB_ADMIN_PASS="$MYSQL_PWD" DB_PUBLIC_USER=root DB_PUBLIC_PASS="$MYSQL_PWD" DB_ADMIN_NAME="$DB_NAME" DB_PUBLIC_NAME="$DB_NAME" BACKUP_DIR=/backups RESTORE_DIR=/backups bash deploy/restore.sh --admin-only --check'
```

说明：该命令在 `backup` 服务（`mysql:8.0` 镜像）中运行仓库脚本，挂载当前仓库到 `/repo`；`$DB_NAME`、`$MYSQL_PWD`、`$BACKUP_ENCRYPTION_KEY` 来自 Compose 服务环境（即 `.env`），`--no-deps` 不启动/重建依赖容器。单库部署用 `--admin-only`；分库 Compose 请去掉 `--admin-only` 并传入实际的两个库账号/库名（`deploy/docker-compose.yml` 场景）。演练完成后，在管理台确认最近演练状态已更新；容器内没有 `bash` 或缺少 `awk` 等工具（例如自定义替换了 backup 镜像）时，请改用宿主机客户端按上面的方式执行，并在宿主机对备份文件独立执行 `sha256sum -c` 核验。

建议节奏：首次上线后、每次备份/密钥/升级策略变更后、以及**每季度**至少一次；升级前再做一次升级前备份的定点验证。管理台默认 30 天未演练提示、告警规则按 35 天/失败触发（见 3.5）。

### 2.7 真恢复

恢复是破坏性操作：会覆盖目标库当前数据。脚本会先自动备份当前库到 `$RESTORE_DIR/pre-restore-<时间>/`，并二次确认（`--yes` 跳过）。执行前：

1. 停止业务写入（Compose：`docker compose -f docker-compose.deploy.yml stop backend frontend backup`；源码部署停后端/systemd 服务）；保留 MySQL 运行。
2. 确认要恢复的备份文件完整且密钥可用；记录当前时间点、当前镜像版本、故障范围。
3. 执行恢复，完成后启动服务并验证 `/health`、短链跳转、管理台登录、关键数据；必要时回填需保留的新数据。

源码/宿主机恢复：

```bash
# 环境变量同 2.6；--admin-only / --public-only 可只恢复一个库，默认两个都恢复
bash deploy/restore.sh --file=/srv/backups/dwz/dwz_admin-20261229-030000.sql.gz.enc --yes
```

Compose 恢复（**停止 backup 前**先把备份文件放入 `backup_data` 卷，例如 `docker compose -f docker-compose.deploy.yml cp ./备份文件名 backup:/backups/`；若 backup 容器已停止，可用临时容器挂载 `backup_data` 卷放入）：

```bash
cd /path/to/dwz-shorturl
docker compose -f docker-compose.deploy.yml stop backend frontend backup
docker compose -f docker-compose.deploy.yml run --rm --no-deps \
  --name dwz-restore \
  --entrypoint bash \
  -v "$PWD:/repo" -w /repo \
  backup -c 'DB_ADMIN_USER=root DB_ADMIN_PASS="$MYSQL_PWD" DB_PUBLIC_USER=root DB_PUBLIC_PASS="$MYSQL_PWD" DB_ADMIN_NAME="$DB_NAME" DB_PUBLIC_NAME="$DB_NAME" BACKUP_DIR=/backups RESTORE_DIR=/backups bash deploy/restore.sh --admin-only --yes --file=/backups/<备份文件名>'
docker compose -f docker-compose.deploy.yml start backend frontend backup
```

恢复后检查：

```bash
curl -fsS https://s.example.com/health
# 抽查 3 条短链跳转、管理台登录、会员登录/找回、后台「系统监控」数据
# 查看 init/后端日志，确认没有迁移或配置错误
```

注意：

- 恢复脚本只处理数据库；`.env`、`app_config`（JWT/密钥/SMTP 等）、GeoIP 卷需自行保证一致/可恢复。若整个主机重建，先按原 `.env`/密钥恢复配置再恢复数据库；`APP_SECRET_KEY` 不同会使旧会话与密码保护短链失效。
- 恢复完成后的旧版本应用是否匹配：数据库 schema 由备份时间点决定；如恢复的是升级前备份，应同时把应用固定到对应旧版本 tag，再按 [RELEASE-PROCESS.md](RELEASE-PROCESS.md) 决定后续升级/补丁。
- 恢复会跑较长时间且产生大量 MySQL IO，建议在维护窗口执行；提前确认磁盘空间（含 pre-restore 备份空间）。

### 2.8 RTO / RPO 建议

以下是**建议目标**（不是软件保证），请按业务等级拍板并定期演练验证：

| 场景 | 建议 RPO | 建议 RTO | 达成前提 |
| --- | --- | --- | --- |
| 单机数据误删/损坏/升级失败 | ≤ 24 小时（默认每日备份）；如果业务不能接受，改为每小时或使用 PITR | 按数据量，常见 0.5–2 小时 | 有可用备份、密钥、恢复演练通过；升级前另做一次备份 |
| 整机/机房丢失 | ≤ 24 小时（每日备份已异地同步）；要更低则提高备份频率或使用 PITR | 2–4 小时（新主机重建 + 拉取固定镜像 + 恢复 + 验证） | 异地加密备份 + `.env`/密钥可恢复 + 固定镜像 tag + 重建演练 |
| 误操作/恶意删除 | 取决于最近可用的异地备份（建议每日 + 版本化/不可变） | 1–4 小时 | 异地版本化存储、访问控制、审计 |

- Compose 默认备份每 24 小时一次且只在本机卷：**主机丢失且未做异地同步时，RPO 实际不可接受**（可能是"无可用备份"），而不是 24 小时。先完成 2.4 的异地同步，再谈 RPO。
- 备份失败会持续扩大 RPO；`DwzBackupStale`（48 小时）与每日巡检要有人响应。
- RTO 取决于数据大小、磁盘/网络、恢复熟练度；建议每半年做一次"新主机 + 异地备份 + 固定镜像"的完整重建演练，并记录实际耗时；每季度做 `restore --check`。只做 `--check` 证明备份可导入，不等价于整机 RTO 演练。
- 若无法接受上述恢复目标：使用托管 MySQL（自动备份/PITR/多可用区）、更高频备份、或引入数据库复制/高可用；并在业务连续性计划中明确。

---

## 3. 监控与告警

### 3.1 现状：默认没有接入监控

- 后端暴露 Prometheus 文本格式的 `/metrics`；仓库提供 `deploy/prometheus/prometheus.yml`、`deploy/prometheus/alert-rules.yml`、`deploy/grafana/dwz-shorturl-dashboard.json`。
- **主应用 Compose 不包含 Prometheus、Alertmanager、Grafana 服务；仓库不附带任何真实通知渠道凭据。** `deploy/monitoring/` 提供参考监控栈与多渠道告警网关（`alertmanager.yml` + `alert_gateway.py` + `alert_channels.example.json`），默认只有本地落盘。v1.38 起可在后台「通知设置」维护渠道，由网关通过 `alert_gateway.env` 拉取；必须填写真实渠道并在 3.4 / 3.9 实测送达。不部署抓取时没有指标；只部署 Prometheus 不部署 Alertmanager/接收人时，告警不会通知到人；`alert-rules.yml` 里没有自动发送短信/IM 的逻辑。
- 请把"部署监控 + 配置 Alertmanager 接收人 + 实测一条告警送达"列为上线必做项；不要因为部署后没收到告警就认为系统健康。

### 3.2 `/metrics` 访问

- Nginx 的 `/metrics` 只允许 `127.0.0.1`、`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`，其余 `deny all`（见 `deploy/docker/web/nginx.conf`）。指标包含队列深度、连接/投递状态等运维信息，**不要**把它暴露到公网。
- **外层反向代理必须另行拦截**：若 Web 容器前还有宿主机 Nginx / 宝塔反代（例如 `1.xk7.cn → 127.0.0.1:8088`），容器看到的来源 IP 是代理地址（通常落在 allow 网段），上面的 allow/deny 不会挡住公网请求。必须在外层入口增加精确拦截，例如：

  ```nginx
  location = /metrics { return 404; }
  location ^~ /metrics/ { return 404; }
  ```

  生产 `1.xk7.cn` 已在宝塔 nginx 的 `extension/1.xk7.cn/metrics-deny.conf` 中配置（变更前备份至 `/data/dwz/backups/nginx-pre-metrics-deny-*`），验证公网 `https://1.xk7.cn/metrics` 返回 404、宿主机直连 `http://127.0.0.1:8088/metrics` 仍返回 200。不要把带 `/metrics` 的 allow 规则做成公网可达。
- Compose 下后端端口未发布到宿主机；可在容器内直连后端验证，或让 Prometheus 与 `dwz-net` 同网络后抓 `backend:8080`。

```bash
# 宿主经 Nginx 抓取（来源 IP 需在 allow 网段；默认 Docker 网桥地址通常在 172.16/12）
curl -fsS http://127.0.0.1:${HTTP_PORT:-80}/metrics | head

# 容器内绕过 Nginx 直连后端（backend 镜像带 wget）
docker compose -f docker-compose.deploy.yml exec backend wget -qO- http://127.0.0.1:8080/metrics | head
```

### 3.3 部署 Prometheus 并抓取

仓库示例 `deploy/prometheus/prometheus.yml` 的 target 是 `127.0.0.1:8080`，适用于后端直接监听宿主 `127.0.0.1:8080` 的源码/裸机部署。Compose 下请按实际网络调整，例如把 Prometheus 放入 `dwz-net` 后抓 `backend:8080`。在示例基础上至少确认：

```yaml
global:
  scrape_interval: 15s
  evaluation_interval: 15s

rule_files:
  - /etc/prometheus/alert-rules.yml

alerting:
  alertmanagers:
    - static_configs:
        - targets: ["alertmanager:9093"]   # 按实际 Alertmanager 地址修改

scrape_configs:
  - job_name: dwz-backend                  # 保持这个 job 名：DwzBackendDown 规则用 up{job="dwz-backend"}
    metrics_path: /metrics
    static_configs:
      - targets: ["backend:8080"]          # Compose 网络内；源码部署可改回 127.0.0.1:8080 或经 Nginx /metrics
        labels:
          service: dwz-shorturl
```

- 把 `deploy/prometheus/alert-rules.yml` 挂到 `/etc/prometheus/alert-rules.yml`（`rule_files` 指向它），或合并到你的规则目录并同步更新 `rule_files`。
- 若 Prometheus 不在 `dwz-net`，可采用宿主机抓取 `http://<host>:${HTTP_PORT:-80}/metrics`（来源 IP 必须在 Nginx allow 网段内，用实测确认），或显式暴露一个仅监控网段可访问的端口；不要放开公网。
- 验证：Prometheus **Targets** 页 `dwz-backend` 为 UP；**Alerts** 页能看到 13 条规则；`promtool check config` / `promtool check rules deploy/prometheus/alert-rules.yml`（若安装了 promtool）。
- 注意 `DwzBackendDown` 规则表达式是 `up{job="dwz-backend"} == 0`，改 `job_name` 会让该告警失效或误报。

### 3.4 Alertmanager：必须配置可达接收人

主应用 Compose 不包含 Alertmanager。可以使用 `deploy/monitoring/` 的参考栈（Alertmanager + 多渠道通知网关，见该目录 README），也可以自行部署 Alertmanager（或兼容告警路由）：在 `prometheus.yml` 的 `alerting.alertmanagers` 指向它，并配置真实可达的接收人（邮件、IM 机器人、Webhook、值班平台等）。**v1.38 起推荐在管理后台「通知设置」配置渠道**（企业微信/钉钉/飞书群机器人、Telegram、WxPusher、自定义 Webhook），网关通过 `alert_gateway.env` 的 `ALERT_CONFIG_URL` / `ALERT_CONFIG_TOKEN` 拉取并缓存；未设置 `ALERT_CONFIG_URL` 时仍读取本地 root 600 的 `alert_channels.json`，本地文件同时作为远程不可用时的兜底。接入步骤见 3.9；以下为通用最小示例（`alertmanager.yml`，请替换为你的地址/凭据）：

```yaml
route:
  receiver: oncall
  group_by: ['alertname', 'severity']
  group_wait: 30s
  group_interval: 5m
  repeat_interval: 4h
  routes:
    - matchers: ['severity="critical"']
      receiver: oncall
      repeat_interval: 1h

receivers:
  - name: oncall
    webhook_configs:
      - url: 'https://your-alert-gateway.example/hooks/dwz'
        send_resolved: true
    # 或邮件：
    # email_configs:
    #   - to: 'oncall@example.com'
    #     from: 'alertmanager@example.com'
    #     smarthost: 'smtp.example.com:587'
    #     auth_username: 'alertmanager@example.com'
    #     auth_password: '<smtp-password>'
```

**必须做一次送达测试**（至少验证路由、接收人和网络）：

```bash
# 方式一（若安装了 amtool）
amtool alert add DwzTestAlert severity=warning \
  --alertmanager.url=http://127.0.0.1:9093 \
  --annotation=summary='dwz 告警通道测试'

# 方式二：直接 POST 一条测试告警到 Alertmanager v2 API
curl -fsS -X POST http://127.0.0.1:9093/api/v2/alerts \
  -H 'Content-Type: application/json' \
  -d '[{"labels":{"alertname":"DwzTestAlert","severity":"warning"},"annotations":{"summary":"dwz 告警通道测试"}}]'
```

确认实际接收人渠道收到，并在 Alertmanager UI 看到分布；未收到就检查路由、接收人配置、网络与凭据。生产建议：critical 走可唤醒值班的渠道并配置升级/重复提醒；为计划维护设置 silence；记录值班表与告警处置手册；定期测试（例如每季度）确保通知链路没有静默失效。

> 只部署 Prometheus 而不部署 Alertmanager/接收人，告警只会停在 UI；等同于没有告警。

### 3.5 指标与告警规则

主要指标（完整列表以 `GET /metrics` 与 `backend/internal/handler/metrics.go` 为准）：

| 指标 | 含义 / 注意 |
| --- | --- |
| `dwz_up`、`dwz_uptime_seconds`、`dwz_goroutines` | 进程存活、运行时间、goroutine 数 |
| `dwz_db_up`、`dwz_public_db_up` | 管理库/公共库 ping（分库模式才导出 `dwz_public_db_up`；单库模式无该序列） |
| `dwz_redis_configured`、`dwz_redis_up` | 是否配置 Redis 及是否可连；未配置时 `up=0` 属正常 |
| `dwz_click_queue_pending`、`dwz_click_queue_capacity` | 点击内存队列当前深度/容量（容量为 2048） |
| `dwz_clicks_dropped_total` | 队满丢弃的点击数（**数据已丢失**，只增不减） |
| `dwz_clicks_persisted_total`、`dwz_clicks_failed_total`、`dwz_clicks_bot_ignored_total` | 落库成功/失败/被识别为 bot 的点击数 |
| `dwz_mail_outbox_pending`、`dwz_mail_failed_24h`、`dwz_mail_sent_24h`、`dwz_mail_last_sent_timestamp_seconds` | 邮件 outbox 积压/失败/发送状态（提供者可用时导出） |
| `dwz_webhook_jobs_pending`、`_processing`、`_failed_24h`、`_success_24h` | Webhook 投递队列 |
| `dwz_backup_last_success_timestamp_seconds`、`dwz_restore_drill_passed`、`dwz_restore_drill_last_success_timestamp_seconds` | 备份/演练新鲜度。**仅当 `backup.dir` 非空时导出**；未配置备份的部署没有这些序列，相关告警不会触发 |
| `dwz_sms_sent_total`、`dwz_sms_send_failed_total`、`dwz_sms_budget_rejected_total` | v1.34 短信计数器，**始终导出**（未启用 SMS 时为 0）。语义见下 |

**SMS 指标语义（v1.34）**：

- `dwz_sms_sent_total`：网关成功接受的验证码条数（注册与手机号找回共用），**仅统计成功**。
- `dwz_sms_send_failed_total`：网关/传输失败条数（非 200、业务返回码非 `00`、网络错误、3xx 重定向都算失败）；**不包含**同号冷却/同号日限拒绝。失败发送会释放已预占的全站预算。
- `dwz_sms_budget_rejected_total`：仅因**全站每日预算**（`sms.global_daily_limit`）耗尽被拒的次数；不含同号日限。注册与找回共用预算。
- 三者都是计数器，**进程启动后累计**，后端重启会归零；告警使用 `increase(...)` 而不是直接比较绝对值。默认始终导出 0，不依赖开关。

告警规则（`deploy/prometheus/alert-rules.yml`，共 13 条；阈值/`for` 以文件为准）：

| 告警 | 级别 | 触发条件（摘要） | 处置要点 |
| --- | --- | --- | --- |
| `DwzBackendDown` | critical | `up{job="dwz-backend"} == 0` 持续 1m | 进程/容器挂了、端口或抓取配置问题；看后端日志、`docker compose ps`、`/health` |
| `DwzDatabaseDown` | critical | `dwz_db_up == 0` 持续 1m | 管理库不可达；检查 MySQL 容器/连接/磁盘/凭据 |
| `DwzPublicDatabaseDown` | critical | `dwz_public_db_up == 0` 持续 2m | 分库模式公共库不可达（单库无该序列） |
| `DwzRedisDown` | warning | `dwz_redis_configured == 1 and dwz_redis_up == 0` 持续 2m | Redis 不可达：限流 fail-open、缓存退化；检查 Redis 进程、密码、内存；短信预算会 fail-closed |
| `DwzClickQueueDropping` | warning | `increase(dwz_clicks_dropped_total[5m]) > 0` 持续 5m | **点击正在丢失**；看队列 pending/capacity、MySQL 延迟/IO/CPU、突发流量；见第 6 节 |
| `DwzMailDeliveryFailed` | warning | `dwz_mail_failed_24h > 0` 持续 15m | 邮件重试耗尽：检查 SMTP 配置、服务商、收件人；看管理台邮件投递 |
| `DwzMailBacklog` | warning | `dwz_mail_outbox_pending > 20` 持续 15m | SMTP 慢/不可达或 worker 卡住 |
| `DwzWebhookDeliveryFailed` | warning | `dwz_webhook_jobs_failed_24h > 0` 持续 15m | 回调端失败/重试耗尽；管理台查看并重试 |
| `DwzWebhookBacklog` | warning | `dwz_webhook_jobs_pending > 50` 持续 15m | 回调端变慢/DB 写延迟/worker 异常 |
| `DwzBackupStale` | critical | `time() - dwz_backup_last_success_timestamp_seconds > 48h` 持续 30m | 备份超过 48 小时未更新；查 `backup` 日志、磁盘、MySQL、密钥；见 2.1 |
| `DwzRestoreDrillNotHealthy` | warning | 最新演练未通过，或成功演练超过 35 天，持续 30m | 运行 `restore.sh --check` 并排查失败原因；见 2.6。管理台默认按 30 天提示，告警阈值 35 天 |
| `DwzSMSSendFailed` | warning | `increase(dwz_sms_send_failed_total[10m]) > 0` 持续 5m | 网关/网络/配置/余额问题；手机号注册与短信找回会受影响；见 4.7 |
| `DwzSMSBudgetExhausted` | warning | `increase(dwz_sms_budget_rejected_total[10m]) > 0` 持续 5m | 全站每日预算触顶（默认 500）：先排查刷量/异常，再评估是否调高；当天后续请求被拒，次日按本地自然日重置 |

重要提醒：

- **没有序列 ≠ 健康**：备份/演练指标仅在 `backup.dir` 配置后导出。若 `curl .../metrics | grep dwz_backup` 为空，说明备份状态未被采集，`DwzBackupStale`/`DwzRestoreDrillNotHealthy` 永远不会触发；请先修好采集，或用外部监控替代。
- `DwzClickQueueDropping` 一旦触发就是已发生的数据丢失（点击统计偏低），不是预测；应视为数据准确性事故并记录影响时间段。
- 备份失败时 `dwz_backup_last_success_timestamp_seconds` 仍指向上次成功时间，48 小时后才触发；每日巡检看备份日志/管理台并配合 `backup` 失败日志。Compose 备份没有主动通知，建议把 `backup` 日志纳入日志告警或定期检查。
- 告警规则里 `DwzBackendDown` 依赖 Prometheus 抓取 job 名 `dwz-backend`；自建配置时保持一致。
- 短信告警是 warning 级别；请确保 warning 也能到值班渠道，而不是只路由 critical。短信失败在注册/找回场景会直接影响用户，预算耗尽可能是被刷量的信号。

### 3.6 Grafana 面板

`deploy/grafana/dwz-shorturl-dashboard.json` 可通过 Grafana **Import** 导入（见 [deploy/grafana/README.md](deploy/grafana/README.md)），覆盖服务健康、点击管线、Webhook、邮件 outbox 与备份/演练面板。面板不会自动创建/配置数据源，也不会由 Compose 自动部署 Grafana。当前面板**不包含**短信指标面板；如需观察短信，请自行添加 `dwz_sms_sent_total` / `dwz_sms_send_failed_total` / `dwz_sms_budget_rejected_total` 的 `increase(...)` 面板与告警。

### 3.7 运维自检清单（监控）

- [ ] Prometheus Targets 中 `dwz-backend` 为 UP；Alerts 页能加载 13 条规则。
- [ ] Alertmanager 已配置可达接收人；用测试告警实际收到通知；critical/warning 路由明确。
- [ ] `/metrics` 仅在允许网段可访问（公网访问返回 403/404）。
- [ ] 备份/演练序列存在（或明确由外部监控覆盖）；`dwz_backup_last_success_timestamp_seconds` 每日更新。
- [ ] 已演练至少一次：停止/模拟故障 → 收到告警 → 按手册处置。
- [ ] 维护窗口有 silence 流程，避免升级时误报干扰。

### 3.8 单机 Compose 参考部署（`deploy/monitoring/`）

仓库新增 [deploy/monitoring/](deploy/monitoring/README.md) 参考实现：Prometheus v2.55.1、Alertmanager v0.27.0、Grafana OSS 11.3.1 以独立 Compose 项目运行，全部 `network_mode: host` 且只监听 `127.0.0.1`（9090 / 9093 / 3000），并设置内存上限；Prometheus 抓取 `127.0.0.1:8088/metrics`，Grafana 自动配置数据源和 `deploy/grafana/dwz-shorturl-dashboard.json`。Alertmanager 路由到本地告警网关 `alert_gateway.py`（`127.0.0.1:9095`）：网关始终写审计日志 `alerts.log`，并按后台「通知设置」拉取到的已启用渠道（或本地 root 600 的 `alert_channels.json`）转发到企业微信 / 钉钉 / 飞书群机器人、Telegram、WxPusher 或自定义 Webhook（负载格式参考 MIT 许可的 [netcccyun/dnsmgr](https://github.com/netcccyun/dnsmgr)）；没有任何渠道时仅落盘，**不是真实值班通知**。远程拉取、缓存降级、测试与失败语义见 3.9 与该目录 README；真实送达仍按 3.4 实测。

生产 `1.xk7.cn` 已按此结构部署（2026-12-30）：Prometheus Targets `dwz-backend` = up、13 条规则加载、Grafana 数据源健康检查通过且看板自动导入（26 面板）；告警网关 `dwz-alert-gateway` 监听 `127.0.0.1:9095`，Alertmanager 经 `dwz-gateway` 路由，`DwzTestAlert` firing/resolved 及后续模拟 WeCom/Webhook 投递均已验证；随后完成一次真实恢复演练，`DwzRestoreDrillNotHealthy` 消失、当前无活动告警。**v1.38.0 上线后**：`init` 应用 `add_v138_notification_channels.sql`（`schema_migrations=58`），网关配置切换到远程拉取模式（`alert_gateway.env` 600、`/health` 为 `source=remote`）；用一条临时自定义渠道验证了「后台加密存储 → `gateway-config` 解密 → 网关拉取 → 本机模拟 Webhook 收到告警」，测试渠道随后删除（缓存空且 600）。**随后管理员已通过后台「通知设置」新增真实 WxPusher 渠道「测试」并测试发送成功（审计 `sent:true`），网关已在 TTL 内自动拉取（`source=remote, channels=1`）；13:27–13:28 经真实 Alertmanager 发送 `DwzV138RealChannelTest` firing/resolved，网关两次 `channel=测试 type=wxpusher ok=True detail=ok`、`POST /alerts` 200，活动告警清空，真实值班送达链路已端到端通过。** 异地备份目标仍待提供（见 2.4.1）。默认安装/Compose 仍不自动携带本监控栈，本项以实际部署验证记录为准。

### 3.9 通知设置与告警网关接入（v1.38）

管理后台「系统 → 通知设置」用于维护监控告警渠道（仅 `configs.read` 可查看，`configs.update` 可写/测试；写操作沿用高风险操作二次验证）：

1. **填写并测试渠道**：新增渠道（企业微信/钉钉/飞书群机器人、Telegram、WxPusher、自定义 Webhook），保存后点击行内「测试发送」或弹窗「保存并测试」。列表/编辑回显只显示 `******`；保持 `******` 或留空表示不修改已存凭据。测试发送限流 10 次/10 分钟；失败会显示上游具体原因。真实渠道需由运营者提供自己的 Webhook/Token；仓库与默认部署不包含任何凭据。
2. **写入网关配置**：以 `configs.update` 管理员打开展开「告警网关接入（运维）」→「获取接入令牌」，将 `ALERT_CONFIG_URL=http://127.0.0.1:8088/admin/api/notification-channels/gateway-config` 与 `ALERT_CONFIG_TOKEN=<令牌>` 写入 `/data/dwz/monitoring/alert_gateway.env`（`chmod 600`，不入库/不进工单）；`dwz-alert-gateway.service` 通过 `EnvironmentFile=-/data/dwz/monitoring/alert_gateway.env` 加载。令牌由 `jwt.member_secret` 派生，`jwt.member_secret` 轮换后需重新获取并重启网关；**不要**把令牌贴进聊天、Issue 或 `UPGRADE-NOTES`。
3. **重启并核验**：`systemctl restart dwz-alert-gateway.service`；`curl -sS http://127.0.0.1:9095/health` 应显示 `source: "remote"` 与预期 `channels`（未配置任何渠道时 `channels: 0`、`source: "remote"` 仍属正常）。网关默认 15 秒（`ALERT_CONFIG_TTL`）内复用结果并原子写入 `/data/dwz/monitoring/alert_channels.cache.json`（root 600）。
4. **后台不可用时的行为**：网关远程拉取失败（超时/401/格式错误）时先使用内存或文件缓存，再回退本地 `alert_channels.json`，最后才无渠道；因此短链后端停机/重启时仍可用最近一次缓存发送 `DwzBackendDown`。远程成功返回空列表是权威结果（停用全部渠道），不会回退旧本地文件。`/health` 的 `source` 为 `remote` / `cache` / `file` / `none`，不输出令牌或 URL。
5. **真实送达验收**：在后台创建至少一个真实渠道并测试成功；再按 3.4 向 Alertmanager 投递一条 firing + resolved 测试告警，确认群/接收端实际收到，随后恢复队列清空。仅模拟端点成功不等于真实值班链路已验证。

---

## 4. 短信上线清单（v1.34）

v1.34 在 v1.33 短信注册基础上增加：手机号唯一约束、全站每日预算、仅 HTTPS 网关、手机号找回密码。短信配置在**管理后台「系统配置 → 短信服务 / 注册方式」**维护（存 `system_configs`，不需要改 `.env`/重启）。

### 4.1 配置项与默认值

| 配置键 | 默认值 | 说明 |
| --- | --- | --- |
| `sms.enabled` | `false` | 总开关。**配置完成前保持 false** |
| `sms.api_url` | `https://ffsms.0654.cn/api/v1/send` | 0654 短信通道 3 发送接口；**必须 HTTPS**；仅 `localhost` / 回环 IP 允许 HTTP 用于本地测试；HTTP 客户端不跟随重定向，3xx 视为失败 |
| `sms.account` | 空 | 服务商接口账号（不是网页登录账号） |
| `sms.password` | 空 | 接口密码（32 位 MD5 或明文均可）；读取只显示掩码，掩码回写不会覆盖真实密码 |
| `sms.sign` | 空 | 短信签名（自动加【】） |
| `sms.template` | 模板 | 启用时必须包含 `{code}`；支持 `{minutes}` 占位符 |
| `sms.code_ttl` | `300` 秒 | 验证码有效期（默认 5 分钟） |
| `sms.send_interval` | `60` 秒 | 同手机号重发冷却 |
| `sms.daily_limit` | `10` 条/手机号/天 | 同号日限（1–100） |
| `sms.global_daily_limit` | `500` 条/全站/天 | **全站每日预算**；`0` = 不限制；合法范围 0–100000。建议保留上限，不要设为 0 |
| `member.registration_enabled` | `true` | 开放前台注册；关闭后登录页隐藏注册入口并拒绝新注册，**已有会员不受影响** |
| `member.registration_mode` | `email` | `email` 仅邮箱；`both` 邮箱或手机号；`phone` 强制手机号注册（要求短信已完整启用） |

保存配置时会做联检：开启 `sms.enabled` 必须有合法 HTTPS URL、账号、密码、签名、含 `{code}` 的模板，数值合法；`registration_mode=phone` 必须短信完整启用；校验失败返回 400 中文错误且**不落库**。因此**不要尝试保持 `phone` 模式同时关闭短信**：先把注册方式切回 `both`/`email`，再关闭短信。

### 4.2 上线前检查（先全部满足再开开关）

- [ ] **备份与迁移**：按 [RELEASE-PROCESS.md](RELEASE-PROCESS.md) 升级前备份；确认已升级到 v1.34.0+ 且 `add_v134_sms_hardening.sql` 成功执行（见 4.3 的唯一约束检查）。
- [ ] **网关与余额**：在 0654 控制台确认短信通道 3 已开通、余额充足、发送频率/签名报备完成；用服务商方式核对账号密码与签名模板。**先在预发或低预算窗口实测一条真实发送**，不要直接在全量开启后才发现网关不可用。
- [ ] **合规页面**：确认已部署的 `privacy.html`、`terms.html`、`report.html` 为 v1.34+ 版本：写明手机号/验证码/合成邮箱的收集与用途、委托 0654 短信服务商发送、数据保存期限、举报与联系渠道（无占位联系方式）；如自托管更换了服务商或联系方式，按实际修改并同步生效日期。
- [ ] **隐私/协议变更已评审**：短信找回、手机号注册、Bio 留资、vCard 展示等数据项与对外说明一致；用户同意与退订/注销路径明确。
- [ ] **告警已就绪**：`DwzSMSSendFailed`、`DwzSMSBudgetExhausted` 能经 Alertmanager 送达值班人（见第 3 节）；否则出问题无人知晓。
- [ ] **预算与配额**：确定 `sms.global_daily_limit`（默认 500 是护栏，不是目标）、`sms.daily_limit`、`member.max_links`（默认 1000）、`shorturl.anon_rate_max` 等；理解全站预算耗尽会导致当天所有手机号验证码请求失败（邮件渠道不受影响）。
- [ ] **回滚预案**：明确谁有权切回 `email` 模式/关闭短信、如何通知用户；知悉仅手机号注册的账号在短信不可用时无法自助找回密码，管理员可经后台会员管理重置密码（`PUT /admin/api/members/:id/password`，需权限与二次验证）。
- [ ] **Redis 可用**：生产应启用 Redis；验证码、冷却、日限、全站预算与原子消费在配置 Redis 时依赖 Redis（未配置时退回进程内内存，仅单实例、重启丢失、多副本不共享；见 4.6）。

### 4.3 手机号唯一约束迁移

v1.34 迁移 `backend/migrations/add_v134_sms_hardening.sql` 会新增：

- 生成列 `members.phone_unique VARCHAR(20) GENERATED ALWAYS AS (NULLIF(phone,'')) STORED`；
- 唯一索引 `uniq_members_phone_unique (phone_unique)`（空手机号在生成列为 NULL，不冲突）；
- `system_configs` 写入 `sms.global_daily_limit=500`，并更新 `sms.api_url` 描述为仅 HTTPS。

**升级前必须先查重复非空手机号**（迁移不会自动删除/合并账号；存在重复时建唯一索引会失败）：

```sql
-- 只读检查；返回行即重复
SELECT phone, COUNT(*) AS c FROM members WHERE phone <> '' GROUP BY phone HAVING c > 1;
```

如有重复：导出清单，按内部流程确认归属/合并/清理（通常保留一个账号的手机号、另一个账号改为邮箱或解除手机绑定；不要盲目批量删账号），再执行升级/重新运行迁移。清理后验证：

```sql
SHOW INDEX FROM members WHERE Key_name = 'uniq_members_phone_unique';
SELECT COUNT(*) FROM schema_migrations;   -- 截至 v1.40.0 共 60 条（v1.39.0 为 59 条、v1.38.0 为 58 条；以 cmd/migrate -status 为准）
```

迁移是幂等的（列/索引存在则跳过，配置 `INSERT IGNORE`/`UPDATE`）；若升级失败在唯一索引步骤，先清理重复号再重跑 `init`/迁移，不要把失败记录手工写进 `schema_migrations`。不确定时恢复升级前备份再处理。

> **v1.40.0 生产升级（2026-12-30）**：`init` 应用 `add_v140_link_tags.sql`，`schema_migrations=60`、`tags/short_url_tags` 表创建、UTM 5 列保留；`/openapi.json` 1.40.0 / 234 路径 / 293 操作；标签 API 全流程冒烟（创建标签与带标签短链、筛选、批量添加、改名、删标签保留短链）通过并清理临时数据；升级前后 `member_secret` 哈希一致、网关 `source=remote, channels=1`。完整记录见生产 `UPGRADE-NOTES.md`。

### 4.4 手机号找回流程验收

在预发环境（或生产低预算灰度窗口）用测试手机号完成并记录：

- [ ] 登录页「忘记密码」出现「邮箱找回 / 手机号找回」切换；短信未配置/关闭时只显示邮箱找回。
- [ ] `send_reset_sms_code`：已注册手机号能收到 6 位验证码；未注册手机号返回**同样的成功提示**（防枚举），且不触发网关、不占用该号冷却/日限（只有 IP 限流计数）。
- [ ] 冷却 60 秒、同号日限 10 条、全站预算上限（预发可把预算临时调低到 5–10 验证）、IP 限流（发送 10 次/10 分钟，重置 20 次/10 分钟）均按预期返回 429/`10005`；短信未配置时返回 422/`10031`。
- [ ] 错误验证码/过期/重复使用均失败；错误次数达到 5 次后旧验证码作废；验证码 5 分钟过期。
- [ ] 正确验证码重置后：旧密码登录失败、新密码登录成功、重置验证码不可重放、**旧会话全部失效**、不自动登录。
- [ ] 手机号 + 密码可直接登录（`sms.enabled=false` 时也可登录；短信只影响发送与找回）。
- [ ] 注册方式：`email`/`both`/`phone` 三种模式页面与接口行为正确；`registration_enabled=false` 隐藏注册并拒绝新注册；强制手机号模式下无短信配置无法保存；重复手机号注册给出可读错误。
- [ ] 并发/重放：两个并发请求消费同一验证码只有一个成功（条件消费）；建议按现有测试（`go test ./internal/service ./internal/handler`、`tests/integration/v133_test.py`、`v134` 相关测试）验证。
- [ ] 前端可访问性：手机号找回表单标签、键盘操作、倒计时、loading 防重复；移动端布局。
- [ ] 指标：成功 → `dwz_sms_sent_total` 增加；故障/错误凭据 → `dwz_sms_send_failed_total` 增加；预算耗尽 → `dwz_sms_budget_rejected_total` 增加且失败发送不残留预算占用。

### 4.5 灰度步骤

前提：`sms.enabled=false`、`member.registration_mode=email`（或当前线上状态），且 4.2 已完成。

1. **配置但不启用**：在后台填写 `sms.api_url`（HTTPS）、`sms.account`、`sms.password`、`sms.sign`、`sms.template`，核对 `sms.code_ttl` / `sms.send_interval` / `sms.daily_limit` / `sms.global_daily_limit`；全部保存成功后保持 `sms.enabled=false`。确认密码字段显示掩码，重新打开页面不回显明文。
2. **低峰启用网关**：在低峰把 `sms.enabled=true` 保存（联检必须通过）；此时注册方式仍为 `email`，不影响原有邮箱注册/找回。观察 `dwz_sms_sent_total` 保持 0、服务日志无异常（若没有手机号账号，不发短信）。
3. **小流量验证**：把 `sms.global_daily_limit` 暂设为较小值（如 50–100，按预期测试量），在需要时把 `member.registration_mode` 切到 `both`（保留邮箱路径）；用真实手机号完成注册/找回验收；检查实际收到短信、网关余额扣减、指标与告警正常。若失败，先按 4.7 排查，不要急着放开。
4. **观察 24–72 小时**：关注 `dwz_sms_sent_total` / `dwz_sms_send_failed_total` / `dwz_sms_budget_rejected_total`、`DwzSMSSendFailed`、`DwzSMSBudgetExhausted`、网关余额、注册量、举报与滥用迹象、客服反馈。确认稳定后把预算调到批准的额度（默认 500）。预算不是越高越好：它是被刷量时的止损线。
5. **可选：强制手机号注册**：只有在业务决定"新用户必须手机号"且 4.4 全通过后，才把 `member.registration_mode` 切到 `phone`；现有邮箱账号不受影响。若同时要关闭公开注册，保持 `member.registration_enabled=false`（注意：关闭注册后新用户无法注册，真正需要时再开）。
6. **持续复核**：每次改模板/签名/服务商/预算后重跑关键验收；每季度复核隐私页面、短信供应商与告警通道。

### 4.6 回滚（切回 email 模式）

| 场景 | 动作（按顺序） |
| --- | --- |
| 短信供应商故障、凭据/余额异常、发送失败告警 | 先把 `member.registration_mode` 从 `phone` 改为 `both` 或 `email`（保留邮箱注册/找回）；再排查/联系供应商。若短期无法恢复，可把 `sms.enabled=false`（之后手机号找回入口隐藏，手机号+密码登录仍可用） |
| 被刷量 / 预算耗尽 / 费用异常 | 立即把预算降至较低值或暂把注册模式切回 `email`、必要时 `sms.enabled=false` 止血；保留日志与指标，排查来源后决定是否恢复；不要盲目把预算调到无限（`0`） |
| 合规/隐私页面问题或误发 | 关闭短信（先切模式再关 `sms.enabled`），修正页面/模板并经评审后再上线；按内部流程评估通知受影响用户 |
| 发现手机号重复/迁移异常 | 暂停手机号注册（切 `email`/`both` 并停短信）；按 4.3 清理/修复后重新升级；必要时按第 2.7 节恢复备份 |

回滚注意：

- **不要**在 `registration_mode=phone` 时直接关闭 `sms.enabled`：配置保存联检会拒绝（400）；必须先把模式切回 `both`/`email`。
- 关闭短信后：`sms_available=false`，登录页只显示邮箱找回；手机号+密码登录仍然可用；**仅用手机号注册的账号**（邮箱为 `sms_<手机号>@phone.invalid`）无法自助邮箱找回，也无法短信找回；管理员可在后台会员管理重置其密码（`PUT /admin/api/members/:id/password`）。需提前告知/准备预案。
- 关闭公开注册（`registration_enabled=false`）不影响已有会员登录、找回（邮箱/短信按服务可用性）与使用；只影响新注册。
- 回滚后保留指标/日志/alerts 证据（谁在何时改了哪个配置、哪些请求失败）；不要删除 `system_configs` 审计线索。

### 4.7 短信故障排查

| 现象 | 检查 | 处理 |
| --- | --- | --- |
| 保存 `sms.enabled=true` 返回 400 | 页面提示缺失项；API URL 是否 HTTPS（非回环）；模板是否含 `{code}`；`registration_mode=phone` 是否短信未完整启用；数值范围 | 补齐配置；非 loopback 的 HTTP URL 改为 HTTPS；调整后重存 |
| 保存 `registration_mode=phone` 失败 | 短信是否完整启用（URL/账号/密码/签名/模板） | 先完成短信配置并启用，再切 `phone`；或先选 `both`/`email` |
| 验证码收不到、`dwz_sms_send_failed_total` 上升 | 后台配置是否完整；`sms.enabled`；网关账号/密码/签名/模板；0654 余额与通道状态；网络/DNS/TLS/出站 443；日志错误；是否 3xx 重定向（被算作失败） | 修配置/续费/联系服务商；确认恢复后观察 `sent` 增加、`failed` 停止；预算是否被释放 |
| 注册/找回返回 429、`dwz_sms_budget_rejected_total` 上升 | 是否全站预算耗尽；是否有刷量；同号日限/冷却/IP 限流也可能返回 429 | 先查异常来源；预算次日（服务器本地自然日）重置；评估是否调高预算；必要时切回 `email` 模式止血 |
| 验证码错误/过期 | 用户输入、5 分钟 TTL、是否已重发导致旧码作废、错误 5 次作废；服务器时间 | 让用户重新获取；检查时间同步；不要放宽 TTL/尝试次数来"解决" |
| 用户重置成功但登录不了 | 是否用了新密码；旧会话被吊销是预期行为 | 用新密码登录；旧密码失效正常 |
| Redis 不可用时的短信 | `dwz_redis_configured`/`dwz_redis_up`；日志；Redis 容器 | 生产短信依赖 Redis 做冷却/日限/预算/验证码；Redis 不可用时会话预算预占 fail-closed、发送失败（不调用网关），请先恢复 Redis；不要为了"先发出去"绕过 Redis 保护 |
| 多副本/多实例短信异常 | 未配置 Redis 时验证码与冷却存内存（单进程），多副本不共享 | 生产必须配置共享 Redis；不要在多副本下关闭 Redis 依赖 |

---

## 5. 匿名建链与开放注册治理

### 5.1 默认事实（v1.34 默认即为公开可注册/可游客建链）

| 配置 | 默认 | 含义 |
| --- | --- | --- |
| `shorturl.require_registration` | `false` | 游客（未登录）可创建短链；设为 `true` 后匿名创建被拒（提示先注册/登录） |
| `member.registration_enabled` | `true` | 前台开放注册（登录页显示注册入口、接受新注册） |
| `member.registration_mode` | `email` | 仅邮箱注册（可选 `both` / `phone`） |
| `shorturl.anon_rate_max` / `shorturl.anon_rate_window` | `20` 次 / `60` 秒 | 游客创建按 IP 的限流（Redis 故障时限流 fail-open） |
| `member.max_links` | `1000` | 每个会员的在线短链上限默认值 |
| `sms.global_daily_limit` | `500` | 所有短信（注册+找回）的全站日预算（0=不限） |

**风险**：默认配置面向公开互联网时，任何访客都能匿名生成短链，任何人都能注册账号；可能被用于钓鱼/诈骗/垃圾推广/违法内容、刷点击/消耗存储、批量注册、短信轰炸（有全站预算和同号/IP 限流但仍是成本与滥用面）。公开运营需要**运营治理与值守**，不能只依赖软件默认值。

> **生产现状（2026-12-29 起）**：`1.xk7.cn` 已在后台系统配置中将 `shorturl.require_registration` 设为 `true`，公网匿名建链关闭，只有登录后的管理员 / 会员可建链；`member.registration_enabled=true`、`member.registration_mode=email`（注册仍开放但需邮箱验证），短信仍关闭。代码默认值仍为 `false`，其他部署请按自己的开放策略设置。

现有能力（防止误判为"已有完整防护"）：URL 违规词库拦截、举报入口与违规审核队列（人工处理）、目标链接健康巡检（只提示、不自动停用）、IP 限流、会员链接配额、Bot 过滤。**未实现/规划项**：图形或行为验证码、URL 信誉库/威胁情报自动判定、自动下架、自动化的举报 SLA 保障。不要对外宣称这些已自动识别或自动拦截。

### 5.2 内部/受控使用（推荐）

- 在后台系统配置把 `shorturl.require_registration` 设为 `true`：匿名创建被拒，只有登录用户/管理员可建链。
- 收紧注册：`member.registration_enabled=false` 关闭公开注册（已有会员继续使用，管理员可重置密码）；或保留注册但使用 `email` 模式并配合 SSO/OIDC/SCIM 等已有企业能力（如已配置）。关闭注册后若需要新增内部账号，可临时开启注册（配合受控邮箱域名/审批）或通过现有 SSO/SCIM 预配。
- 同时评估 `member.max_links`、`shorturl.anon_rate_max/window`（若仍有匿名入口）、自定义短码、域名白名单/黑名单等配置；保留违规词库与举报审核。
- 若无需短信，保持 `sms.enabled=false`；若仅内部使用手机号，仍按第 4 节灰度并设低预算。
- 定期在后台查看会员列表、短链列表、举报审核与审计日志；离职/外包账号及时禁用。

### 5.3 面向公网开放时

如果业务决定对公众开放游客建链/注册，建议至少：

1. **先正式拍板风险与责任**：谁负责举报审核、值班时段、下架 SLA；对外页面承诺（目前 `report.html`/`terms.html` 写明 48 小时内人工复核）必须有人员与流程兑现，否则先收紧到 `require_registration=true` 或关闭注册。
2. **降低滥用面**：优先要求登录后建链（`require_registration=true`），或关闭公开注册改为邀请/审批；设置合理的 `member.max_links`、IP 限流、全站短信预算、单号日限；关注举报关键词与审核队列。
3. **规划并补齐（当前未实现，不要在对外材料中宣称已具备）**：
   - 登录/注册/建链的人机验证（验证码/行为挑战）；
   - URL 信誉库/威胁情报/域名黑名单的自动判定与处置；
   - 自动下架与可观测的举报 SLA（工单、时限、回访）；
   - 更细的配额与风控（新账号限额、异常行为检测）。
4. **建立人工兜底**：举报入口、16 位查询编号、审核队列与处置流程；对确认违规的链接停止跳转/删除，并按 `terms.html`/`report.html` 的承诺处理；保留审计记录。
5. **监控与复盘**：举报量、违规处理时长、超时工单、异常注册/发送/点击、`dwz_sms_budget_rejected_total`、`dwz_clicks_dropped_total` 等；按月复盘并调整默认策略/配额。

---

## 6. 容量、压测与恢复边界

### 6.1 点击队列：2048 满了就丢

- 点击事件先进入**进程内**内存队列（`clickQueueSize = 2048`；`dwz_click_queue_capacity=2048`），后台 worker 批量落库；队列满时**新点击直接丢弃**，`dwz_clicks_dropped_total` 增加，不重试、不补齐；`dwz_click_queue_pending` 反映积压。
- 影响：点击明细/统计偏低；跳转请求本身仍返回 302（丢弃不报错给访客），所以**不能只看错误率/可用性**，必须看 `DwzClickQueueDropping` 与 `dwz_click_queue_pending`。
- 触发原因通常：MySQL 写入变慢/锁/磁盘 IO 瓶颈、突发流量、`click_logs` 表过大/索引/分区维护、备份/大查询抢占 IO、CPU 不足。处置：先看 MySQL 与主机指标、慢查询/连接数；缓解写入压力、增加资源；记录丢失窗口与影响；见 6.4 压测。
- 队列是单进程的：后端多副本时每个副本各自 2048 且各自丢各自的，指标按实例聚合；不要认为多副本会共享/扩大队列。当前默认部署为单 backend。

### 6.2 k6 基线不是容量结论

仓库的 `tests/load/k6_baseline.js` 在 E2E 隔离栈中跑：redirect 30 RPS、home 5 RPS，各 15 秒；阈值：checks > 0.99、失败率 < 0.01、redirect p95 < 400ms / p99 < 1000ms、home p95 < 1000ms。它用于**发现性能回归/冒烟**（阈值即门禁），不是生产容量认证：只覆盖只读热路径、短时、隔离环境、默认数据量，不覆盖创建/管理 API、写入、冷缓存、真实数据规模或生产硬件。不要把"E2E 的 k6 通过"当作"生产能扛 30 RPS 或更多"。

### 6.3 单机 MySQL / Redis 的边界

- Compose：MySQL 与 Redis 各一个容器，数据在本地卷；无主从/故障转移/跨机复制；MySQL 是单写入点，Redis 单点；主机故障=整站不可用。Redis 配置 `appendonly yes`、`maxmemory 256mb`、`maxmemory-policy noeviction`：写满时可能拒绝写入（而非淘汰），影响缓存/限流/队列/短信预算；需要监控内存。
- MySQL 单机风险：磁盘满、IO 抖动（点击队列丢弃、备份/恢复慢）、连接数/慢查询、升级锁表、数据损坏；备份恢复是主要保护。生产关键业务建议托管 MySQL（自动备份/PITR/高可用）与独立 Redis（持久化/监控/哨兵或托管），并调整容量。
- Redis 故障行为：缓存退化；主流程限流对部分路径 fail-open（不是安全保证）；短链恢复可回源 DB；短信（v1.34）的验证码/冷却/日限/全站预算在 Redis 已配置但不可用时对发送**fail-closed**（不会超发），需先恢复 Redis；未配置 Redis 时用进程内存，多副本不共享。详见第 4 节。
- 同一主机上 MySQL、Redis、backend、backup、前端共享 CPU/内存/磁盘 IO；备份 dump 与恢复会显著争抢 IO，重要活动前避免与恢复/大备份重叠。
- 数据库/磁盘容量：点击明细持续增长；监控磁盘使用率与表大小，提前扩容/归档/分区维护；磁盘满会同时导致 MySQL 写失败、备份失败、容器异常。不要用删除当前数据卷的方式"清空间"。

### 6.4 建议的 2x 峰值压测与告警

发布/大活动前按以下步骤准备（不替代正式容量规划）：

1. **量化基线**：从生产监控取近 30 天的峰值 QPS（跳转、建链、管理/会员 API）、活跃短链数、`click_logs` 行数/日增、MySQL 数据/磁盘大小、连接数、队列 pending 与丢包、p95/p99。
2. **在预发/隔离环境压到 ≥2× 预期峰值**（持续 30–60 分钟，包含跳转 + 建链/管理查询等真实混合流量；使用接近生产的数据量与硬件规格；避免直接压生产）。
3. **同时观测**：`dwz_clicks_dropped_total`、`dwz_click_queue_pending/capacity`、`dwz_clicks_failed_total`、p95/p99、错误率、MySQL CPU/IO/慢查询/锁等待/连接数、Redis 内存/命中、磁盘 IO；确认丢弃为 0 或明确接受阈值。
4. **设置告警/容量红线**：例如队列 pending 持续超过容量的一定比例、`DwzClickQueueDropping`、MySQL 磁盘使用率、Redis 内存/eviction、备份时长、短信预算；结合业务设定。
5. **演练故障与恢复**：压测期间/之后验证 Redis 不可用、备份/恢复、重启后端、滚动升级的场景与恢复时间；记录 RTO/RPO 实测结果，更新本手册与监控阈值。
6. **大活动前复核**：确认当前 `latest` 之外的发布版本固定、备份已异地同步且演练通过、MySQL/Redis 磁盘余量、告警可达、SMS 预算与供应商余额充足。

### 6.5 恢复边界速查

- E2E k6 基线通过 ≠ 容量足够；要按 2× 峰值另做压测。
- 本机备份 ≠ 容灾；必须异地 + 演练（第 2 节）。
- 单机 Compose 无自动故障转移；升级/故障时按 [RELEASE-PROCESS.md](RELEASE-PROCESS.md) 与第 2 节回滚恢复。
- 恢复时间与数据量/IO/网络相关；RTO/RPO 目标见 2.8，需演练验证。

---

## 7. 常见故障、日志与回滚排障

### 7.1 通用排障顺序

1. `docker compose -f docker-compose.deploy.yml ps`（或 `kubectl get pods/jobs`）：谁退出/重启？
2. 看 `init`、`backend`、`backup`、`mysql`、`redis`、`frontend` 日志；升级问题先看 `init`（迁移/管理员/配置）。
3. `curl https://s.example.com/health`；`/metrics`（按 3.2）；`deploy/selfcheck.sh`。
4. 检查磁盘、内存、MySQL/Redis 状态与时间同步；确认最近是否升级/改配置/改 `.env`/改 DNS/TLS。
5. 需要回滚时按 [RELEASE-PROCESS.md](RELEASE-PROCESS.md) 第 7 节决策：优先 forward-fix；数据回滚走备份恢复（第 2.7 节），不要手工改 `schema_migrations` 或删卷。

### 7.2 症状 → 排查 → 处置

| 症状 | 可能原因 | 排查 / 处置 |
| --- | --- | --- |
| 升级后站点 502/无法访问、`init` 退出非 0 | 迁移失败、配置/密钥/环境变量缺失、镜像拉取失败、DB 不健康 | `docker compose logs init` 找具体失败迁移/错误；修复数据/配置后重试；必要时恢复升级前备份并固定旧镜像；见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md) |
| 迁移报 `Duplicate entry ... uniq_members_phone_unique` | 升级前存在重复非空手机号 | 按 4.3 查重、清理/合并后重跑迁移；不要跳过唯一约束；不确定则恢复备份 |
| `Backup` 服务日志 `mysqldump failed` / 备份陈旧告警 | MySQL 不可达/凭据变更、磁盘满、`/backups` 权限、备份超时 | 查 `docker compose logs mysql backup`、`df -h`、MySQL 健康；修复后重启 backup 或等下一轮；确认新备份与指标时间戳更新 |
| 备份文件无法解密/恢复失败 | 密钥不对/丢失、文件截断、`.sha256` 不匹配、备份不完整 | 核对 `BACKUP_ENCRYPTION_KEY`（区分新旧密钥）、`sha256sum -c`、gzip 校验；从异地/历史备份中找可用版本；按 2.6 演练定位 |
| 恢复演练报权限不足 | 演练账号无 CREATE/DROP 权限 | 用 root 或专用演练账号跑 `--check`；不要把业务账号当演练账号；修复后重跑 |
| `DwzClickQueueDropping` / 统计偏少 | MySQL 写慢、队列满、突发流量、磁盘 IO | 看后端/MySQL 日志、慢查询、磁盘/CPU；缓解写入压力并记录丢失时段；按 6.4 压测与扩容 |
| 跳转 502/503 或 `/health` 503 | MySQL/Redis 不可达、后端挂、Nginx 上游错误、连接池耗尽 | 查 backend 日志、`docker compose ps`、`/health` 与 MySQL/Redis 状态；恢复依赖；必要时重启 backend/容器 |
| Redis 告警 / 功能异常 | Redis 容器退出、密码错误、内存满（noeviction）、AOF 磁盘问题 | 查 Redis 日志/内存/磁盘；恢复 Redis；预期内限流会 fail-open、短信发送会 fail-closed；不要用清空 Redis 解决持久化问题（会丢缓存/限流状态） |
| 管理台登录后操作异常 / 会话失效 | `APP_SECRET_KEY` 变更、配置卷重建、会话吊销、时间不同步 | 确认 `.env`/`app_config` 未变；保持 `APP_SECRET_KEY` 稳定；必要时让用户重新登录；检查 Nginx/系统时间 |
| 包无法拉取 / `pull access denied` / manifest unknown | 镜像 tag 不存在（E2E 失败未发布）、固定了错误 tag、网络/DNS、GHCR 包权限 | 查 Actions `release-pipeline` 结果；改用已验证的 tag；按 [RELEASE-PROCESS.md](RELEASE-PROCESS.md) 6.2 补发镜像；生产固定版本，避免误用 `latest` |
| 短信发送失败告警 `DwzSMSSendFailed` | 配置错误、网关故障/余额、HTTPS/证书、3xx、网络 | 按 4.7 排查；先切 `both`/`email` 保证邮箱路径可用；观察 `sent/failed` 与网关余额 |
| 短信预算告警 `DwzSMSBudgetExhausted` / 用户 429 | 全站预算触顶（可能被刷量或活动量大） | 查异常来源与发送量；当天预算次日按本地自然日重置；必要时切回 `email` 模式/调低预算止血，再评估调整；不要设为 0（不限） |
| 邮件/Webhook 失败或积压告警 | SMTP/回调端不可用、凭据、重试耗尽、网络 | 后台「系统监控/邮件推送」「Webhook 推送 → 投递队列」查看错误与重试；修接收端/凭据后重试 |
| 磁盘满 / 容器无法启动 / MySQL 写入失败 | 点击日志增长、备份/镜像/容器日志、`pre-restore` 备份堆积 | 先 `df -h`、`docker system df`；安全清理旧镜像/悬空容器/过期备份（保留最新与异地副本）；不要删 `mysql_data`/`backup_data` 卷；必要时扩容 |
| 升级后旧版本无法降级、或降级后报错 | 迁移只向前；新 schema 与旧代码不兼容 | 不要直接降级数据库；优先 forward-fix 发 patch；必须回滚数据时按 2.7 恢复升级前备份并把应用固定到匹配 tag |

### 7.3 回滚排障（决策清单）

1. **能否 forward-fix？** 小范围代码/配置/迁移修复 → 按 [RELEASE-PROCESS.md](RELEASE-PROCESS.md) 发 patch，通常比数据库回滚更安全。
2. **是否涉及不可逆数据/迁移？** 新迁移已执行且旧代码不兼容 → 不要只改镜像 tag；按第 2.7 节恢复升级前备份，并固定到匹配的旧镜像 tag；评估备份点之后的写入损失。
3. **镜像回退仅在确认 schema 兼容时使用**：把 `DWZ_IMAGE_TAG` 固定到上一已验证版本并 `pull` + `up -d --force-recreate init backend frontend` 只是临时止血，且 old `init` 不会撤销新迁移；不作为常规回滚方案。生产始终固定版本 tag。
4. **停止继续写入**：数据损坏/被篡改时先停 `backend`/`frontend`（保留 MySQL 与日志现场），再决定恢复备份；记录故障时间线、当前镜像、备份文件、恢复结果与数据丢失窗口。
5. **恢复后验证**：`/health`、首页/短链跳转、管理台登录、会员登录/找回、后台系统监控、关键数据抽查；确认告警恢复；更新事故记录与后续补丁。

### 7.4 日志与审计

- 容器日志见第 1 节；`deploy/backup.sh` / `deploy/restore.sh` 失败会写 syslog（`logger -t dwz-backup` / `dwz-restore`）。
- 管理台审计日志记录管理操作；举报审核队列记录处置；邮件/Webhook 队列有独立界面。
- 发布/CI 失败看 GitHub Actions 的 `release-pipeline` / 子工作流日志；发布流程见 [RELEASE-PROCESS.md](RELEASE-PROCESS.md)。

---

## 8. 公开只读 Demo（生产）

### 8.1 入口、账号与只读边界

- 入口：`https://1.xk7.cn/admin/login`；账号：`demo`；默认密码：`DwzDemo#2026`（官网与 README 同步公布）。只读演示密码可公开，但不要复用到任何其他账号。
- 数据：使用独立「只读演示工作区」（**不是**默认工作区），仅包含 `demo/seed` 生成的 4 条示例短链与近 7 天合成点击；示例目标为 `example.com`。不读取默认工作区的真实短链、点击明细、系统配置、管理员、会员、违规记录或审计。
- 权限与成员：`demo_readonly` 角色只授予 `short_urls.read`、`short_urls.export`、`stats.read`、`stats.export`、`domains.read`、`api_keys.read`、`webhooks.read`。菜单只显示工作台、链接运营、工作区与开发者中的只读页面；不显示系统配置、系统监控、会员、管理员与角色、违规审核、审计日志。演示工作区成员只有两个合成账号：`demo_owner`（工作区所有者，随机密码不公开）与 `demo`（普通成员）；真实管理员不在演示工作区成员列表中，`demo` / `demo_owner` 也不属于默认工作区。
- 写保护：除权限点外，后端 `DemoReadOnly` 中间件对持有 `demo_readonly` 的账号拒绝除 `POST /admin/api/auth/logout` 外的所有非 GET/HEAD/OPTIONS 请求（403），覆盖新建工作区、TOTP 绑定、会话撤销等没有独立权限点的自服务路由；前端显示「只读演示环境」横幅并隐藏工作区写入口、首次引导与登录设备/两步验证菜单。
- 边界：只读演示账号是共享账号，可能被多名访客同时登录；它只能读取示例工作区，任何写操作均被拒绝。演示短链若被公网访问，点击只会进入演示工作区的示例统计，重置时清除。

### 8.2 初始化与重置

使用仓库内的幂等脚本（管理员凭据只从环境变量读取，不写入命令历史 / 仓库）：

```bash
cd /data/dwz/dwz-shorturl   # 或任意仓库检出目录
DWZ_ADMIN_USERNAME=admin DWZ_ADMIN_PASSWORD='<生产管理员密码>' \
  python3 deploy/demo/readonly_demo.py --base-url https://1.xk7.cn
```

脚本依次：创建/校正 `demo_readonly` 角色与精确权限集 → 创建/校正「只读演示工作区」→ 创建/校正合成所有者 `demo_owner`（随机密码、只读角色）与公开 `demo` 账号（重置密码、关闭 TOTP）→ 将 `demo` 以 `member` 加入演示工作区、把真实管理员与其他成员移出演示工作区，并把两个演示账号移出其他工作区 → 在演示工作区执行 `DELETE /admin/api/demo/cleanup` 与 `POST /admin/api/demo/seed` → 撤销 `demo` 现有登录会话。可加 `--skip-reset` 只校正角色/账号/成员关系，不重建示例数据；可用 `--demo-password` 或 `DWZ_DEMO_PASSWORD` 修改演示密码（同步更新官网、README / README.en 与本节）。

注意：脚本通过正式管理 API 执行，要求管理员具备角色、用户与工作区管理权限，且 `security.admin_step_up=false`（默认）；若启用二次验证策略，请先在后台界面完成同样的创建/重置操作。脚本拒绝把默认工作区（id=1）当作演示工作区。

**周期性重置**：只读账号不会产生写入，但演示短链被访问时会累积点击。建议在活动推广或演示前执行一次脚本重置示例数据；脚本同时让现有演示会话失效。

### 8.3 验证清单

- [ ] 用 `demo` 登录后，顶部出现「只读演示环境」横幅；菜单仅含仪表盘、短链管理、数据分析、个人主页、域名管理、工作区、API 密钥与 Webhook。
- [ ] 仪表盘、短链列表、数据分析展示的均为「只读演示工作区」示例数据（4 条短链、合成点击），不含默认工作区的真实短链；待办/通知不出现其他工作区计数。
- [ ] 访问 `/admin/configs`、`/admin/monitor`、`/admin/members`、`/admin/users`、`/admin/roles`、`/admin/violations`、`/admin/audit-logs` 或直接调用对应 API 被拒绝（403/无权限）。
- [ ] 尝试新建短链、新建工作区、修改配置、创建 API 密钥或 Webhook 等写操作返回 403；`POST /admin/api/auth/logout` 可正常退出。
- [ ] 若需验证公网 `/metrics`：`curl -sS -o /dev/null -w '%{http_code}\n' https://1.xk7.cn/metrics` 应为 `404`；宿主机 `curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8088/metrics` 应为 `200`。

---

## 9. 相关文件

- [RELEASE-PROCESS.md](RELEASE-PROCESS.md) — 发布门禁、版本/tag 规范、失败重跑、手工补发与回滚决策
- [.github/workflows/release-pipeline.yml](.github/workflows/release-pipeline.yml) — tag 发布串行门禁
- [deploy/backup.sh](deploy/backup.sh)、[deploy/restore.sh](deploy/restore.sh) — 源码/裸机备份恢复脚本
- [docker-compose.deploy.yml](docker-compose.deploy.yml) — 预构建镜像 Compose（含自动备份服务）
- [deploy/prometheus/prometheus.yml](deploy/prometheus/prometheus.yml)、[deploy/prometheus/alert-rules.yml](deploy/prometheus/alert-rules.yml)、[deploy/grafana/README.md](deploy/grafana/README.md) — 监控配置与面板说明
- [deploy/monitoring/README.md](deploy/monitoring/README.md) — 单机 Prometheus + Alertmanager + Grafana 参考部署与多渠道告警网关（`alert_gateway.py`、`alert_channels.example.json`）
- [deploy/backup_offsite.sh](deploy/backup_offsite.sh)、[deploy/offsite.env.example](deploy/offsite.env.example)、[deploy/systemd/](deploy/systemd/) — Compose 备份卷加密备份的异地 rclone 同步脚本、配置模板与每日 systemd timer
- [deploy/helm/dwz-shorturl/README.md](deploy/helm/dwz-shorturl/README.md) — Helm 部署与备份注意事项
- [deploy/demo/readonly_demo.py](deploy/demo/readonly_demo.py) — 公开只读 Demo 的幂等创建 / 重置脚本
- [.env.example](.env.example) — 必填项、备份密钥与加密说明
- [CHANGELOG.md](CHANGELOG.md)、[CONTRIBUTING.md](CONTRIBUTING.md)
