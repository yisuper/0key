//go:build windows

package nativehost

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

func registryKeyFor(browser string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(browser)) {
	case "chrome":
		return `HKCU\Software\Google\Chrome\NativeMessagingHosts\` + HostName, nil
	case "chromium":
		return `HKCU\Software\Chromium\NativeMessagingHosts\` + HostName, nil
	case "edge":
		return `HKCU\Software\Microsoft\Edge\NativeMessagingHosts\` + HostName, nil
	case "brave":
		return `HKCU\Software\BraveSoftware\Brave-Browser\NativeMessagingHosts\` + HostName, nil
	default:
		return "", fmt.Errorf("unsupported Windows browser %q", browser)
	}
}

func registerPlatformHost(browser, manifestPath string) error {
	key, err := registryKeyFor(browser)
	if err != nil {
		return err
	}
	cmd := exec.Command("reg", "add", key, "/ve", "/t", "REG_SZ", "/d", manifestPath, "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("reg add %s failed: %v (%s)", key, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func unregisterPlatformHost(browser string) error {
	key, err := registryKeyFor(browser)
	if err != nil {
		return err
	}
	cmd := exec.Command("reg", "delete", key, "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
	return nil
}
