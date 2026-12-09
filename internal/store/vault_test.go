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

func TestVaultDefaultArgon2idAndKDFSwitching(t *testing.T) {
	dir := t.TempDir()
	st := &Store{Dir: dir}

	if err := st.SetSecret("key:k1", "sk-argon2-secret-value"); err != nil {
		t.Fatal(err)
	}
	const pw = "correct-horse-argon2"
	if err := st.SetupVault(pw); err != nil {
		t.Fatalf("SetupVault: %v", err)
	}

	vs := st.VaultStatus()
	if !vs.Initialized || !vs.Unlocked || vs.KDF != VaultKDFArgon2id {
		t.Fatalf("expected initialized unlocked argon2id vault, got %+v", vs)
	}
	if vs.MemoryKiB != vaultArgon2DefaultMemoryKiB || vs.Parallelism != vaultArgon2DefaultParallelism || vs.Iterations != vaultArgon2DefaultIters {
		t.Fatalf("unexpected default argon2id params: %+v", vs)
	}

	// Lock and unlock with argon2id.
	st.LockVault()
	if err := st.UnlockVault("wrong-pw"); !errors.Is(err, ErrInvalidMasterPassword) {
		t.Fatalf("expected ErrInvalidMasterPassword, got %v", err)
	}
	if err := st.UnlockVault(pw); err != nil {
		t.Fatalf("UnlockVault argon2id: %v", err)
	}

	// Switch Argon2id -> PBKDF2-SHA256.
	if err := st.ChangeKDF("wrong-pw", VaultKDFPBKDF2); !errors.Is(err, ErrInvalidMasterPassword) {
		t.Fatalf("expected ErrInvalidMasterPassword on wrong password, got %v", err)
	}
	if err := st.ChangeKDF(pw, VaultKDFPBKDF2); err != nil {
		t.Fatalf("ChangeKDF to pbkdf2: %v", err)
	}
	vs = st.VaultStatus()
	if vs.KDF != VaultKDFPBKDF2 || vs.Iterations != vaultPBKDF2DefaultIters || vs.MemoryKiB != 0 {
		t.Fatalf("unexpected pbkdf2 vault status: %+v", vs)
	}
	st.LockVault()
	if err := st.UnlockVault(pw); err != nil {
		t.Fatalf("UnlockVault after switching to pbkdf2: %v", err)
	}
	got, err := st.GetSecret("key:k1")
	if err != nil || got != "sk-argon2-secret-value" {
		t.Fatalf("secret mismatch after pbkdf2 switch: %q err=%v", got, err)
	}

	// Switch PBKDF2-SHA256 -> Argon2id.
	if err := st.ChangeKDF(pw, VaultKDFArgon2id); err != nil {
		t.Fatalf("ChangeKDF back to argon2id: %v", err)
	}
	vs = st.VaultStatus()
	if vs.KDF != VaultKDFArgon2id || vs.MemoryKiB != vaultArgon2DefaultMemoryKiB {
		t.Fatalf("unexpected argon2id vault status after switch back: %+v", vs)
	}
	st.LockVault()
	if err := st.UnlockVault(pw); err != nil {
		t.Fatalf("UnlockVault after switching back to argon2id: %v", err)
	}
	got2, err := st.GetSecret("key:k1")
	if err != nil || got2 != "sk-argon2-secret-value" {
		t.Fatalf("secret mismatch after argon2id switch: %q err=%v", got2, err)
	}
}

func TestEncryptedBlobArgon2idAndPBKDF2Compatibility(t *testing.T) {
	payload := []byte(`{"hello":"world"}`)
	pw := "export-passphrase-123"

	// Default EncryptWithPassword uses Argon2id.
	blob, err := EncryptWithPassword(pw, payload)
	if err != nil {
		t.Fatalf("EncryptWithPassword: %v", err)
	}
	if blob.KDF != VaultKDFArgon2id || blob.KDFMemoryKiB != vaultArgon2DefaultMemoryKiB {
		t.Fatalf("expected argon2id blob, got %+v", blob)
	}
	plain, err := DecryptWithPassword(pw, blob)
	if err != nil || string(plain) != string(payload) {
		t.Fatalf("DecryptWithPassword argon2id: %q err=%v", plain, err)
	}

	// Legacy PBKDF2 blob remains decryptable.
	pbkdf2Blob, err := encryptWithPasswordSpec(pw, payload, kdfSpec{Name: VaultKDFPBKDF2, Iterations: 10000})
	if err != nil {
		t.Fatalf("encryptWithPasswordSpec pbkdf2: %v", err)
	}
	plain2, err := DecryptWithPassword(pw, pbkdf2Blob)
	if err != nil || string(plain2) != string(payload) {
		t.Fatalf("DecryptWithPassword pbkdf2: %q err=%v", plain2, err)
	}

	// Reject extreme memory parameter to prevent OOM DoS.
	badBlob := *blob
	badBlob.KDFMemoryKiB = 1024 * 1024 * 16 // 16 GiB
	if _, err := DecryptWithPassword(pw, &badBlob); err == nil {
		t.Fatalf("expected error for excessive Argon2id memory parameter")
	}

	// Reject unknown KDF.
	unknownBlob := *blob
	unknownBlob.KDF = "scrypt"
	if _, err := DecryptWithPassword(pw, &unknownBlob); err == nil {
		t.Fatalf("expected error for unknown KDF")
	}
}
