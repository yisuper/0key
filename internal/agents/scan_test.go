package agents

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agent-0key/agent-0key/internal/store"
)

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, p, content string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanAllAgentTypesAndProfiles(t *testing.T) {
	home := t.TempDir()
	customClaude := filepath.Join(t.TempDir(), "claude-work")
	customCodex := filepath.Join(t.TempDir(), "codex-work")
	xdgDir := filepath.Join(t.TempDir(), "xdg")

	// Claude Code: default (~/.claude/settings.json) + CLAUDE_CONFIG_DIR (bare dir)
	mustWrite(t, filepath.Join(home, ".claude", "settings.json"), `{}`)
	mustMkdir(t, customClaude)

	// Codex: default (~/.codex/config.toml + work.config.toml) + CODEX_HOME
	mustWrite(t, filepath.Join(home, ".codex", "config.toml"), "")
	mustWrite(t, filepath.Join(home, ".codex", "work.config.toml"), "")
	mustWrite(t, filepath.Join(customCodex, "config.toml"), "")

	// opencode: XDG_CONFIG_HOME/opencode/opencode.jsonc (preferred over .json) + ~/.config/opencode/opencode.json
	mustWrite(t, filepath.Join(xdgDir, "opencode", "opencode.json"), `{}`)
	mustWrite(t, filepath.Join(xdgDir, "opencode", "opencode.jsonc"), `{}`)
	mustWrite(t, filepath.Join(home, ".config", "opencode", "opencode.json"), `{}`)

	// pi: ~/.pi/agent
	mustWrite(t, filepath.Join(home, ".pi", "agent", "models.json"), `{}`)

	// dsh: ~/.dsh/profiles/{web,desktop}
	mustWrite(t, filepath.Join(home, ".dsh", "profiles", "web", "cordis.patch.yml"), "[]\n")
	mustMkdir(t, filepath.Join(home, ".dsh", "profiles", "desktop"))

	envVars := map[string]string{
		"CLAUDE_CONFIG_DIR": customClaude,
		"CODEX_HOME":        customCodex,
		"XDG_CONFIG_HOME":   xdgDir,
	}
	env := ScanEnv{
		HomeDir: home,
		Getenv:  func(k string) string { return envVars[k] },
		LookPath: func(bin string) (string, error) {
			return "/usr/local/bin/" + bin, nil
		},
	}

	found := Scan(env)
	if len(found) != 10 {
		t.Fatalf("expected 10 discovered instances, got %d: %+v", len(found), found)
	}

	// Merge into fresh store.Data
	d := &store.Data{Version: 1, GatewayPort: store.DefaultGatewayPort}
	report, err := MergeScanned(d, found, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Added) != 10 || len(report.Existing) != 0 {
		t.Fatalf("unexpected first merge: added=%d existing=%d", len(report.Added), len(report.Existing))
	}

	// Check sibling profiles share base Name
	codexBase := d.FindAgent("codex")
	codexWork := d.FindAgent("codex/work")
	if codexBase == nil || codexWork == nil {
		t.Fatalf("expected codex and codex/work, got agents: %+v", d.Agents)
	}
	if codexBase.ConfigPath != filepath.Join(home, ".codex", "config.toml") {
		t.Fatalf("unexpected codex base path: %q", codexBase.ConfigPath)
	}
	if codexWork.ConfigPath != filepath.Join(home, ".codex", "work.config.toml") {
		t.Fatalf("unexpected codex/work path: %q", codexWork.ConfigPath)
	}

	dshWeb := d.FindAgent("dsh/web")
	dshDesktop := d.FindAgent("dsh/desktop")
	if dshWeb == nil || dshDesktop == nil {
		t.Fatalf("expected dsh/web and dsh/desktop, got agents: %+v", d.Agents)
	}
	if dshWeb.ConfigPath != filepath.Join(home, ".dsh", "profiles", "web", "cordis.patch.yml") {
		t.Fatalf("unexpected dsh/web path: %q", dshWeb.ConfigPath)
	}
	if dshDesktop.ConfigPath != filepath.Join(home, ".dsh", "profiles", "desktop") {
		t.Fatalf("unexpected dsh/desktop path: %q", dshDesktop.ConfigPath)
	}

	// opencode prefers .jsonc over .json when both exist
	oc := d.FindAgent("opencode")
	if oc == nil || filepath.Base(oc.ConfigPath) != "opencode.jsonc" {
		t.Fatalf("expected opencode.jsonc preferred, got: %+v", oc)
	}

	// User renames claude-code, enables codex, hides dsh/desktop
	if err := d.RenameAgent("claude-code", "cc-main"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAgentManaged("codex", true); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAgentHidden("dsh/desktop", true); err != nil {
		t.Fatal(err)
	}

	// Now settings.json appears in customClaude and cordis.patch.yml appears in dsh/desktop
	mustWrite(t, filepath.Join(customClaude, "settings.json"), `{}`)
	mustWrite(t, filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml"), "[]\n")

	// Re-scan and merge: should be idempotent, preserving user state and refining paths
	found2 := Scan(env)
	report2, err := MergeScanned(d, found2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report2.Added) != 0 || len(report2.Existing) != 10 {
		t.Fatalf("expected idempotent re-scan: added=%d existing=%d", len(report2.Added), len(report2.Existing))
	}
	if d.FindAgent("cc-main") == nil {
		t.Fatal("renamed agent cc-main should be preserved")
	}
	if !d.FindAgent("codex").Managed {
		t.Fatal("managed state should be preserved")
	}
	if !d.FindAgent("dsh/desktop").Hidden {
		t.Fatal("hidden state should be preserved")
	}
	if d.FindAgent("dsh/desktop").ConfigPath != filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml") {
		t.Fatalf("expected refined dsh/desktop config path, got %q", d.FindAgent("dsh/desktop").ConfigPath)
	}
}

func TestScanClaudeRejectsRelativeEnvDir(t *testing.T) {
	home := t.TempDir()
	env := ScanEnv{
		HomeDir: home,
		Getenv: func(k string) string {
			if k == "CLAUDE_CONFIG_DIR" {
				return "relative/claude"
			}
			return ""
		},
	}
	if got := scanClaudeCode(env); len(got) != 0 {
		t.Fatalf("relative CLAUDE_CONFIG_DIR should be ignored, got %+v", got)
	}
}

func TestValidateConfigPathAndShortenHome(t *testing.T) {
	// Empty path is allowed (user manages config manually).
	if p, err := ValidateConfigPath("   "); err != nil || p != "" {
		t.Fatalf("empty path should succeed, got %q, %v", p, err)
	}

	// Non-existent path must fail.
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	if _, err := ValidateConfigPath(missing); err == nil {
		t.Fatal("expected error for non-existent path")
	}

	// Existing file succeeds.
	f := filepath.Join(t.TempDir(), "settings.json")
	mustWrite(t, f, `{}`)
	got, err := ValidateConfigPath(f)
	if err != nil || got != f {
		t.Fatalf("ValidateConfigPath(%q) = %q, %v", f, got, err)
	}

	// Per-agent config path validation
	emptyDir := t.TempDir()
	if _, err := ValidateConfigPathForAgent(store.AgentClaudeCode, emptyDir); err == nil {
		t.Fatal("expected empty dir to fail Claude Code config path validation")
	}
	if _, err := ValidateConfigPathForAgent(store.AgentCodex, f); err == nil {
		t.Fatal("expected non-toml file to fail Codex validation")
	}
	claudeSettings := filepath.Join(emptyDir, "settings.json")
	_ = os.WriteFile(claudeSettings, []byte("{}"), 0o600)
	if _, err := ValidateConfigPathForAgent(store.AgentClaudeCode, emptyDir); err != nil {
		t.Fatalf("expected dir with settings.json to pass Claude Code validation: %v", err)
	}
	if _, err := ValidateConfigPathForAgent(store.AgentOther, emptyDir); err == nil {
		t.Fatal("expected non-empty path to fail for AgentOther")
	}
	if got, err := ValidateConfigPathForAgent(store.AgentOther, ""); err != nil || got != "" {
		t.Fatalf("expected empty path to pass for AgentOther, got %q err=%v", got, err)
	}

	// ShortenHome
	if s := ShortenHome("/home/alice/.claude/settings.json", "/home/alice"); s != "~/.claude/settings.json" {
		t.Fatalf("ShortenHome = %q", s)
	}
	if s := ShortenHome("/etc/claude/settings.json", "/home/alice"); s != "/etc/claude/settings.json" {
		t.Fatalf("ShortenHome non-home = %q", s)
	}
}

func TestMoveDetectionByFingerprintAndCopyPreservesBoth(t *testing.T) {
	home := t.TempDir()
	movedClaude := filepath.Join(t.TempDir(), "claude-moved")
	movedOpenCode := filepath.Join(t.TempDir(), "opencode-moved")
	movedUnmanagedPi := filepath.Join(t.TempDir(), "pi-moved")
	copiedCodex := filepath.Join(t.TempDir(), "codex-copy")

	// Initial directories under home.
	origClaude := filepath.Join(home, ".claude", "settings.json")
	origOpenCode := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	origPi := filepath.Join(home, ".pi", "agent", "models.json")
	origCodex := filepath.Join(home, ".codex", "config.toml")

	mustWrite(t, origClaude, `{}`)
	mustWrite(t, origOpenCode, `{}`)
	mustWrite(t, origPi, `{}`)
	mustWrite(t, origCodex, "")

	envVars := map[string]string{}
	env := ScanEnv{
		HomeDir: home,
		Getenv:  func(k string) string { return envVars[k] },
	}

	d := &store.Data{Version: 1, GatewayPort: store.DefaultGatewayPort}
	secrets := map[string]string{}
	getSecret := func(ref string) (string, error) {
		v, ok := secrets[ref]
		if !ok {
			return "", os.ErrNotExist
		}
		return v, nil
	}

	// 1. Initial scan registers all 4 agents.
	rep1, err := MergeScanned(d, Scan(env), getSecret)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep1.Added) != 4 {
		t.Fatalf("expected 4 added, got %d", len(rep1.Added))
	}

	// Customize Claude Code (ID fingerprint), opencode (gateway key fingerprint),
	// and Codex (ID fingerprint), while leaving pi without any 0key config written.
	cc := d.FindAgent("claude-code")
	_ = d.RenameAgent(cc.ID, "cc-work")
	_ = d.SetAgentManaged(cc.ID, true)
	cc.DefaultModel = &store.ModelRef{KeyID: "key_1", ModelID: "claude-sonnet-5-5"}

	oc := d.FindAgent("opencode")
	_ = d.SetAgentManaged(oc.ID, true)
	ocKey := "0key-opencode-unique-gateway-secret-1234"
	secrets[oc.GatewayKeyRef] = ocKey

	cx := d.FindAgent("codex")
	_ = d.SetAgentManaged(cx.ID, true)

	// Simulate 0key config having been written to Claude Code, opencode, and Codex.
	ccContent := `{"apiKeyHelper": "agent-0key token ` + cc.ID + `"}`
	ocContent := `{"providers": {"0key": {"settings": {"apiKey": "` + ocKey + `"}}}}`
	cxContent := "[model_providers.0key.auth]\ncommand = \"agent-0key\"\nargs = [\"token\", \"" + cx.ID + "\"]\n"

	// 2a. Move Claude Code dir (delete old, create new with 0key ID).
	if err := os.RemoveAll(filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(movedClaude, "settings.json"), ccContent)
	envVars["CLAUDE_CONFIG_DIR"] = movedClaude

	// 2b. Move opencode dir (delete old, create new with 0key gateway key).
	if err := os.RemoveAll(filepath.Join(home, ".config", "opencode")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(movedOpenCode, "opencode.jsonc"), ocContent)
	envVars["OPENCODE_CONFIG_DIR"] = movedOpenCode

	// 2c. Move pi dir WITHOUT any 0key fingerprint -> must NOT be treated as a move.
	if err := os.RemoveAll(filepath.Join(home, ".pi", "agent")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(movedUnmanagedPi, "models.json"), `{"providers":{}}`)
	envVars["PI_CODING_AGENT_DIR"] = movedUnmanagedPi

	// 2d. Copy Codex dir (old STILL exists, new also has same 0key ID) -> BOTH kept.
	mustWrite(t, origCodex, cxContent)
	mustWrite(t, filepath.Join(copiedCodex, "config.toml"), cxContent)
	envVars["CODEX_HOME"] = copiedCodex

	// 3. Re-scan and merge.
	rep2, err := MergeScanned(d, Scan(env), getSecret)
	if err != nil {
		t.Fatal(err)
	}

	// Verify Claude Code and opencode were detected as moved, preserving settings.
	if len(rep2.Moved) != 2 {
		t.Fatalf("expected 2 moved agents (claude-code + opencode), got %d: %+v", len(rep2.Moved), rep2.Moved)
	}
	gotCC := d.FindAgent("cc-work")
	if gotCC == nil || gotCC.ID != cc.ID || !gotCC.Managed ||
		gotCC.ConfigPath != filepath.Join(movedClaude, "settings.json") ||
		gotCC.DefaultModel == nil || gotCC.DefaultModel.ModelID != "claude-sonnet-5-5" {
		t.Fatalf("moved claude-code did not preserve settings: %+v", gotCC)
	}
	gotOC := d.FindAgent("opencode")
	if gotOC == nil || gotOC.ID != oc.ID || !gotOC.Managed ||
		gotOC.ConfigPath != filepath.Join(movedOpenCode, "opencode.jsonc") {
		t.Fatalf("moved opencode did not preserve settings: %+v", gotOC)
	}

	// Verify pi (no 0key fingerprint) was added as a new instance, not moved.
	if pi2 := d.FindAgent("pi-2"); pi2 == nil || pi2.ConfigPath != movedUnmanagedPi {
		t.Fatalf("expected unmanaged moved pi to be added as pi-2, got agents: %+v", d.Agents)
	}

	// Verify Codex copy preserved BOTH original and copied instances independently.
	origCX := d.FindAgent("codex")
	copyCX := d.FindAgent("codex-2")
	if origCX == nil || copyCX == nil {
		t.Fatalf("expected both codex and codex-2 after copy, got agents: %+v", d.Agents)
	}
	if origCX.ID == copyCX.ID || origCX.GatewayKeyRef == copyCX.GatewayKeyRef {
		t.Fatalf("copied codex must have distinct ID and gateway key: %+v vs %+v", origCX, copyCX)
	}
	if origCX.ConfigPath != origCodex || copyCX.ConfigPath != filepath.Join(copiedCodex, "config.toml") {
		t.Fatalf("unexpected codex paths: orig=%q copy=%q", origCX.ConfigPath, copyCX.ConfigPath)
	}
}
