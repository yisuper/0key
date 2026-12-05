package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agent-0key/agent-0key/internal/store"
)

func TestAPIKeyAccessGuardAndCRUD(t *testing.T) {
	dir := t.TempDir()
	st := &store.Store{Dir: dir}

	// 1. WebUI default (AllowKeyAccess=false) must block reading/writing keys with 403 + hint.
	webSrv := New(Options{Store: st, AllowKeyAccess: false})
	h := webSrv.Handler()

	// Creating a provider is metadata, allowed.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/0key/api/providers", strings.NewReader(`{"name":"acme","url":"https://api.acme.test"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add provider status = %d: %s", rec.Code, rec.Body.String())
	}
	var prov store.Provider
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)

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

	// 2. With AllowKeyAccess=true, adding & reading key secret succeeds.
	fullSrv := New(Options{Store: st, AllowKeyAccess: true})
	fh := fullSrv.Handler()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/0key/api/providers/"+prov.ID+"/keys", strings.NewReader(`{"name":"main","group":"g1","secret":"sk-secret-1234567890"}`))
	fh.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add key status = %d: %s", rec.Code, rec.Body.String())
	}
	var key store.Key
	_ = json.Unmarshal(rec.Body.Bytes(), &key)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/0key/api/keys/"+key.ID+"/secret", nil)
	fh.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sk-secret-1234567890") {
		t.Fatalf("get key secret failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Status reports capabilities accurately.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/0key/api/status", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"allow_key_access":false`) {
		t.Fatalf("unexpected status response: %d %s", rec.Code, rec.Body.String())
	}
}
