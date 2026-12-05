# 待确认问题与开发备忘（Open Questions）

本文件记录阶段一～阶段三开发与实测过程中发现的细节问题、待定决策，以及阶段四（浏览器插件 + Native Messaging）的建议方向。

---

## 1. 联调实测中发现的 Agent 行为细节

### 1.1 `dsh` 的 `headless` profile 与 `.credentials.yaml`
- 实测 `dsh --profile headless` 时，`llm-pi-ai` 成功加载了我们写入的 `0key-anthropic` / `0key-responses` 路由与 `agent-default-model` 默认模型，但 `headless` profile 在没有导出 `ZEROKEY_GATEWAY_KEY` 环境变量时提示未找到凭据（需确认是 `headless` profile 隔离了 `credentials-local`，还是特定版本的行为；通过 `ZEROKEY_GATEWAY_KEY` 环境变量传入后 `dsh --profile headless` 立即返回 `OK`）。
- **待确认**：对于 `dsh` 的 `headless` profile，是否需要在 `doctor` 中补充提示（或同时写入 `$DSH_HOME/.env`）？

### 1.2 `opencode` 多实例与后台 server 进程
- 实测发现 `opencode` 会复用已运行的后台 server 进程，仅设置 `OPENCODE_CONFIG_DIR` 在已有后台 server 时会继续读旧目录；同时隔离 `XDG_DATA_HOME`/`XDG_STATE_HOME`/`XDG_CACHE_HOME` 后 `opencode run` 立即加载 `providers.0key` 并通过本机网关返回 `OK`。
- **待确认**：`doctor` 是否需要检测运行中的 `opencode` 后台进程提示用户执行 `opencode reload`？

### 1.3 Linux 下 Wails v3 构建标签
- 当前环境安装了 `gtk+-3.0` + `webkit2gtk-4.1`，而 `github.com/wailsapp/wails/v3 v3.0.0-beta.24` 在 Linux 上默认链接 `gtk4` + `webkitgtk-6.0`。
- 使用 `go build -tags gtk3 ./cmd/agent-0key` 可在当前 Linux 环境正常编译出带桌面 GUI 和 SystemTray 的完整 binary；使用 `go build -tags nogui ./cmd/agent-0key` 可编译纯 Go（无 CGO/WebKit 依赖）版本。
- **待确认**：是否需要增加一个 `Makefile` 或 `Taskfile` 来固化 `build-gui`（Linux 自动判断 `gtk4` / `gtk3`）、`build-nogui`、`build-ui` 等常用构建目标？

---

## 2. WebUI 与 GUI 交互细节

### 2.1 WebUI 密钥读写开关粒度
- 当前 `agent-0key web` 默认禁止所有密钥读写（查看供应商 Key 明文、新增/删除/更换 Key、查看/轮换 Agent 网关密钥），并在 UI 与 API 错误响应中明确提示使用 `agent-0key web --allow-key-access` 开启。
- **待确认**：
  - 是否需要把“只读查看明文”和“写入/添加新 Key”拆成两个开关，还是保持当前单一的 `--allow-key-access` 即可？
  - 托盘菜单（`SystemTray`）目前在启动时构建模型切换子菜单，后续是否需要监听 `state_changed` 事件实时刷新托盘菜单？

### 2.2 外部修改冲突弹窗（GUI）
- 后端 `internal/backup` 已实现 `HasExternalModification` 并在 `apply.Apply` 返回结果中带出 `ExternalModified` 文件列表。
- **待确认**：初版 GUI 目前采取直接生效 + 底部 Toast 一键撤销（Undo）；是否需要在下一轮迭代中为 `ExternalModified` 加上“保留你的修改 / 覆盖”的确认弹窗？

---

## 3. 阶段四（浏览器插件 + Native Messaging）待确认

- 已按决策记录优先规划 **Native Messaging** 路线（`agent-0key native-host`），并在 `internal/api` 实现了通用的 `ImportKey`（同时兼容 New API 的 `{"_type":"newapi_channel_conn","key":"...","url":"..."}` 格式）。
- **待确认**：
  1. 浏览器插件优先支持哪些站点？（默认：New API / One API / Veloera 的 `/token` 令牌列表页）
  2. 插件安装后是否提供 `agent-0key extension install-host --browser chrome|edge|chromium|firefox` 自动注册 Native Messaging Host manifest？
