package netproxy

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Config holds outbound proxy settings.
type Config struct {
	Enabled  bool
	URL      string
	Username string
	Password string
}

var (
	mu     sync.RWMutex
	curCfg Config
	curURL *url.URL
)

// ValidateProxyURL validates and normalizes a proxy URL.
// An empty string is valid (disables custom proxy URL).
// Supported schemes: http, https, socks5, socks5h.
func ValidateProxyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid proxy URL %q (expected e.g. http://127.0.0.1:7890 or socks5://127.0.0.1:1080)", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return trimmed, nil
	default:
		return "", fmt.Errorf("unsupported proxy scheme %q (supported: http, https, socks5, socks5h)", u.Scheme)
	}
}

// SetConfig updates the process-wide outbound proxy configuration used by all
// clients created via NewTransport / NewClient.
func SetConfig(cfg Config) {
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Username = strings.TrimSpace(cfg.Username)
	var parsed *url.URL
	if cfg.Enabled && cfg.URL != "" {
		if u, err := url.Parse(cfg.URL); err == nil && u.Host != "" {
			switch strings.ToLower(u.Scheme) {
			case "http", "https", "socks5", "socks5h":
				if cfg.Username != "" {
					if cfg.Password != "" {
						u.User = url.UserPassword(cfg.Username, cfg.Password)
					} else {
						u.User = url.User(cfg.Username)
					}
				}
				parsed = u
			}
		}
	}
	mu.Lock()
	curCfg = cfg
	curURL = parsed
	mu.Unlock()
}

// SetProxyURL is a convenience helper that enables the proxy when raw is non-empty.
func SetProxyURL(raw string) {
	trimmed := strings.TrimSpace(raw)
	SetConfig(Config{Enabled: trimmed != "", URL: trimmed})
}

// GetProxyURL returns the currently configured proxy URL (or empty string if unset).
func GetProxyURL() string {
	mu.RLock()
	defer mu.RUnlock()
	if !curCfg.Enabled {
		return ""
	}
	return curCfg.URL
}

// ProxyFunc resolves the proxy URL for req:
//   - Loopback destinations (127.0.0.1, ::1, localhost) always bypass the proxy.
//   - If custom proxy is enabled and valid, it is returned (with credentials if set).
//   - Otherwise, http.ProxyFromEnvironment is used.
func ProxyFunc(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil {
		host := strings.ToLower(req.URL.Hostname())
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return nil, nil
		}
	}
	mu.RLock()
	u := curURL
	mu.RUnlock()
	if u != nil {
		return u, nil
	}
	return http.ProxyFromEnvironment(req)
}

// NewTransport returns an http.Transport configured with ProxyFunc (supporting
// http, https, socks5, and socks5h natively via Go's net/http).
func NewTransport() *http.Transport {
	return &http.Transport{
		Proxy: ProxyFunc,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// NewClient returns an http.Client using NewTransport and the given timeout.
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: NewTransport(),
	}
}
