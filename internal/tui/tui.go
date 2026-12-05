package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/agent-0key/agent-0key/internal/agents"
	"github.com/agent-0key/agent-0key/internal/apply"
	"github.com/agent-0key/agent-0key/internal/backup"
	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/doctor"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/provider"
	"github.com/agent-0key/agent-0key/internal/store"
)

type tabKind int

const (
	tabAgents tabKind = iota
	tabProviders
	tabActivity
	tabGateway
	tabSettings
)

type viewMode int

const (
	modeList viewMode = iota
	modeAgentDetail
	modeAgentAddType
	modeAgentAddName
	modeProviderKeys
	modeKeyModels
)

type Model struct {
	store  *store.Store
	data   *store.Data
	width  int
	height int

	tab        tabKind
	mode       viewMode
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

	// Fuzzy search input
	searching bool
	searchBuf string

	// Add-agent wizard
	addTypeIdx int
	addNameBuf string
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
	m := Model{
		store:  s,
		data:   d,
		width:  90,
		height: 28,
		tab:    tabAgents,
		mode:   modeList,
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
	tabs = append(tabs, tabSettings)
	return tabs
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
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
					m.statusMsg = "error: " + err.Error()
				} else {
					_, _ = m.store.EnsureGatewayKey(agt.GatewayKeyRef)
					_ = m.store.Save(m.data)
					m.statusMsg = fmt.Sprintf("added %s (%s)", agt.Ref(), agt.Type)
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
		case "1", "2", "3", "4", "5":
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
				m.statusMsg = "refreshed gateway status"
			}
			return m, nil
		case tabSettings:
			return m.handleSettingsKey(k), nil
		}
	case modeAgentDetail:
		return m.handleAgentDetailKey(k), nil
	case modeAgentAddType:
		return m.handleAgentAddTypeKey(k), nil
	case modeProviderKeys:
		return m.handleProviderKeysKey(k), nil
	case modeKeyModels:
		return m.handleKeyModelsKey(k), nil
	}
	return m, nil
}

func (m *Model) undoLast() {
	mgr := backup.NewManager(m.store.Dir)
	id := m.lastBakID
	if id == "" {
		entries, err := mgr.List("")
		if err != nil || len(entries) == 0 {
			m.statusMsg = "nothing to undo"
			return
		}
		id = entries[0].ID
	}
	entry, err := mgr.Restore(id)
	if err != nil {
		m.statusMsg = "undo failed: " + err.Error()
		return
	}
	m.lastBakID = ""
	m.statusMsg = fmt.Sprintf("undid change (restored %s)", entry.ID)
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
			m.statusMsg = "scan error: " + err.Error()
		} else {
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("scan: %d added, %d moved, %d existing", len(rep.Added), len(rep.Moved), len(rep.Existing))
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
						if res, err := apply.Apply(m.store, m.data, a, apply.Options{Action: "enable"}); err == nil && res != nil {
							m.lastBakID = res.BackupID
						}
					}
					m.statusMsg = fmt.Sprintf("managed %s · press u to undo", a.Ref())
				} else {
					_ = m.store.Save(m.data)
					if a.ConfigPath != "" {
						_, _ = apply.RestoreOriginal(m.store, a)
					}
					m.statusMsg = fmt.Sprintf("unmanaged %s", a.Ref())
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
					m.statusMsg = fmt.Sprintf("updated visibility of %s", a.Ref())
				}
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
	Ref          store.ModelRef
	Label        string
	Context      int
	Protocols    []store.Protocol
	Selected     bool
	IsDefault    bool
}

func (m Model) agentModelChoices(a *store.AgentConfig) []agentModelChoice {
	if a == nil {
		return nil
	}
	selSet := map[store.ModelRef]bool{}
	for _, r := range a.Models {
		selSet[r] = true
	}
	q := strings.ToLower(strings.TrimSpace(m.searchBuf))
	var out []agentModelChoice
	for _, p := range m.data.Providers {
		for _, k := range p.Keys {
			for _, mod := range k.Models {
				if !mod.Enabled || !a.Type.SupportsModel(mod) {
					continue
				}
				ref := store.ModelRef{KeyID: k.ID, ModelID: mod.ID}
				label := m.data.FormatModelRef(ref)
				if q != "" && !fuzzyMatch(strings.ToLower(label), q) {
					continue
				}
				isDef := a.DefaultModel != nil && *a.DefaultModel == ref
				out = append(out, agentModelChoice{
					Ref:       ref,
					Label:     label,
					Context:   mod.ContextWindow,
					Protocols: mod.Protocols,
					Selected:  selSet[ref],
					IsDefault: isDef,
				})
			}
		}
	}
	return out
}

func (m Model) handleAgentDetailKey(k string) Model {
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
	case " ":
		if a != nil && m.cursor < len(choices) {
			ch := choices[m.cursor]
			if ch.Selected {
				_ = m.data.RemoveAgentModel(a.ID, ch.Ref)
			} else {
				_ = m.data.AddAgentModel(a.ID, ch.Ref)
			}
			_ = m.store.Save(m.data)
			m.applyIfManaged(a, "updated models for "+a.Ref())
		}
	case "enter", "d":
		if a != nil && m.cursor < len(choices) {
			ch := choices[m.cursor]
			_ = m.data.SetAgentDefaultModel(a.ID, ch.Ref)
			_ = m.store.Save(m.data)
			m.applyIfManaged(a, fmt.Sprintf("%s default -> %s", a.Ref(), ch.Label))
		}
	case "R":
		if a != nil {
			if newKey, err := m.store.RotateGatewayKey(a.GatewayKeyRef); err == nil {
				m.applyIfManaged(a, "rotated gateway key: "+store.Mask(newKey))
			}
		}
	case "u":
		m.undoLast()
	}
	return m
}

func (m *Model) applyIfManaged(a *store.AgentConfig, okMsg string) {
	if a.Managed && a.ConfigPath != "" {
		if res, err := apply.Apply(m.store, m.data, a, apply.Options{Summary: okMsg}); err != nil {
			m.statusMsg = "apply error: " + err.Error()
			return
		} else if res != nil && res.BackupID != "" {
			m.lastBakID = res.BackupID
			m.statusMsg = okMsg + " · press u to undo"
			return
		}
	}
	m.statusMsg = okMsg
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
			m.statusMsg = fmt.Sprintf("synced %s (%d key(s))", p.Name, synced)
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

func (m Model) handleKeyModelsKey(k string) Model {
	_, key := m.data.FindKeyByID(m.selKeyID)
	if key == nil {
		m.mode = modeProviderKeys
		return m
	}
	idxs := m.filteredKeyModels(key)
	switch k {
	case "esc":
		m.mode = modeProviderKeys
		m.cursor = 0
		m.searchBuf = ""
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
			mod.Enabled = !mod.Enabled
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("model %s enabled=%v", mod.ID, mod.Enabled)
		}
	case "a":
		for _, idx := range idxs {
			key.Models[idx].Enabled = true
		}
		_ = m.store.Save(m.data)
		m.statusMsg = "enabled all visible models"
	case "n":
		for _, idx := range idxs {
			key.Models[idx].Enabled = false
		}
		_ = m.store.Save(m.data)
		m.statusMsg = "disabled all visible models"
	}
	return m
}

func (m Model) handleActivityKey(k string) Model {
	switch k {
	case "e":
		m.errorsOnly = !m.errorsOnly
	case "r":
		m.refreshHealth()
		m.statusMsg = "refreshed activity"
	}
	return m
}

func (m Model) handleSettingsKey(k string) Model {
	mgr := backup.NewManager(m.store.Dir)
	baks, _ := mgr.List("")
	total := 2 + len(baks)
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
			m.data.ShowGatewayPage = !m.data.ShowGatewayPage
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("show gateway page = %v", m.data.ShowGatewayPage)
		case 1:
			m.data.GatewayDisabled = !m.data.GatewayDisabled
			_ = m.store.Save(m.data)
			m.statusMsg = fmt.Sprintf("gateway disabled (direct mode) = %v", m.data.GatewayDisabled)
		default:
			idx := m.cursor - 2
			if idx >= 0 && idx < len(baks) {
				if entry, err := mgr.Restore(baks[idx].ID); err != nil {
					m.statusMsg = "restore error: " + err.Error()
				} else {
					m.statusMsg = "restored backup " + entry.ID
				}
			}
		}
	}
	return m
}

// --- Rendering ---

var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	activeTab   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12")).Underline(true)
	inactiveTab = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	selRow      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	okStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	warnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
)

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
	fmt.Fprintf(&b, "%s   %s\n", titleStyle.Render("agent-0key"), dot)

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
		case tabSettings:
			b.WriteString(m.viewSettings())
		}
	case modeAgentDetail:
		b.WriteString(m.viewAgentDetail())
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
	if m.statusMsg != "" {
		b.WriteString(warnStyle.Render(m.statusMsg) + "\n")
	}
	b.WriteString(dimStyle.Render(m.footerHints()) + "\n")
	return b.String()
}

func (m Model) viewAgentsList() string {
	list := m.visibleAgents()
	if len(list) == 0 {
		return dimStyle.Render("No agents found. Press 's' to scan or 'a' to add manually.\n")
	}
	var b strings.Builder
	for i, a := range list {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		box := "[ ]"
		if a.Managed {
			box = "[x]"
		}
		status := dimStyle.Render("unmanaged")
		if a.Hidden {
			status = dimStyle.Render("hidden")
		} else if a.Managed {
			rep := doctor.CheckAgent(m.store, m.data, &a, doctor.Env{GatewayOnline: &m.gwOnline})
			if len(rep.Issues) == 0 {
				status = okStyle.Render("✓")
			} else {
				status = warnStyle.Render(fmt.Sprintf("⚠ %d", len(rep.Issues)))
			}
		}
		def := "-"
		if a.DefaultModel != nil {
			def = m.data.FormatModelRef(*a.DefaultModel)
		}
		line := fmt.Sprintf("%s%s %-18s  %-10s  %s", prefix, box, a.Ref(), status, def)
		if i == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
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
		fmt.Fprintf(&b, "Config: %s\n", a.ConfigPath)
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
	b.WriteString("\nModels (protocol-filtered):\n")
	choices := m.agentModelChoices(a)
	if len(choices) == 0 {
		b.WriteString(dimStyle.Render("  No compatible enabled models.\n"))
	}
	for i, ch := range choices {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		box := "[ ]"
		if ch.Selected {
			box = "[x]"
		}
		defMark := " "
		if ch.IsDefault {
			defMark = "●"
		}
		line := fmt.Sprintf("%s%s %s %-36s  %dk", prefix, box, defMark, ch.Label, ch.Context/1000)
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
		return dimStyle.Render("No providers yet. Use `agent-0key provider add` or `import`.\n")
	}
	var b strings.Builder
	for i, p := range m.data.Providers {
		prefix := "  "
		if i == m.cursor {
			prefix = "> "
		}
		enabled := 0
		for _, k := range p.Keys {
			for _, mod := range k.Models {
				if mod.Enabled {
					enabled++
				}
			}
		}
		badge := ""
		if p.IsNew {
			badge = " [NEW]"
		}
		line := fmt.Sprintf("%s%-18s%s  %d key(s)  %d enabled  %s", prefix, p.Name, badge, len(p.Keys), enabled, dimStyle.Render(p.URL))
		if i == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m Model) viewProviderKeys() string {
	p := m.data.FindProviderByID(m.selProviderID)
	if p == nil {
		return "Provider not found.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n\n", titleStyle.Render("‹ "+p.Name), dimStyle.Render(p.URL))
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
		line := fmt.Sprintf("%s%-14s  group:%-10s  sk-****%s  %d/%d enabled", prefix, k.Name, k.Group, k.Last4, enabled, len(k.Models))
		if i == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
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
		line := fmt.Sprintf("%s%s %-34s  %dk  %v", prefix, box, mod.ID, mod.ContextWindow/1000, mod.Protocols)
		if i == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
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
		b.WriteString(dimStyle.Render("  No requests recorded yet.\n"))
		return b.String()
	}
	for _, e := range entries {
		route := "-"
		if e.ProviderName != "" {
			route = e.ProviderName + "/" + e.KeyName
		}
		b.WriteString(fmt.Sprintf("  %s  %-14s  %-22s  %-18s  %3d  %4dms\n",
			e.Timestamp.Local().Format("15:04:05"), e.AgentName, e.Model, route, e.StatusCode, e.LatencyMs))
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

func (m Model) viewSettings() string {
	var b strings.Builder
	items := []string{
		fmt.Sprintf("[%s] Show Gateway Page (advanced)", boolMark(m.data.ShowGatewayPage)),
		fmt.Sprintf("[%s] Direct Config Mode (disable gateway; writes real keys to agent configs)", boolMark(m.data.GatewayDisabled)),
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
	mgr := backup.NewManager(m.store.Dir)
	baks, _ := mgr.List("")
	b.WriteString("\nBackup History (Enter to restore):\n")
	if len(baks) == 0 {
		b.WriteString(dimStyle.Render("  No backups yet.\n"))
	}
	for i, bak := range baks {
		if i >= 10 {
			break
		}
		rowIdx := 2 + i
		prefix := "  "
		if rowIdx == m.cursor {
			prefix = "> "
		}
		line := fmt.Sprintf("%s%s  %s  %-14s  %s", prefix, bak.ID, bak.Timestamp.Local().Format("01-02 15:04"), bak.AgentName, bak.Summary)
		if rowIdx == m.cursor {
			line = selRow.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m Model) footerHints() string {
	switch m.mode {
	case modeAgentDetail:
		return "↑↓ move  Space toggle  Enter/d default  / search  R rotate key  u undo  Esc back"
	case modeProviderKeys:
		return "↑↓ move  Enter models  Esc back"
	case modeKeyModels:
		return "↑↓ move  Space toggle  a all  n none  / search  Esc back"
	default:
		switch m.tab {
		case tabAgents:
			return "↑↓ move  Enter detail  Space manage  s scan  a add  h hide  H show hidden  u undo  Tab/1-5 tabs  q quit"
		case tabProviders:
			return "↑↓ move  Enter keys  s sync  Tab/1-5 tabs  q quit"
		case tabActivity:
			return "e toggle errors  r refresh  Tab/1-5 tabs  q quit"
		default:
			return "↑↓ move  Space/Enter toggle/restore  Tab/1-5 tabs  q quit"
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
	case tabSettings:
		return "Settings"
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
