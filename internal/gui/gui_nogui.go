//go:build nogui

package gui

import (
	"errors"

	"github.com/agent-0key/agent-0key/internal/store"
)

// Supported reports whether this binary includes the desktop GUI.
const Supported = false

// Run returns an informative error when the binary was built with -tags nogui.
func Run(_ *store.Store) error {
	return errors.New("this binary was built with -tags nogui; use `agent-0key web` or `agent-0key tui` instead")
}
