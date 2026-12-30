# 单机 Compose 监控栈（Prometheus + Grafana + Alertmanager 参考部署）

这是给「Docker Compose 单机部署」准备的完整监控样例，与 `deploy/prometheus/`、
`deploy/grafana/` 中的抓取配置和看板配套。主应用的 `docker-compose.deploy.yml`
**不会自动启动这些服务**；需要监控时按本目录单独启动一个 Compose 项目。

> 当前交付边界：这里能完成指标抓取、看板、规则评估与告警路由验证。**真正对外通知
> 仍必须配置一个可达接收人**（企业微信 / 钉钉 / 飞书机器人、值班平台 Webhook，或
> 可用的邮件出口）。`alertmanager.yml` 中的 `local-sink` 只把告警追加到本机文件，
> 不是值班通知渠道；未接入真实接收人前，不要认为告警已送达。

## 组成

| 文件 | 说明 |
| --- | --- |
| `docker-compose.yml` | Prometheus v2.55.1、Alertmanager v0.27.0、Grafana OSS 11.3.1；`network_mode: host`，UI 只绑定 `127.0.0.1`，并设置内存上限 |
| `prometheus.yml` | 抓取 `127.0.0.1:8088/metrics`（web 容器的宿主机回环端口），告警发给 `127.0.0.1:9093` |
| `alertmanager.yml` | 路由 critical / warning；默认只有 `local-sink` 测试接收端，接入真实渠道后替换/增加 receiver |
| `alert_sink.py` + `dwz-alert-sink.service` | 仅用于验证告警路由的本机 Webhook 接收端（当前 Python 3.6 兼容实现），日志 `/data/dwz/monitoring/alerts.log` |
| `grafana/provisioning/` | 自动配置 Prometheus 数据源与看板 provider；看板 JSON 复用 `../grafana/dwz-shorturl-dashboard.json` |
| `.env.example` | Grafana admin 初始密码（复制为 `.env` 后改成长随机值，权限 600） |
| `../backup_offsite.sh`、`../offsite.env.example`、`../systemd/dwz-offsite-sync.*` | 加密备份异地同步自动化（同样见 `OPERATIONS-RUNBOOK.md`） |

默认抓取的是本机主应用 web 容器映射到 `127.0.0.1:8088` 的 `/metrics`。不同部署端口
改 `prometheus.yml` 的 target；不要把 `/metrics` 重新暴露到公网。

## 启动（宿主机示例）

```bash
cd deploy/monitoring
cp .env.example .env && chmod 600 .env && editor .env   # 设置 GRAFANA_ADMIN_PASSWORD
docker compose up -d
systemctl enable --now dwz-alert-sink.service           # 先按实际路径安装 unit（见下）
```

生产参考安装位置是 `/data/dwz/monitoring`（unit 中路径按该目录写）。从仓库复制：

```bash
install -d /data/dwz/monitoring/grafana/provisioning/{datasources,dashboards}
install -m 644 deploy/monitoring/{docker-compose.yml,prometheus.yml,alertmanager.yml,alert_sink.py} /data/dwz/monitoring/
install -m 644 deploy/monitoring/grafana/provisioning/datasources/dwz.yml /data/dwz/monitoring/grafana/provisioning/datasources/
install -m 644 deploy/monitoring/grafana/provisioning/dashboards/dwz.yml /data/dwz/monitoring/grafana/provisioning/dashboards/
install -d /data/dwz/monitoring/grafana/dashboards
install -m 644 deploy/grafana/dwz-shorturl-dashboard.json /data/dwz/monitoring/grafana/dashboards/
install -m 600 /dev/null /data/dwz/monitoring/.env && printf 'GRAFANA_ADMIN_PASSWORD=%s\n' "$(openssl rand -base64 32 | tr -d '/+=' | head -c 32)" > /data/dwz/monitoring/.env
install -m 644 deploy/monitoring/dwz-alert-sink.service /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now dwz-alert-sink.service
cd /data/dwz/monitoring && docker compose up -d
```

> 注意：上面的 `install -d .../grafana/dashboards` + 复制看板用于生产实际采用的目录布局；
> 仓库里的 `docker-compose.yml` 通过 `../grafana/dwz-shorturl-dashboard.json` 直接挂载看板，
> 在仓库 `deploy/monitoring` 目录直接启动时不需要额外复制看板。

访问（不要公网开放 9090 / 9093 / 3000）：

```bash
ssh -L 3000:127.0.0.1:3000 -L 9090:127.0.0.1:9090 -L 9093:127.0.0.1:9093 root@<host>
```

- Prometheus：`http://127.0.0.1:9090`；Targets 中 `dwz-backend` 应为 UP，Rules 应有 13 条。
- Grafana：`http://127.0.0.1:3000`，账号 `admin`，密码在 `.env`；看板 `DWZ ShortURL · Overview`。
- Alertmanager：`http://127.0.0.1:9093`。
- 本地 sink：`curl -sS http://127.0.0.1:9095/health`；日志 `/data/dwz/monitoring/alerts.log`。

## 配置并验证真实告警接收人

1. 在 `alertmanager.yml` 的 `receivers` 中添加真实接收人，例如：

   ```yaml
   receivers:
     - name: local-sink
       webhook_configs:
         - url: 'http://127.0.0.1:9095/alerts'
           send_resolved: true
     - name: oncall
       webhook_configs:
         - url: 'https://your-chat-webhook.example/...'
           send_resolved: true
   ```

   把 `route.receiver`（以及 critical 路由的 receiver）改为 `oncall`；不要把真实
   Webhook URL 提交到仓库，放在服务器上的 `alertmanager.yml`（root 600）。
2. 校验并热加载：

   ```bash
   docker run --rm --entrypoint /bin/amtool \
     -v /data/dwz/monitoring/alertmanager.yml:/etc/alertmanager/alertmanager.yml:ro \
     prom/alertmanager:v0.27.0 check-config /etc/alertmanager/alertmanager.yml
   curl -fsS -X POST http://127.0.0.1:9093/-/reload
   ```

3. 向 Alertmanager 投递一条测试告警（与运维手册 3.4 相同），确认真实渠道收到；
   再投递一条已过期/恢复的告警确认 resolved 路径。只有实际收到才能把告警视为可用。

Prometheus/Alertmanager 配置校验命令见 `deploy/prometheus/` 与 `OPERATIONS-RUNBOOK.md`。

## 验证记录与外部条件（生产 1.xk7.cn，2026-12-30）

- 生产已按上述结构部署（配置在 `/data/dwz/monitoring`，独立 Compose 项目）；
  Prometheus target up、13 条规则加载、Grafana 数据源与看板自动配置成功。
- 本地 `local-sink` 接收端验证了 `DwzTestAlert` 的 firing 与 resolved 投递；活动告警清空。
- **尚未接入真实外部接收人**，因此告警尚未具备值班送达能力；需提供 Webhook/值班渠道后
  按上面步骤补齐并重测。
- 还完成了恢复演练（从最新加密备份恢复临时库、36 表一致、未触碰线上库），见
  `OPERATIONS-RUNBOOK.md` 2.6；异地备份同步脚本也已部署但目标仍待提供（见 2.4 与
  `deploy/offsite.env.example`）。
