package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-0key/agent-0key/internal/store"
)

func TestDoctorDetectsConflicts(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	online := true

	// Write a fake ~/.zshrc with ANTHROPIC_MODEL on line 2.
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("# shell\nexport ANTHROPIC_MODEL=claude-opus-4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Claude Code config
	ccFile := filepath.Join(home, ".claude", "settings.json")
	_ = os.MkdirAll(filepath.Dir(ccFile), 0o700)
	_ = os.WriteFile(ccFile, []byte(`{}`), 0o600)

	// pi config with conflicting auth.json
	piDir := filepath.Join(home, ".pi", "agent")
	_ = os.MkdirAll(piDir, 0o700)
	_ = os.WriteFile(filepath.Join(piDir, "models.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(piDir, "auth.json"), []byte(`{"0key":{"type":"api_key","key":"old"}}`), 0o600)

	// dsh config with 0644 .credentials.yaml and global override
	dshHome := filepath.Join(home, ".dsh")
	dshProf := filepath.Join(dshHome, "profiles", "acp")
	_ = os.MkdirAll(dshProf, 0o700)
	dshPatch := filepath.Join(dshProf, "cordis.patch.yml")
	_ = os.WriteFile(dshPatch, []byte("[]\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dshHome, "cordis.patch.yml"), []byte("- id: llm-pi-ai\n  config: {}\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dshHome, ".credentials.yaml"), []byte("version: 1\nrefs: {}\n"), 0o644)
	_ = os.Chmod(filepath.Join(dshHome, ".credentials.yaml"), 0o644)

	d := &store.Data{Version: 1, GatewayPort: 4100}
	cc, _ := d.AddAgent("claude-code", store.AgentClaudeCode, ccFile, "", store.AgentSourceManual)
	_ = d.SetAgentManaged(cc.ID, true)
	piAgt, _ := d.AddAgent("pi", store.AgentPi, piDir, "", store.AgentSourceManual)
	_ = d.SetAgentManaged(piAgt.ID, true)
	dshAgt, _ := d.AddAgent("dsh", store.AgentDSH, dshPatch, "acp", store.AgentSourceManual)
	_ = d.SetAgentManaged(dshAgt.ID, true)

	envMap := map[string]string{
		"ANTHROPIC_MODEL":        "claude-opus-4",
		"CLAUDE_CODE_USE_VERTEX": "1",
	}
	env := Env{
		HomeDir: home,
		Cwd:     cwd,
		LookupEnv: func(k string) (string, bool) {
			v, ok := envMap[k]
			return v, ok
		},
		GatewayOnline: &online,
	}

	// Claude report
	ccRep := CheckAgent(nil, d, d.FindAgentByID(cc.ID), env)
	hasModelWarn, hasVertexErr := false, false
	for _, iss := range ccRep.Issues {
		if iss.Code == "env_anthropic_model" && strings.Contains(iss.Fix, ".zshrc line 2") {
			hasModelWarn = true
		}
		if iss.Code == "claude_cloud_bypass" {
			hasVertexErr = true
		}
	}
	if !hasModelWarn || !hasVertexErr {
		t.Fatalf("claude issues missing expected entries: %+v", ccRep.Issues)
	}

	// pi report
	piRep := CheckAgent(nil, d, d.FindAgentByID(piAgt.ID), env)
	foundAuthConflict := false
	for _, iss := range piRep.Issues {
		if iss.Code == "pi_auth_json_override" {
			foundAuthConflict = true
		}
	}
	if !foundAuthConflict {
		t.Fatalf("pi issues missing pi_auth_json_override: %+v", piRep.Issues)
	}

	// dsh report
	dshRep := CheckAgent(nil, d, d.FindAgentByID(dshAgt.ID), env)
	codes := map[string]bool{}
	for _, iss := range dshRep.Issues {
		codes[iss.Code] = true
	}
	for _, want := range []string{"dsh_global_patch_override", "dsh_creds_perm", "dsh_creds_key_missing"} {
		if !codes[want] {
			t.Errorf("dsh issues missing %q: %+v", want, dshRep.Issues)
		}
	}

	// Regression check: when Cwd == HomeDir, ~/.claude/settings.json must NOT be flagged as project config.
	homeEnv := Env{
		HomeDir:       home,
		Cwd:           home,
		LookupEnv:     func(string) (string, bool) { return "", false },
		GatewayOnline: &online,
	}
	ccHomeRep := CheckAgent(nil, d, d.FindAgentByID(cc.ID), homeEnv)
	for _, iss := range ccHomeRep.Issues {
		if iss.Code == "claude_project_settings" {
			t.Fatalf("unexpected false positive claude_project_settings when Cwd==HomeDir: %+v", iss)
		}
	}
}
