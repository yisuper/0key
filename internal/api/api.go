package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agent-0key/agent-0key/internal/agents"
	"github.com/agent-0key/agent-0key/internal/apply"
	"github.com/agent-0key/agent-0key/internal/autostart"
	"github.com/agent-0key/agent-0key/internal/backup"
	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/doctor"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/nativehost"
	"github.com/agent-0key/agent-0key/internal/netproxy"
	"github.com/agent-0key/agent-0key/internal/provider"
	"github.com/agent-0key/agent-0key/internal/store"
)

// AppVersion is set by cmd/0key at startup so /0key/api/status can report it.
var AppVersion = "dev"

// Host abstracts desktop-specific capabilities (Wails vs WebUI/CLI).
type Host interface {
	IsDesktop() bool
	Notify(title, body string)
	HideToTray()
	ConfirmQuit()
	OnStateChanged()
	SaveFileDialog(defaultFilename string) (string, error)
}

// HeadlessHost is the default Host for WebUI and background gateway processes.
type HeadlessHost struct{}

func (HeadlessHost) IsDesktop() bool       { return false }
func (HeadlessHost) Notify(string, string) {}
func (HeadlessHost) HideToTray()           {}
func (HeadlessHost) ConfirmQuit()          {}
func (HeadlessHost) OnStateChanged()       {}
func (HeadlessHost) SaveFileDialog(string) (string, error) {
	return "", fmt.Errorf("save file dialog is only available in desktop mode")
}

// Options configures the management API handler.
type Options struct {
	Store             *store.Store
	Gateway           *gateway.Gateway // optional; used for live activity/health
	Host              Host
	AllowKeyAccess    bool // if false (WebUI default), reading/writing secrets returns 403
	OnExtensionImport func(nativehost.ImportNotice)
}

// Server implements the /0key/api/... JSON & SSE endpoints.
type Server struct {
	store             *store.Store
	gw                *gateway.Gateway
	host              Host
	allowKeyAccess    bool
	onExtensionImport func(nativehost.ImportNotice)
	probeHTTPS     func(ctx context.Context, rawURL string) bool
	verifyKey      func(ctx context.Context, baseURL, secret string, cat *catalog.Catalog) ([]store.Model, error)

	mu           sync.Mutex // serializes store mutations
	evMu         sync.Mutex
	evSubs       map[uint64]chan sseEvent
	nextID       uint64
	pendingQuit  atomic.Bool
	stateVersion atomic.Uint64
}

type sseEvent struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// New creates a management API Server.
func New(opts Options) *Server {
	host := opts.Host
	if host == nil {
		host = HeadlessHost{}
	}
	allowKeys := opts.AllowKeyAccess || host.IsDesktop()
	srv := &Server{
		store:             opts.Store,
		gw:                opts.Gateway,
		host:              host,
		allowKeyAccess:    allowKeys,
		onExtensionImport: opts.OnExtensionImport,
		probeHTTPS:     provider.ProbeHTTPS,
		verifyKey:      provider.VerifyKeyAndFetchModels,
		evSubs:         make(map[uint64]chan sseEvent),
	}
	if opts.Store != nil {
		backup.EnableSaveHook()
	}
	return srv
}

// Handler returns an http.Handler mounted at /0key/api/...
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /0key/api/status", s.handleStatus)
	mux.HandleFunc("PATCH /0key/api/settings", s.handleUpdateSettings)
	mux.HandleFunc("GET /0key/api/proxy/system", s.handleDetectSystemProxy)
	mux.HandleFunc("POST /0key/api/catalog/sync", s.handleSyncCatalog)

	mux.HandleFunc("GET /0key/api/providers", s.handleListProviders)
	mux.HandleFunc("POST /0key/api/providers", s.handleAddProvider)
	mux.HandleFunc("PATCH /0key/api/providers/{id}", s.handleUpdateProvider)
	mux.HandleFunc("PUT /0key/api/providers/reorder", s.handleReorderProviders)
	mux.HandleFunc("DELETE /0key/api/providers/{id}", s.handleDeleteProvider)
	mux.HandleFunc("POST /0key/api/providers/{id}/sync", s.handleSyncProvider)
	mux.HandleFunc("POST /0key/api/providers/{id}/test", s.handleTestProvider)
	mux.HandleFunc("POST /0key/api/providers/import", s.handleImportProvider)

	mux.HandleFunc("POST /0key/api/providers/{id}/keys", s.handleAddKey)
	mux.HandleFunc("PUT /0key/api/providers/{id}/keys/reorder", s.handleReorderKeys)
	mux.HandleFunc("DELETE /0key/api/providers/{id}/keys/{keyId}", s.handleDeleteKey)
	mux.HandleFunc("PATCH /0key/api/keys/{keyId}", s.handleUpdateKey)
	mux.HandleFunc("GET /0key/api/keys/{keyId}/secret", s.handleGetKeySecret)
	mux.HandleFunc("PUT /0key/api/keys/{keyId}/secret", s.handleUpdateKeySecret)
	mux.HandleFunc("PATCH /0key/api/keys/{keyId}/models", s.handleUpdateKeyModels)
	mux.HandleFunc("PATCH /0key/api/keys/{keyId}/model-meta", s.handleUpdateModelMeta)
	mux.HandleFunc("POST /0key/api/keys/{keyId}/sync", s.handleSyncKey)
	mux.HandleFunc("POST /0key/api/keys/{keyId}/test-model", s.handleTestModel)

	mux.HandleFunc("GET /0key/api/agents", s.handleListAgents)
	mux.HandleFunc("PUT /0key/api/agents/reorder", s.handleReorderAgents)
	mux.HandleFunc("POST /0key/api/agents/scan", s.handleScanAgents)
	mux.HandleFunc("POST /0key/api/agents", s.handleAddAgent)
	mux.HandleFunc("PATCH /0key/api/agents/{id}", s.handleUpdateAgent)
	mux.HandleFunc("DELETE /0key/api/agents/{id}", s.handleDeleteAgent)
	mux.HandleFunc("POST /0key/api/agents/{id}/apply", s.handleApplyAgent)
	mux.HandleFunc("POST /0key/api/agents/{id}/copy-models", s.handleCopyModels)
	mux.HandleFunc("POST /0key/api/agents/{id}/merge-models", s.handleMergeModels)
	mux.HandleFunc("GET /0key/api/agents/{id}/gateway-key", s.handleGetAgentGatewayKey)
	mux.HandleFunc("POST /0key/api/agents/{id}/rotate-key", s.handleRotateAgentGatewayKey)
	mux.HandleFunc("GET /0key/api/agents/{id}/doctor", s.handleDoctorAgent)
	mux.HandleFunc("GET /0key/api/doctor", s.handleDoctorAll)

	mux.HandleFunc("GET /0key/api/history", s.handleListHistory)
	mux.HandleFunc("DELETE /0key/api/history", s.handleDeleteAllHistory)
	mux.HandleFunc("POST /0key/api/history/{id}/restore", s.handleRestoreHistory)
	mux.HandleFunc("DELETE /0key/api/history/{id}", s.handleDeleteHistory)

	mux.HandleFunc("GET /0key/api/backups", s.handleGetBackups)
	mux.HandleFunc("PATCH /0key/api/backups/settings", s.handleUpdateBackupSettings)
	mux.HandleFunc("POST /0key/api/backups/app", s.handleCreateAppBackup)
	mux.HandleFunc("POST /0key/api/backups/app/{id}/restore", s.handleRestoreAppBackup)
	mux.HandleFunc("DELETE /0key/api/backups/app/{id}", s.handleDeleteAppBackup)
	mux.HandleFunc("GET /0key/api/backups/app/export", s.handleExportAppBackup)
	mux.HandleFunc("POST /0key/api/backups/app/export", s.handleExportAppBackup)
	mux.HandleFunc("POST /0key/api/backups/app/export-file", s.handleExportAppBackupToFile)
	mux.HandleFunc("POST /0key/api/backups/app/import", s.handleImportAppBackup)
	mux.HandleFunc("POST /0key/api/backups/agents/snapshot", s.handleSnapshotAgentConfigs)

	mux.HandleFunc("GET /0key/api/activity", s.handleListActivity)
	mux.HandleFunc("GET /0key/api/events", s.handleEvents)
	mux.HandleFunc("GET /0key/api/app/poll", s.handleAppPoll)
	mux.HandleFunc("GET /0key/api/vault/status", s.handleVaultStatus)
	mux.HandleFunc("POST /0key/api/vault/setup", s.handleVaultSetup)
	mux.HandleFunc("POST /0key/api/vault/unlock", s.handleVaultUnlock)
	mux.HandleFunc("POST /0key/api/vault/lock", s.handleVaultLock)
	mux.HandleFunc("POST /0key/api/vault/change-password", s.handleVaultChangePassword)
	mux.HandleFunc("POST /0key/api/vault/kdf", s.handleVaultChangeKDF)
	mux.HandleFunc("GET /0key/api/extension/status", s.handleExtensionStatus)
	mux.HandleFunc("POST /0key/api/extension/install-host", s.handleExtensionInstallHost)
	mux.HandleFunc("POST /0key/api/extension/uninstall-host", s.handleExtensionUninstallHost)
	mux.HandleFunc("POST /0key/api/extension/notify", s.handleExtensionNotify)
	mux.HandleFunc("OPTIONS /0key/api/extension/bridge/{action}", s.handleExtensionBridgeCORS)
	mux.HandleFunc("POST /0key/api/extension/bridge/ping", s.handleExtensionBridgePing)
	mux.HandleFunc("POST /0key/api/extension/bridge/import", s.handleExtensionBridgeImport)
	mux.HandleFunc("POST /0key/api/extension/bridge/import-batch", s.handleExtensionBridgeImportBatch)
	mux.HandleFunc("POST /0key/api/app/hide", s.handleAppHide)
	mux.HandleFunc("POST /0key/api/app/quit", s.handleAppQuit)

	return mux
}

// RequestQuit marks a pending quit prompt for desktop polling and broadcasts
// a quit_requested SSE event to connected UI clients.
func (s *Server) RequestQuit() {
	s.pendingQuit.Store(true)
	s.broadcast("quit_requested", map[string]bool{"ok": true})
}

// NotifyStateChanged bumps the state version for desktop polling and broadcasts
// a state_changed SSE event without re-triggering the desktop host's OnStateChanged hook.
func (s *Server) NotifyStateChanged() {
	s.stateVersion.Add(1)
	s.broadcastOnly("state_changed", map[string]bool{"ok": true})
}

func (s *Server) handleAppPoll(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"quit_requested": s.pendingQuit.Swap(false),
		"state_version":  s.stateVersion.Load(),
	})
}

func (s *Server) handleAppHide(w http.ResponseWriter, _ *http.Request) {
	s.host.HideToTray()
	writeJSON(w, http.StatusOK, map[string]bool{"hidden": true})
}

func (s *Server) handleAppQuit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Restore bool `json:"restore"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	var restored []string
	if body.Restore {
		s.mu.Lock()
		if d, err := s.store.Load(); err == nil {
			restored, _ = apply.RestoreAllManagedForQuit(s.store, d)
		}
		s.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, map[string]any{"quitting": true, "restored": restored})
	// Trigger actual quit asynchronously so the HTTP response flushes cleanly.
	go func() {
		time.Sleep(50 * time.Millisecond)
		s.host.ConfirmQuit()
	}()
}

func (s *Server) broadcast(evType string, data any) {
	s.broadcastOnly(evType, data)
	if evType == "state_changed" || evType == "imported" {
		go s.host.OnStateChanged()
	}
}

func (s *Server) broadcastOnly(evType string, data any) {
	s.evMu.Lock()
	subs := make([]chan sseEvent, 0, len(s.evSubs))
	for _, ch := range s.evSubs {
		subs = append(subs, ch)
	}
	s.evMu.Unlock()
	ev := sseEvent{Type: evType, Data: data}
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Server) requireKeyAccess(w http.ResponseWriter) bool {
	if s.allowKeyAccess {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error": "WebUI does not allow reading or writing keys by default. Restart WebUI with `0key web --allow-key-access` to enable key access (only on a trusted network).",
		"code":  "key_access_disabled",
		"hint":  "0key web --allow-key-access",
	})
	return false
}

func (s *Server) handleVaultStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.store.VaultStatus())
}

func (s *Server) handleVaultSetup(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	var body struct {
		Password string `json:"password"`
		KDF      string `json:"kdf"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.SetupVaultWithKDF(body.Password, body.KDF); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrVaultAlreadyInitialized) {
			status = http.StatusConflict
		}
		writeErr(w, status, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "vault"})
	writeJSON(w, http.StatusOK, s.store.VaultStatus())
}

func (s *Server) handleVaultUnlock(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.UnlockVault(body.Password); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrInvalidMasterPassword) {
			status = http.StatusUnauthorized
		}
		writeErr(w, status, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "vault"})
	writeJSON(w, http.StatusOK, s.store.VaultStatus())
}

func (s *Server) handleVaultLock(w http.ResponseWriter, _ *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	s.mu.Lock()
	s.store.LockVault()
	s.mu.Unlock()
	s.broadcast("state_changed", map[string]string{"scope": "vault"})
	writeJSON(w, http.StatusOK, s.store.VaultStatus())
}

func (s *Server) handleVaultChangePassword(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.ChangeMasterPassword(body.CurrentPassword, body.NewPassword); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrInvalidMasterPassword) {
			status = http.StatusUnauthorized
		}
		writeErr(w, status, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "vault"})
	writeJSON(w, http.StatusOK, s.store.VaultStatus())
}

func (s *Server) handleVaultChangeKDF(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		KDF             string `json:"kdf"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.ChangeKDF(body.CurrentPassword, body.KDF); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrInvalidMasterPassword) {
			status = http.StatusUnauthorized
		}
		writeErr(w, status, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "vault"})
	writeJSON(w, http.StatusOK, s.store.VaultStatus())
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	port := d.GatewayPort
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	var health *gateway.HealthInfo
	running := false
	if s.gw != nil {
		running = true
		health = &gateway.HealthInfo{
			OK:        true,
			PID:       os.Getpid(),
			Port:      s.gw.Port(),
			StartedAt: s.gw.StartedAt(),
			UptimeSec: int64(time.Since(s.gw.StartedAt()).Seconds()),
			Stats:     s.gw.Activity().Stats(),
		}
	} else if h, err := gateway.CheckHealth(port); err == nil {
		running = true
		health = h
	}

	var catalogSyncedAt string
	if fi, err := os.Stat(s.store.CatalogPath()); err == nil {
		catalogSyncedAt = fi.ModTime().UTC().Format(time.RFC3339)
	}

	appearance := d.Appearance
	if appearance != "light" && appearance != "dark" {
		appearance = "auto"
	}
	language := normalizeLanguage(d.Language)

	homeDir, _ := os.UserHomeDir()
	writeJSON(w, http.StatusOK, map[string]any{
		"home_dir": homeDir,
		"app": map[string]any{
			"version":    AppVersion,
			"os":         runtime.GOOS,
			"arch":       runtime.GOARCH,
			"config_dir": s.store.Dir,
			"backup_dir": s.store.BackupBaseDir(),
		},
		"gateway": map[string]any{
			"running": running,
			"port":    port,
			"health":  health,
		},
		"settings": map[string]any{
			"gateway_port":        port,
			"gateway_disabled":    d.GatewayDisabled,
			"show_gateway_page":   d.ShowGatewayPage,
			"lite_mode_idle_mins": d.LiteModeIdleMins,
			"appearance":                appearance,
			"language":                  language,
			"proxy_enabled":             d.ProxyEnabled,
			"proxy_url":                 d.ProxyURL,
			"proxy_username":            d.ProxyUsername,
			"proxy_has_password":        d.ProxyPasswordRef != "",
			"system_proxy_prompt_muted": d.SystemProxyPromptMuted,
			"system_proxy":              netproxy.DetectSystemProxy(),
			"launch_at_login":           d.LaunchAtLogin || autostart.IsEnabled(),
			"catalog_synced_at":         catalogSyncedAt,
		},
		"capabilities": map[string]any{
			"is_desktop":       s.host.IsDesktop(),
			"allow_key_access": s.allowKeyAccess,
			"owns_gateway":     s.gw != nil,
		},
		"vault": s.store.VaultStatus(),
	})
}

func normalizeLanguage(raw string) string {
	switch strings.TrimSpace(raw) {
	case "en", "zh-CN", "zh-TW", "de", "ja", "ko", "ru", "tr":
		return strings.TrimSpace(raw)
	default:
		return "auto"
	}
}

func (s *Server) handleDetectSystemProxy(w http.ResponseWriter, _ *http.Request) {
	info := netproxy.DetectSystemProxy()
	if info == nil {
		writeJSON(w, http.StatusOK, map[string]any{"detected": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"detected": true,
		"url":      info.URL,
		"username": info.Username,
		"source":   info.Source,
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GatewayPort            *int    `json:"gateway_port"`
		GatewayDisabled        *bool   `json:"gateway_disabled"`
		ShowGatewayPage        *bool   `json:"show_gateway_page"`
		LiteModeIdleMins       *int    `json:"lite_mode_idle_mins"`
		Appearance             *string `json:"appearance"`
		Language               *string `json:"language"`
		ProxyEnabled           *bool   `json:"proxy_enabled"`
		ProxyURL               *string `json:"proxy_url"`
		ProxyUsername          *string `json:"proxy_username"`
		ProxyPassword          *string `json:"proxy_password"`
		SystemProxyPromptMuted *bool   `json:"system_proxy_prompt_muted"`
		LaunchAtLogin          *bool   `json:"launch_at_login"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	oldPort := d.GatewayPort
	if oldPort <= 0 {
		oldPort = store.DefaultGatewayPort
	}
	portChanged := false
	if body.GatewayPort != nil && *body.GatewayPort > 0 && *body.GatewayPort <= 65535 {
		if *body.GatewayPort != oldPort {
			d.GatewayPort = *body.GatewayPort
			portChanged = true
		}
	}
	if body.GatewayDisabled != nil {
		d.GatewayDisabled = *body.GatewayDisabled
	}
	if body.ShowGatewayPage != nil {
		d.ShowGatewayPage = *body.ShowGatewayPage
	}
	if body.LiteModeIdleMins != nil && *body.LiteModeIdleMins >= 0 && *body.LiteModeIdleMins <= 1440 {
		d.LiteModeIdleMins = *body.LiteModeIdleMins
	}
	if body.Appearance != nil {
		switch strings.ToLower(strings.TrimSpace(*body.Appearance)) {
		case "light", "dark":
			d.Appearance = strings.ToLower(strings.TrimSpace(*body.Appearance))
		default:
			d.Appearance = "auto"
		}
	}
	if body.Language != nil {
		d.Language = normalizeLanguage(*body.Language)
	}
	if body.ProxyEnabled != nil {
		d.ProxyEnabled = *body.ProxyEnabled
	}
	if body.ProxyURL != nil {
		cleanProxy, err := netproxy.ValidateProxyURL(*body.ProxyURL)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		d.ProxyURL = cleanProxy
		if cleanProxy == "" {
			d.ProxyEnabled = false
		}
	}
	if body.ProxyUsername != nil {
		d.ProxyUsername = strings.TrimSpace(*body.ProxyUsername)
	}
	if body.ProxyPassword != nil {
		pw := *body.ProxyPassword
		if pw == "" {
			if d.ProxyPasswordRef != "" {
				_ = s.store.DeleteSecret(d.ProxyPasswordRef)
				d.ProxyPasswordRef = ""
			}
		} else {
			ref := "proxy:password"
			if err := s.store.SetSecret(ref, pw); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			d.ProxyPasswordRef = ref
		}
	}
	if body.SystemProxyPromptMuted != nil {
		d.SystemProxyPromptMuted = *body.SystemProxyPromptMuted
	}
	if body.LaunchAtLogin != nil {
		if err := autostart.SetEnabled(*body.LaunchAtLogin); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		d.LaunchAtLogin = *body.LaunchAtLogin
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var restartErr string
	if portChanged && !d.GatewayDisabled {
		if err := gateway.RestartRunning(s.store, s.gw, oldPort, d.GatewayPort); err != nil {
			restartErr = err.Error()
		}
		for i := range d.Agents {
			a := &d.Agents[i]
			if a.Managed && !a.Hidden && a.ConfigPath != "" {
				_, _ = apply.Apply(s.store, d, a, apply.Options{
					GatewayPort: d.GatewayPort,
					Summary:     fmt.Sprintf("Updated gateway port to %d", d.GatewayPort),
				})
			}
		}
	}
	s.broadcast("state_changed", map[string]string{"scope": "settings"})
	appearance := d.Appearance
	if appearance != "light" && appearance != "dark" {
		appearance = "auto"
	}
	resp := map[string]any{
		"gateway_port":        d.GatewayPort,
		"gateway_disabled":    d.GatewayDisabled,
		"show_gateway_page":   d.ShowGatewayPage,
		"lite_mode_idle_mins": d.LiteModeIdleMins,
		"appearance":                appearance,
		"language":                  normalizeLanguage(d.Language),
		"proxy_enabled":             d.ProxyEnabled,
		"proxy_url":                 d.ProxyURL,
		"proxy_username":            d.ProxyUsername,
		"proxy_has_password":        d.ProxyPasswordRef != "",
		"system_proxy_prompt_muted": d.SystemProxyPromptMuted,
		"launch_at_login":           d.LaunchAtLogin,
	}
	if restartErr != "" {
		resp["restart_error"] = restartErr
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListProviders(w http.ResponseWriter, _ *http.Request) {
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": d.Providers})
}

func (s *Server) handleAddProvider(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rawURL := strings.TrimSpace(body.URL)
	if rawURL == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("provider URL is required"))
		return
	}

	lower := strings.ToLower(rawURL)
	wasHTTP := strings.HasPrefix(lower, "http://")
	hadScheme := wasHTTP || strings.HasPrefix(lower, "https://")

	httpsURL := rawURL
	if wasHTTP {
		httpsURL = "https://" + rawURL[len("http://"):]
	} else if !hadScheme {
		httpsURL = "https://" + rawURL
	}

	parsed, err := url.Parse(httpsURL)
	if err != nil || parsed.Hostname() == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid provider URL %q", rawURL))
		return
	}

	// Always verify HTTPS reachability before allowing provider creation.
	if !s.probeHTTPS(r.Context(), httpsURL) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": fmt.Sprintf("Only reachable HTTPS providers are supported. Cannot reach %s.", httpsURL),
			"code":  "https_required",
		})
		return
	}
	upgradedToHTTPS := wasHTTP

	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = strings.ToLower(parsed.Hostname())
		if d.FindProvider(name) != nil {
			base := name
			for i := 2; d.FindProvider(name) != nil; i++ {
				name = fmt.Sprintf("%s-%d", base, i)
			}
		}
	}

	if err := d.AddProvider(name, httpsURL); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p := d.FindProvider(name)
	if p != nil {
		if fav := fetchFaviconDataURL(r.Context(), httpsURL); fav != "" {
			p.Icon = &store.ProviderIcon{DataURL: fav}
		}
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusCreated, map[string]any{
		"provider":          p,
		"upgraded_to_https": upgradedToHTTPS,
	})
}

var faviconLinkRe = regexp.MustCompile(`(?i)<link[^>]+rel=["'][^"']*icon[^"']*["'][^>]*>`)
var hrefAttrRe = regexp.MustCompile(`(?i)href=["']([^"']+)["']`)

const faviconUserAgent = "Mozilla/5.0 (compatible; 0key/1.0)"

func fetchImageDataURL(ctx context.Context, imgURL string) string {
	trimmed := strings.TrimSpace(imgURL)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "data:image/") {
		if len(trimmed) <= 256*1024 {
			return trimmed
		}
		return ""
	}
	fctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	client := netproxy.NewClient(6 * time.Second)
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, trimmed, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", faviconUserAgent)
	req.Header.Set("Accept", "image/*,*/*;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024+1))
	if err != nil || len(data) == 0 || len(data) > 256*1024 {
		return ""
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if ct == "" || ct == "application/octet-stream" || ct == "text/plain" {
		ct = http.DetectContentType(data)
		if strings.Contains(strings.ToLower(string(data[:min(256, len(data))])), "<svg") {
			ct = "image/svg+xml"
		}
	}
	if !strings.HasPrefix(ct, "image/") {
		return ""
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func fetchFaviconDataURL(ctx context.Context, rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	origin := u.Scheme + "://" + u.Host
	originURL, err := url.Parse(origin + "/")
	if err != nil {
		return ""
	}
	fctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	client := netproxy.NewClient(6 * time.Second)

	// 1. Try parsing <link rel="icon" href="..."> from homepage HTML first.
	if req, err := http.NewRequestWithContext(fctx, http.MethodGet, origin+"/", nil); err == nil {
		req.Header.Set("User-Agent", faviconUserAgent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		if resp, err := client.Do(req); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
			resp.Body.Close()
			for _, tag := range faviconLinkRe.FindAllString(string(body), 5) {
				if m := hrefAttrRe.FindStringSubmatch(tag); len(m) == 2 {
					href := strings.TrimSpace(m[1])
					if strings.HasPrefix(strings.ToLower(href), "data:image/") {
						if dataURL := fetchImageDataURL(fctx, href); dataURL != "" {
							return dataURL
						}
						continue
					}
					if ref, err := url.Parse(href); err == nil {
						resolved := originURL.ResolveReference(ref).String()
						if dataURL := fetchImageDataURL(fctx, resolved); dataURL != "" {
							return dataURL
						}
					}
				}
			}
		}
	}

	// 2. Fallback to standard favicon paths.
	for _, path := range []string{"/favicon.svg", "/favicon.png", "/favicon.ico"} {
		if dataURL := fetchImageDataURL(fctx, origin+path); dataURL != "" {
			return dataURL
		}
	}
	return ""
}

func defaultProbeHTTPS(ctx context.Context, rawURL string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := netproxy.NewClient(5 * time.Second)
	req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		// Retry with GET in case HEAD is rejected at transport/proxy layer.
		req2, err2 := http.NewRequestWithContext(probeCtx, http.MethodGet, rawURL, nil)
		if err2 != nil {
			return false
		}
		resp, err = client.Do(req2)
		if err != nil {
			return false
		}
	}
	resp.Body.Close()
	return true
}

func (s *Server) handleSyncCatalog(w http.ResponseWriter, r *http.Request) {
	cat, err := catalog.Sync(r.Context(), s.store.CatalogPath(), catalog.Options{})
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("sync models.dev failed: %w", err))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	updated := 0
	for pi := range d.Providers {
		for ki := range d.Providers[pi].Keys {
			for mi := range d.Providers[pi].Keys[ki].Models {
				if provider.ApplyCatalogMetadata(&d.Providers[pi].Keys[ki].Models[mi], cat) {
					updated++
				}
			}
		}
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, map[string]any{
		"catalog_size":   cat.Size(),
		"updated_models": updated,
		"synced_at":      time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleReorderProviders(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	d.ReorderProviders(body.IDs)
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, map[string]any{"providers": d.Providers})
}

func (s *Server) handleReorderKeys(w http.ResponseWriter, r *http.Request) {
	provID := r.PathValue("id")
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p := findProviderAny(d, provID)
	if p == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("provider %q not found", provID))
		return
	}
	p.ReorderKeys(body.IDs)
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, map[string]any{"keys": p.Keys})
}

func (s *Server) handleReorderAgents(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	d.ReorderAgents(body.IDs)
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "agents"})
	writeJSON(w, http.StatusOK, map[string]any{"agents": d.Agents})
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Name         *string             `json:"name"`
		Disabled     *bool               `json:"disabled"`
		Icon         *store.ProviderIcon `json:"icon"`
		ClearIcon    bool                `json:"clear_icon"`
		FetchFavicon bool                `json:"fetch_favicon"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p := findProviderAny(d, id)
	if p == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("provider %q not found", id))
		return
	}
	if body.Disabled != nil && *body.Disabled {
		keyIDs := map[string]bool{}
		for _, k := range p.Keys {
			keyIDs[k.ID] = true
		}
		var usedBy []string
		for _, a := range d.Agents {
			if a.DefaultModel != nil && keyIDs[a.DefaultModel.KeyID] {
				usedBy = append(usedBy, a.Ref())
			}
		}
		if len(usedBy) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       fmt.Sprintf("Cannot disable provider %q because it is used as the default model for %s. Switch to another model first.", p.Name, strings.Join(usedBy, ", ")),
				"code":        "model_in_use",
				"target_type": "provider",
				"target_name": p.Name,
				"agents":      usedBy,
			})
			return
		}
	}
	if body.Name != nil {
		if err := d.RenameProvider(p.ID, strings.TrimSpace(*body.Name)); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if body.Disabled != nil {
		p.Disabled = *body.Disabled
	}
	if body.FetchFavicon {
		if fav := fetchFaviconDataURL(r.Context(), p.URL); fav != "" {
			p.Icon = &store.ProviderIcon{DataURL: fav}
		} else {
			writeErr(w, http.StatusBadGateway, fmt.Errorf("could not fetch favicon from %s", p.URL))
			return
		}
	} else if body.ClearIcon {
		p.Icon = nil
	} else if body.Icon != nil {
		if len(body.Icon.DataURL) > 512*1024 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("icon image is too large (max 384KB)"))
			return
		}
		p.Icon = body.Icon
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleUpdateKey(w http.ResponseWriter, r *http.Request) {
	keyID := r.PathValue("keyId")
	var body struct {
		Name     *string `json:"name"`
		Group    *string `json:"group"`
		Disabled *bool   `json:"disabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_, existingKey := d.FindKeyByID(keyID)
	if existingKey == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	if body.Disabled != nil && *body.Disabled {
		var usedBy []string
		for _, a := range d.Agents {
			if a.DefaultModel != nil && a.DefaultModel.KeyID == existingKey.ID {
				usedBy = append(usedBy, a.Ref())
			}
		}
		if len(usedBy) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       fmt.Sprintf("Cannot disable key %q because it is used as the default model for %s. Switch to another model first.", existingKey.Name, strings.Join(usedBy, ", ")),
				"code":        "model_in_use",
				"target_type": "key",
				"target_name": existingKey.Name,
				"agents":      usedBy,
			})
			return
		}
	}
	k, err := d.UpdateKey(keyID, body.Name, body.Group)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.Disabled != nil {
		k.Disabled = *body.Disabled
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, k)
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p := findProviderAny(d, id)
	if p == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("provider %q not found", id))
		return
	}
	refs, err := d.RemoveProvider(p.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	for _, ref := range refs {
		_ = s.store.DeleteSecret(ref)
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleSyncProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p := findProviderAny(d, id)
	if p == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("provider %q not found", id))
		return
	}
	cat, _ := catalog.EnsureFresh(r.Context(), s.store.CatalogPath(), catalog.Options{})
	client := provider.NewClient()
	type keyResult struct {
		KeyID   string `json:"key_id"`
		KeyName string `json:"key_name"`
		Status  int    `json:"status"`
		Models  int    `json:"models"`
		Error   string `json:"error,omitempty"`
	}
	var results []keyResult
	for i := range p.Keys {
		k := &p.Keys[i]
		secret, err := s.store.GetSecret(k.SecretRef)
		if err != nil {
			results = append(results, keyResult{KeyID: k.ID, KeyName: k.Name, Error: err.Error()})
			continue
		}
		res, err := client.FetchModels(r.Context(), p.URL, secret)
		if err != nil {
			results = append(results, keyResult{KeyID: k.ID, KeyName: k.Name, Status: res.StatusCode, Error: err.Error()})
			continue
		}
		k.Models = provider.MergeModels(k.Models, res.Models, cat)
		results = append(results, keyResult{KeyID: k.ID, KeyName: k.Name, Status: res.StatusCode, Models: len(k.Models)})
	}
	p.IsNew = false
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, map[string]any{"provider": p, "results": results})
}

func (s *Server) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p := findProviderAny(d, id)
	if p == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("provider %q not found", id))
		return
	}
	client := provider.NewClient()
	type testRes struct {
		KeyID   string `json:"key_id"`
		KeyName string `json:"key_name"`
		OK      bool   `json:"ok"`
		Status  int    `json:"status"`
		Error   string `json:"error,omitempty"`
	}
	var out []testRes
	for _, k := range p.Keys {
		secret, err := s.store.GetSecret(k.SecretRef)
		if err != nil {
			out = append(out, testRes{KeyID: k.ID, KeyName: k.Name, Error: err.Error()})
			continue
		}
		res, err := client.FetchModels(r.Context(), p.URL, secret)
		if err != nil {
			out = append(out, testRes{KeyID: k.ID, KeyName: k.Name, Status: res.StatusCode, Error: err.Error()})
			continue
		}
		out = append(out, testRes{KeyID: k.ID, KeyName: k.Name, OK: true, Status: res.StatusCode})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

// ImportPayload supports both browser extension payloads and New API clipboard JSON.
type ImportPayload struct {
	Type    string `json:"_type,omitempty"`
	Text    string `json:"text,omitempty"`
	URL     string `json:"url"`
	SiteURL string `json:"site_url,omitempty"`
	IconURL string `json:"icon_url,omitempty"`
	Key     string `json:"key"`
	Name    string `json:"name,omitempty"`
	KeyName string `json:"key_name,omitempty"`
	Group   string `json:"group,omitempty"`
	SyncNow *bool  `json:"sync,omitempty"`
}

// ImportResult summarizes a provider/key import and merge operation.
type ImportResult struct {
	Provider       *store.Provider `json:"provider"`
	Key            *store.Key      `json:"key"`
	ProviderMerged bool            `json:"provider_merged"`
	KeyMerged      bool            `json:"key_merged"`
	ModelsAdded    int             `json:"models_added"`
	ModelsTotal    int             `json:"models_total"`
}

// ParseImportText extracts an ImportPayload from raw clipboard or pasted text.
// It accepts either pure JSON or text containing a JSON object with url and key.
func ParseImportText(raw string) (ImportPayload, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ImportPayload{}, fmt.Errorf("import text is empty")
	}
	var payload ImportPayload
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		start := strings.IndexByte(trimmed, '{')
		end := strings.LastIndexByte(trimmed, '}')
		if start < 0 || end <= start {
			return ImportPayload{}, fmt.Errorf("no valid import JSON found (expected JSON with \"url\" and \"key\")")
		}
		if err2 := json.Unmarshal([]byte(trimmed[start:end+1]), &payload); err2 != nil {
			return ImportPayload{}, fmt.Errorf("invalid import JSON: %w", err2)
		}
	}
	payload.URL = strings.TrimSpace(payload.URL)
	payload.Key = strings.TrimSpace(payload.Key)
	if payload.URL == "" || payload.Key == "" {
		return ImportPayload{}, fmt.Errorf("import JSON must include both \"url\" and \"key\"")
	}
	return payload, nil
}

// ImportKey imports a provider + key into store after verifying reachability and key validity.
func ImportKey(ctx context.Context, st *store.Store, payload ImportPayload) (*store.Provider, *store.Key, error) {
	res, err := ImportKeyWithResult(ctx, st, payload)
	if err != nil {
		return nil, nil, err
	}
	return res.Provider, res.Key, nil
}

// ImportKeyWithResult imports (or merges when already present) a provider, key, and all fetched models.
func ImportKeyWithResult(ctx context.Context, st *store.Store, payload ImportPayload) (*ImportResult, error) {
	if strings.TrimSpace(payload.Text) != "" && (strings.TrimSpace(payload.URL) == "" || strings.TrimSpace(payload.Key) == "") {
		parsed, err := ParseImportText(payload.Text)
		if err != nil {
			return nil, err
		}
		if payload.Name != "" {
			parsed.Name = payload.Name
		}
		if payload.KeyName != "" {
			parsed.KeyName = payload.KeyName
		}
		if payload.Group != "" {
			parsed.Group = payload.Group
		}
		payload = parsed
	}
	baseURL, _, err := provider.ValidateProviderURL(ctx, payload.URL)
	if err != nil {
		return nil, err
	}
	secret := strings.TrimSpace(payload.Key)
	if secret == "" {
		return nil, fmt.Errorf("both url and key are required")
	}
	cat, _ := catalog.EnsureFresh(ctx, st.CatalogPath(), catalog.Options{})
	client := provider.NewClient()
	fetchRes, err := client.FetchModels(ctx, baseURL, secret)
	if err != nil {
		if fetchRes.StatusCode > 0 {
			return nil, fmt.Errorf("key verification failed (HTTP %d): %w", fetchRes.StatusCode, err)
		}
		return nil, fmt.Errorf("key verification failed: %w", err)
	}
	d, err := st.Load()
	if err != nil {
		return nil, err
	}

	// Reuse existing provider with matching normalized URL if present.
	var p *store.Provider
	providerMerged := false
	for i := range d.Providers {
		if strings.EqualFold(d.Providers[i].URL, baseURL) {
			p = &d.Providers[i]
			providerMerged = true
			break
		}
	}
	if p == nil {
		provName := sanitizeImportName(payload.Name)
		if provName == "" {
			provName = deriveProviderName(baseURL)
		}
		if d.FindProvider(provName) != nil {
			provName = fmt.Sprintf("%s-%d", provName, time.Now().Unix()%1000)
		}
		if err := d.AddProvider(provName, baseURL); err != nil {
			return nil, err
		}
		p = d.FindProvider(provName)
		p.IsNew = true
	}
	if p != nil && p.Icon == nil {
		var fav string
		if strings.TrimSpace(payload.IconURL) != "" {
			fav = fetchImageDataURL(ctx, payload.IconURL)
		}
		if fav == "" && strings.TrimSpace(payload.SiteURL) != "" && !strings.EqualFold(strings.TrimSpace(payload.SiteURL), baseURL) {
			fav = fetchFaviconDataURL(ctx, payload.SiteURL)
		}
		if fav == "" {
			fav = fetchFaviconDataURL(ctx, baseURL)
		}
		if fav != "" {
			p.Icon = &store.ProviderIcon{DataURL: fav}
		}
	}

	// Reuse existing key on this provider if the exact same secret already exists.
	var k *store.Key
	keyMerged := false
	for i := range p.Keys {
		if existingSecret, secErr := st.GetSecret(p.Keys[i].SecretRef); secErr == nil && existingSecret == secret {
			k = &p.Keys[i]
			keyMerged = true
			break
		}
	}
	if k == nil {
		keyName := sanitizeImportName(payload.KeyName)
		if keyName == "" {
			if g := sanitizeImportName(payload.Group); g != "" {
				keyName = g
			} else {
				keyName = fmt.Sprintf("key-%d", len(p.Keys)+1)
			}
		}
		if p.FindKey(keyName) != nil {
			keyName = fmt.Sprintf("%s-%d", keyName, len(p.Keys)+1)
		}

		ref, err := d.AddKey(p.Name, keyName, strings.TrimSpace(payload.Group), secret)
		if err != nil {
			return nil, err
		}
		if err := st.SetSecret(ref, secret); err != nil {
			return nil, err
		}
		k = p.FindKey(keyName)
	} else if k.Group == "" && strings.TrimSpace(payload.Group) != "" {
		k.Group = strings.TrimSpace(payload.Group)
	}

	prevModels := len(k.Models)
	k.Models = provider.MergeModels(k.Models, fetchRes.Models, cat)
	addedModels := len(k.Models) - prevModels
	if addedModels < 0 {
		addedModels = 0
	}

	if err := st.Save(d); err != nil {
		return nil, err
	}
	return &ImportResult{
		Provider:       p,
		Key:            k,
		ProviderMerged: providerMerged,
		KeyMerged:      keyMerged,
		ModelsAdded:    addedModels,
		ModelsTotal:    len(k.Models),
	}, nil
}

var importNameBadCharsRe = regexp.MustCompile(`[\s/\\]+`)

// sanitizeImportName normalizes an imported provider or key name so it satisfies
// store.checkName (no spaces, tabs, newlines, or '/'), replacing invalid runs with '_'.
func sanitizeImportName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = importNameBadCharsRe.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	return s
}

func deriveProviderName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err == nil && u.Hostname() != "" {
		host := strings.ToLower(u.Hostname())
		host = strings.TrimPrefix(host, "api.")
		host = strings.TrimPrefix(host, "www.")
		return strings.ReplaceAll(host, ".", "-")
	}
	return "provider"
}

func (s *Server) handleImportProvider(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	var body ImportPayload
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := ImportKeyWithResult(r.Context(), s.store, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.host.Notify("0key", fmt.Sprintf("Imported %s/%s (%d models)", res.Provider.Name, res.Key.Name, res.ModelsTotal))
	s.broadcast("imported", map[string]any{"provider": res.Provider.Name, "key": res.Key.Name, "models": res.ModelsTotal})
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleAddKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	provID := r.PathValue("id")
	var body struct {
		Name   string `json:"name"`
		Group  string `json:"group"`
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p := findProviderAny(d, provID)
	if p == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("provider %q not found", provID))
		return
	}

	// Verify key works by fetching /v1/models BEFORE saving.
	cat, _ := catalog.EnsureFresh(r.Context(), s.store.CatalogPath(), catalog.Options{})
	models, err := s.verifyKey(r.Context(), p.URL, body.Secret, cat)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": err.Error(),
			"code":  "key_verification_failed",
		})
		return
	}

	ref, err := d.AddKey(p.Name, body.Name, body.Group, body.Secret)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.SetSecret(ref, body.Secret); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	k := p.FindKey(body.Name)
	if k != nil {
		k.Models = models
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusCreated, map[string]any{
		"key": k,
	})
}

func (s *Server) handleSyncKey(w http.ResponseWriter, r *http.Request) {
	keyID := r.PathValue("keyId")
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p, k := d.FindKeyByID(keyID)
	if p == nil || k == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	secret, err := s.store.GetSecret(k.SecretRef)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cat, _ := catalog.EnsureFresh(r.Context(), s.store.CatalogPath(), catalog.Options{})
	client := provider.NewClient()
	res, err := client.FetchModels(r.Context(), p.URL, secret)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	k.Models = provider.MergeModels(k.Models, res.Models, cat)
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, map[string]any{"key": k, "models": len(k.Models)})
}

func (s *Server) handleTestModel(w http.ResponseWriter, r *http.Request) {
	keyID := r.PathValue("keyId")
	var body struct {
		ModelID  string         `json:"model_id"`
		Protocol store.Protocol `json:"protocol"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p, k := d.FindKeyByID(keyID)
	if p == nil || k == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	var mod *store.Model
	for i := range k.Models {
		if k.Models[i].ID == body.ModelID {
			mod = &k.Models[i]
			break
		}
	}
	if mod == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("model %q not found", body.ModelID))
		return
	}
	secret, err := s.store.GetSecret(k.SecretRef)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	proto := body.Protocol
	if proto == "" {
		proto = mod.PrimaryProtocol()
	}
	if proto == "" {
		proto = store.ProtoChat
	}
	client := provider.NewClient()
	res := client.ProbeProtocol(r.Context(), p.URL, secret, mod.ID, proto)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          res.OK,
		"protocol":    res.Protocol,
		"status_code": res.StatusCode,
		"latency_ms":  res.Latency.Milliseconds(),
		"error":       res.Error,
	})
}

func (s *Server) handleUpdateModelMeta(w http.ResponseWriter, r *http.Request) {
	keyID := r.PathValue("keyId")
	var body struct {
		ModelID       string           `json:"model_id"`
		ContextWindow *int             `json:"context_window"`
		MaxTokens     *int             `json:"max_tokens"`
		Reasoning     *bool            `json:"reasoning"`
		Input         []string         `json:"input"`
		Protocols     []store.Protocol `json:"protocols"`
		ResetFields   []string         `json:"reset_fields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_, k := d.FindKeyByID(keyID)
	if k == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	var mod *store.Model
	for i := range k.Models {
		if k.Models[i].ID == body.ModelID {
			mod = &k.Models[i]
			break
		}
	}
	if mod == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("model %q not found", body.ModelID))
		return
	}

	if body.ContextWindow != nil {
		mod.ContextWindow = *body.ContextWindow
		mod.SetUserOverride(store.FieldContextWindow, true)
	}
	if body.MaxTokens != nil {
		mod.MaxTokens = *body.MaxTokens
		mod.SetUserOverride(store.FieldMaxTokens, true)
	}
	if body.Reasoning != nil {
		mod.Reasoning = *body.Reasoning
		mod.SetUserOverride(store.FieldReasoning, true)
	}
	if body.Input != nil {
		mod.Input = body.Input
		mod.SetUserOverride(store.FieldInput, true)
	}
	if len(body.Protocols) > 0 {
		if err := k.SetModelProtocols(mod.ID, body.Protocols); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if len(body.ResetFields) > 0 {
		for _, f := range body.ResetFields {
			mod.SetUserOverride(f, false)
		}
		if cat, err := catalog.LoadFile(s.store.CatalogPath()); err == nil {
			provider.ApplyCatalogMetadata(mod, cat)
		}
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, mod)
}

func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	provID := r.PathValue("id")
	keyID := r.PathValue("keyId")
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	p := findProviderAny(d, provID)
	if p == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("provider %q not found", provID))
		return
	}
	k := p.FindKeyByID(keyID)
	if k == nil {
		k = p.FindKey(keyID)
	}
	if k == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	ref, err := d.RemoveKey(p.Name, k.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	_ = s.store.DeleteSecret(ref)
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": keyID})
}

func (s *Server) handleGetKeySecret(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	keyID := r.PathValue("keyId")
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_, k := d.FindKeyByID(keyID)
	if k == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	secret, err := s.store.GetSecret(k.SecretRef)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret})
}

func (s *Server) handleUpdateKeySecret(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	keyID := r.PathValue("keyId")
	var body struct {
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	body.Secret = strings.TrimSpace(body.Secret)
	if body.Secret == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("secret must not be empty"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_, k := d.FindKeyByID(keyID)
	if k == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	if err := s.store.SetSecret(k.SecretRef, body.Secret); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	last4 := body.Secret
	if len(last4) > 4 {
		last4 = last4[len(last4)-4:]
	}
	k.Last4 = last4
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, k)
}

func (s *Server) handleUpdateKeyModels(w http.ResponseWriter, r *http.Request) {
	keyID := r.PathValue("keyId")
	var body struct {
		Enable    []string                    `json:"enable"`
		Disable   []string                    `json:"disable"`
		Protocols map[string][]store.Protocol `json:"protocols"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_, k := d.FindKeyByID(keyID)
	if k == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not found", keyID))
		return
	}
	if len(body.Disable) > 0 {
		for _, mid := range body.Disable {
			var usedBy []string
			for _, a := range d.Agents {
				if a.DefaultModel != nil && a.DefaultModel.KeyID == k.ID && a.DefaultModel.ModelID == mid {
					usedBy = append(usedBy, a.Ref())
				}
			}
			if len(usedBy) > 0 {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":       fmt.Sprintf("Cannot disable %q because it is the default model for %s. Switch to another model first.", mid, strings.Join(usedBy, ", ")),
					"code":        "model_in_use",
					"target_type": "model",
					"target_name": mid,
					"agents":      usedBy,
				})
				return
			}
		}
	}
	if err := k.SetModelsEnabled(body.Enable, true); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := k.SetModelsEnabled(body.Disable, false); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	for mid, protos := range body.Protocols {
		if err := k.SetModelProtocols(mid, protos); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
	writeJSON(w, http.StatusOK, k)
}

func (s *Server) handleListAgents(w http.ResponseWriter, _ *http.Request) {
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type agentView struct {
		store.AgentConfig
		ConfigPathDisplay   string           `json:"config_path_display,omitempty"`
		ConfigDir           string           `json:"config_dir,omitempty"`
		DefaultModelDisplay string           `json:"default_model_display,omitempty"`
		DefaultModelGroup   string           `json:"default_model_group,omitempty"`
		AllowedProtocols    []store.Protocol `json:"allowed_protocols"`
		GatewayKeyMasked    string           `json:"gateway_key_masked,omitempty"`
		IssuesCount         int              `json:"issues_count"`
		CanDelete           bool             `json:"can_delete"`
	}
	homeDir, _ := os.UserHomeDir()
	gwOnline := s.gw != nil
	if !gwOnline {
		port := d.GatewayPort
		if port <= 0 {
			port = store.DefaultGatewayPort
		}
		_, err := gateway.CheckHealth(port)
		gwOnline = err == nil
	}
	views := make([]agentView, 0, len(d.Agents))
	for i := range d.Agents {
		a := d.Agents[i]
		def := ""
		defGroup := ""
		if a.DefaultModel != nil {
			def = d.FormatModelRef(*a.DefaultModel)
			if _, k := d.FindKeyByID(a.DefaultModel.KeyID); k != nil {
				defGroup = k.Group
			}
		}
		masked := ""
		if a.GatewayKeyRef != "" {
			if sec, err := s.store.GetSecret(a.GatewayKeyRef); err == nil {
				masked = store.Mask(sec)
			}
		}
		issues := 0
		if a.Managed && !a.Hidden {
			rep := doctor.CheckAgent(s.store, d, &a, doctor.Env{GatewayOnline: &gwOnline})
			issues = len(rep.Issues)
		}
		cfgDir := ""
		if a.ConfigPath != "" {
			if fi, err := os.Stat(a.ConfigPath); err == nil && fi.IsDir() {
				cfgDir = a.ConfigPath
			} else {
				cfgDir = a.ConfigPath
				if idx := strings.LastIndexAny(a.ConfigPath, "/\\"); idx > 0 {
					cfgDir = a.ConfigPath[:idx]
				}
			}
		}
		views = append(views, agentView{
			AgentConfig:         a,
			ConfigPathDisplay:   agents.ShortenHome(a.ConfigPath, homeDir),
			ConfigDir:           agents.ShortenHome(cfgDir, homeDir),
			DefaultModelDisplay: def,
			DefaultModelGroup:   defGroup,
			AllowedProtocols:    a.EffectiveProtocols(),
			GatewayKeyMasked:    masked,
			IssuesCount:         issues,
			CanDelete:           a.CanDelete(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": views})
}

func (s *Server) handleScanAgents(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// agents.Scan only stats/lists directories; MergeScanned only reads config
	// file contents if a new unmatched path is found and a missing agent exists.
	discovered := agents.Scan(agents.DefaultScanEnv())
	res, err := agents.MergeScanned(d, discovered, s.store.GetSecret)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if len(res.Added) > 0 || len(res.Moved) > 0 {
		if err := s.store.Save(d); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		s.broadcast("state_changed", map[string]string{"scope": "agents"})
	}
	writeJSON(w, http.StatusOK, res)
}

func sanitizeAgentProtocols(raw []store.Protocol) ([]store.Protocol, error) {
	seen := map[store.Protocol]bool{}
	var out []store.Protocol
	for _, p := range raw {
		switch p {
		case store.ProtoAnthropic, store.ProtoResponses, store.ProtoChat:
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		default:
			return nil, fmt.Errorf("unsupported protocol %q", p)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one protocol is required")
	}
	return out, nil
}

func (s *Server) handleAddAgent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Type       store.AgentType  `json:"type"`
		Name       string           `json:"name"`
		Profile    string           `json:"profile"`
		ConfigPath string           `json:"config_path"`
		GatewayKey string           `json:"gateway_key"`
		Protocols  []store.Protocol `json:"protocols"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.GatewayKey != "" && !s.requireKeyAccess(w) {
		return
	}
	cfgPath, err := agents.ValidateConfigPathForAgent(body.Type, body.ConfigPath)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	agt, err := d.AddAgent(body.Name, body.Type, cfgPath, body.Profile, store.AgentSourceManual)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if agt.Type == store.AgentOther {
		cur := d.FindAgentByID(agt.ID)
		cur.Managed = true
		if len(body.Protocols) > 0 {
			clean, err := sanitizeAgentProtocols(body.Protocols)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			cur.Protocols = clean
		}
		agt = *cur
	}
	if body.GatewayKey != "" {
		if err := s.store.SetGatewayKey(agt.GatewayKeyRef, body.GatewayKey); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		if _, err := s.store.EnsureGatewayKey(agt.GatewayKeyRef); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "agents"})
	writeJSON(w, http.StatusCreated, agt)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Name         *string                    `json:"name"`
		ConfigPath   *string                    `json:"config_path"`
		Managed      *bool                      `json:"managed"`
		Hidden       *bool                      `json:"hidden"`
		Models            *[]store.ModelRef          `json:"models"`
		ModelOrder        *[]store.ModelRef          `json:"model_order"`
		HiddenModels      *[]store.ModelRef          `json:"hidden_models"`
		Protocols         *[]store.Protocol          `json:"protocols"`
		DismissedWarnings *[]string                  `json:"dismissed_warnings"`
		DefaultModel      *store.ModelRef            `json:"default_model"`
		ClearDefault bool                       `json:"clear_default"`
		TierMap      map[string]store.ModelRef  `json:"tier_map"`
		GatewayKey   *string                    `json:"gateway_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.GatewayKey != nil && !s.requireKeyAccess(w) {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	a := d.FindAgent(id)
	if a == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("agent %q not found", id))
		return
	}
	wasManaged := a.Managed
	oldName := a.Name
	prevHiddenCount := len(a.HiddenModels)
	var changeNotes []string

	if body.Name != nil && *body.Name != a.Name {
		if err := d.RenameAgent(a.ID, *body.Name); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		changeNotes = append(changeNotes, fmt.Sprintf("Renamed from %s to %s", oldName, *body.Name))
	}
	if body.ConfigPath != nil {
		validated, err := agents.ValidateConfigPathForAgent(a.Type, *body.ConfigPath)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		_ = d.SetAgentConfigPath(a.ID, validated)
		changeNotes = append(changeNotes, "Updated config path")
	}
	if body.Managed != nil {
		_ = d.SetAgentManaged(a.ID, *body.Managed)
		if *body.Managed {
			_, _ = s.store.EnsureGatewayKey(a.GatewayKeyRef)
			if !wasManaged {
				changeNotes = append(changeNotes, "Enabled management")
			}
		}
	}
	if body.Hidden != nil {
		if err := d.SetAgentHidden(a.ID, *body.Hidden); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if body.Models != nil {
		a = d.FindAgentByID(a.ID)
		a.Models = nil
		for _, ref := range *body.Models {
			if err := d.AddAgentModel(a.ID, ref); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if a.DefaultModel != nil {
			stillIn := false
			for _, ref := range a.Models {
				if ref == *a.DefaultModel {
					stillIn = true
					break
				}
			}
			if !stillIn {
				a.DefaultModel = nil
			}
		}
		changeNotes = append(changeNotes, fmt.Sprintf("Updated models (%d selected)", len(*body.Models)))
	}
	if body.ModelOrder != nil {
		d.FindAgentByID(a.ID).ModelOrder = *body.ModelOrder
		if body.Models == nil {
			changeNotes = append(changeNotes, "Reordered models")
		}
	}
	if body.Protocols != nil && a.Type == store.AgentOther {
		clean, err := sanitizeAgentProtocols(*body.Protocols)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		d.FindAgentByID(a.ID).Protocols = clean
		changeNotes = append(changeNotes, "Updated protocols")
	}
	if body.HiddenModels != nil {
		cur := d.FindAgentByID(a.ID)
		if cur.DefaultModel != nil {
			for _, h := range *body.HiddenModels {
				if h == *cur.DefaultModel {
					writeJSON(w, http.StatusConflict, map[string]any{
						"error":       fmt.Sprintf("Cannot hide %q because it is the default model for %s. Switch to another model first.", h.ModelID, cur.Ref()),
						"code":        "model_in_use",
						"target_type": "hide",
						"target_name": h.ModelID,
						"agents":      []string{cur.Ref()},
					})
					return
				}
			}
		}
		cur.HiddenModels = *body.HiddenModels
		diff := len(*body.HiddenModels) - prevHiddenCount
		if diff > 0 {
			unit := "models"
			if diff == 1 {
				unit = "model"
			}
			changeNotes = append(changeNotes, fmt.Sprintf("Hid %d %s", diff, unit))
		} else if diff < 0 {
			n := -diff
			unit := "models"
			if n == 1 {
				unit = "model"
			}
			changeNotes = append(changeNotes, fmt.Sprintf("Restored %d hidden %s", n, unit))
		} else {
			changeNotes = append(changeNotes, "Updated hidden models")
		}
	}
	if body.ClearDefault {
		d.FindAgentByID(a.ID).DefaultModel = nil
		changeNotes = append(changeNotes, "Cleared default model")
	} else if body.DefaultModel != nil {
		if err := d.SetAgentDefaultModel(a.ID, *body.DefaultModel); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		changeNotes = append(changeNotes, fmt.Sprintf("Switched default model to %s", body.DefaultModel.ModelID))
	}
	if body.TierMap != nil {
		d.FindAgentByID(a.ID).TierMap = body.TierMap
		changeNotes = append(changeNotes, "Updated tier mapping")
	}
	if body.DismissedWarnings != nil {
		d.FindAgentByID(a.ID).DismissedWarnings = *body.DismissedWarnings
	}
	if body.GatewayKey != nil {
		if err := s.store.SetGatewayKey(a.GatewayKeyRef, *body.GatewayKey); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		changeNotes = append(changeNotes, "Updated gateway key")
	}

	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	updated := d.FindAgentByID(a.ID)
	var applyRes *apply.Result
	var restoredID string
	if body.Managed != nil && !*body.Managed && wasManaged && updated.ConfigPath != "" {
		restoredID, err = apply.RestoreOriginal(s.store, updated)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	} else if updated.Managed && updated.ConfigPath != "" {
		summary := strings.Join(changeNotes, ", ")
		if summary == "" {
			summary = "Updated config"
		}
		applyRes, err = apply.Apply(s.store, d, updated, apply.Options{Summary: summary})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}

	s.broadcast("state_changed", map[string]string{"scope": "agents"})
	writeJSON(w, http.StatusOK, map[string]any{
		"agent":           updated,
		"apply_result":    applyRes,
		"restored_backup": restoredID,
	})
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	a := d.FindAgent(id)
	if a == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("agent %q not found", id))
		return
	}
	if !a.CanDelete() {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("auto-scanned agent with an existing config path cannot be deleted; hide it instead"))
		return
	}
	ref, err := d.RemoveAgent(a.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if ref != "" {
		_ = s.store.DeleteSecret(ref)
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "agents"})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": a.ID})
}

func (s *Server) handleApplyAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	dryRun := r.URL.Query().Get("dry_run") == "1" || r.URL.Query().Get("dry_run") == "true"
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	a := d.FindAgent(id)
	if a == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("agent %q not found", id))
		return
	}
	res, err := apply.Apply(s.store, d, a, apply.Options{DryRun: dryRun})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCopyModels(w http.ResponseWriter, r *http.Request) {
	srcID := r.PathValue("id")
	var body struct {
		TargetIDs []string `json:"target_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	src := d.FindAgent(srcID)
	if src == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("source agent %q not found", srcID))
		return
	}
	type copyResult struct {
		TargetID string `json:"target_id"`
		Copied   int    `json:"copied"`
		Skipped  int    `json:"skipped"`
		BackupID string `json:"backup_id,omitempty"`
	}
	var results []copyResult
	for _, tid := range body.TargetIDs {
		dst := d.FindAgent(tid)
		if dst == nil || dst.ID == src.ID {
			continue
		}
		dst.Models = nil
		dst.DefaultModel = nil
		copied, skipped := 0, 0
		for _, ref := range src.Models {
			if err := d.AddAgentModel(dst.ID, ref); err != nil {
				skipped++
			} else {
				copied++
			}
		}
		if src.DefaultModel != nil {
			_ = d.SetAgentDefaultModel(dst.ID, *src.DefaultModel)
		}
		bakID := ""
		if dst.Managed && dst.ConfigPath != "" {
			if res, err := apply.Apply(s.store, d, dst, apply.Options{Action: "copy-models", Summary: "copied models from " + src.Ref()}); err == nil && res != nil {
				bakID = res.BackupID
			}
		}
		results = append(results, copyResult{TargetID: dst.ID, Copied: copied, Skipped: skipped, BackupID: bakID})
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "agents"})
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleMergeModels(w http.ResponseWriter, r *http.Request) {
	dstID := r.PathValue("id")
	var body struct {
		SourceID string `json:"source_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	src := d.FindAgent(body.SourceID)
	dst := d.FindAgent(dstID)
	if src == nil || dst == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("source or target agent not found"))
		return
	}
	added, skipped := 0, 0
	for _, ref := range src.Models {
		if err := d.AddAgentModel(dst.ID, ref); err != nil {
			skipped++
		} else {
			added++
		}
	}
	if dst.DefaultModel == nil && src.DefaultModel != nil {
		_ = d.SetAgentDefaultModel(dst.ID, *src.DefaultModel)
	}
	if len(src.TierMap) > 0 {
		dstPtr := d.FindAgentByID(dst.ID)
		if dstPtr.TierMap == nil {
			dstPtr.TierMap = map[string]store.ModelRef{}
		}
		for k, v := range src.TierMap {
			if _, exists := dstPtr.TierMap[k]; !exists {
				dstPtr.TierMap[k] = v
			}
		}
	}
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var applyRes *apply.Result
	dstPtr := d.FindAgentByID(dst.ID)
	if dstPtr.Managed && dstPtr.ConfigPath != "" {
		applyRes, _ = apply.Apply(s.store, d, dstPtr, apply.Options{
			Action:  "merge-models",
			Summary: "merged config from " + src.Ref(),
		})
	}
	s.broadcast("state_changed", map[string]string{"scope": "agents"})
	writeJSON(w, http.StatusOK, map[string]any{
		"agent":        dstPtr,
		"added":        added,
		"skipped":      skipped,
		"apply_result": applyRes,
	})
}

func (s *Server) handleGetAgentGatewayKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	id := r.PathValue("id")
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	a := d.FindAgent(id)
	if a == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("agent %q not found", id))
		return
	}
	key, err := s.store.EnsureGatewayKey(a.GatewayKeyRef)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"gateway_key": key})
}

func (s *Server) handleRotateAgentGatewayKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	a := d.FindAgent(id)
	if a == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("agent %q not found", id))
		return
	}
	newKey, err := s.store.RotateGatewayKey(a.GatewayKeyRef)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if a.Managed && a.ConfigPath != "" && (a.Type == store.AgentOpenCode || a.Type == store.AgentDSH) {
		_, _ = apply.Apply(s.store, d, a, apply.Options{Action: "rotate-key", Summary: "sync rotated gateway key"})
	}
	s.broadcast("state_changed", map[string]string{"scope": "agents"})
	writeJSON(w, http.StatusOK, map[string]string{
		"gateway_key_masked": store.Mask(newKey),
	})
}

func (s *Server) handleDoctorAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	a := d.FindAgent(id)
	if a == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("agent %q not found", id))
		return
	}
	rep := doctor.CheckAgent(s.store, d, a, doctor.Env{})
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleDoctorAll(w http.ResponseWriter, _ *http.Request) {
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	reports := doctor.CheckAll(s.store, d, doctor.Env{})
	writeJSON(w, http.StatusOK, map[string]any{"reports": reports})
}

func (s *Server) handleListHistory(w http.ResponseWriter, r *http.Request) {
	agentID := r.URL.Query().Get("agent")
	mgr := backup.NewManager(s.store.BackupBaseDir())
	entries, err := mgr.List(agentID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": entries})
}

func (s *Server) handleRestoreHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	mgr := backup.NewManager(s.store.BackupBaseDir())
	entry, err := mgr.Restore(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "history"})
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleDeleteHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	mgr := backup.NewManager(s.store.BackupBaseDir())
	if err := mgr.Delete(id); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "history"})
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleDeleteAllHistory(w http.ResponseWriter, r *http.Request) {
	agentID := strings.TrimSpace(r.URL.Query().Get("agent"))
	s.mu.Lock()
	defer s.mu.Unlock()
	mgr := backup.NewManager(s.store.BackupBaseDir())
	removed, err := mgr.DeleteAll(agentID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "history"})
	writeJSON(w, http.StatusOK, map[string]int{"deleted": removed})
}

func (s *Server) handleGetBackups(w http.ResponseWriter, r *http.Request) {
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	appMgr := backup.NewAppManager(s.store.BackupBaseDir())
	appEntries, err := appMgr.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	agentFilter := r.URL.Query().Get("agent")
	agentMgr := backup.NewManager(s.store.BackupBaseDir())
	agentEntries, err := agentMgr.List(agentFilter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	homeDir, _ := os.UserHomeDir()
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":          d.EffectiveBackupSettings(),
		"data_dir":          agents.ShortenHome(s.store.Dir, homeDir),
		"app_backups_dir":   agents.ShortenHome(appMgr.Dir, homeDir),
		"agent_backups_dir": agents.ShortenHome(agentMgr.Dir, homeDir),
		"app_backups":       appEntries,
		"agent_backups":     agentEntries,
		"allow_key_access":  s.allowKeyAccess,
		"current_os":        runtime.GOOS,
		"current_home_dir":  homeDir,
	})
}

func (s *Server) handleUpdateBackupSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AppBackupRetainCount   *int  `json:"app_backup_retain_count"`
		AgentBackupEnabled     *bool `json:"agent_backup_enabled"`
		AgentBackupRetainCount *int  `json:"agent_backup_retain_count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cfg := d.EffectiveBackupSettings()
	if body.AppBackupRetainCount != nil {
		if *body.AppBackupRetainCount < 0 || *body.AppBackupRetainCount > 200 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("app_backup_retain_count must be between 0 and 200"))
			return
		}
		cfg.AppBackupRetainCount = *body.AppBackupRetainCount
	}
	if body.AgentBackupEnabled != nil {
		cfg.AgentBackupEnabled = *body.AgentBackupEnabled
	}
	if body.AgentBackupRetainCount != nil {
		if *body.AgentBackupRetainCount < 0 || *body.AgentBackupRetainCount > 500 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("agent_backup_retain_count must be between 0 and 500"))
			return
		}
		cfg.AgentBackupRetainCount = *body.AgentBackupRetainCount
	}
	d.Backup = &cfg
	if err := s.store.Save(d); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	appMgr := backup.NewAppManager(s.store.BackupBaseDir())
	if cfg.AppBackupRetainCount > 0 {
		_, _ = appMgr.Prune(cfg.AppBackupRetainCount)
	}
	if cfg.AgentBackupRetainCount > 0 {
		_, _ = backup.NewManager(s.store.BackupBaseDir()).Prune(cfg.AgentBackupRetainCount)
	}
	s.broadcast("state_changed", map[string]string{"scope": "backups"})
	writeJSON(w, http.StatusOK, map[string]any{"settings": cfg})
}

func (s *Server) handleCreateAppBackup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IncludeKeys *bool  `json:"include_keys"`
		Summary     string `json:"summary"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	includeKeys := true
	if body.IncludeKeys != nil {
		includeKeys = *body.IncludeKeys
	}
	summary := strings.TrimSpace(body.Summary)
	if summary == "" {
		summary = "Manual backup"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cfg := d.EffectiveBackupSettings()
	mgr := backup.NewAppManager(s.store.BackupBaseDir())
	entry, err := mgr.CreateWithSummary(s.store, "manual", summary, includeKeys, cfg.AppBackupRetainCount)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "backups"})
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) handleRestoreAppBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.allowKeyAccess {
		writeErr(w, http.StatusForbidden, fmt.Errorf("restoring app backups is disabled in WebUI unless started with --allow-key-access"))
		return
	}
	var body struct {
		Scope      string `json:"scope"`
		MapHomeDir bool   `json:"map_home_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	scope, err := backup.ParseRestoreScope(body.Scope)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mgr := backup.NewAppManager(s.store.BackupBaseDir())
	entry, err := mgr.RestoreWithOptions(s.store, id, backup.RestoreOptions{
		Scope:      scope,
		MapHomeDir: body.MapHomeDir,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "all"})
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleDeleteAppBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	mgr := backup.NewAppManager(s.store.BackupBaseDir())
	if err := mgr.Delete(id); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "backups"})
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

type exportBackupReq struct {
	IncludeKeys    *bool  `json:"include_keys"`
	Encrypt        bool   `json:"encrypt"`
	MasterPassword string `json:"master_password"`
	ExportPassword string `json:"export_password"`
}

func (s *Server) buildExportBackupBytes(r *http.Request) ([]byte, int, error) {
	includeKeys := r.URL.Query().Get("include_keys") != "0" && r.URL.Query().Get("include_keys") != "false"
	var body exportBackupReq
	if r.Method == http.MethodPost && r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.IncludeKeys != nil {
			includeKeys = *body.IncludeKeys
		}
	}
	if includeKeys && !s.allowKeyAccess {
		return nil, http.StatusForbidden, fmt.Errorf("exporting API keys is disabled in WebUI unless started with --allow-key-access")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.store.VaultStatus().Initialized && (body.Encrypt || includeKeys) {
		if err := s.store.VerifyMasterPassword(body.MasterPassword); err != nil {
			if errors.Is(err, store.ErrInvalidMasterPassword) {
				return nil, http.StatusUnauthorized, err
			}
			return nil, http.StatusInternalServerError, err
		}
	}

	mgr := backup.NewAppManager(s.store.BackupBaseDir())
	if body.Encrypt {
		raw, err := mgr.ExportEncrypted(s.store, includeKeys, body.ExportPassword)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return raw, http.StatusOK, nil
	}
	raw, err := mgr.Export(s.store, includeKeys)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	return raw, http.StatusOK, nil
}

func (s *Server) handleExportAppBackup(w http.ResponseWriter, r *http.Request) {
	raw, code, err := s.buildExportBackupBytes(r)
	if err != nil {
		writeErr(w, code, err)
		return
	}
	filename := fmt.Sprintf("0key-backup-%s.json", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleExportAppBackupToFile(w http.ResponseWriter, r *http.Request) {
	if !s.host.IsDesktop() {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("saving backup directly to disk requires desktop mode"))
		return
	}
	raw, code, err := s.buildExportBackupBytes(r)
	if err != nil {
		writeErr(w, code, err)
		return
	}
	defaultFilename := fmt.Sprintf("0key-backup-%s.json", time.Now().Format("20060102-150405"))
	path, err := s.host.SaveFileDialog(defaultFilename)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if strings.TrimSpace(path) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cancelled": false,
		"path":      path,
		"filename":  filepath.Base(path),
	})
}

func (s *Server) handleImportAppBackup(w http.ResponseWriter, r *http.Request) {
	scope, err := backup.ParseRestoreScope(r.URL.Query().Get("scope"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	mapHomeParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("map_home_dir")))
	mapHomeDir := mapHomeParam == "1" || mapHomeParam == "true"
	decryptPassword := r.Header.Get("X-Backup-Password")
	raw, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var peek struct {
		IncludeKeys bool              `json:"include_keys"`
		Secrets     map[string]string `json:"secrets"`
	}
	_ = json.Unmarshal(raw, &peek)
	if (peek.IncludeKeys || len(peek.Secrets) > 0) && !s.allowKeyAccess {
		writeErr(w, http.StatusForbidden, fmt.Errorf("importing a backup with API keys is disabled in WebUI unless started with --allow-key-access"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mgr := backup.NewAppManager(s.store.BackupBaseDir())
	bundle, err := mgr.ImportWithOptions(s.store, raw, backup.RestoreOptions{
		Scope:           scope,
		MapHomeDir:      mapHomeDir,
		DecryptPassword: decryptPassword,
	})
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, store.ErrInvalidMasterPassword) || errors.Is(err, backup.ErrBackupPasswordRequired) {
			code = http.StatusUnauthorized
		}
		writeErr(w, code, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "all"})
	writeJSON(w, http.StatusOK, map[string]any{
		"restored":     true,
		"scope":        scope,
		"providers":    len(bundle.Data.Providers),
		"agents":       len(bundle.Data.Agents),
		"include_keys": bundle.IncludeKeys,
	})
}

func (s *Server) handleSnapshotAgentConfigs(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AgentID string `json:"agent_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.store.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var created []*backup.Entry
	for i := range d.Agents {
		a := &d.Agents[i]
		if a.Hidden || a.ConfigPath == "" {
			continue
		}
		if body.AgentID != "" && a.ID != body.AgentID && a.Name != body.AgentID {
			continue
		}
		entry, err := apply.SnapshotAgent(s.store, a, "manual backup of "+a.Ref())
		if err != nil {
			if body.AgentID != "" {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			continue
		}
		if entry != nil {
			created = append(created, entry)
		}
	}
	if len(created) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("no agent config files found to back up"))
		return
	}
	cfg := d.EffectiveBackupSettings()
	if cfg.AgentBackupRetainCount > 0 {
		_, _ = backup.NewManager(s.store.BackupBaseDir()).Prune(cfg.AgentBackupRetainCount)
	}
	s.broadcast("state_changed", map[string]string{"scope": "history"})
	writeJSON(w, http.StatusCreated, map[string]any{"created": created})
}

func (s *Server) handleListActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 100
	if l := q.Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	filter := gateway.ActivityFilter{
		AgentID:    q.Get("agent"),
		ErrorsOnly: q.Get("errors") == "1" || q.Get("errors") == "true",
		Limit:      limit,
	}
	var act *gateway.ActivityLog
	if s.gw != nil {
		act = s.gw.Activity()
	} else {
		act = gateway.NewActivityLog(gateway.ActivityPath(s.store), 500)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": act.List(filter),
		"stats":   act.Stats(),
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("streaming unsupported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	ch := make(chan sseEvent, 32)
	s.evMu.Lock()
	s.nextID++
	subID := s.nextID
	s.evSubs[subID] = ch
	s.evMu.Unlock()
	defer func() {
		s.evMu.Lock()
		delete(s.evSubs, subID)
		close(ch)
		s.evMu.Unlock()
	}()

	var actCh <-chan gateway.ActivityEntry
	var unsubAct func()
	if s.gw != nil {
		actCh, unsubAct = s.gw.Activity().Subscribe()
		defer unsubAct()
	}

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			b, _ := json.Marshal(ev.Data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b)
			flusher.Flush()
		case entry, ok := <-actCh:
			if !ok {
				actCh = nil
				continue
			}
			b, _ := json.Marshal(entry)
			fmt.Fprintf(w, "event: activity\ndata: %s\n\n", b)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func findProviderAny(d *store.Data, idOrName string) *store.Provider {
	if p := d.FindProviderByID(idOrName); p != nil {
		return p
	}
	return d.FindProvider(idOrName)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}
