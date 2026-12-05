package store

import "time"

type Protocol string

const (
	ProtoAnthropic Protocol = "anthropic"
	ProtoResponses Protocol = "responses"
	ProtoChat      Protocol = "chat"
)

type AgentType string

const (
	AgentClaudeCode AgentType = "claude-code"
	AgentCodex      AgentType = "codex"
	AgentOpenCode   AgentType = "opencode"
	AgentPi         AgentType = "pi"
	AgentDSH        AgentType = "dsh"
)

// KnownAgentTypes lists all supported agent types.
var KnownAgentTypes = []AgentType{
	AgentClaudeCode,
	AgentCodex,
	AgentOpenCode,
	AgentPi,
	AgentDSH,
}

type Provider struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"` // Base URL without protocol-specific suffix (e.g. no /v1/messages)
	Keys      []Key     `json:"keys"`
	CreatedAt time.Time `json:"created_at"`
	IsNew     bool      `json:"is_new,omitempty"`
}

// Key holds a reference to the secret, never the secret itself.
type Key struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Group     string  `json:"group,omitempty"`
	SecretRef string  `json:"secret_ref"`
	Last4     string  `json:"last4"`
	Models    []Model `json:"models"`
}

type Model struct {
	ID            string   `json:"id"`
	Protocol      Protocol `json:"protocol"`
	ContextWindow int      `json:"context_window,omitempty"`
	MaxTokens     int      `json:"max_tokens,omitempty"`
	Reasoning     bool     `json:"reasoning,omitempty"`
	Input         []string `json:"input,omitempty"`
	Enabled       bool     `json:"enabled"`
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
	ConfigDir     string              `json:"config_dir"`
	Profile       string              `json:"profile,omitempty"`
	Managed       bool                `json:"managed"`
	GatewayKeyRef string              `json:"gateway_key_ref,omitempty"`
	DefaultModel  *ModelRef           `json:"default_model,omitempty"`
	Models        []ModelRef          `json:"models,omitempty"`
	TierMap       map[string]ModelRef `json:"tier_map,omitempty"`
}

// Ref returns "name/profile" when Profile is set, or "name" otherwise.
func (a AgentConfig) Ref() string {
	if a.Profile != "" {
		return a.Name + "/" + a.Profile
	}
	return a.Name
}

type Data struct {
	Version     int           `json:"version"`
	GatewayPort int           `json:"gateway_port"`
	Providers   []Provider    `json:"providers"`
	Agents      []AgentConfig `json:"agents"`
}
