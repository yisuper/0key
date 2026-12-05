package apply

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

func planCodex(c adapterContext) ([]FileChange, bool, error) {
	target := c.agent.ConfigPath
	if isDir(target) {
		if c.agent.Profile != "" {
			target = filepath.Join(target, c.agent.Profile+".config.toml")
		} else {
			target = filepath.Join(target, "config.toml")
		}
	}

	before, mode, err := readExistingFile(target, 0o600)
	if err != nil {
		return nil, false, err
	}

	def := c.defaultModel()

	var providerBlock strings.Builder
	providerBlock.WriteString("[model_providers.0key]\n")
	providerBlock.WriteString("name = \"agent-0key\"\n")
	if c.direct {
		if def == nil {
			return nil, false, fmt.Errorf("codex direct mode requires at least one enabled Responses model")
		}
		realKey, err := c.upstreamKey(def)
		if err != nil {
			return nil, false, err
		}
		fmt.Fprintf(&providerBlock, "base_url = %s\n", strconv.Quote(strings.TrimRight(def.Provider.URL, "/")+"/v1"))
		providerBlock.WriteString("wire_api = \"responses\"\n")
		fmt.Fprintf(&providerBlock, "experimental_bearer_token = %s\n", strconv.Quote(realKey))
	} else {
		fmt.Fprintf(&providerBlock, "base_url = %s\n", strconv.Quote(c.gatewayBaseV1()))
		providerBlock.WriteString("wire_api = \"responses\"\n")
		fmt.Fprintf(&providerBlock, "model_catalog_url = %s\n", strconv.Quote(fmt.Sprintf("%s/0key/catalog/%s", c.gatewayBaseNoV1(), c.agent.ID)))
		providerBlock.WriteString("\n[model_providers.0key.auth]\n")
		fmt.Fprintf(&providerBlock, "command = %s\n", strconv.Quote(c.binaryPath))
		fmt.Fprintf(&providerBlock, "args = [\"token\", %s]\n", strconv.Quote(c.agent.ID))
	}

	modelVal := ""
	if def != nil {
		modelVal = def.ExposedID
	}

	after := patchCodexTOML(before, modelVal, providerBlock.String())
	return []FileChange{{
		Path:   target,
		Before: before,
		After:  after,
		Mode:   mode,
	}}, true, nil // Codex requires restart or new session
}

// patchCodexTOML updates top-level model_provider & model and replaces any
// existing [model_providers.0key] / [model_providers.0key.auth] tables while
// preserving user comments and all unrelated tables.
func patchCodexTOML(src, model, providerSection string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	// Remove trailing empty element from Split if src ended with \n.
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	var topLines []string
	var bodyLines []string

	inHeader := true
	skipTable := false
	foundModelProvider := false
	foundModel := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inHeader = false
			tableName := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if tableName == "model_providers.0key" || strings.HasPrefix(tableName, "model_providers.0key.") {
				skipTable = true
				continue
			}
			skipTable = false
			bodyLines = append(bodyLines, line)
			continue
		}
		if skipTable {
			continue
		}
		if inHeader {
			key, _, hasEq := strings.Cut(trimmed, "=")
			if hasEq && !strings.HasPrefix(trimmed, "#") {
				k := strings.TrimSpace(key)
				if k == "model_provider" {
					topLines = append(topLines, `model_provider = "0key"`)
					foundModelProvider = true
					continue
				}
				if k == "model" && model != "" {
					topLines = append(topLines, "model = "+strconv.Quote(model))
					foundModel = true
					continue
				}
			}
			topLines = append(topLines, line)
		} else {
			bodyLines = append(bodyLines, line)
		}
	}

	if !foundModelProvider {
		topLines = append([]string{`model_provider = "0key"`}, topLines...)
	}
	if model != "" && !foundModel {
		// Insert right after model_provider if possible.
		inserted := false
		out := make([]string, 0, len(topLines)+1)
		for _, l := range topLines {
			out = append(out, l)
			if !inserted && strings.HasPrefix(strings.TrimSpace(l), "model_provider") {
				out = append(out, "model = "+strconv.Quote(model))
				inserted = true
			}
		}
		if !inserted {
			out = append(out, "model = "+strconv.Quote(model))
		}
		topLines = out
	}

	// Trim trailing blank lines from topLines and bodyLines.
	for len(topLines) > 0 && strings.TrimSpace(topLines[len(topLines)-1]) == "" {
		topLines = topLines[:len(topLines)-1]
	}
	for len(bodyLines) > 0 && strings.TrimSpace(bodyLines[len(bodyLines)-1]) == "" {
		bodyLines = bodyLines[:len(bodyLines)-1]
	}

	var result strings.Builder
	if len(topLines) > 0 {
		result.WriteString(strings.Join(topLines, "\n"))
		result.WriteString("\n")
	}
	if len(bodyLines) > 0 {
		if result.Len() > 0 {
			result.WriteString("\n")
		}
		result.WriteString(strings.Join(bodyLines, "\n"))
		result.WriteString("\n")
	}
	if result.Len() > 0 {
		result.WriteString("\n")
	}
	result.WriteString(strings.TrimRight(providerSection, "\n"))
	result.WriteString("\n")
	return result.String()
}
