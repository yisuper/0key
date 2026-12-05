package backup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupSnapshotRestoreAndExternalEditDetection(t *testing.T) {
	dataDir := t.TempDir()
	workDir := t.TempDir()
	mgr := NewManager(dataDir)

	existing := filepath.Join(workDir, "settings.json")
	created := filepath.Join(workDir, "new.json")
	if err := os.WriteFile(existing, []byte(`{"original":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	snap, err := mgr.Snapshot("agt_1", "claude-code", "apply", "write gateway config", []string{existing, created})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate apply modifying existing and creating new file.
	if err := os.WriteFile(existing, []byte(`{"managed":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte(`{"created":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mgr.RecordApplied("agt_1", []string{existing, created}); err != nil {
		t.Fatal(err)
	}

	// No external edit yet.
	mod, err := mgr.HasExternalModification("agt_1", existing)
	if err != nil || mod {
		t.Fatalf("expected no external mod, got mod=%v err=%v", mod, err)
	}

	// External edit.
	if err := os.WriteFile(existing, []byte(`{"user_edit":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mod, err = mgr.HasExternalModification("agt_1", existing)
	if err != nil || !mod {
		t.Fatalf("expected external mod, got mod=%v err=%v", mod, err)
	}

	// Restore snapshot.
	if _, err := mgr.Restore(snap.ID); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(existing)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"original":true}` {
		t.Fatalf("restored content = %q, want original", string(got))
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed on restore, err=%v", created, err)
	}

	entries, err := mgr.List("agt_1")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 { // initial + pre-restore
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
}
