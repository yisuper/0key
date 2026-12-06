package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/agent-0key/agent-0key/internal/store"
	"github.com/agent-0key/agent-0key/internal/webui"
)

func webCmd() *cobra.Command {
	var bind string
	var port int
	var key string

	cmd := &cobra.Command{
		Use:   "web [--bind 127.0.0.1] [--port 4101] [--key <key>]",
		Short: "Start the WebUI server",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := store.Open()
			if err != nil {
				return err
			}
			keyWasGenerated := key == ""
			srv, err := webui.New(webui.Options{
				Bind:  bind,
				Port:  port,
				Key:   key,
				Store: s,
			})
			if err != nil {
				return err
			}

			fmt.Fprintf(os.Stderr, "WARNING: Only use agent-0key WebUI on a trusted/secure network. WebUI can read and write API keys.\n")
			if bind != "127.0.0.1" && bind != "localhost" && bind != "::1" {
				fmt.Fprintf(os.Stderr, "WARNING: WebUI is bound to %s (non-loopback). Traffic is plain HTTP; use a trusted LAN, VPN, or SSH tunnel.\n", bind)
			}

			displayHost := bind
			if displayHost == "0.0.0.0" || displayHost == "::" {
				displayHost = "127.0.0.1"
			}
			fmt.Printf("WebUI listening on http://%s\n", srv.Addr())
			if keyWasGenerated {
				fmt.Printf("Access Key: %s\n", srv.AccessKey())
				fmt.Printf("Open URL:   http://%s:%d/?key=%s\n", displayHost, port, srv.AccessKey())
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return srv.Serve(ctx)
		},
	}
	cmd.Flags().StringVar(&bind, "bind", "127.0.0.1", "IP address to bind (e.g. 127.0.0.1, 0.0.0.0, or a specific IP)")
	cmd.Flags().IntVar(&port, "port", 4101, "port to listen on")
	cmd.Flags().StringVar(&key, "key", "", "access key (auto-generated and printed if omitted)")
	return cmd
}
