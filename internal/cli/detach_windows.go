//go:build windows

package cli

import "os/exec"

func detachProc(_ *exec.Cmd) {}
