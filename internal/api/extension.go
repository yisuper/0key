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
