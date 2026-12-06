package gateway

import (
	"bufio"
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

const maxRequestBodyBytes = 64 << 20 // 64 MiB

// Gateway is the local LLM pass-through proxy and internal endpoint router.
type Gateway struct {
	store      *store.Store
	activity   *ActivityLog
	httpClient *http.Client
	startedAt  time.Time
	portMu     sync.RWMutex
	port       int
	restartCh  chan int

	apiHandler http.Handler
	uiHandler  http.Handler

	// Cached snapshot of data.json & secrets.json reloaded when mtime changes.
	snapMu       sync.RWMutex
	data         *store.Data
	secrets      map[string]string
	dataModTime  time.Time
	secModTime   time.Time
}

// Options configures a Gateway instance.
type Options struct {
	Port       int
	HTTPClient *http.Client
	Activity   *ActivityLog
	APIHandler http.Handler
	UIHandler  http.Handler
}

// New creates a new Gateway backed by s.
func New(s *store.Store, opts Options) *Gateway {
	port := opts.Port
	if port <= 0 {
		if d, err := s.Load(); err == nil && d.GatewayPort > 0 {
			port = d.GatewayPort
		} else {
			port = store.DefaultGatewayPort
		}
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{
			// No overall Timeout because SSE streams can run for many minutes;
			// transport timeouts cover dial and TLS handshake.
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConns:          100,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 5 * time.Minute,
			},
		}
	}
	act := opts.Activity
	if act == nil {
		act = NewActivityLog(ActivityPath(s), defaultRingCapacity)
	}
	return &Gateway{
		store:      s,
		activity:   act,
		httpClient: client,
		startedAt:  time.Now(),
		port:       port,
		restartCh:  make(chan int, 1),
		apiHandler: opts.APIHandler,
		uiHandler:  opts.UIHandler,
	}
}

// Activity returns the gateway's ActivityLog.
func (g *Gateway) Activity() *ActivityLog { return g.activity }

// StartedAt returns the time this gateway instance was created.
func (g *Gateway) StartedAt() time.Time { return g.startedAt }

// Port returns the configured listening port.
func (g *Gateway) Port() int {
	g.portMu.RLock()
	defer g.portMu.RUnlock()
	return g.port
}

// SetPort updates the gateway's listening port.
func (g *Gateway) SetPort(p int) {
	g.portMu.Lock()
	g.port = p
	g.portMu.Unlock()
}

// RequestPortChange signals ServeGateway to rebind onto newPort without exiting the process.
func (g *Gateway) RequestPortChange(newPort int) bool {
	if newPort <= 0 || newPort > 65535 || g.restartCh == nil {
		return false
	}
	select {
	case g.restartCh <- newPort:
		return true
	default:
		// Replace any pending restart port with the latest requested port.
		select {
		case <-g.restartCh:
		default:
		}
		g.restartCh <- newPort
		return true
	}
}

// SetAPIHandler mounts the /0key/api/ handler.
func (g *Gateway) SetAPIHandler(h http.Handler) { g.apiHandler = h }

// SetUIHandler mounts the /ui handler.
func (g *Gateway) SetUIHandler(h http.Handler) { g.uiHandler = h }

// Handler returns the root http.Handler for the gateway.
func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /0key/health", g.handleHealth)
	mux.HandleFunc("POST /0key/internal/restart", g.handleInternalRestart)
	mux.HandleFunc("GET /0key/catalog/{agent}", g.handleCatalog)

	// Standard LLM protocol endpoints (no /0key/ prefix).
	mux.HandleFunc("GET /v1/models", g.handleModels)
	mux.HandleFunc("POST /v1/messages", g.proxyHandler(store.ProtoAnthropic))
	mux.HandleFunc("POST /v1/messages/", g.proxyHandler(store.ProtoAnthropic))
	mux.HandleFunc("POST /v1/responses", g.proxyHandler(store.ProtoResponses))
	mux.HandleFunc("POST /v1/responses/", g.proxyHandler(store.ProtoResponses))
	mux.HandleFunc("POST /v1/chat/completions", g.proxyHandler(store.ProtoChat))

	mux.HandleFunc("/0key/api/", func(w http.ResponseWriter, r *http.Request) {
		if g.apiHandler == nil {
			writeJSONError(w, http.StatusNotFound, "management api not mounted")
			return
		}
		g.apiHandler.ServeHTTP(w, r)
	})
	mux.HandleFunc("/ui", g.serveUI)
	mux.HandleFunc("/ui/", g.serveUI)

	return mux
}

func (g *Gateway) serveUI(w http.ResponseWriter, r *http.Request) {
	if g.uiHandler == nil {
		writeJSONError(w, http.StatusNotFound, "web ui not mounted")
		return
	}
	g.uiHandler.ServeHTTP(w, r)
}

// HealthInfo is returned by GET /0key/health.
type HealthInfo struct {
	OK        bool      `json:"ok"`
	PID       int       `json:"pid"`
	Port      int       `json:"port"`
	StartedAt time.Time `json:"started_at"`
	UptimeSec int64     `json:"uptime_sec"`
	Stats     Stats     `json:"stats"`
}

func (g *Gateway) handleInternalRestart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port int `json:"port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Port <= 0 || body.Port > 65535 {
		writeJSONError(w, http.StatusBadRequest, "valid port (1-65535) is required")
		return
	}
	g.RequestPortChange(body.Port)
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"restarting": true,
		"port":       body.Port,
	})
}

func (g *Gateway) handleHealth(w http.ResponseWriter, _ *http.Request) {
	info := HealthInfo{
		OK:        true,
		PID:       os.Getpid(),
		Port:      g.port,
		StartedAt: g.startedAt,
		UptimeSec: int64(time.Since(g.startedAt).Seconds()),
		Stats:     g.activity.Stats(),
	}
	writeJSONResponse(w, http.StatusOK, info)
}

func (g *Gateway) snapshot() (*store.Data, map[string]string, error) {
	dataPath := filepath.Join(g.store.Dir, "data.json")
	secPath := filepath.Join(g.store.Dir, "secrets.json")

	var dMod, sMod time.Time
	if fi, err := os.Stat(dataPath); err == nil {
		dMod = fi.ModTime()
	}
	if fi, err := os.Stat(secPath); err == nil {
		sMod = fi.ModTime()
	}

	g.snapMu.RLock()
	if g.data != nil && dMod.Equal(g.dataModTime) && sMod.Equal(g.secModTime) {
		d, sec := g.data, g.secrets
		g.snapMu.RUnlock()
		return d, sec, nil
	}
	g.snapMu.RUnlock()

	g.snapMu.Lock()
	defer g.snapMu.Unlock()

	d, err := g.store.Load()
	if err != nil {
		return nil, nil, err
	}
	sec := map[string]string{}
	if b, err := os.ReadFile(secPath); err == nil {
		_ = json.Unmarshal(b, &sec)
	}
	g.data = d
	g.secrets = sec
	g.dataModTime = dMod
	g.secModTime = sMod
	return d, sec, nil
}

func extractToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			return strings.TrimSpace(auth[7:])
		}
		return auth
	}
	if k := strings.TrimSpace(r.Header.Get("x-api-key")); k != "" {
		return k
	}
	return ""
}

func authenticateAgent(d *store.Data, secrets map[string]string, token string) *store.AgentConfig {
	if token == "" {
		return nil
	}
	tokenBytes := []byte(token)
	for i := range d.Agents {
		a := &d.Agents[i]
		if a.GatewayKeyRef == "" {
			continue
		}
		expected, ok := secrets[a.GatewayKeyRef]
		if !ok || expected == "" {
			continue
		}
		if subtle.ConstantTimeCompare(tokenBytes, []byte(expected)) == 1 {
			return a
		}
	}
	return nil
}

func (g *Gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	d, secrets, err := g.snapshot()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	agent := authenticateAgent(d, secrets, extractToken(r))
	if agent == nil {
		writeJSONError(w, http.StatusUnauthorized, "invalid or missing gateway token")
		return
	}

	type modelItem struct {
		ID          string           `json:"id"`
		Object      string           `json:"object"`
		Type        string           `json:"type"`
		DisplayName string           `json:"display_name"`
		Created     int64            `json:"created"`
		OwnedBy     string           `json:"owned_by"`
		Protocols   []store.Protocol `json:"protocols,omitempty"`
	}

	now := time.Now().Unix()
	refs := d.EffectiveAgentModelRefs(agent)
	items := make([]modelItem, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		p, k, m := lookupModel(d, ref)
		if p == nil || k == nil || m == nil || p.Disabled || k.Disabled || !m.Enabled || !agent.SupportsModel(*m) {
			continue
		}
		id := exposeModelID(d, agent, ref)
		if seen[id] {
			continue
		}
		seen[id] = true
		items = append(items, modelItem{
			ID:          id,
			Object:      "model",
			Type:        "model",
			DisplayName: p.Name + "/" + m.ID,
			Created:     now,
			OwnedBy:     p.Name,
			Protocols:   m.Protocols,
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   items,
	})
}

// Codex-compatible catalog model entry returned by GET /0key/catalog/{agent}.
type catalogTruncationPolicy struct {
	Mode  string `json:"mode"`
	Limit int64  `json:"limit"`
}

type catalogModel struct {
	Slug                       string                  `json:"slug"`
	ID                         string                  `json:"id"`
	DisplayName                string                  `json:"display_name"`
	Description                *string                 `json:"description"`
	BaseInstructions           string                  `json:"base_instructions"`
	SupportedReasoningLevels   []any                   `json:"supported_reasoning_levels"`
	ShellType                  string                  `json:"shell_type"`
	Visibility                 string                  `json:"visibility"`
	SupportedInAPI             bool                    `json:"supported_in_api"`
	Priority                   int                     `json:"priority"`
	AvailabilityNux            any                     `json:"availability_nux"`
	Upgrade                    any                     `json:"upgrade"`
	SupportVerbosity           bool                    `json:"support_verbosity"`
	DefaultVerbosity           any                     `json:"default_verbosity"`
	ApplyPatchToolType         any                     `json:"apply_patch_tool_type"`
	TruncationPolicy           catalogTruncationPolicy `json:"truncation_policy"`
	ContextWindow              *int64                  `json:"context_window,omitempty"`
	MaxTokens                  int                     `json:"max_tokens,omitempty"`
	Reasoning                  bool                    `json:"reasoning,omitempty"`
	Protocols                  []store.Protocol        `json:"protocols,omitempty"`
	InputModalities            []string                `json:"input_modalities,omitempty"`
	ExperimentalSupportedTools []string                `json:"experimental_supported_tools"`
}

func (g *Gateway) handleCatalog(w http.ResponseWriter, r *http.Request) {
	d, _, err := g.snapshot()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	agentRef := r.PathValue("agent")
	agent := d.FindAgent(agentRef)
	if agent == nil {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("agent %q not found", agentRef))
		return
	}

	refs := d.EffectiveAgentModelRefs(agent)
	models := make([]catalogModel, 0, len(refs))
	for i, ref := range refs {
		p, k, m := lookupModel(d, ref)
		if p == nil || k == nil || m == nil || p.Disabled || k.Disabled || !m.Enabled || !agent.SupportsModel(*m) {
			continue
		}
		id := exposeModelID(d, agent, ref)
		var ctxWin *int64
		if m.ContextWindow > 0 {
			v := int64(m.ContextWindow)
			ctxWin = &v
		}
		modalities := m.Input
		if len(modalities) == 0 {
			modalities = []string{"text"}
		}
		desc := p.Name + "/" + k.Name
		models = append(models, catalogModel{
			Slug:                       id,
			ID:                         id,
			DisplayName:                p.Name + "/" + m.ID,
			Description:                &desc,
			SupportedReasoningLevels:   []any{},
			ShellType:                  "shell_command",
			Visibility:                 "list",
			SupportedInAPI:             true,
			Priority:                   i,
			SupportVerbosity:           false,
			TruncationPolicy:           catalogTruncationPolicy{Mode: "bytes", Limit: 10000},
			ContextWindow:              ctxWin,
			MaxTokens:                  m.MaxTokens,
			Reasoning:                  m.Reasoning,
			Protocols:                  m.Protocols,
			InputModalities:            modalities,
			ExperimentalSupportedTools: []string{},
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"agent_id":   agent.ID,
		"agent_name": agent.Ref(),
		"models":     models,
	})
}

func (g *Gateway) proxyHandler(proto store.Protocol) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		d, secrets, err := g.snapshot()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		agent := authenticateAgent(d, secrets, extractToken(r))
		if agent == nil {
			writeJSONError(w, http.StatusUnauthorized, "invalid or missing gateway token")
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "failed to read request body: "+err.Error())
			return
		}

		var envelope struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil || strings.TrimSpace(envelope.Model) == "" {
			g.recordError(start, agent, envelope.Model, proto, r.URL.Path, http.StatusBadRequest, "missing or invalid model field")
			writeJSONError(w, http.StatusBadRequest, "request body must be JSON with a non-empty \"model\" field")
			return
		}
		reqModel := strings.TrimSpace(envelope.Model)

		route, statusCode, err := resolveRoute(d, agent, reqModel, proto)
		if err != nil {
			g.recordError(start, agent, reqModel, proto, r.URL.Path, statusCode, err.Error())
			writeJSONError(w, statusCode, err.Error())
			return
		}

		upstreamKey, ok := secrets[route.key.SecretRef]
		if !ok || upstreamKey == "" {
			msg := fmt.Sprintf("upstream secret missing for %s/%s", route.provider.Name, route.key.Name)
			g.recordError(start, agent, reqModel, proto, r.URL.Path, http.StatusBadGateway, msg)
			writeJSONError(w, http.StatusBadGateway, msg)
			return
		}

		// Rewrite model field if the client used a disambiguated model name.
		forwardBody := body
		if reqModel != route.model.ID {
			if rewritten, err := rewriteModelField(body, route.model.ID); err == nil {
				forwardBody = rewritten
			}
		}

		upstreamURL := strings.TrimRight(route.provider.URL, "/") + r.URL.Path
		if r.URL.RawQuery != "" {
			upstreamURL += "?" + r.URL.RawQuery
		}

		upReq, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bytes.NewReader(forwardBody))
		if err != nil {
			g.recordError(start, agent, reqModel, proto, r.URL.Path, http.StatusBadGateway, err.Error())
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		copyHeaders(upReq.Header, r.Header)
		upReq.Header.Del("Authorization")
		upReq.Header.Del("x-api-key")
		upReq.Header.Del("Content-Length")
		upReq.Header.Del("Accept-Encoding") // keep response uncompressed so we can inspect usage cleanly

		switch proto {
		case store.ProtoAnthropic:
			upReq.Header.Set("x-api-key", upstreamKey)
		default:
			upReq.Header.Set("Authorization", "Bearer "+upstreamKey)
		}

		resp, err := g.httpClient.Do(upReq)
		if err != nil {
			g.activity.Record(ActivityEntry{
				Timestamp:     start,
				AgentID:       agent.ID,
				AgentName:     agent.Ref(),
				Model:         reqModel,
				UpstreamModel: route.model.ID,
				ProviderName:  route.provider.Name,
				KeyName:       route.key.Name,
				Protocol:      string(proto),
				Path:          r.URL.Path,
				StatusCode:    http.StatusBadGateway,
				LatencyMs:     time.Since(start).Milliseconds(),
				Error:         err.Error(),
			})
			writeJSONError(w, http.StatusBadGateway, "upstream request failed: "+err.Error())
			return
		}
		defer resp.Body.Close()

		copyHeaders(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)

		var u tokenUsage
		var copyErr error
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/event-stream") {
			u, copyErr = streamSSE(w, resp.Body)
		} else {
			u, copyErr = copyAndExtractUsage(w, resp.Body)
		}

		errMsg := ""
		if resp.StatusCode >= 400 {
			errMsg = fmt.Sprintf("upstream returned %d", resp.StatusCode)
		} else if copyErr != nil && r.Context().Err() == nil {
			errMsg = copyErr.Error()
		}
		g.activity.Record(ActivityEntry{
			Timestamp:        start,
			AgentID:          agent.ID,
			AgentName:        agent.Ref(),
			Model:            reqModel,
			UpstreamModel:    route.model.ID,
			ProviderName:     route.provider.Name,
			KeyName:          route.key.Name,
			Protocol:         string(proto),
			Path:             r.URL.Path,
			StatusCode:       resp.StatusCode,
			LatencyMs:        time.Since(start).Milliseconds(),
			InputTokens:      u.inTok,
			OutputTokens:     u.outTok,
			CacheReadTokens:  u.cacheRead,
			CacheWriteTokens: u.cacheWrite,
			Error:            errMsg,
		})
	}
}

func (g *Gateway) recordError(start time.Time, agent *store.AgentConfig, model string, proto store.Protocol, path string, code int, msg string) {
	g.activity.Record(ActivityEntry{
		Timestamp:  start,
		AgentID:    agent.ID,
		AgentName:  agent.Ref(),
		Model:      model,
		Protocol:   string(proto),
		Path:       path,
		StatusCode: code,
		LatencyMs:  time.Since(start).Milliseconds(),
		Error:      msg,
	})
}

type resolvedRoute struct {
	provider *store.Provider
	key      *store.Key
	model    *store.Model
}

func resolveRoute(d *store.Data, agent *store.AgentConfig, reqModel string, proto store.Protocol) (*resolvedRoute, int, error) {
	if !agent.AllowsProtocol(proto) {
		return nil, http.StatusForbidden, fmt.Errorf("protocol %q is not enabled for agent %q", proto, agent.Ref())
	}

	hidden := make(map[store.ModelRef]bool, len(agent.HiddenModels))
	for _, h := range agent.HiddenModels {
		hidden[h] = true
	}

	refs := d.EffectiveAgentModelRefs(agent)
	if len(refs) == 0 && len(agent.Models) == 0 {
		return nil, http.StatusForbidden, fmt.Errorf("agent %q has no models configured", agent.Ref())
	}

	// Combine effective visible refs with agent.Models (for disabled/hidden 403 diagnostics).
	seenRef := make(map[store.ModelRef]bool, len(refs))
	allRefs := make([]store.ModelRef, 0, len(refs)+len(agent.Models))
	for _, r := range refs {
		seenRef[r] = true
		allRefs = append(allRefs, r)
	}
	for _, r := range agent.Models {
		if !seenRef[r] {
			seenRef[r] = true
			allRefs = append(allRefs, r)
		}
	}

	// Build candidate list, tracking disabled/hidden matches so we
	// return a clear 403 Forbidden if the requested model/key/provider is disabled or hidden.
	var exactMatches []resolvedRoute
	var qualifiedMatches []resolvedRoute
	var disabledReason string

	for _, ref := range allRefs {
		p, k, m := lookupModel(d, ref)
		if p == nil || k == nil || m == nil {
			continue
		}
		isQualified := reqModel == p.Name+"/"+k.Name+"/"+m.ID ||
			reqModel == p.Name+"/"+m.ID ||
			reqModel == d.FormatModelRef(ref) ||
			reqModel == k.ID+"/"+m.ID
		isExact := reqModel == m.ID
		if !isQualified && !isExact {
			continue
		}
		if hidden[ref] {
			disabledReason = fmt.Sprintf("model %q is hidden for agent %q", m.ID, agent.Ref())
			continue
		}
		if p.Disabled {
			disabledReason = fmt.Sprintf("provider %q is disabled", p.Name)
			continue
		}
		if k.Disabled {
			disabledReason = fmt.Sprintf("key %s/%s is disabled", p.Name, k.Name)
			continue
		}
		if !m.Enabled {
			disabledReason = fmt.Sprintf("model %q is disabled", m.ID)
			continue
		}
		if !agent.SupportsModel(*m) {
			disabledReason = fmt.Sprintf("model %q is not compatible with agent %q protocols", m.ID, agent.Ref())
			continue
		}
		if isQualified {
			qualifiedMatches = append(qualifiedMatches, resolvedRoute{provider: p, key: k, model: m})
		} else {
			exactMatches = append(exactMatches, resolvedRoute{provider: p, key: k, model: m})
		}
	}

	candidates := qualifiedMatches
	if len(candidates) == 0 {
		candidates = exactMatches
	}
	if len(candidates) == 0 {
		if disabledReason != "" {
			return nil, http.StatusForbidden, fmt.Errorf("access denied: %s", disabledReason)
		}
		return nil, http.StatusForbidden, fmt.Errorf("model %q is not enabled for agent %q", reqModel, agent.Ref())
	}

	// Filter by exact protocol match (no protocol translation!).
	var protoMatches []resolvedRoute
	for _, c := range candidates {
		if c.model.HasProtocol(proto) {
			protoMatches = append(protoMatches, c)
		}
	}
	if len(protoMatches) == 0 {
		return nil, http.StatusBadRequest, fmt.Errorf("model %q does not support protocol %q (no protocol translation)", reqModel, proto)
	}

	// Prefer agent's DefaultModel if multiple keys expose the same model ID.
	if agent.DefaultModel != nil {
		for _, c := range protoMatches {
			if c.key.ID == agent.DefaultModel.KeyID && c.model.ID == agent.DefaultModel.ModelID {
				return &c, http.StatusOK, nil
			}
		}
	}
	return &protoMatches[0], http.StatusOK, nil
}

// exposeModelID returns the model ID exposed to an agent. If multiple keys in
// the agent's effective models share the same ModelID, it disambiguates with FormatModelRef.
func exposeModelID(d *store.Data, agent *store.AgentConfig, ref store.ModelRef) string {
	count := 0
	for _, r := range d.EffectiveAgentModelRefs(agent) {
		if r.ModelID == ref.ModelID {
			count++
		}
	}
	if count > 1 {
		return d.FormatModelRef(ref)
	}
	return ref.ModelID
}

func lookupModel(d *store.Data, ref store.ModelRef) (*store.Provider, *store.Key, *store.Model) {
	p, k := d.FindKeyByID(ref.KeyID)
	if p == nil || k == nil {
		return nil, nil, nil
	}
	for i := range k.Models {
		if k.Models[i].ID == ref.ModelID {
			return p, k, &k.Models[i]
		}
	}
	return p, k, nil
}

func rewriteModelField(body []byte, newModel string) ([]byte, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	enc, err := json.Marshal(newModel)
	if err != nil {
		return nil, err
	}
	raw["model"] = enc
	return json.Marshal(raw)
}

var hopByHopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailers":            true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		if hopByHopHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

type tokenUsage struct {
	inTok      int64
	outTok     int64
	cacheRead  int64
	cacheWrite int64
}

func (u *tokenUsage) merge(other tokenUsage) {
	if other.inTok > 0 {
		u.inTok = other.inTok
	}
	if other.outTok > 0 {
		u.outTok = other.outTok
	}
	if other.cacheRead > 0 {
		u.cacheRead = other.cacheRead
	}
	if other.cacheWrite > 0 {
		u.cacheWrite = other.cacheWrite
	}
}

func streamSSE(w http.ResponseWriter, body io.Reader) (u tokenUsage, err error) {
	flusher, _ := w.(http.Flusher)
	reader := bufio.NewReaderSize(body, 32*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			if _, wErr := w.Write(line); wErr != nil {
				return u, wErr
			}
			if flusher != nil {
				flusher.Flush()
			}
			trimmed := bytes.TrimSpace(line)
			if bytes.HasPrefix(trimmed, []byte("data:")) {
				payload := bytes.TrimSpace(trimmed[5:])
				if len(payload) > 0 && !bytes.Equal(payload, []byte("[DONE]")) {
					u.merge(sniffUsage(payload))
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return u, nil
			}
			return u, readErr
		}
	}
}

func copyAndExtractUsage(w http.ResponseWriter, body io.Reader) (tokenUsage, error) {
	var buf bytes.Buffer
	const maxCapture = 2 << 20 // capture up to 2 MiB for usage sniffing
	tee := io.TeeReader(body, &limitedWriter{w: &buf, remain: maxCapture})
	if _, err := io.Copy(w, tee); err != nil {
		return tokenUsage{}, err
	}
	return sniffUsage(buf.Bytes()), nil
}

type limitedWriter struct {
	w      io.Writer
	remain int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.remain <= 0 {
		return len(p), nil
	}
	n := len(p)
	if n > l.remain {
		_, _ = l.w.Write(p[:l.remain])
		l.remain = 0
		return n, nil
	}
	_, _ = l.w.Write(p)
	l.remain -= n
	return n, nil
}

// sniffUsage extracts input/output/cache token counts from Anthropic, OpenAI
// Responses, or OpenAI Chat Completions JSON payloads / SSE events.
func sniffUsage(payload []byte) tokenUsage {
	if !bytes.Contains(payload, []byte("usage")) {
		return tokenUsage{}
	}
	type tokenDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	}
	type usageObj struct {
		InputTokens              int64         `json:"input_tokens"`
		OutputTokens             int64         `json:"output_tokens"`
		PromptTokens             int64         `json:"prompt_tokens"`
		CompletionTokens         int64         `json:"completion_tokens"`
		CacheReadInputTokens     int64         `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64         `json:"cache_creation_input_tokens"`
		InputTokensDetails       *tokenDetails `json:"input_tokens_details"`
		PromptTokensDetails      *tokenDetails `json:"prompt_tokens_details"`
	}
	var root struct {
		Usage   *usageObj `json:"usage"`
		Message *struct {
			Usage *usageObj `json:"usage"`
		} `json:"message"`
		Response *struct {
			Usage *usageObj `json:"usage"`
		} `json:"response"`
	}
	if err := json.Unmarshal(payload, &root); err != nil {
		return tokenUsage{}
	}
	var out tokenUsage
	for _, u := range []*usageObj{
		root.Usage,
		func() *usageObj {
			if root.Message != nil {
				return root.Message.Usage
			}
			return nil
		}(),
		func() *usageObj {
			if root.Response != nil {
				return root.Response.Usage
			}
			return nil
		}(),
	} {
		if u == nil {
			continue
		}
		if u.InputTokens > 0 {
			out.inTok = u.InputTokens
		} else if u.PromptTokens > 0 {
			out.inTok = u.PromptTokens
		}
		if u.OutputTokens > 0 {
			out.outTok = u.OutputTokens
		} else if u.CompletionTokens > 0 {
			out.outTok = u.CompletionTokens
		}
		if u.CacheReadInputTokens > 0 {
			out.cacheRead = u.CacheReadInputTokens
		} else if u.InputTokensDetails != nil && u.InputTokensDetails.CachedTokens > 0 {
			out.cacheRead = u.InputTokensDetails.CachedTokens
		} else if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0 {
			out.cacheRead = u.PromptTokensDetails.CachedTokens
		}
		if u.CacheCreationInputTokens > 0 {
			out.cacheWrite = u.CacheCreationInputTokens
		}
	}
	return out
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSONResponse(w, status, map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    "gateway_error",
		},
	})
}
