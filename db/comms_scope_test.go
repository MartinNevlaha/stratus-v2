package db

import (
	"errors"
	"testing"
)

func TestCommsProjectsIsolateRecipients(t *testing.T) {
	d := openCommsDB(t)
	aRoot, bRoot := t.TempDir(), t.TempDir()
	add := func(key, root string) *Peer {
		t.Helper()
		p, e := d.UpsertPeerInProject(key, "codex", "same", root)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	a := add("codex:a", aRoot)
	aa := add("codex:aa", aRoot)
	b := add("codex:b", bRoot)
	legacy, e := d.UpsertPeer("codex:old", "codex", "same")
	if e != nil {
		t.Fatal(e)
	}
	for _, to := range []string{"*", "codex"} {
		_, recips, e := d.SendMessage(a.SessionKey, to, "text", "work")
		if e != nil || len(recips) != 1 || recips[0] != aa.SessionKey {
			t.Fatalf("broadcast %s: %v %v", to, recips, e)
		}
	}
	for _, to := range []string{b.Handle, b.SessionKey, legacy.Handle} {
		if _, _, e := d.SendMessage(a.SessionKey, to, "text", "work"); !errors.Is(e, ErrProjectScope) {
			t.Fatalf("cross-project %s: %v", to, e)
		}
	}
	if _, _, e := d.SendMessage(legacy.SessionKey, "*", "text", "work"); !errors.Is(e, ErrProjectScope) {
		t.Fatalf("legacy broadcast: %v", e)
	}
	peers, e := d.ListPeersForSession(a.SessionKey, true)
	if e != nil || len(peers) != 2 {
		t.Fatalf("peers %v %v", peers, e)
	}
	if _, e := d.UpsertPeerInProject(a.SessionKey, "codex", "same", bRoot); !errors.Is(e, ErrProjectScope) {
		t.Fatalf("session moved project %v", e)
	}
}

func TestCommsLegacyUnknownNotGroupedAndHistoryPreserved(t *testing.T) {
	d := openCommsDB(t)
	old, err := d.UpsertPeer("old", "claude-code", "same")
	if err != nil {
		t.Fatal(err)
	}
	other, err := d.UpsertPeer("other", "codex", "same")
	if err != nil {
		t.Fatal(err)
	}
	if old.ProjectID != "" || old.ProjectRoot != "" {
		t.Fatal("display-only registration gained identity")
	}
	peers, err := d.ListPeersForSession(old.SessionKey, true)
	if err != nil || len(peers) != 1 || peers[0].SessionKey != old.SessionKey {
		t.Fatalf("legacy peers %v %v", peers, err)
	}
	if _, _, err := d.SendMessage(UserKey, other.Handle, "text", "historic dashboard message"); err != nil {
		t.Fatal(err)
	}
	if history, err := d.ListMessages("", 100); err != nil || len(history) != 1 {
		t.Fatalf("history %v %v", history, err)
	}
	verified, err := d.UpsertPeerInProject(old.SessionKey, "claude-code", "same", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	again, err := d.UpsertPeer(old.SessionKey, "claude-code", "")
	if err != nil || again.ProjectID != verified.ProjectID || again.Handle != old.Handle {
		t.Fatalf("legacy heartbeat changed identity %v %v", again, err)
	}
}
