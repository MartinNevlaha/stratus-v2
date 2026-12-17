package watch

import (
	"bytes"
	"errors"
	"log"
	"slices"
	"strings"
	"testing"
)

type focusCall struct{ root, terminalID string }

// newNotifier returns a Notifier that records what it sends and focuses.
func newNotifier() (*Notifier, *[]Notification, *[]focusCall) {
	var sent []Notification
	var focused []focusCall
	nt := NewNotifier(
		func(n Notification) error { sent = append(sent, n); return nil },
		func(root, terminalID string) { focused = append(focused, focusCall{root, terminalID}) },
	)
	return nt, &sent, &focused
}

// A session that waits again gets its notification again, under the same ID,
// so the desktop replaces the old one: nothing filters "already shown".
func TestNotifier_SendsARepeatedIDAgain(t *testing.T) {
	nt, sent, _ := newNotifier()
	first := Notification{ID: "/p/shop|a|waiting", Root: "/p/shop", TerminalID: "t-a", Title: "shop", Body: "Čaká na teba."}
	again := first
	again.Body = "Čaká na povolenie."
	nt.Notify(first)
	nt.Notify(again)
	if want := []Notification{first, again}; !slices.Equal(*sent, want) {
		t.Errorf("sent = %+v, want %+v", *sent, want)
	}
}

func TestNotifier_ClickFocusesTheLatestOfItsID(t *testing.T) {
	nt, _, focused := newNotifier()
	nt.Notify(Notification{ID: "x", Root: "/p/shop", TerminalID: "t-1"})
	nt.Notify(Notification{ID: "x", Root: "/p/shop", TerminalID: "t-2"})
	nt.Clicked("x", true)
	if want := []focusCall{{"/p/shop", "t-2"}}; !slices.Equal(*focused, want) {
		t.Errorf("focused = %+v, want %+v", *focused, want)
	}
}

func TestNotifier_IgnoresUnknownIDsAndOtherActions(t *testing.T) {
	nt, _, focused := newNotifier()
	nt.Notify(Notification{ID: "x", Root: "/p/shop", TerminalID: "t-1"})
	nt.Clicked("y", true)  // unknown ID
	nt.Clicked("x", false) // another action than a click on the notification
	nt.Clicked("x", true)
	if want := []focusCall{{"/p/shop", "t-1"}}; !slices.Equal(*focused, want) {
		t.Errorf("focused = %+v, want only the default action on x: %+v", *focused, want)
	}
}

func TestNotifier_LogsAFailedSend(t *testing.T) {
	var out bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(prev) })
	nt := NewNotifier(func(Notification) error { return errors.New("no notification daemon") }, func(string, string) {})
	nt.Notify(Notification{ID: "x"})
	if want := "watch: show notification x: no notification daemon"; !strings.Contains(out.String(), want) {
		t.Errorf("log = %q, want it to contain %q", out.String(), want)
	}
}
