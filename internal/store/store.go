package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const DefaultGatewayPort = 4100

// Store reads and writes the app's data under one directory.
type Store struct {
	Dir string
}

// ResolveDir returns the app data directory in priority order:
//  1. $AGENT_0KEY_HOME
//  2. $XDG_CONFIG_HOME/agent-0key
//  3. platform default config directory (os.UserConfigDir()/agent-0key)
func ResolveDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("AGENT_0KEY_HOME")); dir != "" {
		return dir, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "agent-0key"), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "agent-0key"), nil
}

// Open returns the store in ResolveDir(), creating the directory if needed.
func Open() (*Store, error) {
	dir, err := ResolveDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

func (s *Store) dataPath() string    { return filepath.Join(s.Dir, "data.json") }
func (s *Store) secretsPath() string { return filepath.Join(s.Dir, "secrets.json") }

// CatalogPath returns the local cache path for the models.dev catalog.
func (s *Store) CatalogPath() string { return filepath.Join(s.Dir, "models.dev.json") }

// Load reads data.json. A missing file gives empty data.
func (s *Store) Load() (*Data, error) {
	d := &Data{Version: 1, GatewayPort: DefaultGatewayPort}
	if err := readJSON(s.dataPath(), d); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Store) Save(d *Data) error {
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
