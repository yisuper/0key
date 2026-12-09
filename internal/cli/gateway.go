package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/apply"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/store"
)

func gatewayCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "gateway", Short: "Manage the local LLM gateway"}
	cmd.AddCommand(
		gatewayStartCmd(),
		gatewayStopCmd(),
		gatewayStatusCmd(),
		gatewayLogsCmd(),
	)
	return cmd
}

func gatewayStartCmd() *cobra.Command {
	var foreground bool
	var port int

	cmd := &cobra.Command{
		Use:   "start [--foreground] [--port <port>]",
		Short: "Start the local gateway",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, d, err := readData()
			if err != nil {
				return err
			}
			if port <= 0 {
				port = d.GatewayPort
				if port <= 0 {
					port = store.DefaultGatewayPort
				}
			}

			if info, err := gateway.CheckHealth(port); err == nil {
				if jsonOutput {
					return printJSON(info)
				}
				fmt.Printf("gateway already running on 127.0.0.1:%d (pid %d)\n", info.Port, info.PID)
				return nil
			}

			if foreground {
				if err := ensureVaultUnlocked(s); err != nil {
					return err
				}
				ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
				defer stop()
				_, _ = apply.SilentRetakeover(s)
				gw := gateway.New(s, gateway.Options{Port: port})
				apiSrv := api.New(api.Options{Store: s, Gateway: gw, AllowKeyAccess: false})
				gw.SetAPIHandler(apiSrv.Handler())
				fmt.Fprintf(os.Stderr, "0key gateway listening on 127.0.0.1:%d (pid %d)\n", port, os.Getpid())
				return gateway.ServeGateway(ctx, s, gw)
			}

			info, err := startGatewayBackground(s, port)
			if err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(info)
			}
			fmt.Printf("gateway started on 127.0.0.1:%d (pid %d)\n", info.Port, info.PID)
			return nil
		},
	}
	cmd.Flags().BoolVar(&foreground, "foreground", false, "run in the foreground")
	cmd.Flags().IntVar(&port, "port", 0, "override listening port")
	return cmd
}

// startGatewayBackground spawns a detached `0key gateway start --foreground`
// process and waits up to 4 seconds for it to report healthy on port.
func startGatewayBackground(s *store.Store, port int) (*gateway.HealthInfo, error) {
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	if info, err := gateway.CheckHealth(port); err == nil {
		return info, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(gateway.LogPath(s), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	args := []string{"gateway", "start", "--foreground", "--port", fmt.Sprintf("%d", port)}
	sub := exec.Command(exe, args...)
	sub.Stdout = logFile
	sub.Stderr = logFile
	detachProc(sub)
	if err := sub.Start(); err != nil {
		return nil, fmt.Errorf("failed to start gateway: %w", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if info, err := gateway.CheckHealth(port); err == nil {
			return info, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, fmt.Errorf("gateway did not become healthy on 127.0.0.1:%d (see %s)", port, gateway.LogPath(s))
}

func gatewayStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the running local gateway",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := store.Open()
			if err != nil {
				return err
			}
			if err := gateway.StopProcess(s); err != nil {
				return err
			}
			if jsonOutput {
				return printJSON(map[string]any{"stopped": true})
			}
			fmt.Println("gateway stopped")
			return nil
		},
	}
}

func gatewayStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show local gateway status",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, d, err := readData()
			if err != nil {
				return err
			}
			port := activeGatewayPort(s, d)
			info, err := gateway.CheckHealth(port)
			if err != nil {
				if jsonOutput {
					return printJSON(map[string]any{"running": false, "port": port})
				}
				fmt.Printf("gateway  ○ stopped  127.0.0.1:%d\n", port)
				return nil
			}
			if jsonOutput {
				return printJSON(map[string]any{"running": true, "health": info})
			}
			fmt.Printf("gateway  ● running  127.0.0.1:%d  pid %d  uptime %s\n",
				info.Port, info.PID, (time.Duration(info.UptimeSec) * time.Second).String())
			fmt.Printf("today    %d requests  %.1f%% errors  p50 %dms\n",
				info.Stats.TodayRequests, info.Stats.ErrorRate*100, info.Stats.P50LatencyMs)
			return nil
		},
	}
}

func gatewayLogsCmd() *cobra.Command {
	var limit int
	var follow bool

	cmd := &cobra.Command{
		Use:   "logs [-n 50] [-f]",
		Short: "Show recent gateway activity logs",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := store.Open()
			if err != nil {
				return err
			}
			act := gateway.NewActivityLog(gateway.ActivityPath(s), 1000)
			entries := act.List(gateway.ActivityFilter{Limit: limit})
			if jsonOutput {
				return printJSON(entries)
			}
			// Print oldest-first for readability in logs.
			for i := len(entries) - 1; i >= 0; i-- {
				printActivityLine(entries[i])
			}
			if !follow {
				return nil
			}
			return tailActivityFile(gateway.ActivityPath(s))
		},
	}
	cmd.Flags().IntVarP(&limit, "lines", "n", 50, "number of recent entries to show")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow new activity log entries")
	return cmd
}

func printActivityLine(e gateway.ActivityEntry) {
	ts := e.Timestamp.Local().Format("15:04:05")
	route := "-"
	if e.ProviderName != "" {
		route = e.ProviderName + "/" + e.KeyName
	}
	toks := ""
	if e.InputTokens > 0 || e.OutputTokens > 0 {
		toks = fmt.Sprintf("  %d/%d tok", e.InputTokens, e.OutputTokens)
	}
	errPart := ""
	if e.Error != "" {
		errPart = "  " + e.Error
	}
	fmt.Printf("%s  %-14s  %-24s  %-20s  %3d  %4dms%s%s\n",
		ts, e.AgentName, e.Model, route, e.StatusCode, e.LatencyMs, toks, errPart)
}

func tailActivityFile(path string) error {
	var offset int64
	if fi, err := os.Stat(path); err == nil {
		offset = fi.Size()
	}
	for {
		time.Sleep(500 * time.Millisecond)
		fi, err := os.Stat(path)
		if err != nil || fi.Size() <= offset {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		_, _ = f.Seek(offset, 0)
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var e gateway.ActivityEntry
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				printActivityLine(e)
			}
		}
		offset, _ = f.Seek(0, 1)
		f.Close()
	}
}
