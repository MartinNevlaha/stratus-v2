package main

import (
	"slices"
	"testing"
)

func TestPtyHostOptions_CommandAfterDoubleDash(t *testing.T) {
	opts, err := ptyHostOptions([]string{"--socket", "/s", "--id", "x", "--", "claude", "--model", "fable"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Socket != "/s" || opts.ID != "x" || !slices.Equal(opts.Command, []string{"claude", "--model", "fable"}) {
		t.Fatalf("ptyHostOptions = %+v, want socket /s, id x and command claude --model fable", opts)
	}
}

func TestPtyHostOptions_NoCommandRunsShell(t *testing.T) {
	opts, err := ptyHostOptions([]string{"--socket", "/s", "--id", "x"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Socket != "/s" || opts.ID != "x" || len(opts.Command) != 0 {
		t.Fatalf("ptyHostOptions = %+v, want socket /s, id x and no command", opts)
	}
}

func TestPtyHostOptions_RejectsUnknownFlag(t *testing.T) {
	if opts, err := ptyHostOptions([]string{"--socket", "/s", "--shell", "zsh"}); err == nil {
		t.Fatalf("ptyHostOptions accepted an unknown flag: %+v", opts)
	}
}
