package cli

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/store"
)

func providerCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "provider", Short: "Manage providers"}

	var url string
	add := &cobra.Command{
		Use:   "add <name> --url <url>",
		Short: "Add a provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(_ *store.Store, d *store.Data) error {
				if err := d.AddProvider(args[0], url); err != nil {
					return err
				}
				fmt.Println("added provider", args[0])
				return nil
			})
		},
	}
	add.Flags().StringVar(&url, "url", "", "provider base URL")
	_ = add.MarkFlagRequired("url")

	list := &cobra.Command{
		Use:   "list",
		Short: "List providers",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			_, d, err := readData()
			if err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(d.Providers)
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tURL\tKEYS\tENABLED MODELS")
			for _, p := range d.Providers {
				enabled := 0
				for _, k := range p.Keys {
					for _, m := range k.Models {
						if m.Enabled {
							enabled++
						}
					}
				}
				fmt.Fprintf(w, "%s\t%s\t%d\t%d\n", p.Name, p.URL, len(p.Keys), enabled)
			}
			return w.Flush()
		},
	}

	rm := &cobra.Command{
		Use:   "rm <name>",
		Short: "Remove a provider and its keys",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(s *store.Store, d *store.Data) error {
				refs, err := d.RemoveProvider(args[0])
				if err != nil {
					return err
				}
				for _, ref := range refs {
					if err := s.DeleteSecret(ref); err != nil {
						return err
					}
				}
				fmt.Println("removed provider", args[0])
				return nil
			})
		},
	}

	cmd.AddCommand(add, list, rm)
	return cmd
}
