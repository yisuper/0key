//go:build !nogui

package gui

import (
	"context"
	"fmt"
	"net/http"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/apply"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/store"
	"github.com/agent-0key/agent-0key/internal/uiassets"
)

// Supported reports whether this binary includes the desktop GUI.
const Supported = true

type desktopHost struct{}

func (desktopHost) IsDesktop() bool       { return true }
func (desktopHost) Notify(string, string) {}

// Run starts the Wails v3 desktop GUI, SystemTray, and (if none is already
// running on the configured port) an in-process local gateway.
func Run(s *store.Store) error {
	d, err := s.Load()
	if err != nil {
		return err
	}
	port := d.GatewayPort
	if port <= 0 {
		port = store.DefaultGatewayPort
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Single-gateway model: if no gateway is healthy on port, run one in-process.
	var localGW *gateway.Gateway
	if _, err := gateway.CheckHealth(port); err != nil {
		localGW = gateway.New(s, gateway.Options{Port: port})
		apiForGW := api.New(api.Options{Store: s, Gateway: localGW, AllowKeyAccess: false})
		localGW.SetAPIHandler(apiForGW.Handler())
		go func() {
			_ = gateway.ServeGateway(ctx, s, localGW)
		}()
	}

	// Desktop in-process handler: shares the exact same /0key/api and embedded SPA as WebUI,
	// with desktop privileges (AllowKeyAccess=true) and no TCP auth overhead.
	desktopAPI := api.New(api.Options{
		Store:          s,
		Gateway:        localGW,
		Host:           desktopHost{},
		AllowKeyAccess: true,
	})
	mux := http.NewServeMux()
	mux.Handle("/0key/api/", desktopAPI.Handler())
	mux.Handle("/", uiassets.FileServer())

	app := application.New(application.Options{
		Name:        "agent-0key",
		Description: "Manage LLM API keys and configure agents",
		Assets: application.AssetOptions{
			Handler: mux,
		},
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "agent-0key",
		Width:     980,
		Height:    680,
		MinWidth:  720,
		MinHeight: 500,
		URL:       "/",
	})

	// SystemTray with quick model switching per managed agent.
	tray := app.SystemTray.New()
	tray.SetLabel("0key")
	tray.SetTooltip("agent-0key")
	tray.SetMenu(buildTrayMenu(app, win, s))

	return app.Run()
}

func buildTrayMenu(app *application.App, win *application.WebviewWindow, s *store.Store) *application.Menu {
	menu := app.NewMenu()
	menu.Add("Open agent-0key").OnClick(func(_ *application.Context) {
		win.Show()
		win.Focus()
	})
	menu.AddSeparator()

	if d, err := s.Load(); err == nil {
		added := 0
		for _, a := range d.Agents {
			if a.Hidden || !a.Managed || len(a.Models) == 0 {
				continue
			}
			agentID := a.ID
			sub := menu.AddSubmenu(a.Ref())
			for _, ref := range a.Models {
				r := ref
				label := d.FormatModelRef(r)
				if a.DefaultModel != nil && *a.DefaultModel == r {
					label = "✓ " + label
				}
				sub.Add(label).OnClick(func(_ *application.Context) {
					cur, err := s.Load()
					if err != nil {
						return
					}
					if err := cur.SetAgentDefaultModel(agentID, r); err != nil {
						return
					}
					_ = s.Save(cur)
					if ag := cur.FindAgentByID(agentID); ag != nil && ag.ConfigPath != "" {
						_, _ = apply.Apply(s, cur, ag, apply.Options{Action: "tray", Summary: fmt.Sprintf("switch default model to %s", cur.FormatModelRef(r))})
					}
				})
			}
			added++
		}
		if added > 0 {
			menu.AddSeparator()
		}
	}

	menu.Add("Quit").OnClick(func(_ *application.Context) {
		app.Quit()
	})
	return menu
}
