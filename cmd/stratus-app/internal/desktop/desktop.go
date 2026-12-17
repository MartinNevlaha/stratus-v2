// Package desktop installs the app into the Linux desktop: a menu entry with
// its icon and, optionally, an XDG autostart entry that starts it hidden in
// the tray at login. It also sets the WebKit environment the window needs.
package desktop

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Paths are the XDG base directories the entries go to.
type Paths struct{ DataHome, ConfigHome string }

// MenuEntryFile is <DataHome>/applications/stratus-app.desktop.
func (p Paths) MenuEntryFile() string {
	return filepath.Join(p.DataHome, "applications", "stratus-app.desktop")
}

// IconFile is <DataHome>/icons/hicolor/256x256/apps/stratus-app.png.
func (p Paths) IconFile() string {
	return filepath.Join(p.DataHome, "icons", "hicolor", "256x256", "apps", "stratus-app.png")
}

// AutostartFile is <ConfigHome>/autostart/stratus-app.desktop.
func (p Paths) AutostartFile() string {
	return filepath.Join(p.ConfigHome, "autostart", "stratus-app.desktop")
}

// DefaultPaths returns XDG_DATA_HOME or <home>/.local/share, and
// XDG_CONFIG_HOME or <home>/.config. A relative value is ignored, as the XDG
// Base Directory spec requires.
func DefaultPaths(home string, getenv func(string) string) Paths {
	p := Paths{DataHome: filepath.Join(home, ".local", "share"), ConfigHome: filepath.Join(home, ".config")}
	if dir := getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		p.DataHome = dir
	}
	if dir := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		p.ConfigHome = dir
	}
	return p
}

// execQuoter escapes a path for a double-quoted Exec argument. The Desktop
// Entry spec escapes ", `, $ and \ inside quotes with a backslash and % as %%;
// the string escape applies first, so each of those backslashes is written
// \\ ("\\$" for $, "\\\\" for \).
var execQuoter = strings.NewReplacer(`"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `\`, `\\\\`, `%`, `%%`)

// Entry is the desktop entry that starts exe; hidden adds --hidden, which
// starts the app in the tray.
func Entry(exe string, hidden bool) string {
	exec := `"` + execQuoter.Replace(exe) + `"`
	if hidden {
		exec += " --hidden"
	}
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Stratus\n" +
		"Comment=Projekty, terminály a agenti Claude Code\n" +
		"Exec=" + exec + "\n" +
		"Icon=stratus-app\n" +
		"Terminal=false\n" +
		"Categories=Development;\n" +
		"StartupWMClass=stratus-app\n" +
		"StartupNotify=true\n"
}

// Install writes the menu entry and its icon for exe. With autostart it also
// writes the autostart entry, which starts the app hidden; without, it
// removes an autostart entry left from before.
func Install(p Paths, exe string, icon []byte, autostart bool) error {
	if err := writeFile(p.MenuEntryFile(), []byte(Entry(exe, false))); err != nil {
		return err
	}
	if err := writeFile(p.IconFile(), icon); err != nil {
		return err
	}
	if autostart {
		return writeFile(p.AutostartFile(), []byte(Entry(exe, true)))
	}
	return removeFile(p.AutostartFile())
}

// Uninstall removes the menu entry, the icon and the autostart entry; a file
// that is already gone is not an error.
func Uninstall(p Paths) error {
	var errs []error
	for _, path := range []string{p.MenuEntryFile(), p.IconFile(), p.AutostartFile()} {
		if err := removeFile(path); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// DefaultWebKitEnv sets WEBKIT_DISABLE_DMABUF_RENDERER=1 unless the user set
// it: WebKitGTK's DMA-BUF renderer leaves the window blank on some GPU
// drivers.
func DefaultWebKitEnv(getenv func(string) string, setenv func(string, string) error) error {
	const name = "WEBKIT_DISABLE_DMABUF_RENDERER"
	if getenv(name) != "" {
		return nil
	}
	if err := setenv(name, "1"); err != nil {
		return fmt.Errorf("set %s: %w", name, err)
	}
	return nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}
