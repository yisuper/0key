package agents

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/agent-0key/agent-0key/internal/store"
)

// ScanEnv abstracts filesystem/environment lookups so scanning can be tested
// deterministically without mutating process globals.
type ScanEnv struct {
	HomeDir  string
	Getenv   func(string) string
	LookPath func(string) (string, error)
}

// DefaultScanEnv returns a ScanEnv backed by the real OS environment.
func DefaultScanEnv() ScanEnv {
	home, _ := os.UserHomeDir()
	return ScanEnv{
		HomeDir:  home,
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
	}
}

func (e ScanEnv) env(key string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(key)
}

func (e ScanEnv) lookPath(bin string) string {
	if e.LookPath == nil {
		return ""
	}
	p, err := e.LookPath(bin)
	if err != nil {
		return ""
	}
	return p
}

// Discovered represents a single agent instance found on the local machine.
type Discovered struct {
	Type       store.AgentType `json:"type"`
	ConfigPath string          `json:"config_path"`
	ConfigDir  string          `json:"config_dir"`
	Profile    string          `json:"profile,omitempty"`
	Binary     string          `json:"binary,omitempty"`
	FromEnv    string          `json:"from_env,omitempty"`
}

// MovedAgent records an existing agent whose config directory/file moved to a new path.
type MovedAgent struct {
	Agent   store.AgentConfig `json:"agent"`
	OldPath string            `json:"old_path"`
	NewPath string            `json:"new_path"`
}

// ScanReport summarizes the outcome of scanning and merging into store.Data.
type ScanReport struct {
	Discovered []Discovered        `json:"discovered"`
	Added      []store.AgentConfig `json:"added"`
	Moved      []MovedAgent        `json:"moved,omitempty"`
	Existing   []store.AgentConfig `json:"existing"`
}

// Scan detects installed agent instances across default directories,
// environment-variable overrides, and multi-profile layouts.
func Scan(env ScanEnv) []Discovered {
	var found []Discovered
	found = append(found, scanClaudeCode(env)...)
	found = append(found, scanCodex(env)...)
	found = append(found, scanOpenCode(env)...)
	found = append(found, scanPi(env)...)
	found = append(found, scanDSH(env)...)
	return found
}

type dirCandidate struct {
	dir     string
	fromEnv string
}

func addUniqueDir(list []dirCandidate, raw, homeDir, fromEnv string, requireAbs bool) []dirCandidate {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return list
	}
	if requireAbs && !filepath.IsAbs(raw) {
		return list
	}
	p, err := ExpandPath(raw, homeDir)
	if err != nil || p == "" {
		return list
	}
	for _, existing := range list {
		if existing.dir == p {
			return list
		}
	}
	return append(list, dirCandidate{dir: p, fromEnv: fromEnv})
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// scanClaudeCode checks $CLAUDE_CONFIG_DIR (non-empty absolute path) and ~/.claude.
func scanClaudeCode(env ScanEnv) []Discovered {
	bin := env.lookPath("claude")
	var dirs []dirCandidate
	if env.HomeDir != "" {
		dirs = addUniqueDir(dirs, filepath.Join(env.HomeDir, ".claude"), env.HomeDir, "", false)
	}
	// Per docs/agent-config-resolution.md §2.1: CLAUDE_CONFIG_DIR must be non-empty and absolute.
	dirs = addUniqueDir(dirs, env.env("CLAUDE_CONFIG_DIR"), env.HomeDir, "CLAUDE_CONFIG_DIR", true)

	var out []Discovered
	for _, c := range dirs {
		if !isDir(c.dir) {
			continue
		}
		cfgPath := c.dir
		if p := filepath.Join(c.dir, "settings.json"); isFile(p) {
			cfgPath = p
		} else if p := filepath.Join(c.dir, "claude.json"); isFile(p) {
			cfgPath = p
		}
		out = append(out, Discovered{
			Type:       store.AgentClaudeCode,
			ConfigPath: cfgPath,
			ConfigDir:  c.dir,
			Binary:     bin,
			FromEnv:    c.fromEnv,
		})
	}
	return out
}

// scanCodex checks ~/.codex and $CODEX_HOME, including Profile-v2 files (<name>.config.toml).
func scanCodex(env ScanEnv) []Discovered {
	bin := env.lookPath("codex")
	var dirs []dirCandidate
	if env.HomeDir != "" {
		dirs = addUniqueDir(dirs, filepath.Join(env.HomeDir, ".codex"), env.HomeDir, "", false)
	}
	dirs = addUniqueDir(dirs, env.env("CODEX_HOME"), env.HomeDir, "CODEX_HOME", false)

	var out []Discovered
	for _, c := range dirs {
		if !isDir(c.dir) {
			continue
		}
		baseCfg := c.dir
		if p := filepath.Join(c.dir, "config.toml"); isFile(p) {
			baseCfg = p
		}
		out = append(out, Discovered{
			Type:       store.AgentCodex,
			ConfigPath: baseCfg,
			ConfigDir:  c.dir,
			Binary:     bin,
			FromEnv:    c.fromEnv,
		})

		// Scan Profile-v2 overlay files: <name>.config.toml
		entries, err := os.ReadDir(c.dir)
		if err != nil {
			continue
		}
		var profiles []string
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if name == "config.toml" || !strings.HasSuffix(name, ".config.toml") {
				continue
			}
			prof := strings.TrimSuffix(name, ".config.toml")
			if prof == "" || strings.ContainsAny(prof, "/ \t\n") {
				continue
			}
			profiles = append(profiles, prof)
		}
		sort.Strings(profiles)
		for _, prof := range profiles {
			out = append(out, Discovered{
				Type:       store.AgentCodex,
				ConfigPath: filepath.Join(c.dir, prof+".config.toml"),
				ConfigDir:  c.dir,
				Profile:    prof,
				Binary:     bin,
				FromEnv:    c.fromEnv,
			})
		}
	}
	return out
}

// scanOpenCode checks $XDG_CONFIG_HOME/opencode, ~/.config/opencode, and $OPENCODE_CONFIG_DIR.
func scanOpenCode(env ScanEnv) []Discovered {
	bin := env.lookPath("opencode")
	var dirs []dirCandidate
	if xdg := strings.TrimSpace(env.env("XDG_CONFIG_HOME")); xdg != "" {
		dirs = addUniqueDir(dirs, filepath.Join(xdg, "opencode"), env.HomeDir, "XDG_CONFIG_HOME", false)
	}
	if env.HomeDir != "" {
		dirs = addUniqueDir(dirs, filepath.Join(env.HomeDir, ".config", "opencode"), env.HomeDir, "", false)
	}
	dirs = addUniqueDir(dirs, env.env("OPENCODE_CONFIG_DIR"), env.HomeDir, "OPENCODE_CONFIG_DIR", false)

	var out []Discovered
	for _, c := range dirs {
		if !isDir(c.dir) {
			continue
		}
		cfgPath := c.dir
		if p := filepath.Join(c.dir, "opencode.jsonc"); isFile(p) {
			cfgPath = p
		} else if p := filepath.Join(c.dir, "opencode.json"); isFile(p) {
			cfgPath = p
		}
		out = append(out, Discovered{
			Type:       store.AgentOpenCode,
			ConfigPath: cfgPath,
			ConfigDir:  c.dir,
			Binary:     bin,
			FromEnv:    c.fromEnv,
		})
	}
	return out
}

// scanPi checks ~/.pi/agent and $PI_CODING_AGENT_DIR.
func scanPi(env ScanEnv) []Discovered {
	bin := env.lookPath("pi")
	var dirs []dirCandidate
	if env.HomeDir != "" {
		dirs = addUniqueDir(dirs, filepath.Join(env.HomeDir, ".pi", "agent"), env.HomeDir, "", false)
	}
	dirs = addUniqueDir(dirs, env.env("PI_CODING_AGENT_DIR"), env.HomeDir, "PI_CODING_AGENT_DIR", false)

	var out []Discovered
	for _, c := range dirs {
		if !isDir(c.dir) {
			continue
		}
		out = append(out, Discovered{
			Type:       store.AgentPi,
			ConfigPath: c.dir,
			ConfigDir:  c.dir,
			Binary:     bin,
			FromEnv:    c.fromEnv,
		})
	}
	return out
}

// scanDSH checks ~/.dsh and $DSH_HOME, enumerating each directory under profiles/.
func scanDSH(env ScanEnv) []Discovered {
	bin := env.lookPath("dsh")
	var dirs []dirCandidate
	if env.HomeDir != "" {
		dirs = addUniqueDir(dirs, filepath.Join(env.HomeDir, ".dsh"), env.HomeDir, "", false)
	}
	dirs = addUniqueDir(dirs, env.env("DSH_HOME"), env.HomeDir, "DSH_HOME", false)

	var out []Discovered
	for _, c := range dirs {
		profilesDir := filepath.Join(c.dir, "profiles")
		entries, err := os.ReadDir(profilesDir)
		if err != nil {
			continue
		}
		var names []string
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/ \t\n") {
				continue
			}
			names = append(names, name)
		}
		sort.Strings(names)
		for _, prof := range names {
			profDir := filepath.Join(profilesDir, prof)
			cfgPath := profDir
			if p := filepath.Join(profDir, "cordis.patch.yml"); isFile(p) {
				cfgPath = p
			}
			out = append(out, Discovered{
				Type:       store.AgentDSH,
				ConfigPath: cfgPath,
				ConfigDir:  c.dir,
				Profile:    prof,
				Binary:     bin,
				FromEnv:    c.fromEnv,
			})
		}
	}
	return out
}

// MergeScanned reconciles discovered instances into d.Agents.
//   - Phase 1 (exact path/dir match): existing instances keep their ID, Name,
//     Managed, Hidden, GatewayKeyRef, and model settings. Because still-existing
//     paths are claimed first, copying a config directory to another valid
//     location keeps both instances independent.
//   - Phase 2 (move detection by 0key fingerprint): for remaining unmatched
//     discoveries, if an unmatched existing instance of the same (Type, Profile)
//     has a missing ConfigPath on disk AND the new config file contains that
//     instance's immutable ID (e.g. `agent-0key token <id>`) or its dedicated
//     gateway key (via getSecret, optional), it is treated as a move and its
//     ConfigPath is updated while preserving all settings.
//   - Remaining unmatched discoveries are added with Source=AgentSourceScanned,
//     Managed=false, Hidden=false. Sibling profiles sharing the same Type and
//     ConfigDir share the same base Name.
func MergeScanned(d *store.Data, found []Discovered, getSecret func(ref string) (string, error)) (ScanReport, error) {
	report := ScanReport{Discovered: found}

	// Track base Name assigned to each (Type, ConfigDir) group so sibling
	// profiles (e.g. dsh/web and dsh/desktop) share the same Name.
	type dirKey struct {
		agentType store.AgentType
		configDir string
	}
	groupName := map[dirKey]string{}
	for _, a := range d.Agents {
		if a.ConfigPath == "" {
			continue
		}
		groupName[dirKey{a.Type, inferConfigDir(a.Type, a.ConfigPath, a.Profile)}] = a.Name
	}

	// Phase 1: exact path / config-dir match.
	matchedAgentIDs := map[string]bool{}
	var unmatched []Discovered
	for _, item := range found {
		if existing := findMatchingAgent(d, item); existing != nil && !matchedAgentIDs[existing.ID] {
			// If the config file appeared inside a previously bare directory, refine ConfigPath.
			if existing.ConfigPath != item.ConfigPath && isFile(item.ConfigPath) && isDir(existing.ConfigPath) {
				existing.ConfigPath = item.ConfigPath
			}
			matchedAgentIDs[existing.ID] = true
			groupName[dirKey{item.Type, item.ConfigDir}] = existing.Name
			report.Existing = append(report.Existing, *existing)
			continue
		}
		unmatched = append(unmatched, item)
	}

	// Phase 2: detect moves via 0key config fingerprint (immutable ID or gateway key),
	// then register any remaining discoveries as new instances.
	for _, item := range unmatched {
		if moved := findMovedAgentByFingerprint(d, item, matchedAgentIDs, getSecret); moved != nil {
			oldPath := moved.ConfigPath
			moved.ConfigPath = item.ConfigPath
			matchedAgentIDs[moved.ID] = true
			groupName[dirKey{item.Type, item.ConfigDir}] = moved.Name
			report.Moved = append(report.Moved, MovedAgent{
				Agent:   *moved,
				OldPath: oldPath,
				NewPath: item.ConfigPath,
			})
			continue
		}

		dk := dirKey{item.Type, item.ConfigDir}
		name, ok := groupName[dk]
		if !ok || d.FindAgentByNameProfile(name, item.Profile) != nil {
			name = pickUniqueName(d, string(item.Type), item.Profile)
			groupName[dk] = name
		}

		cfg, err := d.AddAgent(name, item.Type, item.ConfigPath, item.Profile, store.AgentSourceScanned)
		if err != nil {
			return report, fmt.Errorf("register scanned %s (%s): %w", item.Type, item.ConfigPath, err)
		}
		placeAgentAdjacently(d, cfg.ID, item.Type, item.ConfigDir)
		matchedAgentIDs[cfg.ID] = true
		report.Added = append(report.Added, cfg)
	}
	return report, nil
}

// placeAgentAdjacently moves the newly appended agent (with id) right after
// the last existing agent sharing the same (type, configDir), or falling back
// to the last agent of the same type, so same-type paths and same-path profiles
// stay grouped by default without overriding later manual reordering.
func placeAgentAdjacently(d *store.Data, id string, agentType store.AgentType, configDir string) {
	n := len(d.Agents)
	if n <= 1 || d.Agents[n-1].ID != id {
		return
	}
	insertAfter := -1
	sameTypeIdx := -1
	for i := 0; i < n-1; i++ {
		if d.Agents[i].Type != agentType {
			continue
		}
		sameTypeIdx = i
		existingDir := filepath.Dir(d.Agents[i].ConfigPath)
		if d.Agents[i].ConfigPath == configDir || existingDir == configDir {
			insertAfter = i
		}
	}
	if insertAfter == -1 {
		insertAfter = sameTypeIdx
	}
	if insertAfter == -1 || insertAfter == n-2 {
		return
	}
	added := d.Agents[n-1]
	copy(d.Agents[insertAfter+2:], d.Agents[insertAfter+1:n-1])
	d.Agents[insertAfter+1] = added
}

const maxEvidenceBytes = 2 << 20 // 2 MiB

// findMovedAgentByFingerprint checks whether item's config files contain the
// immutable ID or dedicated gateway key of a missing (unmatched) existing agent
// with the same Type and Profile.
func findMovedAgentByFingerprint(d *store.Data, item Discovered, matchedAgentIDs map[string]bool, getSecret func(ref string) (string, error)) *store.AgentConfig {
	var candidates []*store.AgentConfig
	for i := range d.Agents {
		a := &d.Agents[i]
		if matchedAgentIDs[a.ID] || a.Type != item.Type || a.Profile != item.Profile || a.ConfigPath == "" {
			continue
		}
		// Only consider agents whose old path no longer exists on disk.
		if _, err := os.Stat(a.ConfigPath); err == nil || !os.IsNotExist(err) {
			continue
		}
		candidates = append(candidates, a)
	}
	if len(candidates) == 0 {
		return nil
	}

	evidence := readConfigEvidence(item)
	if len(evidence) == 0 {
		return nil
	}

	var matched *store.AgentConfig
	for _, a := range candidates {
		hit := false
		if a.ID != "" && bytes.Contains(evidence, []byte(a.ID)) {
			hit = true
		} else if getSecret != nil && a.GatewayKeyRef != "" {
			if secret, err := getSecret(a.GatewayKeyRef); err == nil && secret != "" {
				if bytes.Contains(evidence, []byte(secret)) {
					hit = true
				}
			}
		}
		if hit {
			if matched != nil {
				// Ambiguous: multiple missing agents match the same file.
				return nil
			}
			matched = a
		}
	}
	return matched
}

// readConfigEvidence reads the relevant config file(s) for a discovered agent
// so move detection can look for 0key identifiers (agent ID or gateway key).
func readConfigEvidence(item Discovered) []byte {
	var files []string
	if isFile(item.ConfigPath) {
		files = append(files, item.ConfigPath)
	}
	switch item.Type {
	case store.AgentPi:
		files = append(files, filepath.Join(item.ConfigDir, "models.json"))
	case store.AgentDSH:
		files = append(files, filepath.Join(item.ConfigDir, ".credentials.yaml"))
	}

	var buf bytes.Buffer
	seen := map[string]bool{}
	for _, f := range files {
		clean := filepath.Clean(f)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		data, err := readLimitedFile(clean, maxEvidenceBytes)
		if err != nil || len(data) == 0 {
			continue
		}
		buf.Write(data)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func readLimitedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func findMatchingAgent(d *store.Data, item Discovered) *store.AgentConfig {
	if a := d.FindAgentByTypePathProfile(item.Type, item.ConfigPath, item.Profile); a != nil {
		return a
	}
	// Also match if an existing agent points to the same config directory (e.g.
	// ~/.claude vs ~/.claude/settings.json, or ~/.dsh/profiles/web vs cordis.patch.yml).
	for i := range d.Agents {
		a := &d.Agents[i]
		if a.Type != item.Type || a.Profile != item.Profile || a.ConfigPath == "" {
			continue
		}
		if inferConfigDir(a.Type, a.ConfigPath, a.Profile) == item.ConfigDir {
			return a
		}
	}
	return nil
}

func inferConfigDir(agentType store.AgentType, configPath, profile string) string {
	clean := filepath.Clean(configPath)
	switch agentType {
	case store.AgentDSH:
		// <dshHome>/profiles/<profile>/cordis.patch.yml -> <dshHome>
		if filepath.Base(clean) == "cordis.patch.yml" {
			clean = filepath.Dir(clean)
		}
		if profile != "" && filepath.Base(clean) == profile && filepath.Base(filepath.Dir(clean)) == "profiles" {
			return filepath.Dir(filepath.Dir(clean))
		}
		return clean
	case store.AgentPi:
		if filepath.Base(clean) == "models.json" || filepath.Base(clean) == "settings.json" {
			return filepath.Dir(clean)
		}
		return clean
	default:
		if isDir(clean) {
			return clean
		}
		// Even if the file was deleted since last scan, infer parent directory for known filenames.
		base := filepath.Base(clean)
		if strings.HasSuffix(base, ".json") || strings.HasSuffix(base, ".jsonc") || strings.HasSuffix(base, ".toml") || strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml") {
			return filepath.Dir(clean)
		}
		return clean
	}
}

func pickUniqueName(d *store.Data, base, profile string) string {
	if d.FindAgentByNameProfile(base, profile) == nil && !nameTakenByOtherDir(d, base, profile) {
		return base
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s-%d", base, n)
		if d.FindAgentByNameProfile(cand, profile) == nil {
			return cand
		}
	}
}

func nameTakenByOtherDir(d *store.Data, name, profile string) bool {
	if profile == "" {
		return slices.ContainsFunc(d.Agents, func(a store.AgentConfig) bool {
			return a.Name == name
		})
	}
	return d.FindAgentByNameProfile(name, profile) != nil
}
