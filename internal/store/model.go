package store

import (
	"errors"
	"os"
	"strings"
	"time"
)

type Protocol string

const (
	ProtoAnthropic Protocol = "anthropic"
	ProtoResponses Protocol = "responses"
	ProtoChat      Protocol = "chat"
)

// KnownProtocols lists all supported LLM wire protocols.
var KnownProtocols = []Protocol{
	ProtoAnthropic,
	ProtoResponses,
	ProtoChat,
}

type AgentType string

const (
	AgentClaudeCode AgentType = "claude-code"
	AgentCodex      AgentType = "codex"
	AgentOpenCode   AgentType = "opencode"
	AgentPi         AgentType = "pi"
	AgentDSH        AgentType = "dsh"
	AgentOther      AgentType = "other"
)

// KnownAgentTypes lists all supported agent types.
var KnownAgentTypes = []AgentType{
	AgentClaudeCode,
	AgentCodex,
	AgentOpenCode,
	AgentPi,
	AgentDSH,
	AgentOther,
}

// AllowedProtocols returns the wire protocols natively supported by this agent type.
func (t AgentType) AllowedProtocols() []Protocol {
	switch t {
	case AgentClaudeCode:
		return []Protocol{ProtoAnthropic}
	case AgentCodex:
		return []Protocol{ProtoResponses}
	case AgentOpenCode, AgentPi, AgentDSH, AgentOther:
		return []Protocol{ProtoAnthropic, ProtoResponses, ProtoChat}
	default:
		return nil
	}
}

// SupportsModel reports whether an agent of this type can use model m based on its protocols.
func (t AgentType) SupportsModel(m Model) bool {
	for _, p := range t.AllowedProtocols() {
		if m.HasProtocol(p) {
			return true
		}
	}
	return false
}

// AgentSource records whether an agent instance was discovered by auto-scan or added manually.
type AgentSource string

const (
	AgentSourceScanned AgentSource = "scanned"
	AgentSourceManual  AgentSource = "manual"
)

// ProviderIcon stores a provider's visual icon: either a data URL (auto-fetched
// favicon or user-uploaded image) or a custom single-character + color badge.
type ProviderIcon struct {
	DataURL string `json:"data_url,omitempty"`
	Text    string `json:"text,omitempty"`
	Color   string `json:"color,omitempty"`
}

type Provider struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	URL       string        `json:"url"` // Base URL without protocol-specific suffix (e.g. no /v1/messages)
	Icon      *ProviderIcon `json:"icon,omitempty"`
	Keys      []Key         `json:"keys"`
	CreatedAt time.Time     `json:"created_at"`
	IsNew     bool          `json:"is_new,omitempty"`
	Disabled  bool          `json:"disabled,omitempty"`
}

// Key holds a reference to the secret, never the secret itself.
type Key struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Group     string  `json:"group,omitempty"`
	SecretRef string  `json:"secret_ref"`
	Last4     string  `json:"last4"`
	Models    []Model `json:"models"`
	Disabled  bool    `json:"disabled,omitempty"`
}

const (
	FieldProtocols     = "protocols"
	FieldContextWindow = "context_window"
	FieldMaxTokens     = "max_tokens"
	FieldReasoning     = "reasoning"
	FieldInput         = "input"
)

type Model struct {
	ID            string          `json:"id"`
	Protocols     []Protocol      `json:"protocols"`
	ContextWindow int             `json:"context_window,omitempty"`
	MaxTokens     int             `json:"max_tokens,omitempty"`
	Reasoning     bool            `json:"reasoning,omitempty"`
	Input         []string        `json:"input,omitempty"`
	Enabled       bool            `json:"enabled"`
	UserOverrides map[string]bool `json:"user_overrides,omitempty"`
}

// IsUserOverride reports whether the user explicitly edited field on this model.
func (m Model) IsUserOverride(field string) bool {
	return m.UserOverrides != nil && m.UserOverrides[field]
}

// SetUserOverride marks or clears a field as user-authored so catalog syncs
// preserve user edits.
func (m *Model) SetUserOverride(field string, v bool) {
	if v {
		if m.UserOverrides == nil {
			m.UserOverrides = map[string]bool{}
		}
		m.UserOverrides[field] = true
		return
	}
	if m.UserOverrides != nil {
		delete(m.UserOverrides, field)
		if len(m.UserOverrides) == 0 {
			m.UserOverrides = nil
		}
	}
}

// PrimaryProtocol returns the model's preferred (first) protocol, or empty if unset.
func (m Model) PrimaryProtocol() Protocol {
	if len(m.Protocols) == 0 {
		return ""
	}
	return m.Protocols[0]
}

// HasProtocol reports whether the model is configured to allow protocol p.
func (m Model) HasProtocol(p Protocol) bool {
	for _, x := range m.Protocols {
		if x == p {
			return true
		}
	}
	return false
}

// ModelRef identifies a model via its owning key's immutable ID and the
// upstream model ID, avoiding fragile "provider/key/model" string splitting.
type ModelRef struct {
	KeyID   string `json:"key_id"`
	ModelID string `json:"model_id"`
}

// AgentConfig represents one managed or discovered agent instance, uniquely
// scoped by (Name, Profile). Multiple profiles can share the same Name.
type AgentConfig struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Type          AgentType           `json:"type"`
	ConfigPath    string              `json:"config_path,omitempty"`
	Profile       string              `json:"profile,omitempty"`
	Source        AgentSource         `json:"source,omitempty"`
	Managed       bool                `json:"managed"`
	Hidden        bool                `json:"hidden,omitempty"`
	GatewayKeyRef string              `json:"gateway_key_ref,omitempty"`
	DefaultModel  *ModelRef           `json:"default_model,omitempty"`
	Models        []ModelRef          `json:"models,omitempty"`
	ModelOrder        []ModelRef          `json:"model_order,omitempty"`
	HiddenModels      []ModelRef          `json:"hidden_models,omitempty"`
	Protocols         []Protocol          `json:"protocols,omitempty"`
	DismissedWarnings []string            `json:"dismissed_warnings,omitempty"`
	TierMap           map[string]ModelRef `json:"tier_map,omitempty"`
}

// EffectiveProtocols returns the allowed wire protocols for this agent.
// For AgentOther, custom Protocols take precedence; if unset, all KnownProtocols are allowed.
func (a AgentConfig) EffectiveProtocols() []Protocol {
	if a.Type == AgentOther && len(a.Protocols) > 0 {
		return a.Protocols
	}
	return a.Type.AllowedProtocols()
}

// AllowsProtocol reports whether this agent is allowed to use proto.
func (a AgentConfig) AllowsProtocol(proto Protocol) bool {
	for _, p := range a.EffectiveProtocols() {
		if p == proto {
			return true
		}
	}
	return false
}

// SupportsModel reports whether this agent can use model m based on its effective protocols.
func (a AgentConfig) SupportsModel(m Model) bool {
	for _, p := range a.EffectiveProtocols() {
		if m.HasProtocol(p) {
			return true
		}
	}
	return false
}

// IsManual reports whether the agent instance was added manually by the user.
func (a AgentConfig) IsManual() bool {
	return a.Source == AgentSourceManual
}

// CanDelete reports whether the agent entry may be permanently deleted.
// Manually added agents can always be deleted; auto-scanned agents can be
// deleted when their ConfigPath is empty or no longer exists on disk.
func (a AgentConfig) CanDelete() bool {
	if a.IsManual() {
		return true
	}
	p := strings.TrimSpace(a.ConfigPath)
	if p == "" {
		return true
	}
	_, err := os.Stat(p)
	return errors.Is(err, os.ErrNotExist)
}

// Ref returns "name/profile" when Profile is set, or "name" otherwise.
func (a AgentConfig) Ref() string {
	if a.Profile != "" {
		return a.Name + "/" + a.Profile
	}
	return a.Name
}

// BackupSettings configures retention for 0key's backup-on-change snapshots and
// managed agent config backups.
type BackupSettings struct {
	AppBackupRetainCount   int  `json:"app_backup_retain_count"`
	AgentBackupEnabled     bool `json:"agent_backup_enabled"`
	AgentBackupRetainCount int  `json:"agent_backup_retain_count"`
}

// DefaultBackupSettings returns the default backup configuration.
func DefaultBackupSettings() BackupSettings {
	return BackupSettings{
		AppBackupRetainCount:   20,
		AgentBackupEnabled:     true,
		AgentBackupRetainCount: 20,
	}
}

// EffectiveBackupSettings returns the normalized backup settings, filling
// defaults when unset or out of range.
func (d *Data) EffectiveBackupSettings() BackupSettings {
	def := DefaultBackupSettings()
	if d == nil || d.Backup == nil {
		return def
	}
	cfg := *d.Backup
	if cfg.AppBackupRetainCount < 0 {
		cfg.AppBackupRetainCount = def.AppBackupRetainCount
	}
	if cfg.AgentBackupRetainCount < 0 {
		cfg.AgentBackupRetainCount = def.AgentBackupRetainCount
	}
	return cfg
}

type Data struct {
	Version           int             `json:"version"`
	GatewayPort       int             `json:"gateway_port"`
	GatewayDisabled   bool            `json:"gateway_disabled,omitempty"`
	ShowGatewayPage   bool            `json:"show_gateway_page,omitempty"`
	LiteModeIdleMins  int             `json:"lite_mode_idle_mins,omitempty"`
	Appearance        string          `json:"appearance,omitempty"` // "auto" (default), "light", "dark"
	Language               string          `json:"language,omitempty"`                  // "auto" (default) or locale code (en, zh-CN, zh-TW, de, ja, ko, ru, tr)
	ProxyEnabled           bool            `json:"proxy_enabled,omitempty"`             // Enable configured outbound proxy
	ProxyURL               string          `json:"proxy_url,omitempty"`                 // Outbound proxy URL (http, https, socks5, socks5h)
	ProxyUsername          string          `json:"proxy_username,omitempty"`            // Optional proxy username
	ProxyPasswordRef       string          `json:"proxy_password_ref,omitempty"`        // Secret ref for optional proxy password in secrets.json
	SystemProxyPromptMuted bool            `json:"system_proxy_prompt_muted,omitempty"` // Suppress startup prompt when OS proxy is detected
	LaunchAtLogin          bool            `json:"launch_at_login,omitempty"`           // Launch 0key automatically at OS login
	PendingRetakeover []string        `json:"pending_retakeover,omitempty"`
	Backup            *BackupSettings `json:"backup,omitempty"`
	Providers         []Provider      `json:"providers"`
	Agents            []AgentConfig   `json:"agents"`
}
