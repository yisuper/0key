package cli

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/backup"
	"github.com/agent-0key/agent-0key/internal/store"
)

func historyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "history", Short: "Inspect and restore configuration backups"}

	var agentFilter string
	list := &cobra.Command{
		Use:   "list [--agent <agent>]",
		Short: "List backup snapshots",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, d, err := readData()
			if err != nil {
				return err
			}
			filterID := agentFilter
			if filterID != "" {
				if a := d.FindAgent(filterID); a != nil {
					filterID = a.ID
				}
			}
			mgr := backup.NewManager(s.BackupBaseDir())
			entries, err := mgr.List(filterID)
			if err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(entries)
			}
			if len(entries) == 0 {
				fmt.Println("no backups yet")
				return nil
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tTIME\tAGENT\tACTION\tFILES\tSUMMARY")
			for _, e := range entries {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n",
					e.ID,
					e.Timestamp.Local().Format("2006-01-02 15:04:05"),
					e.AgentName,
					e.Action,
					len(e.Files),
					e.Summary,
				)
			}
			return w.Flush()
		},
	}
	list.Flags().StringVar(&agentFilter, "agent", "", "filter by agent ID or name")

	restore := &cobra.Command{
		Use:   "restore <id>",
		Short: "Restore files from a backup snapshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			s, err := store.Open()
			if err != nil {
				return err
			}
			mgr := backup.NewManager(s.BackupBaseDir())
			entry, err := mgr.Restore(args[0])
			if err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(entry)
			}
			fmt.Printf("restored backup %s (%s, %d file(s))\n", entry.ID, entry.AgentName, len(entry.Files))
			return nil
		},
	}

	cmd.AddCommand(list, restore)
	return cmd
}
