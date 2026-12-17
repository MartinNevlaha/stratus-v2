// Command stratus-app is the Stratus desktop window for Linux: every project's
// dashboard in one window, a tray icon and desktop notifications for sessions
// that wait for the user. It starts project servers detached; closing the
// window hides it to the tray, and quitting leaves servers, terminals and
// Claude sessions running.
//
//	stratus-app [--hidden]             open the window (--hidden: start in the tray)
//	stratus-app install [--autostart]  add the menu entry (--autostart: also start hidden at login)
//	stratus-app uninstall              remove the menu entry, its icon and the autostart entry
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/desktop"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/icon"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/projects"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/servers"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/shell"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/tray"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

const (
	windowName      = "main"
	versionInterval = time.Minute
	versionTimeout  = 10 * time.Second
)

func main() {
	log.SetPrefix("stratus-app: ")
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	name, rest := "", args
	if len(args) > 0 && (args[0] == "install" || args[0] == "uninstall") {
		name, rest = args[0], args[1:]
	}
	// ExitOnError: -h prints the usage and exits before anything runs.
	flags := flag.NewFlagSet(strings.TrimSpace("stratus-app "+name), flag.ExitOnError)
	var autostart, hidden *bool
	switch name {
	case "install":
		autostart = flags.Bool("autostart", false, "also start the app hidden in the tray at login")
	case "":
		hidden = flags.Bool("hidden", false, "start with the window hidden in the tray")
	}
	if err := flags.Parse(rest); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (commands: install, uninstall)", flags.Arg(0))
	}
	switch name {
	case "install":
		return install(*autostart)
	case "uninstall":
		return uninstall()
	}
	return runApp(*hidden)
}

// install adds the menu entry and icon for this binary and, with autostart,
// the entry that starts it hidden at login. It prints each file it wrote.
func install(autostart bool) error {
	exe, err := executable()
	if err != nil {
		return err
	}
	p, err := desktopPaths()
	if err != nil {
		return err
	}
	if err := desktop.Install(p, exe, icon.AppIcon(), autostart); err != nil {
		return err
	}
	written := []string{p.MenuEntryFile(), p.IconFile()}
	if autostart {
		written = append(written, p.AutostartFile())
	}
	for _, path := range written {
		fmt.Println(path)
	}
	return nil
}

func uninstall() error {
	p, err := desktopPaths()
	if err != nil {
		return err
	}
	return desktop.Uninstall(p)
}

func desktopPaths() (desktop.Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return desktop.Paths{}, fmt.Errorf("find the home directory: %w", err)
	}
	return desktop.DefaultPaths(home, os.Getenv), nil
}

// executable is this binary's path with symlinks resolved.
func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the stratus-app binary: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", exe, err)
	}
	return resolved, nil
}

// runApp runs the window, the tray, the notifications, the shell server and
// the watcher until the user quits from the tray.
func runApp(hidden bool) error {
	if err := desktop.DefaultWebKitEnv(os.Getenv, os.Setenv); err != nil {
		return err
	}
	ns := notifications.New()
	// A second instance exits inside New and shows this one's window.
	app := application.New(application.Options{
		Name:        "Stratus",
		Description: "Projekty, terminály a agenti Claude Code",
		Icon:        icon.AppIcon(),
		Assets:      application.AssetOptions{Handler: http.NotFoundHandler()},
		Services:    []application.Service{application.NewService(ns)},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               "com.nevlaha.stratus-app",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { showWindow() },
		},
		Linux: application.LinuxOptions{DisableQuitOnLastWindowClosed: true, ProgramName: "stratus-app"},
	})

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	appDir := filepath.Join(home, ".stratus", "app")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", appDir, err)
	}
	registry, err := projects.Load(filepath.Join(appDir, "projects.json"))
	if err != nil {
		return err
	}
	stratusBin, err := servers.FindStratus(exe, exec.LookPath, home)
	stratusMissing := err != nil
	if stratusMissing {
		// Without the binary no project's port can be read, so the watcher
		// reports every project as not running.
		log.Print(err)
	}
	mgr := &servers.Manager{Stratus: stratusBin, Home: home, LogDir: filepath.Join(appDir, "logs")}
	watcher := &watch.Watcher{Fetch: watch.FetchFrom(mgr, nil), Projects: registry.List}
	var installed versionCache

	token, err := shell.NewToken()
	if err != nil {
		return err
	}
	ln, err := shell.Listen()
	if err != nil {
		return err
	}
	shellSrv := shell.New(shell.Options{
		Token:          token,
		Assets:         shell.Assets(),
		Projects:       registry,
		Servers:        mgr,
		State:          watcher,
		DataDir:        projects.DefaultDataDir(home, os.Getenv),
		Installed:      installed.Get,
		StratusMissing: stratusMissing,
		PickFolder: func() (string, error) {
			dir, err := app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).
				SetTitle("Vyber priečinok projektu").PromptForSingleSelection()
			if err != nil {
				return "", fmt.Errorf("pick a project folder: %w", err)
			}
			return dir, nil
		},
		ReadClipboard:  app.Clipboard.Text,
		WriteClipboard: app.Clipboard.SetText,
	})

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      windowName,
		Title:     "Stratus",
		Width:     1400,
		Height:    900,
		MinWidth:  900,
		MinHeight: 600,
		URL:       "http://" + ln.Addr().String() + "/?t=" + token,
		Hidden:    hidden,
		// The page's background, so the window does not flash white before
		// the page paints.
		BackgroundColour: application.NewRGB(0x0d, 0x11, 0x17),
	})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide() // the app stays in the tray
		e.Cancel()
	})

	view := newTrayView(app, shellSrv.Focus)
	notes := &notifier{ns: ns, focus: shellSrv.Focus, byID: make(map[string]watch.Notification)}
	watcher.OnChange = func(states []watch.ProjectState) {
		shellSrv.Publish(states) // synchronously: the shell keeps publications in order
		view.update(states)
	}
	watcher.OnNotify = notes.send
	ns.OnNotificationResponse(notes.clicked)

	// Nothing publishes before the app runs: tray updates need the GTK main
	// loop, and work handed to it before Run could overtake the tray's own
	// setup. The page's requests wait in the listener's backlog until then.
	// The app's context ends when the user quits; servers keep running.
	ctx := app.Context()
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go serveShell(ln, shellSrv)
		go watcher.Run(ctx)
		if !stratusMissing {
			go watchVersion(ctx, mgr, &installed, shellSrv)
		}
	})

	if err := app.Run(); err != nil {
		return fmt.Errorf("run the window: %w", err)
	}
	return nil
}

// showWindow brings the window up. It looks the window up by name, so a
// second instance that starts before the window exists does no harm.
func showWindow() {
	if w, ok := application.Get().Window.GetByName(windowName); ok {
		w.Show()
		w.Focus()
	}
}

// toggleWindow hides the window when it is visible and shows it otherwise.
func toggleWindow() {
	w, ok := application.Get().Window.GetByName(windowName)
	if !ok {
		return
	}
	if w.IsVisible() {
		w.Hide()
		return
	}
	w.Show()
	w.Focus()
}

// serveShell serves the shell page and its API on ln. The server has no
// WriteTimeout: the page's event stream stays open.
func serveShell(ln net.Listener, shellSrv *shell.Server) {
	srv := &http.Server{Handler: shellSrv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(ln); err != nil {
		log.Printf("shell server: %v", err)
	}
}

// trayView keeps the tray's icon, tooltip and menu in step with the projects.
// Only the Watcher's OnChange calls update, and the Watcher serializes it, so
// the fields that remember what the tray shows need no lock.
type trayView struct {
	app   *application.App
	tray  *application.SystemTray
	menu  *application.Menu
	focus func(root, terminalID string)

	entries   []tray.Entry
	tooltip   string
	attention bool
}

// newTrayView sets the tray up before the app runs, so that it starts with
// its name, icon, tooltip and menu.
func newTrayView(app *application.App, focus func(root, terminalID string)) *trayView {
	v := &trayView{
		app:     app,
		tray:    app.SystemTray.New(),
		menu:    application.NewMenu(),
		focus:   focus,
		tooltip: tray.Tooltip(nil),
	}
	v.tray.SetLabel("Stratus") // the tray item's name; Wails would call it "Wails"
	v.tray.SetIcon(icon.TrayIcon(false))
	v.tray.SetTooltip(v.tooltip)
	v.fillMenu(nil)
	v.tray.SetMenu(v.menu)
	v.tray.OnClick(toggleWindow)
	return v
}

// update applies what changed. The tray's setters wait for the GTK main
// thread, so they run there asynchronously and never hold up the Watcher.
func (v *trayView) update(states []watch.ProjectState) {
	entries, tooltip := tray.Entries(states), tray.Tooltip(states)
	attention := len(entries) > 0
	var trayIcon []byte
	if attention != v.attention {
		trayIcon = icon.TrayIcon(attention)
	}
	tooltipChanged := tooltip != v.tooltip
	entriesChanged := !slices.Equal(entries, v.entries)
	if trayIcon == nil && !tooltipChanged && !entriesChanged {
		return
	}
	v.entries, v.tooltip, v.attention = entries, tooltip, attention
	application.InvokeAsync(func() {
		if trayIcon != nil {
			v.tray.SetIcon(trayIcon)
		}
		if tooltipChanged {
			v.tray.SetTooltip(tooltip)
		}
		if entriesChanged {
			v.fillMenu(entries)
			v.tray.SetMenu(v.menu)
		}
	})
}

// fillMenu lists the projects that wait, then opening the window and quitting.
func (v *trayView) fillMenu(entries []tray.Entry) {
	v.menu.Clear()
	for _, e := range entries {
		v.menu.Add(e.Label).OnClick(func(*application.Context) {
			showWindow()
			v.focus(e.Root, e.TerminalID)
		})
	}
	if len(entries) > 0 {
		v.menu.AddSeparator()
	}
	v.menu.Add("Otvoriť Stratus").OnClick(func(*application.Context) { showWindow() })
	v.menu.Add("Ukončiť appku (servery bežia ďalej)").OnClick(func(*application.Context) { v.app.Quit() })
}

// notifier shows the Watcher's notifications and, when the user clicks one,
// the project and terminal it is about.
type notifier struct {
	ns    *notifications.NotificationService
	focus func(root, terminalID string)

	mu   sync.Mutex
	byID map[string]watch.Notification // the latest notification of each ID
}

// send shows n. Wails sends a repeated ID with replaces_id, so a session's
// next waiting episode replaces its old notification and shows again.
func (nt *notifier) send(n watch.Notification) {
	nt.mu.Lock()
	nt.byID[n.ID] = n
	nt.mu.Unlock()
	err := nt.ns.SendNotification(notifications.NotificationOptions{ID: n.ID, Title: n.Title, Body: n.Body})
	if err != nil {
		log.Printf("show notification %s: %v", n.ID, err)
	}
}

// clicked shows the window on the project and terminal of a clicked
// notification.
func (nt *notifier) clicked(result notifications.NotificationResult) {
	if result.Error != nil {
		log.Printf("notification response: %v", result.Error)
		return
	}
	if result.Response.ActionIdentifier != notifications.DefaultActionIdentifier {
		return
	}
	nt.mu.Lock()
	n, ok := nt.byID[result.Response.ID]
	nt.mu.Unlock()
	if !ok {
		return
	}
	showWindow()
	nt.focus(n.Root, n.TerminalID)
}

// versionCache is the installed stratus version the shell reports. The shell
// calls Get under its publish lock, so Get takes only the cache's own mutex.
type versionCache struct {
	mu sync.Mutex
	v  string
}

func (c *versionCache) Get() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.v
}

// set stores v and reports whether it changed.
func (c *versionCache) set(v string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := v != c.v
	c.v = v
	return changed
}

// watchVersion reads the installed stratus version at once and then every
// minute, and republishes the state when it changed, so that the window
// offers to restart servers that run an older version.
func watchVersion(ctx context.Context, mgr *servers.Manager, cache *versionCache, shellSrv *shell.Server) {
	tick := time.NewTicker(versionInterval)
	defer tick.Stop()
	for {
		vctx, cancel := context.WithTimeout(ctx, versionTimeout)
		v, err := mgr.InstalledVersion(vctx)
		cancel()
		switch {
		case err != nil:
			log.Print(err) // keep the last known version
		case cache.set(v):
			shellSrv.Republish() // after set released the lock that Get takes
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
