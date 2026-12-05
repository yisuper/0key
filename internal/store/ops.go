package store

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// protocolSuffixes are standard protocol path suffixes stripped when
// normalizing a provider's base URL (ordered longest-first).
var protocolSuffixes = []string{
	"/v1/chat/completions",
	"/v1/responses",
	"/v1/messages",
	"/chat/completions",
	"/responses",
	"/messages",
	"/v1",
}

// NormalizeProviderURL trims trailing slashes and strips standard
// protocol-specific path suffixes so a single provider URL can serve
// multiple protocols.
func NormalizeProviderURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	lower := strings.ToLower(u)
	for _, suffix := range protocolSuffixes {
		if strings.HasSuffix(lower, suffix) {
			u = u[:len(u)-len(suffix)]
			break
		}
	}
	return strings.TrimRight(u, "/")
}

func IsValidAgentType(t AgentType) bool {
	return slices.Contains(KnownAgentTypes, t)
}

func IsValidProtocol(p Protocol) bool {
	return slices.Contains(KnownProtocols, p)
}

func (d *Data) FindProvider(name string) *Provider {
	for i := range d.Providers {
		if d.Providers[i].Name == name {
			return &d.Providers[i]
		}
	}
	return nil
}

func (d *Data) FindProviderByID(id string) *Provider {
	for i := range d.Providers {
		if d.Providers[i].ID == id {
			return &d.Providers[i]
		}
	}
	return nil
}

func (p *Provider) FindKey(name string) *Key {
	for i := range p.Keys {
		if p.Keys[i].Name == name {
			return &p.Keys[i]
		}
	}
	return nil
}

func (p *Provider) FindKeyByID(id string) *Key {
	for i := range p.Keys {
		if p.Keys[i].ID == id {
			return &p.Keys[i]
		}
	}
	return nil
}

// FindKeyByID searches all providers for a key with the given immutable ID.
func (d *Data) FindKeyByID(id string) (*Provider, *Key) {
	for i := range d.Providers {
		if k := d.Providers[i].FindKeyByID(id); k != nil {
			return &d.Providers[i], k
		}
	}
	return nil, nil
}

// FindAgentByNameProfile looks up an agent config by its unique (Name, Profile) pair.
func (d *Data) FindAgentByNameProfile(name, profile string) *AgentConfig {
	for i := range d.Agents {
		if d.Agents[i].Name == name && d.Agents[i].Profile == profile {
			return &d.Agents[i]
		}
	}
	return nil
}

// FindAgent looks up an agent config by immutable ID, "name/profile", or "name" (empty profile).
func (d *Data) FindAgent(idOrRef string) *AgentConfig {
	if a := d.FindAgentByID(idOrRef); a != nil {
		return a
	}
	name, profile, _ := strings.Cut(idOrRef, "/")
	return d.FindAgentByNameProfile(name, profile)
}

func (d *Data) FindAgentByID(id string) *AgentConfig {
	for i := range d.Agents {
		if d.Agents[i].ID == id {
			return &d.Agents[i]
		}
	}
	return nil
}

func (d *Data) AddProvider(name, url string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if d.FindProvider(name) != nil {
		return fmt.Errorf("provider %q already exists", name)
	}
	id, err := newID("prv")
	if err != nil {
		return err
	}
	d.Providers = append(d.Providers, Provider{
		ID:        id,
		Name:      name,
		URL:       NormalizeProviderURL(url),
		Keys:      []Key{},
		CreatedAt: time.Now(),
	})
	return nil
}

// RemoveProvider returns the secret refs of its keys, so the caller can delete them.
func (d *Data) RemoveProvider(name string) ([]string, error) {
	p := d.FindProvider(name)
	if p == nil {
		return nil, fmt.Errorf("provider %q not found", name)
	}
	var refs []string
	for _, k := range p.Keys {
		refs = append(refs, k.SecretRef)
	}
	providerID := p.ID
	d.Providers = slices.DeleteFunc(d.Providers, func(x Provider) bool { return x.ID == providerID })
	return refs, nil
}

// AddKey adds key metadata and returns the ref to store the secret under.
func (d *Data) AddKey(provider, name, group, secret string) (string, error) {
	p := d.FindProvider(provider)
	if p == nil {
		return "", fmt.Errorf("provider %q not found", provider)
	}
	if err := checkName(name); err != nil {
		return "", err
	}
	if p.FindKey(name) != nil {
		return "", fmt.Errorf("key %s/%s already exists", provider, name)
	}
	id, err := newID("key")
	if err != nil {
		return "", err
	}
	ref := "key:" + id
	last4 := secret
	if len(last4) > 4 {
		last4 = last4[len(last4)-4:]
	}
	p.Keys = append(p.Keys, Key{
		ID:        id,
		Name:      name,
		Group:     group,
		SecretRef: ref,
		Last4:     last4,
		Models:    []Model{},
	})
	return ref, nil
}

func (d *Data) RemoveKey(provider, name string) (string, error) {
	p := d.FindProvider(provider)
	if p == nil {
		return "", fmt.Errorf("provider %q not found", provider)
	}
	k := p.FindKey(name)
	if k == nil {
		return "", fmt.Errorf("key %s/%s not found", provider, name)
	}
	ref := k.SecretRef
	keyID := k.ID
	p.Keys = slices.DeleteFunc(p.Keys, func(x Key) bool { return x.ID == keyID })
	return ref, nil
}

// AddAgent registers a new agent instance with its own immutable ID and
// dedicated gateway key reference. (Name, Profile) must be unique.
func (d *Data) AddAgent(name string, agentType AgentType, configDir, profile string) (AgentConfig, error) {
	if err := checkName(name); err != nil {
		return AgentConfig{}, err
	}
	if profile != "" {
		if err := checkName(profile); err != nil {
			return AgentConfig{}, fmt.Errorf("invalid profile %q: must not contain '/' or spaces", profile)
		}
	}
	if !IsValidAgentType(agentType) {
		return AgentConfig{}, fmt.Errorf("unknown agent type %q (known: %v)", agentType, KnownAgentTypes)
	}
	if d.FindAgentByNameProfile(name, profile) != nil {
		if profile != "" {
			return AgentConfig{}, fmt.Errorf("agent %s/%s already exists", name, profile)
		}
		return AgentConfig{}, fmt.Errorf("agent %q already exists", name)
	}
	id, err := newID("agt")
	if err != nil {
		return AgentConfig{}, err
	}
	cfg := AgentConfig{
		ID:            id,
		Name:          name,
		Type:          agentType,
		ConfigDir:     configDir,
		Profile:       profile,
		GatewayKeyRef: "gateway:" + id,
	}
	d.Agents = append(d.Agents, cfg)
	return cfg, nil
}

// RemoveAgent removes an agent by ID or name and returns its gateway key ref.
func (d *Data) RemoveAgent(idOrName string) (string, error) {
	a := d.FindAgent(idOrName)
	if a == nil {
		return "", fmt.Errorf("agent %q not found", idOrName)
	}
	ref := a.GatewayKeyRef
	agentID := a.ID
	d.Agents = slices.DeleteFunc(d.Agents, func(x AgentConfig) bool { return x.ID == agentID })
	return ref, nil
}

// SetModelsEnabled turns models on or off for a key. Unknown model IDs are an error.
func (k *Key) SetModelsEnabled(ids []string, enabled bool) error {
	for _, id := range ids {
		found := false
		for i := range k.Models {
			if k.Models[i].ID == id {
				k.Models[i].Enabled = enabled
				found = true
			}
		}
		if !found {
			return fmt.Errorf("model %q not in key %s", id, k.Name)
		}
	}
	return nil
}

// SetModelProtocols replaces the allowed protocols for one model on a key.
// Protocols must be non-empty and valid; duplicates are removed while keeping order.
func (k *Key) SetModelProtocols(modelID string, protocols []Protocol) error {
	if len(protocols) == 0 {
		return fmt.Errorf("protocols for model %q must not be empty", modelID)
	}
	clean := make([]Protocol, 0, len(protocols))
	for _, p := range protocols {
		if !IsValidProtocol(p) {
			return fmt.Errorf("unknown protocol %q (known: %v)", p, KnownProtocols)
		}
		if !slices.Contains(clean, p) {
			clean = append(clean, p)
		}
	}
	for i := range k.Models {
		if k.Models[i].ID == modelID {
			k.Models[i].Protocols = clean
			return nil
		}
	}
	return fmt.Errorf("model %q not in key %s", modelID, k.Name)
}

// SplitKeyPath turns "provider/key" into its two parts.
func SplitKeyPath(path string) (provider, key string, err error) {
	provider, key, ok := strings.Cut(path, "/")
	if !ok || provider == "" || key == "" {
		return "", "", fmt.Errorf("expected <provider>/<key>, got %q", path)
	}
	return provider, key, nil
}

func checkName(name string) error {
	if name == "" || strings.ContainsAny(name, "/ \t\n") {
		return fmt.Errorf("invalid name %q: must be non-empty without '/' or spaces", name)
	}
	return nil
}
