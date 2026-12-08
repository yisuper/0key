package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeProviderURL(t *testing.T) {
	cases := map[string]string{
		"https://ai.corp.com/":                      "https://ai.corp.com",
		"https://ai.corp.com/v1":                    "https://ai.corp.com",
		"https://ai.corp.com/v1/":                   "https://ai.corp.com",
		"https://ai.corp.com/v1/messages":           "https://ai.corp.com",
		"https://ai.corp.com/v1/chat/completions":   "https://ai.corp.com",
		"https://ai.corp.com/v1/responses/":         "https://ai.corp.com",
		"https://ai.corp.com/llm-proxy/v1/messages": "https://ai.corp.com/llm-proxy",
	}
	for in, want := range cases {
		if got := NormalizeProviderURL(in); got != want {
			t.Errorf("NormalizeProviderURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProviderAndKeyRoundTrip(t *testing.T) {
	t.Setenv("ZEROKEY_HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Load()
	if err := d.AddProvider("newapi", "https://ai.corp.com/v1/messages"); err != nil {
		t.Fatal(err)
	}
	ref, err := d.AddKey("newapi", "claude", "claude", "sk-abcdef12345678")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(ref, "sk-abcdef12345678"); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}

	d2, _ := s.Load()
	p := d2.FindProvider("newapi")
	if p == nil || !strings.HasPrefix(p.ID, "prv_") || p.URL != "https://ai.corp.com" {
		t.Fatalf("unexpected provider: %+v", p)
	}
	k := p.FindKey("claude")
	if k == nil || !strings.HasPrefix(k.ID, "key_") || k.Last4 != "5678" || k.SecretRef != "key:"+k.ID {
		t.Fatalf("unexpected key: %+v", k)
	}
	if p2, k2 := d2.FindKeyByID(k.ID); p2 == nil || k2 == nil || p2.ID != p.ID || k2.ID != k.ID {
		t.Fatalf("FindKeyByID failed: %+v %+v", p2, k2)
	}
	if v, _ := s.GetSecret(ref); v != "sk-abcdef12345678" {
		t.Fatalf("secret = %q", v)
	}
	if err := d2.AddProvider("newapi", "x"); err == nil {
		t.Fatal("duplicate provider accepted")
	}
}

func TestAgentPerInstanceGatewayKeyAndModelRef(t *testing.T) {
	t.Setenv("ZEROKEY_HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Load()
	if err := d.AddProvider("openrouter", "https://openrouter.ai/api/v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddKey("openrouter", "main", "", "sk-or-1234567890"); err != nil {
		t.Fatal(err)
	}
	keyID := d.FindProvider("openrouter").FindKey("main").ID

	// Same Name with different Profiles is allowed; (Name, Profile) must be unique.
	a1, err := d.AddAgent("dsh", AgentDSH, "/home/u/.dsh", "web", AgentSourceScanned)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := d.AddAgent("dsh", AgentDSH, "/home/u/.dsh", "desktop", AgentSourceScanned)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddAgent("dsh", AgentDSH, "/home/u/.dsh", "web", AgentSourceScanned); err == nil {
		t.Fatal("duplicate (name, profile) accepted")
	}
	// Model IDs containing '/' work safely with structured ModelRef.
	ref := ModelRef{KeyID: keyID, ModelID: "anthropic/claude-sonnet-5-5"}
	target := d.FindAgent(a1.ID)
	target.DefaultModel = &ref
	target.Models = []ModelRef{ref}
	target.TierMap = map[string]ModelRef{"sonnet": ref}

	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}

	k1a, err := s.EnsureGatewayKey(a1.GatewayKeyRef)
	if err != nil {
		t.Fatal(err)
	}
	k1b, err := s.EnsureGatewayKey(a1.GatewayKeyRef)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := s.EnsureGatewayKey(a2.GatewayKeyRef)
	if err != nil {
		t.Fatal(err)
	}
	if k1a == "" || k1a != k1b {
		t.Fatalf("agent gateway key not stable: %q vs %q", k1a, k1b)
	}
	if k1a == k2 {
		t.Fatalf("distinct agents must have distinct gateway keys: %q", k1a)
	}

	d2, _ := s.Load()
	got := d2.FindAgent("dsh/web")
	if got == nil || got.ID != a1.ID || got.Name != "dsh" || got.Type != AgentDSH || got.Profile != "web" {
		t.Fatalf("unexpected agent by name/profile: %+v", got)
	}
	if d2.FindAgent(a2.ID) == nil || d2.FindAgent("dsh/desktop").ID != a2.ID {
		t.Fatalf("failed to find second profile under same name")
	}
	if got.DefaultModel == nil || got.DefaultModel.KeyID != keyID || got.DefaultModel.ModelID != "anthropic/claude-sonnet-5-5" {
		t.Fatalf("unexpected default model: %+v", got.DefaultModel)
	}
}

func TestResolveDir(t *testing.T) {
	customHome := t.TempDir()
	xdgDir := t.TempDir()

	// 1. ZEROKEY_HOME takes precedence over AGENT_0KEY_HOME and XDG_CONFIG_HOME.
	t.Setenv("ZEROKEY_HOME", customHome)
	t.Setenv("AGENT_0KEY_HOME", xdgDir)
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	got, err := ResolveDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != customHome {
		t.Fatalf("ResolveDir() = %q, want %q", got, customHome)
	}

	// 2. XDG_CONFIG_HOME takes precedence over platform default.
	t.Setenv("ZEROKEY_HOME", "")
	t.Setenv("AGENT_0KEY_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	got, err = ResolveDir()
	if err != nil {
		t.Fatal(err)
	}
	wantXDG := filepath.Join(xdgDir, "0key")
	if got != wantXDG {
		t.Fatalf("ResolveDir() = %q, want %q", got, wantXDG)
	}

	// 3. Falls back to ~/.config/0key (XDG default) when all env vars are empty.
	t.Setenv("ZEROKEY_HOME", "")
	t.Setenv("AGENT_0KEY_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	got, err = ResolveDir()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	wantDefault := filepath.Join(home, ".config", "0key")
	if got != wantDefault {
		t.Fatalf("ResolveDir() = %q, want %q", got, wantDefault)
	}
}

func TestResolveDataDir(t *testing.T) {
	customHome := t.TempDir()
	xdgData := t.TempDir()

	// 1. ZEROKEY_HOME takes precedence over XDG_DATA_HOME.
	t.Setenv("ZEROKEY_HOME", customHome)
	t.Setenv("AGENT_0KEY_HOME", "")
	t.Setenv("XDG_DATA_HOME", xdgData)
	got, err := ResolveDataDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != customHome {
		t.Fatalf("ResolveDataDir() = %q, want %q", got, customHome)
	}

	// 2. XDG_DATA_HOME takes precedence over default ~/.local/share/0key.
	t.Setenv("ZEROKEY_HOME", "")
	t.Setenv("XDG_DATA_HOME", xdgData)
	got, err = ResolveDataDir()
	if err != nil {
		t.Fatal(err)
	}
	wantXDG := filepath.Join(xdgData, "0key")
	if got != wantXDG {
		t.Fatalf("ResolveDataDir() = %q, want %q", got, wantXDG)
	}

	// 3. Falls back to ~/.local/share/0key (XDG default) when all env vars are empty.
	t.Setenv("XDG_DATA_HOME", "")
	got, err = ResolveDataDir()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	wantDefault := filepath.Join(home, ".local", "share", "0key")
	if got != wantDefault {
		t.Fatalf("ResolveDataDir() = %q, want %q", got, wantDefault)
	}
}

func TestMask(t *testing.T) {
	if got := Mask("sk-1234567890abcd"); got != "sk-****abcd" {
		t.Fatalf("Mask = %q", got)
	}
	if got := Mask("0key-1234567890abcdef"); got != "0key-****cdef" {
		t.Fatalf("Mask gateway key = %q", got)
	}
}

func TestAgentOperationsAndModelBinding(t *testing.T) {
	t.Setenv("ZEROKEY_HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Load()
	_ = d.AddProvider("anyrouter", "https://anyrouter.example")
	_, _ = d.AddKey("anyrouter", "main", "claude", "sk-1234567890123456")
	k := d.FindProvider("anyrouter").FindKey("main")
	k.Models = []Model{
		{ID: "claude-sonnet-5-5", Protocols: []Protocol{ProtoAnthropic}, Enabled: true},
		{ID: "gpt-6.1-sol", Protocols: []Protocol{ProtoResponses}, Enabled: true},
		{ID: "claude-haiku-5-5", Protocols: []Protocol{ProtoAnthropic}, Enabled: false},
	}

	cc, err := d.AddAgent("claude-code", AgentClaudeCode, "/tmp/cc", "", AgentSourceScanned)
	if err != nil {
		t.Fatal(err)
	}
	manual, err := d.AddAgent("custom-cc", AgentClaudeCode, "", "", AgentSourceManual)
	if err != nil {
		t.Fatal(err)
	}

	// Gateway key rotate & custom set
	k1, err := s.EnsureGatewayKey(cc.GatewayKeyRef)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := s.RotateGatewayKey(cc.GatewayKeyRef)
	if err != nil || k2 == k1 {
		t.Fatalf("RotateGatewayKey failed: %q vs %q, err=%v", k1, k2, err)
	}
	if err := s.SetGatewayKey(cc.GatewayKeyRef, "0key-custom-secret-value-1234"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSecret(cc.GatewayKeyRef); got != "0key-custom-secret-value-1234" {
		t.Fatalf("custom gateway key = %q", got)
	}

	// Hide works for both scanned and manual agents
	if err := d.SetAgentHidden(cc.ID, true); err != nil {
		t.Fatal(err)
	}
	if !d.FindAgent(cc.ID).Hidden {
		t.Fatal("expected scanned agent hidden")
	}
	if err := d.SetAgentHidden(manual.ID, true); err != nil {
		t.Fatalf("expected hiding manual agent to succeed: %v", err)
	}
	if err := d.SetAgentHidden(manual.ID, false); err != nil {
		t.Fatal(err)
	}
	// Enable unhides
	if err := d.SetAgentManaged(cc.ID, true); err != nil {
		t.Fatal(err)
	}
	if d.FindAgent(cc.ID).Hidden || !d.FindAgent(cc.ID).Managed {
		t.Fatal("expected enable to unhide and mark managed")
	}

	// Rename preserves ID and GatewayKeyRef
	if err := d.RenameAgent("claude-code", "cc-work"); err != nil {
		t.Fatal(err)
	}
	if a := d.FindAgent("cc-work"); a == nil || a.ID != cc.ID || a.GatewayKeyRef != cc.GatewayKeyRef {
		t.Fatalf("rename broke identity: %+v", a)
	}

	// Model resolution and protocol filtering
	sonnetRef, _, _, _, err := d.ResolveModelRef("anyrouter/claude-sonnet-5-5")
	if err != nil {
		t.Fatal(err)
	}
	gptRef, _, _, _, err := d.ResolveModelRef("anyrouter/main/gpt-6.1-sol")
	if err != nil {
		t.Fatal(err)
	}
	haikuRef, _, _, _, err := d.ResolveModelRef("anyrouter/claude-haiku-5-5")
	if err != nil {
		t.Fatal(err)
	}

	if err := d.SetAgentDefaultModel("cc-work", sonnetRef); err != nil {
		t.Fatalf("expected anthropic model accepted for claude-code: %v", err)
	}
	if err := d.AddAgentModel("cc-work", gptRef); err == nil {
		t.Fatal("expected responses-only model rejected for claude-code")
	}
	if err := d.AddAgentModel("cc-work", haikuRef); err == nil {
		t.Fatal("expected disabled model rejected for claude-code")
	}
	if err := d.RemoveAgentModel("cc-work", sonnetRef); err != nil {
		t.Fatal(err)
	}
	if d.FindAgent("cc-work").DefaultModel != nil || len(d.FindAgent("cc-work").Models) != 0 {
		t.Fatalf("expected default and models cleared: %+v", d.FindAgent("cc-work"))
	}
}

func TestModelProtocols(t *testing.T) {
	k := Key{
		Name: "main",
		Models: []Model{
			{ID: "claude-sonnet-5-5", Protocols: []Protocol{ProtoAnthropic}, Enabled: true},
		},
	}
	if err := k.SetModelProtocols("claude-sonnet-5-5", []Protocol{ProtoAnthropic, ProtoChat, ProtoAnthropic}); err != nil {
		t.Fatalf("SetModelProtocols: %v", err)
	}
	m := k.Models[0]
	if m.PrimaryProtocol() != ProtoAnthropic {
		t.Fatalf("PrimaryProtocol = %q, want anthropic", m.PrimaryProtocol())
	}
	if !m.HasProtocol(ProtoAnthropic) || !m.HasProtocol(ProtoChat) || m.HasProtocol(ProtoResponses) {
		t.Fatalf("unexpected protocols: %v", m.Protocols)
	}
	if len(m.Protocols) != 2 {
		t.Fatalf("expected deduplicated len 2, got %v", m.Protocols)
	}
	if err := k.SetModelProtocols("claude-sonnet-5-5", nil); err == nil {
		t.Fatal("empty protocols should fail")
	}
	if err := k.SetModelProtocols("claude-sonnet-5-5", []Protocol{"invalid"}); err == nil {
		t.Fatal("invalid protocol should fail")
	}
	if err := k.SetModelProtocols("missing", []Protocol{ProtoChat}); err == nil {
		t.Fatal("unknown model should fail")
	}
}
