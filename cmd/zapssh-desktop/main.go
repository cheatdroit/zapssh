//go:build windows || desktop

// Command zapssh-desktop is zapssh in a window of its own.
//
// On Linux it needs the desktop build tag, so that the command line tool can be
// built and tested on computers without a desktop.
package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/cheatdroit/zapssh/internal/desktop"
	"github.com/cheatdroit/zapssh/internal/sshexec"
)

// version is set when a release is built.
var version = "dev"

// The icon and manifest of the Windows program are made from winres/winres.json.
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,arm64

// browserArgs is only set in builds for TestUI.
var browserArgs []string

//go:embed winres/icon.png
var icon []byte

// closeAgain is how soon a second click on the window's X closes it even
// though the question about open sessions was not answered.
const closeAgain = 5 * time.Second

func main() {
	if code, done := sshexec.HelperMain(); done {
		os.Exit(code)
	}
	if err := run(); err != nil {
		complain(err)
		os.Exit(1)
	}
}

// webData is where the browser engine of Windows keeps its files. They belong to
// this computer, and not in the roaming profile, which is its default.
func webData() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "zapssh", "webview")
}

func run() error {
	if err := checkWebView(); err != nil {
		return err
	}
	sessions := desktop.NewSessions()
	monitors := desktop.NewMonitors()
	var app *application.App
	var window *application.WebviewWindow
	backend := desktop.New(version, func(title string) (string, error) {
		return app.Dialog.OpenFile().SetTitle(title).ShowHiddenFiles(true).AttachToWindow(window).PromptForSingleSelection()
	})
	app = application.New(application.Options{
		Name:        "zapssh",
		Description: "Fast SSH for teams that keep access in Vault or OpenBao",
		Icon:        icon,
		Services:    []application.Service{application.NewService(backend)},
		Assets:      application.AssetOptions{Handler: application.BundledAssetFileServer(desktop.Page()), DisableLogging: true},
		OnShutdown:  func() { monitors.Close(); sessions.Close() },
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "io.github.cheatdroit.zapssh",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.Restore()
					window.Focus()
				}
			},
		},
		Linux:   application.LinuxOptions{ProgramName: "zapssh"},
		Windows: application.WindowsOptions{WebviewUserDataPath: webData(), AdditionalBrowserArgs: browserArgs},
	})
	app.HandleStream("terminal", func(c *application.StreamConn) { sessions.Serve(c) })
	app.HandleStream("monitor", func(c *application.StreamConn) { monitors.Serve(c) })
	var closing atomic.Bool
	var asked atomic.Int64
	app.Event.On("close-now", func(*application.CustomEvent) {
		closing.Store(true)
		window.Close()
	})
	// The size of the screen is known only once the program has started.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		window = app.Window.NewWithOptions(windowOptions(app.Screen.GetPrimary()))
		window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			now := time.Now().UnixMilli()
			if closing.Load() || sessions.Open() == 0 || now-asked.Swap(now) < closeAgain.Milliseconds() {
				return
			}
			e.Cancel()
			app.Event.Emit("close-asked")
		})
	})
	return app.Run()
}

// windowOptions makes the window fill a small screen. Otherwise its title bar
// could be out of reach.
func windowOptions(screen *application.Screen) application.WebviewWindowOptions {
	o := application.WebviewWindowOptions{Title: "zapssh", Width: 1280, Height: 800, MinWidth: 640, MinHeight: 420, URL: "/"}
	if screen == nil {
		return o
	}
	room := screen.WorkArea
	if room.Width < o.Width+40 || room.Height < o.Height+40 {
		o.StartState = application.WindowStateMaximised
		o.Width = min(o.Width, room.Width*9/10)
		o.Height = min(o.Height, room.Height*9/10)
	}
	return o
}
