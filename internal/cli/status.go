package cli

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/doctor"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/store"
)

func activeGatewayPort(s *store.Store, d *store.Data) int {
	if pid, err := gateway.ReadPID(s); err == nil && pid.Port > 0 {
		return pid.Port
	}
	if d.GatewayPort > 0 {
		return d.GatewayPort
	}
	return store.DefaultGatewayPort
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show gateway and agent overview",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, d, err := readData()
			if err != nil {
				return err
			}
			port := activeGatewayPort(s, d)
			health, healthErr := gateway.CheckHealth(port)
			gwOnline := healthErr == nil

			type agentSummary struct {
				ID           string `json:"id"`
				Name         string `json:"name"`
				Profile      string `json:"profile,omitempty"`
				Type         string `json:"type"`
				Status       string `json:"status"`
				DefaultModel string `json:"default_model,omitempty"`
				Issues       int    `json:"issues"`
			}
			var summaries []agentSummary
			showProfile := false
			for i := range d.Agents {
				a := d.Agents[i]
				if a.Hidden {
					continue
				}
				if a.Profile != "" {
					showProfile = true
				}
				st := "unmanaged"
				issues := 0
				if a.Managed {
					st = "managed"
					rep := doctor.CheckAgent(s, d, &a, doctor.Env{GatewayOnline: &gwOnline})
					issues = len(rep.Issues)
				}
				def := ""
				if a.DefaultModel != nil {
					def = d.FormatModelRef(*a.DefaultModel)
				}
				summaries = append(summaries, agentSummary{
					ID:           a.ID,
					Name:         a.Name,
					Profile:      a.Profile,
					Type:         string(a.Type),
					Status:       st,
					DefaultModel: def,
					Issues:       issues,
				})
			}

			if jsonOutput {
				return printJSON(map[string]any{
					"gateway": map[string]any{
						"running": healthErr == nil,
						"port":    port,
						"health":  health,
					},
					"agents": summaries,
				})
			}

			if healthErr == nil {
				fmt.Printf("gateway   ● running  127.0.0.1:%d  pid %d\n", health.Port, health.PID)
			} else {
				fmt.Printf("gateway   ○ stopped  127.0.0.1:%d\n", port)
			}

			if len(summaries) == 0 {
				fmt.Println("no agents configured (run `agent-0key agent scan` or `agent-0key agent add`)")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			if showProfile {
				fmt.Fprintln(w, "AGENT\tPROFILE\tSTATUS\tDEFAULT MODEL\tISSUES")
			} else {
				fmt.Fprintln(w, "AGENT\tSTATUS\tDEFAULT MODEL\tISSUES")
			}
			for _, a := range summaries {
				def := a.DefaultModel
				if def == "" {
					def = "-"
				}
				iss := "-"
				if a.Issues > 0 {
					iss = fmt.Sprintf("%d", a.Issues)
				}
				if showProfile {
					prof := a.Profile
					if prof == "" {
						prof = "-"
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a.Name, prof, a.Status, def, iss)
				} else {
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.Name, a.Status, def, iss)
				}
			}
			return w.Flush()
		},
	}
}
