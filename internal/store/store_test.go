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
	t.Setenv("AGENT_0KEY_HOME", t.TempDir())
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
	t.Setenv("AGENT_0KEY_HOME", t.TempDir())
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
	a1, err := d.AddAgent("dsh", AgentDSH, "/home/u/.dsh", "web")
	if err != nil {
		t.Fatal(err)
	}
	a2, err := d.AddAgent("dsh", AgentDSH, "/home/u/.dsh", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddAgent("dsh", AgentDSH, "/home/u/.dsh", "web"); err == nil {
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

	// 1. AGENT_0KEY_HOME takes precedence over XDG_CONFIG_HOME.
	t.Setenv("AGENT_0KEY_HOME", customHome)
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	got, err := ResolveDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != customHome {
		t.Fatalf("ResolveDir() = %q, want %q", got, customHome)
	}

	// 2. XDG_CONFIG_HOME takes precedence over platform default.
	t.Setenv("AGENT_0KEY_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	got, err = ResolveDir()
	if err != nil {
		t.Fatal(err)
	}
	wantXDG := filepath.Join(xdgDir, "agent-0key")
	if got != wantXDG {
		t.Fatalf("ResolveDir() = %q, want %q", got, wantXDG)
	}

	// 3. Falls back to platform default config directory when both are empty.
	t.Setenv("AGENT_0KEY_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	got, err = ResolveDir()
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	wantDefault := filepath.Join(base, "agent-0key")
	if got != wantDefault {
		t.Fatalf("ResolveDir() = %q, want %q", got, wantDefault)
	}
}

func TestMask(t *testing.T) {
	if got := Mask("sk-1234567890abcd"); got != "sk-****abcd" {
		t.Fatalf("Mask = %q", got)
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
