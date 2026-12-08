//go:build darwin || linux

package gui

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	envStartMarker = "__0KEY_ENV_START__"
	envEndMarker   = "__0KEY_ENV_END__"
)

var shellEnvOnce sync.Once

// LoadShellEnv imports the user's login-shell environment variables into the
// current GUI process on macOS and Linux. Desktop launchers (macOS Finder/Dock
// and Linux .desktop files) do not source ~/.zshrc or ~/.bashrc, so without
// this, custom PATH, XDG_CONFIG_HOME, ZDOTDIR, CLAUDE_CONFIG_DIR, CODEX_HOME,
// proxy variables, etc. would be invisible to the GUI.
func LoadShellEnv() {
	shellEnvOnce.Do(func() {
		shell := resolveUserShell()
		if shell == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		probeCmd := "printf '" + envStartMarker + "'; env -0; printf '" + envEndMarker + "'"
		// Try interactive login shell first (-ilc) so both .zprofile/.profile and
		// .zshrc/.bashrc are sourced; fall back to non-interactive login (-lc).
		out, err := runShellProbe(ctx, shell, "-ilc", probeCmd)
		if err != nil || !bytes.Contains(out, []byte(envStartMarker)) {
			out, err = runShellProbe(ctx, shell, "-lc", probeCmd)
			if err != nil {
				return
			}
		}
		applyShellEnv(parseShellEnvOutput(out))
	})
}

func resolveUserShell() string {
	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat("/bin/zsh"); err == nil {
			return "/bin/zsh"
		}
	}
	if _, err := os.Stat("/bin/bash"); err == nil {
		return "/bin/bash"
	}
	return "/bin/sh"
}

func runShellProbe(ctx context.Context, shell, flag, script string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, shell, flag, script)
	cmd.Stdin = nil
	// Avoid shell themes/prompts trying to interact with a terminal.
	cmd.Env = append(os.Environ(), "TERM=dumb", "ZEROKEY_SHELL_PROBE=1")
	return cmd.Output()
}

func parseShellEnvOutput(raw []byte) map[string]string {
	startIdx := bytes.Index(raw, []byte(envStartMarker))
	if startIdx < 0 {
		return nil
	}
	rest := raw[startIdx+len(envStartMarker):]
	endIdx := bytes.Index(rest, []byte(envEndMarker))
	if endIdx >= 0 {
		rest = rest[:endIdx]
	}
	parsed := make(map[string]string)
	for _, entry := range bytes.Split(rest, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		eq := bytes.IndexByte(entry, '=')
		if eq <= 0 {
			continue
		}
		k := string(entry[:eq])
		v := string(entry[eq+1:])
		parsed[k] = v
	}
	return parsed
}

var skipShellEnvKeys = map[string]bool{
	"_":                   true,
	"SHLVL":               true,
	"PWD":                 true,
	"OLDPWD":              true,
	"PS1":                 true,
	"PS2":                 true,
	"PROMPT":              true,
	"RPROMPT":             true,
	"TERM":                true,
	"TERM_PROGRAM":        true,
	"TERM_SESSION_ID":     true,
	"ZEROKEY_SHELL_PROBE": true,
}

func applyShellEnv(vars map[string]string) {
	if len(vars) == 0 {
		return
	}
	if shellPath := strings.TrimSpace(vars["PATH"]); shellPath != "" {
		merged := mergePathLists(shellPath, os.Getenv("PATH"))
		_ = os.Setenv("PATH", merged)
	}
	for k, v := range vars {
		if k == "PATH" || skipShellEnvKeys[k] || strings.TrimSpace(k) == "" {
			continue
		}
		// Never overwrite variables already explicitly present in the process env
		// (e.g. DISPLAY, WAYLAND_DISPLAY, or CLI-specified ZEROKEY_HOME).
		if _, exists := os.LookupEnv(k); exists {
			continue
		}
		_ = os.Setenv(k, v)
	}
}

func mergePathLists(primary, secondary string) string {
	seen := make(map[string]bool)
	var out []string
	add := func(list string) {
		for _, p := range filepath.SplitList(list) {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			norm := p
			if norm != "/" {
				norm = strings.TrimRight(norm, "/")
			}
			if seen[norm] {
				continue
			}
			seen[norm] = true
			out = append(out, p)
		}
	}
	add(primary)
	add(secondary)
	return strings.Join(out, string(os.PathListSeparator))
}
