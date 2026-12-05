package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/store"
)

var jsonOutput bool

func Main(version string) {
	root := &cobra.Command{
		Use:           "agent-0key",
		Short:         "Manage LLM API keys and configure agents",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&jsonOutput, "json", false, "output JSON")
	root.AddCommand(statusCmd(), guiCmd(), tuiCmd(), webCmd(), providerCmd(), keyCmd(), agentCmd(), historyCmd(), gatewayCmd(), tokenCmd())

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
