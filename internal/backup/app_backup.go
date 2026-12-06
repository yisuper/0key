package backup

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

const AppBundleFormatVersion = 1

// AppBundle is a portable snapshot of agent-0key's own configuration (data.json
// and optionally secrets.json).
type AppBundle struct {
	FormatVersion int               `json:"format_version"`
	ExportedAt    time.Time         `json:"exported_at"`
	Reason        string            `json:"reason,omitempty"`
	IncludeKeys   bool              `json:"include_keys"`
	Data          store.Data        `json:"data"`
	Secrets       map[string]string `json:"secrets,omitempty"`
}

// AppBackupEntry summarizes one local app config backup stored in <dataDir>/app-backups/.
type AppBackupEntry struct {
	ID          string    `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	Reason      string    `json:"reason"`
	SizeBytes   int64     `json:"size_bytes"`
	Providers   int       `json:"providers"`
	Agents      int       `json:"agents"`
	IncludeKeys bool      `json:"include_keys"`
}

// AppManager manages backups, exports, and imports of agent-0key's own configuration.
type AppManager struct {
	Dir string
}

// NewAppManager returns an AppManager storing snapshots under filepath.Join(dataDir, "app-backups").
func NewAppManager(dataDir string) *AppManager {
	return &AppManager{Dir: filepath.Join(dataDir, "app-backups")}
}

// BuildBundle constructs an AppBundle from the current store state.
func BuildBundle(s *store.Store, reason string, includeKeys bool) (*AppBundle, error) {
	d, err := s.Load()
	if err != nil {
		return nil, err
	}
	bundle := &AppBundle{
		FormatVersion: AppBundleFormatVersion,
		ExportedAt:    time.Now().UTC(),
		Reason:        reason,
		IncludeKeys:   includeKeys,
		Data:          *d,
	}
	if includeKeys {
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
	bundle, err := BuildBundle(s, "export", includeKeys)
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Create writes a new local app backup snapshot under m.Dir and prunes old auto
// backups if retainCount > 0 (for reason == "auto").
func (m *AppManager) Create(s *store.Store, reason string, includeKeys bool, retainCount int) (*AppBackupEntry, error) {
	if reason == "" {
		reason = "manual"
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	bundle, err := BuildBundle(s, reason, includeKeys)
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
	fi, _ := os.Stat(p)
	var size int64
	if fi != nil {
		size = fi.Size()
	}
	if retainCount > 0 {
		_, _ = m.Prune(retainCount)
	}
	return &AppBackupEntry{
		ID:          id,
		Timestamp:   bundle.ExportedAt,
		Reason:      bundle.Reason,
		SizeBytes:   size,
		Providers:   len(bundle.Data.Providers),
		Agents:      len(bundle.Data.Agents),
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
		out = append(out, AppBackupEntry{
			ID:          id,
			Timestamp:   ts,
			Reason:      bundle.Reason,
			SizeBytes:   int64(len(b)),
			Providers:   len(bundle.Data.Providers),
			Agents:      len(bundle.Data.Agents),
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
	bundle, err := m.Import(s, b)
	if err != nil {
		return nil, err
	}
	return &AppBackupEntry{
		ID:          id,
		Timestamp:   bundle.ExportedAt,
		Reason:      bundle.Reason,
		SizeBytes:   int64(len(b)),
		Providers:   len(bundle.Data.Providers),
		Agents:      len(bundle.Data.Agents),
		IncludeKeys: bundle.IncludeKeys,
	}, nil
}

// Import validates raw JSON bytes as an AppBundle, takes a pre-restore safety
// snapshot, and restores data.json (and secrets.json when included).
func (m *AppManager) Import(s *store.Store, raw []byte) (*AppBundle, error) {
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
	_, _ = m.Create(s, "pre-restore", true, 0)

	if err := s.Save(&bundle.Data); err != nil {
		return nil, fmt.Errorf("restore data.json: %w", err)
	}
	if bundle.IncludeKeys && bundle.Secrets != nil {
		if err := s.ReplaceSecrets(bundle.Secrets); err != nil {
			return nil, fmt.Errorf("restore secrets.json: %w", err)
		}
	}
	return &bundle, nil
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

// MaybeAutoBackup creates an automatic app backup if auto-backup is enabled and
// no backup exists within cfg.AutoBackupIntervalHrs hours.
func (m *AppManager) MaybeAutoBackup(s *store.Store, cfg store.BackupSettings) (*AppBackupEntry, error) {
	if !cfg.AutoBackupEnabled {
		return nil, nil
	}
	interval := time.Duration(cfg.AutoBackupIntervalHrs) * time.Hour
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	entries, err := m.List()
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Reason == "auto" && time.Since(e.Timestamp) < interval {
			return nil, nil
		}
	}
	return m.Create(s, "auto", true, cfg.AutoBackupRetainCount)
}

func newAppBackupID() (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("cfg_%s_%s", time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(b)), nil
}
