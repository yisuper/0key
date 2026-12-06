package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/netproxy"
	"github.com/agent-0key/agent-0key/internal/store"
)

// ErrHTTPSUnreachable is returned when a provider URL cannot be reached over HTTPS.
var ErrHTTPSUnreachable = errors.New("provider URL is not reachable over HTTPS")

// ValidateProviderURL normalizes rawURL to HTTPS, probes reachability over HTTPS,
// and returns the normalized base URL and whether an http:// input was upgraded.
func ValidateProviderURL(ctx context.Context, rawURL string) (normalized string, upgradedFromHTTP bool, err error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", false, fmt.Errorf("provider URL is required")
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
		return "", false, fmt.Errorf("invalid provider URL %q", rawURL)
	}
	if parsed.Scheme != "https" {
		return "", false, fmt.Errorf("%w: only https:// is supported", ErrHTTPSUnreachable)
	}

	if !ProbeHTTPS(ctx, httpsURL) {
		return "", false, fmt.Errorf("%w: cannot reach %s", ErrHTTPSUnreachable, httpsURL)
	}

	return store.NormalizeProviderURL(httpsURL), wasHTTP, nil
}

// ProbeHTTPS verifies that rawURL responds to an HTTPS request (any HTTP status
// proves TLS & network reachability).
func ProbeHTTPS(ctx context.Context, rawURL string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := netproxy.NewClient(5 * time.Second)
	req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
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

// VerifyKeyAndFetchModels verifies that secret can authenticate against baseURL
// by fetching /v1/models, and returns the merged initial model list.
func VerifyKeyAndFetchModels(ctx context.Context, baseURL, secret string, cat *catalog.Catalog) ([]store.Model, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return nil, fmt.Errorf("API key must not be empty")
	}
	client := NewClient()
	res, err := client.FetchModels(ctx, baseURL, secret)
	if err != nil {
		if res.StatusCode > 0 {
			return nil, fmt.Errorf("key verification failed (HTTP %d): %w", res.StatusCode, err)
		}
		return nil, fmt.Errorf("key verification failed: %w", err)
	}
	return MergeModels(nil, res.Models, cat), nil
}
