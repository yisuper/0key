package gui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const linuxAppID = "dev.zerokey.app"

// ensureLinuxDesktopEntry writes a user-level .desktop entry and PNG icon under
// $XDG_DATA_HOME (default ~/.local/share) so Linux desktop environments such as
// Ubuntu GNOME (Wayland / GTK4) can match the window's app_id / StartupWMClass
// and show the 0key icon in the dock/taskbar.
func ensureLinuxDesktopEntry(iconBytes []byte) {
	if runtime.GOOS != "linux" || len(iconBytes) == 0 {
		return
	}
	dataHome := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	_ = installLinuxDesktopEntry(dataHome, exe, iconBytes)
}

func installLinuxDesktopEntry(xdgDataHome, exePath string, iconBytes []byte) error {
	if xdgDataHome == "" || exePath == "" || len(iconBytes) == 0 {
		return nil
	}
	iconPath := filepath.Join(xdgDataHome, "icons", "hicolor", "512x512", "apps", linuxAppID+".png")
	if err := writeFileIfChanged(iconPath, iconBytes, 0o644); err != nil {
		return err
	}
	desktopPath := filepath.Join(xdgDataHome, "applications", linuxAppID+".desktop")
	escapedExe := strings.ReplaceAll(exePath, `"`, `\"`)
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=0key
Comment=Manage LLM API keys and configure agents
Exec="%s"
Icon=%s
Terminal=false
Categories=Development;Utility;
StartupWMClass=%s
`, escapedExe, iconPath, linuxAppID)
	return writeFileIfChanged(desktopPath, []byte(content), 0o644)
}

func writeFileIfChanged(path string, content []byte, perm os.FileMode) error {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, content) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, content, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
