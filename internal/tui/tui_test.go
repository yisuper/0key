package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/agent-0key/agent-0key/internal/backup"
	"github.com/agent-0key/agent-0key/internal/gateway"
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

func TestTUIBackupAndActivityAlignment(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	if err := s.Save(&store.Data{Version: 1, GatewayPort: 4100}); err != nil {
		t.Fatal(err)
	}

	appMgr := backup.NewAppManager(s.BackupBaseDir())
	if _, err := appMgr.CreateWithSummary(s, "manual", "First backup", false, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := appMgr.CreateWithSummary(s, "manual", "Second backup", false, 20); err != nil {
		t.Fatal(err)
	}

	act := gateway.NewActivityLog(gateway.ActivityPath(s), 500)
	now := time.Now()
	act.Record(gateway.ActivityEntry{
		Timestamp:    now,
		AgentName:    "claude-code",
		Model:        "claude-sonnet-4-20250514",
		ProviderName: "acme-provider",
		KeyName:      "default",
		StatusCode:   200,
		LatencyMs:    120,
	})
	act.Record(gateway.ActivityEntry{
		Timestamp:    now,
		AgentName:    "代理测试",
		Model:        "gpt-5",
		ProviderName: "供应商",
		KeyName:      "主密钥",
		StatusCode:   200,
		LatencyMs:    85,
	})

	m, err := New(s)
	if err != nil {
		t.Fatal(err)
	}

	// Backup view: first backup row must start at column 0 with "> " (not shifted right by lipgloss multiline padding).
	backupView := m.viewBackup()
	var firstRow, secondRow string
	for _, line := range strings.Split(backupView, "\n") {
		if strings.Contains(line, "Second backup") {
			firstRow = line
		} else if strings.Contains(line, "First backup") {
			secondRow = line
		}
	}
	if !strings.HasPrefix(firstRow, "> ") {
		t.Fatalf("expected first backup row to start with \"> \", got %q\nfull view:\n%s", firstRow, backupView)
	}
	if !strings.HasPrefix(secondRow, "  ") {
		t.Fatalf("expected second backup row to start with \"  \", got %q\nfull view:\n%s", secondRow, backupView)
	}

	// Activity view: status column must align visually across rows with long model IDs and CJK names.
	actView := m.viewActivity()
	var statusCols []int
	for _, line := range strings.Split(actView, "\n") {
		idx := strings.Index(line, "200")
		if idx < 0 {
			continue
		}
		statusCols = append(statusCols, lipgloss.Width(line[:idx]))
	}
	if len(statusCols) != 2 {
		t.Fatalf("expected 2 activity rows, got %d:\n%s", len(statusCols), actView)
	}
	if statusCols[0] != statusCols[1] {
		t.Fatalf("expected activity status column to align visually, got %v:\n%s", statusCols, actView)
	}
}

func TestTUIVaultUnlockGateAndSettingsKDFSwitch(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	d := &store.Data{Version: 1, GatewayPort: 4100}
	_ = d.AddProvider("acme", "https://api.acme.test")
	ref, _ := d.AddKey("acme", "main", "default", "sk-secret-tui-9999")
	_ = s.SetSecret(ref, "sk-secret-tui-9999")
	_ = s.Save(d)

	const masterPW = "tui-master-pass"
	if err := s.SetupVault(masterPW); err != nil {
		t.Fatalf("SetupVault: %v", err)
	}
	s.LockVault()

	// Launching TUI with a locked initialized vault must show the unlock gate.
	m, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	if !m.vaultLocked {
		t.Fatal("expected TUI to start in vaultLocked state")
	}
	if !strings.Contains(m.View(), "Master Password Required") {
		t.Fatalf("expected unlock gate view, got:\n%s", m.View())
	}

	typeString := func(in string) {
		for _, r := range in {
			nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			m = nm.(Model)
		}
	}

	// Wrong password keeps vault locked and shows error.
	typeString("wrong-pass")
	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if !m.vaultLocked || m.vaultErr == "" {
		t.Fatalf("expected vault to remain locked with error, got locked=%v err=%q", m.vaultLocked, m.vaultErr)
	}

	// Correct password unlocks vault and enters main view.
	typeString(masterPW)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if m.vaultLocked {
		t.Fatalf("expected vault to unlock, err=%q", m.vaultErr)
	}
	if !s.VaultStatus().Unlocked {
		t.Fatal("expected store vault to be unlocked")
	}

	// Exporting backup requires verifying master password and supports export encryption password.
	exportPath := filepath.Join(dir, "tui-export.json")
	m.startPrompt(promptBackupExportPath, "", "Export Backup To Path", exportPath)
	m.commitPrompt()
	if m.prompt != promptBackupExportMasterPass {
		t.Fatalf("expected promptBackupExportMasterPass, got %v", m.prompt)
	}
	// Wrong master password aborts export.
	typeString("wrong-master")
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if !strings.Contains(m.statusMsg, "Export failed:") {
		t.Fatalf("expected export failure on wrong master password, got %q", m.statusMsg)
	}

	// Retry export with correct master password + export encryption password.
	m.startPrompt(promptBackupExportPath, "", "Export Backup To Path", exportPath)
	m.commitPrompt()
	typeString(masterPW)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if m.prompt != promptBackupExportEncryptPass {
		t.Fatalf("expected promptBackupExportEncryptPass, got %v", m.prompt)
	}
	typeString("export-pw-123")
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if m.prompt != promptBackupExportEncryptConfirm {
		t.Fatalf("expected promptBackupExportEncryptConfirm, got %v", m.prompt)
	}
	typeString("export-pw-123")
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if !strings.HasPrefix(m.statusMsg, "Exported encrypted backup to ") {
		t.Fatalf("expected encrypted export to succeed, got statusMsg=%q", m.statusMsg)
	}
	exportedRaw, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("read exported file: %v", err)
	}
	if strings.Contains(string(exportedRaw), "sk-secret-tui-9999") {
		t.Fatal("encrypted export file must not contain plaintext secret")
	}

	// Settings: change master password (index 15).
	const newMasterPW = "tui-new-master-pass"
	m.tab = tabSettings
	m.cursor = 15
	m = m.handleSettingsKey("enter")
	if m.prompt != promptVaultChangeCurPass {
		t.Fatalf("expected promptVaultChangeCurPass, got %v", m.prompt)
	}
	typeString(masterPW)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if m.prompt != promptVaultChangeNewPass {
		t.Fatalf("expected promptVaultChangeNewPass, got %v", m.prompt)
	}
	typeString(newMasterPW)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if m.prompt != promptVaultChangeConfirm {
		t.Fatalf("expected promptVaultChangeConfirm, got %v", m.prompt)
	}
	typeString(newMasterPW)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if !strings.Contains(m.statusMsg, "Master password updated") {
		t.Fatalf("expected password updated message, got %q", m.statusMsg)
	}

	// Settings: switch KDF from Argon2id -> PBKDF2-SHA256 (index 16) using newMasterPW.
	m.cursor = 16
	m = m.handleSettingsKey("enter")
	if m.prompt != promptVaultKDFPass {
		t.Fatalf("expected promptVaultKDFPass, got %v", m.prompt)
	}
	typeString(newMasterPW)
	nm, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if s.VaultStatus().KDF != store.VaultKDFPBKDF2 {
		t.Fatalf("expected KDF to switch to pbkdf2-sha256, got %+v (statusMsg=%q)", s.VaultStatus(), m.statusMsg)
	}

	// Settings: lock vault returns immediately to unlock gate (index 14).
	m.cursor = 14
	m = m.handleSettingsKey("enter")
	if !m.vaultLocked || s.VaultStatus().Unlocked {
		t.Fatal("expected vault to lock and return to unlock gate")
	}
}


