package cli

import (
	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/gui"
	"github.com/agent-0key/agent-0key/internal/store"
)

func guiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "gui",
		Short: "Launch the desktop GUI and system tray",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			gui.LoadShellEnv()
			s, err := store.Open()
			if err != nil {
				return err
			}
			return gui.Run(s)
		},
	}
}
