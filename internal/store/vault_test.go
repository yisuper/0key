package store

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestVaultLifecycleAndBitwardenKeyHierarchy(t *testing.T) {
	dir := t.TempDir()
	st := &Store{Dir: dir}

	// 1. Legacy plaintext secret exists before vault setup.
	if err := st.SetSecret("key:legacy", "sk-legacy-plaintext-123456"); err != nil {
		t.Fatal(err)
	}
	vs := st.VaultStatus()
	if vs.Initialized || !vs.NeedsSetup {
		t.Fatalf("expected uninitialized vault needing setup, got %+v", vs)
	}

	// 2. Setup vault (use lower iters in test for speed; production uses 600,000).
	const masterPW = "correct-horse-battery-staple"
	if err := st.setupVaultWithIters(masterPW, 10000); err != nil {
		t.Fatalf("setupVaultWithIters: %v", err)
	}

	// Master password and plaintext secret must NEVER appear in secrets.json on disk.
	raw, err := os.ReadFile(st.secretsPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), masterPW) {
		t.Fatalf("master password leaked to disk!")
	}
	if strings.Contains(string(raw), "sk-legacy-plaintext-123456") {
		t.Fatalf("legacy plaintext secret was not encrypted!")
	}

	// 3. Vault is unlocked after setup and migrated legacy secret is readable.
	got, err := st.GetSecret("key:legacy")
	if err != nil || got != "sk-legacy-plaintext-123456" {
		t.Fatalf("expected migrated secret, got %q err=%v", got, err)
	}

	// Add a new secret while unlocked.
	if err := st.SetSecret("key:new", "sk-new-secret-999999"); err != nil {
		t.Fatal(err)
	}

	// 4. Lock vault -> reads/writes fail with ErrVaultLocked.
	st.LockVault()
	vs = st.VaultStatus()
	if !vs.Initialized || vs.Unlocked || vs.NeedsSetup {
		t.Fatalf("expected locked initialized vault, got %+v", vs)
	}
	if _, err := st.GetSecret("key:new"); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked, got %v", err)
	}

	// 5. Wrong password fails with ErrInvalidMasterPassword.
	if err := st.UnlockVault("wrong-password"); !errors.Is(err, ErrInvalidMasterPassword) {
		t.Fatalf("expected ErrInvalidMasterPassword, got %v", err)
	}

	// 6. Correct password unlocks and decrypts secrets.
	if err := st.UnlockVault(masterPW); err != nil {
		t.Fatalf("UnlockVault: %v", err)
	}
	got2, err := st.GetSecret("key:new")
	if err != nil || got2 != "sk-new-secret-999999" {
		t.Fatalf("expected decrypted secret, got %q err=%v", got2, err)
	}

	// 7. Change master password re-wraps symmetric key without losing secrets.
	const newPW = "new-super-secret-passphrase"
	if err := st.ChangeMasterPassword("wrong-old", newPW); !errors.Is(err, ErrInvalidMasterPassword) {
		t.Fatalf("expected ErrInvalidMasterPassword on wrong current password, got %v", err)
	}
	if err := st.ChangeMasterPassword(masterPW, newPW); err != nil {
		t.Fatalf("ChangeMasterPassword: %v", err)
	}
	st.LockVault()
	if err := st.UnlockVault(masterPW); !errors.Is(err, ErrInvalidMasterPassword) {
		t.Fatalf("old password should no longer work, got %v", err)
	}
	if err := st.UnlockVault(newPW); err != nil {
		t.Fatalf("UnlockVault with new password: %v", err)
	}
	got3, err := st.GetSecret("key:legacy")
	if err != nil || got3 != "sk-legacy-plaintext-123456" {
		t.Fatalf("expected secret preserved after password change, got %q err=%v", got3, err)
	}
}
