# 0key Companion（浏览器插件 - 信息提取测试版）

本插件用于从 LLM API 供应商站点一键提取 API Key 信息（供应商名称、Base URL、Key 名称、分组、明文 Key），并最终安全导入到本机 0key。

当前版本聚焦于 **技术难点 1：如何准确获取站点与 Key 信息**，首批适配 **New API**（兼容旧版 New API / One API），后续可通过新增适配器扩展其他站点。

## 加载方式（无需构建）

1. 打开 Chrome / Edge / Brave，访问 `chrome://extensions`（Edge 为 `edge://extensions`）。
2. 打开右上角 **开发者模式（Developer mode）**。
3. 点击 **加载已解压的扩展程序（Load unpacked）**。
4. 选择本工作树下的 `extension/` 目录。

## 注册本机 0key（Native Messaging 安全通道）

1. 在 `chrome://extensions` 中加载 `extension/` 后，点击插件图标，弹窗顶部会显示当前扩展 ID 对应的注册命令（带一键复制）。
2. 在终端运行一次（默认注册 Chrome，可用 `--browser edge|chromium|brave|arc|all` 指定浏览器）：
   ```bash
   0key extension install-host --id <扩展ID> --browser chrome
   ```
3. 查看注册状态：
   ```bash
   0key extension status
   ```
4. 回到浏览器点击插件图标，顶部显示 **已连接本机 0key（Native Messaging）** 后，即可在弹窗或 New API 的 Key 列表行内点击 **「导入 0key」** 直接安全写入本机 0key（即使 0key GUI 未打开也能写入）。

## 如何测试 New API 信息提取与一键导入

### 方式一：扩展弹窗（诊断面板，推荐先测）
1. 在浏览器中登录任意 New API 站点（任意页面均可，不限于令牌页）。
2. 点击浏览器工具栏上的 **0key Companion** 图标。
3. 弹窗会展示：
   - **站点信息**：`供应商名称`（及其来源）、`Base URL`（自动处理 `server_address` 并过滤误配的 `localhost`）、站点版本、登录用户上下文（`New-Api-User` 请求头来源）。
   - **令牌列表**：名称、分组（区分 token 自带分组还是回退到用户默认分组）、状态、列表返回的是明文还是脱敏 Key。
4. 点击单条令牌的 **「测试提取」** 或顶部的 **「全部测试提取」**：
   - 验证是否能拿到完整 `sk-...` 明文 Key，并显示实际命中的提取策略：
     - `list_api_inline`：`/api/token/` 列表直接返回完整 Key（旧版 New API / One API）。
     - `post_token_key_api`：通过 `POST /api/token/:id/key` 获取明文 Key（新版 New API）。
     - `get_token_detail_api`：回退通过 `GET /api/token/:id` 获取明文 Key。
   - 可点击 **「明文」** 核对 Key 是否完整，或点击 **「复制 0key JSON」**（可直接粘贴到 0key GUI 的导入框验证）。

### 方式二：令牌列表页行内按钮
1. 进入 New API 的令牌管理页（`/console/token` 或 `/token`）。
2. 表格每一行的操作列会自动出现 **「导入 0key」** 按钮。
3. 点击按钮后会弹出提取结果测试浮层，展示该行匹配到的完整信息。

## 架构说明（便于后续扩展其他站点）

- `src/adapters/newapi.js`：New API 站点适配器（探测、站点元数据、令牌列表、明文 Key 提取、表格行匹配）。
- `src/adapters/registry.js`：站点适配器注册表。后续适配新站点只需新增 `src/adapters/<site>.js` 并在 `manifest.json` 中引入。
- `src/content/content.js`：Content Script，负责被动探测、SPA 路由变化监听、行内按钮注入与 Popup 消息响应。
- `src/popup/`：弹出窗诊断与提取测试界面。
- `src/background/service_worker.js`：MV3 Service Worker，管理角标状态，后续接入 Native Messaging 安全传输通道。
