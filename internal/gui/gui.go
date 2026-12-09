//go:build !nogui

package gui

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/apply"
	"github.com/agent-0key/agent-0key/internal/gateway"
	"github.com/agent-0key/agent-0key/internal/nativehost"
	"github.com/agent-0key/agent-0key/internal/store"
	"github.com/agent-0key/agent-0key/internal/uiassets"
)

// Supported reports whether this binary includes the desktop GUI.
const Supported = true

//go:embed icon.png
var appIcon []byte

//go:embed tray_icon.png
var trayIcon []byte

// hasMacBundleIcon reports whether this process is running from a macOS .app
// bundle that ships its own icon (Assets.car / .icns). Returning true avoids
// overwriting the bundle's native macOS Dock icon with the raw runtime PNG.
func hasMacBundleIcon() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	resDir := filepath.Join(filepath.Dir(exe), "..", "Resources")
	for _, name := range []string{"Assets.car", "0key.icns", "AppIcon.icns"} {
		if _, err := os.Stat(filepath.Join(resDir, name)); err == nil {
			return true
		}
	}
	return false
}

// paddedTrayIcon adds transparent margin around a PNG so the glyph matches
// native macOS menu bar icon proportions (~16pt glyph inside 22pt status bar).
func paddedTrayIcon(src []byte, marginRatio float64) []byte {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return src
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	padX := int(float64(w) * marginRatio)
	padY := int(float64(h) * marginRatio)
	dst := image.NewNRGBA(image.Rect(0, 0, w+2*padX, h+2*padY))
	draw.Draw(dst, image.Rect(padX, padY, padX+w, padY+h), img, b.Min, draw.Src)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return src
	}
	return out.Bytes()
}

type desktopHost struct {
	app         *application.App
	store       *store.Store
	api         *api.Server
	ownsGateway bool
	allowQuit   *atomic.Bool

	// winOpMu serializes window creation, focus, and Lite-mode teardown so
	// concurrent tray clicks / menu clicks can never spawn duplicate windows.
	winOpMu sync.Mutex

	winMu         sync.Mutex
	win           *application.WebviewWindow
	winAllowClose *atomic.Bool

	idleMu    sync.Mutex
	idleTimer *time.Timer

	trayMu sync.Mutex
	tray   *application.SystemTray
}

func (h *desktopHost) IsDesktop() bool       { return true }
func (h *desktopHost) Notify(string, string) {}
func (h *desktopHost) OnStateChanged()       { h.refreshTrayMenu() }

func (h *desktopHost) SaveFileDialog(defaultFilename string) (string, error) {
	if h.app == nil {
		return "", fmt.Errorf("desktop app not initialized")
	}
	dlg := h.app.Dialog.SaveFile().
		SetFilename(defaultFilename).
		AddFilter("JSON Files", "*.json").
		CanCreateDirectories(true)
	if home, err := os.UserHomeDir(); err == nil {
		downloads := filepath.Join(home, "Downloads")
		if fi, err := os.Stat(downloads); err == nil && fi.IsDir() {
			dlg.SetDirectory(downloads)
		}
	}
	h.winMu.Lock()
	w := h.win
	h.winMu.Unlock()
	if w != nil {
		dlg.AttachToWindow(w)
	}
	return dlg.PromptForSingleSelection()
}

func (h *desktopHost) refreshTrayMenu() {
	h.trayMu.Lock()
	tray := h.tray
	h.trayMu.Unlock()
	if tray == nil || h.app == nil {
		return
	}
	tray.SetMenu(buildTrayMenu(h.app, h, h.store))
}

func (h *desktopHost) stopIdleTimer() {
	h.idleMu.Lock()
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	h.idleMu.Unlock()
}

func (h *desktopHost) openOrFocusWindow() *application.WebviewWindow {
	h.winOpMu.Lock()
	defer h.winOpMu.Unlock()

	h.stopIdleTimer()

	h.winMu.Lock()
	w := h.win
	h.winMu.Unlock()

	created := false
	if w == nil && h.app != nil {
		w = h.createWindowLocked()
		created = true
	}
	if w != nil {
		if !created {
			w.Restore()
			w.Show()
		}
		w.Focus()
	}
	return w
}

func (h *desktopHost) createWindow() *application.WebviewWindow {
	h.winOpMu.Lock()
	defer h.winOpMu.Unlock()
	return h.createWindowLocked()
}

func (h *desktopHost) createWindowLocked() *application.WebviewWindow {
	// Per-window close gate: set to true permanently by enterLiteMode() before
	// calling w.Close(). Because Wails v3 dispatches WindowClosing asynchronously
	// over an event channel, a shared flag reset right after w.Close() would
	// race back to false before the hook runs and accidentally cancel the close.
	allowClose := &atomic.Bool{}
	w := h.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "0key",
		Width:     980,
		Height:    680,
		MinWidth:  720,
		MinHeight: 500,
		URL:       "/",
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 28,
		},
		Linux: application.LinuxWindow{
			Icon: appIcon,
		},
	})
	if h.ownsGateway {
		w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			if h.allowQuit.Load() || allowClose.Load() {
				return
			}
			if cur, err := h.store.Load(); err == nil && cur.GatewayDisabled {
				return
			}
			w.Hide()
			e.Cancel()
			h.scheduleLiteModeIfConfigured()
		})
	}
	h.winMu.Lock()
	h.win = w
	h.winAllowClose = allowClose
	h.winMu.Unlock()
	return w
}

func (h *desktopHost) scheduleLiteModeIfConfigured() {
	if !h.ownsGateway {
		return
	}
	d, err := h.store.Load()
	if err != nil || d.LiteModeIdleMins <= 0 {
		return
	}
	dur := time.Duration(d.LiteModeIdleMins) * time.Minute
	h.idleMu.Lock()
	if h.idleTimer != nil {
		h.idleTimer.Stop()
	}
	h.idleTimer = time.AfterFunc(dur, func() {
		h.enterLiteMode()
	})
	h.idleMu.Unlock()
}

// enterLiteMode closes/destroys the WebView window to free memory while keeping
// the local gateway and SystemTray alive. Clicking "Open 0key" recreates it.
func (h *desktopHost) enterLiteMode() {
	if !h.ownsGateway {
		return
	}
	h.winOpMu.Lock()
	defer h.winOpMu.Unlock()

	h.stopIdleTimer()

	h.winMu.Lock()
	w := h.win
	allowClose := h.winAllowClose
	h.win = nil
	h.winAllowClose = nil
	h.winMu.Unlock()

	if w != nil {
		if allowClose != nil {
			allowClose.Store(true)
		}
		// Navigate to about:blank before closing so WebKit/WebKitGTK immediately
		// tears down the SPA DOM, JS heap, and SSE stream even if the engine keeps
		// a warm standby WebContent process alive.
		w.SetURL("about:blank")
		w.Close()
		go func() {
			time.Sleep(300 * time.Millisecond)
			debug.FreeOSMemory()
			trimOSMemory()
		}()
	}
}

func (h *desktopHost) HideToTray() {
	h.winMu.Lock()
	w := h.win
	h.winMu.Unlock()
	if w != nil {
		w.Hide()
		h.scheduleLiteModeIfConfigured()
	}
}

func (h *desktopHost) ConfirmQuit() {
	if h.allowQuit != nil {
		h.allowQuit.Store(true)
	}
	if h.app != nil {
		h.app.Quit()
	}
}

func (h *desktopHost) needsQuitConfirmation() bool {
	if h.allowQuit.Load() || !h.ownsGateway {
		return false
	}
	cur, err := h.store.Load()
	if err != nil || cur.GatewayDisabled {
		return false
	}
	for _, a := range cur.Agents {
		if a.Managed && !a.Hidden {
			return true
		}
	}
	return false
}

func (h *desktopHost) showQuitPrompt() {
	// Mark pendingQuit BEFORE showing/recreating the window so both an already-open
	// window (via focus/poll) and a freshly recreated Lite-mode window (on mount)
	// reliably pick up the quit confirmation prompt without timing races.
	if h.api != nil {
		h.api.RequestQuit()
	}
	go h.openOrFocusWindow()
}

func (h *desktopHost) requestQuit() {
	if h.needsQuitConfirmation() {
		h.showQuitPrompt()
		return
	}
	h.ConfirmQuit()
}

// Run starts the Wails v3 desktop GUI, SystemTray, and (if none is already
// running on the configured port) an in-process local gateway.
func Run(s *store.Store) error {
	// Silently re-take over any agents whose original configs were temporarily
	// restored on the previous quit.
	_, _ = apply.SilentRetakeover(s)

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

	// Single-gateway model: if no gateway is healthy on port (and not in direct mode),
	// run one in-process. Secondary instances do not own the gateway or create a tray.
	var allowQuit atomic.Bool
	host := &desktopHost{
		store:     s,
		allowQuit: &allowQuit,
	}

	var localGW *gateway.Gateway
	var apiForGW *api.Server
	if !d.GatewayDisabled {
		if _, err := gateway.CheckHealth(port); err != nil {
			localGW = gateway.New(s, gateway.Options{Port: port})
			apiForGW = api.New(api.Options{
				Store:          s,
				Gateway:        localGW,
				AllowKeyAccess: false,
				OnExtensionImport: func(notice nativehost.ImportNotice) {
					if host.api != nil {
						host.api.BroadcastExtensionImport(notice)
					}
				},
			})
			localGW.SetAPIHandler(apiForGW.Handler())
			go func() {
				_ = gateway.ServeGateway(ctx, s, localGW)
			}()
		}
	}
	ownsGateway := localGW != nil
	host.ownsGateway = ownsGateway
	_ = apiForGW

	// Desktop in-process handler: shares the exact same /0key/api and embedded SPA as WebUI,
	// with desktop privileges (AllowKeyAccess=true) and no TCP auth overhead.
	desktopAPI := api.New(api.Options{
		Store:          s,
		Gateway:        localGW,
		Host:           host,
		AllowKeyAccess: true,
	})
	host.api = desktopAPI
	mux := http.NewServeMux()
	mux.Handle("/0key/api/", desktopAPI.Handler())
	mux.Handle("/", uiassets.FileServer())

	ensureLinuxDesktopEntry(appIcon)

	var runtimeAppIcon []byte
	if !hasMacBundleIcon() {
		runtimeAppIcon = appIcon
	}

	app := application.New(application.Options{
		Name:        "0key",
		Description: "Manage LLM API keys and configure agents",
		Icon:        runtimeAppIcon,
		Assets: application.AssetOptions{
			Handler: mux,
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: !ownsGateway,
		},
		Linux: application.LinuxOptions{
			DisableQuitOnLastWindowClosed: ownsGateway,
			ApplicationID:                 linuxAppID,
			ProgramName:                   linuxAppID,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: ownsGateway,
		},
		ShouldQuit: func() bool {
			if host.needsQuitConfirmation() {
				host.showQuitPrompt()
				return false
			}
			return true
		},
	})
	host.app = app
	if runtime.GOOS == "darwin" && len(runtimeAppIcon) > 0 {
		app.Event.OnApplicationEvent(events.Mac.ApplicationDidFinishLaunching, func(_ *application.ApplicationEvent) {
			app.SetIcon(runtimeAppIcon)
		})
	}
	host.createWindow()

	if ownsGateway {
		// SystemTray with quick model switching and Lite mode (primary instance only).
		tray := app.SystemTray.New()
		host.trayMu.Lock()
		host.tray = tray
		host.trayMu.Unlock()
		if runtime.GOOS == "darwin" {
			tray.SetTemplateIcon(paddedTrayIcon(trayIcon, 0.16))
		} else {
			tray.SetIcon(appIcon)
		}
		tray.SetTooltip("0key")
		tray.SetMenu(buildTrayMenu(app, host, s))
		if runtime.GOOS == "windows" {
			tray.OnClick(func() {
				go host.openOrFocusWindow()
			})
			tray.OnRightClick(func() {
				host.refreshTrayMenu()
				tray.OpenMenu()
			})
		}
	}

	return app.Run()
}

func buildTrayMenu(app *application.App, host *desktopHost, s *store.Store) *application.Menu {
	menu := app.NewMenu()
	menu.Add("Open 0key").OnClick(func(_ *application.Context) {
		go host.openOrFocusWindow()
	})
	menu.Add("Enter Lite Mode").OnClick(func(_ *application.Context) {
		go host.enterLiteMode()
	})
	menu.AddSeparator()

	if d, err := s.Load(); err == nil {
		added := 0
		for i := range d.Agents {
			a := d.Agents[i]
			if a.Hidden || !a.Managed {
				continue
			}
			refs := trayAgentModelRefs(d, &a)
			if len(refs) == 0 {
				continue
			}
			agentID := a.ID
			sub := menu.AddSubmenu(a.Ref())
			for _, ref := range refs {
				r := ref
				label := d.FormatModelRef(r)
				if a.DefaultModel != nil && *a.DefaultModel == r {
					label = "✓ " + label
				}
				sub.Add(label).OnClick(func(_ *application.Context) {
					go func() {
						cur, err := s.Load()
						if err != nil {
							return
						}
						if err := cur.SetAgentDefaultModel(agentID, r); err != nil {
							return
						}
						if err := s.Save(cur); err != nil {
							return
						}
						if ag := cur.FindAgentByID(agentID); ag != nil && ag.ConfigPath != "" {
							_, _ = apply.Apply(s, cur, ag, apply.Options{Action: "tray", Summary: fmt.Sprintf("switch default model to %s", cur.FormatModelRef(r))})
						}
						host.refreshTrayMenu()
						if host.api != nil {
							host.api.NotifyStateChanged()
						}
					}()
				})
			}
			added++
		}
		if added > 0 {
			menu.AddSeparator()
		}
	}

	menu.Add("Quit").OnClick(func(_ *application.Context) {
		go host.requestQuit()
	})
	return menu
}

// trayAgentModelRefs returns all enabled, protocol-compatible models an agent
// can switch to from the system tray, starting with its effective active models.
func trayAgentModelRefs(d *store.Data, a *store.AgentConfig) []store.ModelRef {
	if d == nil || a == nil {
		return nil
	}
	hidden := make(map[store.ModelRef]bool, len(a.HiddenModels))
	for _, h := range a.HiddenModels {
		hidden[h] = true
	}
	seen := map[store.ModelRef]bool{}
	var out []store.ModelRef
	add := func(ref store.ModelRef) {
		if hidden[ref] || seen[ref] {
			return
		}
		seen[ref] = true
		out = append(out, ref)
	}
	for _, ref := range d.EffectiveAgentModelRefs(a) {
		add(ref)
	}
	for i := range d.Providers {
		p := &d.Providers[i]
		if p.Disabled {
			continue
		}
		for j := range p.Keys {
			k := &p.Keys[j]
			if k.Disabled {
				continue
			}
			for mIdx := range k.Models {
				m := &k.Models[mIdx]
				if !m.Enabled || !a.SupportsModel(*m) {
					continue
				}
				add(store.ModelRef{KeyID: k.ID, ModelID: m.ID})
			}
		}
	}
	return out
}
