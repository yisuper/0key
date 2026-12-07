package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	macLabel      = "dev.zerokey.app"
	linuxFileName = "zerokey.desktop"
	winRunKey     = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	winValueName  = "0key"
)

// SetEnabled enables or disables launching 0key automatically at user login.
func SetEnabled(enabled bool) error {
	switch runtime.GOOS {
	case "darwin":
		return setEnabledDarwin(enabled)
	case "linux":
		return setEnabledLinux(enabled)
	case "windows":
		return setEnabledWindows(enabled)
	default:
		return fmt.Errorf("launch at login is not supported on %s", runtime.GOOS)
	}
}

// IsEnabled reports whether launch at login is currently configured in the OS.
func IsEnabled() bool {
	switch runtime.GOOS {
	case "darwin":
		p, err := darwinPlistPath()
		if err != nil {
			return false
		}
		_, err = os.Stat(p)
		return err == nil
	case "linux":
		p, err := linuxDesktopPath()
		if err != nil {
			return false
		}
		_, err = os.Stat(p)
		return err == nil
	case "windows":
		cmd := exec.Command("reg", "query", winRunKey, "/v", winValueName)
		hideWindow(cmd)
		out, err := cmd.Output()
		return err == nil && strings.Contains(string(out), winValueName)
	default:
		return false
	}
}

func darwinPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", macLabel+".plist"), nil
}

func setEnabledDarwin(enabled bool) error {
	p, err := darwinPlistPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	var progArgs string
	// If running from inside a .app bundle (e.g. .../0key.app/Contents/MacOS/0key),
	// launch via `open -a <bundle>` so macOS treats it as a native GUI bundle.
	if idx := strings.Index(exe, ".app/Contents/MacOS/"); idx > 0 {
		bundlePath := exe[:idx+len(".app")]
		progArgs = fmt.Sprintf("    <string>/usr/bin/open</string>\n    <string>-a</string>\n    <string>%s</string>", xmlEscape(bundlePath))
	} else {
		progArgs = fmt.Sprintf("    <string>%s</string>", xmlEscape(exe))
	}
	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s
  </array>
  <key>RunAtLoad</key>
  <true/>
</dict>
</plist>
`, macLabel, progArgs)
	return os.WriteFile(p, []byte(content), 0o644)
}

func linuxDesktopPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "autostart", linuxFileName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "autostart", linuxFileName), nil
}

func setEnabledLinux(enabled bool) error {
	p, err := linuxDesktopPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=0key
Comment=Manage LLM API keys and configure agents
Exec="%s"
Terminal=false
X-GNOME-Autostart-enabled=true
`, strings.ReplaceAll(exe, `"`, `\"`))
	return os.WriteFile(p, []byte(content), 0o644)
}

func setEnabledWindows(enabled bool) error {
	if !enabled {
		cmd := exec.Command("reg", "delete", winRunKey, "/v", winValueName, "/f")
		hideWindow(cmd)
		_ = cmd.Run()
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	val := fmt.Sprintf(`"%s"`, exe)
	cmd := exec.Command("reg", "add", winRunKey, "/v", winValueName, "/t", "REG_SZ", "/d", val, "/f")
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to register startup item: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}
