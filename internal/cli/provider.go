package cli

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/provider"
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

	syncCmd := &cobra.Command{
		Use:   "sync <name>",
		Short: "Fetch and update available models for all keys of a provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProviderSync(cmd.Context(), args[0])
		},
	}

	var probe bool
	var probeModel string
	testCmd := &cobra.Command{
		Use:   "test <name> [--probe] [--model <id>]",
		Short: "Test connectivity, key validity, and optionally probe model protocol endpoints",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProviderTest(cmd.Context(), args[0], probe || probeModel != "", probeModel)
		},
	}
	testCmd.Flags().BoolVar(&probe, "probe", false, "send a minimal request to each enabled model's protocol endpoint(s)")
	testCmd.Flags().StringVar(&probeModel, "model", "", "probe only this specific model across its configured protocols")

	cmd.AddCommand(add, list, syncCmd, testCmd, rm)
	return cmd
}

type keySyncReport struct {
	Key        string `json:"key"`
	StatusCode int    `json:"status_code,omitempty"`
	Total      int    `json:"total"`
	Enabled    int    `json:"enabled"`
	Error      string `json:"error,omitempty"`
}

func runProviderSync(ctx context.Context, name string) error {
	var reports []keySyncReport
	err := withData(func(s *store.Store, d *store.Data) error {
		p := d.FindProvider(name)
		if p == nil {
			return fmt.Errorf("provider %q not found", name)
		}
		if len(p.Keys) == 0 {
			return fmt.Errorf("provider %q has no keys", name)
		}

		cat, catErr := catalog.EnsureFresh(ctx, s.CatalogPath(), catalog.Options{})
		if catErr != nil && !jsonOutput {
			fmt.Fprintf(os.Stderr, "warning: could not refresh models.dev catalog (%v)\n", catErr)
		}

		client := provider.NewClient()
		for i := range p.Keys {
			k := &p.Keys[i]
			secret, err := s.GetSecret(k.SecretRef)
			if err != nil {
				reports = append(reports, keySyncReport{Key: k.Name, Error: err.Error()})
				continue
			}

			res, err := client.FetchModels(ctx, p.URL, secret)
			if err != nil {
				reports = append(reports, keySyncReport{
					Key:        k.Name,
					StatusCode: res.StatusCode,
					Error:      err.Error(),
				})
				continue
			}

			k.Models = provider.MergeModels(k.Models, res.Models, cat)
			enabled := 0
			for _, m := range k.Models {
				if m.Enabled {
					enabled++
				}
			}
			reports = append(reports, keySyncReport{
				Key:        k.Name,
				StatusCode: res.StatusCode,
				Total:      len(k.Models),
				Enabled:    enabled,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}

	if jsonOutput {
		return printJSON(reports)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "KEY\tSTATUS\tMODELS\tENABLED\tERROR")
	for _, r := range reports {
		status := fmt.Sprintf("%d", r.StatusCode)
		if r.StatusCode == 0 {
			status = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%s\n", r.Key, status, r.Total, r.Enabled, r.Error)
	}
	return w.Flush()
}

type keyTestReport struct {
	Key        string                 `json:"key"`
	OK         bool                   `json:"ok"`
	StatusCode int                    `json:"status_code,omitempty"`
	LatencyMS  int64                  `json:"latency_ms"`
	Models     int                    `json:"models"`
	Error      string                 `json:"error,omitempty"`
	Probes     []provider.ProbeResult `json:"probes,omitempty"`
}

func runProviderTest(ctx context.Context, name string, probe bool, onlyModel string) error {
	s, d, err := readData()
	if err != nil {
		return err
	}
	p := d.FindProvider(name)
	if p == nil {
		return fmt.Errorf("provider %q not found", name)
	}
	if len(p.Keys) == 0 {
		return fmt.Errorf("provider %q has no keys", name)
	}

	client := provider.NewClient()
	reports := make([]keyTestReport, 0, len(p.Keys))
	for _, k := range p.Keys {
		secret, err := s.GetSecret(k.SecretRef)
		if err != nil {
			reports = append(reports, keyTestReport{Key: k.Name, Error: err.Error()})
			continue
		}

		res, err := client.FetchModels(ctx, p.URL, secret)
		rep := keyTestReport{
			Key:        k.Name,
			OK:         err == nil,
			StatusCode: res.StatusCode,
			LatencyMS:  res.Latency.Milliseconds(),
			Models:     len(res.Models),
		}
		if err != nil {
			rep.Error = err.Error()
		} else if probe {
			for _, m := range k.Models {
				if onlyModel != "" && m.ID != onlyModel {
					continue
				}
				if onlyModel == "" && !m.Enabled {
					continue
				}
				for _, proto := range m.Protocols {
					rep.Probes = append(rep.Probes, client.ProbeProtocol(ctx, p.URL, secret, m.ID, proto))
				}
			}
		}
		reports = append(reports, rep)
	}

	if jsonOutput {
		return printJSON(reports)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "KEY\tRESULT\tSTATUS\tLATENCY\tMODELS\tERROR")
	for _, r := range reports {
		mark := "OK"
		if !r.OK {
			mark = "FAIL"
		}
		status := fmt.Sprintf("%d", r.StatusCode)
		if r.StatusCode == 0 {
			status = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%dms\t%d\t%s\n", r.Key, mark, status, r.LatencyMS, r.Models, r.Error)
	}
	if err := w.Flush(); err != nil {
		return err
	}

	if probe {
		pw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(pw, "\nKEY\tMODEL\tPROTOCOL\tENDPOINT\tRESULT\tSTATUS\tLATENCY\tERROR")
		for _, r := range reports {
			for _, pr := range r.Probes {
				mark := "OK"
				if !pr.OK {
					mark = "FAIL"
				}
				status := fmt.Sprintf("%d", pr.StatusCode)
				if pr.StatusCode == 0 {
					status = "-"
				}
				fmt.Fprintf(pw, "%s\t%s\t%s\t%s\t%s\t%s\t%dms\t%s\n",
					r.Key, pr.ModelID, pr.Protocol, pr.Endpoint, mark, status, pr.LatencyMS, pr.Error)
			}
		}
		return pw.Flush()
	}
	return nil
}
