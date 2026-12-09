package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/api"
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
		RunE: func(cmd *cobra.Command, args []string) error {
			normalizedURL, upgraded, err := provider.ValidateProviderURL(cmd.Context(), url)
			if err != nil {
				return err
			}
			if upgraded && !jsonOutput {
				fmt.Fprintf(os.Stderr, "note: upgraded provider URL to HTTPS (%s)\n", normalizedURL)
			}
			return withData(func(_ *store.Store, d *store.Data) error {
				if err := d.AddProvider(args[0], normalizedURL); err != nil {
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
			return withUnlockedData(func(s *store.Store, d *store.Data) error {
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

	var fromClipboard, fromStdin bool
	var importText, importName, importKeyName, importGroup string
	importCmd := &cobra.Command{
		Use:   "import [json-text] [--text <json> | --from-clipboard | --stdin]",
		Short: "Import (or merge) a provider, key, and models from JSON text, clipboard, or stdin",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var raw string
			switch {
			case len(args) == 1:
				raw = args[0]
			case strings.TrimSpace(importText) != "":
				raw = importText
			case fromClipboard:
				b, err := readClipboard()
				if err != nil {
					return err
				}
				raw = string(b)
			case fromStdin:
				b, err := io.ReadAll(os.Stdin)
				if err != nil {
					return err
				}
				raw = string(b)
			default:
				return errors.New("pass JSON text as an argument, --text, --stdin, or --from-clipboard")
			}
			payload, err := api.ParseImportText(raw)
			if err != nil {
				return err
			}
			if importName != "" {
				payload.Name = importName
			}
			if importKeyName != "" {
				payload.KeyName = importKeyName
			}
			if importGroup != "" {
				payload.Group = importGroup
			}
			s, err := store.Open()
			if err != nil {
				return err
			}
			if err := ensureVaultUnlocked(s); err != nil {
				return err
			}
			res, err := api.ImportKeyWithResult(cmd.Context(), s, payload)
			if err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(res)
			}
			action := "imported"
			if res.KeyMerged {
				action = "merged"
			}
			fmt.Printf("%s %s/%s (%d models, %d new)\n", action, res.Provider.Name, res.Key.Name, res.ModelsTotal, res.ModelsAdded)
			fmt.Printf("tip: run `0key provider test %s --probe` to test model availability\n", res.Provider.Name)
			return nil
		},
	}
	importCmd.Flags().StringVar(&importText, "text", "", "import JSON text (e.g. New API connection JSON)")
	importCmd.Flags().BoolVar(&fromClipboard, "from-clipboard", false, "read import JSON from system clipboard")
	importCmd.Flags().BoolVar(&fromStdin, "stdin", false, "read import JSON from stdin")
	importCmd.Flags().StringVar(&importName, "name", "", "override provider name")
	importCmd.Flags().StringVar(&importKeyName, "key-name", "", "override key name")
	importCmd.Flags().StringVar(&importGroup, "group", "", "override key group")

	cmd.AddCommand(add, list, importCmd, syncCmd, testCmd, rm)
	return cmd
}

func readClipboard() ([]byte, error) {
	var candidates [][]string
	switch runtime.GOOS {
	case "darwin":
		candidates = [][]string{{"pbpaste"}}
	case "windows":
		candidates = [][]string{{"powershell.exe", "-NoProfile", "-Command", "Get-Clipboard"}}
	default:
		candidates = [][]string{{"wl-paste", "--no-newline"}, {"xclip", "-selection", "clipboard", "-o"}, {"xsel", "--clipboard", "--output"}}
	}
	for _, c := range candidates {
		if path, err := exec.LookPath(c[0]); err == nil {
			out, err := exec.Command(path, c[1:]...).Output()
			if err == nil {
				return out, nil
			}
		}
	}
	return nil, errors.New("no clipboard tool found (install wl-paste, xclip, or xsel, or use --stdin)")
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
	err := withUnlockedData(func(s *store.Store, d *store.Data) error {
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
	s, d, err := readUnlockedData()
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
