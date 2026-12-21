# Webhook 官方食谱与转发器（v1.23）

DWZ 的 Webhook 订阅把事件以统一信封 POST 到你的地址（管理台「Webhook 推送」创建，事件列表见 `api.html`）：

```json
{ "id": "evt_01J...", "event": "link.created", "timestamp": 1766200000,
  "data": { "id": 123, "uid": "ab12cd", "short_url": "https://s.example.com/ab12cd", "long_url": "https://example.com/a" } }
```

请求头：`Content-Type: application/json`、`User-Agent: dwz-shorturl-webhook/1.0`，配置了签名密钥时附带
`X-Webhook-Signature: sha256=<hex(HMAC-SHA256(secret, 原始请求体))>`。事件先写入持久化队列异步投递
（4 worker、最多 4 次尝试、30 秒 / 2 分钟 / 10 分钟退避），失败可在「投递队列」手动重试。

常见事件与 `data` 关键字段：

| 事件 | data 关键字段 |
|---|---|
| `link.created` / `link.updated` / `link.deleted` | `id`、`uid`、`long_url`、`short_url` |
| `link.clicked`（仅人类点击，Bot 不触发） | `uid`、`short_url` |
| `link.expired` / `link.health_broken` | `uid`、`short_url` 等 |
| `member.registered` | `id`、`username`、`email`（PHP 路径派发） |
| `violation.reported` | `id`、`uid`、`reason`、`ticket` |
| `workspace.member_changed` | 工作区与成员变更信息 |
| `system.partition_alert` / `system.partition_ok` | 点击日志分区告警 / 恢复 |

## 签名校验（必须使用原始请求体）

Node.js：

```js
import crypto from 'node:crypto'
const expected = 'sha256=' + crypto.createHmac('sha256', process.env.WEBHOOK_SECRET).update(rawBody).digest('hex')
const ok = expected.length === req.headers['x-webhook-signature']?.length &&
  crypto.timingSafeEqual(Buffer.from(expected), Buffer.from(req.headers['x-webhook-signature'] || ''))
```

Python：

```python
import hmac, hashlib
expected = "sha256=" + hmac.new(secret.encode(), raw_body, hashlib.sha256).hexdigest()
ok = hmac.compare_digest(expected, header_signature)
```

## 零依赖转发器：`relay.mjs`

Slack / Discord / 飞书 / 钉钉 / 企业微信 / ntfy 各自要求不同的消息体，DWZ 的通用信封不能直接填进它们的
Webhook。`relay.mjs` 是一个零依赖（Node.js ≥ 20）的中间层：接收 DWZ 事件 → 校验签名 → 格式化成一行消息 →
按目标平台构造消息体转发。

```bash
# Slack Incoming Webhook
TARGET=slack TARGET_URL='https://hooks.slack.com/services/T.../B.../xxx' \
  WEBHOOK_SECRET='与 DWZ 订阅里填写的一致' PORT=8787 node integrations/webhooks/relay.mjs

# 其它目标：TARGET=discord | feishu | dingtalk | wecom | ntfy（ntfy 另需 NTFY_TOPIC=alerts）
# 本地联调：TARGET=stdout 仅打印格式化后的消息
```

把 DWZ「Webhook 推送」的订阅地址填为 `http://<relay 主机>:8787/webhook`、勾选需要的事件、密钥与
`WEBHOOK_SECRET` 保持一致即可。转发器先返回 200 再异步转发，因此聊天平台变慢不会阻塞 DWZ 的投递队列；
上游失败会记录日志（重试与最终状态仍由 DWZ 投递队列负责）。

本地验证：`node --test tests/integrations/webhook_relay_test.mjs`（签名校验、事件格式化、各平台消息体与端到端转发）。
