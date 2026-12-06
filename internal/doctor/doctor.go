package doctor

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/store"
)

type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Issue describes one detected configuration or runtime problem.
type Issue struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Fix      string   `json:"fix,omitempty"`
}

// Report is the diagnostic result for a single agent instance.
type Report struct {
	AgentID   string          `json:"agent_id"`
	AgentName string          `json:"agent_name"`
	Type      store.AgentType `json:"type"`
	Issues    []Issue         `json:"issues"`
}

// Env allows injecting environment/filesystem context in tests.
type Env struct {
	HomeDir       string
	Cwd           string
	LookupEnv     func(string) (string, bool)
	GatewayOnline *bool // nil => auto-check via gateway.CheckHealth
}

func (e *Env) fillDefaults() {
	if e.HomeDir == "" {
		e.HomeDir, _ = os.UserHomeDir()
	}
	if e.Cwd == "" {
		e.Cwd, _ = os.Getwd()
	}
	if e.LookupEnv == nil {
		e.LookupEnv = os.LookupEnv
	}
}

func (e *Env) getenv(k string) string {
	v, _ := e.LookupEnv(k)
	return v
}

// CheckAll runs doctor checks across all non-hidden (or managed) agents.
func CheckAll(s *store.Store, d *store.Data, env Env) []Report {
	env.fillDefaults()
	gwOnline := checkGatewayOnline(s, d, env)
	env.GatewayOnline = &gwOnline

	var reports []Report
	for i := range d.Agents {
		a := &d.Agents[i]
		if a.Hidden || !a.Managed {
			continue
		}
		reports = append(reports, CheckAgent(s, d, a, env))
	}
	return reports
}

// CheckAgent runs diagnostic checks for one agent instance.
func CheckAgent(s *store.Store, d *store.Data, a *store.AgentConfig, env Env) Report {
	env.fillDefaults()
	rep := Report{
		AgentID:   a.ID,
		AgentName: a.Ref(),
		Type:      a.Type,
		Issues:    []Issue{},
	}

	// 1. Gateway health check (unless direct mode).
	if !d.GatewayDisabled {
		online := checkGatewayOnline(s, d, env)
		if !online {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityError,
				Code:     "gateway_stopped",
				Message:  "Local gateway is not running",
				Fix:      "Run `0key gateway start`",
			})
		}
	}

	// 2. Model assignment check.
	if a.Managed && len(d.EffectiveAgentModelRefs(a)) == 0 {
		rep.Issues = append(rep.Issues, Issue{
			Severity: SeverityWarning,
			Code:     "no_models",
			Message:  "No models assigned to this agent",
			Fix:      fmt.Sprintf("Run `0key agent use %s <provider/model>`", a.Ref()),
		})
	}

	// 3. Skip config-file checks if ConfigPath is empty (user manages config manually).
	if a.ConfigPath == "" {
		return filterDismissedWarnings(rep, a.DismissedWarnings)
	}

	if _, err := os.Stat(a.ConfigPath); err != nil {
		rep.Issues = append(rep.Issues, Issue{
			Severity: SeverityError,
			Code:     "config_path_missing",
			Message:  fmt.Sprintf("Config path %s does not exist", shortenHome(a.ConfigPath, env.HomeDir)),
			Fix:      fmt.Sprintf("Update it with `0key agent set %s --config-path <path>` or clear it with `--config-path \"\"`", a.Ref()),
		})
		return filterDismissedWarnings(rep, a.DismissedWarnings)
	}

	switch a.Type {
	case store.AgentClaudeCode:
		checkClaude(&rep, a, env)
	case store.AgentCodex:
		checkCodex(&rep, a, env)
	case store.AgentOpenCode:
		checkOpenCode(&rep, a, env)
	case store.AgentPi:
		checkPi(&rep, a, env)
	case store.AgentDSH:
		checkDSH(&rep, a, env)
	}
	return filterDismissedWarnings(rep, a.DismissedWarnings)
}

func filterDismissedWarnings(rep Report, dismissed []string) Report {
	if len(dismissed) == 0 || len(rep.Issues) == 0 {
		return rep
	}
	skip := make(map[string]bool, len(dismissed))
	for _, code := range dismissed {
		skip[code] = true
	}
	out := make([]Issue, 0, len(rep.Issues))
	for _, iss := range rep.Issues {
		if skip[iss.Code] {
			continue
		}
		out = append(out, iss)
	}
	rep.Issues = out
	return rep
}

func checkGatewayOnline(s *store.Store, d *store.Data, env Env) bool {
	if env.GatewayOnline != nil {
		return *env.GatewayOnline
	}
	port := d.GatewayPort
	if s != nil {
		if pid, err := gateway.ReadPID(s); err == nil && pid.Port > 0 {
			port = pid.Port
		}
	}
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	_, err := gateway.CheckHealth(port)
	return err == nil
}

func checkClaude(rep *Report, a *store.AgentConfig, env Env) {
	if dir := strings.TrimSpace(env.getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		if !filepath.IsAbs(dir) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "claude_config_dir_relative",
				Message:  fmt.Sprintf("CLAUDE_CONFIG_DIR=%q is a relative path and will be ignored by Claude Code", dir),
				Fix:      findEnvFix(env.HomeDir, "CLAUDE_CONFIG_DIR", "Set CLAUDE_CONFIG_DIR to an absolute path or unset it"),
			})
		} else if !sameDir(dir, configDirOf(a.ConfigPath)) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "claude_config_dir_mismatch",
				Message:  fmt.Sprintf("CLAUDE_CONFIG_DIR=%s points to a different directory than %s", shortenHome(dir, env.HomeDir), shortenHome(a.ConfigPath, env.HomeDir)),
				Fix:      findEnvFix(env.HomeDir, "CLAUDE_CONFIG_DIR", "Unset CLAUDE_CONFIG_DIR or point this agent to that directory"),
			})
		}
	}

	if v := strings.TrimSpace(env.getenv("ANTHROPIC_MODEL")); v != "" {
		rep.Issues = append(rep.Issues, Issue{
			Severity: SeverityWarning,
			Code:     "env_anthropic_model",
			Message:  fmt.Sprintf("Shell env ANTHROPIC_MODEL=%s overrides settings.json model", v),
			Fix:      findEnvFix(env.HomeDir, "ANTHROPIC_MODEL", "Unset ANTHROPIC_MODEL in your shell profile"),
		})
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if strings.TrimSpace(env.getenv(k)) != "" {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "env_" + strings.ToLower(k),
				Message:  fmt.Sprintf("Shell env %s is set and may conflict with apiKeyHelper", k),
				Fix:      findEnvFix(env.HomeDir, k, "Unset "+k+" in your shell profile"),
			})
		}
	}

	cloudVars := []string{
		"CLAUDE_CODE_USE_BEDROCK",
		"CLAUDE_CODE_USE_VERTEX",
		"CLAUDE_CODE_USE_FOUNDRY",
		"CLAUDE_CODE_USE_ANTHROPIC_AWS",
		"CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
		"CLAUDE_CODE_USE_MANTLE",
	}
	for _, k := range cloudVars {
		if isTruthy(env.getenv(k)) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityError,
				Code:     "claude_cloud_bypass",
				Message:  fmt.Sprintf("%s is enabled and bypasses ANTHROPIC_BASE_URL", k),
				Fix:      findEnvFix(env.HomeDir, k, "Unset "+k+" in your shell profile"),
			})
		}
	}

	// Enterprise managed settings
	managedPaths := []string{"/etc/claude-code/managed-settings.json"}
	if runtime.GOOS == "darwin" {
		managedPaths = append(managedPaths, "/Library/Application Support/ClaudeCode/managed-settings.json")
	}
	for _, mp := range managedPaths {
		if fileExists(mp) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "claude_managed_settings",
				Message:  fmt.Sprintf("Enterprise managed settings found at %s (highest priority)", mp),
				Fix:      "Check whether managed-settings.json locks ANTHROPIC_BASE_URL or model",
			})
		}
	}

	// Project-level overrides (skip when cwd/.claude is the user's own config dir, e.g. cwd == $HOME)
	if env.Cwd != "" && !sameDir(filepath.Join(env.Cwd, ".claude"), configDirOf(a.ConfigPath)) {
		for _, rel := range []string{".claude/settings.local.json", ".claude/settings.json"} {
			p := filepath.Join(env.Cwd, rel)
			if fileExists(p) {
				rep.Issues = append(rep.Issues, Issue{
					Severity: SeverityWarning,
					Code:     "claude_project_settings",
					Message:  fmt.Sprintf("Project config %s may override user settings.json", shortenHome(p, env.HomeDir)),
					Fix:      "Verify it does not override env.ANTHROPIC_BASE_URL or model",
				})
			}
		}
	}
}

func checkCodex(rep *Report, a *store.AgentConfig, env Env) {
	if dir := strings.TrimSpace(env.getenv("CODEX_HOME")); dir != "" {
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityError,
				Code:     "codex_home_invalid",
				Message:  fmt.Sprintf("CODEX_HOME=%s does not exist or is not a directory (Codex will fail to start)", dir),
				Fix:      findEnvFix(env.HomeDir, "CODEX_HOME", "Create the directory or unset CODEX_HOME"),
			})
		} else if !sameDir(dir, configDirOf(a.ConfigPath)) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "codex_home_mismatch",
				Message:  fmt.Sprintf("CODEX_HOME=%s points to a different directory than %s", shortenHome(dir, env.HomeDir), shortenHome(a.ConfigPath, env.HomeDir)),
				Fix:      findEnvFix(env.HomeDir, "CODEX_HOME", "Unset CODEX_HOME or manage the CODEX_HOME instance"),
			})
		}
	}

	for _, mp := range []string{"/etc/codex/requirements.toml", "/etc/codex/managed_config.toml"} {
		if fileExists(mp) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "codex_managed_config",
				Message:  fmt.Sprintf("Managed Codex policy found at %s", mp),
				Fix:      "Check whether it locks model_provider",
			})
		}
	}

	// Check mutually exclusive fields in [model_providers.0key].
	cfgFile := a.ConfigPath
	if isDirPath(cfgFile) {
		cfgFile = filepath.Join(cfgFile, "config.toml")
	}
	if b, err := os.ReadFile(cfgFile); err == nil {
		s := string(b)
		if strings.Contains(s, "[model_providers.0key.auth]") {
			section := extractTOMLSection(s, "model_providers.0key")
			for _, bad := range []string{"env_key", "experimental_bearer_token", "requires_openai_auth"} {
				if hasTOMLKey(section, bad) {
					rep.Issues = append(rep.Issues, Issue{
						Severity: SeverityError,
						Code:     "codex_auth_conflict",
						Message:  fmt.Sprintf("[model_providers.0key] contains %q which is mutually exclusive with [model_providers.0key.auth]", bad),
						Fix:      fmt.Sprintf("Run `0key agent apply %s` to rewrite the 0key section cleanly", a.Ref()),
					})
				}
			}
		}
	}
}

func checkOpenCode(rep *Report, a *store.AgentConfig, env Env) {
	if dir := strings.TrimSpace(env.getenv("OPENCODE_CONFIG_DIR")); dir != "" {
		if !sameDir(dir, configDirOf(a.ConfigPath)) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "opencode_config_dir_mismatch",
				Message:  fmt.Sprintf("OPENCODE_CONFIG_DIR=%s points to a different directory than %s", shortenHome(dir, env.HomeDir), shortenHome(a.ConfigPath, env.HomeDir)),
				Fix:      findEnvFix(env.HomeDir, "OPENCODE_CONFIG_DIR", "Unset OPENCODE_CONFIG_DIR"),
			})
		}
	}
	if v := strings.TrimSpace(env.getenv("OPENCODE_CONFIG")); v != "" {
		rep.Issues = append(rep.Issues, Issue{
			Severity: SeverityWarning,
			Code:     "opencode_config_overlay",
			Message:  fmt.Sprintf("OPENCODE_CONFIG=%s overlays global config", shortenHome(v, env.HomeDir)),
			Fix:      findEnvFix(env.HomeDir, "OPENCODE_CONFIG", "Unset OPENCODE_CONFIG if it overrides providers.0key or model"),
		})
	}
	if strings.TrimSpace(env.getenv("OPENCODE_CONFIG_CONTENT")) != "" {
		rep.Issues = append(rep.Issues, Issue{
			Severity: SeverityWarning,
			Code:     "opencode_config_content",
			Message:  "OPENCODE_CONFIG_CONTENT is set and has higher priority than global config",
			Fix:      findEnvFix(env.HomeDir, "OPENCODE_CONFIG_CONTENT", "Unset OPENCODE_CONFIG_CONTENT"),
		})
	}

	sysDirs := []string{"/etc/opencode"}
	if runtime.GOOS == "darwin" {
		sysDirs = append(sysDirs, "/Library/Application Support/opencode")
	}
	for _, sd := range sysDirs {
		if fileExists(filepath.Join(sd, "opencode.jsonc")) || fileExists(filepath.Join(sd, "opencode.json")) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "opencode_system_config",
				Message:  fmt.Sprintf("System-managed opencode config found in %s", sd),
				Fix:      "Check whether it overrides providers.0key or model",
			})
		}
	}

	projDisabled := isTruthy(env.getenv("OPENCODE_CONFIG_PROJECT_DISABLE")) || isTruthy(env.getenv("OPENCODE_DISABLE_PROJECT_CONFIG"))
	if !projDisabled && env.Cwd != "" {
		globalDir := configDirOf(a.ConfigPath)
		for dir := filepath.Clean(env.Cwd); ; {
			if !sameDir(dir, globalDir) {
				for _, rel := range []string{"opencode.jsonc", "opencode.json", ".opencode/opencode.jsonc", ".opencode/opencode.json"} {
					p := filepath.Join(dir, rel)
					if fileExists(p) {
						rep.Issues = append(rep.Issues, Issue{
							Severity: SeverityWarning,
							Code:     "opencode_ancestor_config",
							Message:  fmt.Sprintf("Ancestor project config %s may override global config", shortenHome(p, env.HomeDir)),
							Fix:      "Verify it does not override providers.0key or model",
						})
					}
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
}

func checkPi(rep *Report, a *store.AgentConfig, env Env) {
	agentDir := configDirOf(a.ConfigPath)
	if dir := strings.TrimSpace(env.getenv("PI_CODING_AGENT_DIR")); dir != "" {
		if !sameDir(dir, agentDir) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "pi_agent_dir_mismatch",
				Message:  fmt.Sprintf("PI_CODING_AGENT_DIR=%s points to a different directory than %s", shortenHome(dir, env.HomeDir), shortenHome(agentDir, env.HomeDir)),
				Fix:      findEnvFix(env.HomeDir, "PI_CODING_AGENT_DIR", "Unset PI_CODING_AGENT_DIR"),
			})
		}
	}

	// auth.json overrides models.json apiKey exclusively if "0key" exists!
	authPath := filepath.Join(agentDir, "auth.json")
	if b, err := os.ReadFile(authPath); err == nil {
		var authDoc map[string]any
		if json.Unmarshal(b, &authDoc) == nil {
			if _, has := authDoc["0key"]; has {
				rep.Issues = append(rep.Issues, Issue{
					Severity: SeverityError,
					Code:     "pi_auth_json_override",
					Message:  fmt.Sprintf("%s contains a stored \"0key\" credential which exclusively overrides models.json apiKey", shortenHome(authPath, env.HomeDir)),
					Fix:      fmt.Sprintf("Remove the \"0key\" entry from %s", shortenHome(authPath, env.HomeDir)),
				})
			}
		}
	}

	// Check project .pi/settings.json (skip if cwd/.pi is the same as agentDir)
	if env.Cwd != "" && !sameDir(filepath.Join(env.Cwd, ".pi"), agentDir) {
		projSettings := filepath.Join(env.Cwd, ".pi", "settings.json")
		if b, err := os.ReadFile(projSettings); err == nil {
			var doc map[string]any
			if json.Unmarshal(b, &doc) == nil {
				if _, has := doc["defaultProvider"]; has {
					rep.Issues = append(rep.Issues, Issue{
						Severity: SeverityWarning,
						Code:     "pi_project_settings",
						Message:  fmt.Sprintf("Project %s sets defaultProvider and overrides global settings.json", shortenHome(projSettings, env.HomeDir)),
						Fix:      "Remove defaultProvider/defaultModel from project .pi/settings.json if unintended",
					})
				}
			}
		}
	}
}

func checkDSH(rep *Report, a *store.AgentConfig, env Env) {
	patchPath := a.ConfigPath
	if isDirPath(patchPath) {
		patchPath = filepath.Join(patchPath, "cordis.patch.yml")
	}
	profDir := filepath.Dir(patchPath)
	dshHome := profDir
	if filepath.Base(filepath.Dir(profDir)) == "profiles" {
		dshHome = filepath.Dir(filepath.Dir(profDir))
	}

	if dir := strings.TrimSpace(env.getenv("DSH_HOME")); dir != "" {
		if !sameDir(dir, dshHome) {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityWarning,
				Code:     "dsh_home_mismatch",
				Message:  fmt.Sprintf("DSH_HOME=%s points to a different directory than %s", shortenHome(dir, env.HomeDir), shortenHome(dshHome, env.HomeDir)),
				Fix:      findEnvFix(env.HomeDir, "DSH_HOME", "Unset DSH_HOME"),
			})
		}
	}

	// Global $DSH_HOME/cordis.patch.yml overrides per-profile patch!
	globalPatch := filepath.Join(dshHome, "cordis.patch.yml")
	if globalPatch != patchPath {
		if b, err := os.ReadFile(globalPatch); err == nil {
			var entries []map[string]any
			if yaml.Unmarshal(b, &entries) == nil {
				for _, e := range entries {
					if id, _ := e["id"].(string); id == "llm-pi-ai" {
						rep.Issues = append(rep.Issues, Issue{
							Severity: SeverityError,
							Code:     "dsh_global_patch_override",
							Message:  fmt.Sprintf("Global %s defines llm-pi-ai and overrides profile patch %s", shortenHome(globalPatch, env.HomeDir), shortenHome(patchPath, env.HomeDir)),
							Fix:      fmt.Sprintf("Remove the llm-pi-ai entry from %s", shortenHome(globalPatch, env.HomeDir)),
						})
						break
					}
				}
			}
		}
	}

	// Check .credentials.yaml existence, 0600 permission, and ZEROKEY_GATEWAY_KEY ref.
	credsPath := filepath.Join(dshHome, ".credentials.yaml")
	fi, err := os.Stat(credsPath)
	if err != nil {
		rep.Issues = append(rep.Issues, Issue{
			Severity: SeverityError,
			Code:     "dsh_creds_missing",
			Message:  fmt.Sprintf("%s is missing", shortenHome(credsPath, env.HomeDir)),
			Fix:      fmt.Sprintf("Run `0key agent apply %s`", a.Ref()),
		})
	} else {
		if fi.Mode().Perm()&0o077 != 0 {
			rep.Issues = append(rep.Issues, Issue{
				Severity: SeverityError,
				Code:     "dsh_creds_perm",
				Message:  fmt.Sprintf("%s has mode %04o; dsh requires 0600", shortenHome(credsPath, env.HomeDir), fi.Mode().Perm()),
				Fix:      fmt.Sprintf("Run `chmod 600 %s`", shortenHome(credsPath, env.HomeDir)),
			})
		}
		if b, err := os.ReadFile(credsPath); err == nil {
			var doc struct {
				Refs map[string]string `yaml:"refs"`
			}
			if yaml.Unmarshal(b, &doc) == nil {
				if strings.TrimSpace(doc.Refs["ZEROKEY_GATEWAY_KEY"]) == "" {
					rep.Issues = append(rep.Issues, Issue{
						Severity: SeverityError,
						Code:     "dsh_creds_key_missing",
						Message:  fmt.Sprintf("%s is missing refs.ZEROKEY_GATEWAY_KEY", shortenHome(credsPath, env.HomeDir)),
						Fix:      fmt.Sprintf("Run `0key agent apply %s`", a.Ref()),
					})
				}
			}
		}
	}

	// Legacy unimported settings.yaml
	legacy := filepath.Join(dshHome, "settings.yaml")
	if fileExists(legacy) {
		rep.Issues = append(rep.Issues, Issue{
			Severity: SeverityWarning,
			Code:     "dsh_legacy_settings",
			Message:  fmt.Sprintf("Unimported legacy %s still exists", shortenHome(legacy, env.HomeDir)),
			Fix:      "Start dsh once to migrate it or remove it",
		})
	}
}

func findEnvFix(homeDir, varName, fallback string) string {
	if homeDir == "" {
		return fallback
	}
	rcFiles := []string{
		".zshrc",
		".bashrc",
		".bash_profile",
		".profile",
		filepath.Join(".config", "fish", "config.fish"),
	}
	for _, rel := range rcFiles {
		full := filepath.Join(homeDir, rel)
		f, err := os.Open(full)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "#") {
				continue
			}
			if strings.Contains(line, varName+"=") || strings.Contains(line, "set -gx "+varName+" ") || strings.Contains(line, "set -x "+varName+" ") {
				f.Close()
				return fmt.Sprintf("remove %s from ~/%s line %d", varName, rel, lineNo)
			}
		}
		f.Close()
	}
	return fallback
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func isDirPath(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func configDirOf(path string) string {
	if isDirPath(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Dir(path))
}

func sameDir(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

func shortenHome(path, homeDir string) string {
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

func extractTOMLSection(src, name string) string {
	var out strings.Builder
	in := false
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			sec := strings.TrimSpace(t[1 : len(t)-1])
			in = sec == name
			continue
		}
		if in {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func hasTOMLKey(section, key string) bool {
	for _, line := range strings.Split(section, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if k, _, ok := strings.Cut(t, "="); ok && strings.TrimSpace(k) == key {
			return true
		}
	}
	return false
}
