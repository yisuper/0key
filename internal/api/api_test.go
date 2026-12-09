package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/store"
)

func TestAPIKeyAccessGuardAndCRUD(t *testing.T) {
	dir := t.TempDir()
	st := &store.Store{Dir: dir}

	// 1. WebUI default (AllowKeyAccess=false) must block reading/writing keys with 403 + hint.
	webSrv := New(Options{Store: st, AllowKeyAccess: false})
	webSrv.probeHTTPS = func(_ context.Context, _ string) bool { return true }
	h := webSrv.Handler()

	// Creating a provider with only domain (no name, no scheme) auto-completes https and name=domain.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/0key/api/providers", strings.NewReader(`{"url":"api.acme.test"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add provider status = %d: %s", rec.Code, rec.Body.String())
	}
	var addProvResp struct {
		Provider        store.Provider `json:"provider"`
		UpgradedToHTTPS bool           `json:"upgraded_to_https"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &addProvResp)
	prov := addProvResp.Provider
	if prov.Name != "api.acme.test" || prov.URL != "https://api.acme.test" {
		t.Fatalf("unexpected auto-completed provider: %+v", prov)
	}

	// HTTP input with working HTTPS upgrades and flags upgraded_to_https=true.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/0key/api/providers", strings.NewReader(`{"url":"http://upgrade.acme.test"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("http upgrade status = %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &addProvResp)
	if !addProvResp.UpgradedToHTTPS || addProvResp.Provider.URL != "https://upgrade.acme.test" {
		t.Fatalf("expected https upgrade, got %+v", addProvResp)
	}

	// HTTP input when HTTPS is NOT reachable must fail with https_required.
	webSrv.probeHTTPS = func(_ context.Context, _ string) bool { return false }
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/0key/api/providers", strings.NewReader(`{"url":"http://no-tls.test"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "https_required") {
		t.Fatalf("expected 400 https_required, got %d: %s", rec.Code, rec.Body.String())
	}

	// Adding a key must be blocked in default WebUI mode.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/0key/api/providers/"+prov.ID+"/keys", strings.NewReader(`{"name":"main","secret":"sk-secret-1234567890"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when key access disabled, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "--allow-key-access") {
		t.Fatalf("expected hint about --allow-key-access, got: %s", rec.Body.String())
	}

	// 2. With AllowKeyAccess=true, invalid key verification must block adding the key.
	fullSrv := New(Options{Store: st, AllowKeyAccess: true})
	fullSrv.verifyKey = func(_ context.Context, _, _ string, _ *catalog.Catalog) ([]store.Model, error) {
		return nil, context.DeadlineExceeded
	}
	fh := fullSrv.Handler()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/0key/api/providers/"+prov.ID+"/keys", strings.NewReader(`{"name":"bad","secret":"sk-invalid"}`))
	fh.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "key_verification_failed") {
		t.Fatalf("expected 400 key_verification_failed, got %d: %s", rec.Code, rec.Body.String())
	}

	// Valid key verification succeeds and saves the key.
	fullSrv.verifyKey = func(_ context.Context, _, _ string, _ *catalog.Catalog) ([]store.Model, error) {
		return []store.Model{{ID: "claude-sonnet-5-5", Protocols: []store.Protocol{store.ProtoAnthropic}, Enabled: true}}, nil
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/0key/api/providers/"+prov.ID+"/keys", strings.NewReader(`{"name":"main","group":"g1","secret":"sk-secret-1234567890"}`))
	fh.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add key status = %d: %s", rec.Code, rec.Body.String())
	}
	var addKeyResp struct {
		Key store.Key `json:"key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &addKeyResp)
	key := addKeyResp.Key

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/0key/api/keys/"+key.ID+"/secret", nil)
	fh.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sk-secret-1234567890") {
		t.Fatalf("get key secret failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Disabling a model currently set as an agent's default model must return 409 model_in_use.
	d, _ := st.Load()
	p0 := d.FindProviderByID(prov.ID)
	k0 := p0.FindKeyByID(key.ID)
	k0.Models = []store.Model{{ID: "claude-sonnet-5-5", Protocols: []store.Protocol{store.ProtoAnthropic}, Enabled: true}}
	agt, _ := d.AddAgent("cc", store.AgentClaudeCode, "", "", store.AgentSourceManual)
	_ = d.SetAgentDefaultModel(agt.ID, store.ModelRef{KeyID: key.ID, ModelID: "claude-sonnet-5-5"})
	_ = st.Save(d)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("PATCH", "/0key/api/keys/"+key.ID+"/models", strings.NewReader(`{"disable":["claude-sonnet-5-5"]}`))
	fh.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "model_in_use") {
		t.Fatalf("expected 409 model_in_use, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Status reports capabilities accurately.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/0key/api/status", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"allow_key_access":false`) {
		t.Fatalf("unexpected status response: %d %s", rec.Code, rec.Body.String())
	}
}

func TestParseImportText(t *testing.T) {
	p, err := ParseImportText(`{"_type":"newapi_channel_conn","key":"sk-test-123","url":"https://ai.centos.hk"}`)
	if err != nil {
		t.Fatalf("ParseImportText valid JSON failed: %v", err)
	}
	if p.URL != "https://ai.centos.hk" || p.Key != "sk-test-123" || p.Type != "newapi_channel_conn" {
		t.Fatalf("unexpected payload: %+v", p)
	}

	p2, err := ParseImportText("here is config:\n  {\"url\":\"https://api.example.com\",\"key\":\"sk-abc\"} \nthanks")
	if err != nil {
		t.Fatalf("ParseImportText embedded JSON failed: %v", err)
	}
	if p2.URL != "https://api.example.com" || p2.Key != "sk-abc" {
		t.Fatalf("unexpected embedded payload: %+v", p2)
	}

	if _, err := ParseImportText(`{"url":"https://api.example.com"}`); err == nil {
		t.Fatalf("expected error when key is missing")
	}
	if _, err := ParseImportText(`not json at all`); err == nil {
		t.Fatalf("expected error for non-JSON text")
	}
}


func TestSanitizeImportName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Claude Code", "Claude_Code"},
		{"  my   dev / key\t1 ", "my_dev_key_1"},
		{"New API", "New_API"},
		{"a\\b/c", "a_b_c"},
		{"  /  ", ""},
		{"normal-key_1", "normal-key_1"},
	}
	for _, tc := range cases {
		if got := sanitizeImportName(tc.in); got != tc.want {
			t.Errorf("sanitizeImportName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDeleteAgentWithMissingOrEmptyConfigPath(t *testing.T) {
	st := &store.Store{Dir: t.TempDir()}
	existingFile := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(existingFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	missingFile := filepath.Join(t.TempDir(), "nonexistent.json")

	d, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	aExisting, err := d.AddAgent("claude-existing", store.AgentClaudeCode, existingFile, "", store.AgentSourceScanned)
	if err != nil {
		t.Fatal(err)
	}
	aMissing, err := d.AddAgent("claude-missing", store.AgentClaudeCode, missingFile, "", store.AgentSourceScanned)
	if err != nil {
		t.Fatal(err)
	}
	aEmpty, err := d.AddAgent("claude-empty", store.AgentClaudeCode, "", "", store.AgentSourceScanned)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(d); err != nil {
		t.Fatal(err)
	}

	srv := New(Options{Store: st, AllowKeyAccess: true})

	// Scanned agent with existing config path cannot be deleted.
	req := httptest.NewRequest(http.MethodDelete, "/0key/api/agents/"+aExisting.ID, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for existing scanned agent, got %d: %s", rec.Code, rec.Body.String())
	}

	// Scanned agent with missing config path CAN be deleted.
	req = httptest.NewRequest(http.MethodDelete, "/0key/api/agents/"+aMissing.ID, nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for missing-path scanned agent, got %d: %s", rec.Code, rec.Body.String())
	}

	// Scanned agent with empty config path CAN be deleted.
	req = httptest.NewRequest(http.MethodDelete, "/0key/api/agents/"+aEmpty.ID, nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for empty-path scanned agent, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestFetchImageAndFaviconDataURL(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"></svg>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), "Mozilla/5.0") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><link rel="icon" href="assets/logo.svg"></head></html>`))
		case "/assets/logo.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(svg))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Relative link href resolved against origin even when rawURL has a sub-path (/v1).
	got := fetchFaviconDataURL(context.Background(), srv.URL+"/v1")
	if !strings.HasPrefix(got, "data:image/svg+xml;base64,") {
		t.Fatalf("expected svg data URL, got %q", got)
	}

	// Direct data:image/ URL passthrough.
	inline := "data:image/png;base64,iVBORw0KGgo="
	if gotInline := fetchImageDataURL(context.Background(), inline); gotInline != inline {
		t.Fatalf("expected inline data URL passthrough, got %q", gotInline)
	}
}

type fakeDesktopHost struct {
	HeadlessHost
	savePath string
}

func (fakeDesktopHost) IsDesktop() bool { return true }
func (f fakeDesktopHost) SaveFileDialog(string) (string, error) {
	return f.savePath, nil
}

func TestExportAppBackupToFile(t *testing.T) {
	st := &store.Store{Dir: t.TempDir()}
	outPath := filepath.Join(t.TempDir(), "exported.json")

	// Saved case.
	srv := New(Options{Store: st, Host: fakeDesktopHost{savePath: outPath}, AllowKeyAccess: true})
	req := httptest.NewRequest(http.MethodPost, "/0key/api/backups/app/export-file?include_keys=1", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Cancelled bool   `json:"cancelled"`
		Path      string `json:"path"`
		Filename  string `json:"filename"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Cancelled || resp.Path != outPath || resp.Filename != "exported.json" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil || !strings.Contains(string(raw), `"format_version"`) {
		t.Fatalf("expected exported backup JSON at %s, err=%v", outPath, err)
	}

	// Cancelled case.
	srvCancel := New(Options{Store: st, Host: fakeDesktopHost{savePath: ""}, AllowKeyAccess: true})
	req = httptest.NewRequest(http.MethodPost, "/0key/api/backups/app/export-file", nil)
	rec = httptest.NewRecorder()
	srvCancel.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cancelled":true`) {
		t.Fatalf("expected cancelled response, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestVaultAPIEndpoints(t *testing.T) {
	st := &store.Store{Dir: t.TempDir()}
	srv := New(Options{Store: st, AllowKeyAccess: true})
	h := srv.Handler()

	// Setup vault
	req := httptest.NewRequest(http.MethodPost, "/0key/api/vault/setup", strings.NewReader(`{"password":"master-pass-123"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unlocked":true`) {
		t.Fatalf("vault setup failed: %d %s", rec.Code, rec.Body.String())
	}

	// Lock vault
	req = httptest.NewRequest(http.MethodPost, "/0key/api/vault/lock", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unlocked":false`) {
		t.Fatalf("vault lock failed: %d %s", rec.Code, rec.Body.String())
	}

	// Wrong password -> 401
	req = httptest.NewRequest(http.MethodPost, "/0key/api/vault/unlock", strings.NewReader(`{"password":"wrong-password"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d: %s", rec.Code, rec.Body.String())
	}

	// Correct password -> 200 unlocked
	req = httptest.NewRequest(http.MethodPost, "/0key/api/vault/unlock", strings.NewReader(`{"password":"master-pass-123"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unlocked":true`) {
		t.Fatalf("vault unlock failed: %d %s", rec.Code, rec.Body.String())
	}
}




