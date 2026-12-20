# iOS 快捷指令（Shortcuts）— 一键把剪贴板网址变短链

> 适用 iOS / iPadOS 15+ / macOS 12+。使用公开 API v1 `POST /public/api/v1/short-urls`，
> 需要 `short_urls.create` 权限的 API 密钥（在管理台「API 密钥」创建）。

## 在快捷指令 App 里创建（约 2 分钟）

1. 新建快捷指令，命名为「短链」。
2. 添加动作 **获取剪贴板**。
3. （可选）添加 **如果** 剪贴板没有值 → **显示通知**「剪贴板里没有网址」并停止。
4. 添加 **获取 URL 内容**：
   - URL：`https://<你的域名>/public/api/v1/short-urls`
   - 展开 → 方法：**POST**，请求体：**JSON**
   - 添加头部：`X-API-Key` = `dwz_你的密钥`，`X-DWZ-API-Version` = `v1`
   - JSON 字段：`url`（文本）= **剪贴板**
5. 添加 **获取词典值**：获取 `data.short_url`（词典 → 键 `data` → 键 `short_url`）。
6. 添加 **复制到剪贴板**，再添加 **显示通知**：短链。

## 进阶

- **分享表单**：快捷指令设置里打开「在共享表单中显示」，把输入改成「URL」，第 2 步用 **快捷指令输入**
  替换剪贴板，即可在 Safari 分享菜单里直接生成短链。
- **Bearer 认证**：把头部 `X-API-Key` 换成 `Authorization: Bearer dwz_...` 同样有效。
- **自定义短码 / 有效期**：在 JSON 请求体追加 `custom`（6–8 位 a–z0–5）与 `expire_days`（0/1/7/30/365）。
- **批量**：改用 `POST /public/api/v1/short-urls/batch`，JSON 字段 `urls` 为文本数组（最多 100 条）。

> 密钥只保存在这台设备的快捷指令里。若在共享设备使用，建议改用仅含 `short_urls.create` 权限的专用密钥，
> 并设置 API Key 的 IP 白名单或在泄露后到管理台吊销。
