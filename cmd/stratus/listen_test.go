package main

import (
	"net"
	"testing"
)

func requireLoopback(t *testing.T, ln net.Listener) {
	t.Helper()
	if ip := ln.Addr().(*net.TCPAddr).IP; !ip.IsLoopback() {
		t.Errorf("listening on %s, want a loopback address: the dashboard has a terminal and no login", ln.Addr())
	}
}

func TestListenAutoPort_LoopbackOnly(t *testing.T) {
	ln, _, err := listenAutoPort(0)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	requireLoopback(t, ln)
}

func TestListenAutoPort_PortTaken_FallbackIsLoopbackOnly(t *testing.T) {
	t.Setenv("STRATUS_PORT", "")
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	takenPort := taken.Addr().(*net.TCPAddr).Port

	ln, port, err := listenAutoPort(takenPort)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	if port == takenPort {
		t.Fatalf("port = %d, want another one: it is taken", port)
	}
	requireLoopback(t, ln)
}
