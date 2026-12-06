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

// RenameProvider updates a provider's name while preserving its immutable ID.
func (d *Data) RenameProvider(idOrName, newName string) error {
	if err := checkName(newName); err != nil {
		return err
	}
	p := d.FindProviderByID(idOrName)
	if p == nil {
		p = d.FindProvider(idOrName)
	}
	if p == nil {
		return fmt.Errorf("provider %q not found", idOrName)
	}
	if p.Name == newName {
		return nil
	}
	if existing := d.FindProvider(newName); existing != nil && existing.ID != p.ID {
		return fmt.Errorf("provider %q already exists", newName)
	}
	p.Name = newName
	return nil
}

// UpdateKey updates a key's name and/or group while preserving its immutable ID.
func (d *Data) UpdateKey(keyID string, newName *string, newGroup *string) (*Key, error) {
	p, k := d.FindKeyByID(keyID)
	if p == nil || k == nil {
		return nil, fmt.Errorf("key %q not found", keyID)
	}
	if newName != nil {
		n := strings.TrimSpace(*newName)
		if err := checkName(n); err != nil {
			return nil, err
		}
		if n != k.Name {
			if existing := p.FindKey(n); existing != nil && existing.ID != k.ID {
				return nil, fmt.Errorf("key %s/%s already exists", p.Name, n)
			}
			k.Name = n
		}
	}
	if newGroup != nil {
		k.Group = strings.TrimSpace(*newGroup)
	}
	return k, nil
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

// FindAgentByTypePathProfile looks up an existing agent instance by its
// discovered identity (Type, ConfigPath, Profile).
func (d *Data) FindAgentByTypePathProfile(agentType AgentType, configPath, profile string) *AgentConfig {
	for i := range d.Agents {
		if d.Agents[i].Type == agentType &&
			d.Agents[i].ConfigPath == configPath &&
			d.Agents[i].Profile == profile {
			return &d.Agents[i]
		}
	}
	return nil
}

// AddAgent registers a new agent instance with its own immutable ID and
// dedicated gateway key reference. (Name, Profile) must be unique.
func (d *Data) AddAgent(name string, agentType AgentType, configPath, profile string, source AgentSource) (AgentConfig, error) {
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
	if source == "" {
		source = AgentSourceManual
	}
	id, err := newID("agt")
	if err != nil {
		return AgentConfig{}, err
	}
	cfg := AgentConfig{
		ID:            id,
		Name:          name,
		Type:          agentType,
		ConfigPath:    configPath,
		Profile:       profile,
		Source:        source,
		GatewayKeyRef: "gateway:" + id,
	}
	d.Agents = append(d.Agents, cfg)
	return cfg, nil
}

// RenameAgent updates an agent's human-friendly name without changing its
// immutable ID or gateway key reference.
func (d *Data) RenameAgent(idOrRef, newName string) error {
	if err := checkName(newName); err != nil {
		return err
	}
	a := d.FindAgent(idOrRef)
	if a == nil {
		return fmt.Errorf("agent %q not found", idOrRef)
	}
	if a.Name == newName {
		return nil
	}
	if existing := d.FindAgentByNameProfile(newName, a.Profile); existing != nil && existing.ID != a.ID {
		if a.Profile != "" {
			return fmt.Errorf("agent %s/%s already exists", newName, a.Profile)
		}
		return fmt.Errorf("agent %q already exists", newName)
	}
	a.Name = newName
	return nil
}

// SetAgentConfigPath sets (or clears when empty) an agent's config file path.
func (d *Data) SetAgentConfigPath(idOrRef, configPath string) error {
	a := d.FindAgent(idOrRef)
	if a == nil {
		return fmt.Errorf("agent %q not found", idOrRef)
	}
	a.ConfigPath = configPath
	return nil
}

// SetAgentManaged marks an agent as managed or unmanaged.
func (d *Data) SetAgentManaged(idOrRef string, managed bool) error {
	a := d.FindAgent(idOrRef)
	if a == nil {
		return fmt.Errorf("agent %q not found", idOrRef)
	}
	a.Managed = managed
	if managed {
		a.Hidden = false
	}
	return nil
}

// SetAgentHidden hides or unhides an agent instance.
func (d *Data) SetAgentHidden(idOrRef string, hidden bool) error {
	a := d.FindAgent(idOrRef)
	if a == nil {
		return fmt.Errorf("agent %q not found", idOrRef)
	}
	a.Hidden = hidden
	if hidden {
		a.Managed = false
	}
	return nil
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

// ResolveModelRef resolves a user-supplied model specification into a ModelRef.
// Accepted formats:
//   - <key_id>/<model_id>
//   - <provider>/<key>/<model_id>
//   - <provider>/<model_id> (when unambiguous across the provider's keys)
func (d *Data) ResolveModelRef(spec string) (ModelRef, *Provider, *Key, *Model, error) {
	spec = strings.TrimSpace(spec)
	first, rest, ok := strings.Cut(spec, "/")
	if !ok || first == "" || rest == "" {
		return ModelRef{}, nil, nil, nil, fmt.Errorf("invalid model %q: expected <provider>/<model> or <provider>/<key>/<model>", spec)
	}

	// 1. Try immutable key ID: <key_id>/<model_id>
	if p, k := d.FindKeyByID(first); k != nil {
		if m := findModel(k, rest); m != nil {
			return ModelRef{KeyID: k.ID, ModelID: m.ID}, p, k, m, nil
		}
		return ModelRef{}, nil, nil, nil, fmt.Errorf("model %q not found in key %s/%s", rest, p.Name, k.Name)
	}

	p := d.FindProvider(first)
	if p == nil {
		return ModelRef{}, nil, nil, nil, fmt.Errorf("provider %q not found", first)
	}

	// 2. Try <provider>/<key>/<model_id>
	if kname, modelID, hasSlash := strings.Cut(rest, "/"); hasSlash && kname != "" && modelID != "" {
		if k := p.FindKey(kname); k != nil {
			if m := findModel(k, modelID); m != nil {
				return ModelRef{KeyID: k.ID, ModelID: m.ID}, p, k, m, nil
			}
			return ModelRef{}, nil, nil, nil, fmt.Errorf("model %q not found in key %s/%s", modelID, p.Name, k.Name)
		}
	}

	// 3. Try <provider>/<model_id> across keys of p (preferring enabled matches).
	type match struct {
		key   *Key
		model *Model
	}
	var allMatches, enabledMatches []match
	for i := range p.Keys {
		k := &p.Keys[i]
		if m := findModel(k, rest); m != nil {
			allMatches = append(allMatches, match{key: k, model: m})
			if m.Enabled {
				enabledMatches = append(enabledMatches, match{key: k, model: m})
			}
		}
	}
	candidates := enabledMatches
	if len(candidates) == 0 {
		candidates = allMatches
	}
	if len(candidates) == 0 {
		return ModelRef{}, nil, nil, nil, fmt.Errorf("model %q not found in provider %q", rest, p.Name)
	}
	if len(candidates) > 1 {
		var keyNames []string
		for _, c := range candidates {
			keyNames = append(keyNames, p.Name+"/"+c.key.Name+"/"+c.model.ID)
		}
		return ModelRef{}, nil, nil, nil, fmt.Errorf("model %q matches multiple keys in %q; specify one of: %s", rest, p.Name, strings.Join(keyNames, ", "))
	}
	m := candidates[0]
	return ModelRef{KeyID: m.key.ID, ModelID: m.model.ID}, p, m.key, m.model, nil
}

// FormatModelRef renders a ModelRef as "<provider>/<key>/<model_id>", falling
// back to "<key_id>/<model_id>" if the owning key no longer exists.
func (d *Data) FormatModelRef(ref ModelRef) string {
	p, k := d.FindKeyByID(ref.KeyID)
	if p == nil || k == nil {
		return ref.KeyID + "/" + ref.ModelID
	}
	if len(p.Keys) == 1 {
		return p.Name + "/" + ref.ModelID
	}
	return p.Name + "/" + k.Name + "/" + ref.ModelID
}

// IsMultiModelAgent reports whether agentType writes a full list of visible
// models into its configuration files (opencode, pi, dsh).
func (t AgentType) IsMultiModelAgent() bool {
	return t == AgentOpenCode || t == AgentPi || t == AgentDSH
}

// EffectiveAgentModelRefs returns the ordered list of model refs that should be
// active for agent. For multi-model agents (opencode, pi, dsh), this includes
// all enabled, protocol-compatible models across enabled providers/keys that
// are not in agent.HiddenModels, ordered by agent.ModelOrder when present.
// For other agents, it returns agent.Models excluding agent.HiddenModels.
func (d *Data) EffectiveAgentModelRefs(agent *AgentConfig) []ModelRef {
	if agent == nil {
		return nil
	}
	hidden := map[ModelRef]bool{}
	for _, h := range agent.HiddenModels {
		hidden[h] = true
	}
	if !agent.Type.IsMultiModelAgent() && agent.Type != AgentOther {
		out := make([]ModelRef, 0, len(agent.Models))
		for _, ref := range agent.Models {
			if !hidden[ref] {
				out = append(out, ref)
			}
		}
		return out
	}

	var refs []ModelRef
	for i := range d.Providers {
		p := &d.Providers[i]
		if p.Disabled {
			continue
		}
		for j := range p.Keys {
			k := &p.Keys[j]
			if k.Disabled {
				continue
			}
			for mIdx := range k.Models {
				m := &k.Models[mIdx]
				if !m.Enabled || !agent.Type.SupportsModel(*m) {
					continue
				}
				ref := ModelRef{KeyID: k.ID, ModelID: m.ID}
				if hidden[ref] {
					continue
				}
				refs = append(refs, ref)
			}
		}
	}
	if len(agent.ModelOrder) > 0 && len(refs) > 1 {
		orderIdx := make(map[ModelRef]int, len(agent.ModelOrder))
		for i, r := range agent.ModelOrder {
			orderIdx[r] = i
		}
		slices.SortStableFunc(refs, func(a, b ModelRef) int {
			ia, oka := orderIdx[a]
			ib, okb := orderIdx[b]
			switch {
			case oka && okb:
				return ia - ib
			case oka:
				return -1
			case okb:
				return 1
			default:
				return 0
			}
		})
	}
	return refs
}

// AddAgentModel adds an enabled, protocol-compatible model to an agent's model list.
func (d *Data) AddAgentModel(idOrRef string, ref ModelRef) error {
	a := d.FindAgent(idOrRef)
	if a == nil {
		return fmt.Errorf("agent %q not found", idOrRef)
	}
	if err := d.validateAgentModel(a, ref); err != nil {
		return err
	}
	if !slices.Contains(a.Models, ref) {
		a.Models = append(a.Models, ref)
	}
	return nil
}

// RemoveAgentModel removes a model from an agent's model list and clears
// DefaultModel if it pointed to the removed model.
func (d *Data) RemoveAgentModel(idOrRef string, ref ModelRef) error {
	a := d.FindAgent(idOrRef)
	if a == nil {
		return fmt.Errorf("agent %q not found", idOrRef)
	}
	a.Models = slices.DeleteFunc(a.Models, func(x ModelRef) bool { return x == ref })
	if a.DefaultModel != nil && *a.DefaultModel == ref {
		a.DefaultModel = nil
	}
	return nil
}

// SetAgentDefaultModel sets an agent's default model (also ensuring it is in Models).
func (d *Data) SetAgentDefaultModel(idOrRef string, ref ModelRef) error {
	a := d.FindAgent(idOrRef)
	if a == nil {
		return fmt.Errorf("agent %q not found", idOrRef)
	}
	if a.Type == AgentOther {
		return fmt.Errorf("other agents do not support a default model")
	}
	if err := d.validateAgentModel(a, ref); err != nil {
		return err
	}
	r := ref
	a.DefaultModel = &r
	if !slices.Contains(a.Models, ref) {
		a.Models = append(a.Models, ref)
	}
	return nil
}

func (d *Data) validateAgentModel(a *AgentConfig, ref ModelRef) error {
	p, k := d.FindKeyByID(ref.KeyID)
	if p == nil || k == nil {
		return fmt.Errorf("key %q not found", ref.KeyID)
	}
	if p.Disabled {
		return fmt.Errorf("provider %q is disabled", p.Name)
	}
	if k.Disabled {
		return fmt.Errorf("key %s/%s is disabled", p.Name, k.Name)
	}
	m := findModel(k, ref.ModelID)
	if m == nil {
		return fmt.Errorf("model %q not found in key %s/%s", ref.ModelID, p.Name, k.Name)
	}
	if !m.Enabled {
		return fmt.Errorf("model %s/%s/%s is not enabled (enable it with `key models %s/%s --enable %s`)", p.Name, k.Name, m.ID, p.Name, k.Name, m.ID)
	}
	if !a.Type.SupportsModel(*m) {
		return fmt.Errorf("model %q (protocols: %v) is not compatible with %s (allowed: %v)", m.ID, m.Protocols, a.Type, a.Type.AllowedProtocols())
	}
	return nil
}

func findModel(k *Key, modelID string) *Model {
	for i := range k.Models {
		if k.Models[i].ID == modelID {
			return &k.Models[i]
		}
	}
	return nil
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
			k.Models[i].SetUserOverride(FieldProtocols, true)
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

// ReorderProviders reorders d.Providers according to ids, appending any omitted items at the end.
func (d *Data) ReorderProviders(ids []string) {
	byID := make(map[string]Provider, len(d.Providers))
	for _, p := range d.Providers {
		byID[p.ID] = p
	}
	seen := make(map[string]bool, len(ids))
	out := make([]Provider, 0, len(d.Providers))
	for _, id := range ids {
		if p, ok := byID[id]; ok && !seen[id] {
			out = append(out, p)
			seen[id] = true
		}
	}
	for _, p := range d.Providers {
		if !seen[p.ID] {
			out = append(out, p)
		}
	}
	d.Providers = out
}

// ReorderKeys reorders a provider's Keys according to ids, appending any omitted items at the end.
func (p *Provider) ReorderKeys(ids []string) {
	byID := make(map[string]Key, len(p.Keys))
	for _, k := range p.Keys {
		byID[k.ID] = k
	}
	seen := make(map[string]bool, len(ids))
	out := make([]Key, 0, len(p.Keys))
	for _, id := range ids {
		if k, ok := byID[id]; ok && !seen[id] {
			out = append(out, k)
			seen[id] = true
		}
	}
	for _, k := range p.Keys {
		if !seen[k.ID] {
			out = append(out, k)
		}
	}
	p.Keys = out
}

// ReorderAgents reorders d.Agents according to ids, appending any omitted items at the end.
func (d *Data) ReorderAgents(ids []string) {
	byID := make(map[string]AgentConfig, len(d.Agents))
	for _, a := range d.Agents {
		byID[a.ID] = a
	}
	seen := make(map[string]bool, len(ids))
	out := make([]AgentConfig, 0, len(d.Agents))
	for _, id := range ids {
		if a, ok := byID[id]; ok && !seen[id] {
			out = append(out, a)
			seen[id] = true
		}
	}
	for _, a := range d.Agents {
		if !seen[a.ID] {
			out = append(out, a)
		}
	}
	d.Agents = out
}

func checkName(name string) error {
	if name == "" || strings.ContainsAny(name, "/ \t\n") {
		return fmt.Errorf("invalid name %q: must be non-empty without '/' or spaces", name)
	}
	return nil
}
