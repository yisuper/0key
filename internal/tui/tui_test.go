package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/agent-0key/agent-0key/internal/store"
)

func TestTUINavigationAndFuzzySearch(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	d := &store.Data{Version: 1, GatewayPort: 4100}
	_ = d.AddProvider("acme", "https://api.acme.test")
	ref, _ := d.AddKey("acme", "main", "default", "sk-test-1234567890")
	_ = s.SetSecret(ref, "sk-test-1234567890")
	k := d.FindProvider("acme").FindKey("main")
	k.Models = []store.Model{
		{ID: "claude-sonnet-5-5", Protocols: []store.Protocol{store.ProtoAnthropic}, ContextWindow: 1000000, Enabled: true},
		{ID: "gpt-6.1-sol", Protocols: []store.Protocol{store.ProtoResponses}, ContextWindow: 400000, Enabled: true},
	}
	agt, _ := d.AddAgent("claude-code", store.AgentClaudeCode, "", "", store.AgentSourceManual)
	_ = d.SetAgentManaged(agt.ID, true)
	_ = s.Save(d)

	m, err := New(s)
	if err != nil {
		t.Fatal(err)
	}

	// Render initial Agents view.
	v := m.View()
	if !strings.Contains(v, "claude-code") {
		t.Fatalf("expected claude-code in view:\n%s", v)
	}

	// Enter agent detail -> should filter to Anthropic models only!
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	v = m.View()
	if !strings.Contains(v, "claude-sonnet-5-5") {
		t.Fatalf("expected claude-sonnet-5-5 in agent detail:\n%s", v)
	}
	if strings.Contains(v, "gpt-6.1-sol") {
		t.Fatalf("did not expect non-Anthropic gpt-6.1-sol in Claude Code detail:\n%s", v)
	}

	// Select default model with Enter
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if m.data.FindAgentByID(agt.ID).DefaultModel == nil {
		t.Fatal("expected default model to be set")
	}

	// Back to list and switch to Providers tab
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = nm.(Model)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	m = nm.(Model)
	if m.tab != tabProviders || !strings.Contains(m.View(), "acme") {
		t.Fatalf("expected Providers tab with acme:\n%s", m.View())
	}

	// Fuzzy match helper check
	if !fuzzyMatch("acme/claude-sonnet-5-5", "cs55") {
		t.Fatal("expected fuzzyMatch to succeed")
	}
	if fuzzyMatch("acme/claude-sonnet-5-5", "gpt") {
		t.Fatal("expected fuzzyMatch to fail")
	}
}

func TestTUIDisableProtectionTestDisableFailedAndColumnAlignment(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	d := &store.Data{Version: 1, GatewayPort: 4100}
	_ = d.AddProvider("acme", "https://api.acme.test")
	ref, _ := d.AddKey("acme", "main", "default", "sk-test-1234567890")
	_ = s.SetSecret(ref, "sk-test-1234567890")
	k := d.FindProvider("acme").FindKey("main")
	k.Models = []store.Model{
		{ID: "claude-sonnet-5-5", Protocols: []store.Protocol{store.ProtoAnthropic}, ContextWindow: 200000, Enabled: true},
		{ID: "claude-haiku-4-5", Protocols: []store.Protocol{store.ProtoAnthropic}, ContextWindow: 200000, Enabled: true},
	}
	a1, _ := d.AddAgent("claude-code", store.AgentClaudeCode, "", "", store.AgentSourceManual)
	_ = d.SetAgentManaged(a1.ID, true)
	_ = d.SetAgentDefaultModel(a1.ID, store.ModelRef{KeyID: k.ID, ModelID: "claude-sonnet-5-5"})
	a2, _ := d.AddAgent("codex", store.AgentCodex, "", "", store.AgentSourceManual)
	_ = d.SetAgentManaged(a2.ID, false)
	_ = s.Save(d)

	m, err := New(s)
	if err != nil {
		t.Fatal(err)
	}

	// Verify Agents list header & column alignment helper
	view := m.View()
	if !strings.Contains(view, "Agent") || !strings.Contains(view, "Status") || !strings.Contains(view, "Model") {
		t.Fatalf("expected aligned column headers in Agents view:\n%s", view)
	}

	// Switch to Providers tab -> pressing 'd' should block disabling provider while its model is default
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	m = nm.(Model)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = nm.(Model)
	if m.data.Providers[0].Disabled {
		t.Fatal("expected provider disable to be blocked when model is an agent default")
	}

	// Drill into provider -> key -> models
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)

	// Simulate test results: sonnet OK, haiku failed -> pressing 'f' disables only haiku
	nm, _ = m.Update(testAllMsg{
		KeyID: k.ID,
		Results: map[string]modelTestResult{
			"claude-sonnet-5-5": {OK: true, LatencyMs: 120},
			"claude-haiku-4-5":  {OK: false, Status: 404, Err: "not found"},
		},
	})
	m = nm.(Model)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	m = nm.(Model)
	_, updatedKey := m.data.FindKeyByID(k.ID)
	if !updatedKey.Models[0].Enabled || updatedKey.Models[1].Enabled {
		t.Fatalf("expected sonnet enabled and failed haiku disabled, got %+v", updatedKey.Models)
	}
}

func TestTUIEditPrompts(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	d := &store.Data{Version: 1, GatewayPort: 4100}
	_ = d.AddProvider("acme", "https://api.acme.test")
	ref, _ := d.AddKey("acme", "main", "default", "sk-test-1234567890")
	_ = s.SetSecret(ref, "sk-test-1234567890")
	agt, _ := d.AddAgent("claude-code", store.AgentClaudeCode, "", "", store.AgentSourceManual)
	_ = s.Save(d)

	m, err := New(s)
	if err != nil {
		t.Fatal(err)
	}

	typeString := func(text string) {
		nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
		m = nm.(Model)
		for _, r := range text {
			nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			m = nm.(Model)
		}
		nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = nm.(Model)
	}

	// 1. Rename agent ('r')
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = nm.(Model)
	typeString("my-claude")
	if got := m.data.FindAgentByID(agt.ID).Name; got != "my-claude" {
		t.Fatalf("expected renamed agent my-claude, got %q", got)
	}

	// 2. Set agent config path ('p') — must contain valid settings.json for claude-code
	cfgPath := dir
	_ = os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0o600)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	m = nm.(Model)
	typeString(cfgPath)
	if got := m.data.FindAgentByID(agt.ID).ConfigPath; got != cfgPath {
		t.Fatalf("expected config path %q, got %q (status=%q)", cfgPath, got, m.statusMsg)
	}

	// 3. Switch to Providers -> rename provider ('r')
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	m = nm.(Model)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = nm.(Model)
	typeString("acme-renamed")
	if got := m.data.Providers[0].Name; got != "acme-renamed" {
		t.Fatalf("expected renamed provider acme-renamed, got %q", got)
	}

	// 4. Enter provider keys -> rename key ('r') and edit group ('g')
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = nm.(Model)
	typeString("prod")
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	m = nm.(Model)
	typeString("claude-group")
	k := m.data.Providers[0].Keys[0]
	if k.Name != "prod" || k.Group != "claude-group" {
		t.Fatalf("expected key prod / claude-group, got %q / %q", k.Name, k.Group)
	}
}

func TestTUISettingsAndAbout(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	if err := s.Save(&store.Data{Version: 1, GatewayPort: 4100}); err != nil {
		t.Fatal(err)
	}
	m, err := New(s)
	if err != nil {
		t.Fatal(err)
	}

	// Tab 5 is Settings (when ShowGatewayPage is false: 1 Agents, 2 Providers, 3 Activity, 4 Backup, 5 Settings, 6 About).
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}})
	m = nm.(Model)
	if m.tab != tabSettings {
		t.Fatalf("expected tabSettings, got %v", m.tab)
	}
	v := m.View()
	for _, want := range []string{"Gateway Port", "Lite Mode Idle Timeout", "Appearance", "Language", "Outbound Proxy", "Browser Extension"} {
		if !strings.Contains(v, want) {
			t.Fatalf("expected %q in settings view:\n%s", want, v)
		}
	}

	// Tab 6 is About.
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'6'}})
	m = nm.(Model)
	if m.tab != tabAbout || !strings.Contains(m.View(), "About 0key") {
		t.Fatalf("expected About view, got tab=%v:\n%s", m.tab, m.View())
	}
}

