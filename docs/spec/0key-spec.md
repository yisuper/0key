# 0key 规格说明

## 1. 背景与目标

用户给 agent（Claude Code、Codex、opencode、pi、dsh）配置 API、切换供应商时，现有方案都有问题：

- **cc-switch**：要手动把 api key、base url 复制粘贴进去。同一网站有多种模型服务时重复劳动多，新用户不知道怎么填，复制粘贴还可能泄漏密钥。
- **magpie**：功能强，但复杂，学习曲线陡。
- **手动编辑配置文件**：容易出错，出错后 agent 无法工作；每次换供应商都要去网站查信息再改文件。

0key 的目标是**简单好用**地管理和使用 LLM api key：

1. 浏览器插件：在主流供应商网站（如 New API）的 Key 列表上加一个“导入 0key”按钮。
2. 一个 standalone binary，同时提供 GUI、TUI、CLI，内置本机网关。

## 2. 总体架构

- 三种界面共用同一份数据、同一套检测逻辑、同一个本机网关。
  - GUI：日常操作、新用户。
  - TUI：SSH 或无桌面环境。
  - CLI：脚本和 agent 调用（如 `0key token codex`）。
- 本机网关默认监听 `127.0.0.1:4100`。
- 两种配置 Agent 的模式：
  - 网关模式（默认）：只连本机网关，由网关转发到真实供应商。真实供应商的 Key 不写进 agent 的配置文件。
  - 直接配置模式（设置页网关关闭时）：直接在agent配置文件中写。
- 数据层次：**供应商 → Key（每个 Key 对应一个分组）→ 模型**。
  - **供应商 Base URL**：统一存去除协议后缀（如 `/v1`、`/v1/messages`、`/v1/chat/completions`、`/v1/responses`）后的基础 URL；一期暂不处理不符合标准协议约定的特殊 URL。
  - **不可变 ID**：`Provider`、`Key`、`AgentConfig` 各自拥有不可变的唯一 ID（如 `prv_xxx`、`key_xxx`、`agt_xxx`），用于日志、备份、密钥引用与跨对象关联；`Name` 保持唯一用于人机交互，改名不会破坏历史记录或引用关系。
  - **结构化模型引用**：Agent 对模型的引用（`DefaultModel`、`Models`、`TierMap`）使用 `{ key_id, model_id }` 结构化引用，而非 `"provider/key/model"` 拼接字符串（避免改名失效和模型 ID 含 `/` 时拆分出错）。
- 协议：Anthropic（A）、Responses（R）、Chat Completions（C）。
- **数据目录**：按 `$ZEROKEY_HOME` > `$XDG_CONFIG_HOME/0key` > 系统默认配置目录（Linux `~/.config/0key`、macOS `~/Library/Application Support/0key`、Windows `%AppData%\0key`）解析，存放 `data.json`、`secrets.json` 与 `backups/`。

## 3. Agent 适配

### 3.1 Agent 发现、添加与实例配置

- **自动扫描**：软件自动扫描本机已安装的 agent，包括不同的配置路径（默认目录、环境变量指定目录等）和多个 Profile（如 Codex 的 `-p` profile、dsh 的 `profiles/<profile>`）。
  - **配置目录移动**：当已写入 0key 配置的 agent 目录被移动到另一合规位置（原路径已不存在）时，扫描通过新配置文件中的 **0key 指纹**（不可变 Agent ID 如 `0key token <agt_xxx>`，或该实例独立的网关密钥）自动识别为原实例移动，仅更新 `ConfigPath` 并保留原有 ID、名称、管理/隐藏状态、网关密钥与模型配置；未写入过 0key 配置的目录不做猜测配对，按新发现处理。
  - **配置目录复制**：当配置目录被复制到另一合规位置且原目录仍存在时，扫描优先按路径匹配保留原实例，将新目录作为独立的新实例加入（分配新的不可变 ID 与独立网关密钥），两份配置同时保留。
- **纳入管理与隐藏**：对于自动扫描发现的每个 agent 实例，用户可以选择**纳入管理**，也可以选择**隐藏**（隐藏后不再在常规列表显示，随时可取消隐藏）。
- **手动添加**：用户也可以手动添加 agent 实例；添加时**先选择 agent 类型**（Claude Code / Codex / opencode / pi / dsh / Other），再填写实例配置。
  - **Other（通用/自定义客户端）**：创建时可指定支持的协议集合（Anthropic / Responses / Chat Completions 任意组合），系统自动筛选所有已启用且匹配协议的模型（后续新增或启用的符合条件的模型会自动纳入），并支持在 Agent 详情页随时调整协议集合。
- **可自定义项**：
  - **Agent 名称**：用户可自定义（保持唯一；改名不影响不可变 ID、历史记录或 `0key token <agent-id>` 引用）。
  - **配置文件路径**：用户可自定义，也可以**留空**：
    - 非空时**不可以指向不存在的路径**（保存前校验该路径必须已存在）。
    - 留空意味着**由用户自行负责修改该 agent 的配置**（0key 不读写其配置文件，也不产生配置备份，仅管理其网关路由、可用模型与网关密钥）。
  - **网关密钥**：每个 Agent 实例拥有独立的网关密钥，支持**自定义**，也支持**一键轮换**。

### 3.2 鉴权

- **每个 Agent 实例（每个配置目录 / Profile / 手动添加的实例）拥有独立的网关密钥**（`AgentConfig.GatewayKeyRef`），支持自定义与一键轮换，既实现安全隔离（某 Agent 配置泄漏或停用时可单独吊销/轮换），也让网关能够精确归因每次请求的来源实例。
- Codex 用 `auth.command`，Claude Code 用 `apiKeyHelper`，pi 用 `models.json` 的 `apiKey`（`"!0key token <agent-id>"`），三者都调用 `0key token <agent-id-or-name>`（写入配置时优先使用不可变 ID，改名不失效）。配置文件里没有明文密钥，自定义或轮换密钥也不用重写配置。
- opencode 没有这种机制，直接写各自独立的网关密钥。dsh 的配置里只写凭据引用（`apiKeyEnv`），网关密钥存在 `$DSH_HOME/.credentials.yaml` 的 `refs` 里。网关密钥只能访问本机网关，风险可控；当这两种 agent 配置了非空配置文件路径时，轮换或修改网关密钥会自动同步写入，路径留空时由用户自行更新。

### 3.3 各 agent 写入位置

各 agent 完整的配置目录解析、环境变量、CLI 参数、层间优先级及源码依据见 `docs/agent-config-resolution.md`。

| Agent | 配置位置（高 → 低） | 写入内容 | 生效方式 |
|---|---|---|---|
| Claude Code | `$CLAUDE_CONFIG_DIR`（需非空且绝对路径）> `~/.claude`，写 `settings.json` | `env.ANTHROPIC_BASE_URL`（**不带 `/v1`**，Anthropic SDK 自动拼 `/v1/messages`）、顶层 `apiKeyHelper`、顶层 `model`；可选 `env.ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU}_MODEL`。仅写入原生 Anthropic 协议的模型 | `env` 新增/修改立即生效（删除需清理）；`apiKeyHelper` 与 `model` 需重启 |
| Codex | `$CODEX_HOME`（非空时必须已存在）> `~/.codex`，写 `config.toml` | `model_provider = "0key"`、`[model_providers.0key]`（`base_url` **带 `/v1`**，Codex 固定拼 `/responses`；`wire_api = "responses"`；`model_catalog_url` 指向网关）及 `[model_providers.0key.auth]`（`command`、`args`）。仅写入原生 Responses 协议的模型 | 需重启或新开会话 |
| opencode | 全局目录：`$OPENCODE_CONFIG_DIR` > `$XDG_CONFIG_HOME/opencode` > `~/.config/opencode`；目录内 `opencode.jsonc` > `opencode.json`（均存在或均不存在时写 `.jsonc`，仅 `.json` 时写 `.json`）。`OPENCODE_CONFIG` 为独立叠加文件（高于全局目录，不替代全局目录），`OPENCODE_CONFIG_CONTENT` 与系统托管目录优先级更高 | `providers.0key`：写 `settings.baseURL`（**带 `/v1`**，三种原生协议分别拼 `/messages`、`/responses`、`/chat/completions`）与 `settings.apiKey`，**不在 provider 级锁死单一 `package`**；`models.<id>` 各自写模型级 `package`（Anthropic 用 `@opencode/ai/providers/anthropic-compatible`，Responses 用 `@opencode/ai/providers/openai` 或 `@opencode/ai/providers/openai-compatible-responses`，Chat 用 `@opencode/ai/providers/openai-compatible`）、`modelID`、`capabilities`、`limit`；根级 `model: "0key/<id>"` | 自动热重载（100ms 防抖；除非禁用 filewatcher） |
| pi | CLI `--agent-dir` > `$PI_CODING_AGENT_DIR` > `~/.pi/agent`，写 `models.json`；默认模型写同目录 `settings.json` | `models.json`：`providers.0key` 写默认 `baseUrl`（**带 `/v1`**，供 `openai-responses` / `openai-completions` 共用）、`apiKey`（`"!0key token pi"`），**不依赖 provider 级默认 `api`**；`models[]` 每项显式写原生 `api`（`anthropic-messages` / `openai-responses` / `openai-completions`）、`id`、`contextWindow`、`maxTokens`、`reasoning`、`input`，其中 `anthropic-messages` 模型**必须写模型级 `baseUrl`（不带 `/v1`**，Anthropic SDK 自动拼 `/v1/messages`）。`settings.json`：`defaultProvider: "0key"`、`defaultModel` | 模型列表在打开 `/model` 时重载；默认模型需新会话/重启 |
| dsh | `$DSH_HOME` > `~/.dsh`，写 `profiles/<profile>/cordis.patch.yml`（标准 CLI profile 为 `acp`/`web`/`headless`/`sdk`/`sdk-minimal`，桌面端为 `desktop`）；密钥写 `$DSH_HOME/.credentials.yaml`（必须 `0600`） | patch 中 `id: llm-pi-ai` 一行的 `config.providers`，因 dsh 不支持模型级 `api`，按原生协议拆成 `0key-anthropic`（`api: anthropic-messages`，`baseURL` **不带 `/v1`**）、`0key-responses`（`api: openai-responses`，`baseURL` **带 `/v1`**）、`0key-chat`（`api: openai-completions`，`baseURL` **带 `/v1`**），仅写入存在已启用模型的路由；每条写 `displayName`、`api`、`baseURL`、`apiKeyEnv: ZEROKEY_GATEWAY_KEY`、`models`（`id`、`name`、`contextWindow`、`maxTokens`、`input`、`reasoningEfforts`）。`.credentials.yaml`：`version: 1` + `refs.ZEROKEY_GATEWAY_KEY` | 下一次请求生效（`providers` 是 volatile 配置，HMR 热更新） |

注意事项：

- 所有 Agent 均支持自定义配置文件路径（默认目录、`XXX_HOME` / `CONFIG_DIR` 等环境变量或用户手动指定的路径），且 Codex（`-p` profile）、dsh（`profiles/<profile>`）支持多个 Profile。数据模型中每个自动扫描或手动添加的实例均为独立的 `AgentConfig`（包含不可变 `ID`、`Type`、可自定义的 `Name`、可选 `ConfigPath` 与可选 `Profile`，并以 `(Name, Profile)` 作为人机交互唯一键——同一个 `Name` 下可以有多个 `Profile`，用 `name/profile` 或不可变 ID 定位）。`ConfigPath` 允许留空（表示用户自行修改配置），非空时必须指向已存在的路径。
- Codex 不能用内置/保留的 provider ID：`openai`、`ollama`、`lmstudio`、`ollama-chat`、`amazon-bedrock`、`amazon-bedrock-runtime`、`gcp`；`wire_api = "chat"` 已被 Codex 移除并报错。
- opencode 和 magpie 等其他工具共存时，只增删 `providers.0key`，不动其他条目。opencode v2 支持在 `models.<id>` 上写模型级 `package`（运行时按 `model.package ?? provider.package` 解析），且 `anthropic-compatible` / `openai-compatible-responses` / `openai-compatible` 不会回退读取环境变量中的 `ANTHROPIC_API_KEY` / `OPENAI_API_KEY`（若直接配置模式下需同时接多个不同供应商的真实 Key，因 `apiKey` 为 provider 级字段，需按供应商拆分 provider ID）。
- opencode 的模型必须写 `capabilities` 和 `limit`，不写会默认成 200k 上下文和 32k 输出。
- pi 的模型要写 `contextWindow` 和 `maxTokens`，不写会默认成 128k 上下文和 16k 输出。`models.json` 允许 `//` 单行注释（不支持 `/* */` 块注释），写回时要保留；`settings.json` 必须是严格 JSON。只增删 `providers.0key`，不动其他条目。
- pi 的凭据优先级：`--api-key` > `auth.json` 里的已存凭据（存在即独占） > 扩展 `registerProvider` `apiKey` > `models.json` 的 `apiKey` > 环境变量。`apiKey` 支持 `$NAME` 和 `!command`，写 `"!0key token pi"`。
- dsh 的 patch 会替换整行的 `config`，所以 `llm-pi-ai` 那一行要整体读出、合并后写回，只增删 `0key-*` 路由。路由名不能和其他 adapter（如内置 `deepseek-official`、`deepseek-account`）冲突，否则插件加载失败。
- dsh 的 Models 页写的也是当前 profile 的 `cordis.patch.yml` 里 `llm-pi-ai` 这一行；全局 `$DSH_HOME/cordis.patch.yml` 与 CLI `--patch` 优先级高于单 profile 文件。旧版的 `settings.yaml` 只导入一次，导入前即改名为 `settings.yaml.imported`，不再读取。所以每次写入前都要重新读这个文件，保留用户在 Models 页加的非 `0key-*` 路由，再整体写回。
- dsh 的 `apiKeyEnv` 是凭据引用，不是明文。`.credentials.yaml`（严格校验 `0600` 权限）的 `refs` 优先于同名环境变量与 `.env`，所以网关密钥写进 `refs`。

### 3.4 按 agent 过滤协议（默认原生协议，支持高级多选）

**核心原则**：Chat Completions、Responses、Anthropic Messages 之间的协议翻译会造成思维链、缓存控制、工具调用与参数语义损耗，因此 **0key 网关只做同协议透传，不做协议翻译**。

- **多协议模型字段（`Protocols []Protocol`）**：每个模型支持配置一个或多个协议，列表首项为优先/主协议（`PrimaryProtocol`）。
- **默认自动推断**：首次同步时，根据**模型名**与上游探测到的**端点信息**（如 `supported_endpoint_types`）自动推断最可能的**单个原生协议**作为默认配置，避免 New API 等聚合站靠兼容翻译端点误导默认选择。
- **高级手动配置**：允许用户在高级设置中手动修改模型的协议或**多选其他兼容协议**（GUI/TUI 中协议配置统一收纳在对应配置页面的**高级隐藏区域**，默认折叠不打扰普通用户）。
- **Agent 过滤规则**：单协议 agent（Claude Code 仅 `A`、Codex 仅 `R`）筛选出 `Protocols` 包含其所需协议的模型；多协议 agent（opencode / pi / dsh）默认按该模型的优先协议（`Protocols[0]`）写入对应配置。

| Agent | 仅允许的原生协议 | 协议配置粒度与实际映射（源码依据） |
|---|---|---|
| Claude Code | 仅 Anthropic（`A`） | 全局单一协议：`ANTHROPIC_BASE_URL`（不带 `/v1`）→ `POST /v1/messages` |
| Codex | 仅 Responses（`R`） | 全局单一协议：`wire_api = "responses"`，`base_url`（带 `/v1`）→ `POST /responses`（`chat` 已移除并报错） |
| opencode | `A` / `R` / `C` 均可 | 同一个 `providers.0key` 下**按模型级 `package` 分别指定**：`A` → `@opencode/ai/providers/anthropic-compatible`、`R` → `@opencode/ai/providers/openai`（或 `@opencode/ai/providers/openai-compatible-responses`）、`C` → `@opencode/ai/providers/openai-compatible`；三者共用带 `/v1` 的 `settings.baseURL` |
| pi | `A` / `R` / `C` 均可 | 同一个 `providers.0key` 下**按模型级 `api` 分别指定**：`A` → `anthropic-messages`（模型级 `baseUrl` **不带 `/v1`**）、`R` → `openai-responses`（`baseUrl` **带 `/v1`**）、`C` → `openai-completions`（`baseUrl` **带 `/v1`**） |
| dsh | `A` / `R` / `C` 均可 | `PiAiModelProfile` 不支持模型级 `api`，必须**按原生协议拆成独立 provider 路由**：`0key-anthropic`（`anthropic-messages`，`baseURL` **不带 `/v1`**）、`0key-responses`（`openai-responses`，`baseURL` **带 `/v1`**）、`0key-chat`（`openai-completions`，`baseURL` **带 `/v1`**） |
| Other | 自定义（默认 `A` / `R` / `C`） | 由用户自由指定允许的协议组合，按协议自动筛选所有已启用模型；配置路径通常留空，由第三方/自定义客户端直接连本机网关 |

### 3.5 “配置不生效”检测（doctor）

| Agent | 要检查什么 |
|---|---|
| Claude Code | shell 里的 `ANTHROPIC_*`（如 `ANTHROPIC_MODEL` 会覆盖 `model`）与 `CLAUDE_CODE_USE_*` 云直连开关、企业托管设置（`managed-settings.json`）、项目 `.claude/settings(.local).json` |
| Codex | `CODEX_HOME` 是否存在且为目录、`/etc/codex/requirements.toml` / `managed_config.toml` / MDM 锁定、`[model_providers.0key]` 中与 `auth` 互斥的字段 |
| opencode | `OPENCODE_CONFIG`、`OPENCODE_CONFIG_CONTENT`、系统托管目录（`/etc/opencode`、macOS `/Library/Application Support/opencode` + MDM plist）、祖先目录 `opencode.json(c)` 与 `.opencode/`、`opencode.db` 中是否存在 `0key` 凭据 |
| pi | `auth.json` 里有 `0key` 的已存凭据（存在即独占，会盖过 `models.json`）；启动参数 `--agent-dir`、`--api-key`、`--model`、`--models`；全局或受信任项目 `.pi/settings.json` 的 `enabledModels` / `defaultProvider` |
| dsh | 全局 `$DSH_HOME/cordis.patch.yml` 是否覆盖了 `llm-pi-ai`；Models 页改动或删除了 `0key-*` 路由；`.credentials.yaml` 权限非 `0600` 或缺少 `refs.ZEROKEY_GATEWAY_KEY`；其他 adapter 占用了 `0key-*` 路由名；未导入的旧版 `settings.yaml` |
| 所有 agent | `XXX_HOME` / `*_CONFIG_DIR` 等环境变量是否把配置指到了别的目录 |

检测结果给出具体的修复建议，例如“从 ~/.zshrc 第 42 行删除它”。配置文件路径留空（用户自行管理配置）的 agent 跳过配置文件检查，仅检查网关与上游供应商状态。GUI 的 ⚠ 标记、TUI 的 ⚠ 和 CLI 的 `doctor` 用同一套规则。

## 4. 网关

网关将 **LLM 协议转发** 与 **软件自身通讯** 明确隔离：

- **LLM 协议端点（严格遵循标准约定）**：
  - `POST /v1/messages`（Anthropic Messages，含 `/v1/messages/count_tokens` 等标准路径；agent 的 Base URL 为 `http://127.0.0.1:<port>`）
  - `POST /v1/responses`（OpenAI Responses；agent 的 Base URL 为 `http://127.0.0.1:<port>/v1`）
  - `POST /v1/chat/completions`（OpenAI Chat Completions；agent 的 Base URL 为 `http://127.0.0.1:<port>/v1`）
  - `GET /v1/models`（返回当前请求对应的 Agent 可用模型）
  - 网关通过请求携带的**独立 Agent 网关密钥**识别来源实例并归因日志，不在 LLM 协议路径中引入 `/0key/cc` 等非标准前缀。
- **软件自身通讯端点（自定义 `/0key/*` 前缀）**：
  - `/0key/api/...`：管理 HTTP/JSON API（GUI、Web UI、浏览器插件调用）。
  - `/0key/catalog/<agent>`：返回带元数据的模型目录（上下文、输出上限、能力、协议）。Codex 通过 `model_catalog_url` 读取；opencode、pi、dsh 的模型列表由 App 用同一份数据生成后写入配置。
- **访问控制（强制隔离）**：
  - 禁止 Agent 访问在其详情页中未勾选（隐藏/未授权）的模型（返回 `403`）；
  - 禁止 Agent 访问在供应商/Key/模型管理页中被禁用的供应商、Key 或模型（返回 `403`）；
  - 禁止 Agent 通过未被其允许的协议端点发起请求（例如 `Other` 仅允许 `A` 时拒绝 `R`/`C` 请求，返回 `403`）。
- **出站网络代理**：
  - 网关上游转发、供应商模型同步/连通性测试、`models.dev` 目录拉取等所有出站 HTTP 请求统一经过网络代理模块（`internal/netproxy`）；
  - 支持 `http://`、`https://`、`socks5://`、`socks5h://` 及可选用户名/密码（密码保存在 `secrets.json` 的 `proxy:password`）；
  - 本机回环地址（`localhost`、`127.0.0.1`、`::1`）始终直连绕过代理；
  - 未开启自定义代理时默认尊重环境变量代理（`HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY`）；
  - 支持检测操作系统代理（macOS `scutil --proxy`、Windows 注册表、环境变量），可在设置中一键导入；启动时检测到系统代理时弹窗询问是否应用，并提供“不再提醒”选项。
- 记录每个请求：agent、模型、实际走的供应商和 Key、延迟、状态码、token 数。供“记录”页和“网关”页使用。
- 运行状态显示在侧边栏底部：正常时只有一个绿点，异常时展开提示。

## 5. 交互原则

### 5.1 直接生效，可撤销

不在写入前弹预览或确认框。

| 场景 | 行为 |
|---|---|
| 正常修改 | 立即写入，底部提示“已更新 Claude Code · 撤销” |
| 每次写入前 | 自动备份到 `<数据目录>/backups/`。设置里有“历史版本”，可以恢复到任意一次 |
| 文件在外部被改过，且和要改的字段冲突 | 只在这种情况下弹窗，让用户选“保留你的修改”或“覆盖” |
| CLI | 默认直接写入；`--dry-run` 只显示改动不写入 |

### 5.2 其他约定

| 约定 | 说明 |
|---|---|
| 密钥默认打码 | 显示为 `sk-****abcd`。只有 GUI 的“显示”按钮和 CLI 的 `token` 命令输出明文 |
| 按协议过滤 | 三端都只显示所选 agent 支持的协议对应的模型 |
| 两级模型选择 | Key 详情页决定模型能否在 0key 里使用；Agent 页只能从已启用的模型中选，并按协议过滤 |
| 新 Key 默认启用范围 | 只启用常用模型，如各家最新旗舰 |
| 重启提示 | 只在需要时显示（opencode 和 Claude Code 不需要） |

## 6. GUI

### 6.1 侧边栏与整体视觉

```
 0key
 ──────
 Agents
 供应商
 记录
 备份
 (网关)      ← 默认隐藏，在 设置 → 高级 中打开
 ──────
 设置
 ● 运行中
```

- 没有“导入记录”页。刚导入的 Key 在供应商列表里显示“新”标记，导入确认用系统通知或 App 内提示。
- **布局与导航**：宽屏下主内容区限制最大宽度并水平居中，侧边栏固定在左侧；详情页顶部使用面包屑导航（`BreadcrumbNav`）；所有本机路径展示自动将 `$HOME` 缩写为 `~`。
- **桌面端集成**：macOS 桌面端隐藏系统标题栏并使用内嵌交通灯（`MacTitleBarHiddenInset`）与顶部可拖拽区域；应用图标由 Icon Composer（`design/0key.icon`）编译生成，托盘使用单色模板图标。
- **外观与多语言**：支持浅色 / 深色 / 跟随系统（默认 `auto`）主题切换与首屏防闪烁加载；采用可扩展的本地化架构，内置 8 种语言（简体中文、繁体中文、English、Deutsch、日本語、한국어、Русский、Türkçe）。

### 6.2 Agent 页

软件自动扫描本机已安装的 agent（包括不同的配置路径和 Profile），列表支持按 **Agent 类型 → 配置路径 → Profile** 多层展开；当某一层仅有一个条目时自动省略该层，避免单实例用户看到多余层级：

- 对扫描发现的 agent，用户可以选择**纳入管理**，也可以选择**隐藏**（已隐藏项默认折叠，可通过“显示已隐藏”查看并恢复）；
- 支持**手动添加 agent**（点击 `[ + 添加 ]`，先选择 agent 类型，再自定义名称、配置文件路径和网关密钥）；
- 支持**多选统一编辑**（批量调整可用模型、默认模型或启用状态）；
- 支持**将某个 Profile / 实例的模型配置一键应用（复制）到其他 Profile 或 Agent**（按目标 Agent 支持的协议自动过滤）。

```
┌────────────┬───────────────────────────────────────────────────────────────┐
│ ▶ Agents   │  Agents                      [ 扫描 agent ]  [ + 添加 ]       │
│   供应商   │  [✓] Claude Code   协议: Anthropic        ⚠ 1 个问题   ›      │
│   活动     │      默认: anyrouter / claude-sonnet-5-5                      │
│            │  [✓] Codex         协议: Responses        ✓ 已生效     ›      │
│   设置     │      默认: openai-a / gpt-6.1-sol                             │
│ ● 运行中   │  [✓] opencode      协议: 全部             ✓ 已生效     ›      │
│            │  [ ] pi            未管理           [ 纳入管理 ] [ 隐藏 ]     │
│            │  ▸ 已隐藏 (1)                                                 │
└────────────┴───────────────────────────────────────────────────────────────┘
```

### 6.3 单个 Agent 配置页

支持自定义 Agent 名称、配置文件路径（可留空；留空表示用户自行修改配置，非空时校验路径必须存在）以及网关密钥（支持自定义与一键轮换）。

```
┌──────────────────────────────────────────────────────────────────────┐
│ ‹ Agents   Claude Code  [ 重命名 ]                                   │
│ ⚠ shell 中设置了 ANTHROPIC_MODEL=claude-opus-4，会覆盖这里的默认模型    │
│   [ 查看如何修复 ]                                                    │
│                                                                      │
│ 可用模型（只显示已启用且支持 Anthropic 协议的模型）  搜索 [________]  │
│  供应商 / Key          模型                 上下文   默认   使用       │
│  anyrouter / main      claude-sonnet-5-5    1M       (●)    [✓]        │
│  anyrouter / main      claude-opus-5-5      1M       ( )    [✓]        │
│  newapi-公司 / claude  claude-sonnet-5-5    1M       ( )    [✓]        │
│                                                                      │
│ 分级映射  opus   → [ anyrouter / claude-opus-5-5    ▾]                │
│           sonnet → [ anyrouter / claude-sonnet-5-5  ▾]                │
│           haiku  → [ 跟随默认                      ▾]                │
│                                                                      │
│ 配置文件  [ ~/.claude/settings.json          ]  立即生效  [ 历史版本 ] │
│           （可留空，留空时由用户自行修改配置；不可指向不存在的路径）     │
│ 网关密钥  0key-************8e  [ 显示 ] [ 复制 ] [ 编辑 ] [ 一键轮换 ] │
└──────────────────────────────────────────────────────────────────────┘
  （改动即时写入，底部提示：已更新 Claude Code · 撤销）
```

### 6.4 供应商：三层全屏逐级进入

支持手动添加，也支持**从剪贴板/文本一键导入**（兼容 New API 导出的 `newapi_channel_conn` JSON 格式，自动合并已有供应商与 Key，并在导入完成后询问是否立即测试可用模型）。

第一层，供应商列表：

```
│ 供应商                                    [ + 添加 ] │
│  anyrouter        1 个 Key   12 个模型启用     ✓   › │
│  newapi-公司 新   3 个 Key   20 个模型启用     ✓   › │
│  openai-a         1 个 Key   —                 ✗ 401 › │
│  deepseek         1 个 Key   4 个模型启用      ✓   › │
```

第二层，供应商详情（列出所有 Key）：

```
│ ‹ 供应商   newapi-公司                               │
│ https://ai.corp.com                                 │
│ Key                                       [ + 添加 ] │
│  dev      分组 default   sk-****1c   8 个模型   ›    │
│  claude   分组 claude    sk-****8e   6 个模型   ›    │
│  gpt      分组 openai    sk-****3a   6 个模型   ›    │
│                                   [ 删除供应商 ]     │
```

第三层，Key 详情（选择要启用的模型）：

```
│ ‹ newapi-公司   claude（分组 claude）                │
│ sk-************8e        [ 显示 ] [ 复制 ] [ 更换 ]  │
│ 模型  42 个可用 · 已启用 6 个   搜索 [________]      │
│       [ 全选 ] [ 全不选 ]          [ 刷新列表 ]       │
│  Claude                                             │
│   [✓] claude-sonnet-5-5     1M     Anthropic        │
│   [✓] claude-opus-5-5       1M     Anthropic        │
│   [ ] claude-haiku-5-5      200k   Anthropic        │
│  GPT                                                │
│   [✓] gpt-6.1-sol           400k   Responses        │
│   [ ] gpt-6.1-mini          400k   Responses        │
```

### 6.5 记录页（Activity）

列出最近的请求，用于排查问题（例如“为什么 Claude Code 报错” → 看到“newapi-公司 返回 429”），路由列展示为“供应商/Key”。

```
│ 记录                          筛选 [全部 agent ▾] [仅错误 □] │
│ 17:02:11  Claude Code  claude-sonnet-5-5  newapi-公司/claude  429  1.2s │
│ 17:01:58  Codex        gpt-6.1-sol        openai-a/main       401  0.3s │
│ 17:01:40  opencode     deepseek-v4        deepseek/main       200  2.1s  3.4k tok │
```

### 6.6 网关页（默认隐藏）

在 设置 → 高级 → “显示网关页” 中打开，给高级用户使用。

```
│ 网关                                                 │
│ 状态    ● 运行中   127.0.0.1:4100   pid 4812         │
│ 运行时长 3 小时 12 分     [ 重启 ] [ 停止 ]           │
│ 协议端点 /v1/messages  /v1/responses  /v1/chat/completions │
│ 内部端点 /0key/api  /0key/catalog/<agent>                  │
│ 统计    今日请求 1,204   错误 3.1%   p50 延迟 820ms   │
│ 日志    [ 打开日志 ] [ 导出 ]                         │
```

### 6.7 设置页与备份页

**备份页（独立导航页）**：
- 立即备份全部 Agent（单行操作栏）
- 导出 / 导入 0key 配置备份
- 快照保留策略（Snapshot Retention）
- 各 Agent 历史版本管理（查看、恢复、删除）

**设置页**：
- 外观（Appearance）：自动（默认）/ 浅色 / 深色
- 语言（Language）：简体中文、繁体中文、English、Deutsch、日本語、한국어、Русский、Türkçe
- 开机启动（Launch at Login）：跨平台滑动开关（macOS LaunchAgents / Linux XDG autostart / Windows HKCU Run）
- 网络代理（Network Proxy）：滑动开关 + 配置弹窗（支持 `http`/`https`/`socks5`/`socks5h`、可选用户名/密码、从系统代理一键导入）
- 网关端口
- 高级：直连配置模式（滑动开关）、显示网关页（滑动开关）
- 浏览器插件连接状态

### 6.8 浏览器插件

在供应商 Key 列表的每一行加按钮：

```
 │ 名称      令牌             额度     状态   操作                  │
 │ dev       sk-****1c        $50     启用   复制 编辑 [⇪ 导入 0key] │
 │ prod      sk-****8e        $200    启用   复制 编辑 [⇪ 导入 0key] │
   插件弹出窗：  ● 已连接 0key    [ 全部导入 ]
```

导入时自动带上来源 URL、名称、Key、分组，并探测支持的协议和模型列表。导入后在 App 中显示系统通知或 App 内提示，用户可以选择加入哪些 agent。

## 7. TUI

- 页面和 GUI 一一对应，用数字键或 Tab 切换。网关页同样默认隐藏。
- 逐级进入：Enter 进入下一层，Esc 返回，不分左右两栏。
- 支持自动扫描结果纳入管理/隐藏（`h` 隐藏，`H` 显示已隐藏），`a` 手动添加 agent（先选类型），详情页可编辑名称、配置文件路径（可留空，不可指向不存在路径）与网关密钥（支持一键轮换）。
- 改动立即写入，状态栏提示，按 `u` 撤销。

```
┌ 0key ───────────────────────────── ● :4100 ┐
│ [1 Agents] 2 供应商  3 活动                       │
│ > [x] Claude Code   ⚠   anyrouter/claude-sonnet-5-5 │
│   [x] Codex         ✓   openai-a/gpt-6.1-sol        │
│   [x] opencode      ✓   deepseek/deepseek-v4        │
│   [ ] pi            未管理                          │
├──────────────────────────────────────────────────┤
│ ↑↓ 移动 Enter 进入 空格 纳入 a 添加 h 隐藏 u 撤销 q 退出 │
└──────────────────────────────────────────────────┘
```

模型选择器支持模糊搜索：

```
┌ 选择模型 · Claude Code ─────────────────────┐
│ > sonnet_                                   │
│   [x] anyrouter/claude-sonnet-5-5     1M    │
│   [x] newapi-公司/claude-sonnet-5-5   1M    │
│ 空格 勾选  Enter 确认  Esc 返回             │
└─────────────────────────────────────────────┘
```

## 8. CLI

### 8.1 命令树

```
0key
├── gui | tui
├── status
├── provider
│   ├── list
│   ├── add    <name> --url <u>
│   ├── import [json | --from-clipboard]
│   ├── sync   <name>
│   ├── test   <name>
│   └── rm     <name>
├── key
│   ├── list   <provider>
│   ├── add    <provider> <key-name> [--group g] --key-stdin
│   ├── models <provider>/<key> [--enable m...] [--disable m...]
│   └── rm     <provider>/<key>
├── agent
│   ├── list       [--all] [--hidden] [--wide]
│   ├── scan
│   ├── add        <type> --name <name> [--config-path <path>] [--gateway-key-stdin]
│   ├── set        <agent> [--name <name>] [--config-path <path|"">] [--gateway-key-stdin]
│   ├── rotate-key <agent>     一键轮换网关密钥
│   ├── enable     <agent>     纳入管理
│   ├── disable    <agent>     取消管理（有配置文件路径时从备份恢复原配置）
│   ├── hide       <agent>     隐藏自动扫描到的 agent
│   ├── unhide     <agent>     取消隐藏
│   ├── rm         <agent>     删除手动添加的 agent
│   ├── models     <agent> [--add p/m] [--rm p/m]
│   ├── use        <agent> <provider/model>
│   ├── apply      <agent|--all> [--dry-run]
│   └── doctor     [agent]
├── history  list | restore <id>
├── gateway  start | stop | status | logs
└── token    <agent>           只输出网关 token，供 apiKeyHelper / auth.command / pi 的 !command 调用
```

- 密钥只通过 stdin 输入，不进 shell 历史。
- 所有命令支持 `--json`。
- 写操作默认直接执行，`--dry-run` 只显示改动。
- `agent list` 与 `status` 的动态列：`PROFILE` 列仅在存在非空 profile 时显示（所有 agent 均无多 profile 时省略）；配置路径列（`$HOME` 缩写为 `~`）默认仅在同类型存在多个配置目录或使用了非默认路径时自动显示，`agent list --wide` 可强制显示，`--json` 始终输出完整字段。

### 8.2 示例

```
$ 0key status
网关     ● 运行中  127.0.0.1:4100   pid 4812
AGENT         状态      默认模型                          问题
claude-code   已管理    anyrouter/claude-sonnet-5-5       1
codex         已管理    openai-a/gpt-6.1-sol              供应商 401
opencode      已管理    deepseek/deepseek-v4              -
pi            未管理    -                                 -
dsh           未安装    -                                 -
```

```
$ 0key agent doctor
claude-code
  ⚠ 环境变量 ANTHROPIC_MODEL=claude-opus-4 会覆盖 settings.json 里的 model
    修复: 从 ~/.zshrc 第 42 行删除它
codex
  ✗ openai-a 返回 401，Key 可能已失效
opencode
  ✓ 正常
```
