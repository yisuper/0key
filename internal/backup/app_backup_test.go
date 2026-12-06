package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

func TestAppBackupRoundTripAndAutoBackup(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}

	d, err := s.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	d.Providers = []store.Provider{{ID: "prv_1", Name: "Acme", URL: "https://acme.example"}}
	if err := s.Save(d); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := s.SetSecret("key:key_1", "sk-secret-1234567890"); err != nil {
		t.Fatalf("set secret: %v", err)
	}

	mgr := NewAppManager(dir)

	// Export with keys
	exported, err := mgr.Export(s, true)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	// Create manual backup
	entry, err := mgr.Create(s, "manual", true, 5)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if entry.Providers != 1 || !entry.IncludeKeys {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	// Mutate store
	d.Providers = nil
	if err := s.Save(d); err != nil {
		t.Fatalf("save mutated: %v", err)
	}
	if err := s.ReplaceSecrets(map[string]string{}); err != nil {
		t.Fatalf("clear secrets: %v", err)
	}

	// Restore from backup entry
	if _, err := mgr.Restore(s, entry.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	d2, _ := s.Load()
	if len(d2.Providers) != 1 || d2.Providers[0].Name != "Acme" {
		t.Fatalf("expected restored provider, got %+v", d2.Providers)
	}
	sec, err := s.GetSecret("key:key_1")
	if err != nil || sec != "sk-secret-1234567890" {
		t.Fatalf("expected restored secret, got %q err=%v", sec, err)
	}

	// Import exported bundle
	if _, err := mgr.Import(s, exported); err != nil {
		t.Fatalf("import: %v", err)
	}

	// Backup-on-change summary diff test
	dBefore := &store.Data{Version: 1, GatewayPort: 4100}
	dAfter := &store.Data{
		Version:     1,
		GatewayPort: 4100,
		Providers:   []store.Provider{{ID: "prv_1", Name: "Acme", URL: "https://acme.example"}},
	}
	if sum := SummarizeDataDiff(dBefore, dAfter); sum != "Added provider Acme" {
		t.Fatalf("unexpected diff summary: %q", sum)
	}
	if sum := SummarizeDataDiff(dAfter, dAfter); sum != "" {
		t.Fatalf("expected empty diff summary for identical data, got %q", sum)
	}

	// Delete works
	if err := mgr.Delete(entry.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := mgr.Delete("../evil"); err == nil {
		t.Fatalf("expected path traversal delete to fail")
	}
}

func TestAgentBackupDeleteAndPrunePreservesOldest(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir)
	cfgFile := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(cfgFile, []byte(`{"v":0}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	var ids []string
	for i := 0; i < 4; i++ {
		e, err := mgr.Snapshot("agt_1", "claude-code", "apply", "snap", []string{cfgFile})
		if err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
		ids = append(ids, e.ID)
		time.Sleep(2 * time.Millisecond)
	}

	removed, err := mgr.Prune(2)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 2 {
		t.Fatalf("expected 2 removed, got %d", removed)
	}
	remaining, _ := mgr.List("agt_1")
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining, got %d", len(remaining))
	}
	// Oldest (ids[0]) must be preserved!
	foundOldest := false
	for _, r := range remaining {
		if r.ID == ids[0] {
			foundOldest = true
		}
	}
	if !foundOldest {
		t.Fatalf("expected oldest pre-takeover backup %s to be preserved, got %+v", ids[0], remaining)
	}

	if err := mgr.Delete(remaining[0].ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	deleted, err := mgr.DeleteAll("agt_1")
	if err != nil || deleted != 1 {
		t.Fatalf("expected DeleteAll to remove 1 remaining snapshot, got %d err=%v", deleted, err)
	}
	after, _ := mgr.List("agt_1")
	if len(after) != 0 {
		t.Fatalf("expected 0 remaining after DeleteAll, got %d", len(after))
	}
}
