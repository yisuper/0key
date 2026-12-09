package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/gui"
	"github.com/agent-0key/agent-0key/internal/store"
)

var jsonOutput bool

func Main(version string) {
	if strings.TrimSpace(version) != "" {
		api.AppVersion = version
	}
	// Allow double-clicking the GUI binary in Windows Explorer instead of showing
	// Cobra's default "This is a command line tool" mousetrap message.
	if gui.Supported {
		cobra.MousetrapHelpText = ""
	}

	// Strip macOS Finder's -psn_* process serial number argument when launched as a .app bundle.
	if len(os.Args) > 1 {
		cleaned := make([]string, 0, len(os.Args))
		cleaned = append(cleaned, os.Args[0])
		for _, a := range os.Args[1:] {
			if strings.HasPrefix(a, "-psn_") {
				continue
			}
			cleaned = append(cleaned, a)
		}
		os.Args = cleaned
	}

	root := &cobra.Command{
		Use:           "0key",
		Short:         "Manage LLM API keys and configure agents",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if gui.Supported {
				gui.LoadShellEnv()
				s, err := store.Open()
				if err != nil {
					return err
				}
				return gui.Run(s)
			}
			return cmd.Help()
		},
	}
	root.PersistentFlags().BoolVar(&jsonOutput, "json", false, "output JSON")
	root.AddCommand(statusCmd(), guiCmd(), tuiCmd(), webCmd(), providerCmd(), keyCmd(), agentCmd(), historyCmd(), gatewayCmd(), tokenCmd(), nativeHostCmd(version), extensionCmd())

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// withData loads the data, runs fn, and saves if fn returns nil.
func withData(fn func(s *store.Store, d *store.Data) error) error {
	s, err := store.Open()
	if err != nil {
		return err
	}
	d, err := s.Load()
	if err != nil {
		return err
	}
	if err := fn(s, d); err != nil {
		return err
	}
	return s.Save(d)
}

func readData() (*store.Store, *store.Data, error) {
	s, err := store.Open()
	if err != nil {
		return nil, nil, err
	}
	d, err := s.Load()
	return s, d, err
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
