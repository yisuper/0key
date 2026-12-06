package cli

import (
	"errors"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/agents"
	"github.com/agent-0key/agent-0key/internal/apply"
	"github.com/agent-0key/agent-0key/internal/doctor"
	"github.com/agent-0key/agent-0key/internal/store"
)

func agentCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Manage and scan local agent instances"}

	cmd.AddCommand(
		agentListCmd(),
		agentScanCmd(),
		agentAddCmd(),
		agentSetCmd(),
		agentRotateKeyCmd(),
		agentEnableCmd(),
		agentDisableCmd(),
		agentHideCmd(),
		agentUnhideCmd(),
		agentRmCmd(),
		agentModelsCmd(),
		agentUseCmd(),
		agentApplyCmd(),
		agentDoctorCmd(),
	)
	return cmd
}

func agentListCmd() *cobra.Command {
	var showAll, showHidden, wide bool
	cmd := &cobra.Command{
		Use:   "list [--all] [--hidden] [--wide]",
		Short: "List agent instances",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			_, d, err := readData()
			if err != nil {
				return err
			}
			var items []store.AgentConfig
			for _, a := range d.Agents {
				switch {
				case showAll:
					items = append(items, a)
				case showHidden:
					if a.Hidden {
						items = append(items, a)
					}
				default:
					if !a.Hidden {
						items = append(items, a)
					}
				}
			}
			if jsonOutput {
				if items == nil {
					items = []store.AgentConfig{}
				}
				return printJSON(items)
			}
			if len(items) == 0 {
				if showHidden {
					fmt.Println("no hidden agents")
				} else {
					fmt.Println("no agents yet (run `agent-0key agent scan` or `agent-0key agent add`)")
				}
				return nil
			}
			printAgentTable(d, items, wide)
			return nil
		},
	}
	cmd.Flags().BoolVar(&showAll, "all", false, "include hidden agents")
	cmd.Flags().BoolVar(&showHidden, "hidden", false, "show only hidden agents")
	cmd.Flags().BoolVar(&wide, "wide", false, "always show ID, config path, and source columns")
	return cmd
}

func printAgentTable(d *store.Data, items []store.AgentConfig, wide bool) {
	homeDir, _ := os.UserHomeDir()
	xdgConfigHome := os.Getenv("XDG_CONFIG_HOME")

	showProfile := false
	showConfigPath := wide
	typeCounts := map[store.AgentType]int{}
	for _, a := range items {
		if a.Profile != "" {
			showProfile = true
		}
		typeCounts[a.Type]++
		if !showConfigPath {
			if a.ConfigPath == "" || !agents.IsDefaultConfigPath(a.Type, a.ConfigPath, a.Profile, homeDir, xdgConfigHome) {
				showConfigPath = true
			}
		}
	}
	if !showConfigPath {
		// If the same type has multiple distinct non-profile instances, show config path.
		typeNoProf := map[store.AgentType]int{}
		for _, a := range items {
			if a.Profile == "" {
				typeNoProf[a.Type]++
				if typeNoProf[a.Type] > 1 {
					showConfigPath = true
					break
				}
			}
		}
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	header := ""
	if wide {
		header += "ID\t"
	}
	header += "NAME\tTYPE\t"
	if showProfile {
		header += "PROFILE\t"
	}
	header += "STATUS\tDEFAULT MODEL\tMODELS"
	if showConfigPath {
		header += "\tCONFIG PATH"
	}
	if wide {
		header += "\tSOURCE"
	}
	fmt.Fprintln(w, header)

	for _, a := range items {
		status := "unmanaged"
		if a.Hidden {
			status = "hidden"
		} else if a.Managed {
			status = "managed"
		}
		defModel := "-"
		if a.DefaultModel != nil {
			defModel = d.FormatModelRef(*a.DefaultModel)
		}
		row := ""
		if wide {
			row += a.ID + "\t"
		}
		row += fmt.Sprintf("%s\t%s\t", a.Name, a.Type)
		if showProfile {
			prof := a.Profile
			if prof == "" {
				prof = "-"
			}
			row += prof + "\t"
		}
		row += fmt.Sprintf("%s\t%s\t%d", status, defModel, len(a.Models))
		if showConfigPath {
			cp := agents.ShortenHome(a.ConfigPath, homeDir)
			if cp == "" {
				cp = "-"
			}
			row += "\t" + cp
		}
		if wide {
			src := string(a.Source)
			if src == "" {
				src = "-"
			}
			row += "\t" + src
		}
		fmt.Fprintln(w, row)
	}
	_ = w.Flush()
}

func agentScanCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "scan",
		Short: "Scan the local machine for installed agent configurations and profiles",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return withData(func(s *store.Store, d *store.Data) error {
				found := agents.Scan(agents.DefaultScanEnv())
				report, err := agents.MergeScanned(d, found, s.GetSecret)
				if err != nil {
					return err
				}
				if jsonOutput {
					return printJSON(report)
				}
				homeDir, _ := os.UserHomeDir()
				if len(report.Discovered) == 0 {
					fmt.Println("no agent configurations discovered")
					return nil
				}
				for _, a := range report.Added {
					fmt.Printf("discovered (new):      %s (%s)  %s\n", a.Ref(), a.Type, agents.ShortenHome(a.ConfigPath, homeDir))
				}
				for _, m := range report.Moved {
					fmt.Printf("discovered (moved):    %s (%s)  %s -> %s\n",
						m.Agent.Ref(), m.Agent.Type,
						agents.ShortenHome(m.OldPath, homeDir),
						agents.ShortenHome(m.NewPath, homeDir))
				}
				for _, a := range report.Existing {
					state := "unmanaged"
					if a.Hidden {
						state = "hidden"
					} else if a.Managed {
						state = "managed"
					}
					fmt.Printf("discovered (existing): %s (%s, %s)  %s\n", a.Ref(), a.Type, state, agents.ShortenHome(a.ConfigPath, homeDir))
				}
				fmt.Printf("scan complete: %d discovered (%d new, %d moved, %d existing)\n",
					len(report.Discovered), len(report.Added), len(report.Moved), len(report.Existing))
				return nil
			})
		},
	}
}

func agentAddCmd() *cobra.Command {
	var name, configPath, profile string
	var gatewayKeyStdin bool
	cmd := &cobra.Command{
		Use:   "add <type> --name <name> [--config-path <path>] [--profile <profile>] [--gateway-key-stdin]",
		Short: "Manually add an agent instance",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			agentType := store.AgentType(args[0])
			if !store.IsValidAgentType(agentType) {
				return fmt.Errorf("unknown agent type %q (known: %v)", agentType, store.KnownAgentTypes)
			}
			if name == "" {
				return errors.New("--name is required")
			}
			validPath, err := agents.ValidateConfigPathForAgent(store.AgentType(agentType), configPath)
			if err != nil {
				return err
			}
			var customKey string
			if gatewayKeyStdin {
				customKey, err = readSecret()
				if err != nil {
					return err
				}
			}
			return withData(func(s *store.Store, d *store.Data) error {
				cfg, err := d.AddAgent(name, agentType, validPath, profile, store.AgentSourceManual)
				if err != nil {
					return err
				}
				// Manually added agents are managed by default.
				if err := d.SetAgentManaged(cfg.ID, true); err != nil {
					return err
				}
				var key string
				if gatewayKeyStdin {
					if err := s.SetGatewayKey(cfg.GatewayKeyRef, customKey); err != nil {
						return err
					}
					key = customKey
				} else {
					key, err = s.EnsureGatewayKey(cfg.GatewayKeyRef)
					if err != nil {
						return err
					}
				}
				created := d.FindAgentByID(cfg.ID)
				if jsonOutput {
					return printJSON(created)
				}
				fmt.Printf("added agent %s (%s, id=%s, gateway_key=%s)\n", created.Ref(), created.Type, created.ID, store.Mask(key))
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "unique name for the agent instance")
	cmd.Flags().StringVar(&configPath, "config-path", "", "existing config file or directory path (leave empty to manage manually)")
	cmd.Flags().StringVar(&profile, "profile", "", "optional profile name (e.g. for codex or dsh)")
	cmd.Flags().BoolVar(&gatewayKeyStdin, "gateway-key-stdin", false, "read a custom gateway key from stdin")
	return cmd
}

func agentSetCmd() *cobra.Command {
	var newName, configPath string
	var gatewayKeyStdin bool
	cmd := &cobra.Command{
		Use:   "set <agent> [--name <name>] [--config-path <path|\"\">] [--gateway-key-stdin]",
		Short: "Update an agent's name, config path, or gateway key",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			nameChanged := c.Flags().Changed("name")
			pathChanged := c.Flags().Changed("config-path")
			if !nameChanged && !pathChanged && !gatewayKeyStdin {
				return errors.New("specify at least one of --name, --config-path, or --gateway-key-stdin")
			}
			var validPath string
			if pathChanged {
				var err error
				a := d.FindAgent(args[0])
				var agentType store.AgentType
				if a != nil {
					agentType = a.Type
				}
				validPath, err = agents.ValidateConfigPathForAgent(agentType, configPath)
				if err != nil {
					return err
				}
			}
			var customKey string
			if gatewayKeyStdin {
				var err error
				customKey, err = readSecret()
				if err != nil {
					return err
				}
			}
			return withData(func(s *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				id := a.ID
				if nameChanged {
					if err := d.RenameAgent(id, newName); err != nil {
						return err
					}
				}
				if pathChanged {
					if err := d.SetAgentConfigPath(id, validPath); err != nil {
						return err
					}
				}
				if gatewayKeyStdin {
					if err := s.SetGatewayKey(a.GatewayKeyRef, customKey); err != nil {
						return err
					}
				}
				updated := d.FindAgentByID(id)
				if jsonOutput {
					return printJSON(updated)
				}
				fmt.Printf("updated agent %s (id=%s)\n", updated.Ref(), updated.ID)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&newName, "name", "", "new unique name")
	cmd.Flags().StringVar(&configPath, "config-path", "", "existing config path, or empty string to manage manually")
	cmd.Flags().BoolVar(&gatewayKeyStdin, "gateway-key-stdin", false, "read a custom gateway key from stdin")
	return cmd
}

func agentRotateKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate-key <agent>",
		Short: "Rotate the dedicated gateway key for an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, d, err := readData()
			if err != nil {
				return err
			}
			a := d.FindAgent(args[0])
			if a == nil {
				return fmt.Errorf("agent %q not found", args[0])
			}
			newKey, err := s.RotateGatewayKey(a.GatewayKeyRef)
			if err != nil {
				return err
			}
			// Sync rotated gateway key immediately for agents that store it in config.
			if a.Managed && a.ConfigPath != "" && (a.Type == store.AgentOpenCode || a.Type == store.AgentDSH) {
				if _, err := apply.Apply(s, d, a, apply.Options{Action: "rotate-key", Summary: "sync rotated gateway key"}); err != nil {
					return err
				}
			}
			masked := store.Mask(newKey)
			if jsonOutput {
				return printJSON(map[string]string{
					"id":                 a.ID,
					"name":               a.Ref(),
					"gateway_key_masked": masked,
				})
			}
			fmt.Printf("rotated gateway key for %s: %s\n", a.Ref(), masked)
			return nil
		},
	}
}

func agentEnableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "enable <agent>",
		Short: "Mark an agent instance as managed",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(s *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				if err := d.SetAgentManaged(a.ID, true); err != nil {
					return err
				}
				if _, err := s.EnsureGatewayKey(a.GatewayKeyRef); err != nil {
					return err
				}
				updated := d.FindAgentByID(a.ID)
				if updated.ConfigPath != "" {
					if _, err := apply.Apply(s, d, updated, apply.Options{Action: "enable", Summary: "enable " + updated.Ref()}); err != nil {
						return err
					}
				}
				if jsonOutput {
					return printJSON(updated)
				}
				fmt.Printf("enabled agent %s\n", updated.Ref())
				return nil
			})
		},
	}
}

func agentDisableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "disable <agent>",
		Short: "Mark an agent instance as unmanaged",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(s *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				if err := d.SetAgentManaged(a.ID, false); err != nil {
					return err
				}
				updated := d.FindAgentByID(a.ID)
				var restoredID string
				if updated.ConfigPath != "" {
					var rErr error
					restoredID, rErr = apply.RestoreOriginal(s, updated)
					if rErr != nil {
						return rErr
					}
				}
				if jsonOutput {
					return printJSON(map[string]any{"agent": updated, "restored_backup": restoredID})
				}
				if restoredID != "" {
					fmt.Printf("disabled agent %s (restored backup %s)\n", updated.Ref(), restoredID)
				} else {
					fmt.Printf("disabled agent %s\n", updated.Ref())
				}
				return nil
			})
		},
	}
}

func agentHideCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hide <agent>",
		Short: "Hide a discovered agent instance from the default list",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(_ *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				if err := d.SetAgentHidden(a.ID, true); err != nil {
					return err
				}
				updated := d.FindAgentByID(a.ID)
				if jsonOutput {
					return printJSON(updated)
				}
				fmt.Printf("hidden agent %s\n", updated.Ref())
				return nil
			})
		},
	}
}

func agentUnhideCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unhide <agent>",
		Short: "Restore a hidden agent instance to the default list",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(_ *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				if err := d.SetAgentHidden(a.ID, false); err != nil {
					return err
				}
				updated := d.FindAgentByID(a.ID)
				if jsonOutput {
					return printJSON(updated)
				}
				fmt.Printf("unhidden agent %s\n", updated.Ref())
				return nil
			})
		},
	}
}

func agentRmCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm <agent>",
		Short: "Remove a manually added agent instance",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(s *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				if !a.IsManual() {
					return fmt.Errorf("cannot remove auto-scanned agent %q; use `agent hide %s` instead", a.Ref(), a.Ref())
				}
				refName := a.Ref()
				id := a.ID
				secretRef, err := d.RemoveAgent(id)
				if err != nil {
					return err
				}
				if secretRef != "" {
					if err := s.DeleteSecret(secretRef); err != nil {
						return err
					}
				}
				if jsonOutput {
					return printJSON(map[string]string{"removed": id, "name": refName})
				}
				fmt.Printf("removed agent %s\n", refName)
				return nil
			})
		},
	}
}

func agentModelsCmd() *cobra.Command {
	var addSpecs, rmSpecs []string
	cmd := &cobra.Command{
		Use:   "models <agent> [--add <provider/model>...] [--rm <provider/model>...]",
		Short: "List or update models assigned to an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(s *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				for _, spec := range addSpecs {
					ref, _, _, _, err := d.ResolveModelRef(spec)
					if err != nil {
						return err
					}
					if err := d.AddAgentModel(a.ID, ref); err != nil {
						return err
					}
				}
				for _, spec := range rmSpecs {
					ref, _, _, _, err := d.ResolveModelRef(spec)
					if err != nil {
						return err
					}
					if err := d.RemoveAgentModel(a.ID, ref); err != nil {
						return err
					}
				}
				updated := d.FindAgentByID(a.ID)
				if (len(addSpecs) > 0 || len(rmSpecs) > 0) && updated.Managed && updated.ConfigPath != "" {
					if _, err := apply.Apply(s, d, updated, apply.Options{Action: "models", Summary: "update models for " + updated.Ref()}); err != nil {
						return err
					}
				}
				if jsonOutput {
					return printJSON(map[string]any{
						"agent":         updated.Ref(),
						"default_model": updated.DefaultModel,
						"models":        updated.Models,
					})
				}
				if len(updated.Models) == 0 {
					fmt.Println("no models assigned")
					return nil
				}
				for _, m := range updated.Models {
					mark := " "
					if updated.DefaultModel != nil && *updated.DefaultModel == m {
						mark = "*"
					}
					fmt.Printf("%s %s\n", mark, d.FormatModelRef(m))
				}
				return nil
			})
		},
	}
	cmd.Flags().StringArrayVar(&addSpecs, "add", nil, "model to add (<provider>/<model> or <provider>/<key>/<model>)")
	cmd.Flags().StringArrayVar(&rmSpecs, "rm", nil, "model to remove")
	return cmd
}

func agentUseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "use <agent> <provider/model>",
		Short: "Set the default model for an agent",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return withData(func(s *store.Store, d *store.Data) error {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				ref, _, _, _, err := d.ResolveModelRef(args[1])
				if err != nil {
					return err
				}
				if err := d.SetAgentDefaultModel(a.ID, ref); err != nil {
					return err
				}
				updated := d.FindAgentByID(a.ID)
				if updated.Managed && updated.ConfigPath != "" {
					if _, err := apply.Apply(s, d, updated, apply.Options{Action: "use", Summary: "set default model " + d.FormatModelRef(ref)}); err != nil {
						return err
					}
				}
				if jsonOutput {
					return printJSON(updated)
				}
				fmt.Printf("%s default model set to %s\n", updated.Ref(), d.FormatModelRef(ref))
				return nil
			})
		},
	}
}

func agentApplyCmd() *cobra.Command {
	var applyAll, dryRun bool
	cmd := &cobra.Command{
		Use:   "apply [<agent>|--all] [--dry-run]",
		Short: "Write configuration files for one or all managed agents",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if !applyAll && len(args) == 0 {
				return errors.New("specify an <agent> or pass --all")
			}
			if applyAll && len(args) > 0 {
				return errors.New("cannot specify both <agent> and --all")
			}
			s, d, err := readData()
			if err != nil {
				return err
			}
			var targets []*store.AgentConfig
			if applyAll {
				for i := range d.Agents {
					if d.Agents[i].Managed && !d.Agents[i].Hidden {
						targets = append(targets, &d.Agents[i])
					}
				}
			} else {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				targets = append(targets, a)
			}

			var results []*apply.Result
			for _, a := range targets {
				res, err := apply.Apply(s, d, a, apply.Options{DryRun: dryRun})
				if err != nil {
					return fmt.Errorf("apply %s: %w", a.Ref(), err)
				}
				results = append(results, res)
			}

			if jsonOutput {
				return printJSON(results)
			}
			if len(results) == 0 {
				fmt.Println("no managed agents to apply")
				return nil
			}
			for _, r := range results {
				if r.Skipped {
					fmt.Printf("%s: skipped (%s)\n", r.AgentName, r.SkipReason)
					continue
				}
				changedCount := 0
				for _, f := range r.Files {
					if f.Changed {
						changedCount++
					}
				}
				if dryRun {
					fmt.Printf("%s: would update %d file(s)\n", r.AgentName, changedCount)
					for _, f := range r.Files {
						if f.Changed {
							fmt.Printf("  --- %s ---\n%s", f.Path, f.After)
						}
					}
					continue
				}
				if changedCount == 0 {
					fmt.Printf("%s: up to date\n", r.AgentName)
					continue
				}
				extra := ""
				if r.BackupID != "" {
					extra = fmt.Sprintf(" (backup %s)", r.BackupID)
				}
				if r.NeedsRestart {
					extra += " [restart required]"
				}
				fmt.Printf("%s: updated %d file(s)%s\n", r.AgentName, changedCount, extra)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&applyAll, "all", false, "apply to all managed agents")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show planned changes without writing files")
	return cmd
}

func agentDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor [agent]",
		Short: "Check agents for configuration conflicts and runtime issues",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, d, err := readData()
			if err != nil {
				return err
			}
			var reports []doctor.Report
			if len(args) == 1 {
				a := d.FindAgent(args[0])
				if a == nil {
					return fmt.Errorf("agent %q not found", args[0])
				}
				reports = []doctor.Report{doctor.CheckAgent(s, d, a, doctor.Env{})}
			} else {
				reports = doctor.CheckAll(s, d, doctor.Env{})
			}
			if jsonOutput {
				return printJSON(reports)
			}
			if len(reports) == 0 {
				fmt.Println("no managed agents to check")
				return nil
			}
			for _, rep := range reports {
				fmt.Println(rep.AgentName)
				if len(rep.Issues) == 0 {
					fmt.Println("  ✓ ok")
					continue
				}
				for _, iss := range rep.Issues {
					icon := "⚠"
					if iss.Severity == doctor.SeverityError {
						icon = "✗"
					}
					fmt.Printf("  %s %s\n", icon, iss.Message)
					if iss.Fix != "" {
						fmt.Printf("    fix: %s\n", iss.Fix)
					}
				}
			}
			return nil
		},
	}
}
