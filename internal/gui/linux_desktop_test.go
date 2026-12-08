package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallLinuxDesktopEntry(t *testing.T) {
	xdg := t.TempDir()
	exe := "/home/alice/.local/bin/0key"
	icon := []byte("fake-png-bytes")

	if err := installLinuxDesktopEntry(xdg, exe, icon); err != nil {
		t.Fatalf("installLinuxDesktopEntry: %v", err)
	}

	iconPath := filepath.Join(xdg, "icons", "hicolor", "512x512", "apps", linuxAppID+".png")
	gotIcon, err := os.ReadFile(iconPath)
	if err != nil {
		t.Fatalf("read icon: %v", err)
	}
	if string(gotIcon) != string(icon) {
		t.Fatalf("unexpected icon bytes: %q", string(gotIcon))
	}

	desktopPath := filepath.Join(xdg, "applications", linuxAppID+".desktop")
	gotDesktop, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatalf("read desktop entry: %v", err)
	}
	text := string(gotDesktop)
	for _, want := range []string{
		"Name=0key",
		`Exec="/home/alice/.local/bin/0key"`,
		"Icon=" + iconPath,
		"StartupWMClass=" + linuxAppID,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected desktop entry to contain %q, got:\n%s", want, text)
		}
	}

	// Idempotent second call
	if err := installLinuxDesktopEntry(xdg, exe, icon); err != nil {
		t.Fatalf("second installLinuxDesktopEntry: %v", err)
	}
}
