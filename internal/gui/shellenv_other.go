//go:build !darwin && !linux

package gui

// LoadShellEnv is a no-op on Windows, where GUI processes already inherit User
// and System environment variables from the Windows registry.
func LoadShellEnv() {}
