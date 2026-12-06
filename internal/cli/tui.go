package cli

import (
	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/store"
	"github.com/agent-0key/agent-0key/internal/tui"
)

func tuiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Launch the interactive terminal UI",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := store.Open()
			if err != nil {
				return err
			}
			if d, err := s.Load(); err == nil && !d.GatewayDisabled {
				port := d.GatewayPort
				if port <= 0 {
					port = store.DefaultGatewayPort
				}
				_, _ = startGatewayBackground(s, port)
			}
			return tui.Run(s)
		},
	}
}
