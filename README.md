<div align="center">

<img src="ui/src/assets/icons/0key.png" width="96" height="96" alt="0key logo" />

# 0key

**简单、安全地管理 LLM API Key。**  
**一键导入，自动筛出可用模型。**  
**密钥隔离，绝不暴露给 Agent。**

为 Agent 用户打造的统一 Key 与模型管理工具。
单个可执行文件，同时内置**桌面 GUI · 终端 TUI · WebUI · CLI · 本机透传网关**。


[![GitHub Releases](https://img.shields.io/github/v/release/yisuper/0key?style=flat-square&color=4D9ABF)](https://github.com/yisuper/0key/releases)
[![License](https://img.shields.io/github/license/yisuper/0key?style=flat-square&color=66A071)](https://github.com/yisuper/0key)

</div>

---

## 简单好用，符合直觉

- **一键导入 Key**：使用「0key 助手」浏览器插件，在 New API 页面点一下就能直接导入供应商和 Key。
- **自动筛选模型**：无需任何操作，0key 会自动帮你筛出能连上、且适配当前 agent 的模型。
- **自动识别 agent**：无需任何操作，0key 自动识别电脑上安装好的 agent，且适配多配置文件（profile）。
- **自动备份配置**：每次改动前都会默默留好备份，不满意点一下就恢复原样。
- **智能提示配置冲突**：0key 会帮你检查配置问题，并提供解决建议。
- **广泛 OS 和 UI 覆盖**：支持 macOS、Windows 11、Linux，支持 GUI、TUI、WebUI、CLI。

---

## 密钥安全，绝不泄漏

- **Agent 读不到真实 Key**：真实 API Key 永远只留在你本机的 0key 里，不写进任何一个 AI 工具的配置，从源头避免被 Agent 读取、窃取或误传泄漏。
- **Key 加密存储**：0key 默认使用 Argon2id + AES-256-GCM 算法加密 Key，抗暴力破解，保障本机密钥库安全。
- **Agent 间隔离**：不同的 AI 工具各自拿到一把只在本机有效的独立钥匙。每个工具的 API 请求，都可查可控。
- **模型管理**：没勾选的模型、停用的线路一律无法调用。不用担心误触高价模型，账单和权限始终握在自己手里。

---


## 目前支持的 Agent

| Agent | 自动扫描 | 多目录 / Profile | 协议支持 | 无明文写配置 |
|---|:---:|:---:|---|:---:|
| **Claude Code** | ✅ | ✅ | Anthropic | ✅（`apiKeyHelper`） |
| **Codex** | ✅ | ✅（`-p` profile） | Responses | ✅（`auth.command`） |
| **opencode** | ✅ | ✅ | Anthropic / Responses / Chat | 网关独立密钥 |
| **pi** | ✅ | ✅ | Anthropic / Responses / Chat | ✅（`!command`） |
| **dsh** | ✅ | ✅（多 profile） | Anthropic / Responses / Chat | 网关独立密钥（`.credentials.yaml`） |
| **Other（自定义客户端）** | 手动添加 | ✅ | 自由选择 `A` / `R` / `C` 组合 | 网关独立密钥 |

正在接入更多 agent 和更多 API 站点。

> 即使某个 Agent 没有配置文件（或你想手动配置第三方工具），也可以在添加时留空配置路径，直接使用 0key 分配的本机网关地址和独立网关密钥。

---

## 安装

### 方式一：一键安装脚本（推荐）

- **Linux / macOS（curl）**——自动识别架构与桌面/无头环境，校验 SHA-256，默认安装到 `${XDG_BIN_HOME:-~/.local/bin}/0key`，若未在 `PATH` 中会交互式提示写入 `~/.zshrc`（支持自定义 `ZDOTDIR`）/ `~/.bashrc` / `config.fish`：

```bash
curl -fsSL https://raw.githubusercontent.com/yisuper/0key/main/scripts/install.sh | sh
```

- **Windows（PowerShell）**——默认安装到 `%LOCALAPPDATA%\0key\bin\0key.exe`，校验 SHA-256 并交互式提示加入用户 `Path`：

```powershell
irm https://raw.githubusercontent.com/yisuper/0key/main/scripts/install.ps1 | iex
```

### 方式二：包管理器（Homebrew / Scoop）

- **Homebrew（macOS / Linux）**：

```bash
brew install yisuper/0key/0key
# 或从 main 分支源码安装最新版：
brew install --HEAD yisuper/0key/0key
```

- **Scoop（Windows）**：

```powershell
scoop bucket add 0key https://github.com/yisuper/homebrew-0key
scoop install 0key/0key
```

### 方式三：手动下载 GitHub Releases

前往 [GitHub Releases](https://github.com/yisuper/0key/releases) 下载对应平台的预编译包：

- **macOS（Apple Silicon / Intel）**：下载 `.app.zip` 解压拖入 `/Applications` 双击运行，或下载命令行版本放进 `$PATH`。
- **Linux**：提供桌面完整版（带 GUI + 托盘）与纯 Go 无 GUI 版（`*-nogui`，零系统依赖，适合服务器与 SSH 环境）。
- **Windows**：下载 `0key-windows-*-gui.exe` 直接双击运行。

> 注意：0key 目前尚未进行 Apple 公证，也未购买 Windows 代码签名证书。因此，打开下载的文件时，操作系统可能会弹窗禁止运行本程序。你可以通过如下方式允许运行：
> - **macOS**：在系统弹窗“未打开 0key”时，点击“完成”；然后打开“系统设置 → 隐私与安全”，在页面最下方找到“已阻止 0key 以保护 Mac”，点击右侧的“仍要打开”。
> - **Windows**：在系统弹窗“Windows 已保护你的电脑”时，点击“更多信息”，再点击“仍要运行”。

### 从源码构建

需要 Go 1.27+（若需重新构建前端界面则需要 Node.js 20+）：

```bash
git clone https://github.com/yisuper/0key.git
cd 0key

# 构建前端资源（若已包含预构建产物可跳过）
make ui

# 构建当前平台完整版（GUI + TUI + WebUI + CLI + 网关）
make build

# macOS 打包为可双击运行的 0key.app
make macos-app

# 交叉构建 Windows 双击版 GUI 可执行文件
make windows-app

# 构建纯 Go 无桌面依赖版（适合 Linux 服务器 / SSH）
make build-nogui

# 安装到 ~/.local/bin/0key
make install
```

---

## 使用指南

### 第一步：启动并解锁 0key

- **桌面用户（推荐）**：直接双击 `0key.app` / `0key-windows-*-gui.exe`（或在终端运行 `0key`），打开图形界面并自动在后台启动本机网关（默认监听 `127.0.0.1:4100`）。
- **终端 / SSH 用户**：
  - 运行 `0key tui` 进入交互式终端界面（功能与 GUI 一致）；
  - 或运行 `0key web` 在浏览器打开 WebUI（默认监听 `127.0.0.1:4101`，远程服务器可配合 `ssh -L 4101:127.0.0.1:4101 <server>` 在本地浏览器管理）。
- **设置 / 解锁主密码**：首次使用按提示设置主密码（至少 6 位）；重启后输入主密码即可解锁密钥库。无头服务器或脚本环境可通过环境变量 `ZEROKEY_MASTER_PASSWORD` 自动解锁。

### 第二步：添加供应商和 API Key

提供三种添加方式，按习惯任选其一：

#### 方式 A：使用浏览器插件一键导入（推荐 New API / One API 用户）

1. **安装插件**：前往 [GitHub Releases](https://github.com/yisuper/0key/releases) 下载最新包含浏览器插件的发布包中的 `0key-extension.zip` 并解压，然后打开 Chrome / Edge / Brave 的扩展管理页（`chrome://extensions` 或 `edge://extensions`），开启右上角 **开发者模式**，点击 **加载已解压的扩展程序** 并选择解压目录。
2. **与本机 0key 配对（仅需一次）**：
   - 点击浏览器工具栏的 **0key 助手** 图标，点击 **复制扩展 ID**；
   - 在 0key 界面进入 **设置 → 浏览器插件配对**，粘贴扩展 ID 并点击 **完成配对**（或直接在终端执行 `0key extension install-host --id <扩展ID> --browser all`）；
   - 回到插件弹窗刷新，顶部显示 **已连接本机 0key** 即完成配对。
3. **一键导入**：在浏览器登录你的 New API 等中转站，直接在令牌列表行内或插件弹窗中点击 **「导入 0key」**，即可自动写入供应商、分组与 API Key，并拉取可用模型列表。

#### 方式 B：从剪贴板导入

复制中转站导出的连接信息 JSON，进入 0key **供应商** 页面点击 **从剪贴板导入**（或运行 `0key provider import --from-clipboard`），自动合并供应商与 Key 并拉取模型。

#### 方式 C：手动添加

进入 **供应商** 页面点击 **+ 添加**，填写名称、Base URL 和 API Key；点进 Key 详情勾选常用模型，点击 **全部测试** 验证模型连通性。

### 第三步：接管 Agent 并开始使用

1. 进入 **Agents** 页面，0key 会自动扫描本机已安装的 Claude Code、Codex、opencode、pi、dsh（支持自定义目录与多 Profile）。
2. 对目标 Agent 点击 **纳入管理**，进入详情页勾选允许该 Agent 使用的模型，并设置默认模型。
3. 改动**立即生效**，且不会在 Agent 配置文件中写入真实 API Key——直接打开你的 Agent 即可开始对话。

### 日常使用与排错

- **快速切模型**：随时在桌面界面、系统托盘菜单、TUI 或 CLI 中切换模型，无需重启 Agent。
- **配置体检（Doctor）**：Agent 报错时，点击 **配置体检**（或运行 `0key agent doctor`），自动检测环境变量覆盖、配置路径异常或上游 401/429 错误并给出修复建议。
- **请求记录**：在 **请求记录** 页面实时查看每个 Agent 调用的模型、命中的供应商/Key、耗时、状态码与 Token 用量。
- **撤销与备份**：每次修改 Agent 配置前会自动保存快照，支持底部提示一键撤销，也可在 **备份** 页面随时恢复历史版本或导出加密备份迁移到其他设备。

---

## 常用 CLI 命令

如果你习惯命令行或需要在脚本中集成，0key 提供完整的 CLI（所有命令均支持 `--json` 输出）：

```bash
# 查看网关状态、已管理 Agent 与健康检查摘要
0key status

# 扫描本机已安装的 Agent
0key agent scan

# 诊断配置冲突与供应商故障（给出具体修复建议）
0key agent doctor

# 为指定 Agent 切换默认模型（改动立即生效）
0key agent use claude-code anyrouter/claude-sonnet-4-5

# 从剪贴板导入供应商与 Key
0key provider import --from-clipboard

# 通过 stdin 安全添加 Key（不留 shell 历史）
echo "sk-xxxx" | 0key key add openai main --key-stdin

# 配对浏览器插件（Native Messaging）或查看配对状态
0key extension install-host --id <扩展ID> --browser all
0key extension status

# 一键轮换某个 Agent 的本机网关密钥
0key agent rotate-key codex

# 查看或恢复配置历史备份
0key history list
0key history restore <backup-id>

# 启动交互式终端界面 / WebUI
0key tui
0key web
```

---

## 数据与隐私说明

- **完全本地运行**：0key 不上传任何 API Key、请求内容或使用数据到第三方服务器。出站请求仅发往你自己配置的 LLM 供应商（以及可选的 `models.dev` 公开模型元数据目录）。
- **数据目录位置**：遵循 XDG 规范。可通过环境变量 `ZEROKEY_HOME` 自定义。

---

## 技术说明

### 0key 网关模型

所有 Agent 只连你本机的 `127.0.0.1:4100` 网关——**真实 API Key 永远不写进 Agent 配置文件**，切换模型点一下就生效。

```text
  ┌──────────────┐
  │ Claude Code  │──┐  (只存 0key 本机地址 + 独立网关密钥)
  ├──────────────┤  │
  │    Codex     │──┤
  ├──────────────┤  │     ┌─────────────────────────────┐      ┌──────────────────┐
  │   opencode   │──┼────▶│   0key 本机网关 (127.0.0.1)  │─────▶│  真实 LLM 供应商  │
  ├──────────────┤  │     │ · 按实例鉴权 & 模型权限隔离   │      │ (官方 / New API) │
  │      pi      │──┤     │ · 同协议原生透传，零损耗     │      └──────────────────┘
  ├──────────────┤  │     │ · 请求记录 & 代理统一管理    │
  │ dsh / 自定义  │──┘     └─────────────────────────────┘
  └──────────────┘
```

---


### 0key 的加密模型

```text
主密码 (永不存储) + 32 字节随机盐
  ──▶ Argon2id (默认: 64 MiB / 3 迭代 / 4 并行；兼容切换 PBKDF2-HMAC-SHA256 600,000 次迭代) ──▶ Master Key
  ──▶ HKDF-SHA256 ──▶ Stretched Key
                        │ (AES-256-GCM 封装/解封)
                        ▼
               随机 256-bit 对称密钥 (Vault Key)
                        │ (AES-256-GCM + 独立随机 Nonce + 绑定 ref 的 AAD)
                        ▼
             secrets.json 中的每条 API Key / 网关密钥 / 代理密码
```

- **真实 Key 不落盘到 Agent 配置**：默认网关模式下，Claude Code（`apiKeyHelper`）、Codex（`auth.command`）、pi（`!command`）甚至连网关密钥都不写明文，运行时动态调用 `0key token` 获取。
- **一 Agent 一密钥，随时一键轮换**：每个 Agent 实例（包括不同目录、不同 Profile）拥有独立的 `0key-` 网关密钥，只在本机有效；单个工具停用或泄漏时，一键轮换不影响其他 Agent。
- **主密码加密存储**：首次使用设置主密码，**主密码永不落盘**；默认通过 `Argon2id (64 MiB / 3 迭代 / 4 并行) + HKDF-SHA256`（并支持切换 `PBKDF2-HMAC-SHA256 600,000 次迭代`）派生主密钥并封装 256-bit 对称密钥，使用 `AES-256-GCM` 对所有 API Key、网关密钥与代理密码加密存储。所有落盘文件（包括 `secrets.json` 与本地自动备份 `app-backups/*.json`）均**无任何明文密钥**；导出备份时支持校验主密码并使用独立导出密码加密整个备份文件。
- **首次使用**：打开 0key 时会引导设置主密码（至少 6 位）；若检测到旧版明文 `secrets.json`，会自动加密迁移。主密码**不会以明文或哈希形式写入磁盘**，请妥善保管（忘记主密码将无法恢复已加密的密钥）。
- **日常解锁与锁定**：每次重启 0key 后输入主密码解锁密钥库（当前默认不设自动锁定超时，可在「设置 → 主密码密钥库」随时手动锁定或修改主密码；修改主密码仅重新封装对称密钥，无需重加密全部数据）。
- **全链路无明文落盘**：
  - `secrets.json` 仅存密文信封；
  - 每次变更自动生成的本地备份（`app-backups/*.json`）直接保存加密后的密钥信封，**绝不落盘明文 Key**；
  - 手动导出备份时会询问是否加密：选择加密后需**先校验当前主密码**，再为导出文件设置独立的加密密码（支持跨机器导入时凭导出密码解密，并自动使用目标机器的主密码重新加密落盘）。
- **无头环境 / 自动化**：CLI / 服务器无交互场景可通过环境变量 `ZEROKEY_MASTER_PASSWORD` 自动解锁密钥库。

## License

MIT

欢迎提交 Issue 和 Pull Request：[github.com/yisuper/0key](https://github.com/yisuper/0key)
