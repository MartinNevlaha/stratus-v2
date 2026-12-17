package desktop

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exe = "/x/stratus-app"

const menuEntry = `[Desktop Entry]
Type=Application
Name=Stratus
Comment=Projekty, terminály a agenti Claude Code
Exec="/x/stratus-app"
Icon=stratus-app
Terminal=false
Categories=Development;
StartupWMClass=stratus-app
StartupNotify=true
`

var iconPNG = []byte("\x89PNG icon bytes")

func tempPaths(t *testing.T) Paths {
	t.Helper()
	base := t.TempDir()
	return Paths{DataHome: filepath.Join(base, "data"), ConfigHome: filepath.Join(base, "config")}
}

func menuFile(p Paths) string {
	return filepath.Join(p.DataHome, "applications", "stratus-app.desktop")
}

func iconFile(p Paths) string {
	return filepath.Join(p.DataHome, "icons", "hicolor", "256x256", "apps", "stratus-app.png")
}

func autostartFile(p Paths) string {
	return filepath.Join(p.ConfigHome, "autostart", "stratus-app.desktop")
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != want {
		t.Errorf("%s =\n%s\nwant\n%s", path, got, want)
	}
}

func wantMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: stat error = %v, want it missing", path, err)
	}
}

func TestEntry_QuotesExecAndAddsHidden(t *testing.T) {
	if got := Entry(exe, false); got != menuEntry {
		t.Errorf("Entry(hidden=false) =\n%s\nwant\n%s", got, menuEntry)
	}
	hidden := strings.Replace(menuEntry, `Exec="/x/stratus-app"`, `Exec="/x/stratus-app" --hidden`, 1)
	if got := Entry(exe, true); got != hidden {
		t.Errorf("Entry(hidden=true) =\n%s\nwant\n%s", got, hidden)
	}
}

// The spec applies the string escape (\\ is a backslash) before the quoting
// rule (\" \` \$ \\ inside double quotes), so a literal $ is written \\$ and a
// literal backslash \\\\; GLib refuses an Exec value with a bare \$ or \".
func TestEntry_EscapesExecPath(t *testing.T) {
	tests := []struct{ exe, exec string }{
		{`/home/a b/$x/stratus-app`, `Exec="/home/a b/\\$x/stratus-app"`},
		{`/opt/"q"/stratus-app`, `Exec="/opt/\\"q\\"/stratus-app"`},
		{"/opt/`q`/stratus-app", "Exec=\"/opt/\\\\`q\\\\`/stratus-app\""},
		{`/opt/a\b/stratus-app`, `Exec="/opt/a\\\\b/stratus-app"`},
		{`/opt/100%/stratus-app`, `Exec="/opt/100%%/stratus-app"`},
	}
	for _, tt := range tests {
		if got := Entry(tt.exe, false); !strings.Contains(got, "\n"+tt.exec+"\n") {
			t.Errorf("Entry(%q) =\n%s\nwant the line %s", tt.exe, got, tt.exec)
		}
	}
}

func TestInstall_WritesMenuEntryIconAndAutostart(t *testing.T) {
	p := tempPaths(t)
	if err := Install(p, exe, iconPNG, true); err != nil {
		t.Fatalf("Install: %v", err)
	}
	wantFile(t, menuFile(p), Entry(exe, false))
	wantFile(t, iconFile(p), string(iconPNG))
	wantFile(t, autostartFile(p), Entry(exe, true))
}

func TestPaths_FilesAreTheInstallTargets(t *testing.T) {
	p := Paths{DataHome: "/d", ConfigHome: "/c"}
	tests := []struct{ name, got, want string }{
		{"MenuEntryFile", p.MenuEntryFile(), "/d/applications/stratus-app.desktop"},
		{"IconFile", p.IconFile(), "/d/icons/hicolor/256x256/apps/stratus-app.png"},
		{"AutostartFile", p.AutostartFile(), "/c/autostart/stratus-app.desktop"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}

func TestInstall_WithoutAutostartRemovesIt(t *testing.T) {
	p := tempPaths(t)
	if err := Install(p, exe, iconPNG, false); err != nil {
		t.Fatalf("Install without autostart into empty dirs: %v", err)
	}
	wantMissing(t, autostartFile(p))

	if err := Install(p, exe, iconPNG, true); err != nil {
		t.Fatalf("Install with autostart: %v", err)
	}
	if err := Install(p, "/y/stratus-app", iconPNG, false); err != nil {
		t.Fatalf("Install without autostart: %v", err)
	}
	wantMissing(t, autostartFile(p))
	wantFile(t, menuFile(p), Entry("/y/stratus-app", false))
	wantFile(t, iconFile(p), string(iconPNG))
}

func TestUninstall_RemovesAll(t *testing.T) {
	p := tempPaths(t)
	other := filepath.Join(p.DataHome, "applications", "other.desktop")
	for _, path := range []string{menuFile(p), iconFile(p), autostartFile(p), other} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	if err := Uninstall(p); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	wantMissing(t, menuFile(p))
	wantMissing(t, iconFile(p))
	wantMissing(t, autostartFile(p))
	wantFile(t, other, "x")

	if err := Uninstall(p); err != nil {
		t.Errorf("Uninstall with nothing installed: %v, want nil", err)
	}
}

func TestDefaultPaths_HonorsXDG(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want Paths
	}{
		{"set", map[string]string{"XDG_DATA_HOME": "/xdg/data", "XDG_CONFIG_HOME": "/xdg/config"}, Paths{DataHome: "/xdg/data", ConfigHome: "/xdg/config"}},
		{"unset", nil, Paths{DataHome: "/home/u/.local/share", ConfigHome: "/home/u/.config"}},
		// The XDG spec says a relative path is invalid and must be ignored.
		{"relative", map[string]string{"XDG_DATA_HOME": "data", "XDG_CONFIG_HOME": "config"}, Paths{DataHome: "/home/u/.local/share", ConfigHome: "/home/u/.config"}},
	}
	for _, tt := range tests {
		got := DefaultPaths("/home/u", func(k string) string { return tt.env[k] })
		if got != tt.want {
			t.Errorf("%s: DefaultPaths = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestDefaultWebKitEnv_KeepsUserValue(t *testing.T) {
	getenv := func(k string) string {
		if k == "WEBKIT_DISABLE_DMABUF_RENDERER" {
			return "0"
		}
		return ""
	}
	setenv := func(k, v string) error {
		t.Errorf("setenv(%q, %q) called, want the user's value kept", k, v)
		return nil
	}
	if err := DefaultWebKitEnv(getenv, setenv); err != nil {
		t.Fatalf("DefaultWebKitEnv: %v", err)
	}
}

func TestDefaultWebKitEnv_DisablesDMABUFRendererWhenUnset(t *testing.T) {
	set := map[string]string{}
	setenv := func(k, v string) error {
		set[k] = v
		return nil
	}
	if err := DefaultWebKitEnv(func(string) string { return "" }, setenv); err != nil {
		t.Fatalf("DefaultWebKitEnv: %v", err)
	}
	if len(set) != 1 || set["WEBKIT_DISABLE_DMABUF_RENDERER"] != "1" {
		t.Errorf("setenv calls = %v, want WEBKIT_DISABLE_DMABUF_RENDERER=1 only", set)
	}
}

func TestDefaultWebKitEnv_ReportsSetenvError(t *testing.T) {
	boom := errors.New("boom")
	err := DefaultWebKitEnv(func(string) string { return "" }, func(string, string) error { return boom })
	if !errors.Is(err, boom) {
		t.Errorf("DefaultWebKitEnv error = %v, want it to wrap %v", err, boom)
	}
}
