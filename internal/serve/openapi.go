package serve

import (
	_ "embed"
	"net/http"
)

// openAPI describes every call a client makes, so types and a client can be
// generated for any language. The sentinels' own channel is left out: only
// the CLI speaks it.
//
//go:embed openapi.json
var openAPI []byte

func mountOpenAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openAPI)
	})
}
