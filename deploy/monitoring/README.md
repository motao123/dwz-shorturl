# 单机 Compose 监控栈与告警通知网关（参考部署）

这是给「Docker Compose 单机部署」准备的监控样例，与 `deploy/prometheus/`、
`deploy/grafana/` 中的抓取配置和看板配套。主应用的 `docker-compose.deploy.yml`
**不会自动启动这些服务**；需要监控时按本目录单独启动一个 Compose 项目。

> 交付边界：这里能完成指标抓取、看板、规则评估、告警路由与多渠道转发。
> **要真正通知到人，仍需在 `alert_channels.json` 中填入一个真实渠道凭据**
> （企业微信群机器人、钉钉群机器人、飞书群机器人、Telegram Bot、WxPusher 或自定义
> Webhook；邮件通道因本生产主机出站 SMTP 被封暂不纳入）。未配置渠道文件时，
> 网关只把告警写入本机 `alerts.log`，**不会外发**。

## 组成

| 文件 | 说明 |
| --- | --- |
| `docker-compose.yml` | Prometheus v2.55.1、Alertmanager v0.27.0、Grafana OSS 11.3.1；`network_mode: host`，UI 只绑定 `127.0.0.1`，并设置内存上限 |
| `prometheus.yml` | 抓取 `127.0.0.1:8088/metrics`（web 容器的宿主机回环端口），告警发给 `127.0.0.1:9093` |
| `alertmanager.yml` | critical / warning 路由到本地 `dwz-gateway`（`127.0.0.1:9095/alerts`，`send_resolved: true`） |
| `alert_gateway.py` + `dwz-alert-gateway.service` | 监听 `127.0.0.1:9095` 的告警网关：始终落盘审计日志 `alerts.log`，并按 `alert_channels.json` 转发到多个渠道；任一渠道失败返回 502，让 Alertmanager 重试 |
| `alert_channels.example.json` | 通知渠道配置模板（6 种渠道的字段示例，全部为占位值）；真实配置放 `/data/dwz/monitoring/alert_channels.json`（root 600） |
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

访问（不要公网开放 9090 / 9093 / 3000 / 9095）：

```bash
ssh -L 3000:127.0.0.1:3000 -L 9090:127.0.0.1:9090 -L 9093:127.0.0.1:9093 root@<host>
```

- Prometheus：`http://127.0.0.1:9090`；Targets 中 `dwz-backend` 应为 UP，Rules 应有 13 条。
- Grafana：`http://127.0.0.1:3000`，账号 `admin`，密码在 `.env`；看板 `DWZ ShortURL · Overview`。
- Alertmanager：`http://127.0.0.1:9093`。
- 网关健康：`curl -sS http://127.0.0.1:9095/health`，返回已加载的渠道数量与名称（不暴露 URL/Token）；审计日志 `/data/dwz/monitoring/alerts.log`。

## 配置通知渠道（`alert_channels.json`）

将 `alert_channels.example.json` 复制为 `/data/dwz/monitoring/alert_channels.json`（**root 600**），只保留实际要用的渠道并填入凭据。网关每次收到告警都会重新读取该文件，修改后无需重启服务即可生效（重启也可以）；`/health` 可确认渠道是否加载以及配置是否合法。

| `type` | 必填字段 | 说明 |
| --- | --- | --- |
| `wecom` | `url` | 企业微信群机器人 Webhook；以 Markdown 发送 |
| `dingtalk` | `url`，可选 `at_mobiles` / `at_all` | 钉钉群机器人 Webhook；Markdown；关键词安全策略请设置为 `DWZ`（所有标题都含 DWZ）或使用 IP 白名单 |
| `feishu` | `url`，可选 `at_all` | 飞书 / Lark 群机器人 Webhook；interactive card，告警红色、恢复绿色 |
| `telegram` | `bot_token`、`chat_id`，可选 `topic_id`、`api_base` | Telegram Bot；HTML 格式；`api_base` 仅用于测试/反向代理 |
| `wxpusher` | `app_token`、`uids` 或 `topic_ids`，可选 `api_base` | WxPusher 微信公众号推送；Markdown `contentType=3`，summary 截取 20 字 |
| `webhook` | `url`，可选 `method`（POST/PUT/GET）、`headers`、`content_type`、`body_template` | 自定义 Webhook；未给模板时发送 JSON：`title`、`content`、`text`、`status`、`alerts`；模板占位符 `{title}`/`{content}`/`{status}` 会做 JSON 字符串转义，可安全放入引号中 |

渠道可通过 `name` 命名（日志只显示名称、类型与成败，不打印 URL/Token）。发送失败会记录在 systemd 日志中并返回 502 给 Alertmanager，由 Alertmanager 重试；本地 `alerts.log` 仍会保留审计记录。

### 验证

1. `curl -sS http://127.0.0.1:9095/health` 应显示已加载渠道名。
2. 按 `OPERATIONS-RUNBOOK.md` 3.4 向 Alertmanager 投递一条测试告警（`DwzTestAlert`），确认真实群/账号收到告警；再投递恢复（或过期）告警确认恢复通知。
3. 也可以直接向网关投递测试负载（不经过 Alertmanager）：

   ```bash
   curl -sS -X POST http://127.0.0.1:9095/alerts -H 'Content-Type: application/json' -d \
     '[{"status":"firing","labels":{"alertname":"DwzGatewayTest","severity":"warning"},"annotations":{"summary":"告警网关测试"},"startsAt":"2026-12-30T03:00:00Z","endsAt":"2026-12-30T03:02:00Z"}]'
   ```

4. 不在 `alert_channels.example.json` 中填写真实凭据；不要把真实的 `alert_channels.json` 提交到仓库。

## 验证记录与外部条件（生产 1.xk7.cn，2026-12-30）

- 生产已按上述结构部署（配置在 `/data/dwz/monitoring`，独立 Compose 项目）；
  Prometheus target up、13 条规则加载、Grafana 数据源与看板自动配置成功。
- 恢复演练已通过（最新加密备份恢复到临时库，36 张表一致，未触碰线上库）；当前无活动告警。
- 多渠道网关已通过本地模拟渠道验证 6 种格式（企业微信、钉钉、飞书、Telegram、WxPusher、自定义 Webhook）及失败重试语义（失败返回 502、本地审计仍落盘）；生产已通过 Alertmanager → 网关 → 两个本地模拟渠道（WeCom + 自定义 Webhook）验证 firing/resolved 全链路投递（活动告警最终清空）。**真实外部渠道仍未配置**，需提供群机器人/Telegram/WxPusher 等凭据后按上节实测。
- 尚未接入真实外部告警接收人：需要提供任一渠道的 Webhook/Token/UID 并按上节配置；配置完成前告警只会在本机落盘，不能算完整值班通知。
- 异地备份同步脚本已部署并通过本地暂存演练，但目标仍待提供（`offsite.env` 未创建、timer 未启用），见 2.4.1。
