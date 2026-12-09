package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agent-0key/agent-0key/internal/store"
)

func TestWebUIAuthAndCSRFAndKeyGuard(t *testing.T) {
	st := &store.Store{Dir: t.TempDir()}
	srv, err := New(Options{
		Bind:      "127.0.0.1",
		Port:      4101,
		Store:     st,
		UIHandler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }),
	})
	if err != nil {
		t.Fatal(err)
	}
	if srv.AccessKey() == "" {
		t.Fatal("expected auto-generated access key")
	}

	h := srv.Handler()

	// 1. Unauthenticated API call returns 401 with auth_required code.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/0key/api/status", nil))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"code":"auth_required"`) {
		t.Fatalf("expected 401 with auth_required code, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Login via ?key=... sets session cookie and redirects to /.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/?key="+srv.AccessKey(), nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect on ?key=, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName {
		t.Fatalf("expected session cookie, got %+v", cookies)
	}

	// 3. Authenticated GET /0key/api/status succeeds with cookie.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/0key/api/status", nil)
	req.AddCookie(cookies[0])
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"allow_key_access":true`) {
		t.Fatalf("expected 200 status with allow_key_access=true, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Cross-site mutating request is blocked by Sec-Fetch-Site.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/0key/api/providers", strings.NewReader(`{"name":"a","url":"https://a.test"}`))
	req.AddCookie(cookies[0])
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-site, got %d", rec.Code)
	}
}
