package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/agent-0key/agent-0key/internal/store"
)

func TestEnsureVaultUnlockedInteractiveAndNonTTY(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	const masterPW = "cli-master-pass"

	// Uninitialized vault needs no prompt.
	if err := ensureVaultUnlocked(s); err != nil {
		t.Fatalf("expected nil for uninitialized vault, got %v", err)
	}

	if err := s.SetupVault(masterPW); err != nil {
		t.Fatalf("SetupVault: %v", err)
	}
	// Already unlocked needs no prompt.
	if err := ensureVaultUnlocked(s); err != nil {
		t.Fatalf("expected nil for unlocked vault, got %v", err)
	}

	// Lock and test non-TTY error.
	s.LockVault()
	origIsTerm := cliIsTerminal
	origReadPW := cliReadPassword
	origOut := cliPromptOut
	t.Cleanup(func() {
		cliIsTerminal = origIsTerm
		cliReadPassword = origReadPW
		cliPromptOut = origOut
	})

	cliIsTerminal = func() bool { return false }
	err := ensureVaultUnlocked(s)
	if !errors.Is(err, store.ErrVaultLocked) || !strings.Contains(err.Error(), "ZEROKEY_MASTER_PASSWORD") {
		t.Fatalf("expected ErrVaultLocked with ZEROKEY_MASTER_PASSWORD hint, got %v", err)
	}

	// Test TTY interactive retry: 1 wrong password then correct password.
	var out bytes.Buffer
	cliPromptOut = &out
	cliIsTerminal = func() bool { return true }
	inputs := []string{"wrong-1", masterPW}
	idx := 0
	cliReadPassword = func() ([]byte, error) {
		v := inputs[idx]
		idx++
		return []byte(v), nil
	}
	if err := ensureVaultUnlocked(s); err != nil {
		t.Fatalf("expected interactive unlock to succeed on retry, got %v", err)
	}
	if !s.VaultStatus().Unlocked {
		t.Fatal("expected vault to be unlocked")
	}
	if !strings.Contains(out.String(), "Invalid master password (1/3)") {
		t.Fatalf("expected retry hint in stderr output, got %q", out.String())
	}

	// Test 3 failed attempts -> ErrInvalidMasterPassword.
	s.LockVault()
	out.Reset()
	inputs = []string{"bad1", "bad2", "bad3"}
	idx = 0
	err = ensureVaultUnlocked(s)
	if !errors.Is(err, store.ErrInvalidMasterPassword) {
		t.Fatalf("expected ErrInvalidMasterPassword after 3 failures, got %v", err)
	}
}
