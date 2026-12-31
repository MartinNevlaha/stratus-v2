package db

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

// A message sent while other sessions write must be stored, not refused with SQLITE_BUSY.
func TestSendMessage_UnderContention(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "comms.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	root := t.TempDir()
	const senders, each = 8, 25
	for i := range senders {
		if _, err := d.UpsertPeerInProject(fmt.Sprint("s", i), "claude-code", "shop", root); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2*senders*each)
	for i := range senders {
		wg.Go(func() {
			for range each {
				if _, _, err := d.SendMessage(fmt.Sprint("s", i), "*", "text", "hello"); err != nil {
					errs <- fmt.Errorf("send: %w", err)
				}
				if _, err := d.ClaimPending(context.Background(), fmt.Sprint("s", i), InboxFilter{}, 100); err != nil {
					errs <- fmt.Errorf("claim: %w", err)
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	failed := 0
	for err := range errs {
		if failed++; failed == 1 {
			t.Errorf("first error: %v", err)
		}
	}
	if failed > 0 {
		t.Errorf("%d of %d calls failed", failed, 2*senders*each)
	}
}
