package webui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/store"
	"github.com/agent-0key/agent-0key/internal/uiassets"
)

const sessionCookieName = "0key_session"

// Options configures the WebUI HTTP server.
type Options struct {
	Bind           string // e.g. "127.0.0.1", "0.0.0.0", or specific IP
	Port           int    // e.g. 4101
	Key            string // access key; auto-generated if empty
	AllowKeyAccess bool   // default false: blocks reading/writing provider & gateway keys
	Store          *store.Store
	Gateway        *gateway.Gateway // optional live gateway reference
	UIHandler      http.Handler     // optional override for tests; defaults to uiassets.FileServer()
}

// Server serves the shared SPA and authenticated /0key/api endpoints for WebUI.
type Server struct {
	bind           string
	port           int
	accessKey      string
	sessionToken   string
	allowKeyAccess bool
	apiHandler     http.Handler
	uiHandler      http.Handler
}

// New creates a WebUI Server, auto-generating an access key if opts.Key is empty.
func New(opts Options) (*Server, error) {
	bind := strings.TrimSpace(opts.Bind)
	if bind == "" {
		bind = "127.0.0.1"
	}
	port := opts.Port
	if port <= 0 {
		port = 4101
	}
	key := strings.TrimSpace(opts.Key)
	if key == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		key = hex.EncodeToString(b)
	}
	sum := sha256.Sum256([]byte("0key-webui-session:" + key))
	sessionTok := hex.EncodeToString(sum[:])

	apiSrv := api.New(api.Options{
		Store:          opts.Store,
		Gateway:        opts.Gateway,
		Host:           api.HeadlessHost{},
		AllowKeyAccess: opts.AllowKeyAccess,
	})

	uiH := opts.UIHandler
	if uiH == nil {
		uiH = uiassets.FileServer()
	}

	return &Server{
		bind:           bind,
		port:           port,
		accessKey:      key,
		sessionToken:   sessionTok,
		allowKeyAccess: opts.AllowKeyAccess,
		apiHandler:     apiSrv.Handler(),
		uiHandler:      uiH,
	}, nil
}

// AccessKey returns the active access key (either user-provided or auto-generated).
func (s *Server) AccessKey() string { return s.accessKey }

// Addr returns the bind:port address.
func (s *Server) Addr() string { return net.JoinHostPort(s.bind, fmt.Sprintf("%d", s.port)) }

// Handler returns the root http.Handler with key/cookie auth and CSRF checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /0key/auth/login", s.handleLogin)
	mux.HandleFunc("POST /0key/auth/logout", s.handleLogout)
	mux.Handle("/0key/api/", s.requireAuth(s.requireSameOrigin(s.apiHandler)))
	mux.HandleFunc("/", s.handleUI)
	return mux
}

func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	// Support one-click login via ?key=<accessKey> -> set cookie and redirect cleanly.
	if qk := r.URL.Query().Get("key"); qk != "" {
		if subtle.ConstantTimeCompare([]byte(qk), []byte(s.accessKey)) == 1 {
			s.setSessionCookie(w)
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		http.Error(w, "invalid access key", http.StatusUnauthorized)
		return
	}
	s.uiHandler.ServeHTTP(w, r)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(body.Key)), []byte(s.accessKey)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid access key"})
		return
	}
	s.setSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) setSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.sessionToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.sessionToken)) == 1 {
			return true
		}
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		tok := strings.TrimSpace(auth[7:])
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.accessKey)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireSameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			if sfs != "" && sfs != "same-origin" && sfs != "none" {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-site request blocked"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Serve listens on s.Addr() until ctx is canceled.
func (s *Server) Serve(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.Addr())
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", s.Addr(), err)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 30 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		return err
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
