package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/agent-0key/agent-0key/internal/agents"
	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/apply"
	"github.com/agent-0key/agent-0key/internal/autostart"
	"github.com/agent-0key/agent-0key/internal/backup"
	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/doctor"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/nativehost"
	"github.com/agent-0key/agent-0key/internal/provider"
	"github.com/agent-0key/agent-0key/internal/store"
)

func shortenHome(path string) string {
	home, _ := os.UserHomeDir()
	return agents.ShortenHome(path, home)
}

type tabKind int

const (
	tabAgents tabKind = iota
	tabProviders
	tabActivity
	tabGateway
	tabBackup
	tabSettings
	tabAbout
)

type viewMode int

const (
	modeList viewMode = iota
	modeAgentDetail
	modeAgentHistory
	modeAgentAddType
	modeAgentAddName
	modeProviderKeys
	modeKeyModels
)

type promptKind int

const (
	promptNone promptKind = iota
	promptAgentName
	promptAgentConfigPath
	promptProviderName
	promptProviderImport
	promptKeyName
	promptKeyGroup
	promptGatewayPort
	promptLiteModeMins
	promptProxyURL
	promptProxyUser
	promptProxyPass
	promptAppBackupRetain
	promptAgentBackupRetain
	promptBackupExportPath
	promptBackupExportMasterPass
	promptBackupExportEncryptPass
	promptBackupExportEncryptConfirm
	promptBackupImportPath
	promptBackupImportPass
	promptExtPairID
	promptVaultSetupPass
	promptVaultSetupConfirm
	promptVaultChangeCurPass
	promptVaultChangeNewPass
	promptVaultChangeConfirm
	promptVaultKDFPass
)

type modelTestResult struct {
	OK        bool
	LatencyMs int64
	Status    int
	Err       string
}

type testOneMsg struct {
	KeyID   string
	ModelID string
	Result  modelTestResult
}

type testAllMsg struct {
	KeyID   string
	Results map[string]modelTestResult
}

type Model struct {
	store  *store.Store
	data   *store.Data
	width  int
	height int

	tab        tabKind
	mode       viewMode
	prevMode   viewMode
	cursor     int
	showHidden bool
	errorsOnly bool
	statusMsg  string
	lastBakID  string

	// Gateway health snapshot
	gwOnline bool
	gwHealth *gateway.HealthInfo

	// Drill-down selections
	selAgentID    string
	selProviderID string
	selKeyID      string

	// Per-model test results keyed by "keyID/modelID"
	testResults map[string]modelTestResult
	testing     bool

	// Fuzzy search input
	searching bool
	searchBuf string

	// Inline edit prompt (rename / config path / key group)
	prompt         promptKind
	promptTargetID string
	promptLabel    string
	promptBuf      string

	// Add-agent wizard
	addTypeIdx int
	addNameBuf string

	// Master password unlock gate (active when vault is initialized & locked)
	vaultLocked bool
	vaultPwBuf  string
	vaultErr    string

	// Temp buffers for multi-step vault / export / import prompts
	vaultSetupFirst  string
	vaultChangeCur   string
	vaultChangeNew   string
	exportPathBuf    string
	exportEncryptBuf string
	importPathBuf    string
}

// Run launches the interactive TUI.
func Run(s *store.Store) error {
	m, err := New(s)
	if err != nil {
		return err
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err = p.Run()
	return err
}

// New constructs a TUI Model backed by s.
func New(s *store.Store) (Model, error) {
	d, err := s.Load()
	if err != nil {
		return Model{}, err
	}
	backup.EnableSaveHook()
	m := Model{
		store:       s,
		data:        d,
		width:       96,
		height:      28,
		tab:         tabAgents,
		mode:        modeList,
		testResults: map[string]modelTestResult{},
	}
	vs := s.VaultStatus()
	if vs.Initialized && !vs.Unlocked {
		m.vaultLocked = true
	}
	m.refreshHealth()
	return m, nil
}

func (m *Model) reload() {
	if d, err := m.store.Load(); err == nil {
		m.data = d
	}
	m.refreshHealth()
}

func (m *Model) refreshHealth() {
	port := m.data.GatewayPort
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	if pid, err := gateway.ReadPID(m.store); err == nil && pid.Port > 0 {
		port = pid.Port
	}
	h, err := gateway.CheckHealth(port)
	m.gwOnline = err == nil
	m.gwHealth = h
}

func (m Model) visibleTabs() []tabKind {
	tabs := []tabKind{tabAgents, tabProviders, tabActivity}
	if m.data.ShowGatewayPage {
		tabs = append(tabs, tabGateway)
	}
	tabs = append(tabs, tabBackup, tabSettings, tabAbout)
	return tabs
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case testOneMsg:
		m.testing = false
		if m.testResults == nil {
			m.testResults = map[string]modelTestResult{}
		}
		m.testResults[msg.KeyID+"/"+msg.ModelID] = msg.Result
		if msg.Result.OK {
			m.statusMsg = fmt.Sprintf("%s: available (%dms)", msg.ModelID, msg.Result.LatencyMs)
		} else {
			errTxt := msg.Result.Err
			if errTxt == "" {
				errTxt = fmt.Sprintf("HTTP %d", msg.Result.Status)
			}
			m.statusMsg = fmt.Sprintf("%s: failed (%s)", msg.ModelID, errTxt)
		}
		return m, nil
	case testAllMsg:
		m.testing = false
		if m.testResults == nil {
			m.testResults = map[string]modelTestResult{}
		}
		okCount, failCount := 0, 0
		for mid, r := range msg.Results {
			m.testResults[msg.KeyID+"/"+mid] = r
			if r.OK {
				okCount++
			} else {
				failCount++
			}
		}
		if failCount > 0 {
			m.statusMsg = fmt.Sprintf("Tested %d models: %d available, %d unavailable (press f to disable unavailable)", okCount+failCount, okCount, failCount)
		} else {
			m.statusMsg = fmt.Sprintf("Tested %d models: all available", okCount)
		}
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	if k == "ctrl+c" {
		return m, tea.Quit
	}

	// Master password unlock gate when vault is initialized & locked.
	if m.vaultLocked {
		switch k {
		case "esc":
			return m, tea.Quit
		case "ctrl+u":
			m.vaultPwBuf = ""
			m.vaultErr = ""
		case "backspace":
			r := []rune(m.vaultPwBuf)
			if len(r) > 0 {
				m.vaultPwBuf = string(r[:len(r)-1])
			}
		case "enter":
			pw := m.vaultPwBuf
			m.vaultPwBuf = ""
			if pw == "" {
				m.vaultErr = "Master password is required"
				return m, nil
			}
			if err := m.store.UnlockVault(pw); err != nil {
				m.vaultErr = err.Error()
				return m, nil
			}
			m.vaultLocked = false
			m.vaultErr = ""
			m.reload()
			m.statusMsg = "Vault unlocked"
		default:
			if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
				m.vaultPwBuf += string(msg.Runes)
				m.vaultErr = ""
			} else if k == " " {
				m.vaultPwBuf += " "
				m.vaultErr = ""
			}
		}
		return m, nil
	}

	// Inline edit prompt mode (rename, config path, key group).
	if m.prompt != promptNone {
		switch k {
		case "esc":
			m.prompt = promptNone
			m.promptBuf = ""
		case "ctrl+u":
			m.promptBuf = ""
		case "backspace":
			r := []rune(m.promptBuf)
			if len(r) > 0 {
				m.promptBuf = string(r[:len(r)-1])
			}
		case "enter":
			m.commitPrompt()
		default:
			if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
				m.promptBuf += string(msg.Runes)
			} else if k == " " {
				m.promptBuf += " "
			}
		}
		return m, nil
	}

	// Text input modes (search or add-agent name).
	if m.searching {
		switch k {
		case "esc", "enter":
			m.searching = false
		case "backspace":
			if len(m.searchBuf) > 0 {
				m.searchBuf = m.searchBuf[:len(m.searchBuf)-1]
				m.cursor = 0
			}
		default:
			if len(k) == 1 && k[0] >= 32 && k[0] <= 126 {
				m.searchBuf += k
				m.cursor = 0
			}
		}
		return m, nil
	}

	if m.mode == modeAgentAddName {
		switch k {
		case "esc":
			m.mode = modeList
			m.addNameBuf = ""
		case "enter":
			name := strings.TrimSpace(m.addNameBuf)
			if name != "" {
				at := store.KnownAgentTypes[m.addTypeIdx]
				agt, err := m.data.AddAgent(name, at, "", "", store.AgentSourceManual)
				if err != nil {
					m.statusMsg = "Error: " + err.Error()
				} else {
					_, _ = m.store.EnsureGatewayKey(agt.GatewayKeyRef)
					_ = m.store.Save(m.data)
					m.statusMsg = fmt.Sprintf("Added %s (%s)", agt.Ref(), agt.Type)
				}
			}
			m.mode = modeList
			m.addNameBuf = ""
		case "backspace":
			if len(m.addNameBuf) > 0 {
				m.addNameBuf = m.addNameBuf[:len(m.addNameBuf)-1]
			}
		default:
			if len(k) == 1 && k[0] >= 32 && k[0] <= 126 {
				m.addNameBuf += k
			}
		}
		return m, nil
	}

	// Global navigation in top-level list mode.
	if m.mode == modeList {
		switch k {
		case "q":
			return m, tea.Quit
		case "tab":
			tabs := m.visibleTabs()
			for i, t := range tabs {
				if t == m.tab {
					m.tab = tabs[(i+1)%len(tabs)]
					m.cursor = 0
					m.searchBuf = ""
					break
				}
			}
			return m, nil
		case "1", "2", "3", "4", "5", "6", "7":
			idx := int(k[0] - '1')
			tabs := m.visibleTabs()
			if idx < len(tabs) {
				m.tab = tabs[idx]
				m.cursor = 0
				m.searchBuf = ""
			}
			return m, nil
		case "u":
			m.undoLast()
			return m, nil
		}
	}

	switch m.mode {
	case modeList:
		switch m.tab {
		case tabAgents:
			return m.handleAgentsListKey(k), nil
		case tabProviders:
			return m.handleProvidersListKey(k), nil
		case tabActivity:
			return m.handleActivityKey(k), nil
		case tabGateway:
			if k == "r" {
				m.refreshHealth()
				m.statusMsg = "Refreshed gateway status"
			}
			return m, nil
		case tabBackup:
			return m.handleBackupKey(k), nil
		case tabSettings:
			return m.handleSettingsKey(k), nil
		case tabAbout:
			return m, nil
		}
	case modeAgentDetail:
		return m.handleAgentDetailKey(k)
	case modeAgentHistory:
		return m.handleAgentHistoryKey(k), nil
	case modeAgentAddType:
		return m.handleAgentAddTypeKey(k), nil
	case modeProviderKeys:
		return m.handleProviderKeysKey(k), nil
	case modeKeyModels:
		return m.handleKeyModelsKey(k)
	}
	return m, nil
}

func (m *Model) undoLast() {
	mgr := backup.NewManager(m.store.BackupBaseDir())
	id := m.lastBakID
	if id == "" {
		entries, err := mgr.List("")
		if err != nil || len(entries) == 0 {
			m.statusMsg = "Nothing to undo"
			return
		}
		id = entries[0].ID
	}
	entry, err := mgr.Restore(id)
	if err != nil {
		m.statusMsg = "Undo failed: " + err.Error()
		return
	}
	m.lastBakID = ""
	m.statusMsg = fmt.Sprintf("Undid change (restored %s)", entry.ID)
}

func (m *Model) startPrompt(kind promptKind, targetID, label, initial string) {
	m.prompt = kind
	m.promptTargetID = targetID
	m.promptLabel = label
	m.promptBuf = initial
}

func (m *Model) commitPrompt() {
	kind := m.prompt
	targetID := m.promptTargetID
	rawVal := m.promptBuf
	val := strings.TrimSpace(m.promptBuf)
	m.prompt = promptNone
	m.promptTargetID = ""
	m.promptLabel = ""
	m.promptBuf = ""

	switch kind {
	case promptAgentName:
		if val == "" {
			return
		}
		if err := m.data.RenameAgent(targetID, val); err != nil {
			m.statusMsg = "Rename failed: " + err.Error()
			return
		}
		_ = m.store.Save(m.data)
		m.statusMsg = ""
	case promptAgentConfigPath:
		a := m.data.FindAgentByID(targetID)
		var at store.AgentType
		if a != nil {
			at = a.Type
		}
		validated, err := agents.ValidateConfigPathForAgent(at, val)
		if err != nil {
			m.statusMsg = "Invalid config path: " + err.Error()
			return
		}
		if err := m.data.SetAgentConfigPath(targetID, validated); err != nil {
			m.statusMsg = "Update failed: " + err.Error()
			return
		}
		_ = m.store.Save(m.data)
		if a := m.data.FindAgentByID(targetID); a != nil {
			m.applyIfManaged(a, "Updated config path")
		}
	case promptProviderName:
		if val == "" {
			return
		}
		if err := m.data.RenameProvider(targetID, val); err != nil {
			m.statusMsg = "Rename failed: " + err.Error()
			return
		}
		_ = m.store.Save(m.data)
		m.statusMsg = ""
	case promptProviderImport:
		if val == "" {
			return
		}
		payload, err := api.ParseImportText(val)
		if err != nil {
			m.statusMsg = "Import failed: " + err.Error()
			return
		}
		res, err := api.ImportKeyWithResult(context.Background(), m.store, payload)
		if err != nil {
			m.statusMsg = "Import failed: " + err.Error()
			return
		}
		if loaded, err := m.store.Load(); err == nil {
			m.data = loaded
		}
		m.selProviderID = res.Provider.ID
		m.selKeyID = res.Key.ID
		m.mode = modeKeyModels
		m.cursor = 0
		action := "Imported"
		if res.KeyMerged {
			action = "Merged"
		}
		m.statusMsg = fmt.Sprintf("%s %s/%s (%d models, %d new) — press T to test all models", action, res.Provider.Name, res.Key.Name, res.ModelsTotal, res.ModelsAdded)
	case promptKeyName:
		if val == "" {
			return
		}
		if _, err := m.data.UpdateKey(targetID, &val, nil); err != nil {
			m.statusMsg = "Rename failed: " + err.Error()
			return
		}
		_ = m.store.Save(m.data)
		m.statusMsg = ""
	case promptKeyGroup:
		if _, err := m.data.UpdateKey(targetID, nil, &val); err != nil {
			m.statusMsg = "Update group failed: " + err.Error()
			return
		}
		_ = m.store.Save(m.data)
		m.statusMsg = ""
	case promptGatewayPort:
		port, err := strconv.Atoi(val)
		if err != nil || port < 1024 || port > 65535 {
			m.statusMsg = "Invalid port (expected 1024-65535)"
			return
		}
		m.data.GatewayPort = port
		_ = m.store.Save(m.data)
		m.refreshHealth()
		m.statusMsg = fmt.Sprintf("Gateway port set to %d", port)
	case promptLiteModeMins:
		mins, err := strconv.Atoi(val)
		if err != nil || mins < 0 || mins > 1440 {
			m.statusMsg = "Invalid minutes (expected 0-1440; 0 disables auto Lite Mode)"
			return
		}
		m.data.LiteModeIdleMins = mins
		_ = m.store.Save(m.data)
		m.statusMsg = fmt.Sprintf("Lite Mode idle timeout set to %d min", mins)
	case promptProxyURL:
		m.data.ProxyURL = val
		_ = m.store.Save(m.data)
		m.statusMsg = "Updated proxy URL"
	case promptProxyUser:
		m.data.ProxyUsername = val
		_ = m.store.Save(m.data)
		m.statusMsg = "Updated proxy username"
	case promptProxyPass:
		if val == "" {
			if m.data.ProxyPasswordRef != "" {
				_ = m.store.DeleteSecret(m.data.ProxyPasswordRef)
				m.data.ProxyPasswordRef = ""
			}
			_ = m.store.Save(m.data)
			m.statusMsg = "Cleared proxy password"
			return
		}
		if m.data.ProxyPasswordRef == "" {
			m.data.ProxyPasswordRef = "proxy:password"
		}
		if err := m.store.SetSecret(m.data.ProxyPasswordRef, val); err != nil {
			m.statusMsg = "Save proxy password failed: " + err.Error()
			return
		}
		_ = m.store.Save(m.data)
		m.statusMsg = "Updated proxy password"
	case promptAppBackupRetain:
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > 500 {
			m.statusMsg = "Invalid retain count (expected 1-500)"
			return
		}
		cfg := m.data.EffectiveBackupSettings()
		cfg.AppBackupRetainCount = n
		m.data.Backup = &cfg
		_ = m.store.Save(m.data)
		m.statusMsg = fmt.Sprintf("App backup retain count set to %d", n)
	case promptAgentBackupRetain:
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > 500 {
			m.statusMsg = "Invalid retain count (expected 1-500)"
			return
		}
		cfg := m.data.EffectiveBackupSettings()
		cfg.AgentBackupRetainCount = n
		m.data.Backup = &cfg
		_ = m.store.Save(m.data)
		m.statusMsg = fmt.Sprintf("Agent backup retain count set to %d", n)
	case promptBackupExportPath:
		if val == "" {
			return
		}
		home, _ := os.UserHomeDir()
		outPath, err := agents.ExpandPath(val, home)
		if err != nil {
			m.statusMsg = "Invalid export path: " + err.Error()
			return
		}
		m.exportPathBuf = outPath
		m.exportEncryptBuf = ""
		if m.store.VaultStatus().Initialized {
			m.startPrompt(promptBackupExportMasterPass, "", "Verify Current Master Password", "")
			return
		}
		m.startPrompt(promptBackupExportEncryptPass, "", "Export Password (recommended, min 6 chars; Enter to skip)", "")
	case promptBackupExportMasterPass:
		if rawVal == "" {
			m.statusMsg = "Export cancelled: master password is required"
			return
		}
		if err := m.store.VerifyMasterPassword(rawVal); err != nil {
			m.statusMsg = "Export failed: " + err.Error()
			return
		}
		m.startPrompt(promptBackupExportEncryptPass, "", "Export Password (recommended, min 6 chars; Enter to skip)", "")
	case promptBackupExportEncryptPass:
		if rawVal == "" {
			m.writeExportFile(m.exportPathBuf, "")
			return
		}
		if len(rawVal) < 6 {
			m.statusMsg = "Export failed: export password must be at least 6 characters"
			return
		}
		m.exportEncryptBuf = rawVal
		m.startPrompt(promptBackupExportEncryptConfirm, "", "Confirm Export Password", "")
	case promptBackupExportEncryptConfirm:
		pw := m.exportEncryptBuf
		m.exportEncryptBuf = ""
		if rawVal != pw {
			m.statusMsg = "Export failed: export passwords do not match"
			return
		}
		m.writeExportFile(m.exportPathBuf, pw)
	case promptBackupImportPath:
		if val == "" {
			return
		}
		home, _ := os.UserHomeDir()
		inPath, err := agents.ExpandPath(val, home)
		if err != nil {
			m.statusMsg = "Invalid import path: " + err.Error()
			return
		}
		raw, err := os.ReadFile(inPath)
		if err != nil {
			m.statusMsg = "Read failed: " + err.Error()
			return
		}
		appMgr := backup.NewAppManager(m.store.BackupBaseDir())
		if _, err := appMgr.ImportWithOptions(m.store, raw, backup.RestoreOptions{
			Scope:      backup.RestoreScopeAll,
			MapHomeDir: true,
		}); err != nil {
			if errors.Is(err, backup.ErrBackupPasswordRequired) {
				m.importPathBuf = inPath
				m.startPrompt(promptBackupImportPass, "", "Backup File Password", "")
				return
			}
			m.statusMsg = "Import failed: " + err.Error()
			return
		}
		m.reload()
		m.statusMsg = "Imported backup from " + shortenHome(inPath)
	case promptBackupImportPass:
		inPath := m.importPathBuf
		m.importPathBuf = ""
		if rawVal == "" || inPath == "" {
			return
		}
		raw, err := os.ReadFile(inPath)
		if err != nil {
			m.statusMsg = "Read failed: " + err.Error()
			return
		}
		appMgr := backup.NewAppManager(m.store.BackupBaseDir())
		if _, err := appMgr.ImportWithOptions(m.store, raw, backup.RestoreOptions{
			Scope:           backup.RestoreScopeAll,
			MapHomeDir:      true,
			DecryptPassword: rawVal,
		}); err != nil {
			m.statusMsg = "Import failed: " + err.Error()
			return
		}
		m.reload()
		m.statusMsg = "Imported encrypted backup from " + shortenHome(inPath)
	case promptExtPairID:
		if val == "" {
			return
		}
		res, err := nativehost.Install([]string{"all"}, []string{val}, "", false)
		if err != nil {
			m.statusMsg = "Pairing failed: " + err.Error()
			return
		}
		m.statusMsg = fmt.Sprintf("Paired browser extension for %d browser(s)", len(res))
	case promptVaultSetupPass:
		if len(rawVal) < 6 {
			m.statusMsg = "Master password must be at least 6 characters"
			return
		}
		m.vaultSetupFirst = rawVal
		m.startPrompt(promptVaultSetupConfirm, "", "Confirm Master Password", "")
	case promptVaultSetupConfirm:
		first := m.vaultSetupFirst
		m.vaultSetupFirst = ""
		if rawVal != first {
			m.statusMsg = "Passwords do not match"
			return
		}
		if err := m.store.SetupVault(first); err != nil {
			m.statusMsg = "Vault setup failed: " + err.Error()
			return
		}
		m.statusMsg = "Master password vault enabled (Argon2id)"
	case promptVaultChangeCurPass:
		if rawVal == "" {
			return
		}
		if err := m.store.VerifyMasterPassword(rawVal); err != nil {
			m.statusMsg = "Password verification failed: " + err.Error()
			return
		}
		m.vaultChangeCur = rawVal
		m.vaultChangeNew = ""
		m.startPrompt(promptVaultChangeNewPass, "", "New Master Password (min 6 chars)", "")
	case promptVaultChangeNewPass:
		if len(rawVal) < 6 {
			m.vaultChangeCur = ""
			m.statusMsg = "New master password must be at least 6 characters"
			return
		}
		m.vaultChangeNew = rawVal
		m.startPrompt(promptVaultChangeConfirm, "", "Confirm New Master Password", "")
	case promptVaultChangeConfirm:
		cur := m.vaultChangeCur
		next := m.vaultChangeNew
		m.vaultChangeCur = ""
		m.vaultChangeNew = ""
		if rawVal != next {
			m.statusMsg = "New passwords do not match"
			return
		}
		if err := m.store.ChangeMasterPassword(cur, next); err != nil {
			m.statusMsg = "Change password failed: " + err.Error()
			return
		}
		m.statusMsg = "Master password updated (local backups re-encrypted)"
	case promptVaultKDFPass:
		if rawVal == "" {
			return
		}
		targetKDF := targetID
		if err := m.store.ChangeKDF(rawVal, targetKDF); err != nil {
			m.statusMsg = "KDF switch failed: " + err.Error()
			return
		}
		label := "Argon2id"
		if targetKDF == store.VaultKDFPBKDF2 {
			label = "PBKDF2-SHA256"
		}
		m.statusMsg = "Vault KDF switched to " + label
	}
}

func (m *Model) writeExportFile(outPath, exportPassword string) {
	if outPath == "" {
		return
	}
	appMgr := backup.NewAppManager(m.store.BackupBaseDir())
	var (
		raw []byte
		err error
	)
	if exportPassword != "" {
		raw, err = appMgr.ExportEncrypted(m.store, true, exportPassword)
	} else {
		raw, err = appMgr.Export(m.store, true)
	}
	if err != nil {
		m.statusMsg = "Export failed: " + err.Error()
		return
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		m.statusMsg = "Export failed: " + err.Error()
		return
	}
	if err := os.WriteFile(outPath, raw, 0o600); err != nil {
		m.statusMsg = "Export failed: " + err.Error()
		return
	}
	if exportPassword != "" {
		m.statusMsg = "Exported encrypted backup to " + shortenHome(outPath)
	} else {
		m.statusMsg = "Exported backup (unencrypted) to " + shortenHome(outPath)
	}
}

func (m Model) visibleAgents() []store.AgentConfig {
	var out []store.AgentConfig
	for _, a := range m.data.Agents {
		if a.Hidden && !m.showHidden {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (m Model) handleAgentsListKey(k string) Model {
	list := m.visibleAgents()
	switch k {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(list)-1 {
			m.cursor++
		}
	case "H":
		m.showHidden = !m.showHidden
		m.cursor = 0
	case "s":
		found := agents.Scan(agents.DefaultScanEnv())
		rep, err := agents.MergeScanned(m.data, found, m.store.GetSecret)
		if err != nil {
			m.statusMsg = "Scan error: " + err.Error()
		} else {
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("Scan: %d added, %d moved, %d existing", len(rep.Added), len(rep.Moved), len(rep.Existing))
		}
	case "a":
		m.mode = modeAgentAddType
		m.addTypeIdx = 0
	case " ":
		if m.cursor < len(list) {
			a := m.data.FindAgentByID(list[m.cursor].ID)
			if a != nil {
				newManaged := !a.Managed
				_ = m.data.SetAgentManaged(a.ID, newManaged)
				if newManaged {
					_, _ = m.store.EnsureGatewayKey(a.GatewayKeyRef)
					_ = m.store.Save(m.data)
					if a.ConfigPath != "" {
						if res, err := apply.Apply(m.store, m.data, a, apply.Options{Action: "enable", Summary: "Enabled management"}); err == nil && res != nil {
							m.lastBakID = res.BackupID
						}
					}
					m.statusMsg = fmt.Sprintf("Managed %s · press u to undo", a.Ref())
				} else {
					_ = m.store.Save(m.data)
					if a.ConfigPath != "" {
						_, _ = apply.RestoreOriginal(m.store, a)
					}
					m.statusMsg = fmt.Sprintf("Unmanaged %s", a.Ref())
				}
			}
		}
	case "h":
		if m.cursor < len(list) {
			a := m.data.FindAgentByID(list[m.cursor].ID)
			if a != nil {
				if err := m.data.SetAgentHidden(a.ID, !a.Hidden); err != nil {
					m.statusMsg = err.Error()
				} else {
					_ = m.store.Save(m.data)
					m.statusMsg = fmt.Sprintf("Updated visibility of %s", a.Ref())
				}
			}
		}
	case "b":
		if m.cursor < len(list) {
			m.selAgentID = list[m.cursor].ID
			m.prevMode = modeList
			m.mode = modeAgentHistory
			m.cursor = 0
		}
	case "r":
		if m.cursor < len(list) {
			a := list[m.cursor]
			m.startPrompt(promptAgentName, a.ID, "Agent Name", a.Name)
		}
	case "p":
		if m.cursor < len(list) {
			a := list[m.cursor]
			m.startPrompt(promptAgentConfigPath, a.ID, "Config Path (empty for manual)", shortenHome(a.ConfigPath))
		}
	case "x":
		if m.cursor < len(list) {
			a := list[m.cursor]
			if !a.CanDelete() {
				m.statusMsg = "Auto-scanned agent with existing config cannot be deleted (press h to hide)"
				return m
			}
			if secRef, err := m.data.RemoveAgent(a.ID); err != nil {
				m.statusMsg = err.Error()
			} else {
				if secRef != "" {
					_ = m.store.DeleteSecret(secRef)
				}
				_ = m.store.Save(m.data)
				if m.cursor > 0 && m.cursor >= len(m.visibleAgents()) {
					m.cursor--
				}
				m.statusMsg = fmt.Sprintf("Deleted %s", a.Ref())
			}
		}
	case "enter":
		if m.cursor < len(list) {
			m.selAgentID = list[m.cursor].ID
			m.mode = modeAgentDetail
			m.cursor = 0
			m.searchBuf = ""
		}
	}
	return m
}

func (m Model) handleAgentAddTypeKey(k string) Model {
	switch k {
	case "esc":
		m.mode = modeList
	case "up", "k":
		if m.addTypeIdx > 0 {
			m.addTypeIdx--
		}
	case "down", "j":
		if m.addTypeIdx < len(store.KnownAgentTypes)-1 {
			m.addTypeIdx++
		}
	case "enter":
		m.addNameBuf = string(store.KnownAgentTypes[m.addTypeIdx])
		m.mode = modeAgentAddName
	}
	return m
}

type agentModelChoice struct {
	Ref       store.ModelRef
	Label     string
	KeyName   string
	Context   int
	Protocols []store.Protocol
	Selected  bool
	Hidden    bool
	IsDefault bool
}

func (m Model) agentModelChoices(a *store.AgentConfig) []agentModelChoice {
	if a == nil {
		return nil
	}
	selSet := map[store.ModelRef]bool{}
	for _, r := range a.Models {
		selSet[r] = true
	}
	hidSet := map[store.ModelRef]bool{}
	for _, r := range a.HiddenModels {
		hidSet[r] = true
	}
	q := strings.ToLower(strings.TrimSpace(m.searchBuf))
	var out []agentModelChoice
	for _, p := range m.data.Providers {
		if p.Disabled {
			continue
		}
		for _, k := range p.Keys {
			if k.Disabled {
				continue
			}
			for _, mod := range k.Models {
				if !mod.Enabled || !a.Type.SupportsModel(mod) {
					continue
				}
				ref := store.ModelRef{KeyID: k.ID, ModelID: mod.ID}
				isHidden := hidSet[ref]
				if isHidden && !m.showHidden && a.Type != store.AgentOther {
					continue
				}
				label := p.Name + "/" + mod.ID
				if q != "" && !fuzzyMatch(strings.ToLower(label+"/"+k.Name), q) {
					continue
				}
				isDef := a.DefaultModel != nil && *a.DefaultModel == ref
				selected := selSet[ref] || a.Type.IsMultiModelAgent()
				if a.Type == store.AgentOther {
					selected = !isHidden
				}
				out = append(out, agentModelChoice{
					Ref:       ref,
					Label:     label,
					KeyName:   k.Name,
					Context:   mod.ContextWindow,
					Protocols: mod.Protocols,
					Selected:  selected,
					Hidden:    isHidden,
					IsDefault: isDef,
				})
			}
		}
	}
	return out
}

func (m Model) handleAgentDetailKey(k string) (tea.Model, tea.Cmd) {
	a := m.data.FindAgentByID(m.selAgentID)
	choices := m.agentModelChoices(a)
	switch k {
	case "esc":
		m.mode = modeList
		m.cursor = 0
		m.searchBuf = ""
	case "/":
		m.searching = true
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(choices)-1 {
			m.cursor++
		}
	case "H":
		m.showHidden = !m.showHidden
		m.cursor = 0
	case "h":
		if a != nil && m.cursor < len(choices) {
			ch := choices[m.cursor]
			if !ch.Hidden && ch.IsDefault {
				m.statusMsg = fmt.Sprintf("Cannot hide %s while it is the default model", ch.Label)
				return m, nil
			}
			if ch.Hidden {
				a.HiddenModels = slices.DeleteFunc(a.HiddenModels, func(r store.ModelRef) bool { return r == ch.Ref })
				_ = m.store.Save(m.data)
				m.applyIfManaged(a, "Restored 1 hidden model")
			} else {
				a.HiddenModels = append(a.HiddenModels, ch.Ref)
				_ = m.store.Save(m.data)
				m.applyIfManaged(a, "Hid 1 model")
			}
			if m.cursor > 0 && m.cursor >= len(m.agentModelChoices(a)) {
				m.cursor--
			}
		}
	case " ":
		if a != nil && m.cursor < len(choices) && !a.Type.IsMultiModelAgent() {
			ch := choices[m.cursor]
			if a.Type == store.AgentOther {
				if ch.Hidden {
					a.HiddenModels = slices.DeleteFunc(a.HiddenModels, func(r store.ModelRef) bool { return r == ch.Ref })
				} else {
					a.HiddenModels = append(a.HiddenModels, ch.Ref)
				}
				_ = m.store.Save(m.data)
				return m, nil
			}
			if ch.Selected {
				_ = m.data.RemoveAgentModel(a.ID, ch.Ref)
			} else {
				_ = m.data.AddAgentModel(a.ID, ch.Ref)
			}
			_ = m.store.Save(m.data)
			m.applyIfManaged(a, "Updated models")
		}
	case "enter", "d":
		if a != nil && m.cursor < len(choices) {
			if a.Type == store.AgentOther {
				m.statusMsg = "Other agents do not support a default model (use Space to allow/disallow models)"
				return m, nil
			}
			ch := choices[m.cursor]
			if ch.Hidden {
				m.statusMsg = "Restore this hidden model first (press h)"
				return m, nil
			}
			_ = m.data.SetAgentDefaultModel(a.ID, ch.Ref)
			_ = m.store.Save(m.data)
			m.applyIfManaged(a, fmt.Sprintf("Switched default model to %s", ch.Ref.ModelID))
		}
	case "t":
		if a != nil && m.cursor < len(choices) && !m.testing {
			ch := choices[m.cursor]
			m.testing = true
			m.statusMsg = fmt.Sprintf("Testing %s...", ch.Label)
			return m, m.testSingleModelCmd(ch.Ref.KeyID, ch.Ref.ModelID)
		}
	case "b":
		if a != nil {
			m.prevMode = modeAgentDetail
			m.mode = modeAgentHistory
			m.cursor = 0
		}
	case "r":
		if a != nil {
			m.startPrompt(promptAgentName, a.ID, "Agent Name", a.Name)
		}
	case "p":
		if a != nil {
			m.startPrompt(promptAgentConfigPath, a.ID, "Config Path (empty for manual)", shortenHome(a.ConfigPath))
		}
	case "R":
		if a != nil {
			if newKey, err := m.store.RotateGatewayKey(a.GatewayKeyRef); err == nil {
				m.applyIfManaged(a, "Rotated gateway key: "+store.Mask(newKey))
			}
		}
	case "u":
		m.undoLast()
	}
	return m, nil
}

func (m Model) handleAgentHistoryKey(k string) Model {
	a := m.data.FindAgentByID(m.selAgentID)
	mgr := backup.NewManager(m.store.BackupBaseDir())
	entries, _ := mgr.List(m.selAgentID)
	switch k {
	case "esc":
		m.mode = m.prevMode
		m.cursor = 0
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(entries)-1 {
			m.cursor++
		}
	case "n":
		if a != nil && a.ConfigPath != "" {
			if _, err := apply.SnapshotAgent(m.store, a, "Manual backup"); err != nil {
				m.statusMsg = "Backup failed: " + err.Error()
			} else {
				m.statusMsg = fmt.Sprintf("Backed up %s config", a.Ref())
			}
		}
	case "enter":
		if m.cursor < len(entries) {
			if entry, err := mgr.Restore(entries[m.cursor].ID); err != nil {
				m.statusMsg = "Restore failed: " + err.Error()
			} else {
				m.statusMsg = "Restored snapshot " + entry.ID
			}
		}
	case "d":
		if m.cursor < len(entries) {
			if err := mgr.Delete(entries[m.cursor].ID); err != nil {
				m.statusMsg = "Delete failed: " + err.Error()
			} else {
				if m.cursor > 0 && m.cursor >= len(entries)-1 {
					m.cursor--
				}
				m.statusMsg = ""
			}
		}
	case "D":
		if len(entries) > 0 {
			if _, err := mgr.DeleteAll(m.selAgentID); err != nil {
				m.statusMsg = "Delete all failed: " + err.Error()
			} else {
				m.cursor = 0
				m.statusMsg = ""
			}
		}
	}
	return m
}

func (m *Model) applyIfManaged(a *store.AgentConfig, okMsg string) {
	if a.Managed && a.ConfigPath != "" {
		if res, err := apply.Apply(m.store, m.data, a, apply.Options{Summary: okMsg}); err != nil {
			m.statusMsg = "Apply error: " + err.Error()
			return
		} else if res != nil && res.BackupID != "" {
			m.lastBakID = res.BackupID
			m.statusMsg = okMsg + " · press u to undo"
			return
		}
	}
	m.statusMsg = okMsg
}

func (m Model) findDefaultConflict(check func(ref store.ModelRef) bool) string {
	for _, a := range m.data.Agents {
		if a.DefaultModel != nil && check(*a.DefaultModel) {
			return fmt.Sprintf("Cannot disable: %s is the default model for %s", a.DefaultModel.ModelID, a.Ref())
		}
	}
	return ""
}

func (m Model) handleProvidersListKey(k string) Model {
	switch k {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.data.Providers)-1 {
			m.cursor++
		}
	case "enter":
		if m.cursor < len(m.data.Providers) {
			m.selProviderID = m.data.Providers[m.cursor].ID
			m.mode = modeProviderKeys
			m.cursor = 0
		}
	case "i":
		m.startPrompt(promptProviderImport, "", "Import JSON text", "")
	case "r":
		if m.cursor < len(m.data.Providers) {
			p := m.data.Providers[m.cursor]
			m.startPrompt(promptProviderName, p.ID, "Provider Name", p.Name)
		}
	case "d":
		if m.cursor < len(m.data.Providers) {
			p := &m.data.Providers[m.cursor]
			if !p.Disabled {
				keyIDs := map[string]bool{}
				for _, key := range p.Keys {
					keyIDs[key.ID] = true
				}
				if msg := m.findDefaultConflict(func(r store.ModelRef) bool { return keyIDs[r.KeyID] }); msg != "" {
					m.statusMsg = msg
					return m
				}
			}
			p.Disabled = !p.Disabled
			_ = m.store.Save(m.data)
			m.statusMsg = ""
		}
	case "x":
		if m.cursor < len(m.data.Providers) {
			p := m.data.Providers[m.cursor]
			if secRefs, err := m.data.RemoveProvider(p.Name); err != nil {
				m.statusMsg = err.Error()
			} else {
				for _, ref := range secRefs {
					_ = m.store.DeleteSecret(ref)
				}
				_ = m.store.Save(m.data)
				if m.cursor > 0 && m.cursor >= len(m.data.Providers) {
					m.cursor--
				}
				m.statusMsg = ""
			}
		}
	case "s":
		if m.cursor < len(m.data.Providers) {
			p := &m.data.Providers[m.cursor]
			cat, _ := catalog.EnsureFresh(context.Background(), m.store.CatalogPath(), catalog.Options{})
			client := provider.NewClient()
			synced := 0
			for i := range p.Keys {
				sec, err := m.store.GetSecret(p.Keys[i].SecretRef)
				if err != nil {
					continue
				}
				if res, err := client.FetchModels(context.Background(), p.URL, sec); err == nil {
					p.Keys[i].Models = provider.MergeModels(p.Keys[i].Models, res.Models, cat)
					synced++
				}
			}
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("Synced %s (%d key(s))", p.Name, synced)
		}
	}
	return m
}

func (m Model) handleProviderKeysKey(k string) Model {
	p := m.data.FindProviderByID(m.selProviderID)
	if p == nil {
		m.mode = modeList
		return m
	}
	switch k {
	case "esc":
		m.mode = modeList
		m.cursor = 0
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(p.Keys)-1 {
			m.cursor++
		}
	case "d":
		if m.cursor < len(p.Keys) {
			key := &p.Keys[m.cursor]
			if !key.Disabled {
				if msg := m.findDefaultConflict(func(r store.ModelRef) bool { return r.KeyID == key.ID }); msg != "" {
					m.statusMsg = msg
					return m
				}
			}
			key.Disabled = !key.Disabled
			_ = m.store.Save(m.data)
			m.statusMsg = ""
		}
	case "r":
		if m.cursor < len(p.Keys) {
			key := p.Keys[m.cursor]
			m.startPrompt(promptKeyName, key.ID, "Key Name", key.Name)
		}
	case "g":
		if m.cursor < len(p.Keys) {
			key := p.Keys[m.cursor]
			m.startPrompt(promptKeyGroup, key.ID, "Key Group (empty to clear)", key.Group)
		}
	case "R":
		m.startPrompt(promptProviderName, p.ID, "Provider Name", p.Name)
	case "s":
		if m.cursor < len(p.Keys) {
			key := &p.Keys[m.cursor]
			sec, err := m.store.GetSecret(key.SecretRef)
			if err != nil {
				m.statusMsg = "Secret missing: " + err.Error()
				return m
			}
			cat, _ := catalog.EnsureFresh(context.Background(), m.store.CatalogPath(), catalog.Options{})
			res, err := provider.NewClient().FetchModels(context.Background(), p.URL, sec)
			if err != nil {
				m.statusMsg = "Sync failed: " + err.Error()
				return m
			}
			key.Models = provider.MergeModels(key.Models, res.Models, cat)
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("Synced %d models for %s", len(key.Models), key.Name)
		}
	case "x":
		if m.cursor < len(p.Keys) {
			key := p.Keys[m.cursor]
			if secRef, err := m.data.RemoveKey(p.Name, key.Name); err != nil {
				m.statusMsg = err.Error()
			} else {
				if secRef != "" {
					_ = m.store.DeleteSecret(secRef)
				}
				_ = m.store.Save(m.data)
				if m.cursor > 0 && m.cursor >= len(p.Keys) {
					m.cursor--
				}
				m.statusMsg = ""
			}
		}
	case "enter":
		if m.cursor < len(p.Keys) {
			m.selKeyID = p.Keys[m.cursor].ID
			m.mode = modeKeyModels
			m.cursor = 0
			m.searchBuf = ""
		}
	}
	return m
}

func (m Model) filteredKeyModels(key *store.Key) []int {
	if key == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(m.searchBuf))
	var idxs []int
	for i, mod := range key.Models {
		if q == "" || fuzzyMatch(strings.ToLower(mod.ID), q) {
			idxs = append(idxs, i)
		}
	}
	return idxs
}

func (m Model) handleKeyModelsKey(k string) (tea.Model, tea.Cmd) {
	_, key := m.data.FindKeyByID(m.selKeyID)
	if key == nil {
		m.mode = modeProviderKeys
		return m, nil
	}
	idxs := m.filteredKeyModels(key)
	switch k {
	case "esc":
		m.mode = modeProviderKeys
		m.cursor = 0
		m.searchBuf = ""
	case "r":
		m.startPrompt(promptKeyName, key.ID, "Key Name", key.Name)
	case "g":
		m.startPrompt(promptKeyGroup, key.ID, "Key Group (empty to clear)", key.Group)
	case "/":
		m.searching = true
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(idxs)-1 {
			m.cursor++
		}
	case " ", "enter":
		if m.cursor < len(idxs) {
			mod := &key.Models[idxs[m.cursor]]
			if mod.Enabled {
				ref := store.ModelRef{KeyID: key.ID, ModelID: mod.ID}
				if msg := m.findDefaultConflict(func(r store.ModelRef) bool { return r == ref }); msg != "" {
					m.statusMsg = msg
					return m, nil
				}
			}
			mod.Enabled = !mod.Enabled
			_ = m.store.Save(m.data)
			m.statusMsg = ""
		}
	case "a":
		for _, idx := range idxs {
			key.Models[idx].Enabled = true
		}
		_ = m.store.Save(m.data)
		m.statusMsg = ""
	case "n":
		skipped := 0
		for _, idx := range idxs {
			ref := store.ModelRef{KeyID: key.ID, ModelID: key.Models[idx].ID}
			if m.findDefaultConflict(func(r store.ModelRef) bool { return r == ref }) != "" {
				skipped++
				continue
			}
			key.Models[idx].Enabled = false
		}
		_ = m.store.Save(m.data)
		if skipped > 0 {
			m.statusMsg = fmt.Sprintf("Kept %d default model(s) enabled", skipped)
		} else {
			m.statusMsg = ""
		}
	case "t":
		if m.cursor < len(idxs) && !m.testing {
			mod := key.Models[idxs[m.cursor]]
			m.testing = true
			m.statusMsg = fmt.Sprintf("Testing %s...", mod.ID)
			return m, m.testSingleModelCmd(key.ID, mod.ID)
		}
	case "T":
		if len(idxs) > 0 && !m.testing {
			m.testing = true
			m.statusMsg = fmt.Sprintf("Testing %d models (uses minimal tokens)...", len(idxs))
			modelIDs := make([]string, 0, len(idxs))
			for _, idx := range idxs {
				modelIDs = append(modelIDs, key.Models[idx].ID)
			}
			return m, m.testAllModelsCmd(key.ID, modelIDs)
		}
	case "f":
		disabled, skipped := 0, 0
		for _, idx := range idxs {
			mod := &key.Models[idx]
			r, ok := m.testResults[key.ID+"/"+mod.ID]
			if !ok || r.OK || !mod.Enabled {
				continue
			}
			ref := store.ModelRef{KeyID: key.ID, ModelID: mod.ID}
			if m.findDefaultConflict(func(x store.ModelRef) bool { return x == ref }) != "" {
				skipped++
				continue
			}
			mod.Enabled = false
			disabled++
		}
		_ = m.store.Save(m.data)
		if disabled == 0 && skipped == 0 {
			m.statusMsg = "No failed enabled models to disable (press T to test all first)"
		} else if skipped > 0 {
			m.statusMsg = fmt.Sprintf("Disabled %d unavailable model(s); kept %d default model(s)", disabled, skipped)
		} else {
			m.statusMsg = fmt.Sprintf("Disabled %d unavailable model(s)", disabled)
		}
	}
	return m, nil
}

func (m Model) testSingleModelCmd(keyID, modelID string) tea.Cmd {
	p, key := m.data.FindKeyByID(keyID)
	if p == nil || key == nil {
		return nil
	}
	var proto store.Protocol
	for _, mod := range key.Models {
		if mod.ID == modelID {
			proto = mod.PrimaryProtocol()
			break
		}
	}
	if proto == "" {
		proto = store.ProtoChat
	}
	baseURL := p.URL
	secRef := key.SecretRef
	st := m.store
	return func() tea.Msg {
		sec, err := st.GetSecret(secRef)
		if err != nil {
			return testOneMsg{KeyID: keyID, ModelID: modelID, Result: modelTestResult{OK: false, Err: err.Error()}}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res := provider.NewClient().ProbeProtocol(ctx, baseURL, sec, modelID, proto)
		return testOneMsg{
			KeyID:   keyID,
			ModelID: modelID,
			Result: modelTestResult{
				OK:        res.OK,
				LatencyMs: res.LatencyMS,
				Status:    res.StatusCode,
				Err:       res.Error,
			},
		}
	}
}

func (m Model) testAllModelsCmd(keyID string, modelIDs []string) tea.Cmd {
	p, key := m.data.FindKeyByID(keyID)
	if p == nil || key == nil {
		return nil
	}
	protos := make(map[string]store.Protocol, len(key.Models))
	for _, mod := range key.Models {
		pr := mod.PrimaryProtocol()
		if pr == "" {
			pr = store.ProtoChat
		}
		protos[mod.ID] = pr
	}
	baseURL := p.URL
	secRef := key.SecretRef
	st := m.store
	return func() tea.Msg {
		sec, err := st.GetSecret(secRef)
		results := make(map[string]modelTestResult, len(modelIDs))
		if err != nil {
			for _, id := range modelIDs {
				results[id] = modelTestResult{OK: false, Err: err.Error()}
			}
			return testAllMsg{KeyID: keyID, Results: results}
		}
		client := provider.NewClient()
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, mid := range modelIDs {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				res := client.ProbeProtocol(ctx, baseURL, sec, id, protos[id])
				mu.Lock()
				results[id] = modelTestResult{
					OK:        res.OK,
					LatencyMs: res.LatencyMS,
					Status:    res.StatusCode,
					Err:       res.Error,
				}
				mu.Unlock()
			}(mid)
		}
		wg.Wait()
		return testAllMsg{KeyID: keyID, Results: results}
	}
}

func (m Model) handleActivityKey(k string) Model {
	switch k {
	case "e":
		m.errorsOnly = !m.errorsOnly
	case "r":
		m.refreshHealth()
		m.statusMsg = "Refreshed activity"
	}
	return m
}

func (m Model) handleBackupKey(k string) Model {
	appMgr := backup.NewAppManager(m.store.BackupBaseDir())
	baks, _ := appMgr.List()
	cfg := m.data.EffectiveBackupSettings()
	switch k {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(baks)-1 {
			m.cursor++
		}
	case "n":
		if _, err := appMgr.CreateWithSummary(m.store, "manual", "Manual backup", true, cfg.AppBackupRetainCount); err != nil {
			m.statusMsg = "Backup failed: " + err.Error()
		} else {
			m.statusMsg = "Created 0key config backup"
		}
	case "g":
		cfg.AgentBackupEnabled = !cfg.AgentBackupEnabled
		m.data.Backup = &cfg
		_ = m.store.Save(m.data)
		m.statusMsg = ""
	case "e":
		defaultName := fmt.Sprintf("~/0key-backup-%s.json", time.Now().Format("20060102-150405"))
		m.startPrompt(promptBackupExportPath, "", "Export Backup To Path", defaultName)
	case "i":
		m.startPrompt(promptBackupImportPath, "", "Import Backup File Path", "")
	case "enter":
		if m.cursor < len(baks) {
			if _, err := appMgr.Restore(m.store, baks[m.cursor].ID); err != nil {
				m.statusMsg = "Restore failed: " + err.Error()
			} else {
				m.reload()
				m.statusMsg = "Restored 0key config backup " + baks[m.cursor].ID
			}
		}
	case "d":
		if m.cursor < len(baks) {
			if err := appMgr.Delete(baks[m.cursor].ID); err != nil {
				m.statusMsg = "Delete failed: " + err.Error()
			} else {
				if m.cursor > 0 && m.cursor >= len(baks)-1 {
					m.cursor--
				}
				m.statusMsg = ""
			}
		}
	}
	return m
}

func cycleOption(cur string, opts []string) string {
	for i, o := range opts {
		if o == cur {
			return opts[(i+1)%len(opts)]
		}
	}
	return opts[0]
}

func (m Model) handleSettingsKey(k string) Model {
	const total = 17
	cfg := m.data.EffectiveBackupSettings()
	switch k {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < total-1 {
			m.cursor++
		}
	case " ", "enter":
		switch m.cursor {
		case 0:
			cat, err := catalog.Sync(context.Background(), m.store.CatalogPath(), catalog.Options{})
			if err != nil {
				m.statusMsg = "Catalog sync failed: " + err.Error()
				return m
			}
			updated := 0
			for pi := range m.data.Providers {
				for ki := range m.data.Providers[pi].Keys {
					for mi := range m.data.Providers[pi].Keys[ki].Models {
						if provider.ApplyCatalogMetadata(&m.data.Providers[pi].Keys[ki].Models[mi], cat) {
							updated++
						}
					}
				}
			}
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("Synced models.dev (%d models, updated %d)", cat.Size(), updated)
		case 1:
			port := m.data.GatewayPort
			if port <= 0 {
				port = store.DefaultGatewayPort
			}
			m.startPrompt(promptGatewayPort, "", "Gateway Port (1024-65535)", strconv.Itoa(port))
		case 2:
			m.data.ShowGatewayPage = !m.data.ShowGatewayPage
			_ = m.store.Save(m.data)
			m.statusMsg = ""
		case 3:
			m.data.GatewayDisabled = !m.data.GatewayDisabled
			_ = m.store.Save(m.data)
			m.statusMsg = ""
		case 4:
			next := !(m.data.LaunchAtLogin || autostart.IsEnabled())
			if err := autostart.SetEnabled(next); err != nil {
				m.statusMsg = "Autostart failed: " + err.Error()
				return m
			}
			m.data.LaunchAtLogin = next
			_ = m.store.Save(m.data)
			m.statusMsg = ""
		case 5:
			m.startPrompt(promptLiteModeMins, "", "Lite Mode Idle Minutes (0 = off)", strconv.Itoa(m.data.LiteModeIdleMins))
		case 6:
			cur := m.data.Appearance
			if cur == "" {
				cur = "auto"
			}
			m.data.Appearance = cycleOption(cur, []string{"auto", "light", "dark"})
			_ = m.store.Save(m.data)
			m.statusMsg = "Appearance set to " + m.data.Appearance
		case 7:
			cur := m.data.Language
			if cur == "" {
				cur = "auto"
			}
			m.data.Language = cycleOption(cur, []string{"auto", "en", "zh-CN", "zh-TW", "de", "ja", "ko", "ru", "tr"})
			_ = m.store.Save(m.data)
			m.statusMsg = "Language set to " + m.data.Language
		case 8:
			m.data.ProxyEnabled = !m.data.ProxyEnabled
			_ = m.store.Save(m.data)
			m.statusMsg = ""
		case 9:
			m.startPrompt(promptProxyURL, "", "Outbound Proxy URL (e.g. http://127.0.0.1:7890)", m.data.ProxyURL)
		case 10:
			m.startPrompt(promptProxyUser, "", "Proxy Username (optional)", m.data.ProxyUsername)
		case 11:
			m.startPrompt(promptProxyPass, "", "Proxy Password (empty to clear)", "")
		case 12:
			m.startPrompt(promptAppBackupRetain, "", "App Backup Retain Count (1-500)", strconv.Itoa(cfg.AppBackupRetainCount))
		case 13:
			m.startPrompt(promptExtPairID, "", "Pair Browser Extension ID (32 chars a-p)", "")
		case 14:
			vs := m.store.VaultStatus()
			if !vs.Initialized {
				m.vaultSetupFirst = ""
				m.startPrompt(promptVaultSetupPass, "", "New Master Password (min 6 chars)", "")
			} else {
				m.store.LockVault()
				m.vaultLocked = true
				m.vaultPwBuf = ""
				m.vaultErr = ""
				m.statusMsg = ""
			}
		case 15:
			vs := m.store.VaultStatus()
			if !vs.Initialized {
				m.statusMsg = "Set up a master password first"
				return m
			}
			m.vaultChangeCur = ""
			m.vaultChangeNew = ""
			m.startPrompt(promptVaultChangeCurPass, "", "Current Master Password", "")
		case 16:
			vs := m.store.VaultStatus()
			if !vs.Initialized {
				m.statusMsg = "Set up a master password first"
				return m
			}
			nextKDF := store.VaultKDFPBKDF2
			nextLabel := "PBKDF2-SHA256"
			if vs.KDF == store.VaultKDFPBKDF2 {
				nextKDF = store.VaultKDFArgon2id
				nextLabel = "Argon2id"
			}
			m.startPrompt(promptVaultKDFPass, nextKDF, "Current Master Password (switch KDF to "+nextLabel+")", "")
		}
	case "x":
		if m.cursor == 13 {
			removed, err := nativehost.Uninstall([]string{"all"})
			if err != nil {
				m.statusMsg = "Unpair failed: " + err.Error()
			} else {
				m.statusMsg = fmt.Sprintf("Unpaired extension (%d manifest(s) removed)", len(removed))
			}
		}
	}
	return m
}

// --- Rendering ---

var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	activeTab   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#4D9ABF")).Underline(true)
	inactiveTab = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	selRow      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#4D9ABF"))
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	okStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#66A071"))
	warnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#F1BE58"))
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F09082"))
)

func padVisual(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func stripScheme(raw string) string {
	raw = strings.TrimPrefix(raw, "https://")
	raw = strings.TrimPrefix(raw, "http://")
	return strings.TrimRight(raw, "/")
}

func (m Model) View() string {
	var b strings.Builder

	// Header
	port := m.data.GatewayPort
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	dot := errStyle.Render("○ stopped")
	if m.gwOnline {
		dot = okStyle.Render(fmt.Sprintf("● :%d", port))
	}
	fmt.Fprintf(&b, "%s   %s\n", titleStyle.Render("0key"), dot)

	if m.vaultLocked {
		b.WriteString(dimStyle.Render(strings.Repeat("─", min(max(m.width, 40), 100))) + "\n\n")
		vs := m.store.VaultStatus()
		kdfLabel := "Argon2id"
		if vs.KDF == store.VaultKDFPBKDF2 {
			kdfLabel = "PBKDF2-SHA256"
		}
		b.WriteString(titleStyle.Render("  Master Password Required") + "\n")
		b.WriteString(dimStyle.Render("  Enter your master password to unlock secrets ("+kdfLabel+" + AES-256-GCM).") + "\n\n")
		masked := strings.Repeat("•", len([]rune(m.vaultPwBuf)))
		b.WriteString("  " + selRow.Render(fmt.Sprintf("Password: %s_", masked)) + "\n")
		if m.vaultErr != "" {
			b.WriteString("\n  " + errStyle.Render(m.vaultErr) + "\n")
		}
		b.WriteString("\n" + dimStyle.Render("  Enter unlock  Ctrl+U clear  Esc/Ctrl+C quit") + "\n")
		return b.String()
	}

	// Tab bar
	if m.mode == modeList {
		tabs := m.visibleTabs()
		var parts []string
		for i, t := range tabs {
			name := tabLabel(t)
			label := fmt.Sprintf("%d %s", i+1, name)
			if t == m.tab {
				parts = append(parts, activeTab.Render("["+label+"]"))
			} else {
				parts = append(parts, inactiveTab.Render(" "+label+" "))
			}
		}
		b.WriteString(strings.Join(parts, "  ") + "\n")
	}
	b.WriteString(dimStyle.Render(strings.Repeat("─", min(max(m.width, 40), 100))) + "\n")

	// Body
	switch m.mode {
	case modeList:
		switch m.tab {
		case tabAgents:
			b.WriteString(m.viewAgentsList())
		case tabProviders:
			b.WriteString(m.viewProvidersList())
		case tabActivity:
			b.WriteString(m.viewActivity())
		case tabGateway:
			b.WriteString(m.viewGateway())
		case tabBackup:
			b.WriteString(m.viewBackup())
		case tabSettings:
			b.WriteString(m.viewSettings())
		case tabAbout:
			b.WriteString(m.viewAbout())
		}
	case modeAgentDetail:
		b.WriteString(m.viewAgentDetail())
	case modeAgentHistory:
		b.WriteString(m.viewAgentHistory())
	case modeAgentAddType:
		b.WriteString(m.viewAgentAddType())
	case modeAgentAddName:
		b.WriteString(fmt.Sprintf("Add %s agent\nName: %s_\n\nEnter confirm  Esc cancel\n", store.KnownAgentTypes[m.addTypeIdx], m.addNameBuf))
	case modeProviderKeys:
		b.WriteString(m.viewProviderKeys())
	case modeKeyModels:
		b.WriteString(m.viewKeyModels())
	}

	b.WriteString("\n" + dimStyle.Render(strings.Repeat("─", min(max(m.width, 40), 100))) + "\n")
	if m.prompt != promptNone {
		shown := m.promptBuf
		switch m.prompt {
		case promptProxyPass,
			promptBackupExportMasterPass,
			promptBackupExportEncryptPass,
			promptBackupExportEncryptConfirm,
			promptBackupImportPass,
			promptVaultSetupPass,
			promptVaultSetupConfirm,
			promptVaultChangeCurPass,
			promptVaultChangeNewPass,
			promptVaultChangeConfirm,
			promptVaultKDFPass:
			shown = strings.Repeat("•", len([]rune(m.promptBuf)))
		}
		b.WriteString(selRow.Render(fmt.Sprintf("%s: %s_", m.promptLabel, shown)) + "\n")
		b.WriteString(dimStyle.Render("Enter save  Ctrl+U clear  Esc cancel") + "\n")
		return b.String()
	}
	if m.statusMsg != "" {
		b.WriteString(warnStyle.Render(m.statusMsg) + "\n")
	}
	for _, line := range m.footerHints() {
		b.WriteString(dimStyle.Render(line) + "\n")
	}
	return b.String()
}

func (m Model) viewAgentsList() string {
	list := m.visibleAgents()
	if len(list) == 0 {
		return dimStyle.Render("No agents found. Press 's' to scan or 'a' to add manually.") + "\n"
	}
	nameColW := 18
	for _, a := range list {
		if w := lipgloss.Width(a.Ref()); w > nameColW {
			nameColW = w
		}
	}
	const statusColW = 12

	var b strings.Builder
	header := "      " + padVisual("Agent", nameColW) + "  " + padVisual("Status", statusColW) + "  Model"
	b.WriteString(dimStyle.Render(header) + "\n")

	for i, a := range list {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		box := "[ ]"
		if a.Managed {
			box = "[x]"
		}
		var status string
		if a.Hidden {
			status = dimStyle.Render("hidden")
		} else if !a.Managed {
			status = dimStyle.Render("unmanaged")
		} else {
			rep := doctor.CheckAgent(m.store, m.data, &a, doctor.Env{GatewayOnline: &m.gwOnline})
			if len(rep.Issues) == 0 {
				status = okStyle.Render("✓ ready")
			} else {
				status = warnStyle.Render(fmt.Sprintf("⚠ %d", len(rep.Issues)))
			}
		}
		def := "-"
		if a.DefaultModel != nil {
			def = m.data.FormatModelRef(*a.DefaultModel)
		}
		nameCell := padVisual(a.Ref(), nameColW)
		statusCell := padVisual(status, statusColW)
		if i == m.cursor {
			nameCell = selRow.Render(nameCell)
			def = selRow.Render(def)
		}
		fmt.Fprintf(&b, "%s%s %s  %s  %s\n", prefix, box, nameCell, statusCell, def)
	}
	return b.String()
}

func (m Model) viewAgentDetail() string {
	a := m.data.FindAgentByID(m.selAgentID)
	if a == nil {
		return "Agent not found.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  (%s)\n", titleStyle.Render("‹ "+a.Ref()), a.Type)
	if a.ConfigPath != "" {
		fmt.Fprintf(&b, "Config: %s\n", shortenHome(a.ConfigPath))
	} else {
		fmt.Fprintf(&b, "Config: %s\n", dimStyle.Render("(manual / empty)"))
	}
	if sec, err := m.store.GetSecret(a.GatewayKeyRef); err == nil {
		fmt.Fprintf(&b, "Gateway Key: %s\n", store.Mask(sec))
	}

	rep := doctor.CheckAgent(m.store, m.data, a, doctor.Env{GatewayOnline: &m.gwOnline})
	for _, iss := range rep.Issues {
		b.WriteString(warnStyle.Render("⚠ "+iss.Message) + "\n")
	}

	if m.searching || m.searchBuf != "" {
		cur := ""
		if m.searching {
			cur = "_"
		}
		fmt.Fprintf(&b, "Search: %s%s\n", m.searchBuf, cur)
	}
	b.WriteString("\nModels:\n")
	choices := m.agentModelChoices(a)
	if len(choices) == 0 {
		b.WriteString(dimStyle.Render("  No compatible enabled models.") + "\n")
	}
	for i, ch := range choices {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		defMark := " "
		if ch.IsDefault {
			defMark = okStyle.Render("●")
		}
		label := padVisual(ch.Label, 38)
		extra := fmt.Sprintf("%dk", ch.Context/1000)
		if ch.Hidden {
			extra += "  " + dimStyle.Render("[hidden]")
		}
		if res, ok := m.testResults[ch.Ref.KeyID+"/"+ch.Ref.ModelID]; ok {
			if res.OK {
				extra += "  " + okStyle.Render(fmt.Sprintf("✓ %dms", res.LatencyMs))
			} else {
				extra += "  " + errStyle.Render("✗ failed")
			}
		}
		if i == m.cursor {
			label = selRow.Render(label)
		}
		fmt.Fprintf(&b, "%s%s %s  %s\n", prefix, defMark, label, extra)
	}
	return b.String()
}

func (m Model) viewAgentHistory() string {
	a := m.data.FindAgentByID(m.selAgentID)
	name := m.selAgentID
	if a != nil {
		name = a.Ref()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", titleStyle.Render("‹ History · "+name))
	mgr := backup.NewManager(m.store.BackupBaseDir())
	entries, _ := mgr.List(m.selAgentID)
	if len(entries) == 0 {
		b.WriteString(dimStyle.Render("  No config history yet. Press 'n' to create a snapshot.") + "\n")
		return b.String()
	}
	for i, h := range entries {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		ts := h.Timestamp.Local().Format("2006-01-02 15:04:05")
		summary := h.Summary
		if summary == "" {
			summary = h.Action
		}
		line := fmt.Sprintf("%s%s  %s", prefix, padVisual(ts, 19), summary)
		if i == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m Model) viewAgentAddType() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Add Agent — Choose Type") + "\n\n")
	for i, t := range store.KnownAgentTypes {
		prefix := "  "
		if i == m.addTypeIdx {
			prefix = "> "
		}
		line := fmt.Sprintf("%s%s", prefix, t)
		if i == m.addTypeIdx {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m Model) viewProvidersList() string {
	if len(m.data.Providers) == 0 {
		return dimStyle.Render("No providers yet. Use `0key provider add` or `import`.") + "\n"
	}
	var b strings.Builder
	for i, p := range m.data.Providers {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		enabled := 0
		for _, k := range p.Keys {
			if k.Disabled {
				continue
			}
			for _, mod := range k.Models {
				if mod.Enabled {
					enabled++
				}
			}
		}
		name := p.Name
		if p.Disabled {
			name += " [disabled]"
		} else if p.IsNew {
			name += " [NEW]"
		}
		nameCell := padVisual(name, 22)
		if i == m.cursor {
			nameCell = selRow.Render(nameCell)
		}
		fmt.Fprintf(&b, "%s%s  %d key(s)  %3d enabled  %s\n", prefix, nameCell, len(p.Keys), enabled, dimStyle.Render(stripScheme(p.URL)))
	}
	return b.String()
}

func (m Model) viewProviderKeys() string {
	p := m.data.FindProviderByID(m.selProviderID)
	if p == nil {
		return "Provider not found.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n\n", titleStyle.Render("‹ "+p.Name), dimStyle.Render(stripScheme(p.URL)))
	for i, k := range p.Keys {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		enabled := 0
		for _, mod := range k.Models {
			if mod.Enabled {
				enabled++
			}
		}
		name := k.Name
		if k.Disabled {
			name += " [disabled]"
		}
		nameCell := padVisual(name, 20)
		if i == m.cursor {
			nameCell = selRow.Render(nameCell)
		}
		groupCell := padVisual(k.Group, 12)
		fmt.Fprintf(&b, "%s%s  %s  sk-****%s  %d/%d enabled\n", prefix, nameCell, groupCell, k.Last4, enabled, len(k.Models))
	}
	return b.String()
}

func (m Model) viewKeyModels() string {
	p, key := m.data.FindKeyByID(m.selKeyID)
	if key == nil {
		return "Key not found.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", titleStyle.Render(fmt.Sprintf("‹ %s / %s (sk-****%s)", p.Name, key.Name, key.Last4)))
	if m.searching || m.searchBuf != "" {
		cur := ""
		if m.searching {
			cur = "_"
		}
		fmt.Fprintf(&b, "Search: %s%s\n", m.searchBuf, cur)
	}
	b.WriteString("\n")
	idxs := m.filteredKeyModels(key)
	for i, idx := range idxs {
		mod := key.Models[idx]
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		box := "[ ]"
		if mod.Enabled {
			box = "[x]"
		}
		idCell := padVisual(mod.ID, 38)
		if i == m.cursor {
			idCell = selRow.Render(idCell)
		}
		status := ""
		if res, ok := m.testResults[key.ID+"/"+mod.ID]; ok {
			if res.OK {
				status = "  " + okStyle.Render(fmt.Sprintf("✓ %dms", res.LatencyMs))
			} else {
				status = "  " + errStyle.Render("✗ failed")
			}
		}
		fmt.Fprintf(&b, "%s%s %s  %4dk%s\n", prefix, box, idCell, mod.ContextWindow/1000, status)
	}
	return b.String()
}

func (m Model) viewActivity() string {
	act := gateway.NewActivityLog(gateway.ActivityPath(m.store), 500)
	entries := act.List(gateway.ActivityFilter{ErrorsOnly: m.errorsOnly, Limit: 15})
	var b strings.Builder
	filterLabel := "all"
	if m.errorsOnly {
		filterLabel = "errors only"
	}
	fmt.Fprintf(&b, "Recent Activity (%s)\n\n", filterLabel)
	if len(entries) == 0 {
		b.WriteString(dimStyle.Render("  No requests recorded yet.") + "\n")
		return b.String()
	}
	agentColW, modelColW, routeColW := 14, 22, 18
	routes := make([]string, len(entries))
	for i, e := range entries {
		route := "-"
		if e.ProviderName != "" {
			route = e.ProviderName + "/" + e.KeyName
		}
		routes[i] = route
		if w := lipgloss.Width(e.AgentName); w > agentColW {
			agentColW = w
		}
		if w := lipgloss.Width(e.Model); w > modelColW {
			modelColW = w
		}
		if w := lipgloss.Width(route); w > routeColW {
			routeColW = w
		}
	}
	for i, e := range entries {
		fmt.Fprintf(&b, "  %s  %s  %s  %s  %3d  %4dms\n",
			e.Timestamp.Local().Format("15:04:05"),
			padVisual(e.AgentName, agentColW),
			padVisual(e.Model, modelColW),
			padVisual(routes[i], routeColW),
			e.StatusCode,
			e.LatencyMs)
	}
	return b.String()
}

func (m Model) viewGateway() string {
	var b strings.Builder
	if m.gwOnline && m.gwHealth != nil {
		fmt.Fprintf(&b, "Status:   %s  127.0.0.1:%d  pid %d\n", okStyle.Render("● running"), m.gwHealth.Port, m.gwHealth.PID)
		fmt.Fprintf(&b, "Uptime:   %s\n", (time.Duration(m.gwHealth.UptimeSec) * time.Second).String())
		fmt.Fprintf(&b, "Today:    %d requests  %.1f%% errors  p50 %dms\n",
			m.gwHealth.Stats.TodayRequests, m.gwHealth.Stats.ErrorRate*100, m.gwHealth.Stats.P50LatencyMs)
	} else {
		fmt.Fprintf(&b, "Status:   %s\n", errStyle.Render("○ stopped"))
	}
	b.WriteString("LLM:      /v1/messages  /v1/responses  /v1/chat/completions  /v1/models\n")
	b.WriteString("Internal: /0key/api  /0key/catalog/<agent>  /0key/health\n")
	return b.String()
}

func (m Model) viewBackup() string {
	cfg := m.data.EffectiveBackupSettings()
	var b strings.Builder
	b.WriteString(titleStyle.Render("0key Configuration Backups") + "\n")
	fmt.Fprintf(&b, "  Backups are saved automatically on every config change (keep %d)\n", cfg.AppBackupRetainCount)
	fmt.Fprintf(&b, "  [%s] Auto-backup agent configs before apply (keep %d) (press g)\n",
		boolMark(cfg.AgentBackupEnabled), cfg.AgentBackupRetainCount)
	b.WriteString(dimStyle.Render("  Agent config snapshots: open Agents → press b for History") + "\n\n")

	appMgr := backup.NewAppManager(m.store.BackupBaseDir())
	baks, _ := appMgr.List()
	if len(baks) == 0 {
		b.WriteString(dimStyle.Render("  No 0key config backups yet. Press 'n' to create one.") + "\n")
		return b.String()
	}
	for i, bak := range baks {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		line := fmt.Sprintf("%s%s  %s  (%d providers · %d keys · %d models · %d agents)",
			prefix, bak.Timestamp.Local().Format("2006-01-02 15:04"), bak.Summary, bak.Providers, bak.Keys, bak.Models, bak.Agents)
		if i == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m Model) viewSettings() string {
	var b strings.Builder
	cfg := m.data.EffectiveBackupSettings()
	port := m.data.GatewayPort
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	appearance := m.data.Appearance
	if appearance == "" {
		appearance = "auto"
	}
	lang := m.data.Language
	if lang == "" {
		lang = "auto"
	}
	proxyURL := m.data.ProxyURL
	if proxyURL == "" {
		proxyURL = "(not set)"
	}
	proxyUser := m.data.ProxyUsername
	if proxyUser == "" {
		proxyUser = "(none)"
	}
	proxyPass := "(not set)"
	if m.data.ProxyPasswordRef != "" {
		proxyPass = "••••••••"
	}
	liteLabel := "off"
	if m.data.LiteModeIdleMins > 0 {
		liteLabel = fmt.Sprintf("%d min", m.data.LiteModeIdleMins)
	}
	pairedCount := 0
	for _, st := range nativehost.Status() {
		if st.Installed {
			pairedCount++
		}
	}
	extLabel := "not paired"
	if pairedCount > 0 {
		extLabel = fmt.Sprintf("paired (%d browser(s); press x to unpair)", pairedCount)
	}
	vs := m.store.VaultStatus()
	vaultLabel := "not enabled (Enter to set up)"
	changePwLabel := "(requires master password)"
	kdfLabel := "(requires master password)"
	if vs.Initialized {
		vaultLabel = "unlocked (Enter to lock now)"
		changePwLabel = "Enter to change master password"
		if vs.KDF == store.VaultKDFPBKDF2 {
			kdfLabel = "PBKDF2-SHA256 (Enter to switch to Argon2id)"
		} else {
			kdfLabel = "Argon2id (Enter to switch to PBKDF2-SHA256)"
		}
	}

	items := []string{
		"Sync Model Metadata Catalog (models.dev)",
		fmt.Sprintf("Gateway Port: %d", port),
		fmt.Sprintf("[%s] Show Gateway Page (advanced)", boolMark(m.data.ShowGatewayPage)),
		fmt.Sprintf("[%s] Direct Config Mode (disable gateway; writes real keys)", boolMark(m.data.GatewayDisabled)),
		fmt.Sprintf("[%s] Launch at Login (autostart)", boolMark(m.data.LaunchAtLogin || autostart.IsEnabled())),
		fmt.Sprintf("Lite Mode Idle Timeout: %s", liteLabel),
		fmt.Sprintf("Appearance: %s", appearance),
		fmt.Sprintf("Language: %s", lang),
		fmt.Sprintf("[%s] Outbound Proxy Enabled", boolMark(m.data.ProxyEnabled)),
		fmt.Sprintf("Outbound Proxy URL: %s", proxyURL),
		fmt.Sprintf("Outbound Proxy Username: %s", proxyUser),
		fmt.Sprintf("Outbound Proxy Password: %s", proxyPass),
		fmt.Sprintf("App Backup Retain Count: %d", cfg.AppBackupRetainCount),
		fmt.Sprintf("Browser Extension: %s", extLabel),
		fmt.Sprintf("Master Password Vault: %s", vaultLabel),
		fmt.Sprintf("Change Master Password: %s", changePwLabel),
		fmt.Sprintf("Vault KDF: %s", kdfLabel),
	}
	for i, label := range items {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		line := prefix + label
		if i == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m Model) viewAbout() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("About 0key") + "\n\n")
	fmt.Fprintf(&b, "  Version:     %s\n", api.AppVersion)
	fmt.Fprintf(&b, "  Platform:    %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&b, "  Config Dir:  %s\n", shortenHome(m.store.Dir))
	fmt.Fprintf(&b, "  Backup Dir:  %s\n", shortenHome(m.store.BackupBaseDir()))
	b.WriteString("  Agents:      Claude Code · Codex · OpenCode · pi · dsh\n")
	b.WriteString("  Repository:  https://github.com/yisuper/0key\n")
	return b.String()
}

func (m Model) footerHints() []string {
	switch m.mode {
	case modeAgentDetail:
		return []string{
			"↑↓ move  Enter/d switch  t test  h hide  r rename  p config path",
			"/ search  H show hidden  b history  R rotate key  u undo  Esc back",
		}
	case modeAgentHistory:
		return []string{
			"↑↓ move  Enter restore  n backup now",
			"d delete  D delete all  Esc back",
		}
	case modeProviderKeys:
		return []string{
			"↑↓ move  Enter models  r rename key  g group  d disable/enable",
			"R rename provider  s sync  x delete  Esc back",
		}
	case modeKeyModels:
		return []string{
			"↑↓ move  Space toggle  t test  T test all  f disable failed",
			"a all  n none  r rename  g group  / search  Esc back",
		}
	default:
		switch m.tab {
		case tabAgents:
			return []string{
				"↑↓ move  Enter detail  Space manage  r rename  p config path  b history",
				"s scan  a add  h hide  H hidden  x delete  u undo  Tab/1-6 tabs  q quit",
			}
		case tabProviders:
			return []string{
				"↑↓ move  Enter keys  i import  r rename  d disable/enable  s sync  x delete",
				"u undo  Tab/1-6 tabs  q quit",
			}
		case tabActivity:
			return []string{
				"e toggle errors  r refresh",
				"Tab/1-6 tabs  q quit",
			}
		case tabBackup:
			return []string{
				"↑↓ move  n backup now  Enter restore  e export  i import  d delete",
				"g agent-backup  Tab/1-7 tabs  q quit",
			}
		default:
			return []string{
				"↑↓ move  Space/Enter toggle/edit",
				"Tab/1-7 tabs  q quit",
			}
		}
	}
}

func tabLabel(t tabKind) string {
	switch t {
	case tabAgents:
		return "Agents"
	case tabProviders:
		return "Providers"
	case tabActivity:
		return "Activity"
	case tabGateway:
		return "Gateway"
	case tabBackup:
		return "Backup"
	case tabSettings:
		return "Settings"
	case tabAbout:
		return "About"
	default:
		return ""
	}
}

func boolMark(v bool) string {
	if v {
		return "x"
	}
	return " "
}

// fuzzyMatch checks whether all characters of query appear in s in order.
func fuzzyMatch(s, query string) bool {
	if query == "" {
		return true
	}
	qi := 0
	for i := 0; i < len(s) && qi < len(query); i++ {
		if s[i] == query[qi] {
			qi++
		}
	}
	return qi == len(query)
}
