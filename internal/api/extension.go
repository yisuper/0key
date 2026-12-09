package api

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/agent-0key/agent-0key/internal/nativehost"
)

// ExtensionStatusResponse summarizes Native Messaging host registration across browsers.
type ExtensionStatusResponse struct {
	HostName          string                     `json:"host_name"`
	SupportedBrowsers []string                   `json:"supported_browsers"`
	Browsers          []nativehost.BrowserStatus `json:"browsers"`
	PairedCount       int                        `json:"paired_count"`
}

func buildExtensionStatus() ExtensionStatusResponse {
	statuses := nativehost.Status()
	paired := 0
	for _, st := range statuses {
		if st.Installed {
			paired++
		}
	}
	return ExtensionStatusResponse{
		HostName:          nativehost.HostName,
		SupportedBrowsers: nativehost.SupportedBrowsers(),
		Browsers:          statuses,
		PairedCount:       paired,
	}
}

// BroadcastExtensionImport notifies connected UI clients and desktop host
// that a key (or batch of keys) was imported via the browser extension.
func (s *Server) BroadcastExtensionImport(notice nativehost.ImportNotice) {
	s.stateVersion.Add(1)
	s.broadcastOnly("extension_imported", notice)
	s.broadcast("state_changed", map[string]string{"scope": "providers"})
}

func (s *Server) handleExtensionStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, buildExtensionStatus())
}

func (s *Server) handleExtensionInstallHost(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	var body struct {
		Browsers     []string `json:"browsers"`
		ExtensionIDs []string `json:"extension_ids"`
		ExtensionID  string   `json:"extension_id"`
		Replace      bool     `json:"replace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ids := append([]string(nil), body.ExtensionIDs...)
	if strings.TrimSpace(body.ExtensionID) != "" {
		ids = append(ids, body.ExtensionID)
	}
	if len(ids) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("extension_id is required"))
		return
	}
	browsers := body.Browsers
	if len(browsers) == 0 {
		browsers = []string{"all"}
	}
	results, err := nativehost.Install(browsers, ids, "", body.Replace)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "extension"})
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"status":  buildExtensionStatus(),
	})
}

func (s *Server) handleExtensionUninstallHost(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeyAccess(w) {
		return
	}
	var body struct {
		Browsers []string `json:"browsers"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	browsers := body.Browsers
	if len(browsers) == 0 {
		browsers = []string{"all"}
	}
	removed, err := nativehost.Uninstall(browsers)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.broadcast("state_changed", map[string]string{"scope": "extension"})
	writeJSON(w, http.StatusOK, map[string]any{
		"removed": removed,
		"status":  buildExtensionStatus(),
	})
}

func (s *Server) handleExtensionNotify(w http.ResponseWriter, r *http.Request) {
	// Only allow loopback or in-process calls to trigger local import notifications.
	if r.RemoteAddr != "" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if ip != nil && !ip.IsLoopback() {
			writeErr(w, http.StatusForbidden, fmt.Errorf("loopback only"))
			return
		}
	}

	var notice nativehost.ImportNotice
	if err := json.NewDecoder(r.Body).Decode(&notice); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	s.BroadcastExtensionImport(notice)
	if s.onExtensionImport != nil {
		s.onExtensionImport(notice)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func isLoopbackRequest(r *http.Request) bool {
	if r.RemoteAddr == "" {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// verifyExtensionBridgeRequest validates that the request originates from loopback
// and from a Chromium extension Origin that was explicitly paired via 0key.
// Used as a fallback transport for sandboxed Linux browsers (Snap/Flatpak) where
// AppArmor/Bubblewrap blocks Native Messaging host execution.
func verifyExtensionBridgeRequest(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopbackRequest(r) {
		writeErr(w, http.StatusForbidden, fmt.Errorf("loopback only"))
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if !nativehost.IsOriginAllowed(origin) {
		writeErr(w, http.StatusForbidden, fmt.Errorf("extension origin not paired"))
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Vary", "Origin")
	return true
}

func (s *Server) handleExtensionBridgeCORS(w http.ResponseWriter, r *http.Request) {
	if !verifyExtensionBridgeRequest(w, r) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleExtensionBridgePing(w http.ResponseWriter, r *http.Request) {
	if !verifyExtensionBridgeRequest(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, nativehost.Response{
		OK:     true,
		Action: "ping",
		Host:   nativehost.HostName,
	})
}

func (s *Server) handleExtensionBridgeImport(w http.ResponseWriter, r *http.Request) {
	if !verifyExtensionBridgeRequest(w, r) {
		return
	}
	var payload nativehost.ImportPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	res, err := ImportKeyWithResult(r.Context(), s.store, ImportPayload{
		Type:    payload.Type,
		Text:    payload.Text,
		URL:     payload.URL,
		SiteURL: payload.SiteURL,
		IconURL: payload.IconURL,
		Key:     payload.Key,
		Name:    payload.Name,
		KeyName: payload.KeyName,
		Group:   payload.Group,
	})
	s.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusOK, nativehost.Response{
			OK:     false,
			Action: "import_key",
			Error:  err.Error(),
		})
		return
	}
	summary := &nativehost.ImportSummary{
		ProviderMerged: res.ProviderMerged,
		KeyMerged:      res.KeyMerged,
		ModelsAdded:    res.ModelsAdded,
		ModelsTotal:    res.ModelsTotal,
	}
	if res.Provider != nil {
		summary.ProviderID = res.Provider.ID
		summary.ProviderName = res.Provider.Name
		summary.ProviderURL = res.Provider.URL
	}
	if res.Key != nil {
		summary.KeyID = res.Key.ID
		summary.KeyName = res.Key.Name
		summary.KeyGroup = res.Key.Group
	}
	notice := nativehost.ImportNotice{
		ProviderName: summary.ProviderName,
		KeyName:      summary.KeyName,
		KeyGroup:     summary.KeyGroup,
		KeyMerged:    summary.KeyMerged,
		ModelsAdded:  summary.ModelsAdded,
		ModelsTotal:  summary.ModelsTotal,
	}
	s.BroadcastExtensionImport(notice)
	if s.onExtensionImport != nil {
		s.onExtensionImport(notice)
	}
	writeJSON(w, http.StatusOK, nativehost.Response{
		OK:     true,
		Action: "import_key",
		Result: summary,
	})
}

func (s *Server) handleExtensionBridgeImportBatch(w http.ResponseWriter, r *http.Request) {
	if !verifyExtensionBridgeRequest(w, r) {
		return
	}
	var body struct {
		Payloads []nativehost.ImportPayload `json:"payloads"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(body.Payloads) == 0 {
		writeJSON(w, http.StatusOK, nativehost.Response{
			OK:     false,
			Action: "import_batch",
			Error:  "payloads list is empty",
		})
		return
	}
	results := make([]nativehost.BatchItemResult, 0, len(body.Payloads))
	summary := &nativehost.BatchSummary{Total: len(body.Payloads)}
	var lastSuccess *nativehost.ImportSummary
	for i, p := range body.Payloads {
		s.mu.Lock()
		res, err := ImportKeyWithResult(r.Context(), s.store, ImportPayload{
			Type:    p.Type,
			Text:    p.Text,
			URL:     p.URL,
			SiteURL: p.SiteURL,
			IconURL: p.IconURL,
			Key:     p.Key,
			Name:    p.Name,
			KeyName: p.KeyName,
			Group:   p.Group,
		})
		s.mu.Unlock()
		if err != nil {
			summary.Failed++
			results = append(results, nativehost.BatchItemResult{
				Index:   i,
				KeyName: p.KeyName,
				OK:      false,
				Error:   err.Error(),
			})
			continue
		}
		itemSummary := &nativehost.ImportSummary{
			ProviderMerged: res.ProviderMerged,
			KeyMerged:      res.KeyMerged,
			ModelsAdded:    res.ModelsAdded,
			ModelsTotal:    res.ModelsTotal,
		}
		if res.Provider != nil {
			itemSummary.ProviderID = res.Provider.ID
			itemSummary.ProviderName = res.Provider.Name
			itemSummary.ProviderURL = res.Provider.URL
		}
		if res.Key != nil {
			itemSummary.KeyID = res.Key.ID
			itemSummary.KeyName = res.Key.Name
			itemSummary.KeyGroup = res.Key.Group
		}
		lastSuccess = itemSummary
		if itemSummary.KeyMerged {
			summary.Merged++
		} else {
			summary.Imported++
		}
		keyName := p.KeyName
		if itemSummary.KeyName != "" {
			keyName = itemSummary.KeyName
		}
		results = append(results, nativehost.BatchItemResult{
			Index:   i,
			KeyName: keyName,
			OK:      true,
			Result:  itemSummary,
		})
	}
	if lastSuccess != nil {
		notice := nativehost.ImportNotice{
			ProviderName: lastSuccess.ProviderName,
			KeyName:      lastSuccess.KeyName,
			KeyGroup:     lastSuccess.KeyGroup,
			BatchCount:   summary.Imported + summary.Merged,
		}
		s.BroadcastExtensionImport(notice)
		if s.onExtensionImport != nil {
			s.onExtensionImport(notice)
		}
	}
	writeJSON(w, http.StatusOK, nativehost.Response{
		OK:      summary.Failed == 0,
		Action:  "import_batch",
		Results: results,
		Summary: summary,
	})
}
