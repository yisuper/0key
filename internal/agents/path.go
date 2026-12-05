package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent-0key/agent-0key/internal/store"
)

// ExpandPath expands a leading "~" using homeDir and cleans the path.
// An empty or whitespace-only input returns "".
func ExpandPath(raw, homeDir string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		if homeDir == "" {
			var err error
			homeDir, err = os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("cannot resolve home directory: %w", err)
			}
		}
		if p == "~" {
			p = homeDir
		} else {
			p = filepath.Join(homeDir, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

// ValidateConfigPath normalizes a user-supplied config path and verifies it
// exists on disk. An empty path is valid and means the user manages the
// agent's config file manually.
func ValidateConfigPath(raw string) (string, error) {
	p, err := ExpandPath(raw, "")
	if err != nil {
		return "", err
	}
	if p == "" {
		return "", nil
	}
	if _, err := os.Stat(p); err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("config path %q does not exist (leave empty to manage config manually)", p)
		}
		return "", fmt.Errorf("cannot access config path %q: %w", p, err)
	}
	return p, nil
}

// ShortenHome replaces a leading homeDir prefix with "~" for display.
func ShortenHome(path, homeDir string) string {
	if path == "" || homeDir == "" {
		return path
	}
	cleanHome := filepath.Clean(homeDir)
	cleanPath := filepath.Clean(path)
	if cleanPath == cleanHome {
		return "~"
	}
	prefix := cleanHome + string(filepath.Separator)
	if strings.HasPrefix(cleanPath, prefix) {
		return "~" + string(filepath.Separator) + strings.TrimPrefix(cleanPath, prefix)
	}
	return path
}

// IsDefaultConfigPath reports whether configPath is within the standard
// default configuration directory for agentType.
func IsDefaultConfigPath(agentType store.AgentType, configPath, profile, homeDir, xdgConfigHome string) bool {
	if configPath == "" || homeDir == "" {
		return false
	}
	clean := filepath.Clean(configPath)
	switch agentType {
	case store.AgentClaudeCode:
		base := filepath.Join(homeDir, ".claude")
		return clean == base || clean == filepath.Join(base, "settings.json") || clean == filepath.Join(base, "claude.json")
	case store.AgentCodex:
		base := filepath.Join(homeDir, ".codex")
		if profile != "" {
			return clean == filepath.Join(base, profile+".config.toml")
		}
		return clean == base || clean == filepath.Join(base, "config.toml")
	case store.AgentOpenCode:
		var bases []string
		if xdg := strings.TrimSpace(xdgConfigHome); xdg != "" {
			bases = append(bases, filepath.Join(xdg, "opencode"))
		}
		bases = append(bases, filepath.Join(homeDir, ".config", "opencode"))
		for _, base := range bases {
			if clean == base || clean == filepath.Join(base, "opencode.jsonc") || clean == filepath.Join(base, "opencode.json") {
				return true
			}
		}
		return false
	case store.AgentPi:
		base := filepath.Join(homeDir, ".pi", "agent")
		return clean == base || clean == filepath.Join(base, "models.json")
	case store.AgentDSH:
		base := filepath.Join(homeDir, ".dsh", "profiles")
		if profile != "" {
			profDir := filepath.Join(base, profile)
			return clean == profDir || clean == filepath.Join(profDir, "cordis.patch.yml")
		}
		return clean == filepath.Join(homeDir, ".dsh")
	default:
		return false
	}
}
