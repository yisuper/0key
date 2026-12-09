package nativehost

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/agent-0key/agent-0key/internal/store"
)

// Manifest is the Chromium Native Messaging Host manifest schema.
type Manifest struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}

// InstallResult describes a single browser's Native Messaging registration.
type InstallResult struct {
	Browser        string   `json:"browser"`
	ManifestPath   string   `json:"manifest_path"`
	LauncherPath   string   `json:"launcher_path"`
	BinaryPath     string   `json:"binary_path"`
	AllowedOrigins []string `json:"allowed_origins"`
}

// BrowserStatus reports whether a browser has the Native Messaging manifest installed.
type BrowserStatus struct {
	Browser        string   `json:"browser"`
	Installed      bool     `json:"installed"`
	ManifestPath   string   `json:"manifest_path"`
	LauncherPath   string   `json:"launcher_path,omitempty"`
	AllowedOrigins []string `json:"allowed_origins,omitempty"`
	Error          string   `json:"error,omitempty"`
}

var chromeExtIDRe = regexp.MustCompile(`^[a-p]{32}$`)

// ValidateExtensionID validates a Chromium extension ID (32 lowercase letters a-p).
func ValidateExtensionID(id string) (string, error) {
	clean := strings.TrimSpace(strings.ToLower(id))
	clean = strings.TrimPrefix(clean, "chrome-extension://")
	clean = strings.TrimSuffix(clean, "/")
	if !chromeExtIDRe.MatchString(clean) {
		return "", fmt.Errorf("invalid Chromium extension ID %q (expected 32 lowercase letters a-p)", id)
	}
	return clean, nil
}

// SupportedBrowsers returns the supported Chromium-based browser keys for the current OS.
func SupportedBrowsers() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"chrome", "edge", "chromium", "brave", "arc"}
	case "windows":
		return []string{"chrome", "edge", "chromium", "brave"}
	default:
		return []string{"chrome", "edge", "chromium", "brave"}
	}
}

// ManifestPathFor returns the OS-specific Native Messaging manifest path for a browser.
func ManifestPathFor(browser string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	b := strings.ToLower(strings.TrimSpace(browser))
	fileName := HostName + ".json"

	switch runtime.GOOS {
	case "darwin":
		base := filepath.Join(home, "Library", "Application Support")
		switch b {
		case "chrome":
			return filepath.Join(base, "Google", "Chrome", "NativeMessagingHosts", fileName), nil
		case "chromium":
			return filepath.Join(base, "Chromium", "NativeMessagingHosts", fileName), nil
		case "edge":
			return filepath.Join(base, "Microsoft Edge", "NativeMessagingHosts", fileName), nil
		case "brave":
			return filepath.Join(base, "BraveSoftware", "Brave-Browser", "NativeMessagingHosts", fileName), nil
		case "arc":
			return filepath.Join(base, "Arc", "User Data", "NativeMessagingHosts", fileName), nil
		default:
			return "", fmt.Errorf("unsupported browser %q on macOS (supported: %s)", browser, strings.Join(SupportedBrowsers(), ", "))
		}

	case "windows":
		dir, err := store.ResolveDir()
		if err != nil {
			return "", err
		}
		switch b {
		case "chrome", "edge", "chromium", "brave":
			return filepath.Join(dir, "native-host", b+"-"+fileName), nil
		default:
			return "", fmt.Errorf("unsupported browser %q on Windows (supported: %s)", browser, strings.Join(SupportedBrowsers(), ", "))
		}

	default: // linux and other unix
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if strings.TrimSpace(cfg) == "" {
			cfg = filepath.Join(home, ".config")
		}
		switch b {
		case "chrome":
			return filepath.Join(cfg, "google-chrome", "NativeMessagingHosts", fileName), nil
		case "chromium":
			return filepath.Join(cfg, "chromium", "NativeMessagingHosts", fileName), nil
		case "edge":
			return filepath.Join(cfg, "microsoft-edge", "NativeMessagingHosts", fileName), nil
		case "brave":
			return filepath.Join(cfg, "BraveSoftware", "Brave-Browser", "NativeMessagingHosts", fileName), nil
		default:
			return "", fmt.Errorf("unsupported browser %q on Linux (supported: %s)", browser, strings.Join(SupportedBrowsers(), ", "))
		}
	}
}

// ResolveBinaryPath resolves the absolute path to the 0key executable.
func ResolveBinaryPath(override string) (string, error) {
	bin := strings.TrimSpace(override)
	if bin == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolve executable path: %w", err)
		}
		bin = exe
	}
	abs, err := filepath.Abs(bin)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("binary path %q not accessible: %w", abs, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("binary path %q is a directory", abs)
	}
	return abs, nil
}

// extraLinuxManifestPaths returns additional NativeMessagingHosts manifest paths
// for Snap-packaged Chromium browsers on Ubuntu/Linux when those browser profiles exist.
func extraLinuxManifestPaths(browser string) []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	fileName := HostName + ".json"
	var candidates []string
	switch strings.ToLower(strings.TrimSpace(browser)) {
	case "chromium":
		candidates = append(candidates,
			filepath.Join(home, "snap", "chromium", "common", "chromium"),
			filepath.Join(home, ".var", "app", "org.chromium.Chromium", "config", "chromium"),
		)
	case "chrome":
		candidates = append(candidates,
			filepath.Join(home, ".var", "app", "com.google.Chrome", "config", "google-chrome"),
		)
	case "brave":
		candidates = append(candidates,
			filepath.Join(home, "snap", "brave", "current", ".config", "BraveSoftware", "Brave-Browser"),
			filepath.Join(home, ".var", "app", "com.brave.Browser", "config", "BraveSoftware", "Brave-Browser"),
		)
	case "edge":
		candidates = append(candidates,
			filepath.Join(home, ".var", "app", "com.microsoft.Edge", "config", "microsoft-edge"),
		)
	}
	var out []string
	for _, base := range candidates {
		if fi, err := os.Stat(base); err == nil && fi.IsDir() {
			out = append(out, filepath.Join(base, "NativeMessagingHosts", fileName))
		}
	}
	return out
}

// WriteLauncher writes the OS-appropriate wrapper script that invokes "<binary> native-host".
// Chromium Native Messaging manifests require "path" to be an executable with no arguments.
func WriteLauncher(dataDir, binaryPath string) (string, error) {
	hostDir := filepath.Join(dataDir, "native-host")
	if err := os.MkdirAll(hostDir, 0o755); err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		launcher := filepath.Join(hostDir, "0key-native-host.cmd")
		content := fmt.Sprintf("@echo off\r\n\"%s\" native-host %%*\r\n", binaryPath)
		if err := os.WriteFile(launcher, []byte(content), 0o755); err != nil {
			return "", err
		}
		return launcher, nil
	}
	launcher := filepath.Join(hostDir, "0key-native-host.sh")
	escaped := strings.ReplaceAll(binaryPath, "'", "'\\''")
	content := fmt.Sprintf("#!/bin/sh\nexec '%s' native-host \"$@\"\n", escaped)
	if err := os.WriteFile(launcher, []byte(content), 0o755); err != nil {
		return "", err
	}
	if err := os.Chmod(launcher, 0o755); err != nil {
		return "", err
	}
	return launcher, nil
}

// Install registers the Native Messaging host manifest for one or more browsers.
// If existing manifest has other allowed_origins, they are preserved unless replaceOrigins is true.
func Install(browsers []string, extensionIDs []string, binaryOverride string, replaceOrigins bool) ([]InstallResult, error) {
	if len(extensionIDs) == 0 {
		return nil, fmt.Errorf("at least one extension ID is required (--id)")
	}
	origins := make([]string, 0, len(extensionIDs))
	seenOrigins := map[string]bool{}
	for _, rawID := range extensionIDs {
		id, err := ValidateExtensionID(rawID)
		if err != nil {
			return nil, err
		}
		origin := fmt.Sprintf("chrome-extension://%s/", id)
		if !seenOrigins[origin] {
			seenOrigins[origin] = true
			origins = append(origins, origin)
		}
	}

	targetBrowsers, err := expandBrowsers(browsers)
	if err != nil {
		return nil, err
	}

	binaryPath, err := ResolveBinaryPath(binaryOverride)
	if err != nil {
		return nil, err
	}

	dataDir, err := store.ResolveDir()
	if err != nil {
		return nil, err
	}
	launcherPath, err := WriteLauncher(dataDir, binaryPath)
	if err != nil {
		return nil, err
	}

	results := make([]InstallResult, 0, len(targetBrowsers))
	for _, browser := range targetBrowsers {
		manifestPath, err := ManifestPathFor(browser)
		if err != nil {
			return nil, err
		}

		mergedOrigins := append([]string(nil), origins...)
		if !replaceOrigins {
			if existing, readErr := readManifest(manifestPath); readErr == nil {
				for _, orig := range existing.AllowedOrigins {
					if !seenOrigins[orig] {
						mergedOrigins = append(mergedOrigins, orig)
					}
				}
			}
		}
		sort.Strings(mergedOrigins)

		m := Manifest{
			Name:           HostName,
			Description:    "0key Companion Native Messaging Host",
			Path:           launcherPath,
			Type:           "stdio",
			AllowedOrigins: mergedOrigins,
		}

		if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
			return nil, fmt.Errorf("create manifest directory for %s: %w", browser, err)
		}
		raw, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return nil, err
		}
		raw = append(raw, '\n')
		if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
			return nil, fmt.Errorf("write manifest for %s: %w", browser, err)
		}
		for _, extraPath := range extraLinuxManifestPaths(browser) {
			if err := os.MkdirAll(filepath.Dir(extraPath), 0o755); err == nil {
				_ = os.WriteFile(extraPath, raw, 0o644)
			}
		}
		if err := registerPlatformHost(browser, manifestPath); err != nil {
			return nil, fmt.Errorf("register native host for %s: %w", browser, err)
		}

		results = append(results, InstallResult{
			Browser:        browser,
			ManifestPath:   manifestPath,
			LauncherPath:   launcherPath,
			BinaryPath:     binaryPath,
			AllowedOrigins: mergedOrigins,
		})
	}
	return results, nil
}

// Uninstall removes the Native Messaging host manifest for the specified browsers.
func Uninstall(browsers []string) ([]string, error) {
	targetBrowsers, err := expandBrowsers(browsers)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, browser := range targetBrowsers {
		manifestPath, err := ManifestPathFor(browser)
		if err != nil {
			return nil, err
		}
		if err := unregisterPlatformHost(browser); err != nil {
			return nil, err
		}
		if err := os.Remove(manifestPath); err == nil {
			removed = append(removed, manifestPath)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		for _, extraPath := range extraLinuxManifestPaths(browser) {
			if err := os.Remove(extraPath); err == nil {
				removed = append(removed, extraPath)
			}
		}
	}
	return removed, nil
}

// FirstAllowedOrigin returns a paired chrome-extension://<id>/ origin.
// It first inspects command-line arguments (Chromium passes the calling extension's
// origin when spawning the Native Messaging host), then falls back to installed
// Native Messaging manifests.
func FirstAllowedOrigin(args []string) string {
	for _, arg := range args {
		clean := strings.TrimSpace(arg)
		if strings.HasPrefix(strings.ToLower(clean), "chrome-extension://") {
			if !strings.HasSuffix(clean, "/") {
				clean += "/"
			}
			if IsOriginAllowed(clean) {
				return clean
			}
		}
	}
	for _, st := range Status() {
		if !st.Installed {
			continue
		}
		for _, allowed := range st.AllowedOrigins {
			clean := strings.TrimSpace(allowed)
			if clean != "" {
				return clean
			}
		}
	}
	return ""
}

// IsOriginAllowed reports whether origin (e.g. "chrome-extension://<id>" or
// "chrome-extension://<id>/") is registered in any installed Native Messaging manifest.
func IsOriginAllowed(origin string) bool {
	clean := strings.TrimSpace(strings.ToLower(origin))
	if !strings.HasPrefix(clean, "chrome-extension://") {
		return false
	}
	if !strings.HasSuffix(clean, "/") {
		clean += "/"
	}
	for _, st := range Status() {
		if !st.Installed {
			continue
		}
		for _, allowed := range st.AllowedOrigins {
			if strings.EqualFold(strings.TrimSpace(allowed), clean) {
				return true
			}
		}
	}
	return false
}

// Status inspects all supported browsers on this OS for installed Native Messaging manifests.
func Status() []BrowserStatus {
	browsers := SupportedBrowsers()
	out := make([]BrowserStatus, 0, len(browsers))
	for _, b := range browsers {
		p, err := ManifestPathFor(b)
		if err != nil {
			out = append(out, BrowserStatus{Browser: b, Error: err.Error()})
			continue
		}
		m, err := readManifest(p)
		if err != nil {
			if os.IsNotExist(err) {
				out = append(out, BrowserStatus{Browser: b, Installed: false, ManifestPath: p})
			} else {
				out = append(out, BrowserStatus{Browser: b, Installed: false, ManifestPath: p, Error: err.Error()})
			}
			continue
		}
		out = append(out, BrowserStatus{
			Browser:        b,
			Installed:      true,
			ManifestPath:   p,
			LauncherPath:   m.Path,
			AllowedOrigins: m.AllowedOrigins,
		})
	}
	return out
}

func readManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func expandBrowsers(browsers []string) ([]string, error) {
	if len(browsers) == 0 {
		return []string{"chrome"}, nil
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range browsers {
		b := strings.ToLower(strings.TrimSpace(raw))
		if b == "" {
			continue
		}
		if b == "all" {
			return SupportedBrowsers(), nil
		}
		if !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return []string{"chrome"}, nil
	}
	return out, nil
}
