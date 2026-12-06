package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agent-0key/agent-0key/internal/store"
)

func setupTestGateway(t *testing.T, upstreamURL string) (*store.Store, *Gateway, string) {
	t.Helper()
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	d := &store.Data{Version: 1, GatewayPort: 4100}

	if err := d.AddProvider("acme", upstreamURL); err != nil {
		t.Fatal(err)
	}
	keyRef, err := d.AddKey("acme", "main", "default", "sk-real-upstream-secret-1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSecret(keyRef, "sk-real-upstream-secret-1234"); err != nil {
		t.Fatal(err)
	}
	p := d.FindProvider("acme")
	k := p.FindKey("main")
	k.Models = []store.Model{
		{ID: "claude-sonnet-4-5", Protocols: []store.Protocol{store.ProtoAnthropic}, ContextWindow: 200000, MaxTokens: 16384, Reasoning: true, Input: []string{"text", "image"}, Enabled: true},
		{ID: "gpt-5.4", Protocols: []store.Protocol{store.ProtoResponses}, ContextWindow: 400000, MaxTokens: 32768, Reasoning: true, Input: []string{"text", "image"}, Enabled: true},
		{ID: "deepseek-chat", Protocols: []store.Protocol{store.ProtoChat}, ContextWindow: 128000, MaxTokens: 8192, Enabled: true},
	}

	agt, err := d.AddAgent("opencode", store.AgentOpenCode, "", "", store.AgentSourceManual)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetAgentManaged(agt.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, m := range k.Models {
		if err := d.AddAgentModel(agt.ID, store.ModelRef{KeyID: k.ID, ModelID: m.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.SetAgentDefaultModel(agt.ID, store.ModelRef{KeyID: k.ID, ModelID: "claude-sonnet-4-5"}); err != nil {
		t.Fatal(err)
	}
	gwToken, err := s.EnsureGatewayKey(agt.GatewayKeyRef)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}

	gw := New(s, Options{Port: 4100})
	return s, gw, gwToken
}

func TestGatewayProxyAllProtocolsAndSSE(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/messages":
			if r.Header.Get("x-api-key") != "sk-real-upstream-secret-1234" {
				t.Errorf("expected real x-api-key, got %q", r.Header.Get("x-api-key"))
			}
			if r.Header.Get("Authorization") != "" {
				t.Errorf("expected no Authorization header for anthropic, got %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"msg_1","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":12,"output_tokens":5}}`))
		case "/v1/responses":
			if r.Header.Get("Authorization") != "Bearer sk-real-upstream-secret-1234" {
				t.Errorf("expected Bearer real key, got %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprintln(w, `data: {"type":"response.output_text.delta","delta":"hel"}`)
			fmt.Fprintln(w)
			flusher.Flush()
			fmt.Fprintln(w, `data: {"type":"response.completed","response":{"usage":{"input_tokens":20,"output_tokens":7}}}`)
			fmt.Fprintln(w)
			flusher.Flush()
		case "/v1/chat/completions":
			if r.Header.Get("Authorization") != "Bearer sk-real-upstream-secret-1234" {
				t.Errorf("expected Bearer real key, got %q", r.Header.Get("Authorization"))
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["model"] != "deepseek-chat" {
				t.Errorf("expected rewritten model deepseek-chat, got %v", body["model"])
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chat_1","choices":[],"usage":{"prompt_tokens":30,"completion_tokens":9}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	_, gw, token := setupTestGateway(t, upstream.URL)
	ts := httptest.NewServer(gw.Handler())
	defer ts.Close()

	// 1. Health check
	resp, err := http.Get(ts.URL + "/0key/health")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 2. Unauthorized request
	req, _ := http.NewRequest("POST", ts.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-5"}`))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 3. Anthropic pass-through
	req, _ = http.NewRequest("POST", ts.URL+"/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-5"}`))
	req.Header.Set("x-api-key", token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("anthropic status = %d: %s", resp.StatusCode, b)
	}
	resp.Body.Close()

	// 4. Responses SSE pass-through
	req, _ = http.NewRequest("POST", ts.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5.4","stream":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	sseBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(sseBody, []byte("response.completed")) {
		t.Fatalf("responses SSE failed: status=%d body=%s", resp.StatusCode, sseBody)
	}

	// 5. Chat completions with qualified model name (should rewrite to upstream ID)
	req, _ = http.NewRequest("POST", ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"acme/deepseek-chat"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("chat status = %d: %s", resp.StatusCode, b)
	}
	resp.Body.Close()

	// 6. Protocol mismatch must be rejected (no protocol translation)
	req, _ = http.NewRequest("POST", ts.URL+"/v1/messages", strings.NewReader(`{"model":"gpt-5.4"}`))
	req.Header.Set("x-api-key", token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for protocol mismatch, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 7. GET /v1/models
	req, _ = http.NewRequest("GET", ts.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var modelsResp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&modelsResp)
	resp.Body.Close()
	if len(modelsResp.Data) != 3 {
		t.Fatalf("expected 3 models, got %d", len(modelsResp.Data))
	}

	// 8. GET /0key/catalog/opencode
	resp, err = http.Get(ts.URL + "/0key/catalog/opencode")
	if err != nil {
		t.Fatal(err)
	}
	var catResp struct {
		Models []catalogModel `json:"models"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&catResp)
	resp.Body.Close()
	if len(catResp.Models) != 3 {
		t.Fatalf("expected 3 catalog models, got %d", len(catResp.Models))
	}

	// 9. Verify activity log & token sniffing
	entries := gw.Activity().List(ActivityFilter{})
	if len(entries) != 4 { // 3 ok + 1 protocol mismatch
		t.Fatalf("expected 4 activity entries, got %d", len(entries))
	}
	// Newest-first: [0]=mismatch, [1]=chat(30/9), [2]=responses(20/7), [3]=anthropic(12/5)
	if entries[1].InputTokens != 30 || entries[1].OutputTokens != 9 {
		t.Errorf("chat tokens = %d/%d, want 30/9", entries[1].InputTokens, entries[1].OutputTokens)
	}
	if entries[2].InputTokens != 20 || entries[2].OutputTokens != 7 {
		t.Errorf("responses SSE tokens = %d/%d, want 20/7", entries[2].InputTokens, entries[2].OutputTokens)
	}
	if entries[3].InputTokens != 12 || entries[3].OutputTokens != 5 {
		t.Errorf("anthropic tokens = %d/%d, want 12/5", entries[3].InputTokens, entries[3].OutputTokens)
	}
}

func TestGatewayBlocksDisabledModelKeyAndProvider(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Errorf("upstream should not be called for disabled model/key/provider")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	s, gw, token := setupTestGateway(t, upstream.URL)
	ts := httptest.NewServer(gw.Handler())
	defer ts.Close()

	call := func(model string) int {
		req, _ := http.NewRequest("POST", ts.URL+"/v1/messages", strings.NewReader(`{"model":"`+model+`"}`))
		req.Header.Set("x-api-key", token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// 1. Disable model -> must return 403
	d, _ := s.Load()
	d.Providers[0].Keys[0].Models[0].Enabled = false
	_ = s.Save(d)
	gw.snapMu.Lock()
	gw.data = nil
	gw.snapMu.Unlock()
	if code := call("claude-sonnet-4-5"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled model, got %d", code)
	}

	// 2. Re-enable model, disable key -> must return 403
	d.Providers[0].Keys[0].Models[0].Enabled = true
	d.Providers[0].Keys[0].Disabled = true
	_ = s.Save(d)
	gw.snapMu.Lock()
	gw.data = nil
	gw.snapMu.Unlock()
	if code := call("claude-sonnet-4-5"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled key, got %d", code)
	}

	// 3. Re-enable key, disable provider -> must return 403
	d.Providers[0].Keys[0].Disabled = false
	d.Providers[0].Disabled = true
	_ = s.Save(d)
	gw.snapMu.Lock()
	gw.data = nil
	gw.snapMu.Unlock()
	if code := call("claude-sonnet-4-5"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled provider, got %d", code)
	}
}

func TestGatewayOtherAgentAllowsAllByDefaultExceptBlocked(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2}}`))
	}))
	defer upstream.Close()

	s, gw, _ := setupTestGateway(t, upstream.URL)
	d, _ := s.Load()
	k := d.FindProvider("acme").FindKey("main")

	other, err := d.AddAgent("custom-app", store.AgentOther, "", "", store.AgentSourceManual)
	if err != nil {
		t.Fatal(err)
	}
	other.Managed = true
	otherToken, err := s.EnsureGatewayKey(other.GatewayKeyRef)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Save(d)
	gw.snapMu.Lock()
	gw.data = nil
	gw.snapMu.Unlock()

	ts := httptest.NewServer(gw.Handler())
	defer ts.Close()

	call := func(model string) int {
		req, _ := http.NewRequest("POST", ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`"}`))
		req.Header.Set("Authorization", "Bearer "+otherToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// 1. Existing model is allowed by default.
	if code := call("deepseek-chat"); code != http.StatusOK {
		t.Fatalf("expected 200 for existing model on other agent, got %d", code)
	}

	// 2. Newly added model is automatically allowed too.
	d, _ = s.Load()
	d.FindProvider("acme").FindKey("main").Models = append(d.FindProvider("acme").FindKey("main").Models, store.Model{
		ID:        "new-chat-model",
		Protocols: []store.Protocol{store.ProtoChat},
		Enabled:   true,
	})
	_ = s.Save(d)
	gw.snapMu.Lock()
	gw.data = nil
	gw.snapMu.Unlock()
	if code := call("new-chat-model"); code != http.StatusOK {
		t.Fatalf("expected 200 for newly added model on other agent, got %d", code)
	}

	// 3. Explicitly disabled model (in HiddenModels) is rejected with 403.
	d, _ = s.Load()
	d.FindAgentByID(other.ID).HiddenModels = []store.ModelRef{{KeyID: k.ID, ModelID: "deepseek-chat"}}
	_ = s.Save(d)
	gw.snapMu.Lock()
	gw.data = nil
	gw.snapMu.Unlock()
	if code := call("deepseek-chat"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled model on other agent, got %d", code)
	}
}

func TestGatewayForbidsHiddenDisabledAndDisallowedProtocols(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	s, gw, ccToken := setupTestGateway(t, upstream.URL)
	d, _ := s.Load()
	k := d.FindProvider("acme").FindKey("main")
	k.Models = []store.Model{
		{ID: "claude-a", Protocols: []store.Protocol{store.ProtoAnthropic}, Enabled: true},
		{ID: "gpt-chat", Protocols: []store.Protocol{store.ProtoChat}, Enabled: true},
		{ID: "disabled-model", Protocols: []store.Protocol{store.ProtoAnthropic}, Enabled: false},
	}

	// Standard agent with a model in both Models and HiddenModels.
	cc := &d.Agents[0]
	cc.Models = []store.ModelRef{
		{KeyID: k.ID, ModelID: "claude-a"},
		{KeyID: k.ID, ModelID: "disabled-model"},
	}
	cc.HiddenModels = []store.ModelRef{{KeyID: k.ID, ModelID: "claude-a"}}

	// Other agent restricted to anthropic protocol only.
	other, err := d.AddAgent("custom-anth", store.AgentOther, "", "", store.AgentSourceManual)
	if err != nil {
		t.Fatal(err)
	}
	otherPtr := d.FindAgentByID(other.ID)
	otherPtr.Managed = true
	otherPtr.Protocols = []store.Protocol{store.ProtoAnthropic}
	otherToken, err := s.EnsureGatewayKey(otherPtr.GatewayKeyRef)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Save(d)

	ts := httptest.NewServer(gw.Handler())
	defer ts.Close()

	post := func(path, tok, model string) int {
		gw.snapMu.Lock()
		gw.data = nil
		gw.snapMu.Unlock()
		req, _ := http.NewRequest("POST", ts.URL+path, strings.NewReader(`{"model":"`+model+`"}`))
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// Hidden model on standard agent must return 403 even if listed in agent.Models.
	if code := post("/v1/messages", ccToken, "claude-a"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for hidden model, got %d", code)
	}
	// Disabled model must return 403.
	if code := post("/v1/messages", ccToken, "disabled-model"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled model, got %d", code)
	}
	// Other agent restricted to anthropic: allows anthropic, forbids chat.
	if code := post("/v1/messages", otherToken, "claude-a"); code != http.StatusOK {
		t.Fatalf("expected 200 for allowed anthropic model on other agent, got %d", code)
	}
	if code := post("/v1/chat/completions", otherToken, "gpt-chat"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed chat protocol on other agent, got %d", code)
	}

	// Disabled key must return 403.
	d, _ = s.Load()
	d.FindProvider("acme").FindKey("main").Disabled = true
	_ = s.Save(d)
	if code := post("/v1/messages", otherToken, "claude-a"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled key, got %d", code)
	}

	// Disabled provider must return 403.
	d, _ = s.Load()
	d.FindProvider("acme").FindKey("main").Disabled = false
	d.FindProvider("acme").Disabled = true
	_ = s.Save(d)
	if code := post("/v1/messages", otherToken, "claude-a"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for disabled provider, got %d", code)
	}
}
