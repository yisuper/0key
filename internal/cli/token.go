package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// tokenCmd prints only the gateway key for a specific agent instance (matched
// by immutable ID, "name/profile", or "name"). Claude Code's apiKeyHelper,
// Codex's auth.command, and pi's !command call it to fetch credentials, so it
// must stay fast and must not depend on the gateway running.
func tokenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "token <agent>",
		Short: "Print the gateway token for an agent (by ID, name, or name/profile)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, d, err := readUnlockedData()
			if err != nil {
				return err
			}
			a := d.FindAgent(args[0])
			if a == nil {
				return fmt.Errorf("agent %q not found", args[0])
			}
			if a.GatewayKeyRef == "" {
				return fmt.Errorf("agent %q has no gateway key configured", a.Name)
			}
			key, err := s.EnsureGatewayKey(a.GatewayKeyRef)
			if err != nil {
				return err
			}
			fmt.Println(key)
			return nil
		},
	}
}
