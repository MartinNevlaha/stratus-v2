// Command stratus-app is the Stratus desktop window for Linux: every project's
// dashboard in one window, a tray icon and desktop notifications for sessions
// that wait for the user. It starts the servers of its projects detached when
// it starts; closing the window hides it to the tray, and quitting from the
// tray stops those servers with their terminals, asking first while a session
// works or waits.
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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/desktop"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/folder"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/icon"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/lifecycle"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/loginenv"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/projects"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/servers"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/shell"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/tray"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

const windowName = "main"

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

// runApp starts the projects' servers and runs the window, the tray, the
// notifications, the shell server and the watcher until the user quits from
// the tray, which stops the servers.
func runApp(hidden bool) error {
	// Servers the window starts need what the user's login shell sets up (go,
	// nvm's node, brew), which a window started from the menu or at login
	// lacks. The base is taken before DefaultWebKitEnv changes the environment.
	// Resolving starts in the background once application.New returns (a second
	// instance exits inside New, and must not fork a login shell for nothing);
	// the window does not wait for it, only the first server start or stratus
	// command does.
	loginEnv := resolveLoginEnv(os.Environ(), os.Getenv("SHELL"))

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
	go loginEnv()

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
	mgr := &servers.Manager{Stratus: stratusBin, Home: home, LogDir: filepath.Join(appDir, "logs"), Env: loginEnv}
	watcher := &watch.Watcher{Fetch: watch.FetchFrom(mgr, nil), Projects: registry.List}
	installed := &servers.VersionPoller{Read: mgr.InstalledVersion}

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
		OpenFolder:     folder.Open,
		ReadClipboard:  app.Clipboard.Text,
		WriteClipboard: app.Clipboard.SetText,
	})
	installed.Republish = shellSrv.Republish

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

	// stopAndQuit stops the projects' servers, terminals included, and quits;
	// a second call (the menu clicked again meanwhile) does nothing.
	var quitting atomic.Bool
	stopAndQuit := func() {
		if !quitting.CompareAndSwap(false, true) {
			return
		}
		window.Hide()
		if !stratusMissing {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := lifecycle.StopAll(ctx, rootsOf(registry.List()), mgr); err != nil {
				log.Printf("quit: %v", err)
			}
			cancel()
		}
		app.Quit()
	}
	quit := func() {
		text, busy := lifecycle.QuitQuestion(watcher.Snapshot())
		if !busy {
			go stopAndQuit()
			return
		}
		d := app.Dialog.Question().SetTitle("Ukončiť Stratus").SetMessage(text)
		d.AddButton("Ukončiť").OnClick(func() { go stopAndQuit() })
		cancel := d.AddButton("Zrušiť")
		d.SetDefaultButton(cancel)
		d.SetCancelButton(cancel)
		d.Show()
	}

	view := newTrayView(app, shellSrv.Focus, quit)
	notes := watch.NewNotifier(
		// Wails sends a repeated ID with replaces_id, so a session's next
		// waiting episode replaces its old notification and shows again.
		func(n watch.Notification) error {
			return ns.SendNotification(notifications.NotificationOptions{ID: n.ID, Title: n.Title, Body: n.Body})
		},
		func(root, terminalID string) {
			showWindow()
			shellSrv.Focus(root, terminalID)
		},
	)
	watcher.OnChange = func(states []watch.ProjectState) {
		shellSrv.Publish(states) // synchronously: the shell keeps publications in order
		view.update(states)
	}
	watcher.OnNotify = notes.Notify
	ns.OnNotificationResponse(func(result notifications.NotificationResult) {
		if result.Error != nil {
			log.Printf("notification response: %v", result.Error)
			return
		}
		notes.Clicked(result.Response.ID, result.Response.ActionIdentifier == notifications.DefaultActionIdentifier)
	})

	// Nothing publishes before the app runs: tray updates need the GTK main
	// loop, and work handed to it before Run could overtake the tray's own
	// setup. The page's requests wait in the listener's backlog until then.
	// The app's context ends when the user quits; quitting from the tray has
	// stopped the servers by then.
	ctx := app.Context()
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go serveShell(ln, shellSrv)
		go watcher.Run(ctx)
		if !stratusMissing {
			go installed.Run(ctx)
			go lifecycle.StartAll(ctx, rootsOf(registry.List()), mgr, watcher)
		}
	})

	if err := app.Run(); err != nil {
		return fmt.Errorf("run the window: %w", err)
	}
	return nil
}

// resolveLoginEnv returns a function that gives the environment of the user's
// login shell, resolved once on first call. When shell is empty or resolving
// fails it logs one line and gives env, the app's own.
func resolveLoginEnv(env []string, shell string) func() []string {
	return sync.OnceValue(func() []string {
		if shell == "" {
			log.Print("login environment: $SHELL is not set; servers get the app's own")
			return env
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resolved, err := loginenv.Resolve(ctx, shell, env)
		if err != nil {
			log.Printf("login environment: %v; servers get the app's own", err)
			return env
		}
		return resolved
	})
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

// rootsOf returns the roots of list.
func rootsOf(list []projects.Project) []string {
	roots := make([]string, len(list))
	for i, p := range list {
		roots[i] = p.Root
	}
	return roots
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
// shown, what the tray shows, needs no lock.
type trayView struct {
	tray  *application.SystemTray
	menu  *application.Menu
	focus func(root, terminalID string)
	quit  func()

	shown tray.Shown
}

// newTrayView sets the tray up before the app runs, so that it starts with
// its name, icon, tooltip and menu.
func newTrayView(app *application.App, focus func(root, terminalID string), quit func()) *trayView {
	v := &trayView{
		tray:  app.SystemTray.New(),
		menu:  application.NewMenu(),
		focus: focus,
		quit:  quit,
		shown: tray.Shown{Tooltip: tray.Tooltip(nil)},
	}
	v.tray.SetLabel("Stratus") // the tray item's name; Wails would call it "Wails"
	v.tray.SetIcon(icon.TrayIcon(false))
	v.tray.SetTooltip(v.shown.Tooltip)
	v.fillMenu(nil)
	v.tray.SetMenu(v.menu)
	v.tray.OnClick(toggleWindow)
	return v
}

// update applies what changed. The tray's setters wait for the GTK main
// thread, so they run there asynchronously and never hold up the Watcher.
func (v *trayView) update(states []watch.ProjectState) {
	next, change := tray.Next(v.shown, states)
	if change == (tray.Changes{}) {
		return
	}
	v.shown = next
	var trayIcon []byte
	if change.Icon {
		trayIcon = icon.TrayIcon(next.Attention())
	}
	application.InvokeAsync(func() {
		if change.Icon {
			v.tray.SetIcon(trayIcon)
		}
		if change.Tooltip {
			v.tray.SetTooltip(next.Tooltip)
		}
		if change.Menu {
			v.fillMenu(next.Entries)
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
	v.menu.Add("Ukončiť a vypnúť servery").OnClick(func(*application.Context) { v.quit() })
}
