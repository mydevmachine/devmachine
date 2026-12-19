package commands

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/hub"
)

// watchSessions reads the sessions of every workspace whose machine has a
// sentinel online, while a client follows them, and publishes what changed.
// A machine reached over SSH is read only for a snapshot: polling it would
// open a connection every few seconds.
func watchSessions(ctx context.Context, r *sessionsReader, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if r.reg.Feed().Watched() {
			r.read(ctx, nil, true)
		}
	}
}

// sessionsReader reads sessions into the feed one pass at a time, so an
// older reading never lands after a newer one, and a snapshot asked for right
// after a pass reuses it.
type sessionsReader struct {
	opts *options
	reg  *hub.Registry
	mu   sync.Mutex
	last time.Time
}

// snapshotReuse is how recent a full pass a snapshot reuses.
const snapshotReuse = time.Second

func (r *sessionsReader) refresh(ctx context.Context, scope []string) {
	r.mu.Lock()
	recent := len(scope) == 0 && time.Since(r.last) < snapshotReuse
	r.mu.Unlock()
	if !recent {
		r.read(ctx, scope, false)
	}
}

// read reads the workspaces in scope (every one when empty) into the feed.
// onlySentinels skips machines without a sentinel online, and marks their
// workspaces stale.
func (r *sessionsReader) read(ctx context.Context, scope []string, onlySentinels bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg, err := loadConfig(r.opts)
	if err != nil {
		return
	}
	reg := r.reg
	via := reach{sentinels: reg}
	var chosen []config.Workspace
	var names []string
	for _, w := range cfg.Workspaces {
		names = append(names, w.Name)
		if len(scope) > 0 && !slices.Contains(scope, w.Name) {
			continue
		}
		m, _, err := cfg.MachineFor(w.Name)
		if err != nil {
			continue
		}
		if onlySentinels && !reg.Online(m.Name) {
			reg.Feed().Stale(w.Name, "the machine "+m.Name+" has no sentinel online")
			continue
		}
		chosen = append(chosen, w)
	}
	reg.Feed().Retain(names)
	if len(scope) == 0 && !onlySentinels {
		defer func() { r.last = time.Now() }()
	}
	for _, result := range collectSessions(ctx, cfg, via, chosen) {
		var readErr error
		if result.Error != nil {
			readErr = errors.New(result.Error.Message)
		}
		reg.Feed().Update(result.Name, result.Machine, result.Sessions, readErr)
	}
}
