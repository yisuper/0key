# 各 Agent 配置路径、环境变量、CLI 参数与优先级核实报告

本文档基于各参考仓库源码（精确到文件路径与行号）核实五个目标 Agent（`opencode`、`Claude Code`、`Codex`、`pi`、`dsh`）的配置解析逻辑、环境变量、命令行参数、合并/覆盖优先级及重载行为，供 `agent-0key` 适配器与 `doctor` 冲突检测开发时直接参考。

> 参考仓库根目录均为 `/home/node/ws/<repo>`（只读）。其中 Claude Code 无本地官方源码，依据 `magpie` 与 `cc-switch` 中针对 Claude Code 2.1.x 的实测实现，并区分标注了需对照官方文档确认的边界项。

---

## 总览对照表

| Agent | 配置目录 / 主文件解析优先级（高 → 低） | 配置层合并优先级（高 → 低） | 鉴权凭据优先级（高 → 低） | 配置生效方式 |
|---|---|---|---|---|
| **opencode** | 目录：`OPENCODE_CONFIG_DIR` > `XDG_CONFIG_HOME/opencode` > `~/.config/opencode`<br>单目录内：`opencode.jsonc` > `opencode.json`<br>（`OPENCODE_CONFIG` 是独立叠加文件，不替代全局目录） | macOS MDM plist > 系统目录（`/etc/opencode` 等） > `OPENCODE_CONFIG_CONTENT` > 项目个人 overlay（需 flag） > 祖先 `.opencode/` > 祖先 `opencode.json(c)` > `OPENCODE_CONFIG` > 全局目录 > `.well-known` > integration | SQLite DB（`opencode.db` `credential` 表） > `providers.<id>.env` 环境变量 > 配置 `settings.apiKey` | 文件监听 100ms 防抖自动热重载（除非设置了 `OPENCODE_FILEWATCHER_DISABLE` / `OPENCODE_DISABLE_FILEWATCHER`） |
| **Claude Code** | 目录：`CLAUDE_CONFIG_DIR`（需非空且绝对路径） > `~/.claude`<br>文件：`<dir>/settings.json`（兼容旧 `claude.json`） | Managed（`/etc/claude-code/managed-settings.json` 等） > CLI（`--settings`、`--model`） > 项目本地 `.claude/settings.local.json` > 项目共享 `.claude/settings.json` > 用户 `settings.json` > `.claude.json` `env` > shell 环境变量（注：`settings.json` 内显式设置的 `env` 键会覆盖 shell 同名变量；未设置的键由 shell 兜底） | `apiKeyHelper` / `ANTHROPIC_AUTH_TOKEN` / `ANTHROPIC_API_KEY` / `CLAUDE_CODE_OAUTH_TOKEN`（详见 §2.4） | `env` 新增/修改在下一次请求热生效（删除键不会从已运行进程清除）；非 `env` 字段（如 `apiKeyHelper`、顶层 `model`）启动时读取 |
| **Codex** | 目录：`CODEX_HOME`（非空时**必须已存在且为目录**，否则报错退出） > `~/.codex`<br>文件：`${CODEX_HOME}/config.toml`（`-p <name>` 叠加 `${CODEX_HOME}/<name>.config.toml`） | Admin `requirements.toml`/MDM 约束 > Legacy Managed（MDM > `/etc/codex/managed_config.toml`） > CLI 专用参数（`-m`、`--oss`） > CLI `-c`/`--config`（`SessionFlags`） > 受信任项目 `.codex/config.toml`（禁用 `model_provider*` 等敏感键） > 用户 profile > 用户 `config.toml` > 云托管 > 系统 `/etc/codex/config.toml` > MDM > 内置 `defaults.toml` | 自定义 provider：`env_key` > `experimental_bearer_token` > `auth.command`；OpenAI 内置：`CODEX_API_KEY`（仅 `exec`/`doctor`/`mcp`/`plugin`） > 内存凭据 > `CODEX_ACCESS_TOKEN` > `auth.json`/keyring | `model` / `model_provider` / `model_providers` 需重启或新开会话；`auth.command` 默认缓存 5 分钟，遇 401 自动重跑 |
| **pi** | 目录：CLI `--agent-dir`（多次出现取最后） > `PI_CODING_AGENT_DIR` > `~/.pi/agent`<br>文件：`models.json`、`settings.json`、`auth.json` | `settings.json`：CLI 参数（`--model`/`--models`） > 受信任项目 `<cwd>/.pi/settings.json` > 全局 `settings.json` > 默认值<br>`models.json`：`modelOverrides` > 扩展 `registerProvider` > `models.json` `models[]` > `models.json` provider `baseUrl` > 内置模型 | 请求级 `options.apiKey` > CLI `--api-key` > `auth.json`（存在即独占该 provider） > 扩展 `apiKey` > `models.json` `apiKey` > 环境变量 | 打开 `/model` 时自动重载 `models.json`；`auth.json` 每次读取自动检测变更；`settings.json` 默认模型仅对新会话/重启生效 |
| **dsh** | 目录：`DSH_HOME`（非空白） > `~/.dsh`<br>Profile：CLI `--profile <name>` 或位置参数 `dsh <name>`（无环境变量回退；Desktop 固定 `desktop`）<br>文件：`$DSH_HOME/profiles/<name>/cordis.patch.yml`、`$DSH_HOME/.credentials.yaml` | `DSH_TELEMETRY_DISABLED` > CLI `--patch <path>`（按参数顺序） > **全局 `$DSH_HOME/cordis.patch.yml`** > 单 profile `$DSH_HOME/profiles/<name>/cordis.patch.yml` > bundle 层 > 空根 `cordis.yml`（注：每层对同一 `id` 的顶层字段整块替换，非深度合并） | `$DSH_HOME/.credentials.yaml`（严格要求 `0600` 权限） > 进程继承环境变量 > `<cwd>/.env` > `$DSH_HOME/.env` | `dsh-hmr` 监听 patch 文件；`llm-pi-ai` 的 `config.providers` 为 volatile 配置，变更后原地热更新，下一次请求生效；`.credentials.yaml` 默认热监听 |

---

## 对 `docs/spec/agent-0key-spec.md` 的核实与勘误清单

本次逐仓核实发现原规格中有以下模糊点或细节偏差，开发时需以此为准：

1. **opencode（原规格 L42、L71）**：
   - `OPENCODE_CONFIG_DIR` 替换全局目录（默认 `$XDG_CONFIG_HOME/opencode` 或 `~/.config/opencode`），而 `OPENCODE_CONFIG` 是**独立叠加在全局目录之上**的显式文件，并非互相替代。
   - 同一目录下 `opencode.jsonc` 优先级高于 `opencode.json`；OpenCode 自身写入时会优先写 `opencode.jsonc`（若两者都在或都不在）。
   - 除 `/etc/opencode` 和项目 `opencode.json(c)` 外，还有 macOS `/Library/Application Support/opencode`、Windows `%ProgramData%\opencode`、macOS MDM plist、祖先 `.opencode/opencode.json(c)` 以及 `OPENCODE_CONFIG_CONTENT`。
   - 凭据优先级中，SQLite DB（`$XDG_DATA_HOME/opencode/opencode.db`）和 `providers.<id>.env` 会覆盖 `settings.apiKey`。
2. **Claude Code（原规格 L40、L70）**：
   - “立即生效”仅对 `settings.json` 的 `env` 新增/修改成立，且删除 `env` 键不会从已运行进程中移除；`apiKeyHelper` 与顶层 `model` 等非 `env` 字段在启动时读取。
   - `CLAUDE_CODE_USE_BEDROCK` / `VERTEX` / `FOUNDRY` / `ANTHROPIC_AWS` / `ANTHROPIC_GOOGLE_CLOUD` / `MANTLE` 任一开启都会绕过 `ANTHROPIC_BASE_URL`，`doctor` 需检查。
3. **Codex（原规格 L41、L48）**：
   - `model_catalog_url` 是 `[model_providers.0key]` **内部字段**（顶层同名功能是本地文件路径 `model_catalog_json`）；`auth` 是子表 `[model_providers.0key.auth]`，包含 `command` 与独立的 `args` 数组。
   - 内置/保留 provider ID 除 `openai`、`ollama`、`lmstudio` 外，还有 `ollama-chat`（直接报错）、`amazon-bedrock`、`amazon-bedrock-runtime`、`gcp`。
   - 若设置了 `CODEX_HOME`，目录必须已存在，否则 Codex 启动直接失败。
   - 受信任项目的 `.codex/config.toml` 会被安全黑名单强制剥离 `model_provider` 和 `model_providers`，不会覆盖 `0key`。
4. **pi（原规格 L43、L51、L72）**：
   - `models.json` 支持 `//` 单行注释与尾随逗号，但**不支持 `/* ... */` 块注释**；`settings.json` 是严格 JSON，不支持注释。
   - 受信任项目下的 `<cwd>/.pi/settings.json` 会覆盖全局 `settings.json`，`doctor` 需纳入检查。
5. **dsh（原规格 L44、L53-L55、L73）**：
   - `$DSH_HOME/cordis.patch.yml`（全局级）优先级**高于** `$DSH_HOME/profiles/<profile>/cordis.patch.yml`（单 profile 级），且 CLI `--patch` 优先级更高；`doctor` 必须检查全局 `cordis.patch.yml` 是否覆盖了 `llm-pi-ai`。
   - `$DSH_HOME/.credentials.yaml` 强制校验 POSIX 权限（`mode & 0o077 !== 0` 直接拒绝），写入时必须设 `0600`。
   - `DSH_PROFILE` 是 dsh 注入给子 shell 的输出变量，不是选择 profile 的输入变量；标准 CLI profile 模板为 `acp`、`web`、`headless`、`sdk`、`sdk-minimal`（`desktop` 由桌面端独占，CLI 显式拒绝）。

---

## 1. opencode

源码仓库：`/home/node/ws/opencode`

### 1.1 默认配置路径与目录解析

- **XDG 基础目录**（`/home/node/ws/opencode/packages/util/src/global-roots.ts:L4-L19`）：
  - `config`：`$XDG_CONFIG_HOME/opencode`，默认 `~/.config/opencode`
  - `data`：`$XDG_DATA_HOME/opencode`，默认 `~/.local/share/opencode`（存放 SQLite 数据库 `opencode.db`）
  - `cache`：`$XDG_CACHE_HOME/opencode`，默认 `~/.cache/opencode`
  - `state`：`$XDG_STATE_HOME/opencode`，默认 `~/.local/state/opencode`
- **全局配置目录覆盖**（`/home/node/ws/opencode/packages/util/src/global.ts:L77-L80`）：
  - `OPENCODE_CONFIG_DIR` 若设置，直接替换默认 `Path.config`（即 `$XDG_CONFIG_HOME/opencode`）：
    ```ts
    Effect.suspend(() => acquire({ config: process.env.OPENCODE_CONFIG_DIR ?? Path.config }))
    ```
  - 解析优先级：**`OPENCODE_CONFIG_DIR` > `$XDG_CONFIG_HOME/opencode` > `~/.config/opencode`**。
- **任意配置目录内扫描的文件名**（`/home/node/ws/opencode/packages/core/src/config/discovery.ts:L13`）：
  - `export const names = ["opencode.json", "opencode.jsonc"]`
- **系统 / 托管配置路径**：
  - 系统目录（`/home/node/ws/opencode/packages/core/src/config/discovery.ts:L29-L33`）：
    - macOS：`/Library/Application Support/opencode`
    - Windows：`%ProgramData%\opencode`（默认 `C:\ProgramData\opencode`）
    - Linux / 其他：`/etc/opencode`
  - macOS MDM 托管配置（`/home/node/ws/opencode/packages/core/src/config/discovery.ts:L36-L41,L141-L147`；`/home/node/ws/opencode/packages/core/src/config.ts:L277-L300`）：
    1. `/Library/Managed Preferences/<username>/ai.opencode.managed.plist`
    2. `/Library/Managed Preferences/ai.opencode.managed.plist`（首个存在者生效，经 `plutil -convert json -o -` 转换）
- **项目级向上遍历**（`/home/node/ws/opencode/packages/core/src/config/discovery.ts:L89-L93,L133-L137`；`/home/node/ws/opencode/packages/util/src/fs-util.ts:L149-L172`）：
  - 从当前工作目录一路向上遍历至文件系统根目录（**不会在 git root 停止**），排除全局目录和系统目录自身。
  - 每个祖先目录依次检查：`opencode.json`、`opencode.jsonc`，以及 `.opencode/` 子目录下的 `opencode.json`、`opencode.jsonc`。
- **项目个人 overlay**（需启用 `project_overlay` 特性开关）：`<global.config>/project/<project.id>/opencode.json(c)`（`discovery.ts:L61-L68`；`config.ts:L411-L420`）。

### 1.2 环境变量

| 环境变量 | 作用 | 源码依据 |
|---|---|---|
| `OPENCODE_CONFIG_DIR` | 替换全局配置目录（替代 `$XDG_CONFIG_HOME/opencode`） | `packages/util/src/global.ts:L79`、`packages/cli/src/server-process.ts:L39,L123`、`packages/server/src/routes.ts:L195` |
| `XDG_CONFIG_HOME` | 默认全局配置根目录（`$XDG_CONFIG_HOME/opencode`） | `packages/util/src/global-roots.ts:L7,L15` |
| `XDG_DATA_HOME` | SQLite 凭据库 `opencode.db` 所在根目录 | `packages/util/src/global-roots.ts:L5,L13` |
| `OPENCODE_CONFIG` | 指向单个显式配置文件（叠加层，不替代全局目录） | `packages/cli/src/server-process.ts:L132`、`packages/core/src/config/discovery.ts:L153` |
| `OPENCODE_CONFIG_CONTENT` | 内联 JSON/JSONC 配置字符串（高优先级叠加层） | `packages/cli/src/server-process.ts:L133`、`packages/core/src/config.ts:L324-L337` |
| `OPENCODE_CONFIG_PROJECT_DISABLE` / `OPENCODE_DISABLE_PROJECT_CONFIG` | 真值时禁用项目级配置向上遍历（前者优先通过 `??` 检查） | `packages/cli/src/server-process.ts:L124-L126`、`packages/core/src/config/discovery.ts:L90` |
| `OPENCODE_FILEWATCHER_DISABLE` / `OPENCODE_DISABLE_FILEWATCHER` | 真值时关闭文件监听（禁用自动热重载） | `packages/cli/src/server-process.ts:L145` |
| `OPENCODE_DB` / `OPENCODE_DISABLE_CHANNEL_DB` | 覆盖 `opencode.db` 路径/文件名 | `packages/cli/src/database-path.ts:L4-L13` |
| `OPENCODE_FLAGS` | 逗号分隔的特性开关（如 `project_overlay`） | `packages/core/src/flag/resolve.ts:L14-L18` |

> 注：配置文件文本内支持 `{env:VAR}` / `{file:path}` 替换（`packages/core/src/config/variable.ts:L27-L96`），`settings.baseURL` 还支持运行时 `${VAR}` 插值（`packages/core/src/model-resolver.ts:L428-L443`）。

### 1.3 命令行参数

- **无覆盖配置路径或配置目录的 CLI 参数**（全部通过环境变量控制）。
- 模型选择参数（`/home/node/ws/opencode/packages/cli/src/commands/commands.ts`）：
  - `opencode run -m / --model <provider/model#variant>`（`L445-L449`）
  - `opencode mini -m / --model <provider/model>`（`L409-L413`）
- 调试与重载命令：`opencode debug config`（`L153`）、`opencode debug paths [name]`（`L164-L185`）、`opencode reload`（`L563-L566`；`packages/cli/src/commands/handlers/reload.ts:L9-L19`）。

### 1.4 完整优先级与合并规则

#### 配置层顺序（从低到高，后者覆盖前者）
定义于 `/home/node/ws/opencode/packages/core/src/config.ts:L399-L422`：
1. `managedPolicies`（从系统目录与 MDM 拆出的策略层；策略按最先匹配生效）
2. `integrated`（集成插件贡献的配置）
3. `wellknownDocuments`（远端 `.well-known` 配置）
4. `globalSupplementary`：**全局目录**（`$OPENCODE_CONFIG_DIR` 或 `$XDG_CONFIG_HOME/opencode` 或 `~/.config/opencode`）下的 `opencode.json` → `opencode.jsonc`
5. `explicit`：**`OPENCODE_CONFIG`** 指向的单个配置文件
6. `direct`：从根目录到 `cwd` 的祖先目录 `opencode.json` → `opencode.jsonc`（越靠近 `cwd` 优先级越高）
7. `projectSupplementary`：从根目录到 `cwd` 的祖先 `.opencode/` 目录下的 `opencode.json` → `opencode.jsonc`
8. `overlay`（可选，仅启用 `project_overlay` 时）：`<global.config>/project/<project.id>/`
9. `content`：**`OPENCODE_CONFIG_CONTENT`** 内联 JSON/JSONC
10. `managedSettings`：系统目录（`/etc/opencode` 等）非策略配置 → macOS MDM plist（最高）

#### `.json` 与 `.jsonc` 优先级
- 在**每一层目录**内，`opencode.json` 先加载，`opencode.jsonc` 后加载，因此 **`opencode.jsonc` 覆盖 `opencode.json`**（`config.ts:L302-L309`；`discovery.ts:L93,L154`）。
- OpenCode 自身更新全局配置（`Config.update`，`config.ts:L537-L539`）时：若两者都存在或都不存在则写入 `opencode.jsonc`，仅存在 `opencode.json` 时写入 `opencode.json`。

#### 合并语义与 Schema
- **顶层标量**（如 `model`）：最后一层胜出（`Config.latest`，`config.ts:L33-L36`；`packages/core/src/config/plugin/provider.ts:L93`）。
- **`providers` 跨层合并**（`overlayProvider`，`provider.ts:L59-L84,L146-L150,L179-L205`；`packages/core/src/aisdk-native.ts:L28-L66`）：
  - `settings`、`body`：深度合并；`headers`：大小写不敏感合并；`models`：按模型 ID 叠加覆盖。
  - 若 `providers.<id>.settings.baseURL` 被设置，会清除该 provider 目录中原有模型级 `baseURL`（`provider.ts:L77-L82`）。
- **Schema（v2 原生）**：顶层键为复数 `providers`（`packages/schema/src/config.ts:L119`），含 `package`、`settings`（含 `baseURL`/`apiKey`）、`models`（含 `modelID`/`capabilities`/`limit` 等，`packages/schema/src/config/provider.ts:L10-L26,L113-L122`）。旧版 v1 `provider`（单数，`npm`/`options`）仍会被自动迁移，但同文档并存时 `providers` 胜出（`packages/core/src/config/normalize.ts:L180-L189,L609-L637`）。

#### 凭据（API Key）优先级（高 → 低）
1. **SQLite DB 已存凭据**（`$XDG_DATA_HOME/opencode/opencode.db` `credential` 表；旧 `auth.json` 仅由 DB migration 一次性导入，不再实时读取）（`packages/core/src/credential.ts:L85-L116`；`packages/core/src/database/migration/20260805200742_import_legacy_credentials.ts:L34-L89`）
2. **环境变量**（`providers.<id>.env` 或内置集成声明的环境变量）（`packages/core/src/integration.ts:L384-L398,L711-L730`）
3. **配置 `settings.apiKey`**（仅在无激活的 DB 凭据和 env 连接时生效；若存在 DB/env 凭据，会剥离并覆盖 `settings.apiKey`）（`packages/core/src/model-resolver.ts:L237-L243,L337-L343`）

### 1.5 生效方式

- 默认**自动热重载**：`Config.layer` 监听所有发现的配置目录、直接 `opencode.json(c)` 文件、`OPENCODE_CONFIG` 及 `{file:...}` 引用文件，防抖 100ms 后触发 `config.updated`，`ConfigProviderPlugin` 自动执行 `integration.reload()` + `provider.reload()`（`config.ts:L430-L487`；`packages/core/src/config/watch.ts:L15-L73`；`packages/core/src/config/plugin/provider.ts:L21-L25`）。
- 例外：若设置了 `OPENCODE_FILEWATCHER_DISABLE` / `OPENCODE_DISABLE_FILEWATCHER`，需运行 `opencode reload`；更改 `OPENCODE_CONFIG_DIR` / `OPENCODE_CONFIG` / `OPENCODE_CONFIG_CONTENT` 环境变量需重启进程。

### 1.6 对 `agent-0key` 的开发与 `doctor` 要求

- **写入目标**：
  1. 解析全局目录：`OPENCODE_CONFIG_DIR` > `$XDG_CONFIG_HOME/opencode` > `~/.config/opencode`。
  2. 目标文件选择与 OpenCode `Config.update` 保持一致：若目录下同时存在 `opencode.json` 和 `opencode.jsonc`（或都不存在），写 `opencode.jsonc`；若仅存在 `opencode.json`，写 `opencode.json`。
  3. 仅增删 `providers.0key` 与顶层 `model`（若用户选择默认模型），保留其余条目与 JSONC 注释。
- **`doctor` 检测项**：
  - `OPENCODE_CONFIG_DIR` 是否指向非默认目录；
  - `OPENCODE_CONFIG`、`OPENCODE_CONFIG_CONTENT` 是否存在且覆盖了 `providers.0key` 或 `model`；
  - 系统托管目录（`/etc/opencode`、macOS `/Library/Application Support/opencode` + MDM plist、Windows `%ProgramData%\opencode`）是否覆盖；
  - 当前/祖先目录的 `opencode.json(c)` 与 `.opencode/opencode.json(c)` 是否覆盖（除非 `OPENCODE_CONFIG_PROJECT_DISABLE` / `OPENCODE_DISABLE_PROJECT_CONFIG` 为真）；
  - `$XDG_DATA_HOME/opencode/opencode.db` 中是否存在 `0key` 的旧凭据（会盖过 `settings.apiKey`）。

---

## 2. Claude Code

> 说明：工作区无 Claude Code 官方源码。以下依据 `/home/node/ws/magpie`（针对 Claude Code 2.1.282–2.1.318 实测）与 `/home/node/ws/cc-switch` 的源码，并结合官方行为说明标注边界项。

### 2.1 默认配置路径与目录解析

- **用户配置目录**：
  - 优先级：**`CLAUDE_CONFIG_DIR`（非空且为绝对路径） > `~/.claude`**（`/home/node/ws/magpie/internal/appdir/claude.go:L8-L29`；相对路径视为未设置）。
  - 注：`cc-switch` 主配置路径默认 `~/.claude`，不自动读 `CLAUDE_CONFIG_DIR` 环境变量，仅在多账号启动子进程时注入该变量（`/home/node/ws/cc-switch/src-tauri/src/config.rs:L91-L97`；`src-tauri/src/commands/terminal_launch.rs:L651-L667`）。
- **用户配置文件**：`<claudeDir>/settings.json`（权限建议 `0600`；若 `settings.json` 不存在且存在旧版 `claude.json`，`cc-switch` 兼容读取后者，新建一律用 `settings.json`）（`magpie/internal/agent/claude.go:L784-L785`；`cc-switch/src-tauri/src/config.rs:L297-L311`；`cc-switch/src-tauri/src/services/provider/claude_direct.rs:L33-L36`）。
- **全局状态文件**（`.claude.json`）：默认 `~/.claude.json`；当设置了 `CLAUDE_CONFIG_DIR` 时移至 `$CLAUDE_CONFIG_DIR/.claude.json`（兼容旧 `<dir>/.config.json`）（`magpie/internal/agent/claude.go:L215-L227`；`cc-switch/src-tauri/src/config.rs:L265-L295`；`cc-switch/src-tauri/src/services/plugin_manager/mod.rs:L260`）。
- **项目级配置**：`<project>/.claude/settings.json`（团队共享）与 `<project>/.claude/settings.local.json`（本地私有）（`magpie/internal/library/claude_native_overlap.go:L24-L28,L56-L71`）。
- **企业托管配置**（`managed-settings.json`，`magpie/internal/agent/claude.go:L178-L186,L3508-L3518`）：
  - macOS：`/Library/Application Support/ClaudeCode/managed-settings.json`（及 MDM）
  - Linux / WSL：`/etc/claude-code/managed-settings.json`
  - Windows：`C:\ProgramData\ClaudeCode\managed-settings.json`（及注册表/Program Files 策略）

### 2.2 环境变量

- **目录**：`CLAUDE_CONFIG_DIR`（必须作为进程启动前的真实环境变量传入，不能写在 `settings.json` 里）。
- **连接与鉴权**：`ANTHROPIC_BASE_URL`（不带 `/v1`）、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_API_KEY`、`CLAUDE_CODE_API_KEY_HELPER_TTL_MS`、`CLAUDE_CODE_OAUTH_TOKEN`（`magpie/internal/agent/claude.go:L26-L39,L841-L856`；`cc-switch/src-tauri/src/live/floor.rs:L28-L43`；`magpie/internal/provider/claude_token_env.go:L3-L11`）。
- **模型选择**：`ANTHROPIC_MODEL`（**高于** `settings.json` 顶层 `model`）、`ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU,FABLE}_MODEL`、`ANTHROPIC_SMALL_FAST_MODEL`、`CLAUDE_CODE_SUBAGENT_MODEL`、`CLAUDE_CODE_AUTO_MODE_MODEL`（`magpie/internal/agent/claude.go:L31-L82,L827-L830,L2328-L2334`）。
- **云厂商直连开关（任一为真时绕过 `ANTHROPIC_BASE_URL`）**：`CLAUDE_CODE_USE_BEDROCK`、`CLAUDE_CODE_USE_VERTEX`、`CLAUDE_CODE_USE_FOUNDRY`、`CLAUDE_CODE_USE_ANTHROPIC_AWS`、`CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD`、`CLAUDE_CODE_USE_MANTLE`（真值：`1`/`true`/`yes`/`on`）（`magpie/internal/agentenv/agentenv.go:L204-L214`；`magpie/internal/agent/claude.go:L98-L122`；`cc-switch/src-tauri/src/live/floor.rs:L18-L26`）。

### 2.3 命令行参数

- `--settings <file>`：叠加在用户 `settings.json` 之上，其 `env` 与顶层字段逐键覆盖用户 `settings.json` 与 shell 环境变量；未声明的键继续继承（`magpie/internal/agent/claude_launch.go:L13-L25,L49-L55`；`cc-switch/src-tauri/src/services/provider/claude_editor.rs:L143-L146`）。会话内 `/model` 仍写回用户 `~/.claude/settings.json`（`claude_launch.go:L127-L134`）。
- `--model <model>`：覆盖会话默认模型（`magpie/internal/cli/start_cli.go:L110-L114`）。
- `--setting-sources <sources>`：限制加载的设置源（如 `--setting-sources ""` 忽略所有用户/项目设置文件；`claude auth status` 不支持该参数）（`cc-switch/src-tauri/src/services/claude_account/usage.rs:L131-L145`；`magpie/internal/provider/claude_token_env.go:L14-L16`；`magpie/internal/provider/account.go:L998-L1001`）。

### 2.4 完整优先级与合并规则

1. **Managed settings**（`managed-settings.json` / MDM）— 最高，不可被任何文件或 CLI 覆盖（`magpie/internal/agent/claude.go:L162-L198`）。
2. **CLI 参数**（`--settings <file>`、`--model`）（`claude_launch.go:L18-L23`）。
3. **项目本地设置**（`<project>/.claude/settings.local.json`）> **项目共享设置**（`<project>/.claude/settings.json`）> **用户设置**（`$CLAUDE_CONFIG_DIR/settings.json` 或 `~/.claude/settings.json`）（`magpie/internal/library/claude_native_overlap.go:L24-L28,L56-L71`）。
4. **`env` 合并与 shell 环境变量的关系**：
   - Claude Code 按 `managed-settings.json` > 用户 `settings.json` > `.claude.json` > 进程/shell 环境的顺序通过 `Object.assign(process.env, env)` 写入（`magpie/internal/agent/claude.go:L135-L138,L162-L176`；`cc-switch/src-tauri/src/live/project/claude.rs:L116-L118`）。
   - **关键推论**：
     - 若 `settings.json` 的 `env` 中**写了** `ANTHROPIC_BASE_URL`，它会覆盖 shell 中的 `ANTHROPIC_BASE_URL`；
     - 若 `settings.json` 写了顶层 `model` 但**没写** `env.ANTHROPIC_MODEL`，而 shell 中存在 `ANTHROPIC_MODEL`，则 shell 的 `ANTHROPIC_MODEL` 仍然生效并覆盖顶层 `model`（`magpie/internal/agent/claude.go:L31-L33,L2328-L2330`）。
- **需对照官方文档确认的边界项**：
  - `apiKeyHelper` 与 `env.ANTHROPIC_API_KEY`、`env.ANTHROPIC_AUTH_TOKEN`、`claude.ai` OAuth 同时存在时的精确鉴权优先级及请求头（`x-api-key` vs `Authorization: Bearer`）；
  - 用户级 `~/.claude/settings.local.json` 是否被读取（`magpie` 和 `cc-switch` 均未涉及）；
  - `--setting-sources` 是否影响 `--settings` 或 `managed-settings.json`。

### 2.5 生效方式

- **仅 `env` 支持热重载，且有“删除不清理”陷阱**（实测 Claude Code 2.1.318，`cc-switch/src-tauri/src/live/project/claude.rs:L116-L148`；`claude_direct.rs:L139-L140`）：
  - 运行中的 Claude Code 监听 `settings.json`（等待 1s 写稳定，每 500ms 轮询），以 `Object.assign(process.env, env)` 增量合并。
  - 新增或修改 `env` 键在下一次请求生效；但直接**删除**某个 `env` 键不会清除已运行进程的 `process.env`（`cc-switch` 通过短暂写入 `""` 墓碑值再清理来规避）。
- **非 `env` 字段（如 `apiKeyHelper`、顶层 `model`）在启动时读取**（`magpie/internal/agent/claude.go:L1893-L1895`），首次写入或变更 `apiKeyHelper` / `model` 建议提示用户重启或重新执行 `/model`。

### 2.6 对 `agent-0key` 的开发与 `doctor` 要求

- **写入目标**：`$CLAUDE_CONFIG_DIR/settings.json`（需检查非空且绝对路径）或 `~/.claude/settings.json`，写 `env.ANTHROPIC_BASE_URL`（不带 `/v1`）、顶层 `apiKeyHelper`、顶层 `model`（不写 `env.ANTHROPIC_MODEL`，并清理旧 `env.ANTHROPIC_MODEL` 以免阻塞 `/model`）、可选 `env.ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL`。
- **`doctor` 检测项**：
  - `CLAUDE_CONFIG_DIR` 是否指向非默认目录（或为非法相对路径）；
  - shell 中是否存在 `ANTHROPIC_MODEL`、`ANTHROPIC_API_KEY`、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_BASE_URL` 或任意 `CLAUDE_CODE_USE_*` 云直连开关；
  - `managed-settings.json` 是否存在冲突策略；
  - 当前目录是否存在 `.claude/settings.json` / `.claude/settings.local.json` 覆盖。

---

## 3. Codex

源码仓库：`/home/node/ws/codex`（Rust 实现位于 `codex-rs/`）

### 3.1 默认配置路径与目录解析

- **`CODEX_HOME` 解析**（`/home/node/ws/codex/codex-rs/utils/home-dir/src/lib.rs:L13-L63`）：
  - 若 `CODEX_HOME` 环境变量非空：**必须已存在且为目录**（否则直接报错退出），并做 `canonicalize`。
  - 否则默认 `~/.codex`（不强制要求已存在）。
- **用户配置**：
  - 基础配置：`${CODEX_HOME}/config.toml`（`codex-rs/config/src/lib.rs:L61`；`codex-rs/config/src/loader/mod.rs:L335-L344`）。
  - Profile-v2 叠加文件（仅当传入 `-p`/`--profile <name>`）：`${CODEX_HOME}/<name>.config.toml`（`codex-rs/protocol/src/config_types.rs:L128`；`loader/mod.rs:L332-L380`）。
  - **注意**：`config.toml` 中旧版 `profile = "..."` 与 `[profiles.<name>]` 已被废弃并直接报错拒绝（`codex-rs/core/src/config/mod.rs:L3715-L3722`；`loader/mod.rs:L345-L366`）。
- **系统 / 托管配置**：
  - 系统配置：Unix `/etc/codex/config.toml`；Windows `%ProgramData%\OpenAI\Codex\config.toml`（`loader/mod.rs:L122-L126,L864-L893`）。
  - 管理员约束（`requirements.toml`）：Unix `/etc/codex/requirements.toml`；Windows 注册表 `HKLM\SOFTWARE\Policies\OpenAI\Codex\RequirementsPath` 或 `%ProgramData%\OpenAI\Codex\requirements.toml`（`loader/mod.rs:L809-L812,L895-L909`）。
  - 旧版托管配置：Unix `/etc/codex/managed_config.toml`；macOS MDM（`codex-rs/config/src/loader/layer_io.rs:L21-L22,L122-L132,L223-L234`）。
  - 云托管配置包（EnterpriseManaged，`loader/mod.rs:L251-L269`）；内置默认 `defaults.toml`（`loader/mod.rs:L225-L240`）。
- **项目级配置**：从仓库/项目根到 `cwd` 发现 `.codex/config.toml`（`loader/mod.rs:L171-L173,L451-L481`）。
  - **信任门控**：仅当项目在 `[projects."<path>"].trust_level = "trusted"` 时生效（`loader/mod.rs:L1187-L1236`）。
  - **安全黑名单**：即使在受信任项目中，`PROJECT_LOCAL_CONFIG_DENYLIST` 也会强制移除 `model_provider`、`model_providers`、`openai_base_url`、`chatgpt_base_url`、`profile`、`profiles`、`notify`、`otel` 等键（`loader/mod.rs:L132-L145,L1398-L1402`）。
- **凭据文件**：`${CODEX_HOME}/auth.json`（`codex-rs/login/src/auth/storage.rs:L51,L167-L169`）。

### 3.2 环境变量

| 环境变量 | 作用 | 源码依据 |
|---|---|---|
| `CODEX_HOME` | 覆盖 `~/.codex`（非空时必须为已存在的目录） | `codex-rs/utils/home-dir/src/lib.rs:L13-L51` |
| `CODEX_API_KEY` | 内置 OpenAI 鉴权最高优先，但**仅当 `enable_codex_api_key_env == true`**（`codex exec`/`doctor`/`mcp`/`plugin` 开启；交互 TUI 与默认 `app-server` 关闭） | `codex-rs/login/src/auth/manager.rs:L1063,L1634-L1640`；`exec/src/lib.rs:L818`；`tui/src/lib.rs:L697,L1137` |
| `CODEX_ACCESS_TOKEN` | Personal Access Token / Agent Identity JWT | `codex-rs/login/src/auth/manager.rs:L1675-L1708` |
| `OPENAI_API_KEY` | **不会**自动作为内置 OpenAI 凭据加载；仅当自定义 provider 显式配置 `env_key = "OPENAI_API_KEY"` 或 TUI 首次引导预填时使用 | `login/src/auth/manager.rs:L1062,L1067`；`model-provider-info/src/lib.rs:L544-L560` |
| `OPENAI_BASE_URL` | **配置加载器完全不读取**；修改内置 OpenAI 地址只能用 `config.toml` / `-c` 的 `openai_base_url` | `core/src/config/mod.rs:L4272-L4278` |
| `CODEX_OSS_BASE_URL` / `CODEX_OSS_PORT` | 覆盖内置 `ollama` / `lmstudio` 默认端口与地址 | `model-provider-info/src/lib.rs:L931-L948` |
| `<provider.env_key>` / `<provider.env_http_headers>` | 自定义 provider 声明的动态环境变量 | `model-provider-info/src/lib.rs:L475-L485,L544-L560` |

### 3.3 命令行参数

- 全局覆盖（`codex-rs/utils/cli/src/config_override.rs:L20-L34,L55-L58,L93-L100`）：
  - `-c, --config <key=value>`（可重复，全局）：点分路径 TOML 覆盖，写入 `SessionFlags` 层；子命令 `-c` 覆盖根命令 `-c`。
  - `--enable <FEATURE>` / `--disable <FEATURE>`：展开为 `-c features.<name>=true|false`（`codex-rs/cli/src/config_override_args.rs:L51-L55`）。
- 共享参数（`codex-rs/utils/cli/src/shared_options.rs:L10-L77`）：
  - `-m, --model <MODEL>`：写入 `ConfigOverrides.model`
  - `-p, --profile <NAME>`：加载 `${CODEX_HOME}/<name>.config.toml`
  - `--oss` / `--local-provider <lmstudio|ollama>`：写入 `ConfigOverrides.model_provider`
  - `-s, --sandbox`、`-C, --cd`、`--add-dir` 等

### 3.4 完整优先级与合并规则

#### TOML 配置层（从低到高，递归表合并，标量/数组整块替换）
定义于 `/home/node/ws/codex/codex-rs/config/src/config_layer_source.rs:L80-L98` 与 `codex-rs/config/src/merge.rs:L57-L168`：
1. `PackagedDefaults`（`-10`）：内置 `defaults.toml`
2. `Mdm`（`0`）：macOS MDM 托管偏好
3. `System`（`10`）：`/etc/codex/config.toml`（Windows `%ProgramData%\OpenAI\Codex\config.toml`）
4. `EnterpriseManaged`（`15`）：云托管配置包
5. `User` base（`20`）：`${CODEX_HOME}/config.toml`
6. `User` profile（`21`）：`${CODEX_HOME}/<name>.config.toml`（传入 `-p` 时）
7. `Project`（`25`）：受信任 `.codex/config.toml`（根 → `cwd`，敏感键已剥离）
8. `SessionFlags`（`30`）：`-c`/`--config`、`--enable`/`--disable`
9. `LegacyManagedConfigTomlFromFile`（`40`）：`/etc/codex/managed_config.toml`
10. `LegacyManagedConfigTomlFromMdm`（`50`）：MDM 旧版托管配置

在此之上再叠加专用 CLI 参数与管理员约束（`codex-rs/core/src/config/mod.rs:L4285-L4288,L4438`；`codex-rs/config/src/loader/managed_requirements.rs:L259-L267`）：
- `model_provider`：`requirements.model_provider` > `ConfigOverrides.model_provider`（`--oss`/`--local-provider`） > 合并后 `ConfigToml.model_provider`（含 `-c`） > 默认 `"openai"`
- `model`：`ConfigOverrides.model`（`-m`/`--model`） > 合并后 `ConfigToml.model`（含 `-c model=...`）

#### `[model_providers.<id>]` Schema 与保留 ID
- Schema（`codex-rs/model-provider-info/src/lib.rs:L150-L244`；`codex-rs/protocol/src/config_types.rs:L583-L604`）：
  - `wire_api`：**仅支持 `"responses"`**，`"chat"` 已移除并报错（`L113,L118-L147`）。
  - `model_catalog_url`：位于 **`[model_providers.<id>]` 内部**（自定义 provider 不受 `openai` 的 HTTPS + ChatGPT 域名限制，`L158-L170,L835-L854`）。顶层另有 `model_catalog_json` 用于指定本地 JSON 文件路径（`codex-rs/config/src/config_toml.rs:L422`）。
  - `[model_providers.<id>.auth]`：`command: String`、`args: Vec<String>`、`timeout_ms`（默认 5000）、`refresh_interval_ms`（默认 300000，0 表示仅 401 时重跑）、`cwd`（默认 `"."`）。与 `env_key`、`experimental_bearer_token`、`requires_openai_auth = true`、`aws` **互斥**（`model-provider-info/src/lib.rs:L390-L409,L431-L457`）。
- **内置 / 保留 Provider ID**（`model-provider-info/src/lib.rs:L790-L887`）：
  - `openai`（仅允许配 `model_catalog_url` 且限 HTTPS ChatGPT 域名）
  - `ollama`、`lmstudio`（使用 `entry().or_insert()`，用户定义会被静默忽略）
  - `ollama-chat`（直接报错拒绝，`L114-L115`；`core/src/config/mod.rs:L4292-L4294`）
  - `amazon-bedrock`、`amazon-bedrock-runtime`、`gcp`（仅允许覆写有限字段）

#### 凭据优先级（`codex-rs/model-provider/src/auth.rs:L326-L378,L448-L460`）
1. `provider.env_key` 指定的环境变量（配置了但缺失/为空直接报错）
2. `provider.experimental_bearer_token`
3. `provider.auth`（`auth.command` 外部命令）
4. 若 `!requires_openai_auth && auth.is_none()`：无鉴权头
5. 若 `requires_openai_auth == true`：走 `AuthManager::load_auth`（`CODEX_API_KEY`[仅部分子命令] > 内存凭据 > `CODEX_ACCESS_TOKEN` > `auth.json`/keyring，`codex-rs/login/src/auth/manager.rs:L1619-L1740`）

### 3.5 生效方式

- **需重启或新开会话**：无 `config.toml` 自动文件监听；运行时刷新 `Config::resolve_runtime_refresh` 仅更新 MCP/插件，刻意保留当前会话的 `model`、`model_provider`、`model_providers`、`openai_base_url`（`codex-rs/core/src/config/runtime_refresh.rs:L40-L229`）。
- `auth.command` 按 `refresh_interval_ms`（默认 5 分钟）缓存 token，遇 401 自动重新执行。

### 3.6 对 `agent-0key` 的开发与 `doctor` 要求

- **写入目标**：`${CODEX_HOME}/config.toml`（默认 `~/.codex/config.toml`），写入 `model_provider = "0key"`、`[model_providers.0key]`（`name`、`base_url`、`wire_api = "responses"`、`model_catalog_url`）以及 `[model_providers.0key.auth]`（`command = "agent-0key"`、`args = ["token", "codex"]`）。
- **`doctor` 检测项**：
  - `CODEX_HOME` 是否指向非默认目录，或目录不存在（会导致 Codex 启动报错）；
  - `/etc/codex/requirements.toml`、`/etc/codex/managed_config.toml` 或 MDM 是否锁定了 `model_provider`；
  - 若使用 `0key` 自定义 provider，确保未同时在 `[model_providers.0key]` 里残留 `env_key` / `experimental_bearer_token` / `requires_openai_auth = true`（会触发互斥校验失败）。

---

## 4. pi

源码仓库：`/home/node/ws/pi`

### 4.1 默认配置路径与目录解析

- **Agent 配置目录**（`/home/node/ws/pi/packages/coding-agent/src/config.ts:L604-L611,L637-L652`）：
  - 解析顺序：**CLI `--agent-dir <dir>` > `PI_CODING_AGENT_DIR` > `~/.pi/agent`**。
  - `--agent-dir` 在 `main()` 最开始由 `applyAgentDirArg()` 解析（多次传入取最后一个，遇 `--` 停止），并将绝对路径写回 `process.env.PI_CODING_AGENT_DIR`（`/home/node/ws/pi/packages/coding-agent/src/cli/agent-dir-arg.ts:L19-L44`；`src/main.ts:L610-L615`）。
- **全局文件**（`config.ts:L655-L697`）：
  - `<agentDir>/models.json`（自定义 provider 与模型）
  - `<agentDir>/settings.json`（默认模型、`enabledModels` 等设置）
  - `<agentDir>/auth.json`（已存凭据）
  - `<agentDir>/models-store.json`（目录缓存，`src/core/model-runtime.ts:L226`）
- **项目级配置**：`<cwd>/.pi/settings.json`（仅当 `projectTrusted === true` 时加载，`src/core/settings-manager.ts:L192-L197,L320-L323,L368-L371`）。

### 4.2 环境变量

- `PI_CODING_AGENT_DIR`：覆盖默认 `~/.pi/agent`（支持 `~` 展开，`config.ts:L637-L643`）。
- `PI_CODING_AGENT_SESSION_DIR`：覆盖会话目录（`--session-dir` > `PI_CODING_AGENT_SESSION_DIR` > `settings.json` `sessionDir`，`main.ts:L746-L750`）。
- `PI_OFFLINE`：`1`/`true`/`yes` 时禁用启动期联网刷新（`main.ts:L105-L108,L623-L627`）。
- 各内置供应商 API Key 环境变量（`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_API_KEY`、`OPENAI_API_KEY`、`DEEPSEEK_API_KEY` 等，`src/cli/args.ts:L469-L514`）。

### 4.3 命令行参数

- `--agent-dir <dir>`：覆盖配置目录（`cli/agent-dir-arg.ts:L19-L44`；`cli/args.ts:L364`）。
- `--provider <name>`（需配合 `--model`）、`--model <pattern>`（支持 `provider/id[:thinking]`）（`cli/args.ts:L159-L162`；`main.ts:L511-L516`）。
- `--api-key <key>`：非持久化运行时 API Key 覆盖（需配合 `--model`/`--models`，`cli/args.ts:L163-L164`；`main.ts:L913-L922`）。
- `--models <patterns>`：逗号分隔的模型范围，覆盖 `settings.json` `enabledModels`（`cli/args.ts:L186-L190`；`main.ts:L890`）。

### 4.4 完整优先级与合并规则

#### `settings.json` 合并与初始模型选择
- **格式**：严格 JSON，**不支持注释**（`settings-manager.ts:L382`）。
- **合并顺序**（低 → 高，`settings-manager.ts:L144-L149,L308,L541-L547`）：内置默认 < 全局 `<agentDir>/settings.json` < 受信任项目 `<cwd>/.pi/settings.json` < CLI 参数覆盖。
- **初始模型选择优先级**（高 → 低，`main.ts:L517-L562`；`src/core/sdk.ts:L214-L251`；`src/core/model-resolver.ts:L536-L603`）：
  1. CLI `--model`（配合可选 `--provider`）
  2. 范围过滤（CLI `--models` > `settings.json` `enabledModels`；新会话优先在范围内取 `defaultProvider`/`defaultModel`，否则取范围第一项）
  3. 恢复已有会话分支的模型
  4. `settings.json` `defaultProvider` + `defaultModel`（需已配置鉴权）
  5. 内置 provider 默认模型 / 可用模型首项

#### `models.json` 注释与合成顺序
- **格式**：支持 `//` 单行注释与尾随逗号，**不支持 `/* ... */` 块注释**（`src/core/model-config.ts:L185`；`src/utils/json.ts:L1-L6`）。
- **同 provider 合成顺序**（低 → 高，`src/core/provider-composer.ts:L304-L358,L560-L582`）：
  1. 内置 provider（或原生扩展 provider）
  2. `models.json` provider 级 `baseUrl` / `compat`
  3. `models.json` `models[]`（按 `id` 覆盖或追加；支持模型级 `baseUrl`、`api`、`contextWindow`[默认 `128000`]、`maxTokens`[默认 `16384`]、`reasoning`[默认 `false`]、`input`[默认 `["text"]`]，`model-config.ts:L49-L70`；`provider-composer.ts:L214-L253`）
  4. 扩展 `registerProvider()` 叠加层
  5. `models.json` `modelOverrides[model.id]`（最高）

#### 凭据（API Key）优先级（高 → 低）
1. 请求级 `options.apiKey`（`/home/node/ws/pi/packages/ai/src/auth/resolve.ts:L56-L68`）
2. CLI `--api-key <key>`（运行时内存覆盖，原样使用不做 `$NAME`/`!cmd` 展开，`main.ts:L913-L922`；`src/core/runtime-credentials.ts:L14-L30`）
3. `auth.json` 已存凭据（**存在即独占该 provider**，即使解析/刷新失败也不会回退到 `models.json` 或环境变量，`resolve.ts:L29-L31,L70-L87`；`src/core/auth-storage.ts:L443-L449`）
4. 扩展 `registerProvider` `apiKey` > **`models.json` `providers.<id>.apiKey`**（`provider-composer.ts:L395-L400,L472-L477`）
5. 环境默认变量（`resolve.ts:L89-L92`；`provider-composer.ts:L478-L480`）

- `$NAME` / `${NAME}` 与 `!command` 解析（`src/core/resolve-config-value.ts:L28-L151,L187-L253`）：
  - `!` 开头执行 shell 命令（10s 超时，`models.json` 使用不缓存的 `resolveConfigValueOrThrow`）；
  - `$VAR` / `${VAR}` 读取环境变量，任一缺失则解析为 `undefined`；`$$` 与 `$!` 转义字面量。

### 4.5 生效方式

- **`models.json`**：打开 `/model`（或 `/model <term>` 未命中缓存时）立即调用 `modelRuntime.refresh()` 重新从磁盘读取 `models.json`（`src/modes/interactive/interactive-mode.ts:L5520-L5575`；`components/model-selector.ts:L162,L188-L228`；`core/model-runtime.ts:L890-L930`）。
- **`auth.json`**：每次读取自动校验文件 revision 并热重载（`auth-storage.ts:L409-L410`）。
- **`settings.json`**：`/reload` 会重载 `settings.json`（不重载 `models.json`），但 `defaultProvider`/`defaultModel`/`enabledModels` 仅影响新会话或重启后的初始模型选择（`src/core/agent-session.ts:L3883-L3925`）。

### 4.6 对 `agent-0key` 的开发与 `doctor` 要求

- **写入目标**：`$PI_CODING_AGENT_DIR`（默认 `~/.pi/agent`）下的 `models.json`（仅增删 `providers.0key`，保留 `//` 注释）与 `settings.json`（严格 JSON，写 `defaultProvider: "0key"`、`defaultModel`）。
- **`doctor` 检测项**：
  - `PI_CODING_AGENT_DIR` 是否指向非默认目录；
  - `auth.json` 中是否存在 `0key` 条目（会彻底盖过 `models.json` 的 `apiKey`）；
  - 全局 `settings.json` 或受信任项目 `<cwd>/.pi/settings.json` 中的 `enabledModels` 是否把 `0key` 模型过滤掉，或项目级 `defaultProvider`/`defaultModel` 覆盖了全局设置；
  - 启动参数是否传入 `--agent-dir`、`--api-key`、`--model`、`--models`。

---

## 5. dsh

源码仓库：`/home/node/ws/dsh`

### 5.1 默认配置路径与目录解析

- **`DSH_HOME` 解析**（`/home/node/ws/dsh/packages/util/home-paths/src/index.ts:L12,L18,L70-L72,L87-L91,L101-L110,L135-L137`）：
  - 优先级：**非空白 `DSH_HOME` 环境变量 > `~/.dsh`**（支持 `~` 展开；无 CLI 参数覆盖 `DSH_HOME`）。
  - 另：`DSH_AGENTS_HOME` > `~/.agents`（`L21,L27,L151-L153`）。
- **Profile 目录与标准 Profile**：
  - 路径：`$DSH_HOME/profiles/<name>`（`/home/node/ws/dsh/packages/boot/app-boot/src/profile.ts:L40,L194-L201`），内含 `package.json`、`cordis.patch.yml`、`cordis.yml`（每次启动重写为空列表 `[]`，`apps/cli/src/profile-boot.ts:L80-L87,L197,L230`）、`pnpm-workspace.yaml`。
  - **全局级 patch**：`$DSH_HOME/cordis.patch.yml`（作用于所有 profile，且优先级**高于**单 profile 的 `cordis.patch.yml`，`apps/cli/src/profile-boot.ts:L72-L74`；`packages/boot/app-boot/src/profile-context.ts:L79`）。
  - **标准 CLI profile 模板**（`packages/util/official-bundles/src/bundles.ts:L10-L26`）：`acp`、`web`、`headless`、`sdk`、`sdk-minimal`。
  - **`desktop` profile**：由 Electron 桌面端独占管理于 `$DSH_HOME/profiles/desktop`（`apps/desktop/src/paths.ts:L17-L21`；`apps/desktop-host/src/index.ts:L55-L60`），`dsh` CLI 显式拒绝 `desktop`（`apps/cli/src/args.ts:L93-L97,L193`）。
- **凭据与旧版设置**：
  - 凭据文件：`$DSH_HOME/.credentials.yaml`（`packages/credentials/credentials-local/src/index.ts:L61,L88-L94`）。
  - 旧版设置：`$DSH_HOME/settings.yaml` → 首次启动导入前先重命名为 `$DSH_HOME/settings.yaml.imported`（`packages/settings/settings/src/index.ts:L243-L246`）。
  - 分层 `.env`：`<cwd>/.env`（project-env）与 `$DSH_HOME/.env`（user-env）（`packages/boot/app-boot/src/index.ts:L261-L282`）。

### 5.2 环境变量

| 环境变量 | 作用 | 源码依据 |
|---|---|---|
| `DSH_HOME` | 覆盖 `~/.dsh`（bootstrap-only，禁止写在任何 `.env` 中） | `packages/util/home-paths/src/index.ts:L18,L107-L108`；`packages/boot/app-boot/src/index.ts:L163,L196-L199` |
| `DSH_AGENTS_HOME` | 覆盖 `~/.agents` | `packages/util/home-paths/src/index.ts:L27,L151-L153` |
| `DSH_PROFILE` / `DSH_PROFILE_DIR` | **非输入变量**，而是 `dsh-shell-env` 注入到模型子 shell 的只读输出变量 | `packages/shell/shell-env/README.md:L12,L32` |
| `DSH_SNAPSHOT` | 设为 `replay` 时改读 `cordis.snapshot.yml` | `packages/boot/app-boot/src/index.ts:L107-L115` |
| `DSH_TELEMETRY_DISABLED` | 任意非空值（含 `0`/`false`）在 patch 栈顶禁用 `session-telemetry-otel` | `packages/boot/app-boot/src/profile-context.ts:L39,L52-L55,L82-L84` |
| 任意 POSIX 标识（如 `ZEROKEY_GATEWAY_KEY`） | 由 `llm-pi-ai` 路由的 `apiKeyEnv` 引用，经 `ctx.credentials` 解析 | `packages/credentials/credentials/src/index.ts:L21,L31-L36`；`packages/llm/llm-pi-ai/src/index.ts:L254-L290` |

### 5.3 命令行参数

解析于 `/home/node/ws/dsh/apps/cli/src/args.ts:L156-L231`：
- `--profile <name>` 或位置简写 `dsh <name>`（必选，无环境变量回退；不可重复指定，`L88-L91,L216-L218`）。
- `--patch <path>`（可重复）：追加高优先级 patch 叠加文件（`L86,L180`）。
- `--from-default-profile <name>`：用官方模板重置自定义 profile 目录（`L179`；`apps/cli/src/profile-boot.ts:L107-L176`）。
- `--dump-config` / `--dump-default-config` / `--dump-config-schema`（互斥，`L125-L145,L181-L183`）。
- **无**覆盖 `DSH_HOME`、模型、供应商或 API Key 的 CLI 参数。

### 5.4 完整优先级与合并规则

#### Patch 栈顺序（低 → 高）
定义于 `/home/node/ws/dsh/packages/boot/app-boot/src/profile-context.ts:L75-L86`：
1. 空根 `cordis.yml`（`[]`）
2. Bundle 层（按 profile `package.json` 的 `dsh.profile.bundles` 顺序）
3. 单 profile 用户 patch：`$DSH_HOME/profiles/<name>/cordis.patch.yml`
4. **全局用户 patch**：`$DSH_HOME/cordis.patch.yml`（**覆盖单 profile patch**！）
5. CLI `--patch <path>`（按参数顺序）
6. `DSH_TELEMETRY_DISABLED` 自动生成的禁用 patch

- **整块替换语义**（`/home/node/ws/dsh/vendor/include/src/patch.ts:L136-L179`）：非 `insert` patch 按 `id` 定位行后，对出现的顶层键（如 `config`）直接 `target[key] = value` **整块替换**，不做深度合并。
- **`ConfigEditor` 行为**（`packages/boot/config-editor/src/index.ts:L45,L180-L236`）：Models 页始终编辑单 profile 的 `cordis.patch.yml`（对 `package.json` 加文件锁）；若更高层（`$DSH_HOME/cordis.patch.yml` 或 `--patch`）覆盖了该行，则拒绝写入。
- **独立 provider 行备选形态**：除在 `id: llm-pi-ai` 行的 `config.providers` 字典里写入外，`llm-pi-ai` 还支持独立行 `@deepseek-ai/dsh-llm-pi-ai/provider`（`packages/llm/llm-pi-ai/src/provider-row.ts:L36-L53`；`src/registry.ts:L107-L122`），同 `llm-pi-ai` 内部按组合列表“后者胜出”。
- **跨 adapter 路由名冲突**：内置 `deepseek-official`、`deepseek-account` 占用同名路由；若 `llm-pi-ai` 与其他 adapter 路由重名，`ctx.llm.registerAdapter` 整批抛出 `DUPLICATE_ADAPTER`（`packages/llm/llm/src/index.ts:L419-L426`；热更新冲突时保留旧路由继续服务，`packages/llm/llm-pi-ai/src/index.ts:L332-L341,L377-L405`）。

#### 凭据解析优先级（高 → 低）
定义于 `/home/node/ws/dsh/packages/credentials/credentials-local/src/index.ts:L638-L646`：
1. **`$DSH_HOME/.credentials.yaml`**（`source: 'file'`）
   - 必须包含 `version: 1` 与 `refs:`（POSIX 标识 → 非空字符串，`L167,L272-L290`）；
   - **严格 POSIX 权限校验**：`mode & 0o077 !== 0` 直接报错拒绝，必须为 `0600`（`L97,L127-L146,L781`）；
   - 若为旧版扁平 `KEY: value` YAML，首次加载自动就地迁移为 `version: 1` + `refs:`（`L245-L269,L809,L827-L846`）。
2. 进程继承环境变量（`source: 'env'`）
3. `<cwd>/.env`（`source: 'project-env'`）
4. `$DSH_HOME/.env`（`source: 'user-env'`）

- 若某路由配置了 `apiKeyEnv` 但上述四层均未解析到值，直接报 `MISSING_CREDENTIAL`，不会回退到 pi-ai 默认环境变量发现（`packages/llm/llm-pi-ai/src/index.ts:L254-L290`）。

### 5.5 生效方式

- **下一次请求生效**：`dsh-hmr` 监听单 profile `cordis.patch.yml`、全局 `$DSH_HOME/cordis.patch.yml`、`--patch` 文件及 `package.json`（`packages/boot/hmr/src/index.ts:L386-L415`；`headless` profile 默认不启用 HMR）；`llm-pi-ai` 的 `config.providers` 为 `.volatile()`（`packages/llm/llm-pi-ai/src/config.ts:L403-L405`），通过 `loader/volatile-update` 原地更新路由表不重启插件（`packages/llm/llm-pi-ai/src/index.ts:L399-L405`）。
- `.credentials.yaml` 默认启用文件监听（100ms 防抖），外部修改即时生效（`credentials-local/src/index.ts:L91-L92,L603-L613`）。

### 5.6 对 `agent-0key` 的开发与 `doctor` 要求

- **写入目标**：
  - 路由配置：`$DSH_HOME/profiles/<profile>/cordis.patch.yml` 中 `id: llm-pi-ai` 行的 `config.providers`（每次写前重读、仅增删 `0key-*` 路由、保留其他非 `0key-*` 路由并整行写回）。
  - 网关密钥：`$DSH_HOME/.credentials.yaml`（`version: 1` + `refs.ZEROKEY_GATEWAY_KEY`，原子写入并强制设置权限 `0600`）。
- **`doctor` 检测项**：
  - `DSH_HOME` 是否指向非默认目录；
  - 全局 `$DSH_HOME/cordis.patch.yml` 是否定义了 `id: llm-pi-ai`（会整块覆盖单 profile 的 `cordis.patch.yml`）；
  - `.credentials.yaml` 权限是否为 `0600`（非 `0600` 会被 dsh 拒读），以及是否缺少 `refs.ZEROKEY_GATEWAY_KEY`；
  - 其他 adapter 是否占用了 `0key-*` 路由名，或 Models 页改动/删除了 `0key-*` 路由；
  - 是否存在尚未导入的旧版 `$DSH_HOME/settings.yaml`。
