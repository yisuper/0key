//go:build !windows

package nativehost

func registerPlatformHost(_ string, _ string) error {
	return nil
}

func unregisterPlatformHost(_ string) error {
	return nil
}
