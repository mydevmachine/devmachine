package serve

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/sessions"
)

// streamPing is how often a stream that has nothing to say sends a comment,
// so proxies and the client know it is still open.
const streamPing = 15 * time.Second

// follow serves a session as server-sent events: `screen` first, then
// `output`, each {"data": base64 bytes}, and `end` when it stops. Until the
// first frame, a failure is an ordinary error answer.
func follow(w http.ResponseWriter, r *http.Request, b Backend) {
	f, ok := b.(Follower)
	if !ok {
		fail(w, sessions.ErrNoStream)
		return
	}
	rc := http.NewResponseController(w)
	var (
		mu      sync.Mutex
		started bool
		closed  bool
	)
	writeLocked := func(s string) error {
		if _, err := w.Write([]byte(s)); err != nil {
			return err
		}
		return rc.Flush()
	}
	stopPing := make(chan struct{})
	defer close(stopPing)
	err := f.Follow(r.Context(), r.PathValue("workspace"), r.PathValue("session"), func(fr sessions.Frame) error {
		mu.Lock()
		defer mu.Unlock()
		if !started {
			started = true
			_ = rc.SetWriteDeadline(time.Time{})
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			go func() {
				tick := time.NewTicker(streamPing)
				defer tick.Stop()
				for {
					select {
					case <-stopPing:
						return
					case <-tick.C:
						mu.Lock()
						if !closed {
							_ = writeLocked(": ping\n\n")
						}
						mu.Unlock()
					}
				}
			}()
		}
		data := map[string]any{"data": fr.Data}
		if fr.Kind == sessions.FrameScreen {
			data["width"], data["height"] = fr.Width, fr.Height
		}
		body, err := json.Marshal(data)
		if err != nil {
			return err
		}
		return writeLocked("event: " + fr.Kind + "\ndata: " + string(body) + "\n\n")
	})
	mu.Lock()
	defer mu.Unlock()
	closed = true
	if !started {
		if err == nil {
			err = fmt.Errorf("%w: it ended before its screen came", sessions.ErrNotFound)
		}
		fail(w, err)
		return
	}
	end := map[string]any{}
	if err != nil && r.Context().Err() == nil {
		end["error"] = err.Error()
	}
	body, _ := json.Marshal(end)
	_ = writeLocked("event: end\ndata: " + string(body) + "\n\n")
}
