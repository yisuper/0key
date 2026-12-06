package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/netproxy"
	"github.com/agent-0key/agent-0key/internal/store"
)

// ProbeResult is the outcome of testing whether a specific model is actually
// reachable on a provider's endpoint for a given wire protocol.
type ProbeResult struct {
	ModelID    string         `json:"model_id"`
	Protocol   store.Protocol `json:"protocol"`
	Endpoint   string         `json:"endpoint"`
	OK         bool           `json:"ok"`
	StatusCode int            `json:"status_code,omitempty"`
	Latency    time.Duration  `json:"-"`
	LatencyMS  int64          `json:"latency_ms"`
	Error      string         `json:"error,omitempty"`
}

// EndpointPath returns the standard HTTP path for a wire protocol.
func EndpointPath(proto store.Protocol) (string, error) {
	switch proto {
	case store.ProtoAnthropic:
		return "/v1/messages", nil
	case store.ProtoResponses:
		return "/v1/responses", nil
	case store.ProtoChat:
		return "/v1/chat/completions", nil
	default:
		return "", fmt.Errorf("unknown protocol %q", proto)
	}
}

// ProbeProtocol sends a minimal live request to the protocol's standard
// endpoint to verify that modelID is truly accepted there.
func (c *Client) ProbeProtocol(ctx context.Context, baseURL, secret, modelID string, proto store.Protocol) ProbeResult {
	path, err := EndpointPath(proto)
	if err != nil {
		return ProbeResult{ModelID: modelID, Protocol: proto, Error: err.Error()}
	}

	payload, err := probePayload(modelID, proto)
	if err != nil {
		return ProbeResult{ModelID: modelID, Protocol: proto, Endpoint: path, Error: err.Error()}
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = netproxy.NewClient(defaultTimeout)
	}

	endpointURL := strings.TrimRight(baseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
	if err != nil {
		return ProbeResult{ModelID: modelID, Protocol: proto, Endpoint: path, Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if proto == store.ProtoAnthropic {
		req.Header.Set("x-api-key", secret)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+secret)
	}

	start := time.Now()
	resp, err := httpClient.Do(req)
	latency := time.Since(start)
	res := ProbeResult{
		ModelID:   modelID,
		Protocol:  proto,
		Endpoint:  path,
		Latency:   latency,
		LatencyMS: latency.Milliseconds(),
	}
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	res.StatusCode = resp.StatusCode

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		res.OK = true
		return res
	}

	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 200 {
		snippet = snippet[:200] + "..."
	}
	if snippet != "" {
		res.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, snippet)
	} else {
		res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return res
}

func probePayload(modelID string, proto store.Protocol) ([]byte, error) {
	switch proto {
	case store.ProtoAnthropic:
		return json.Marshal(map[string]any{
			"model":      modelID,
			"max_tokens": 1,
			"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		})
	case store.ProtoResponses:
		// OpenAI Responses requires max_output_tokens >= 16.
		return json.Marshal(map[string]any{
			"model":             modelID,
			"input":             "hi",
			"max_output_tokens": 16,
		})
	case store.ProtoChat:
		return json.Marshal(map[string]any{
			"model":      modelID,
			"max_tokens": 1,
			"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		})
	default:
		return nil, fmt.Errorf("unknown protocol %q", proto)
	}
}
