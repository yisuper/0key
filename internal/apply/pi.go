package apply

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/agent-0key/agent-0key/internal/store"
)

func planPi(c adapterContext) ([]FileChange, bool, error) {
	dir := c.agent.ConfigPath
	if !isDir(dir) {
		dir = filepath.Dir(dir)
	}
	modelsPath := filepath.Join(dir, "models.json")
	settingsPath := filepath.Join(dir, "settings.json")

	modelsBefore, modelsMode, err := readExistingFile(modelsPath, 0o600)
	if err != nil {
		return nil, false, err
	}
	settingsBefore, settingsMode, err := readExistingFile(settingsPath, 0o600)
	if err != nil {
		return nil, false, err
	}

	modelsAfter := modelsBefore
	defaultProvider := "0key"
	defaultModelID := ""

	if c.direct {
		// Group by provider+key since apiKey is provider-level in pi's models.json.
		type group struct {
			id      string
			baseURL string
			apiKey  string
			models  []map[string]any
		}
		groups := map[string]*group{}
		var order []string
		for _, m := range c.models {
			pid := "0key-" + m.Provider.Name + "-" + m.Key.Name
			g, ok := groups[pid]
			if !ok {
				secret, err := c.upstreamKey(&m)
				if err != nil {
					return nil, false, err
				}
				g = &group{
					id:      pid,
					baseURL: strings.TrimRight(m.Provider.URL, "/") + "/v1",
					apiKey:  secret,
				}
				groups[pid] = g
				order = append(order, pid)
			}
			g.models = append(g.models, buildPiModel(m.Model, m.Model.ID, m.Provider.Name+"/"+m.Model.ID, strings.TrimRight(m.Provider.URL, "/")))
		}
		for _, pid := range order {
			g := groups[pid]
			provObj := map[string]any{
				"baseUrl": g.baseURL,
				"apiKey":  g.apiKey,
				"models":  g.models,
			}
			modelsAfter, err = setJSONCPath(modelsAfter, provObj, "providers", pid)
			if err != nil {
				return nil, false, err
			}
		}
		if def := c.defaultModel(); def != nil {
			defaultProvider = "0key-" + def.Provider.Name + "-" + def.Key.Name
			defaultModelID = def.Model.ID
		}
	} else {
		items := make([]map[string]any, 0, len(c.models))
		for _, m := range c.models {
			items = append(items, buildPiModel(m.Model, m.ExposedID, m.Provider.Name+"/"+m.Model.ID, c.gatewayBaseNoV1()))
		}
		provObj := map[string]any{
			"baseUrl": c.gatewayBaseV1(),
			"apiKey":  fmt.Sprintf("!%s token %s", c.binaryPath, c.agent.ID),
			"models":  items,
		}
		modelsAfter, err = setJSONCPath(modelsAfter, provObj, "providers", "0key")
		if err != nil {
			return nil, false, err
		}
		if def := c.defaultModel(); def != nil {
			defaultModelID = def.ExposedID
		}
	}

	changes := []FileChange{{
		Path:   modelsPath,
		Before: modelsBefore,
		After:  modelsAfter,
		Mode:   modelsMode,
	}}

	// Update settings.json (strict JSON, no comments) if default model is set.
	if defaultModelID != "" {
		doc := map[string]any{}
		if strings.TrimSpace(settingsBefore) != "" {
			if err := json.Unmarshal([]byte(settingsBefore), &doc); err != nil {
				return nil, false, fmt.Errorf("parse %s: %w", settingsPath, err)
			}
		}
		doc["defaultProvider"] = defaultProvider
		doc["defaultModel"] = defaultModelID
		out, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return nil, false, err
		}
		changes = append(changes, FileChange{
			Path:   settingsPath,
			Before: settingsBefore,
			After:  ensureTrailingNewline(out),
			Mode:   settingsMode,
		})
	}

	return changes, defaultModelID != "", nil
}

func buildPiModel(m *store.Model, exposedID, displayName, anthropicBaseNoV1 string) map[string]any {
	api := "openai-completions"
	switch m.PrimaryProtocol() {
	case store.ProtoAnthropic:
		api = "anthropic-messages"
	case store.ProtoResponses:
		api = "openai-responses"
	case store.ProtoChat:
		api = "openai-completions"
	}

	ctxWin := m.ContextWindow
	if ctxWin <= 0 {
		ctxWin = 128000
	}
	maxOut := m.MaxTokens
	if maxOut <= 0 {
		maxOut = 16384
	}
	inputs := m.Input
	if len(inputs) == 0 {
		inputs = []string{"text"}
	}

	item := map[string]any{
		"id":            exposedID,
		"name":          displayName,
		"api":           api,
		"contextWindow": ctxWin,
		"maxTokens":     maxOut,
		"reasoning":     m.Reasoning,
		"input":         inputs,
	}
	// Anthropic SDK appends /v1/messages, so anthropic-messages models must
	// specify a model-level baseUrl without /v1.
	if api == "anthropic-messages" {
		item["baseUrl"] = anthropicBaseNoV1
	}
	return item
}
