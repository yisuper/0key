package apply

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

func planClaude(c adapterContext) ([]FileChange, bool, error) {
	target := c.agent.ConfigPath
	if isDir(target) {
		target = filepath.Join(target, "settings.json")
	}

	before, mode, err := readExistingFile(target, 0o600)
	if err != nil {
		return nil, false, err
	}

	doc := map[string]any{}
	if strings.TrimSpace(before) != "" {
		if err := json.Unmarshal([]byte(before), &doc); err != nil {
			return nil, false, fmt.Errorf("parse %s: %w", target, err)
		}
	}

	envMap, _ := doc["env"].(map[string]any)
	if envMap == nil {
		envMap = map[string]any{}
	}

	// Remove env.ANTHROPIC_MODEL so it doesn't shadow top-level model or /model.
	delete(envMap, "ANTHROPIC_MODEL")

	def := c.defaultModel()
	if c.direct {
		if def == nil {
			return nil, false, fmt.Errorf("claude-code direct mode requires at least one enabled Anthropic model")
		}
		realKey, err := c.upstreamKey(def)
		if err != nil {
			return nil, false, err
		}
		envMap["ANTHROPIC_BASE_URL"] = strings.TrimRight(def.Provider.URL, "/")
		envMap["ANTHROPIC_API_KEY"] = realKey
		delete(doc, "apiKeyHelper")
	} else {
		envMap["ANTHROPIC_BASE_URL"] = c.gatewayBaseNoV1()
		delete(envMap, "ANTHROPIC_API_KEY")
		delete(envMap, "ANTHROPIC_AUTH_TOKEN")
		doc["apiKeyHelper"] = fmt.Sprintf("%s token %s", c.binaryPath, c.agent.ID)
	}

	if def != nil {
		doc["model"] = def.ExposedID
	}

	// Optional tier mappings (opus, sonnet, haiku).
	tierEnvKeys := map[string]string{
		"opus":   "ANTHROPIC_DEFAULT_OPUS_MODEL",
		"sonnet": "ANTHROPIC_DEFAULT_SONNET_MODEL",
		"haiku":  "ANTHROPIC_DEFAULT_HAIKU_MODEL",
	}
	for tier, envKey := range tierEnvKeys {
		if ref, ok := c.agent.TierMap[tier]; ok && ref.ModelID != "" {
			exposed := ref.ModelID
			for _, m := range c.models {
				if m.Ref == ref {
					exposed = m.ExposedID
					break
				}
			}
			envMap[envKey] = exposed
		} else {
			delete(envMap, envKey)
		}
	}

	doc["env"] = envMap

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, false, err
	}
	return []FileChange{{
		Path:   target,
		Before: before,
		After:  ensureTrailingNewline(out),
		Mode:   mode,
	}}, true, nil // apiKeyHelper and top-level model require restart
}
