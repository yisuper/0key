package apply

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/agent-0key/agent-0key/internal/store"
)

func setupApplyStore(t *testing.T) (*store.Store, *store.Data, string) {
	t.Helper()
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	d := &store.Data{Version: 1, GatewayPort: 4100}

	if err := d.AddProvider("acme", "https://api.acme.test"); err != nil {
		t.Fatal(err)
	}
	ref, err := d.AddKey("acme", "main", "default", "sk-real-secret-9999")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(ref, "sk-real-secret-9999"); err != nil {
		t.Fatal(err)
	}
	k := d.FindProvider("acme").FindKey("main")
	k.Models = []store.Model{
		{ID: "claude-sonnet-4-5", Protocols: []store.Protocol{store.ProtoAnthropic}, ContextWindow: 200000, MaxTokens: 16384, Reasoning: true, Input: []string{"text", "image"}, Enabled: true},
		{ID: "gpt-5.4", Protocols: []store.Protocol{store.ProtoResponses}, ContextWindow: 400000, MaxTokens: 32768, Reasoning: true, Input: []string{"text", "image"}, Enabled: true},
		{ID: "deepseek-chat", Protocols: []store.Protocol{store.ProtoChat}, ContextWindow: 128000, MaxTokens: 8192, Enabled: true},
	}
	return s, d, k.ID
}

func TestApplyAllFiveAgents(t *testing.T) {
	s, d, keyID := setupApplyStore(t)
	root := t.TempDir()

	// 1. Claude Code
	claudeDir := filepath.Join(root, "claude")
	_ = os.MkdirAll(claudeDir, 0o700)
	claudeSettings := filepath.Join(claudeDir, "settings.json")
	_ = os.WriteFile(claudeSettings, []byte(`{"theme":"dark","env":{"KEEP":"1","ANTHROPIC_MODEL":"old"}}`), 0o600)
	cc, _ := d.AddAgent("claude-code", store.AgentClaudeCode, claudeSettings, "", store.AgentSourceManual)
	_ = d.SetAgentDefaultModel(cc.ID, store.ModelRef{KeyID: keyID, ModelID: "claude-sonnet-4-5"})
	ccPtr := d.FindAgentByID(cc.ID)
	res, err := Apply(s, d, ccPtr, Options{})
	if err != nil {
		t.Fatalf("claude apply: %v", err)
	}
	if res.BackupID == "" {
		t.Fatal("expected backup ID for claude")
	}
	b, _ := os.ReadFile(claudeSettings)
	var ccDoc map[string]any
	_ = json.Unmarshal(b, &ccDoc)
	if ccDoc["theme"] != "dark" || ccDoc["model"] != "claude-sonnet-4-5" {
		t.Fatalf("unexpected claude settings: %s", b)
	}
	env := ccDoc["env"].(map[string]any)
	if env["ANTHROPIC_BASE_URL"] != "http://127.0.0.1:4100" || env["KEEP"] != "1" {
		t.Fatalf("unexpected claude env: %v", env)
	}
	if _, hasOld := env["ANTHROPIC_MODEL"]; hasOld {
		t.Fatal("expected ANTHROPIC_MODEL to be removed")
	}

	// 2. Codex
	codexDir := filepath.Join(root, "codex")
	_ = os.MkdirAll(codexDir, 0o700)
	codexCfg := filepath.Join(codexDir, "config.toml")
	_ = os.WriteFile(codexCfg, []byte("# user comment\napproval_policy = \"on-request\"\n\n[projects.\"/tmp\"]\ntrust_level = \"trusted\"\n"), 0o600)
	cx, _ := d.AddAgent("codex", store.AgentCodex, codexCfg, "", store.AgentSourceManual)
	_ = d.SetAgentDefaultModel(cx.ID, store.ModelRef{KeyID: keyID, ModelID: "gpt-5.4"})
	if _, err := Apply(s, d, d.FindAgentByID(cx.ID), Options{}); err != nil {
		t.Fatalf("codex apply: %v", err)
	}
	cxBytes, _ := os.ReadFile(codexCfg)
	cxStr := string(cxBytes)
	for _, want := range []string{
		"# user comment",
		`approval_policy = "on-request"`,
		`[projects."/tmp"]`,
		`model_provider = "0key"`,
		`model = "gpt-5.4"`,
		`base_url = "http://127.0.0.1:4100/v1"`,
		`wire_api = "responses"`,
		`[model_providers.0key.auth]`,
		`command = "agent-0key"`,
	} {
		if !strings.Contains(cxStr, want) {
			t.Errorf("codex config missing %q:\n%s", want, cxStr)
		}
	}

	// 3. opencode (JSONC comment preservation + non-0key provider preservation)
	ocDir := filepath.Join(root, "opencode")
	_ = os.MkdirAll(ocDir, 0o700)
	ocFile := filepath.Join(ocDir, "opencode.jsonc")
	_ = os.WriteFile(ocFile, []byte("// my opencode config\n{\n  \"providers\": {\n    \"other\": { \"name\": \"keep\" }\n  }\n}\n"), 0o600)
	oc, _ := d.AddAgent("opencode", store.AgentOpenCode, ocFile, "", store.AgentSourceManual)
	_ = d.AddAgentModel(oc.ID, store.ModelRef{KeyID: keyID, ModelID: "claude-sonnet-4-5"})
	_ = d.AddAgentModel(oc.ID, store.ModelRef{KeyID: keyID, ModelID: "gpt-5.4"})
	_ = d.SetAgentDefaultModel(oc.ID, store.ModelRef{KeyID: keyID, ModelID: "deepseek-chat"})
	if _, err := Apply(s, d, d.FindAgentByID(oc.ID), Options{}); err != nil {
		t.Fatalf("opencode apply: %v", err)
	}
	ocBytes, _ := os.ReadFile(ocFile)
	ocStr := string(ocBytes)
	for _, want := range []string{
		"// my opencode config",
		`"other"`,
		`"0key/deepseek-chat"`,
		`"@opencode/ai/providers/anthropic-compatible"`,
		`"@opencode/ai/providers/openai-compatible-responses"`,
		`"@opencode/ai/providers/openai-compatible"`,
		`"http://127.0.0.1:4100/v1"`,
	} {
		if !strings.Contains(ocStr, want) {
			t.Errorf("opencode config missing %q:\n%s", want, ocStr)
		}
	}

	// 4. pi (models.json comment preservation + anthropic model-level baseUrl without /v1 + settings.json)
	piDir := filepath.Join(root, "pi")
	_ = os.MkdirAll(piDir, 0o700)
	piModels := filepath.Join(piDir, "models.json")
	_ = os.WriteFile(piModels, []byte("// keep comment\n{\n  \"providers\": { \"custom\": {} }\n}\n"), 0o600)
	piAgt, _ := d.AddAgent("pi", store.AgentPi, piDir, "", store.AgentSourceManual)
	_ = d.AddAgentModel(piAgt.ID, store.ModelRef{KeyID: keyID, ModelID: "claude-sonnet-4-5"})
	_ = d.SetAgentDefaultModel(piAgt.ID, store.ModelRef{KeyID: keyID, ModelID: "gpt-5.4"})
	if _, err := Apply(s, d, d.FindAgentByID(piAgt.ID), Options{}); err != nil {
		t.Fatalf("pi apply: %v", err)
	}
	piModStr, _ := os.ReadFile(piModels)
	for _, want := range []string{
		"// keep comment",
		`"custom"`,
		`"anthropic-messages"`,
		`"http://127.0.0.1:4100"`,
		`"http://127.0.0.1:4100/v1"`,
		`"!agent-0key token `,
	} {
		if !strings.Contains(string(piModStr), want) {
			t.Errorf("pi models.json missing %q:\n%s", want, piModStr)
		}
	}
	piSetBytes, _ := os.ReadFile(filepath.Join(piDir, "settings.json"))
	var piSet map[string]any
	if err := json.Unmarshal(piSetBytes, &piSet); err != nil {
		t.Fatalf("pi settings.json not strict JSON: %v", err)
	}
	if piSet["defaultProvider"] != "0key" || piSet["defaultModel"] != "gpt-5.4" {
		t.Fatalf("unexpected pi settings.json: %v", piSet)
	}

	// 5. dsh (cordis.patch.yml + 0600 .credentials.yaml)
	dshHome := filepath.Join(root, "dsh")
	dshProf := filepath.Join(dshHome, "profiles", "acp")
	_ = os.MkdirAll(dshProf, 0o700)
	dshPatch := filepath.Join(dshProf, "cordis.patch.yml")
	_ = os.WriteFile(dshPatch, []byte("- id: llm-pi-ai\n  config:\n    providers:\n      keep-custom:\n        api: openai-completions\n"), 0o600)
	dshAgt, _ := d.AddAgent("dsh", store.AgentDSH, dshPatch, "acp", store.AgentSourceManual)
	d.FindAgentByID(dshAgt.ID).HiddenModels = []store.ModelRef{{KeyID: keyID, ModelID: "deepseek-chat"}}
	if _, err := Apply(s, d, d.FindAgentByID(dshAgt.ID), Options{}); err != nil {
		t.Fatalf("dsh apply: %v", err)
	}
	patchBytes, _ := os.ReadFile(dshPatch)
	var patchEntries []map[string]any
	if err := yaml.Unmarshal(patchBytes, &patchEntries); err != nil {
		t.Fatal(err)
	}
	provs := patchEntries[0]["config"].(map[string]any)["providers"].(map[string]any)
	if _, ok := provs["keep-custom"]; !ok {
		t.Fatal("dsh lost keep-custom provider")
	}
	if _, ok := provs["0key-anthropic"]; !ok {
		t.Fatal("dsh missing 0key-anthropic")
	}
	if _, ok := provs["0key-responses"]; !ok {
		t.Fatal("dsh missing 0key-responses")
	}
	if _, ok := provs["0key-chat"]; ok {
		t.Fatal("dsh should not write empty 0key-chat route")
	}
	credsPath := filepath.Join(dshHome, ".credentials.yaml")
	fi, err := os.Stat(credsPath)
	if err != nil {
		t.Fatalf("missing .credentials.yaml: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf(".credentials.yaml mode = %o, want 0600", fi.Mode().Perm())
	}

	// 6. RestoreOriginal for Claude Code
	bakID, err := RestoreOriginal(s, ccPtr)
	if err != nil || bakID == "" {
		t.Fatalf("RestoreOriginal failed: id=%q err=%v", bakID, err)
	}
	restored, _ := os.ReadFile(claudeSettings)
	if !strings.Contains(string(restored), `"ANTHROPIC_MODEL":"old"`) {
		t.Fatalf("expected original claude settings restored, got: %s", restored)
	}

	// 7. RestoreAllManagedForQuit + SilentRetakeover round-trip
	_ = d.SetAgentManaged(cc.ID, true)
	if _, err := Apply(s, d, d.FindAgentByID(cc.ID), Options{}); err != nil {
		t.Fatalf("re-apply claude: %v", err)
	}
	_ = s.Save(d)
	ids, err := RestoreAllManagedForQuit(s, d)
	if err != nil || len(ids) != 1 || ids[0] != cc.ID {
		t.Fatalf("RestoreAllManagedForQuit = %v, err=%v", ids, err)
	}
	afterQuit, _ := os.ReadFile(claudeSettings)
	if !strings.Contains(string(afterQuit), `"ANTHROPIC_MODEL":"old"`) {
		t.Fatalf("expected original config after quit restore, got: %s", afterQuit)
	}
	n, err := SilentRetakeover(s)
	if err != nil || n != 1 {
		t.Fatalf("SilentRetakeover = %d, err=%v", n, err)
	}
	afterRestart, _ := os.ReadFile(claudeSettings)
	if !strings.Contains(string(afterRestart), `"apiKeyHelper"`) {
		t.Fatalf("expected 0key config re-applied after SilentRetakeover, got: %s", afterRestart)
	}
	dReload, _ := s.Load()
	if len(dReload.PendingRetakeover) != 0 {
		t.Fatalf("expected PendingRetakeover cleared, got %v", dReload.PendingRetakeover)
	}
}

func TestHideModelUpdatesOpenCodeAndCreatesHistory(t *testing.T) {
	s, d, keyID := setupApplyStore(t)
	root := t.TempDir()

	ocFile := filepath.Join(root, "opencode", "opencode.jsonc")
	_ = os.MkdirAll(filepath.Dir(ocFile), 0o700)
	_ = os.WriteFile(ocFile, []byte("{}\n"), 0o600)

	oc, _ := d.AddAgent("opencode", store.AgentOpenCode, ocFile, "", store.AgentSourceManual)
	_ = d.SetAgentManaged(oc.ID, true)
	// Do NOT call AddAgentModel; all enabled compatible models should be synced.
	if _, err := Apply(s, d, d.FindAgentByID(oc.ID), Options{Summary: "Enabled management"}); err != nil {
		t.Fatalf("initial apply: %v", err)
	}
	b1, _ := os.ReadFile(ocFile)
	if !strings.Contains(string(b1), `"acme/gpt-5.4"`) {
		t.Fatalf("expected provider/model display name in opencode config:\n%s", b1)
	}

	// Hide gpt-5.4 -> should update opencode.jsonc and create a new history snapshot.
	d.FindAgentByID(oc.ID).HiddenModels = []store.ModelRef{{KeyID: keyID, ModelID: "gpt-5.4"}}
	res, err := Apply(s, d, d.FindAgentByID(oc.ID), Options{Summary: "Hid 1 model"})
	if err != nil {
		t.Fatalf("hide apply: %v", err)
	}
	if res.BackupID == "" {
		t.Fatalf("expected a backup history entry when hiding a visible model in opencode")
	}
	b2, _ := os.ReadFile(ocFile)
	if strings.Contains(string(b2), `"gpt-5.4"`) {
		t.Fatalf("expected hidden model gpt-5.4 removed from opencode config:\n%s", b2)
	}
}
