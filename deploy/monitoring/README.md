# 单机 Compose 监控栈与告警通知网关（参考部署）

这是给「Docker Compose 单机部署」准备的监控样例，与 `deploy/prometheus/`、
`deploy/grafana/` 中的抓取配置和看板配套。主应用的 `docker-compose.deploy.yml`
**不会自动启动这些服务**；需要监控时按本目录单独启动一个 Compose 项目。

> 交付边界：这里能完成指标抓取、看板、规则评估、告警路由与多渠道转发。
> **要真正通知到人，需在短链后台「通知设置」配置并启用至少一个真实渠道，然后把
> 网关配置地址与令牌写入 `/data/dwz/monitoring/alert_gateway.env`（root 600）**。
> 网关优先从后台拉取已启用渠道并缓存；不设置远程配置时，仍可用 root 600 的
> `alert_channels.json` 作为兜底/旧模式（企业微信群机器人、钉钉群机器人、飞书群机器人、
> Telegram Bot、WxPusher 或自定义 Webhook；邮件通道因本生产主机出站 SMTP 被封暂不纳入）。
> 未配置任何渠道时，网关只把告警写入本机 `alerts.log`，**不会外发**。
> 真实外部渠道凭据仍待用户提供并在后台实测送达；仓库只含占位示例。

## 组成

| 文件 | 说明 |
| --- | --- |
| `docker-compose.yml` | Prometheus v2.55.1、Alertmanager v0.27.0、Grafana OSS 11.3.1；`network_mode: host`，UI 只绑定 `127.0.0.1`，并设置内存上限 |
| `prometheus.yml` | 抓取 `127.0.0.1:8088/metrics`（web 容器的宿主机回环端口），告警发给 `127.0.0.1:9093` |
| `alertmanager.yml` | critical / warning 路由到本地 `dwz-gateway`（`127.0.0.1:9095/alerts`，`send_resolved: true`） |
| `alert_gateway.py` + `dwz-alert-gateway.service` | 监听 `127.0.0.1:9095` 的告警网关：始终落盘审计日志 `alerts.log`；优先携带 Bearer token 从后台 `gateway-config` 拉取已启用渠道（TTL 15s，内存 + `/data/dwz/monitoring/alert_channels.cache.json` 缓存），远程失败时按缓存 → 本地文件降级，再转发到多个渠道；任一渠道失败返回 502，让 Alertmanager 重试。systemd 通过 `EnvironmentFile=-/data/dwz/monitoring/alert_gateway.env` 注入配置（文件不存在也可启动） |
| `alert_gateway.env.example` | 告警网关环境变量模板：`ALERT_CONFIG_URL`、`ALERT_CONFIG_TOKEN` 占位符、缓存路径、TTL、超时；实际 `/data/dwz/monitoring/alert_gateway.env` 为 root 600 且不入库 |
| `alert_channels.example.json` | 本地兜底 / 旧模式通知渠道配置模板（6 种渠道的字段示例，全部为占位值）；真实配置放 `/data/dwz/monitoring/alert_channels.json`（root 600）。远程接口 `config` 对象使用对应业务字段（`api_base` 仅本地/测试支持） |
| `grafana/provisioning/` | 自动配置 Prometheus 数据源与看板 provider；看板 JSON 复用 `../grafana/dwz-shorturl-dashboard.json` |
| `.env.example` | Grafana admin 初始密码（复制为 `.env` 后改成长随机值，权限 600） |
| `../backup_offsite.sh`、`../offsite.env.example`、`../systemd/dwz-offsite-sync.*` | 加密备份异地同步自动化（见 `OPERATIONS-RUNBOOK.md` 2.4.1） |

通知渠道的负载格式参考了 MIT 许可的 [netcccyun/dnsmgr](https://github.com/netcccyun/dnsmgr)
（企业微信 / 钉钉 / 飞书群机器人、Telegram、WxPusher 的通知实现）；
`alert_gateway.py` 是针对本监控栈的独立 Python 实现，不依赖 PHP 或 dnsmgr 运行。

默认抓取的是本机主应用 web 容器映射到 `127.0.0.1:8088` 的 `/metrics`。不同部署端口
改 `prometheus.yml` 的 target；不要把 `/metrics` 重新暴露到公网。

## 启动（宿主机示例）

```bash
cd deploy/monitoring
cp .env.example .env && chmod 600 .env && editor .env   # 设置 GRAFANA_ADMIN_PASSWORD
docker compose up -d
systemctl enable --now dwz-alert-gateway.service        # 先按实际路径安装 unit（见下）
```

生产参考安装位置是 `/data/dwz/monitoring`（unit 中路径按该目录写）。从仓库复制：

```bash
install -d /data/dwz/monitoring/grafana/provisioning/{datasources,dashboards} /data/dwz/monitoring/grafana/dashboards
install -m 644 deploy/monitoring/{docker-compose.yml,prometheus.yml,alertmanager.yml,alert_gateway.py} /data/dwz/monitoring/
install -m 644 deploy/monitoring/alert_channels.example.json /data/dwz/monitoring/
install -m 600 deploy/monitoring/alert_gateway.env.example /data/dwz/monitoring/alert_gateway.env   # 首次安装；已有配置时勿覆盖，改为编辑现文件
install -m 644 deploy/monitoring/grafana/provisioning/datasources/dwz.yml /data/dwz/monitoring/grafana/provisioning/datasources/
install -m 644 deploy/monitoring/grafana/provisioning/dashboards/dwz.yml /data/dwz/monitoring/grafana/provisioning/dashboards/
install -m 644 deploy/grafana/dwz-shorturl-dashboard.json /data/dwz/monitoring/grafana/dashboards/
install -m 600 /dev/null /data/dwz/monitoring/.env && printf 'GRAFANA_ADMIN_PASSWORD=%s\n' "$(openssl rand -base64 32 | tr -d '/+=' | head -c 32)" > /data/dwz/monitoring/.env
install -m 644 deploy/monitoring/dwz-alert-gateway.service /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now dwz-alert-gateway.service
cd /data/dwz/monitoring && docker compose up -d
```

> 上面的 `install -d .../grafana/dashboards` + 复制看板用于生产实际采用的目录布局；
> 仓库里的 `docker-compose.yml` 通过 `../grafana/dwz-shorturl-dashboard.json` 直接挂载看板，
> 在仓库 `deploy/monitoring` 目录直接启动时不需要额外复制看板。
>
> 升级已有部署时：先备份 `/data/dwz/monitoring/alert_channels.json`（如有）与
> `alert_gateway.env`，只覆盖 `alert_gateway.py` 与 systemd 单元，保留/补全 env 文件，
> 再 `systemctl daemon-reload && systemctl restart dwz-alert-gateway.service`；
> 不要用示例覆盖已有 token，也不要把真实 env/缓存/渠道文件提交到仓库。

访问（不要公网开放 9090 / 9093 / 3000 / 9095）：

```bash
ssh -L 3000:127.0.0.1:3000 -L 9090:127.0.0.1:9090 -L 9093:127.0.0.1:9093 root@<host>
```

- Prometheus：`http://127.0.0.1:9090`；Targets 中 `dwz-backend` 应为 UP，Rules 应有 13 条。
- Grafana：`http://127.0.0.1:3000`，账号 `admin`，密码在 `.env`；看板 `DWZ ShortURL · Overview`。
- Alertmanager：`http://127.0.0.1:9093`。
- 网关健康：`curl -sS http://127.0.0.1:9095/health`，返回 `status`、`channels`、`channel_names`、`source`（`remote`/`cache`/`file`/`none`）与 `cache_age_seconds`（不暴露 URL/Token）；审计日志 `/data/dwz/monitoring/alerts.log`。

## 配置通知渠道（首选：后台「通知设置」+ 告警网关 env）

v1.38 起，通知渠道统一在短链后台「通知设置」中可视化维护，网关优先拉取其中**已启用**的渠道（企业微信 / 钉钉 / 飞书 / Telegram / WxPusher / 自定义 Webhook），无需再手工维护 `alert_channels.json`。远程接口只返回 enabled 渠道；后台没有任何启用渠道时返回 `channels: []`，这是权威结果（停用全部渠道，不会回退旧本地文件）。

### 1. 后台配置渠道并获取接入信息

1. 管理员登录短链后台 →「通知设置」，新增/启用要接收告警的渠道并填写凭据（可先用后台的测试发送验证渠道）。
2. 在「通知设置 → 告警网关接入」复制网关配置地址与网关令牌；令牌也可由运维计算：`HMAC-SHA256(key=jwt.member_secret, message="dwz-shorturl/alertmanager-gateway/v1")` 的十六进制值，命令示例见 `alert_gateway.env.example`。
3. 令牌与 `jwt.member_secret` 绑定：轮换 `jwt.member_secret` 会使旧令牌立即失效（401），需把新令牌写入 env 并重启网关。

### 2. 写入 `alert_gateway.env` 并重启

`/data/dwz/monitoring/alert_gateway.env` 必须是 **root 600** 且**不入库**。systemd 单元使用 `EnvironmentFile=-/data/dwz/monitoring/alert_gateway.env`，文件不存在时仍可启动（进入本地文件模式）。

```ini
ALERT_CONFIG_URL=http://127.0.0.1:8088/admin/api/notification-channels/gateway-config
ALERT_CONFIG_TOKEN=REPLACE_WITH_GATEWAY_TOKEN
ALERT_CONFIG_CACHE=/data/dwz/monitoring/alert_channels.cache.json
ALERT_CONFIG_TTL=15
ALERT_CONFIG_TIMEOUT=3
```

```bash
install -m 600 deploy/monitoring/alert_gateway.env.example /data/dwz/monitoring/alert_gateway.env  # 已有则直接编辑
editor /data/dwz/monitoring/alert_gateway.env       # 替换 token（以及必要的 URL）
systemctl restart dwz-alert-gateway.service
curl -sS http://127.0.0.1:9095/health
```

预期 `/health` 返回 `status=ok`、`source=remote`，`channels`/`channel_names` 与后台已启用渠道一致，`cache_age_seconds` 为距上次成功拉取的秒数（通常 0.x）。若显示 `source=cache`/`file`，说明后台接口不可用或令牌无效，请查看 `journalctl -u dwz-alert-gateway.service -n 50`（日志只含安全摘要，不打印 token 或 URL query）。

运行语义：

- **TTL 与生效时间**：远程成功结果在内存中缓存 `ALERT_CONFIG_TTL`（默认 15 秒），TTL 内不重复请求后台；修改后台渠道后最多约 TTL 秒后由下一次 `/alerts` 或 `/health` 请求拉取生效，无需重启网关。修改 env 文件中的 URL/token/TTL/timeout 后需 `systemctl restart dwz-alert-gateway.service`。
- **后台故障仍可通知**：每次远程成功都会原子写入 `ALERT_CONFIG_CACHE`（默认 `/data/dwz/monitoring/alert_channels.cache.json`，临时文件 + 0600 + `os.replace`，root 600，不入库）。远程拉取失败（网络/超时/401/5xx/非 JSON/格式错误等）不会让告警请求 500，而是继续用缓存发送（即使缓存已过期）；因此后端宕机触发的 `DwzBackendDown` 告警仍能通过缓存送达。TTL 到期后的刷新失败会保留旧缓存，不会拒绝发送。
- **降级顺序**：内存缓存 → 缓存文件 → `ALERT_CHANNELS_FILE`（默认 `/data/dwz/monitoring/alert_channels.json`）→ 无渠道（仅写审计日志，HTTP 200）。缓存不存在/损坏时才回退本地文件；远程失败日志最多每 60 秒一行，只记录安全摘要。
- **权威空配置**：远程成功返回 `channels: []` 时不发送任何渠道、写入空缓存，`/health` 显示 `source=remote`、`channels=0`；之后即使后台不可用也会使用空缓存，不会回退旧本地文件。
- **缓存维护**：不要手工编辑缓存（含渠道凭据）；怀疑缓存损坏时可删除，后台恢复时下一次请求会重建，后台仍故障则回退本地文件/仅审计。
- **旧模式 / 兜底**：未设置 `ALERT_CONFIG_URL` 时保持原行为——每次请求热读取 `/data/dwz/monitoring/alert_channels.json`，修改后无需重启；该文件在远程模式下仅作最后兜底。

### 3. 六类渠道字段（本地兜底 / 旧模式与后台 `config` 通用）

`alert_channels.example.json` 是本地兜底/旧模式的模板；远程接口 `config` 对象提供与本地模板对应的业务字段（`api_base` 仅本地文件/测试支持），远程顶层另含 `id`/`name`/`type`。所有渠道均按 `type` 归一化，仅支持以下六类：

| `type` | 必填字段 | 说明 |
| --- | --- | --- |
| `wecom` | `url` | 企业微信群机器人 Webhook；以 Markdown 发送 |
| `dingtalk` | `url`，可选 `at_mobiles` / `at_all` | 钉钉群机器人 Webhook；Markdown；关键词安全策略请设置为 `DWZ`（所有标题都含 DWZ）或使用 IP 白名单 |
| `feishu` | `url`，可选 `at_all` | 飞书 / Lark 群机器人 Webhook；interactive card，告警红色、恢复绿色 |
| `telegram` | `bot_token`、`chat_id`，可选 `topic_id`、`api_base` | Telegram Bot；HTML 格式；`api_base` 仅用于测试/反向代理 |
| `wxpusher` | `app_token`、`uids` 或 `topic_ids`，可选 `api_base` | WxPusher 微信公众号推送；Markdown `contentType=3`，summary 截取 20 字 |
| `webhook` | `url`，可选 `method`（POST/PUT/GET）、`headers`、`content_type`、`body_template` | 自定义 Webhook；未给模板时发送 JSON：`title`、`content`、`text`、`status`、`alerts`；模板占位符 `{title}`/`{content}`/`{status}` 会做 JSON 字符串转义，可安全放入引号中 |

渠道可通过 `name` 命名（日志只显示名称、类型与成败，不打印 URL/Token）。发送失败会记录在 systemd 日志中并返回 502 给 Alertmanager，由 Alertmanager 重试；本地 `alerts.log` 仍会保留审计记录。

### 4. 健康检查与失败语义

`GET /health` 返回（不泄露 URL/token）：

| 字段 | 说明 |
| --- | --- |
| `status` | `ok`；本地兜底文件/旧模式文件非法时为 `config_error` |
| `channels` | 当前生效渠道数 |
| `channel_names` | 当前生效渠道名称列表 |
| `source` | `remote`（远程成功，含权威空数组）、`cache`（远程失败，使用内存/文件缓存）、`file`（本地文件）、`none`（无任何可用来源） |
| `cache_age_seconds` | 距上次成功远程拉取的秒数；`source=remote/cache` 时为数值，否则为 `null` |
| `error` | 仅 `config_error` 时出现的本地配置错误摘要 |

- 任一渠道发送失败 → 502（Alertmanager 重试）；无渠道 → 200 且仅写审计；远程配置失败不返回 500。
- `/health` 与 `/alerts` 共用同一份 TTL 缓存与配置锁；远程请求超时 `ALERT_CONFIG_TIMEOUT`（默认 3 秒）；并发请求只触发一次刷新，缓存读写加锁。

### 验证

1. `curl -sS http://127.0.0.1:9095/health`：确认 `source=remote`、`channels`/`channel_names` 与后台已启用渠道一致；在后台停用/启用渠道后等待超过 TTL，再查看是否更新。
2. 按 `OPERATIONS-RUNBOOK.md` 3.4 向 Alertmanager 投递测试告警（`DwzTestAlert`），确认后台配置的真实群/账号收到告警；再投递恢复（或过期）告警确认恢复通知。
3. 也可直接向网关投递测试负载（不经过 Alertmanager；负载须为 JSON 对象，含 `alerts` 数组）：

   ```bash
   curl -sS -X POST http://127.0.0.1:9095/alerts -H 'Content-Type: application/json' -d \
     '{"status":"firing","receiver":"dwz-gateway","alerts":[{"status":"firing","labels":{"alertname":"DwzGatewayTest","severity":"warning"},"annotations":{"summary":"告警网关测试"},"startsAt":"2026-12-30T03:00:00Z","endsAt":"2026-12-30T03:02:00Z"}]}'
   ```

4. 故障演练（可选）：停止后端后等待超过 TTL 再投递告警，确认 `/health` 为 `source=cache` 且仍送达（后端恢复后下一次刷新回到 `source=remote`）。
5. 不在仓库保存真实 `alert_gateway.env`、`alert_channels.json`、`alert_channels.cache.json` 或任何真实凭据。

## 验证记录与外部条件（生产 1.xk7.cn，2026-12-30）

- 生产已按上述结构部署（配置在 `/data/dwz/monitoring`，独立 Compose 项目）；
  Prometheus target up、13 条规则加载、Grafana 数据源与看板自动配置成功。
- 恢复演练已通过（最新加密备份恢复到临时库，36 张表一致，未触碰线上库）；当前无活动告警。
- 多渠道网关已通过本地模拟渠道验证 6 种格式（企业微信、钉钉、飞书、Telegram、WxPusher、自定义 Webhook）及失败重试语义（失败返回 502、本地审计仍落盘）；生产已通过 Alertmanager → 网关 → 两个本地模拟渠道（WeCom + 自定义 Webhook）验证 firing/resolved 全链路投递（活动告警最终清空）。**真实外部渠道仍未配置**，需提供群机器人/Telegram/WxPusher 等凭据后按上节实测。
- 远程配置拉取与缓存降级先通过本地模拟验证（2026-12-30）：mock 后台校验 Bearer 并返回 2 个模拟渠道（WeCom + Webhook），firing 经远程渠道送达并生成缓存文件；关闭后台并超过 TTL 后 resolved 仍经缓存送达，`/health` 显示 `source=cache` 且 `cache_age_seconds` 超过 TTL；新进程在后端不可用时同样可用缓存发送；无缓存回退本地 `alert_channels.json`，无缓存无本地返回 200 仅落审计；远程空数组写空缓存且不回退本地文件；401/令牌轮换不泄露 token，失败日志 60s 节流；非 JSON/格式错误/500/302/超时均安全降级；8 并发告警只触发 1 次远程拉取；未设置 `ALERT_CONFIG_URL` 时保持本地热读取；`python -m py_compile` 与 Python 3.6 语法检查通过。Windows 本机无法直接观测 POSIX 0600，已通过缓存写入调用追踪验证 `chmod(0600)`/`fchmod(0600)`/`os.replace` 路径，Linux 部署后已用 `stat -c '%a'` 复核。
- 生产 v1.38.0 上线验证（2026-12-30）：`/data/dwz/monitoring/alert_gateway.py` 在 Python 3.6.8 预编译通过；`alert_gateway.env`、`alert_channels.cache.json` 实测均为 `600 root:root`；`/health` 为 `{"status":"ok","channels":0,"source":"remote","cache_age_seconds":0.0}`，`GET /admin/api/notification-channels/gateway-config` 使用派生令牌返回 `code=0, channels=0`。临时插入 1 条指向本机模拟 Webhook 的自定义渠道后，网关拉取到 `source=remote, channels=1`，向网关 POST firing 告警返回 200，模拟 Webhook 收到 `POST /hook`、自定义 Header `X-Verification: v138-prod` 与含 `DwzRemoteConfigVerify` 的 body；随后删除临时渠道并核验 `notification_channels=0`、缓存空、`/health` 回到 `source=remote, channels=0`。临时脚本与测试渠道均已清理。
- **真实渠道状态（2026-12-30 13:15–13:28）**：管理员已通过后台「通知设置」新增真实 WxPusher 渠道「测试」并测试发送成功（后台审计 `sent:true`），网关已在 TTL 内自动拉取（`source=remote, channels=1`）。随后经真实 Alertmanager 发送 `DwzV138RealChannelTest` firing/resolved，网关两次记录 `channel=测试 type=wxpusher ok=True detail=ok`、`POST /alerts` 200，活动告警清空——真实值班送达链路端到端通过。仓库只含占位模板，不含真实凭据。
- 尚未接入真实外部告警接收人：需要提供任一渠道的 Webhook/Token/UID 并按上节配置；配置完成前告警只会在本机落盘，不能算完整值班通知。
- 异地备份同步脚本已部署并通过本地暂存演练，但目标仍待提供（`offsite.env` 未创建、timer 未启用），见 2.4.1。
