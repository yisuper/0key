package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/nativehost"
	"github.com/agent-0key/agent-0key/internal/store"
)

func nativeHostCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:    "native-host",
		Short:  "Run the browser Native Messaging host over stdio",
		Hidden: true,
		// Browsers pass chrome-extension://<id>/ and (on Windows) --parent-window=<hwnd>
		// when spawning the host. Disable flag parsing so Cobra never rejects them.
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return nativehost.Serve(cmd.Context(), os.Stdin, os.Stdout, nativehost.Options{
				Version: version,
				ImportFn: func(ctx context.Context, st *store.Store, p nativehost.ImportPayload) (*nativehost.ImportSummary, error) {
					res, err := api.ImportKeyWithResult(ctx, st, api.ImportPayload{
						Type:    p.Type,
						Text:    p.Text,
						URL:     p.URL,
						SiteURL: p.SiteURL,
						IconURL: p.IconURL,
						Key:     p.Key,
						Name:    p.Name,
						KeyName: p.KeyName,
						Group:   p.Group,
					})
					if err != nil {
						return nil, err
					}
					summary := &nativehost.ImportSummary{
						ProviderMerged: res.ProviderMerged,
						KeyMerged:      res.KeyMerged,
						ModelsAdded:    res.ModelsAdded,
						ModelsTotal:    res.ModelsTotal,
					}
					if res.Provider != nil {
						summary.ProviderID = res.Provider.ID
						summary.ProviderName = res.Provider.Name
						summary.ProviderURL = res.Provider.URL
					}
					if res.Key != nil {
						summary.KeyID = res.Key.ID
						summary.KeyName = res.Key.Name
						summary.KeyGroup = res.Key.Group
					}
					return summary, nil
				},
			})
		},
	}
}

func extensionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "extension",
		Short: "Manage browser extension Native Messaging host",
	}

	var (
		browsers       []string
		extIDs         []string
		binaryOverride string
		replaceOrigins bool
	)
	install := &cobra.Command{
		Use:   "install-host",
		Short: "Register Native Messaging host manifest for Chromium browsers",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			results, err := nativehost.Install(browsers, extIDs, binaryOverride, replaceOrigins)
			if err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(results)
			}
			for _, r := range results {
				fmt.Printf("installed %s native host:\n", r.Browser)
				fmt.Printf("  manifest: %s\n", r.ManifestPath)
				fmt.Printf("  launcher: %s -> %s\n", r.LauncherPath, r.BinaryPath)
				fmt.Printf("  origins:  %s\n", strings.Join(r.AllowedOrigins, ", "))
			}
			return nil
		},
	}
	install.Flags().StringSliceVar(&browsers, "browser", []string{"chrome"}, "target browser(s): chrome, edge, chromium, brave, arc, or all")
	install.Flags().StringSliceVar(&extIDs, "id", nil, "Chromium extension ID(s) to allow (required)")
	install.Flags().StringVar(&binaryOverride, "binary", "", "path to 0key executable (defaults to current executable)")
	install.Flags().BoolVar(&replaceOrigins, "replace", false, "replace existing allowed_origins instead of merging")
	_ = install.MarkFlagRequired("id")

	var uninstallBrowsers []string
	uninstall := &cobra.Command{
		Use:   "uninstall-host",
		Short: "Remove Native Messaging host manifest for Chromium browsers",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			removed, err := nativehost.Uninstall(uninstallBrowsers)
			if err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(map[string]any{"removed": removed})
			}
			if len(removed) == 0 {
				fmt.Println("no native messaging host manifests found to remove")
				return nil
			}
			for _, p := range removed {
				fmt.Println("removed", p)
			}
			return nil
		},
	}
	uninstall.Flags().StringSliceVar(&uninstallBrowsers, "browser", []string{"all"}, "target browser(s): chrome, edge, chromium, brave, arc, or all")

	status := &cobra.Command{
		Use:   "status",
		Short: "Show Native Messaging host registration status",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			statuses := nativehost.Status()
			if jsonOutput {
				return printJSON(statuses)
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "BROWSER\tINSTALLED\tORIGINS\tMANIFEST")
			for _, s := range statuses {
				state := "no"
				if s.Installed {
					state = "yes"
				}
				origins := "-"
				if len(s.AllowedOrigins) > 0 {
					origins = strings.Join(s.AllowedOrigins, ",")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.Browser, state, origins, s.ManifestPath)
			}
			return w.Flush()
		},
	}

	cmd.AddCommand(install, uninstall, status)
	return cmd
}
