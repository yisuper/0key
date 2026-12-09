package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/provider"
	"github.com/agent-0key/agent-0key/internal/store"
)

func keyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "key", Short: "Manage keys of a provider"}

	var group string
	var fromStdin bool
	add := &cobra.Command{
		Use:   "add <provider> <key-name> [--group g] --key-stdin",
		Short: "Add a key; the secret is read from stdin",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !fromStdin {
				return errors.New("pass the key on stdin with --key-stdin, so it stays out of shell history")
			}
			secret, err := readSecret()
			if err != nil {
				return err
			}
			return withUnlockedData(func(s *store.Store, d *store.Data) error {
				p := d.FindProvider(args[0])
				if p == nil {
					return fmt.Errorf("provider %q not found", args[0])
				}
				cat, _ := catalog.EnsureFresh(cmd.Context(), s.CatalogPath(), catalog.Options{})
				models, err := provider.VerifyKeyAndFetchModels(cmd.Context(), p.URL, secret, cat)
				if err != nil {
					return err
				}
				ref, err := d.AddKey(args[0], args[1], group, secret)
				if err != nil {
					return err
				}
				if err := s.SetSecret(ref, secret); err != nil {
					return err
				}
				if k := p.FindKey(args[1]); k != nil {
					k.Models = models
				}
				fmt.Printf("added key %s/%s (%s, %d models)\n", args[0], args[1], store.Mask(secret), len(models))
				return nil
			})
		},
	}
	add.Flags().StringVar(&group, "group", "", "group on the provider site")
	add.Flags().BoolVar(&fromStdin, "key-stdin", false, "read the key from stdin")

	list := &cobra.Command{
		Use:   "list <provider>",
		Short: "List keys of a provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_, d, err := readData()
			if err != nil {
				return err
			}
			p := d.FindProvider(args[0])
			if p == nil {
				return fmt.Errorf("provider %q not found", args[0])
			}
			if jsonOutput {
				return printJSON(p.Keys)
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tGROUP\tKEY\tMODELS")
			for _, k := range p.Keys {
				fmt.Fprintf(w, "%s\t%s\tsk-****%s\t%d\n", k.Name, k.Group, k.Last4, len(k.Models))
			}
			return w.Flush()
		},
	}

	var enable, disable, setProtocols []string
	models := &cobra.Command{
		Use:   "models <provider>/<key> [--enable m...] [--disable m...] [--set-protocols m=p1,p2...]",
		Short: "Show or change enabled models and allowed protocols of a key",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			pname, kname, err := store.SplitKeyPath(args[0])
			if err != nil {
				return err
			}
			return withData(func(_ *store.Store, d *store.Data) error {
				p := d.FindProvider(pname)
				if p == nil {
					return fmt.Errorf("provider %q not found", pname)
				}
				k := p.FindKey(kname)
				if k == nil {
					return fmt.Errorf("key %s not found", args[0])
				}
				if err := k.SetModelsEnabled(enable, true); err != nil {
					return err
				}
				if err := k.SetModelsEnabled(disable, false); err != nil {
					return err
				}
				for _, spec := range setProtocols {
					modelID, protos, err := parseModelProtocols(spec)
					if err != nil {
						return err
					}
					if err := k.SetModelProtocols(modelID, protos); err != nil {
						return err
					}
				}
				if jsonOutput {
					return printJSON(k.Models)
				}
				if len(k.Models) == 0 {
					fmt.Println("no models yet (run `provider sync` to fetch them)")
				}
				for _, m := range k.Models {
					mark := "[ ]"
					if m.Enabled {
						mark = "[x]"
					}
					fmt.Printf("%s %s (%s)\n", mark, m.ID, formatProtocols(m.Protocols))
				}
				return nil
			})
		},
	}
	models.Flags().StringSliceVar(&enable, "enable", nil, "models to enable")
	models.Flags().StringSliceVar(&disable, "disable", nil, "models to disable")
	models.Flags().StringArrayVar(&setProtocols, "set-protocols", nil, "advanced: set model protocols as <model>=<p1,p2> (anthropic, responses, chat)")

	rm := &cobra.Command{
		Use:   "rm <provider>/<key>",
		Short: "Remove a key",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			pname, kname, err := store.SplitKeyPath(args[0])
			if err != nil {
				return err
			}
			return withUnlockedData(func(s *store.Store, d *store.Data) error {
				ref, err := d.RemoveKey(pname, kname)
				if err != nil {
					return err
				}
				if err := s.DeleteSecret(ref); err != nil {
					return err
				}
				fmt.Println("removed key", args[0])
				return nil
			})
		},
	}

	cmd.AddCommand(add, list, models, rm)
	return cmd
}

func parseModelProtocols(spec string) (string, []store.Protocol, error) {
	modelID, raw, ok := strings.Cut(spec, "=")
	modelID = strings.TrimSpace(modelID)
	if !ok || modelID == "" || strings.TrimSpace(raw) == "" {
		return "", nil, fmt.Errorf("invalid --set-protocols %q: expected <model>=<p1,p2>", spec)
	}
	parts := strings.Split(raw, ",")
	protos := make([]store.Protocol, 0, len(parts))
	for _, part := range parts {
		if p := strings.TrimSpace(part); p != "" {
			protos = append(protos, store.Protocol(p))
		}
	}
	return modelID, protos, nil
}

func formatProtocols(protos []store.Protocol) string {
	parts := make([]string, len(protos))
	for i, p := range protos {
		parts[i] = string(p)
	}
	return strings.Join(parts, ",")
}

func readSecret() (string, error) {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("no key on stdin")
	}
	secret := strings.TrimSpace(line)
	if secret == "" {
		return "", errors.New("empty key")
	}
	return secret, nil
}
