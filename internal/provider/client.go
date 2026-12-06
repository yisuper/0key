package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/netproxy"
)

const defaultTimeout = 15 * time.Second

// Client talks to upstream LLM providers over HTTP.
type Client struct {
	HTTP *http.Client
}

// NewClient returns a Client with a sensible default timeout.
func NewClient() *Client {
	return &Client{
		HTTP: netproxy.NewClient(defaultTimeout),
	}
}

// FetchedModel is one entry returned by GET /v1/models.
type FetchedModel struct {
	ID                     string
	SupportedEndpointTypes []string
}

// FetchResult holds the outcome of a GET /v1/models probe.
type FetchResult struct {
	StatusCode int
	Latency    time.Duration
	Models     []FetchedModel
}

// HTTPStatusError is returned when the upstream server responds with a non-2xx status.
type HTTPStatusError struct {
	StatusCode int
	Body       string
}

func (e *HTTPStatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

// modelsResponse matches the standard {"data": [{"id": "..."}]} shape
// returned by OpenAI, Anthropic, New API, DeepSeek, and other providers,
// plus optional aggregator hints such as New API's supported_endpoint_types.
type modelsResponse struct {
	Data []struct {
		ID                     string   `json:"id"`
		SupportedEndpointTypes []string `json:"supported_endpoint_types"`
	} `json:"data"`
}

// FetchModels calls GET <baseURL>/v1/models with the given API key.
// It returns the HTTP status, latency, and discovered model IDs.
func (c *Client) FetchModels(ctx context.Context, baseURL, secret string) (FetchResult, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = netproxy.NewClient(defaultTimeout)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return FetchResult{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	setAuthHeaders(req, baseURL, secret)

	start := time.Now()
	resp, err := httpClient.Do(req)
	latency := time.Since(start)
	if err != nil {
		return FetchResult{Latency: latency}, err
	}
	defer resp.Body.Close()

	// Limit body reads to 4 MiB so a misbehaving server cannot exhaust memory.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return FetchResult{StatusCode: resp.StatusCode, Latency: latency}, fmt.Errorf("read response: %w", err)
	}

	res := FetchResult{
		StatusCode: resp.StatusCode,
		Latency:    latency,
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		return res, &HTTPStatusError{StatusCode: resp.StatusCode, Body: snippet}
	}

	var parsed modelsResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return res, fmt.Errorf("decode /v1/models response: %w", err)
	}

	models := make([]FetchedModel, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		if id := strings.TrimSpace(item.ID); id != "" {
			models = append(models, FetchedModel{
				ID:                     id,
				SupportedEndpointTypes: item.SupportedEndpointTypes,
			})
		}
	}
	res.Models = models
	return res, nil
}

// setAuthHeaders attaches authentication headers appropriate for the provider.
// Official Anthropic endpoints expect x-api-key + anthropic-version;
// OpenAI-compatible and aggregator endpoints (e.g. New API) expect Bearer auth.
func setAuthHeaders(req *http.Request, baseURL, secret string) {
	if isAnthropicHost(baseURL) {
		req.Header.Set("x-api-key", secret)
		req.Header.Set("anthropic-version", "2023-06-01")
		return
	}
	req.Header.Set("Authorization", "Bearer "+secret)
}

func isAnthropicHost(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "api.anthropic.com" || strings.HasSuffix(host, ".anthropic.com")
}
