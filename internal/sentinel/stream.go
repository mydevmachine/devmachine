package sentinel

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sessions"
)

// errBehind ends a stream whose reader fell too far behind: the client
// starts again from a fresh screen rather than show old output late.
var errBehind = errors.New("the reader fell too far behind; follow the session again for a fresh screen")

const (
	// streamBatch is the most output one post carries.
	streamBatch = 256 << 10
	// streamBacklog is the most output that waits for the hub.
	streamBacklog = 4 << 20
	// streamPing is how often an idle stream tells the hub it is there, and
	// learns whether anybody still reads.
	streamPing = 15 * time.Second
)

// stream follows a session and posts its frames as they come: one post at a
// time, the frames that came meanwhile in the next, so a slow hub gets fewer,
// larger posts. It ends when the session does or a post fails.
func stream(ctx context.Context, c remote.Client, name string, post func(context.Context, []sessions.Frame) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var (
		mu      sync.Mutex
		queue   []sessions.Frame
		queued  int
		ended   bool
		wake    = make(chan struct{}, 1)
		senderr = make(chan error, 1)
	)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	go func() {
		ping := time.NewTimer(streamPing)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				senderr <- nil
				return
			case <-wake:
			case <-ping.C:
			}
			mu.Lock()
			var batch []sessions.Frame
			size := 0
			for len(queue) > 0 && (len(batch) == 0 || size+len(queue[0].Data) <= streamBatch) {
				size += len(queue[0].Data)
				batch = append(batch, queue[0])
				queue = queue[1:]
			}
			queued -= size
			last := ended && len(queue) == 0
			more := len(queue) > 0
			mu.Unlock()
			if err := post(ctx, batch); err != nil {
				cancel(err)
				senderr <- err
				return
			}
			if last {
				senderr <- nil
				return
			}
			if more {
				signal()
			}
			ping.Reset(streamPing)
		}
	}()
	err := sessions.Follow(ctx, c, name, func(f sessions.Frame) error {
		mu.Lock()
		defer mu.Unlock()
		if queued+len(f.Data) > streamBacklog {
			return errBehind
		}
		queue = append(queue, f)
		queued += len(f.Data)
		signal()
		return nil
	})
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		err = cause
	}
	mu.Lock()
	ended = true
	mu.Unlock()
	signal()
	if err != nil {
		cancel(err)
		if serr := <-senderr; serr != nil && !errors.Is(err, serr) {
			return errors.Join(err, serr)
		}
		return err
	}
	return <-senderr
}
