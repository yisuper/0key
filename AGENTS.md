# agent-0key

这是一个 LLM API key 管理工具，让用户方便地管理供应商的 Key，并配置给各个 agent（Claude Code、Codex、opencode、pi、dsh）使用。

- **浏览器插件**：在供应商网站（如 New API）的 Key 列表上加一个“导入 0key”按钮。
- **standalone binary**：同时提供 GUI、TUI、CLI，内置本机网关（默认 `127.0.0.1:4100`）。agent 只连接本机网关，真实的供应商 Key 不会写进 agent 的配置文件。
- 数据分三层：供应商 → Key（每个 Key 对应一个分组）→ 模型。
- 改动直接生效，可以撤销。写入前会自动备份。

完整规格见 `docs/spec/agent-0key-spec.md`。

## 开发环境

- Go 工具链位于 `~/.local/go`（可执行文件：`~/.local/go/bin/go`）。

## 参考仓库（只读）

| 项目 | 本地路径 | 来源 |
|---|---|---|
| cc-switch | `~/ws/cc-switch` | https://github.com/farion1231/cc-switch |
| codex | `~/ws/codex` | https://github.com/openai/codex |
| opencode | `~/ws/opencode` | https://github.com/sst/opencode |
| pi | `~/ws/pi` | https://github.com/earendil-works/pi |
| magpie | `~/ws/magpie` | https://github.com/yetone/magpie |
| dsh | `~/ws/dsh` | https://github.com/deepseek-ai/deepseek-harness |
