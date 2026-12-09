package backup

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

const (
	AppBundleFormatVersion          = 1
	EncryptedAppBundleFormatVersion = 2
)

// ErrBackupPasswordRequired is returned when importing an encrypted backup without a password.
var ErrBackupPasswordRequired = errors.New("backup file is encrypted; password is required")

// RestoreScope controls which parts of an AppBundle are restored.
type RestoreScope string

const (
	RestoreScopeAll       RestoreScope = "all"
	RestoreScopeProviders RestoreScope = "providers"
	RestoreScopeAgents    RestoreScope = "agents"
)

// ParseRestoreScope normalizes a scope string, defaulting empty to RestoreScopeAll.
func ParseRestoreScope(raw string) (RestoreScope, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(RestoreScopeAll):
		return RestoreScopeAll, nil
	case string(RestoreScopeProviders):
		return RestoreScopeProviders, nil
	case string(RestoreScopeAgents):
		return RestoreScopeAgents, nil
	default:
		return "", fmt.Errorf("invalid restore scope %q (expected all, providers, or agents)", raw)
	}
}

// RestoreOptions configures how a backup is restored or imported.
type RestoreOptions struct {
	Scope           RestoreScope
	MapHomeDir      bool
	TargetOS        string // defaults to runtime.GOOS when empty
	TargetHomeDir   string // defaults to os.UserHomeDir() when empty
	DecryptPassword string // required when importing an encrypted export bundle
}

// AppBundle is a portable snapshot of 0key's own configuration (data.json
// and optionally secrets.json). Local backups store EncryptedSecrets (the
// verbatim encrypted v2 vault envelope) so plaintext secrets never touch disk.
type AppBundle struct {
	FormatVersion    int               `json:"format_version"`
	ExportedAt       time.Time         `json:"exported_at"`
	OS               string            `json:"os,omitempty"`
	HomeDir          string            `json:"home_dir,omitempty"`
	Summary          string            `json:"summary,omitempty"`
	Reason           string            `json:"reason,omitempty"`
	IncludeKeys      bool              `json:"include_keys"`
	Data             store.Data        `json:"data"`
	Secrets          map[string]string `json:"secrets,omitempty"`
	EncryptedSecrets json.RawMessage   `json:"encrypted_secrets,omitempty"`
}

// EncryptedAppBundle is the password-encrypted export envelope (format_version 2).
type EncryptedAppBundle struct {
	FormatVersion  int       `json:"format_version"`
	Encrypted      bool      `json:"encrypted"`
	ExportedAt     time.Time `json:"exported_at"`
	OS             string    `json:"os,omitempty"`
	HomeDir        string    `json:"home_dir,omitempty"`
	IncludeKeys    bool      `json:"include_keys"`
	KDF            string    `json:"kdf"`
	KDFIterations  int       `json:"kdf_iterations"`
	KDFMemoryKiB   int       `json:"kdf_memory_kib,omitempty"`
	KDFParallelism int       `json:"kdf_parallelism,omitempty"`
	Salt           string    `json:"salt"`
	Ciphertext     string    `json:"ciphertext"`
}

// AppBackupEntry summarizes one local app config backup stored in <backupBaseDir>/app-backups/.
type AppBackupEntry struct {
	ID          string    `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	OS          string    `json:"os,omitempty"`
	HomeDir     string    `json:"home_dir,omitempty"`
	Summary     string    `json:"summary"`
	Providers   int       `json:"providers"`
	Keys        int       `json:"keys"`
	Models      int       `json:"models"`
	Agents      int       `json:"agents"`
	IncludeKeys bool      `json:"include_keys"`
}

// AppManager manages backups, exports, and imports of 0key's own configuration.
type AppManager struct {
	Dir string
}

// NewAppManager returns an AppManager storing snapshots under filepath.Join(baseDir, "app-backups").
func NewAppManager(baseDir string) *AppManager {
	return &AppManager{Dir: filepath.Join(baseDir, "app-backups")}
}

var saveHookOnce sync.Once

// EnableSaveHook installs the backup-on-change hook on store.Save and the
// backup-rewrap hook on master password / KDF changes once per process.
func EnableSaveHook() {
	saveHookOnce.Do(func() {
		store.RegisterSaveHook(func(s *store.Store, prev, next *store.Data) {
			if s == nil || next == nil {
				return
			}
			summary := SummarizeDataDiff(prev, next)
			if summary == "" {
				return
			}
			cfg := next.EffectiveBackupSettings()
			mgr := NewAppManager(s.BackupBaseDir())
			_, _ = mgr.CreateWithSummary(s, "change", summary, true, cfg.AppBackupRetainCount)
		})
		store.RegisterVaultRewrapHook(func(s *store.Store) {
			if s == nil {
				return
			}
			mgr := NewAppManager(s.BackupBaseDir())
			_, _ = mgr.RewrapEncryptedBackups(s)
		})
	})
}

// RewrapEncryptedBackups updates the encrypted_secrets header (KDF, salt, and
// protected_key) in all local app backup snapshots belonging to s's vault so
// that old master passwords or deprecated KDF headers no longer remain on disk.
// Historical encrypted secret entries in each snapshot are preserved intact.
func (m *AppManager) RewrapEncryptedBackups(s *store.Store) (int, error) {
	if s == nil {
		return 0, nil
	}
	files, err := os.ReadDir(m.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	updated := 0
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		p := filepath.Join(m.Dir, f.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var bundle AppBundle
		if err := json.Unmarshal(b, &bundle); err != nil {
			continue
		}
		if len(bundle.EncryptedSecrets) == 0 {
			continue
		}
		nextEnv, changed, err := s.RewrapRawSecretsEnvelope(bundle.EncryptedSecrets)
		if err != nil || !changed {
			continue
		}
		bundle.EncryptedSecrets = nextEnv
		if err := writeJSON(p, &bundle); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

func countDataEntities(d *store.Data) (providers, keys, models, agents int) {
	if d == nil {
		return 0, 0, 0, 0
	}
	providers = len(d.Providers)
	for _, p := range d.Providers {
		keys += len(p.Keys)
		for _, k := range p.Keys {
			models += len(k.Models)
		}
	}
	agents = len(d.Agents)
	return providers, keys, models, agents
}

// BuildBundle constructs a portable AppBundle from the current store state.
// For local on-disk snapshots, prefer buildLocalBundle so encrypted vaults never
// write plaintext secrets to disk.
func BuildBundle(s *store.Store, reason, summary string, includeKeys bool) (*AppBundle, error) {
	return buildBundle(s, reason, summary, includeKeys, false)
}

func buildBundle(s *store.Store, reason, summary string, includeKeys, keepVaultEncrypted bool) (*AppBundle, error) {
	d, err := s.Load()
	if err != nil {
		return nil, err
	}
	homeDir, _ := os.UserHomeDir()
	bundle := &AppBundle{
		FormatVersion: AppBundleFormatVersion,
		ExportedAt:    time.Now().UTC(),
		OS:            runtime.GOOS,
		HomeDir:       homeDir,
		Reason:        reason,
		Summary:       summary,
		IncludeKeys:   includeKeys,
		Data:          *d,
	}
	if includeKeys {
		if keepVaultEncrypted {
			rawEnv, isEnc, err := s.ReadRawSecretsEnvelope()
			if err != nil {
				return nil, err
			}
			if isEnc {
				bundle.EncryptedSecrets = rawEnv
				return bundle, nil
			}
		}
		secs, err := s.ExportSecrets()
		if err != nil {
			return nil, err
		}
		bundle.Secrets = secs
	}
	return bundle, nil
}

// Export serializes the current store state as pretty JSON for download.
func (m *AppManager) Export(s *store.Store, includeKeys bool) ([]byte, error) {
	bundle, err := BuildBundle(s, "export", "Exported configuration", includeKeys)
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ExportEncrypted serializes the current store state and encrypts the entire
// bundle with exportPassword using PBKDF2-SHA256 + HKDF + AES-256-GCM.
func (m *AppManager) ExportEncrypted(s *store.Store, includeKeys bool, exportPassword string) ([]byte, error) {
	bundle, err := BuildBundle(s, "export", "Exported configuration", includeKeys)
	if err != nil {
		return nil, err
	}
	plainJSON, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	blob, err := store.EncryptWithPassword(exportPassword, plainJSON)
	if err != nil {
		return nil, err
	}
	env := EncryptedAppBundle{
		FormatVersion:  EncryptedAppBundleFormatVersion,
		Encrypted:      true,
		ExportedAt:     bundle.ExportedAt,
		OS:             bundle.OS,
		HomeDir:        bundle.HomeDir,
		IncludeKeys:    bundle.IncludeKeys,
		KDF:            blob.KDF,
		KDFIterations:  blob.KDFIterations,
		KDFMemoryKiB:   blob.KDFMemoryKiB,
		KDFParallelism: blob.KDFParallelism,
		Salt:           blob.Salt,
		Ciphertext:     blob.Ciphertext,
	}
	b, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Create writes a new local app backup snapshot under m.Dir.
func (m *AppManager) Create(s *store.Store, reason string, includeKeys bool, retainCount int) (*AppBackupEntry, error) {
	summary := "Manual backup"
	if reason == "pre-restore" {
		summary = "Before restore"
	} else if reason != "" && reason != "manual" {
		summary = reason
	}
	return m.CreateWithSummary(s, reason, summary, includeKeys, retainCount)
}

// CreateWithSummary writes a new local app backup snapshot with an explicit summary
// and prunes old snapshots beyond retainCount when retainCount > 0.
func (m *AppManager) CreateWithSummary(s *store.Store, reason, summary string, includeKeys bool, retainCount int) (*AppBackupEntry, error) {
	if reason == "" {
		reason = "manual"
	}
	if strings.TrimSpace(summary) == "" {
		summary = "Manual backup"
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	// Always preserve the encrypted vault envelope for local on-disk snapshots
	// so plaintext API keys are never written to app-backups/*.json.
	bundle, err := buildBundle(s, reason, summary, includeKeys, true)
	if err != nil {
		return nil, err
	}
	id, err := newAppBackupID()
	if err != nil {
		return nil, err
	}
	p := filepath.Join(m.Dir, id+".json")
	if err := writeJSON(p, bundle); err != nil {
		return nil, err
	}
	if retainCount > 0 {
		_, _ = m.Prune(retainCount)
	}
	provs, keys, models, agts := countDataEntities(&bundle.Data)
	return &AppBackupEntry{
		ID:          id,
		Timestamp:   bundle.ExportedAt,
		OS:          bundle.OS,
		HomeDir:     bundle.HomeDir,
		Summary:     bundle.Summary,
		Providers:   provs,
		Keys:        keys,
		Models:      models,
		Agents:      agts,
		IncludeKeys: bundle.IncludeKeys,
	}, nil
}

// List returns all local app config backups ordered newest-first.
func (m *AppManager) List() ([]AppBackupEntry, error) {
	files, err := os.ReadDir(m.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []AppBackupEntry{}, nil
		}
		return nil, err
	}
	out := make([]AppBackupEntry, 0, len(files))
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(f.Name(), ".json")
		p := filepath.Join(m.Dir, f.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var bundle AppBundle
		if err := json.Unmarshal(b, &bundle); err != nil {
			continue
		}
		ts := bundle.ExportedAt
		if ts.IsZero() {
			if fi, err := f.Info(); err == nil {
				ts = fi.ModTime()
			}
		}
		summary := strings.TrimSpace(bundle.Summary)
		if summary == "" {
			switch bundle.Reason {
			case "pre-restore":
				summary = "Before restore"
			case "auto":
				summary = "Automatic backup"
			default:
				summary = "Manual backup"
			}
		}
		provs, keys, models, agts := countDataEntities(&bundle.Data)
		out = append(out, AppBackupEntry{
			ID:          id,
			Timestamp:   ts,
			OS:          bundle.OS,
			HomeDir:     bundle.HomeDir,
			Summary:     summary,
			Providers:   provs,
			Keys:        keys,
			Models:      models,
			Agents:      agts,
			IncludeKeys: bundle.IncludeKeys,
		})
	}
	slices.SortFunc(out, func(a, b AppBackupEntry) int {
		if b.Timestamp.After(a.Timestamp) {
			return 1
		}
		if a.Timestamp.After(b.Timestamp) {
			return -1
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out, nil
}

// Restore restores a local app backup by ID, taking a pre-restore safety backup first.
func (m *AppManager) Restore(s *store.Store, id string) (*AppBackupEntry, error) {
	return m.RestoreWithOptions(s, id, RestoreOptions{Scope: RestoreScopeAll})
}

// RestoreWithOptions restores a local app backup by ID using opts, taking a
// pre-restore safety backup first.
func (m *AppManager) RestoreWithOptions(s *store.Store, id string, opts RestoreOptions) (*AppBackupEntry, error) {
	if !isSafeID(id) {
		return nil, fmt.Errorf("invalid backup id %q", id)
	}
	p := filepath.Join(m.Dir, id+".json")
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("app backup %q not found", id)
		}
		return nil, err
	}
	bundle, err := m.ImportWithOptions(s, b, opts)
	if err != nil {
		return nil, err
	}
	provs, keys, models, agts := countDataEntities(&bundle.Data)
	summary := bundle.Summary
	if summary == "" {
		summary = "Restored backup"
	}
	return &AppBackupEntry{
		ID:          id,
		Timestamp:   bundle.ExportedAt,
		OS:          bundle.OS,
		HomeDir:     bundle.HomeDir,
		Summary:     summary,
		Providers:   provs,
		Keys:        keys,
		Models:      models,
		Agents:      agts,
		IncludeKeys: bundle.IncludeKeys,
	}, nil
}

// Import validates raw JSON bytes as an AppBundle, takes a pre-restore safety
// snapshot, and restores data.json (and secrets.json when included).
func (m *AppManager) Import(s *store.Store, raw []byte) (*AppBundle, error) {
	return m.ImportWithOptions(s, raw, RestoreOptions{Scope: RestoreScopeAll})
}

// ImportWithOptions validates raw JSON bytes as an AppBundle, takes a
// pre-restore safety snapshot, and applies it according to opts.
func (m *AppManager) ImportWithOptions(s *store.Store, raw []byte, opts RestoreOptions) (*AppBundle, error) {
	scope, err := ParseRestoreScope(string(opts.Scope))
	if err != nil {
		return nil, err
	}

	// Detect password-encrypted export envelope (format_version 2, encrypted: true).
	var encProbe struct {
		Encrypted bool `json:"encrypted"`
	}
	if json.Unmarshal(raw, &encProbe) == nil && encProbe.Encrypted {
		if opts.DecryptPassword == "" {
			return nil, ErrBackupPasswordRequired
		}
		var encEnv EncryptedAppBundle
		if err := json.Unmarshal(raw, &encEnv); err != nil {
			return nil, fmt.Errorf("invalid encrypted backup file: %w", err)
		}
		plain, err := store.DecryptWithPassword(opts.DecryptPassword, &store.EncryptedBlob{
			KDF:            encEnv.KDF,
			KDFIterations:  encEnv.KDFIterations,
			KDFMemoryKiB:   encEnv.KDFMemoryKiB,
			KDFParallelism: encEnv.KDFParallelism,
			Salt:           encEnv.Salt,
			Ciphertext:     encEnv.Ciphertext,
		})
		if err != nil {
			return nil, err
		}
		raw = plain
	}

	var bundle AppBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return nil, fmt.Errorf("invalid backup file: %w", err)
	}
	if bundle.FormatVersion != AppBundleFormatVersion {
		return nil, fmt.Errorf("unsupported backup format version %d", bundle.FormatVersion)
	}
	if bundle.Data.Version <= 0 {
		bundle.Data.Version = 1
	}
	if bundle.Data.GatewayPort <= 0 {
		bundle.Data.GatewayPort = store.DefaultGatewayPort
	}
	// Take a safety snapshot before overwriting current state.
	_, _ = m.CreateWithSummary(s, "pre-restore", "Before restore", true, 0)

	// Resolve bundle secrets for selective scopes when stored as encrypted vault envelope.
	resolveBundleSecrets := func() (map[string]string, error) {
		if bundle.Secrets != nil {
			return bundle.Secrets, nil
		}
		if len(bundle.EncryptedSecrets) > 0 {
			return s.DecryptRawSecretsEnvelope(bundle.EncryptedSecrets)
		}
		return nil, nil
	}

	if opts.MapHomeDir && (scope == RestoreScopeAll || scope == RestoreScopeAgents) {
		targetOS := opts.TargetOS
		if targetOS == "" {
			targetOS = runtime.GOOS
		}
		targetHome := opts.TargetHomeDir
		if targetHome == "" {
			targetHome, _ = os.UserHomeDir()
		}
		bundle.Data.Agents = RemapAgentConfigPaths(bundle.Data.Agents, bundle.OS, bundle.HomeDir, targetOS, targetHome)
	}

	switch scope {
	case RestoreScopeProviders:
		cur, err := s.Load()
		if err != nil {
			return nil, fmt.Errorf("load current data.json: %w", err)
		}
		oldKeyRefs := collectProviderSecretRefs(cur.Providers)
		cur.Providers = bundle.Data.Providers
		if err := s.SaveWithoutHook(cur); err != nil {
			return nil, fmt.Errorf("restore providers to data.json: %w", err)
		}
		if bundle.IncludeKeys && (bundle.Secrets != nil || len(bundle.EncryptedSecrets) > 0) {
			bundleSecs, err := resolveBundleSecrets()
			if err != nil {
				return nil, fmt.Errorf("decrypt backup provider secrets: %w", err)
			}
			curSecrets, err := s.ExportSecrets()
			if err != nil {
				return nil, fmt.Errorf("load current secrets.json: %w", err)
			}
			for ref := range oldKeyRefs {
				delete(curSecrets, ref)
			}
			for ref := range curSecrets {
				if strings.HasPrefix(ref, "key:") {
					delete(curSecrets, ref)
				}
			}
			newKeyRefs := collectProviderSecretRefs(bundle.Data.Providers)
			for ref, val := range bundleSecs {
				if newKeyRefs[ref] || strings.HasPrefix(ref, "key:") {
					curSecrets[ref] = val
				}
			}
			if err := s.ReplaceSecrets(curSecrets); err != nil {
				return nil, fmt.Errorf("restore provider secrets: %w", err)
			}
		}
	case RestoreScopeAgents:
		cur, err := s.Load()
		if err != nil {
			return nil, fmt.Errorf("load current data.json: %w", err)
		}
		oldAgentRefs := collectAgentSecretRefs(cur.Agents)
		restoredAgents := pruneAgentsModelRefs(bundle.Data.Agents, cur.Providers)
		cur.Agents = restoredAgents
		cur.PendingRetakeover = filterAgentIDs(cur.PendingRetakeover, restoredAgents)
		bundle.Data.Agents = restoredAgents
		if err := s.SaveWithoutHook(cur); err != nil {
			return nil, fmt.Errorf("restore agents to data.json: %w", err)
		}
		if bundle.IncludeKeys && (bundle.Secrets != nil || len(bundle.EncryptedSecrets) > 0) {
			bundleSecs, err := resolveBundleSecrets()
			if err != nil {
				return nil, fmt.Errorf("decrypt backup agent secrets: %w", err)
			}
			curSecrets, err := s.ExportSecrets()
			if err != nil {
				return nil, fmt.Errorf("load current secrets.json: %w", err)
			}
			for ref := range oldAgentRefs {
				delete(curSecrets, ref)
			}
			newAgentRefs := collectAgentSecretRefs(restoredAgents)
			for ref, val := range bundleSecs {
				if newAgentRefs[ref] {
					curSecrets[ref] = val
				}
			}
			if err := s.ReplaceSecrets(curSecrets); err != nil {
				return nil, fmt.Errorf("restore agent secrets: %w", err)
			}
		}
	default:
		if err := s.SaveWithoutHook(&bundle.Data); err != nil {
			return nil, fmt.Errorf("restore data.json: %w", err)
		}
		if bundle.IncludeKeys {
			if len(bundle.EncryptedSecrets) > 0 {
				if err := s.RestoreRawSecretsEnvelope(bundle.EncryptedSecrets); err != nil {
					return nil, fmt.Errorf("restore encrypted secrets.json: %w", err)
				}
			} else if bundle.Secrets != nil {
				if err := s.ReplaceSecrets(bundle.Secrets); err != nil {
					return nil, fmt.Errorf("restore secrets.json: %w", err)
				}
			}
		}
	}
	return &bundle, nil
}

func collectProviderSecretRefs(providers []store.Provider) map[string]bool {
	refs := map[string]bool{}
	for _, p := range providers {
		for _, k := range p.Keys {
			if k.SecretRef != "" {
				refs[k.SecretRef] = true
			}
		}
	}
	return refs
}

func collectAgentSecretRefs(agents []store.AgentConfig) map[string]bool {
	refs := map[string]bool{}
	for _, a := range agents {
		if a.GatewayKeyRef != "" {
			refs[a.GatewayKeyRef] = true
		}
	}
	return refs
}

func filterAgentIDs(ids []string, agents []store.AgentConfig) []string {
	if len(ids) == 0 {
		return nil
	}
	valid := make(map[string]bool, len(agents))
	for _, a := range agents {
		valid[a.ID] = true
	}
	var out []string
	for _, id := range ids {
		if valid[id] {
			out = append(out, id)
		}
	}
	return out
}

// pruneAgentsModelRefs removes references to providers, keys, or models that
// do not exist in providers from each agent configuration.
func pruneAgentsModelRefs(agents []store.AgentConfig, providers []store.Provider) []store.AgentConfig {
	validModels := map[store.ModelRef]bool{}
	for _, p := range providers {
		for _, k := range p.Keys {
			for _, m := range k.Models {
				validModels[store.ModelRef{KeyID: k.ID, ModelID: m.ID}] = true
			}
		}
	}
	filterRefs := func(refs []store.ModelRef) []store.ModelRef {
		if len(refs) == 0 {
			return nil
		}
		var out []store.ModelRef
		for _, ref := range refs {
			if validModels[ref] {
				out = append(out, ref)
			}
		}
		return out
	}
	out := make([]store.AgentConfig, len(agents))
	for i, a := range agents {
		if a.DefaultModel != nil {
			if validModels[*a.DefaultModel] {
				refCopy := *a.DefaultModel
				a.DefaultModel = &refCopy
			} else {
				a.DefaultModel = nil
			}
		}
		a.Models = filterRefs(a.Models)
		a.ModelOrder = filterRefs(a.ModelOrder)
		a.HiddenModels = filterRefs(a.HiddenModels)
		if len(a.TierMap) > 0 {
			nextTier := map[string]store.ModelRef{}
			for tier, ref := range a.TierMap {
				if validModels[ref] {
					nextTier[tier] = ref
				}
			}
			if len(nextTier) > 0 {
				a.TierMap = nextTier
			} else {
				a.TierMap = nil
			}
		}
		out[i] = a
	}
	return out
}

// RemapAgentConfigPaths rewrites each agent's ConfigPath from the backup's
// source home directory to dstHome using dstOS path separators.
func RemapAgentConfigPaths(agents []store.AgentConfig, srcOS, srcHome, dstOS, dstHome string) []store.AgentConfig {
	if dstHome == "" || len(agents) == 0 {
		return agents
	}
	out := make([]store.AgentConfig, len(agents))
	for i, a := range agents {
		if a.ConfigPath != "" {
			a.ConfigPath = RemapHomePath(a.ConfigPath, srcOS, srcHome, dstOS, dstHome)
		}
		out[i] = a
	}
	return out
}

// RemapHomePath maps path from srcHome (or a standard home prefix for srcOS)
// onto dstHome using dstOS path separators. Paths outside the home directory
// are returned unchanged.
func RemapHomePath(path, srcOS, srcHome, dstOS, dstHome string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || strings.TrimSpace(dstHome) == "" {
		return path
	}
	normPath := strings.ReplaceAll(trimmed, "\\", "/")
	rel, matched := extractHomeRelPath(normPath, srcOS, srcHome)
	if !matched {
		return path
	}

	sep := "/"
	if dstOS == "windows" {
		sep = "\\"
	}
	cleanDst := strings.TrimRight(strings.TrimSpace(dstHome), "/\\")
	if dstOS == "windows" {
		cleanDst = strings.ReplaceAll(cleanDst, "/", "\\")
	} else {
		cleanDst = strings.ReplaceAll(cleanDst, "\\", "/")
	}
	if rel == "" {
		return cleanDst
	}
	var parts []string
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." {
			continue
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return cleanDst
	}
	return cleanDst + sep + strings.Join(parts, sep)
}

func extractHomeRelPath(normPath, srcOS, srcHome string) (string, bool) {
	if normPath == "~" {
		return "", true
	}
	if strings.HasPrefix(normPath, "~/") {
		return normPath[2:], true
	}
	if strings.TrimSpace(srcHome) != "" {
		normSrc := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(srcHome), "\\", "/"), "/")
		if normSrc != "" {
			caseInsensitive := srcOS == "windows" || (len(normSrc) >= 2 && normSrc[1] == ':')
			if caseInsensitive {
				if strings.EqualFold(normPath, normSrc) {
					return "", true
				}
				prefix := normSrc + "/"
				if len(normPath) >= len(prefix) && strings.EqualFold(normPath[:len(prefix)], prefix) {
					return normPath[len(prefix):], true
				}
			} else {
				if normPath == normSrc {
					return "", true
				}
				prefix := normSrc + "/"
				if strings.HasPrefix(normPath, prefix) {
					return normPath[len(prefix):], true
				}
			}
		}
	}
	// Fallback when srcHome is unavailable (e.g., older backup without home_dir).
	switch srcOS {
	case "darwin":
		if strings.HasPrefix(normPath, "/Users/") {
			rest := normPath[len("/Users/"):]
			if idx := strings.IndexByte(rest, '/'); idx >= 0 {
				return rest[idx+1:], true
			}
			if rest != "" {
				return "", true
			}
		}
	case "linux":
		if strings.HasPrefix(normPath, "/home/") {
			rest := normPath[len("/home/"):]
			if idx := strings.IndexByte(rest, '/'); idx >= 0 {
				return rest[idx+1:], true
			}
			if rest != "" {
				return "", true
			}
		}
		if normPath == "/root" {
			return "", true
		}
		if strings.HasPrefix(normPath, "/root/") {
			return normPath[len("/root/"):], true
		}
	case "windows":
		if len(normPath) >= 9 && normPath[1] == ':' && strings.EqualFold(normPath[2:9], "/Users/") {
			rest := normPath[9:]
			if idx := strings.IndexByte(rest, '/'); idx >= 0 {
				return rest[idx+1:], true
			}
			if rest != "" {
				return "", true
			}
		}
	}
	return "", false
}

// Delete removes one local app backup by ID.
func (m *AppManager) Delete(id string) error {
	if !isSafeID(id) {
		return fmt.Errorf("invalid backup id %q", id)
	}
	p := filepath.Join(m.Dir, id+".json")
	if err := os.Remove(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("app backup %q not found", id)
		}
		return err
	}
	return nil
}

// Prune removes the oldest app backups beyond maxCount (when maxCount > 0).
func (m *AppManager) Prune(maxCount int) (int, error) {
	if maxCount <= 0 {
		return 0, nil
	}
	entries, err := m.List()
	if err != nil || len(entries) <= maxCount {
		return 0, err
	}
	removed := 0
	for i := maxCount; i < len(entries); i++ {
		if err := os.Remove(filepath.Join(m.Dir, entries[i].ID+".json")); err == nil {
			removed++
		}
	}
	return removed, nil
}

// SummarizeDataDiff computes a concise human-readable summary of changes
// between prev and next. Returns "" when there are no meaningful changes.
func SummarizeDataDiff(prev, next *store.Data) string {
	if next == nil {
		return ""
	}
	if prev == nil {
		prev = &store.Data{Version: 1, GatewayPort: store.DefaultGatewayPort}
	}

	var notes []string

	// Compare providers & keys & models.
	prevProvs := make(map[string]store.Provider, len(prev.Providers))
	for _, p := range prev.Providers {
		prevProvs[p.ID] = p
	}
	nextProvs := make(map[string]store.Provider, len(next.Providers))
	for _, p := range next.Providers {
		nextProvs[p.ID] = p
	}
	for _, p := range next.Providers {
		old, existed := prevProvs[p.ID]
		if !existed {
			notes = append(notes, "Added provider "+p.Name)
			continue
		}
		if old.Name != p.Name {
			notes = append(notes, fmt.Sprintf("Renamed provider %s to %s", old.Name, p.Name))
		}
		if old.Disabled != p.Disabled {
			if p.Disabled {
				notes = append(notes, "Disabled provider "+p.Name)
			} else {
				notes = append(notes, "Enabled provider "+p.Name)
			}
		}
		notes = append(notes, summarizeKeysDiff(p.Name, old.Keys, p.Keys)...)
	}
	for _, p := range prev.Providers {
		if _, ok := nextProvs[p.ID]; !ok {
			notes = append(notes, "Deleted provider "+p.Name)
		}
	}

	// Compare agents.
	prevAgents := make(map[string]store.AgentConfig, len(prev.Agents))
	for _, a := range prev.Agents {
		prevAgents[a.ID] = a
	}
	nextAgents := make(map[string]store.AgentConfig, len(next.Agents))
	for _, a := range next.Agents {
		nextAgents[a.ID] = a
	}
	for _, a := range next.Agents {
		old, existed := prevAgents[a.ID]
		if !existed {
			notes = append(notes, "Added agent "+a.Ref())
			continue
		}
		if old.Name != a.Name {
			notes = append(notes, fmt.Sprintf("Renamed agent %s to %s", old.Name, a.Name))
		}
		if old.Managed != a.Managed {
			if a.Managed {
				notes = append(notes, "Enabled agent "+a.Ref())
			} else {
				notes = append(notes, "Disabled agent "+a.Ref())
			}
		}
		if old.Hidden != a.Hidden {
			if a.Hidden {
				notes = append(notes, "Hid agent "+a.Ref())
			} else {
				notes = append(notes, "Unhid agent "+a.Ref())
			}
		}
		if !sameModelRef(old.DefaultModel, a.DefaultModel) {
			if a.DefaultModel != nil {
				notes = append(notes, fmt.Sprintf("Switched %s to %s", a.Ref(), a.DefaultModel.ModelID))
			} else {
				notes = append(notes, "Cleared default model for "+a.Ref())
			}
		}
		if len(a.HiddenModels) != len(old.HiddenModels) {
			diff := len(a.HiddenModels) - len(old.HiddenModels)
			if diff > 0 {
				notes = append(notes, fmt.Sprintf("Hid %d model%s in %s", diff, pluralS(diff), a.Ref()))
			} else {
				notes = append(notes, fmt.Sprintf("Restored %d model%s in %s", -diff, pluralS(-diff), a.Ref()))
			}
		}
		if old.ConfigPath != a.ConfigPath {
			notes = append(notes, "Updated config path for "+a.Ref())
		}
	}
	for _, a := range prev.Agents {
		if _, ok := nextAgents[a.ID]; !ok {
			notes = append(notes, "Deleted agent "+a.Ref())
		}
	}

	// Compare top-level settings.
	if prev.GatewayPort != next.GatewayPort ||
		prev.GatewayDisabled != next.GatewayDisabled ||
		prev.ShowGatewayPage != next.ShowGatewayPage {
		notes = append(notes, "Updated settings")
	}
	if prev.EffectiveBackupSettings() != next.EffectiveBackupSettings() {
		notes = append(notes, "Updated backup settings")
	}

	if len(notes) > 0 {
		if len(notes) > 3 {
			return strings.Join(notes[:3], "; ") + fmt.Sprintf(" (+%d more)", len(notes)-3)
		}
		return strings.Join(notes, "; ")
	}

	// Check if anything else changed (e.g. reorder, icon, model metadata), ignoring PendingRetakeover.
	pCopy, nCopy := *prev, *next
	pCopy.PendingRetakeover = nil
	nCopy.PendingRetakeover = nil
	pb, _ := json.Marshal(pCopy)
	nb, _ := json.Marshal(nCopy)
	if string(pb) == string(nb) {
		return ""
	}
	return "Updated configuration"
}

func summarizeKeysDiff(provName string, oldKeys, newKeys []store.Key) []string {
	var notes []string
	oldMap := make(map[string]store.Key, len(oldKeys))
	for _, k := range oldKeys {
		oldMap[k.ID] = k
	}
	newMap := make(map[string]store.Key, len(newKeys))
	for _, k := range newKeys {
		newMap[k.ID] = k
	}
	for _, k := range newKeys {
		old, existed := oldMap[k.ID]
		if !existed {
			notes = append(notes, fmt.Sprintf("Added key %s/%s", provName, k.Name))
			continue
		}
		if old.Name != k.Name {
			notes = append(notes, fmt.Sprintf("Renamed key %s/%s to %s", provName, old.Name, k.Name))
		}
		if old.Group != k.Group {
			notes = append(notes, fmt.Sprintf("Updated group for %s/%s", provName, k.Name))
		}
		if old.Disabled != k.Disabled {
			if k.Disabled {
				notes = append(notes, fmt.Sprintf("Disabled key %s/%s", provName, k.Name))
			} else {
				notes = append(notes, fmt.Sprintf("Enabled key %s/%s", provName, k.Name))
			}
		}
		if len(old.Models) != len(k.Models) {
			notes = append(notes, fmt.Sprintf("Synced %d models for %s/%s", len(k.Models), provName, k.Name))
		} else {
			enabledDelta := 0
			for i := range k.Models {
				if old.Models[i].ID == k.Models[i].ID && old.Models[i].Enabled != k.Models[i].Enabled {
					if k.Models[i].Enabled {
						enabledDelta++
					} else {
						enabledDelta--
					}
				}
			}
			if enabledDelta > 0 {
				notes = append(notes, fmt.Sprintf("Enabled %d model%s in %s/%s", enabledDelta, pluralS(enabledDelta), provName, k.Name))
			} else if enabledDelta < 0 {
				notes = append(notes, fmt.Sprintf("Disabled %d model%s in %s/%s", -enabledDelta, pluralS(-enabledDelta), provName, k.Name))
			}
		}
	}
	for _, k := range oldKeys {
		if _, ok := newMap[k.ID]; !ok {
			notes = append(notes, fmt.Sprintf("Deleted key %s/%s", provName, k.Name))
		}
	}
	return notes
}

func sameModelRef(a, b *store.ModelRef) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func newAppBackupID() (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("cfg_%s_%s", time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(b)), nil
}
