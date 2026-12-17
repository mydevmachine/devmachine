package serve

import (
	"errors"
	"net/http"

	"github.com/mydevmachine/devmachine/internal/hub"
)

const (
	streamPath = sentinelPrefix + "stream"
	eventsPath = "/v1/events"
)

func streaming(path string) bool { return path == streamPath || path == eventsPath }

// mountHub adds the sentinel channel and the event stream. The machine a
// sentinel answers for is the name its key is trusted under, never a value
// it sends.
func mountHub(mux *http.ServeMux, reg *hub.Registry) {
	mux.HandleFunc("GET "+streamPath, func(w http.ResponseWriter, r *http.Request) {
		d, _ := caller(r)
		reg.ServeStream(w, r, d.Name)
	})
	mux.HandleFunc("POST "+sentinelPrefix+"answer", func(w http.ResponseWriter, r *http.Request) {
		d, _ := caller(r)
		err := reg.ReadAnswer(r.Body, d.Name)
		if errors.Is(err, hub.ErrNoCall) {
			problem(w, http.StatusConflict, "no-call", err.Error())
			return
		}
		answer(w, map[string]any{"ok": true}, badRequest(err))
	})
	mux.HandleFunc("POST "+sentinelPrefix+"beat", func(w http.ResponseWriter, r *http.Request) {
		d, _ := caller(r)
		answer(w, map[string]any{"ok": true}, badRequest(reg.ReadBeat(r.Body, d.Name)))
	})
	mux.HandleFunc("GET "+eventsPath, reg.ServeEvents)
}

var errBadBody = errors.New("the body is not the JSON this call reads")

func badRequest(err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(errBadBody, err)
}
