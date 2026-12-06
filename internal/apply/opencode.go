package apply

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent-0key/agent-0key/internal/store"
)

func planOpenCode(c adapterContext) ([]FileChange, bool, error) {
	target := c.agent.ConfigPath
	if isDir(target) {
		jsonc := filepath.Join(target, "opencode.jsonc")
		plain := filepath.Join(target, "opencode.json")
		_, errJSONC := os.Stat(jsonc)
		_, errJSON := os.Stat(plain)
		if errJSON == nil && errJSONC != nil {
			target = plain
		} else {
			target = jsonc
		}
	}

	before, mode, err := readExistingFile(target, 0o600)
	if err != nil {
		return nil, false, err
	}

	after := before
	if c.direct {
		// In direct mode, split by provider+key since apiKey is provider-level in opencode.
		type group struct {
			id       string
			baseURL  string
			apiKey   string
			models   map[string]any
			firstRef resolvedModel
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
					id:       pid,
					baseURL:  strings.TrimRight(m.Provider.URL, "/") + "/v1",
					apiKey:   secret,
					models:   map[string]any{},
					firstRef: m,
				}
				groups[pid] = g
				order = append(order, pid)
			}
			g.models[m.Model.ID] = buildOpenCodeModel(m.Model, m.Model.ID, m.Provider.Name+"/"+m.Model.ID)
		}
		for _, pid := range order {
			g := groups[pid]
			provObj := map[string]any{
				"name": "agent-0key (" + g.firstRef.Provider.Name + ")",
				"settings": map[string]any{
					"baseURL": g.baseURL,
					"apiKey":  g.apiKey,
				},
				"models": g.models,
			}
			after, err = setJSONCPath(after, provObj, "providers", pid)
			if err != nil {
				return nil, false, err
			}
		}
		if def := c.defaultModel(); def != nil {
			pid := "0key-" + def.Provider.Name + "-" + def.Key.Name
			after, err = setJSONCPath(after, pid+"/"+def.Model.ID, "model")
			if err != nil {
				return nil, false, err
			}
		}
	} else {
		gwKey, err := c.gatewayKey()
		if err != nil {
			return nil, false, err
		}
		modelsMap := map[string]any{}
		for _, m := range c.models {
			modelsMap[m.ExposedID] = buildOpenCodeModel(m.Model, m.ExposedID, m.Provider.Name+"/"+m.Model.ID)
		}
		provObj := map[string]any{
			"name": "agent-0key",
			"settings": map[string]any{
				"baseURL": c.gatewayBaseV1(),
				"apiKey":  gwKey,
			},
			"models": modelsMap,
		}
		after, err = setJSONCPath(after, provObj, "providers", "0key")
		if err != nil {
			return nil, false, err
		}
		if def := c.defaultModel(); def != nil {
			after, err = setJSONCPath(after, "0key/"+def.ExposedID, "model")
			if err != nil {
				return nil, false, err
			}
		}
	}

	return []FileChange{{
		Path:   target,
		Before: before,
		After:  after,
		Mode:   mode,
	}}, false, nil // opencode hot-reloads with 100ms debounce
}

func buildOpenCodeModel(m *store.Model, exposedID, displayName string) map[string]any {
	pkg := "@opencode/ai/providers/openai-compatible"
	switch m.PrimaryProtocol() {
	case store.ProtoAnthropic:
		pkg = "@opencode/ai/providers/anthropic-compatible"
	case store.ProtoResponses:
		pkg = "@opencode/ai/providers/openai-compatible-responses"
	case store.ProtoChat:
		pkg = "@opencode/ai/providers/openai-compatible"
	}

	ctxWin := m.ContextWindow
	if ctxWin <= 0 {
		ctxWin = 200000
	}
	maxOut := m.MaxTokens
	if maxOut <= 0 {
		maxOut = 16384
	}
	inputs := m.Input
	if len(inputs) == 0 {
		inputs = []string{"text"}
	}

	return map[string]any{
		"name":    displayName,
		"modelID": exposedID,
		"package": pkg,
		"capabilities": map[string]any{
			"tools":  true,
			"input":  inputs,
			"output": []string{"text"},
			"reasoning": map[string]any{
				"supported": m.Reasoning,
			},
		},
		"limit": map[string]any{
			"context": ctxWin,
			"output":  maxOut,
		},
	}
}

// Keep fmt imported cleanly if needed in future error wrapping.
var _ = fmt.Sprintf
