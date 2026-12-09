package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"

	"github.com/agent-0key/agent-0key/internal/store"
)

var (
	cliIsTerminal   = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	cliReadPassword = func() ([]byte, error) { return term.ReadPassword(int(os.Stdin.Fd())) }
	cliPromptOut    io.Writer = os.Stderr
)

// ensureVaultUnlocked verifies that s is ready for secret operations.
// If the vault is encrypted and locked, it prompts interactively for the master
// password on a TTY (up to 3 attempts). In non-interactive environments it
// returns an actionable error pointing to ZEROKEY_MASTER_PASSWORD.
func ensureVaultUnlocked(s *store.Store) error {
	vs := s.VaultStatus()
	if !vs.Initialized || vs.Unlocked {
		return nil
	}
	if !cliIsTerminal() {
		return fmt.Errorf("%w (set ZEROKEY_MASTER_PASSWORD or run in an interactive terminal)", store.ErrVaultLocked)
	}

	const maxAttempts = 3
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		fmt.Fprint(cliPromptOut, "Master password: ")
		raw, err := cliReadPassword()
		fmt.Fprintln(cliPromptOut)
		if err != nil {
			return fmt.Errorf("read master password: %w", err)
		}
		pw := string(raw)
		for i := range raw {
			raw[i] = 0
		}
		if pw == "" {
			fmt.Fprintln(cliPromptOut, "Master password must not be empty.")
			continue
		}
		if err := s.UnlockVault(pw); err != nil {
			if errors.Is(err, store.ErrInvalidMasterPassword) {
				if attempt < maxAttempts {
					fmt.Fprintf(cliPromptOut, "Invalid master password (%d/%d).\n", attempt, maxAttempts)
					continue
				}
				return store.ErrInvalidMasterPassword
			}
			return err
		}
		return nil
	}
	return store.ErrInvalidMasterPassword
}

// withUnlockedData opens the store, ensures the vault is unlocked, loads data,
// runs fn, and saves if fn returns nil.
func withUnlockedData(fn func(s *store.Store, d *store.Data) error) error {
	s, err := store.Open()
	if err != nil {
		return err
	}
	if err := ensureVaultUnlocked(s); err != nil {
		return err
	}
	d, err := s.Load()
	if err != nil {
		return err
	}
	if err := fn(s, d); err != nil {
		return err
	}
	return s.Save(d)
}

// readUnlockedData opens the store, ensures the vault is unlocked, and loads data.
func readUnlockedData() (*store.Store, *store.Data, error) {
	s, err := store.Open()
	if err != nil {
		return nil, nil, err
	}
	if err := ensureVaultUnlocked(s); err != nil {
		return nil, nil, err
	}
	d, err := s.Load()
	return s, d, err
}
