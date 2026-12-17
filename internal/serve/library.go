package serve

import (
	"context"
	"net/http"
)

// Library is what a client needs to draw the app without the configuration
// on disk: the configuration itself, the boards, and the widgets and apps
// they can hold, with the contracts that say how to read them. A backend
// that has it gets the routes below; `remote serve` and the hub both do.
type Library interface {
	Config(ctx context.Context) (any, error)
	Boards(ctx context.Context) (any, error)
	Widgets(ctx context.Context) (any, error)
	Apps(ctx context.Context) (any, error)
	WidgetContract() any
	AppContract() any
}

func mountLibrary(mux *http.ServeMux, lib Library) {
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		v, err := lib.Config(r.Context())
		answer(w, v, err)
	})
	mux.HandleFunc("GET /v1/boards", func(w http.ResponseWriter, r *http.Request) {
		v, err := lib.Boards(r.Context())
		answer(w, map[string]any{"boards": v}, err)
	})
	mux.HandleFunc("GET /v1/widgets", func(w http.ResponseWriter, r *http.Request) {
		v, err := lib.Widgets(r.Context())
		answer(w, v, err)
	})
	mux.HandleFunc("GET /v1/apps", func(w http.ResponseWriter, r *http.Request) {
		v, err := lib.Apps(r.Context())
		answer(w, v, err)
	})
	mux.HandleFunc("GET /v1/widgets/contract", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, lib.WidgetContract(), nil)
	})
	mux.HandleFunc("GET /v1/apps/contract", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, lib.AppContract(), nil)
	})
}
