# Alfred Workflow（macOS）— 关键字 `dwz` 一键缩短

本目录包含一个最小可用的 Alfred Workflow 模板（Keyword → Run Script → 复制并通知）。Alfred Powerpack 用户按下面步骤 1 分钟即可导入：

1. 打开 Alfred → Workflows → 左下角 `+` → **Blank Workflow**，名称填 `DWZ Shorturl`。
2. 右键新建 **Keyword**：Keyword 填 `dwz`，勾选 *Argument Required*（不填参数则自动读取剪贴板）。
3. 右键 Keyword → **Action → Run Script**：
   - Language：`/bin/bash`
   - Script：把 `integrations/alfred/dwz.sh` 的内容粘贴进去（或填该文件绝对路径）
   - 把脚本顶部的 `DWZ_BASE_URL` / `DWZ_API_KEY` 改成你的地址与密钥明文（`dwz_...`）。
   - 勾选 *Silently ignore this script's output* 不勾选，保留通知输出。
4. 回到 Workflow 画布，把 Keyword 的连线拖到 Run Script（或在 Keyword 设置里选择 *Action in workflow: Run Script*）。
5. 使用：Alfred 输入 `dwz https://example.com/long` 回车，或在任意 App 复制网址后输入 `dwz` 回车。

> 脚本兼容系统自带的 `bash` 3.2；依赖 `curl` 与 `jq`（`brew install jq`）。密钥仅保存在本机 Workflow 中。
> 需要自定义短码 / 有效期时，把 `--data` 里的 `{url: $url}` 扩展为 `{url: $url, custom: "promo01", expire_days: 7}` 即可。
