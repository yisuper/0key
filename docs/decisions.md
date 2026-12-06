# 决策记录

这里记录开发过程中讨论后定下来的决策。规格见 `docs/spec/0key-spec.md`。

## 1. 技术栈：Go + Wails

- 不选 Rust + Tauri。
- 原因：
  - 协议翻译（Anthropic / Responses / Chat Completions 互转，含 SSE 流式）是最难的部分。New API / One API 用 Go 写，已经实现了这些转换，可以直接参考。
  - Go 标准库自带 `httputil.ReverseProxy`，同协议透传几乎不用写代码。读写 SSE 用 `bufio.Scanner` 加 `http.Flusher` 就够了。
  - 和浏览器插件通讯，两种技术栈都好做。
  - CLI、TUI 和网关用 `GOOS`/`GOARCH` 就能交叉编译。
- 代价：Wails 的插件生态（deep-link、通知）不如 Tauri。

## 2. Wails 版本：直接用 v3

- 直接用 Wails v3，不用 v2。v3 自带 `SystemTray`，多窗口 API 也更好用（magpie 也在用 v3）。
- v3 还是 beta。GUI 层要做得很薄，只负责窗口和托盘，以后跟着 v3 升级成本低。
- Wails v3 通过 `AssetOptions.Handler` 把 `/0key/api` 转给同一个 handler。

## 2.1 开发顺序：先 CLI，再 TUI，再 GUI、Web UI 和托盘

- 第一阶段：只做 CLI，加上网关、数据层和 `internal/api`。
- 功能差不多都实现之后，再做TUI。
- 再同时做 GUI、Web UI 和托盘。
- 第一阶段就按 HTTP API 优先来设计，这样后面做 GUI 和 Web UI 时不用改核心代码。

## 3. 所有界面共用一套 HTTP API

- 所有操作都做成 HTTP/JSON API，挂在网关的 `/0key/api/...` 下面。
- 结构参考 magpie：一个 `internal/api.Handler(host Host)`，Wails 和网关共用。`Host` 接口负责通知、打开文件夹这类桌面操作。
- 前端只用 `fetch`，状态推送用 SSE。**不用 Wails 的方法绑定和运行时事件**。
- Wails 通过 `AssetOptions.Handler` 在进程内把 `/0key/api` 转给同一个 handler，不走端口。
- 浏览器插件导入也用这套 API。
- TUI 和 CLI 直接调用同一个 Go 包。

## 4. Web UI：零成本提供

- 同一份前端 embed 进 binary，由网关在 `http://127.0.0.1:4100/ui` 提供。
- `0key web` 只是用浏览器打开这个地址。
- SSH 用户可以用 `ssh -L 4100:127.0.0.1:4100` 在本地浏览器里管理远程机器。
- 前端可以脱离 Wails 单独开发（`vite dev` 加代理）。
- 系统通知、托盘、原生文件对话框只在 Wails 里有。在浏览器里改用 App 内提示。
- 待定：Web UI 能不能显示密钥明文（规格只允许 GUI 显示）。

## 5. 鉴权

- Web UI：`0key web` 打开的 URL 带一次性 token，用它换 cookie。再加上 `CrossOriginProtection` 和 `Sec-Fetch-Site` 检查。
- Wails 窗口内的请求不走端口，不用校验。
- 浏览器插件：用单独的配对 token，并校验 `Origin` 是 `chrome-extension://<id>`。

## 6. 和浏览器插件通讯

- 默认用 Native Messaging 导入：最安全，App 没开也能写入数据。binary 要支持 `0key native-host` 模式。
- App 正在运行时，通过本机网关的接口推送 App 内提示。

## 7. 进程模型：一个 binary，默认一个进程

- GUI、TUI、CLI、`web` 都是同一个 binary 的子命令。
- GUI 启动后在本进程里起网关。
- 参考 magpie 的思路：如果端口上已经有一个 0key 在提供网关，新实例就只当界面用。
- magpie 的 daemon、codexrelay、升级时交接 socket 这些暂时不做。
- 加一个 `nogui` 构建标签，让 CLI、TUI、网关和 Web UI 能用纯 Go 交叉编译。

## 8. 托盘

- 用 Wails v3 的 `SystemTray`，和 GUI、Web UI 同时做。
- 托盘和 GUI 在同一个进程里，不另起 `0key tray` 进程。
- 托盘菜单可以切换各 agent 的供应商和模型。它只是一个调 HTTP API 的薄壳（例如 `/0key/api/agents/<agent>/use`）。
- 不选 v2 的原因：v2 没有能用的托盘（查过 v2.17.1 源码：有 `menu.TrayMenu` 类型，但 `options.App` 和各平台前端都没接上）。

## 9. 网关

- 只做透传，不做协议转换。
- 设置里允许用户关闭网关，但提醒用户对于部分agent，这意味着必须要把密钥明文写在配置文件中。

## 10. 数据存储

- 数据目录按 `$ZEROKEY_HOME`（兼容旧环境变量 `$AGENT_0KEY_HOME`） > `$XDG_CONFIG_HOME/0key` > 系统默认配置目录（Linux `~/.config/0key`、macOS `~/Library/Application Support/0key`、Windows `%AppData%\0key`）解析。
- 元数据存在 `data.json`。Key 明文单独存在 `secrets.json`，`data.json` 里只存引用（如 `key:newapi/claude`）和后 4 位。两个文件权限都是 0600。以后再换成系统钥匙串。
- 写文件时先写临时文件再改名，不会留下写了一半的文件。
- `key add` 只从 stdin 读 Key（`--key-stdin`），避免进 shell 历史。输出里只显示掩码（`sk-****abcd`）。
- 网关 Key（`0key-` 开头）第一次用时生成，以后保持不变。`0key token <agent>` 只输出它，不依赖网关是否在运行。

## 11. 命名规范：产品名与二进制用 `0key`，受限标识符用 `zerokey`

- 产品名由 `agent-0key` 改为 `0key`（后续仓库名也会同步修改）。
- 可执行二进制名、CLI 命令名、UI 标题与展示名、默认配置/数据目录名（`~/.config/0key`、`~/.local/share/0key` 等）、macOS 应用包名（`0key.app`）统一使用 `0key`。
- 系统级标识符、环境变量、包管理器等不允许以数字开头的场景，统一使用 `zerokey`：
  - macOS `CFBundleIdentifier` / Linux GTK `ApplicationID`：`dev.zerokey.app`
  - 环境变量：`$ZEROKEY_HOME`（兼容旧的 `$AGENT_0KEY_HOME`）
  - 包名（如不支持数字开头）：`zerokey`（如前端包名 `zerokey-ui`）

## 12. 本地化与主题（i18n & Dark Mode）

- 采用轻量化、零第三方重依赖的可扩展本地化方案（`ui/src/i18n/`）：以英文 `en.ts` 作为类型基准定义 `MessageKey`，新增语言只需在 `locales/` 新增一个类型受检的字典文件并在 `locales/index.ts` 注册即可自动出现在设置页语言列表中。
- 首批内置 8 种语言：简体中文（`zh-CN`）、繁体中文（`zh-TW`）、English（`en`）、Deutsch（`de`）、日本語（`ja`）、한국어（`ko`）、Русский（`ru`）、Türkçe（`tr`）。
- 外观（`Appearance`）支持 `auto`（默认跟随系统）、`light`、`dark`，通过 CSS 变量 `:root[data-theme="dark"]` 与 `index.html` 首屏内联脚本实现无闪烁切换。

## 13. 出站网络代理与开机启动

- **网络代理（`internal/netproxy`）**：直接利用 Go 标准库 `net/http` 原生支持的 `http://`、`https://`、`socks5://`、`socks5h://` 代理能力，不引入额外第三方依赖；对 `localhost`/`127.0.0.1`/`::1` 强制直连绕过。
  - 代理密码作为敏感凭据存放在 `secrets.json`（键名 `proxy:password`），不写入 `data.json`。
  - 未启用自定义代理时默认回退到 `http.ProxyFromEnvironment`，尊重系统/终端环境变量代理。
  - 跨平台检测操作系统代理（macOS `scutil --proxy`、Windows 注册表、环境变量），支持一键导入与启动提醒（可勾选“不再提醒”）。
- **开机启动（`internal/autostart`）**：不引入额外依赖，按平台原生机制实现——macOS 写入 `~/Library/LaunchAgents/dev.zerokey.app.plist`，Linux 写入 `~/.config/autostart/0key.desktop`，Windows 写入 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`。


