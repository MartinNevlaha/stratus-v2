package watch

import (
	"log"
	"sync"
)

// Notifier sends the Watcher's notifications and, when the user clicks one,
// focuses the terminal it is about. A click names only the notification's
// ID, so the Notifier keeps the latest notification of each ID.
type Notifier struct {
	send  func(Notification) error
	focus func(root, terminalID string)

	mu   sync.Mutex
	byID map[string]Notification
}

// NewNotifier returns a Notifier that shows a notification with send and the
// terminal of a clicked one with focus.
func NewNotifier(send func(Notification) error, focus func(root, terminalID string)) *Notifier {
	return &Notifier{send: send, focus: focus, byID: make(map[string]Notification)}
}

// Notify remembers n as the latest of its ID and sends it. A repeated ID is
// sent again, unchanged: the desktop replaces the old notification with the
// new one. A send error is logged.
func (nt *Notifier) Notify(n Notification) {
	nt.mu.Lock()
	nt.byID[n.ID] = n
	nt.mu.Unlock()
	if err := nt.send(n); err != nil {
		log.Printf("watch: show notification %s: %v", n.ID, err)
	}
}

// Clicked focuses the terminal of the latest notification with id when the
// user took its default action, a click on the notification itself; another
// action or an unknown id does nothing.
func (nt *Notifier) Clicked(id string, defaultAction bool) {
	if !defaultAction {
		return
	}
	nt.mu.Lock()
	n, ok := nt.byID[id]
	nt.mu.Unlock()
	if ok {
		nt.focus(n.Root, n.TerminalID)
	}
}
