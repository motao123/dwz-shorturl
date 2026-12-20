# Zapier 模板 — 任意触发条件自动生成 DWZ 短链

Zapier 没有官方 DWZ App，使用内置 **Webhooks by Zapier → POST** 或 **Code by Zapier** 即可零代码接入公开 API v1。

## 方案 A：Webhooks by Zapier（推荐）

1. Zapier 新建 Zap，Trigger 选择你的来源（例如 Google Sheets 新增行、RSS 新条目、Slack 消息等），映射出网址字段。
2. Action 选择 **Webhooks by Zapier → POST**：
   - URL：`https://<你的域名>/public/api/v1/short-urls`
   - Payload Type：**Json**
   - Data：
     - `url` = 上一步映射的网址字段（必须 http/https 开头）
     - 可选 `custom` = 6–8 位 a–z0–5 自定义短码；`expire_days` = `0` / `1` / `7` / `30` / `365`
   - Headers：
     - `X-API-Key` = `dwz_你的密钥`（需 `short_urls.create` 权限）
     - `X-DWZ-API-Version` = `v1`
3. Test step 后响应 JSON 包含 `data.short_url`（完整短链）与 `data.uid`，可在后续 Action 中映射使用。

## 方案 B：批量 / 统计

- 批量：Action 改 POST `https://<你的域名>/public/api/v1/short-urls/batch`，JSON 体 `{"urls": ["https://a", "https://b"]}`（需 `short_urls.batch`，最多 100 条/次）。
- 读取点击：GET `https://<你的域名>/public/api/v1/analytics/links/<id>`，Header 同上，密钥需 `analytics.read` 权限；明细见 `GET /public/api/v1/analytics/clicks?uid=<短码>`。
- 实时回推：也可在 Zapier 用 **Webhooks by Zapier → Catch Hook** 接收 DWZ 的 Webhook 推送事件（`link.created` / `link.clicked` / `link.expired` 等，支持 HMAC-SHA256 签名校验）。

## 安全建议

- 为 Zapier 单独创建只含所需权限的 API 密钥，便于审计与单独吊销。
- 不要把密钥写死在公开的 Zap 模板里；使用 Zapier 的 *Authentication* 字段或私有连接。
