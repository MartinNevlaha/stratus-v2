package vexor

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestIndexUsesConfiguredTimeout(t *testing.T) {
	dir := t.TempDir()
	fakeVexor := filepath.Join(dir, "vexor")
	script := "#!/bin/sh\nif [ \"$1\" = \"index\" ]; then exec sleep 2; fi\n"
	if err := os.WriteFile(fakeVexor, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake vexor: %v", err)
	}

	client := New(fakeVexor, "", 15, 1)
	err := client.Index(nil)
	if err == nil {
		t.Fatal("expected index timeout")
	}
	if !strings.Contains(err.Error(), "vexor index timeout after 1s") {
		t.Fatalf("expected configured timeout in error, got %q", err.Error())
	}
}

func fakeVexorRecordingArgs(t *testing.T) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "vexor")
	argsFile = filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$@\" > " + argsFile + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake vexor: %v", err)
	}
	return bin, argsFile
}

func TestSearch_PassesProjectRoot(t *testing.T) {
	bin, argsFile := fakeVexorRecordingArgs(t)
	client := New(bin, "", 15, 15).WithRoot("/srv/project")
	if _, err := client.Search("query", 3, "auto"); err != nil {
		t.Fatalf("search: %v", err)
	}
	got, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(got), "--path /srv/project") {
		t.Fatalf("expected --path /srv/project in args, got %q", got)
	}
}

func TestIndex_PassesProjectRoot(t *testing.T) {
	bin, argsFile := fakeVexorRecordingArgs(t)
	client := New(bin, "", 15, 15).WithRoot("/srv/project")
	if err := client.Index(nil); err != nil {
		t.Fatalf("index: %v", err)
	}
	got, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(got), "index --path /srv/project") {
		t.Fatalf("expected index --path /srv/project, got %q", got)
	}
}

func TestSearch_NoRoot_OmitsPath(t *testing.T) {
	bin, argsFile := fakeVexorRecordingArgs(t)
	client := New(bin, "", 15, 15)
	if _, err := client.Search("query", 3, "auto"); err != nil {
		t.Fatalf("search: %v", err)
	}
	got, _ := os.ReadFile(argsFile)
	if strings.Contains(string(got), "--path") {
		t.Fatalf("expected no --path without root, got %q", got)
	}
}

func TestParsePorcelain_UnavailableLines(t *testing.T) {
	out := "1\t0.899\t./a.ts\t32\t162\t163\tfoo :: bar\n3\t0.896\t./B.svelte\t0\t-\t-\tB.svelte\n"
	got := parsePorcelain(out)
	if len(got) != 2 {
		t.Fatalf("expected 2 results, got %d", len(got))
	}
	if got[0].LineStart != 162 || got[0].Heading != "foo" || got[0].Excerpt != "bar" {
		t.Fatalf("unexpected first result: %+v", got[0])
	}
	if got[1].LineStart != 0 || got[1].Heading != "B.svelte" {
		t.Fatalf("unexpected second result: %+v", got[1])
	}
}

func TestIndexCommand_UsesIdlePriorityWhenAvailable(t *testing.T) {
	both := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	onlyNice := func(name string) (string, error) {
		if name == "nice" {
			return "/usr/bin/nice", nil
		}
		return "", exec.ErrNotFound
	}
	neither := func(string) (string, error) { return "", exec.ErrNotFound }

	tests := []struct {
		name     string
		lookPath func(string) (string, error)
		wantName string
		wantArgv []string
	}{
		{"ionice and nice", both, "ionice", []string{"-c", "3", "nice", "-n", "19", "vexor", "index", "--path", "/p"}},
		{"only nice", onlyNice, "nice", []string{"-n", "19", "vexor", "index", "--path", "/p"}},
		{"neither", neither, "vexor", []string{"index", "--path", "/p"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, argv := indexCommand("vexor", []string{"index", "--path", "/p"}, tt.lookPath)
			if name != tt.wantName {
				t.Errorf("name = %q, want %q", name, tt.wantName)
			}
			if !slices.Equal(argv, tt.wantArgv) {
				t.Errorf("argv = %q, want %q", argv, tt.wantArgv)
			}
		})
	}
}

func TestIndex_TimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	bin := filepath.Join(dir, "vexor")
	script := "#!/bin/sh\nsleep 30 &\necho $! > " + pidFile + "\nwait\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake vexor: %v", err)
	}

	client := New(bin, "", 15, 1)
	err := client.Index(nil)
	if err == nil {
		t.Fatal("expected index timeout")
	}

	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("read child pid: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil {
		t.Fatalf("parse child pid %q: %v", raw, convErr)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child process %d still alive 2s after Index returned", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
