package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/agent-0key/agent-0key/internal/netproxy"
)

const DefaultGatewayPort = 4100

var (
	saveHookMu        sync.RWMutex
	saveHook          func(s *Store, prev, next *Data)
	vaultRewrapHookMu sync.RWMutex
	vaultRewrapHook   func(s *Store)
)

// RegisterSaveHook registers a callback invoked after Store.Save persists a
// new data.json, receiving both the previous and newly written Data snapshots.
func RegisterSaveHook(fn func(s *Store, prev, next *Data)) {
	saveHookMu.Lock()
	saveHook = fn
	saveHookMu.Unlock()
}

// RegisterVaultRewrapHook registers a callback invoked after ChangeMasterPassword
// or ChangeKDF updates the vault's protected key envelope.
func RegisterVaultRewrapHook(fn func(s *Store)) {
	vaultRewrapHookMu.Lock()
	vaultRewrapHook = fn
	vaultRewrapHookMu.Unlock()
}

// Store reads and writes the app's data under one directory.
type Store struct {
	Dir       string
	BackupDir string

	vaultMu  sync.RWMutex
	vaultKey []byte
}

// ResolveDir returns the app config directory in XDG priority order across all OSes:
//  1. $ZEROKEY_HOME (legacy fallback: $AGENT_0KEY_HOME)
//  2. $XDG_CONFIG_HOME/0key
//  3. ~/.config/0key
func ResolveDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("ZEROKEY_HOME")); dir != "" {
		return dir, nil
	}
	if dir := strings.TrimSpace(os.Getenv("AGENT_0KEY_HOME")); dir != "" {
		return dir, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "0key"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "0key"), nil
}

// ResolveDataDir returns the XDG data directory used for backups in priority order across all OSes:
//  1. $ZEROKEY_HOME (legacy fallback: $AGENT_0KEY_HOME; keeps custom homes self-contained)
//  2. $XDG_DATA_HOME/0key
//  3. ~/.local/share/0key
func ResolveDataDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("ZEROKEY_HOME")); dir != "" {
		return dir, nil
	}
	if dir := strings.TrimSpace(os.Getenv("AGENT_0KEY_HOME")); dir != "" {
		return dir, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "0key"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "0key"), nil
}

// Open returns the store in ResolveDir(), creating the config and XDG backup
// directories if needed.
func Open() (*Store, error) {
	dir, err := ResolveDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	bakDir, err := ResolveDataDir()
	if err != nil {
		bakDir = dir
	} else {
		_ = os.MkdirAll(bakDir, 0o700)
	}
	st := &Store{Dir: dir, BackupDir: bakDir}
	_ = st.UnlockVaultFromEnv()
	return st, nil
}

// BackupBaseDir returns the base directory for backups (XDG data dir when
// opened via Open(), falling back to s.Dir for isolated test stores).
func (s *Store) BackupBaseDir() string {
	if s.BackupDir != "" {
		return s.BackupDir
	}
	return s.Dir
}

func (s *Store) dataPath() string    { return filepath.Join(s.Dir, "data.json") }
func (s *Store) secretsPath() string { return filepath.Join(s.Dir, "secrets.json") }

// CatalogPath returns the local cache path for the models.dev catalog.
func (s *Store) CatalogPath() string { return filepath.Join(s.Dir, "models.dev.json") }

// Load reads data.json. A missing file gives empty data.
func (s *Store) syncProxyConfig(d *Data) {
	if d == nil {
		return
	}
	var pw string
	if d.ProxyPasswordRef != "" {
		pw, _ = s.GetSecret(d.ProxyPasswordRef)
	}
	netproxy.SetConfig(netproxy.Config{
		Enabled:  d.ProxyEnabled,
		URL:      d.ProxyURL,
		Username: d.ProxyUsername,
		Password: pw,
	})
}

func (s *Store) Load() (*Data, error) {
	d := &Data{Version: 1, GatewayPort: DefaultGatewayPort}
	if err := readJSON(s.dataPath(), d); err != nil {
		return nil, err
	}
	s.syncProxyConfig(d)
	return d, nil
}

func (s *Store) Save(d *Data) error {
	var prev *Data
	saveHookMu.RLock()
	hook := saveHook
	saveHookMu.RUnlock()
	if hook != nil {
		prev, _ = s.Load()
	}
	if err := writeJSON(s.dataPath(), d, 0o600); err != nil {
		return err
	}
	s.syncProxyConfig(d)
	if hook != nil {
		hook(s, prev, d)
	}
	return nil
}

// SaveWithoutHook writes data.json without invoking the backup-on-change hook.
func (s *Store) SaveWithoutHook(d *Data) error {
	return writeJSON(s.dataPath(), d, 0o600)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// writeJSON writes to a temp file first and then renames it,
// so a crash never leaves a half-written file.
func writeJSON(path string, v any, perm os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
