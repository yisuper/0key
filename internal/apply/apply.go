package apply

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/agent-0key/agent-0key/internal/backup"
	"github.com/agent-0key/agent-0key/internal/store"
)

// FileChange describes the planned or executed change to a single config file.
type FileChange struct {
	Path    string      `json:"path"`
	Before  string      `json:"before,omitempty"`
	After   string      `json:"after"`
	Mode    os.FileMode `json:"mode"`
	Changed bool        `json:"changed"`
}

// Result summarizes applying configuration for one agent instance.
type Result struct {
	AgentID          string       `json:"agent_id"`
	AgentName        string       `json:"agent_name"`
	Skipped          bool         `json:"skipped,omitempty"`
	SkipReason       string       `json:"skip_reason,omitempty"`
	BackupID         string       `json:"backup_id,omitempty"`
	Files            []FileChange `json:"files,omitempty"`
	NeedsRestart     bool         `json:"needs_restart,omitempty"`
	EffectHint       string       `json:"effect_hint,omitempty"`
	ExternalModified []string     `json:"external_modified,omitempty"`
}

// Options controls Apply behavior.
type Options struct {
	DryRun      bool
	DirectMode  bool
	GatewayPort int
	BinaryPath  string // command name for apiKeyHelper / auth.command / !command (default: "agent-0key")
	Action      string // backup action label (default: "apply")
	Summary     string // backup summary
}

type resolvedModel struct {
	Ref       store.ModelRef
	ExposedID string
	Provider  *store.Provider
	Key       *store.Key
	Model     *store.Model
}

// Apply computes and (unless opts.DryRun) writes configuration files for agent.
func Apply(s *store.Store, d *store.Data, agent *store.AgentConfig, opts Options) (*Result, error) {
	if agent == nil {
		return nil, errors.New("agent is nil")
	}
	res := &Result{
		AgentID:   agent.ID,
		AgentName: agent.Ref(),
	}
	if agent.ConfigPath == "" {
		res.Skipped = true
		res.SkipReason = "config_path is empty (managed manually)"
		return res, nil
	}

	port := opts.GatewayPort
	if port <= 0 {
		port = d.GatewayPort
		if port <= 0 {
			port = store.DefaultGatewayPort
		}
	}
	direct := opts.DirectMode || d.GatewayDisabled
	bin := opts.BinaryPath
	if bin == "" {
		bin = "agent-0key"
	}

	ctx := adapterContext{
		store:      s,
		data:       d,
		agent:      agent,
		port:       port,
		direct:     direct,
		binaryPath: bin,
		models:     resolveAgentModels(d, agent),
	}

	var (
		changes      []FileChange
		needsRestart bool
		err          error
	)
	switch agent.Type {
	case store.AgentClaudeCode:
		changes, needsRestart, err = planClaude(ctx)
	case store.AgentCodex:
		changes, needsRestart, err = planCodex(ctx)
	case store.AgentOpenCode:
		changes, needsRestart, err = planOpenCode(ctx)
	case store.AgentPi:
		changes, needsRestart, err = planPi(ctx)
	case store.AgentDSH:
		changes, needsRestart, err = planDSH(ctx)
	default:
		return nil, fmt.Errorf("unsupported agent type %q", agent.Type)
	}
	if err != nil {
		return nil, err
	}

	mgr := backup.NewManager(s.Dir)
	paths := make([]string, 0, len(changes))
	anyChanged := false
	for i := range changes {
		paths = append(paths, changes[i].Path)
		if mod, _ := mgr.HasExternalModification(agent.ID, changes[i].Path); mod {
			res.ExternalModified = append(res.ExternalModified, changes[i].Path)
		}
		if changes[i].Before != changes[i].After {
			changes[i].Changed = true
			anyChanged = true
		}
	}
	res.Files = changes
	res.NeedsRestart = needsRestart
	res.EffectHint = effectHintFor(agent.Type, needsRestart)

	if opts.DryRun || !anyChanged {
		return res, nil
	}

	backupCfg := d.EffectiveBackupSettings()
	if backupCfg.AgentBackupEnabled {
		action := opts.Action
		if action == "" {
			action = "apply"
		}
		summary := opts.Summary
		if summary == "" {
			summary = "apply " + agent.Ref()
		}
		snap, err := mgr.Snapshot(agent.ID, agent.Ref(), action, summary, paths)
		if err != nil {
			return nil, fmt.Errorf("backup before apply: %w", err)
		}
		if snap != nil {
			res.BackupID = snap.ID
		}
		if backupCfg.AgentBackupRetainCount > 0 {
			_, _ = mgr.Prune(backupCfg.AgentBackupRetainCount)
		}
	}

	for _, ch := range changes {
		if !ch.Changed {
			continue
		}
		if err := atomicWriteFile(ch.Path, []byte(ch.After), ch.Mode); err != nil {
			return nil, fmt.Errorf("write %s: %w", ch.Path, err)
		}
	}
	_ = mgr.RecordApplied(agent.ID, paths)
	return res, nil
}

// RestoreOriginal restores the earliest pre-managed backup for agent (used on disable).
// Returns the restored backup ID (empty if no backup existed).
func RestoreOriginal(s *store.Store, agent *store.AgentConfig) (string, error) {
	if agent == nil || agent.ConfigPath == "" {
		return "", nil
	}
	mgr := backup.NewManager(s.Dir)
	entries, err := mgr.List(agent.ID)
	if err != nil || len(entries) == 0 {
		return "", err
	}
	// Entries are newest-first; pick the oldest non-pre-restore backup.
	target := entries[len(entries)-1]
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Action != "pre-restore" {
			target = entries[i]
			break
		}
	}
	if _, err := mgr.Restore(target.ID); err != nil {
		return "", err
	}
	return target.ID, nil
}

// RestoreAllManagedForQuit restores pre-takeover configs for all managed agents
// before quitting, and records their IDs in d.PendingRetakeover so the next
// startup silently re-takes them over.
func RestoreAllManagedForQuit(s *store.Store, d *store.Data) ([]string, error) {
	var restored []string
	seen := map[string]bool{}
	for _, id := range d.PendingRetakeover {
		seen[id] = true
	}
	for i := range d.Agents {
		a := &d.Agents[i]
		if !a.Managed || a.Hidden || a.ConfigPath == "" {
			continue
		}
		if bakID, err := RestoreOriginal(s, a); err == nil && bakID != "" {
			restored = append(restored, a.ID)
			if !seen[a.ID] {
				d.PendingRetakeover = append(d.PendingRetakeover, a.ID)
				seen[a.ID] = true
			}
		}
	}
	if err := s.Save(d); err != nil {
		return restored, err
	}
	return restored, nil
}

// SilentRetakeover silently re-applies 0key configs for agents that were
// temporarily restored on the previous quit, then clears PendingRetakeover.
func SilentRetakeover(s *store.Store) (int, error) {
	d, err := s.Load()
	if err != nil {
		return 0, err
	}
	if len(d.PendingRetakeover) == 0 {
		return 0, nil
	}
	applied := 0
	for _, id := range d.PendingRetakeover {
		a := d.FindAgentByID(id)
		if a == nil || !a.Managed || a.Hidden || a.ConfigPath == "" {
			continue
		}
		if _, err := Apply(s, d, a, Options{
			Action:  "retakeover",
			Summary: "silent re-takeover on startup",
		}); err == nil {
			applied++
		}
	}
	d.PendingRetakeover = nil
	if err := s.Save(d); err != nil {
		return applied, err
	}
	return applied, nil
}

type adapterContext struct {
	store      *store.Store
	data       *store.Data
	agent      *store.AgentConfig
	port       int
	direct     bool
	binaryPath string
	models     []resolvedModel
}

func (c adapterContext) gatewayBaseNoV1() string {
	return fmt.Sprintf("http://127.0.0.1:%d", c.port)
}

func (c adapterContext) gatewayBaseV1() string {
	return fmt.Sprintf("http://127.0.0.1:%d/v1", c.port)
}

func (c adapterContext) defaultModel() *resolvedModel {
	if c.agent.DefaultModel != nil {
		for i := range c.models {
			if c.models[i].Ref == *c.agent.DefaultModel {
				return &c.models[i]
			}
		}
	}
	if len(c.models) > 0 {
		return &c.models[0]
	}
	return nil
}

func (c adapterContext) gatewayKey() (string, error) {
	return c.store.EnsureGatewayKey(c.agent.GatewayKeyRef)
}

func (c adapterContext) upstreamKey(m *resolvedModel) (string, error) {
	return c.store.GetSecret(m.Key.SecretRef)
}

func resolveAgentModels(d *store.Data, agent *store.AgentConfig) []resolvedModel {
	hidden := map[store.ModelRef]bool{}
	for _, h := range agent.HiddenModels {
		hidden[h] = true
	}
	// Count occurrences of each visible ModelID to decide whether disambiguation is needed.
	counts := map[string]int{}
	for _, ref := range agent.Models {
		if hidden[ref] {
			continue
		}
		counts[ref.ModelID]++
	}
	var out []resolvedModel
	for _, ref := range agent.Models {
		if hidden[ref] {
			continue
		}
		p, k := d.FindKeyByID(ref.KeyID)
		if p == nil || k == nil || p.Disabled || k.Disabled {
			continue
		}
		var m *store.Model
		for i := range k.Models {
			if k.Models[i].ID == ref.ModelID {
				m = &k.Models[i]
				break
			}
		}
		if m == nil || !m.Enabled || !agent.Type.SupportsModel(*m) {
			continue
		}
		exposed := m.ID
		if counts[m.ID] > 1 {
			exposed = d.FormatModelRef(ref)
		}
		out = append(out, resolvedModel{
			Ref:       ref,
			ExposedID: exposed,
			Provider:  p,
			Key:       k,
			Model:     m,
		})
	}
	return out
}

func readExistingFile(path string, defaultMode os.FileMode) (content string, mode os.FileMode, err error) {
	mode = defaultMode
	fi, statErr := os.Stat(path)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return "", mode, nil
		}
		return "", mode, statErr
	}
	if fi.IsDir() {
		return "", mode, fmt.Errorf("%s is a directory", path)
	}
	mode = fi.Mode().Perm()
	b, err := os.ReadFile(path)
	if err != nil {
		return "", mode, err
	}
	return string(b), mode, nil
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// TargetPaths returns the config file paths managed for agent.
func TargetPaths(agent *store.AgentConfig) []string {
	if agent == nil || agent.ConfigPath == "" {
		return nil
	}
	target := agent.ConfigPath
	switch agent.Type {
	case store.AgentClaudeCode:
		if isDir(target) || filepath.Ext(target) == "" {
			return []string{filepath.Join(target, "settings.json")}
		}
		return []string{target}
	case store.AgentCodex:
		if isDir(target) || filepath.Ext(target) == "" {
			if agent.Profile != "" {
				return []string{filepath.Join(target, agent.Profile+".config.toml")}
			}
			return []string{filepath.Join(target, "config.toml")}
		}
		return []string{target}
	case store.AgentOpenCode:
		if isDir(target) || filepath.Ext(target) == "" {
			jsonc := filepath.Join(target, "opencode.jsonc")
			plain := filepath.Join(target, "opencode.json")
			if _, err := os.Stat(jsonc); err == nil {
				return []string{jsonc}
			}
			return []string{plain}
		}
		return []string{target}
	case store.AgentPi:
		dir := target
		if !isDir(dir) && filepath.Ext(dir) != "" {
			dir = filepath.Dir(dir)
		}
		return []string{
			filepath.Join(dir, "models.json"),
			filepath.Join(dir, "settings.json"),
		}
	case store.AgentDSH:
		patchPath := target
		dshHome := target
		if isDir(patchPath) || filepath.Ext(patchPath) == "" {
			patchPath = filepath.Join(patchPath, "cordis.patch.yml")
		} else {
			dshHome = filepath.Dir(patchPath)
		}
		return []string{
			patchPath,
			filepath.Join(dshHome, ".credentials.yaml"),
		}
	default:
		return []string{target}
	}
}

// SnapshotAgent takes an on-demand backup of agent's config files.
func SnapshotAgent(s *store.Store, agent *store.AgentConfig, summary string) (*backup.Entry, error) {
	paths := TargetPaths(agent)
	if len(paths) == 0 {
		return nil, fmt.Errorf("agent %q has no config_path", agent.Ref())
	}
	if summary == "" {
		summary = "manual backup of " + agent.Ref()
	}
	mgr := backup.NewManager(s.Dir)
	return mgr.Snapshot(agent.ID, agent.Ref(), "manual", summary, paths)
}

func effectHintFor(agentType store.AgentType, needsRestart bool) string {
	switch agentType {
	case store.AgentClaudeCode:
		if needsRestart {
			return "Restart Claude Code to take effect"
		}
	case store.AgentCodex:
		if needsRestart {
			return "Start a new session or restart Codex to take effect"
		}
	case store.AgentPi:
		if needsRestart {
			return "Start a new session or restart pi to take effect"
		}
	case store.AgentOpenCode:
		return "Applies to new sessions (existing sessions keep their current model)"
	case store.AgentDSH:
		return "Applies to new sessions (existing sessions keep their current model)"
	}
	return ""
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if perm == 0 {
		perm = 0o600
	}
	tmp := path + ".0key.tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func ensureTrailingNewline(b []byte) string {
	if len(b) == 0 || !bytes.HasSuffix(b, []byte("\n")) {
		b = append(b, '\n')
	}
	return string(b)
}
