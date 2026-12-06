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

var (
	mu       sync.RWMutex
	proxyRaw string
	proxyURL *url.URL
)

// ValidateProxyURL validates and normalizes a proxy URL.
// An empty string disables the custom proxy (falling back to environment proxy variables).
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

// SetProxyURL updates the process-wide outbound proxy URL used by all clients
// created via NewTransport / NewClient. Invalid URLs are ignored.
func SetProxyURL(raw string) {
	trimmed := strings.TrimSpace(raw)
	var parsed *url.URL
	if trimmed != "" {
		if u, err := url.Parse(trimmed); err == nil && u.Host != "" {
			switch strings.ToLower(u.Scheme) {
			case "http", "https", "socks5", "socks5h":
				parsed = u
			}
		}
	}
	mu.Lock()
	proxyRaw = trimmed
	proxyURL = parsed
	mu.Unlock()
}

// GetProxyURL returns the currently configured proxy URL (or empty string if unset).
func GetProxyURL() string {
	mu.RLock()
	defer mu.RUnlock()
	return proxyRaw
}

// ProxyFunc resolves the proxy URL for req:
//   - Loopback destinations (127.0.0.1, ::1, localhost) always bypass the proxy.
//   - If a custom proxy URL is configured via SetProxyURL, it is returned.
//   - Otherwise, http.ProxyFromEnvironment is used.
func ProxyFunc(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil {
		host := strings.ToLower(req.URL.Hostname())
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return nil, nil
		}
	}
	mu.RLock()
	u := proxyURL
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
