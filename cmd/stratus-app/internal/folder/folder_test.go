package folder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes an executable shell script standing in for xdg-open.
func script(t *testing.T, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "opener")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	return bin
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestOpen_MissingFolder(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	path := filepath.Join(t.TempDir(), "gone")
	err := open(script(t, "touch '"+ran+"'"), path, time.Second)
	if err == nil || err.Error() != "Priečinok "+path+" neexistuje." {
		t.Errorf("err = %v", err)
	}
	if exists(ran) {
		t.Error("nothing may be launched for a missing folder")
	}
}

func TestOpen_FileIsNotAFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := open(script(t, "exit 0"), path, time.Second)
	if err == nil || err.Error() != path+" nie je priečinok." {
		t.Errorf("err = %v", err)
	}
}

func TestOpen_PassesPathAsOneArgument(t *testing.T) {
	out := filepath.Join(t.TempDir(), "args")
	path := filepath.Join(t.TempDir(), "môj projekt")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := open(script(t, `printf '%s|%s' "$#" "$1" > '`+out+`'`), path, 5*time.Second); err != nil {
		t.Fatalf("open: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "1|"+path {
		t.Errorf("args = %q, want %q", got, "1|"+path)
	}
}

func TestOpen_FailureIsReported(t *testing.T) {
	err := open(script(t, `echo "no handler" >&2; exit 3`), t.TempDir(), 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "no handler") {
		t.Errorf("err = %v", err)
	}
}

func TestOpen_MissingProgram(t *testing.T) {
	if err := open(filepath.Join(t.TempDir(), "none"), t.TempDir(), time.Second); err == nil {
		t.Error("a missing program must be an error")
	}
}

func TestOpen_LongRunningIsSuccess(t *testing.T) {
	done := filepath.Join(t.TempDir(), "done")
	start := time.Now()
	if err := open(script(t, "sleep 1; touch '"+done+"'"), t.TempDir(), 50*time.Millisecond); err != nil {
		t.Fatalf("open: %v", err)
	}
	if took := time.Since(start); took >= time.Second {
		t.Errorf("open waited %v for the file manager", took)
	}
	for deadline := time.Now().Add(5 * time.Second); !exists(done); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the file manager did not live on")
		}
	}
}
