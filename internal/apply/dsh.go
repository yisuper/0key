package apply

import (
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/agent-0key/agent-0key/internal/store"
)

const dshGatewayCredEnv = "ZEROKEY_GATEWAY_KEY"

func planDSH(c adapterContext) ([]FileChange, bool, error) {
	patchPath := c.agent.ConfigPath
	if isDir(patchPath) {
		patchPath = filepath.Join(patchPath, "cordis.patch.yml")
	}
	dshHome := resolveDSHHomeFromPatch(patchPath)
	credsPath := filepath.Join(dshHome, ".credentials.yaml")

	patchBefore, patchMode, err := readExistingFile(patchPath, 0o600)
	if err != nil {
		return nil, false, err
	}
	credsBefore, _, err := readExistingFile(credsPath, 0o600)
	if err != nil {
		return nil, false, err
	}

	// Parse existing cordis.patch.yml (YAML list of patch entries).
	var entries []map[string]any
	if strings.TrimSpace(patchBefore) != "" {
		if err := yaml.Unmarshal([]byte(patchBefore), &entries); err != nil {
			return nil, false, fmt.Errorf("parse %s: %w", patchPath, err)
		}
	}

	// Find or create the id: llm-pi-ai entry.
	idx := -1
	for i, e := range entries {
		if id, _ := e["id"].(string); id == "llm-pi-ai" {
			idx = i
			break
		}
	}
	if idx == -1 {
		entries = append(entries, map[string]any{
			"id":     "llm-pi-ai",
			"config": map[string]any{},
		})
		idx = len(entries) - 1
	}

	cfgMap, _ := entries[idx]["config"].(map[string]any)
	if cfgMap == nil {
		cfgMap = map[string]any{}
	}
	providersMap, _ := cfgMap["providers"].(map[string]any)
	if providersMap == nil {
		providersMap = map[string]any{}
	}

	// Remove existing 0key-* routes while preserving all user-defined routes.
	for k := range providersMap {
		if k == "0key" || strings.HasPrefix(k, "0key-") {
			delete(providersMap, k)
		}
	}

	credsToWrite := map[string]string{}

	if c.direct {
		// Split by (provider, key, protocol) since dsh has no model-level api.
		type routeKey struct {
			prov  string
			key   string
			proto store.Protocol
		}
		buckets := map[routeKey][]resolvedModel{}
		var order []routeKey
		for _, m := range c.models {
			rk := routeKey{prov: m.Provider.Name, key: m.Key.Name, proto: m.Model.PrimaryProtocol()}
			if _, ok := buckets[rk]; !ok {
				order = append(order, rk)
			}
			buckets[rk] = append(buckets[rk], m)
		}
		for _, rk := range order {
			ms := buckets[rk]
			first := ms[0]
			secret, err := c.upstreamKey(&first)
			if err != nil {
				return nil, false, err
			}
			envName := sanitizeEnvName("ZEROKEY_" + rk.prov + "_" + rk.key)
			credsToWrite[envName] = secret
			api, baseURL := dshProtoSettings(rk.proto, strings.TrimRight(first.Provider.URL, "/"))
			routeName := fmt.Sprintf("0key-%s-%s-%s", rk.prov, rk.key, rk.proto)
			providersMap[routeName] = map[string]any{
				"displayName": fmt.Sprintf("0key (%s/%s)", rk.prov, rk.proto),
				"api":         api,
				"baseURL":     baseURL,
				"apiKeyEnv":   envName,
				"models":      buildDSHModels(ms, true),
			}
		}
	} else {
		gwKey, err := c.gatewayKey()
		if err != nil {
			return nil, false, err
		}
		credsToWrite[dshGatewayCredEnv] = gwKey

		byProto := map[store.Protocol][]resolvedModel{}
		for _, m := range c.models {
			p := m.Model.PrimaryProtocol()
			byProto[p] = append(byProto[p], m)
		}
		for _, proto := range []store.Protocol{store.ProtoAnthropic, store.ProtoResponses, store.ProtoChat} {
			ms := byProto[proto]
			if len(ms) == 0 {
				continue
			}
			api, baseURL := dshProtoSettings(proto, c.gatewayBaseNoV1())
			routeName := "0key-" + string(proto)
			display := map[store.Protocol]string{
				store.ProtoAnthropic: "0key (Anthropic)",
				store.ProtoResponses: "0key (Responses)",
				store.ProtoChat:      "0key (Chat)",
			}[proto]
			providersMap[routeName] = map[string]any{
				"displayName": display,
				"api":         api,
				"baseURL":     baseURL,
				"apiKeyEnv":   dshGatewayCredEnv,
				"models":      buildDSHModels(ms, false),
			}
		}
	}

	cfgMap["providers"] = providersMap
	entries[idx]["config"] = cfgMap

	// Also set default model selection if configured.
	if def := c.defaultModel(); def != nil {
		defProvider := "0key-" + string(def.Model.PrimaryProtocol())
		defModelID := def.ExposedID
		if c.direct {
			defProvider = fmt.Sprintf("0key-%s-%s-%s", def.Provider.Name, def.Key.Name, def.Model.PrimaryProtocol())
			defModelID = def.Model.ID
		}
		defIdx := -1
		for i, e := range entries {
			if id, _ := e["id"].(string); id == "agent-default-model" {
				defIdx = i
				break
			}
		}
		defEntry := map[string]any{
			"id": "agent-default-model",
			"config": map[string]any{
				"provider": defProvider,
				"model":    defModelID,
			},
		}
		if defIdx == -1 {
			entries = append(entries, defEntry)
		} else {
			entries[defIdx] = defEntry
		}
	}

	patchOut, err := yaml.Marshal(entries)
	if err != nil {
		return nil, false, err
	}

	// Update $DSH_HOME/.credentials.yaml (must be 0600!).
	credsDoc := map[string]any{}
	if strings.TrimSpace(credsBefore) != "" {
		if err := yaml.Unmarshal([]byte(credsBefore), &credsDoc); err != nil {
			return nil, false, fmt.Errorf("parse %s: %w", credsPath, err)
		}
	}
	if _, ok := credsDoc["version"]; !ok {
		credsDoc["version"] = 1
	}
	refs, _ := credsDoc["refs"].(map[string]any)
	if refs == nil {
		refs = map[string]any{}
	}
	for k, v := range credsToWrite {
		refs[k] = v
	}
	credsDoc["refs"] = refs
	credsOut, err := yaml.Marshal(credsDoc)
	if err != nil {
		return nil, false, err
	}

	return []FileChange{
		{
			Path:   patchPath,
			Before: patchBefore,
			After:  ensureTrailingNewline(patchOut),
			Mode:   patchMode,
		},
		{
			Path:   credsPath,
			Before: credsBefore,
			After:  ensureTrailingNewline(credsOut),
			Mode:   0o600, // dsh strictly enforces 0600 on .credentials.yaml
		},
	}, false, nil // dsh HMR updates volatile providers on next request
}

func resolveDSHHomeFromPatch(patchPath string) string {
	clean := filepath.Clean(patchPath)
	// Standard layout: <dshHome>/profiles/<profile>/cordis.patch.yml
	profDir := filepath.Dir(clean)
	profilesDir := filepath.Dir(profDir)
	if filepath.Base(profilesDir) == "profiles" {
		return filepath.Dir(profilesDir)
	}
	return profDir
}

func dshProtoSettings(proto store.Protocol, baseNoV1 string) (api, baseURL string) {
	switch proto {
	case store.ProtoAnthropic:
		return "anthropic-messages", baseNoV1
	case store.ProtoResponses:
		return "openai-responses", baseNoV1 + "/v1"
	default:
		return "openai-completions", baseNoV1 + "/v1"
	}
}

func buildDSHModels(ms []resolvedModel, useUpstreamID bool) []map[string]any {
	out := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		id := m.ExposedID
		if useUpstreamID {
			id = m.Model.ID
		}
		ctxWin := m.Model.ContextWindow
		if ctxWin <= 0 {
			ctxWin = 128000
		}
		maxOut := m.Model.MaxTokens
		if maxOut <= 0 {
			maxOut = 16384
		}
		inputs := m.Model.Input
		if len(inputs) == 0 {
			inputs = []string{"text"}
		}
		displayName := m.Provider.Name + "/" + m.Model.ID
		item := map[string]any{
			"id":            id,
			"name":          displayName,
			"contextWindow": ctxWin,
			"maxTokens":     maxOut,
			"input":         inputs,
		}
		if m.Model.Reasoning {
			item["reasoningEfforts"] = map[string]string{
				"low":    "low",
				"medium": "medium",
				"high":   "high",
			}
		} else {
			item["reasoningEfforts"] = false
		}
		out = append(out, item)
	}
	return out
}

func sanitizeEnvName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
