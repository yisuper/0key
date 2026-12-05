package tui

import (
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
