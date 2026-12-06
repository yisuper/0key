package backup

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// FileRecord captures one file's state before an agent config write.
type FileRecord struct {
	Path     string `json:"path"`
	Existed  bool   `json:"existed"`
	Mode     uint32 `json:"mode,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	StoredAs string `json:"stored_as,omitempty"`
}

// Entry represents a single backup snapshot under <dataDir>/backups/<id>/.
type Entry struct {
	ID        string       `json:"id"`
	Timestamp time.Time    `json:"timestamp"`
	AgentID   string       `json:"agent_id"`
	AgentName string       `json:"agent_name"`
	Action    string       `json:"action"`
	Summary   string       `json:"summary,omitempty"`
	Files     []FileRecord `json:"files"`
}

type appliedState struct {
	// agentID -> filePath -> sha256 hex
	Hashes map[string]map[string]string `json:"hashes"`
}

// Manager manages automatic backups and restore points in <dataDir>/backups.
type Manager struct {
	Dir string
}

// NewManager returns a Manager storing snapshots under filepath.Join(dataDir, "backups").
func NewManager(dataDir string) *Manager {
	return &Manager{Dir: filepath.Join(dataDir, "backups")}
}

// Snapshot saves the current state of paths before they are modified.
func (m *Manager) Snapshot(agentID, agentName, action, summary string, paths []string) (*Entry, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	id, err := newBackupID()
	if err != nil {
		return nil, err
	}
	snapDir := filepath.Join(m.Dir, id)
	if err := os.MkdirAll(snapDir, 0o700); err != nil {
		return nil, err
	}

	entry := Entry{
		ID:        id,
		Timestamp: time.Now(),
		AgentID:   agentID,
		AgentName: agentName,
		Action:    action,
		Summary:   summary,
		Files:     make([]FileRecord, 0, len(paths)),
	}

	for i, p := range paths {
		rec := FileRecord{Path: p}
		data, err := os.ReadFile(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				rec.Existed = false
				entry.Files = append(entry.Files, rec)
				continue
			}
			return nil, fmt.Errorf("backup read %s: %w", p, err)
		}
		rec.Existed = true
		if fi, statErr := os.Stat(p); statErr == nil {
			rec.Mode = uint32(fi.Mode().Perm())
		} else {
			rec.Mode = 0o600
		}
		rec.SHA256 = sha256Hex(data)
		storedName := fmt.Sprintf("file_%d_%s", i, sanitizeFilename(filepath.Base(p)))
		if err := os.WriteFile(filepath.Join(snapDir, storedName), data, 0o600); err != nil {
			return nil, fmt.Errorf("backup write %s: %w", storedName, err)
		}
		rec.StoredAs = storedName
		entry.Files = append(entry.Files, rec)
	}

	if err := writeJSON(filepath.Join(snapDir, "meta.json"), entry); err != nil {
		return nil, err
	}
	return &entry, nil
}

// RecordApplied records the post-write SHA256 hashes of paths for external-edit detection.
func (m *Manager) RecordApplied(agentID string, paths []string) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	st, err := m.loadState()
	if err != nil {
		return err
	}
	if st.Hashes[agentID] == nil {
		st.Hashes[agentID] = map[string]string{}
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			delete(st.Hashes[agentID], p)
			continue
		}
		st.Hashes[agentID][p] = sha256Hex(data)
	}
	return writeJSON(filepath.Join(m.Dir, "state.json"), st)
}

// HasExternalModification reports whether path currently differs from the hash
// recorded when 0key last applied agentID's configuration.
func (m *Manager) HasExternalModification(agentID, path string) (bool, error) {
	st, err := m.loadState()
	if err != nil {
		return false, err
	}
	expected, ok := st.Hashes[agentID][path]
	if !ok || expected == "" {
		return false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	return sha256Hex(data) != expected, nil
}

// List returns all backup entries ordered newest-first. If agentID is non-empty,
// only entries matching that AgentID or AgentName are returned.
func (m *Manager) List(agentID string) ([]Entry, error) {
	dirs, err := os.ReadDir(m.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Entry{}, nil
		}
		return nil, err
	}
	var out []Entry
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(m.Dir, d.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var e Entry
		if err := json.Unmarshal(b, &e); err != nil {
			continue
		}
		if agentID != "" && e.AgentID != agentID && e.AgentName != agentID {
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Entry) int {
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

// Get returns a single backup entry by ID.
func (m *Manager) Get(id string) (*Entry, error) {
	b, err := os.ReadFile(filepath.Join(m.Dir, id, "meta.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("backup %q not found", id)
		}
		return nil, err
	}
	var e Entry
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// LatestForAgent returns the most recent backup entry for agentID, or nil if none.
func (m *Manager) LatestForAgent(agentID string) (*Entry, error) {
	entries, err := m.List(agentID)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, nil
	}
	e := entries[0]
	return &e, nil
}

// Restore restores all files recorded in backup id, taking a safety snapshot first.
func (m *Manager) Restore(id string) (*Entry, error) {
	entry, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entry.Files))
	for _, f := range entry.Files {
		paths = append(paths, f.Path)
	}
	_, _ = m.Snapshot(entry.AgentID, entry.AgentName, "pre-restore", "before restoring "+id, paths)

	snapDir := filepath.Join(m.Dir, entry.ID)
	for _, f := range entry.Files {
		if !f.Existed {
			if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("remove %s: %w", f.Path, err)
			}
			continue
		}
		data, err := os.ReadFile(filepath.Join(snapDir, f.StoredAs))
		if err != nil {
			return nil, fmt.Errorf("read backup payload for %s: %w", f.Path, err)
		}
		if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
			return nil, err
		}
		perm := os.FileMode(f.Mode)
		if perm == 0 {
			perm = 0o600
		}
		tmp := f.Path + ".0key.tmp"
		if err := os.WriteFile(tmp, data, perm); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, f.Path); err != nil {
			_ = os.Remove(tmp)
			return nil, err
		}
	}
	_ = m.RecordApplied(entry.AgentID, paths)
	return entry, nil
}

// Delete removes a single backup snapshot directory by ID.
func (m *Manager) Delete(id string) error {
	if !isSafeID(id) {
		return fmt.Errorf("invalid backup id %q", id)
	}
	target := filepath.Join(m.Dir, id)
	if _, err := os.Stat(filepath.Join(target, "meta.json")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("backup %q not found", id)
		}
		return err
	}
	return os.RemoveAll(target)
}

// DeleteAll removes all backup snapshots matching agentID (or all snapshots if
// agentID is empty), returning the number of deleted snapshots.
func (m *Manager) DeleteAll(agentID string) (int, error) {
	entries, err := m.List(agentID)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		if !isSafeID(e.ID) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(m.Dir, e.ID)); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// Prune removes the oldest snapshots when the total count exceeds maxCount
// (when maxCount > 0). The earliest non-pre-restore snapshot for each agent is
// always preserved so RestoreOriginal can still restore the pre-takeover config.
func (m *Manager) Prune(maxCount int) (int, error) {
	if maxCount <= 0 {
		return 0, nil
	}
	entries, err := m.List("")
	if err != nil || len(entries) <= maxCount {
		return 0, err
	}
	// Preserve the oldest non-pre-restore backup for each agent.
	pinned := map[string]bool{}
	seenAgent := map[string]bool{}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.AgentID == "" || seenAgent[e.AgentID] {
			continue
		}
		if e.Action != "pre-restore" {
			pinned[e.ID] = true
			seenAgent[e.AgentID] = true
		}
	}
	removed := 0
	excess := len(entries) - maxCount
	for i := len(entries) - 1; i >= 0 && removed < excess; i-- {
		e := entries[i]
		if pinned[e.ID] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(m.Dir, e.ID)); err == nil {
			removed++
		}
	}
	return removed, nil
}

func isSafeID(id string) bool {
	if id == "" || strings.Contains(id, "/") || strings.Contains(id, "\\") || strings.Contains(id, "..") {
		return false
	}
	return true
}

func (m *Manager) loadState() (*appliedState, error) {
	st := &appliedState{Hashes: map[string]map[string]string{}}
	b, err := os.ReadFile(filepath.Join(m.Dir, "state.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, st); err != nil {
		return st, nil
	}
	if st.Hashes == nil {
		st.Hashes = map[string]map[string]string{}
	}
	return st, nil
}

func newBackupID() (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("bak_%s_%s", time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(b)), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sanitizeFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "file"
	}
	return b.String()
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
