package serve

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/mydevmachine/devmachine/internal/hub"
)

const (
	streamPath  = sentinelPrefix + "stream"
	eventsPath  = "/v1/events"
	inputPrefix = sentinelPrefix + "input/"
)

// streaming says a call stays open for as long as its reader does: a stream,
// or a file a sentinel reads at the pace its sender sends it.
func streaming(path string) bool {
	return path == streamPath || path == eventsPath || strings.HasPrefix(path, inputPrefix) ||
		(strings.HasPrefix(path, "/v1/workspaces/") && strings.HasSuffix(path, "/stream"))
}

// mountHub adds the sentinel channel and the event stream. The machine a
// sentinel answers for is the name its key is trusted under, never a value
// it sends.
func mountHub(mux *http.ServeMux, reg *hub.Registry, refresh func(context.Context, []string)) {
	mux.HandleFunc("GET "+streamPath, func(w http.ResponseWriter, r *http.Request) {
		d, _ := caller(r)
		reg.ServeSentinel(w, r, hub.Sentinel{Name: d.Name, Machine: d.MachineName(), Workspace: d.Workspace})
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
	mux.HandleFunc("GET "+inputPrefix+"{id}", func(w http.ResponseWriter, r *http.Request) {
		d, _ := caller(r)
		body, ok := reg.TakeInput(d.Name, r.PathValue("id"))
		if !ok {
			problem(w, http.StatusNotFound, "not-found", "nothing is waiting under that id for this machine")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, body); err != nil {
			// Ending the response cleanly would pass a cut-off body for a whole one.
			panic(http.ErrAbortHandler)
		}
	})
	mux.HandleFunc("POST "+sentinelPrefix+"output/{id}", func(w http.ResponseWriter, r *http.Request) {
		d, _ := caller(r)
		var body struct {
			Frames []json.RawMessage `json:"frames"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			problem(w, http.StatusBadRequest, "bad-request", "the body is not the JSON this call reads")
			return
		}
		err := reg.DeliverOutput(r.Context(), d.Name, r.PathValue("id"), body.Frames)
		if errors.Is(err, hub.ErrOutputGone) {
			problem(w, http.StatusGone, "gone", err.Error())
			return
		}
		answer(w, map[string]any{"ok": true}, err)
	})
	mux.HandleFunc("GET "+eventsPath, reg.ServeEvents)
	mux.HandleFunc("GET "+eventsPath+"/snapshot", func(w http.ResponseWriter, r *http.Request) {
		scope := r.URL.Query()["workspace"]
		if refresh != nil {
			refresh(r.Context(), scope)
		}
		write(w, http.StatusOK, reg.Feed().Snapshot(scope))
	})
}

var errBadBody = errors.New("the body is not the JSON this call reads")

func badRequest(err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(errBadBody, err)
}
