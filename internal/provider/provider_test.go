package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/store"
)

func testCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	recent := time.Now().AddDate(0, -2, 0).Format("2006-01-02")
	old := time.Now().AddDate(-3, 0, 0).Format("2006-01-02")

	raw := `{
		"anthropic": {
			"id": "anthropic",
			"npm": "@ai-sdk/anthropic",
			"models": {
				"claude-sonnet-5-5": {
					"id": "claude-sonnet-5-5",
					"release_date": "` + recent + `",
					"reasoning": true,
					"modalities": {"input": ["text", "image", "pdf"]},
					"limit": {"context": 1000000, "output": 128000}
				},
				"claude-legacy": {
					"id": "claude-legacy",
					"release_date": "` + old + `",
					"status": "deprecated",
					"limit": {"context": 200000, "output": 8192}
				}
			}
		},
		"openai": {
			"id": "openai",
			"npm": "@ai-sdk/openai",
			"models": {
				"gpt-6.1-sol": {
					"id": "gpt-6.1-sol",
					"release_date": "` + recent + `",
					"reasoning": true,
					"modalities": {"input": ["text", "image"]},
					"limit": {"context": 1050000, "output": 128000}
				}
			}
		},
		"deepseek": {
			"id": "deepseek",
			"npm": "@ai-sdk/openai-compatible",
			"models": {
				"deepseek-v4": {
					"id": "deepseek-v4",
					"release_date": "` + recent + `",
					"reasoning": true,
					"modalities": {"input": ["text"]},
					"limit": {"context": 1048576, "output": 65536}
				}
			}
		}
	}`
	cat, err := catalog.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("catalog.Parse: %v", err)
	}
	return cat
}

func TestFetchModelsSuccess(t *testing.T) {
	var gotAuth string
	var gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-5-5","supported_endpoint_types":["anthropic","openai"]},{"id":"gpt-6.1-sol","supported_endpoint_types":["openai"]},{"id":"  "}]}`))
	}))
	defer srv.Close()

	client := &Client{HTTP: srv.Client()}
	res, err := client.FetchModels(context.Background(), srv.URL, "sk-test-1234")
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("path = %q, want /v1/models", gotPath)
	}
	if gotAuth != "Bearer sk-test-1234" {
		t.Fatalf("Authorization = %q, want Bearer sk-test-1234", gotAuth)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if len(res.Models) != 2 {
		t.Fatalf("len(Models) = %d, want 2", len(res.Models))
	}
	if res.Models[0].ID != "claude-sonnet-5-5" || !slices.Equal(res.Models[0].SupportedEndpointTypes, []string{"anthropic", "openai"}) {
		t.Fatalf("Models[0] = %+v", res.Models[0])
	}
}

func TestFetchModelsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid api key"}`))
	}))
	defer srv.Close()

	client := &Client{HTTP: srv.Client()}
	res, err := client.FetchModels(context.Background(), srv.URL, "sk-bad")
	if err == nil {
		t.Fatal("expected error for 401 response")
	}
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("StatusCode = %d, want 401", res.StatusCode)
	}
	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected *HTTPStatusError, got %T", err)
	}
	if statusErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("statusErr.StatusCode = %d, want 401", statusErr.StatusCode)
	}
}

func TestInferModelFromCatalogAndFallback(t *testing.T) {
	cat := testCatalog(t)

	tests := []struct {
		name      string
		in        FetchedModel
		proto     store.Protocol
		ctxWin    int
		reasoning bool
	}{
		{
			name:      "catalog-anthropic",
			in:        FetchedModel{ID: "claude-sonnet-5-5", SupportedEndpointTypes: []string{"anthropic", "openai"}},
			proto:     store.ProtoAnthropic,
			ctxWin:    1000000,
			reasoning: true,
		},
		{
			// Even when New API tags gpt-6.1-sol as ["openai"], models.dev knows it is native Responses.
			name:      "catalog-openai-overrides-newapi-hint",
			in:        FetchedModel{ID: "gpt-6.1-sol", SupportedEndpointTypes: []string{"openai"}},
			proto:     store.ProtoResponses,
			ctxWin:    1050000,
			reasoning: true,
		},
		{
			name:      "catalog-deepseek",
			in:        FetchedModel{ID: "deepseek-v4"},
			proto:     store.ProtoChat,
			ctxWin:    1048576,
			reasoning: true,
		},
		{
			name:      "unknown-alias-uses-endpoint-hint",
			in:        FetchedModel{ID: "corp-sonnet-alias", SupportedEndpointTypes: []string{"anthropic", "openai"}},
			proto:     store.ProtoAnthropic,
			ctxWin:    defaultContextWindow,
			reasoning: false,
		},
		{
			name:      "unknown-model-falls-back-to-chat",
			in:        FetchedModel{ID: "local-custom-llm"},
			proto:     store.ProtoChat,
			ctxWin:    defaultContextWindow,
			reasoning: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := InferModel(tc.in, cat)
			wantProtos := []store.Protocol{tc.proto}
			if !slices.Equal(m.Protocols, wantProtos) {
				t.Errorf("Protocols = %v, want %v", m.Protocols, wantProtos)
			}
			if m.ContextWindow != tc.ctxWin {
				t.Errorf("ContextWindow = %d, want %d", m.ContextWindow, tc.ctxWin)
			}
			if m.Reasoning != tc.reasoning {
				t.Errorf("Reasoning = %v, want %v", m.Reasoning, tc.reasoning)
			}
		})
	}
}

func TestMergeModels(t *testing.T) {
	cat := testCatalog(t)

	// First sync: recent non-deprecated catalog models enabled; deprecated or unknown models disabled.
	first := MergeModels(nil, []FetchedModel{
		{ID: "local-custom-llm"},
		{ID: "claude-legacy"},
		{ID: "claude-sonnet-5-5"},
		{ID: "gpt-6.1-sol"},
		{ID: "gpt-6.1-sol"},
	}, cat)
	if len(first) != 4 {
		t.Fatalf("len = %d, want 4", len(first))
	}
	// Sorted order: claude-legacy, claude-sonnet-5-5, gpt-6.1-sol, local-custom-llm
	if first[0].ID != "claude-legacy" || first[0].Enabled {
		t.Fatalf("deprecated model should be disabled: %+v", first[0])
	}
	if first[1].ID != "claude-sonnet-5-5" || !first[1].Enabled {
		t.Fatalf("recent catalog model should be enabled: %+v", first[1])
	}
	if first[2].ID != "gpt-6.1-sol" || !first[2].Enabled {
		t.Fatalf("recent catalog model should be enabled: %+v", first[2])
	}
	if first[3].ID != "local-custom-llm" || first[3].Enabled {
		t.Fatalf("unknown model should be disabled: %+v", first[3])
	}

	// Subsequent sync: preserves user-edited Protocols & Enabled state, while
	// refreshing non-overridden metadata from models.dev.
	first[2].Enabled = false
	first[2].Protocols = []store.Protocol{store.ProtoResponses, store.ProtoChat}
	first[2].SetUserOverride(store.FieldProtocols, true)
	first[2].ContextWindow = 1000 // not marked as user override -> should refresh from catalog
	first[3].Enabled = true
	second := MergeModels(first, []FetchedModel{
		{ID: "gpt-6.1-sol"},
		{ID: "local-custom-llm"},
		{ID: "deepseek-v4"},
	}, cat)
	if len(second) != 3 {
		t.Fatalf("len = %d, want 3", len(second))
	}
	// Sorted order: deepseek-v4, gpt-6.1-sol, local-custom-llm
	if second[0].ID != "deepseek-v4" || second[0].Enabled {
		t.Fatalf("new model on subsequent sync should be disabled: %+v", second[0])
	}
	if second[1].ID != "gpt-6.1-sol" || second[1].Enabled || !slices.Equal(second[1].Protocols, []store.Protocol{store.ProtoResponses, store.ProtoChat}) {
		t.Fatalf("user customized gpt-6.1-sol should be preserved: %+v", second[1])
	}
	if second[1].ContextWindow != 1050000 {
		t.Fatalf("non-overridden ContextWindow should refresh from catalog, got %d", second[1].ContextWindow)
	}
	if second[2].ID != "local-custom-llm" || !second[2].Enabled {
		t.Fatalf("user enabled local-custom-llm should stay enabled: %+v", second[2])
	}
}

func TestProbeProtocol(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/messages":
			if r.Header.Get("x-api-key") != "sk-secret" || r.Header.Get("anthropic-version") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"msg_1","type":"message"}`))
		case "/v1/responses":
			if r.Header.Get("Authorization") != "Bearer sk-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"responses not supported"}`))
		case "/v1/chat/completions":
			if r.Header.Get("Authorization") != "Bearer sk-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"chatcmpl_1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := &Client{HTTP: srv.Client()}

	rAnthropic := client.ProbeProtocol(context.Background(), srv.URL, "sk-secret", "claude-sonnet-5-5", store.ProtoAnthropic)
	if !rAnthropic.OK || rAnthropic.StatusCode != http.StatusOK || rAnthropic.Endpoint != "/v1/messages" {
		t.Fatalf("unexpected anthropic probe: %+v", rAnthropic)
	}

	rResponses := client.ProbeProtocol(context.Background(), srv.URL, "sk-secret", "gpt-6.1-sol", store.ProtoResponses)
	if rResponses.OK || rResponses.StatusCode != http.StatusNotFound {
		t.Fatalf("expected responses probe to fail with 404, got: %+v", rResponses)
	}

	rChat := client.ProbeProtocol(context.Background(), srv.URL, "sk-secret", "deepseek-v4", store.ProtoChat)
	if !rChat.OK || rChat.StatusCode != http.StatusOK || rChat.Endpoint != "/v1/chat/completions" {
		t.Fatalf("unexpected chat probe: %+v", rChat)
	}
}
