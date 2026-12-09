//go:build darwin || linux

package gui

import (
	"os"
	"testing"
)

func TestParseShellEnvOutputAndMerge(t *testing.T) {
	raw := []byte("noisy banner from .zshrc\n" +
		envStartMarker +
		"PATH=/opt/homebrew/bin:/usr/local/bin\x00" +
		"XDG_CONFIG_HOME=/custom/config\x00" +
		"ZDOTDIR=/custom/zsh\x00" +
		"SHLVL=2\x00" +
		"MULTILINE=line1\nline2\x00" +
		envEndMarker +
		"\ntrailing noise")

	parsed := parseShellEnvOutput(raw)
	if parsed["XDG_CONFIG_HOME"] != "/custom/config" {
		t.Fatalf("expected XDG_CONFIG_HOME=/custom/config, got %q", parsed["XDG_CONFIG_HOME"])
	}
	if parsed["ZDOTDIR"] != "/custom/zsh" {
		t.Fatalf("expected ZDOTDIR=/custom/zsh, got %q", parsed["ZDOTDIR"])
	}
	if parsed["MULTILINE"] != "line1\nline2" {
		t.Fatalf("expected multiline value preserved, got %q", parsed["MULTILINE"])
	}

	merged := mergePathLists("/opt/homebrew/bin:/usr/local/bin/", "/usr/local/bin:/usr/bin")
	want := "/opt/homebrew/bin:/usr/local/bin/:/usr/bin"
	if merged != want {
		t.Fatalf("mergePathLists = %q, want %q", merged, want)
	}

	// applyShellEnv should set missing vars without overwriting existing ones.
	t.Setenv("ZEROKEY_TEST_EXISTING", "keep-me")
	os.Unsetenv("ZEROKEY_TEST_NEW")
	applyShellEnv(map[string]string{
		"ZEROKEY_TEST_EXISTING": "overwrite-attempt",
		"ZEROKEY_TEST_NEW":      "imported-value",
		"SHLVL":                 "99",
	})
	if got := os.Getenv("ZEROKEY_TEST_EXISTING"); got != "keep-me" {
		t.Fatalf("existing env was overwritten: %q", got)
	}
	if got := os.Getenv("ZEROKEY_TEST_NEW"); got != "imported-value" {
		t.Fatalf("expected ZEROKEY_TEST_NEW=imported-value, got %q", got)
	}
	os.Unsetenv("ZEROKEY_TEST_NEW")
}
