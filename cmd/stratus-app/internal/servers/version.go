package servers

import (
	"context"
	"log"
	"sync"
	"time"
)

const (
	defaultVersionInterval = time.Minute
	versionTimeout         = 10 * time.Second // for one Read
)

// VersionPoller keeps the installed stratus version for the shell. It reads
// the version at once and then every Interval, and calls Republish after a
// read that changed it, so that the pages learn which servers are outdated.
type VersionPoller struct {
	Read      func(ctx context.Context) (string, error) // the installed version (Manager.InstalledVersion)
	Republish func()                                    // after a change; runs with no lock held
	Interval  time.Duration                             // 0: 1 min

	mu      sync.Mutex
	version string
}

// Get returns the last version read, "" before the first. It takes only the
// poller's own lock, so the shell may call it under its publish lock, also
// from inside Republish.
func (p *VersionPoller) Get() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.version
}

// Run reads the version at once and then every Interval until ctx ends.
func (p *VersionPoller) Run(ctx context.Context) {
	interval := p.Interval
	if interval <= 0 {
		interval = defaultVersionInterval
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		p.poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// poll reads the version once. A failed read is logged and keeps the last
// version.
func (p *VersionPoller) poll(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, versionTimeout)
	v, err := p.Read(rctx)
	cancel()
	if err != nil {
		log.Printf("servers: %v", err)
		return
	}
	if p.set(v) {
		p.Republish() // after set released the lock that Get takes
	}
}

// set stores v and reports whether it changed.
func (p *VersionPoller) set(v string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := v != p.version
	p.version = v
	return changed
}
