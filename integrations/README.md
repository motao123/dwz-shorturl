# 第三方客户端集成（v1.19）

本目录提供开箱即用的 ShareX 预设与 Chrome/Edge 浏览器扩展（Manifest V3），均通过公开 API v1 的
`POST /public/api/v1/short-urls` 创建短链。使用前请在管理台「API 密钥」创建密钥，并勾选
`short_urls.create`（如需批量/删除/统计再勾选对应权限）。

## ShareX 自定义上传器

1. 复制 `sharex/dwz-shorturl.sxcu` 到本机并编辑：
   - `RequestURL` 改为 `https://<你的域名>/public/api/v1/short-urls`
   - `Headers.X-API-Key` 改为你的 API 密钥明文（`dwz_...`）
2. ShareX → 目标 → 自定义上传器 → 导入 → 选择该 `.sxcu` 文件。
3. 截图或上传文件后即可自动得到短链（结果取自响应 JSON 的 `data.short_url`）。

## 浏览器扩展（Chrome / Edge，Manifest V3）

1. 打开 `chrome://extensions/`（Edge 为 `edge://extensions/`），开启「开发者模式」。
2. 点击「加载已解压的扩展程序」，选择 `integrations/browser-extension/` 目录。
3. 点击扩展图标 → 「设置」，填写服务地址（如 `https://s.example.com`）与 API 密钥后保存。
4. 在任意网页点击扩展图标，会自动带入当前标签页地址；可选填自定义短码，点击「生成短链」
   即可获取短链并一键复制。

> 密钥仅保存在浏览器扩展的 `chrome.storage.sync` 与本机，不会上传到除你填写的服务地址之外的任何地方。
> 扩展使用 `activeTab` 权限读取当前标签页地址，`host_permissions` 仅用于向你配置的服务地址发起请求。

## 其他官方客户端

- Python SDK：`sdk/python/dwz_shorturl.py`
- Go SDK：`sdk/go`（模块 `github.com/motao123/dwz-shorturl/sdk/go`）
- 命令行：`cli/dwz.py`（详见仓库根 README 与 `api.html`）
