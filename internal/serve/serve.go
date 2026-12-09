// Package serve is the HTTP door to an operator: the read and session
// commands of the CLI, as JSON, for a client that is not at this computer.
package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/sessions"
)

const (
	// MinTokenLength refuses a token short enough to guess.
	MinTokenLength = 32
	maxBody        = 1 << 20
	// MaxRunSeconds is the longest one `run` call may take.
	MaxRunSeconds = 600
	// identityHeader is set by `tailscale serve` to the tailnet login of the
	// caller. Nothing else can set it while the server listens on loopback only.
	identityHeader = "Tailscale-User-Login"
)

// ErrUnknown means the request names a machine or workspace the
// configuration does not have.
var ErrUnknown = errors.New("not in the configuration")

// ErrNoConfiguration means the server has no configuration it can read yet.
var ErrNoConfiguration = errors.New("the server has no usable configuration")

// ErrUnavailable means the server is run in a way that leaves this call out.
var ErrUnavailable = errors.New("not available here")

// Backend is what the server can do. Each call reads the configuration
// again, so a change to it needs no restart.
type Backend interface {
	Machines(ctx context.Context) (any, error)
	Workspaces(ctx context.Context) (any, error)
	Sessions(ctx context.Context, workspaces []string) (any, error)
	Stats(ctx context.Context, machine string) (any, error)
	CreateSession(ctx context.Context, workspace string, r sessions.CreateRequest) error
	Send(ctx context.Context, workspace, session, text string, submit bool) error
	Screen(ctx context.Context, workspace, session string, lines int) (string, error)
	Kill(ctx context.Context, workspace, session string) error
	Keys(ctx context.Context, workspace, session string, keys []string) error
	Exec(ctx context.Context, workspace, command string) (sessions.ExecResult, error)
}

// Options is how a server is guarded.
type Options struct {
	// Clients are the programs allowed to call. It is asked on every
	// request, so a token made or taken away needs no restart.
	Clients func() ([]Client, error)
	// Logins, when not empty, are the only tailnet logins answered.
	Logins []string
	// Timeout bounds one request's work on a machine.
	Timeout time.Duration
	// Log receives one line per request: never a body, never the token.
	Log io.Writer
	// Version is what /v1/health reports.
	Version string
}

// CheckToken refuses a token too short to hold.
func CheckToken(token string) error {
	if len(token) < MinTokenLength {
		return fmt.Errorf("the token has %d characters; it needs at least %d", len(token), MinTokenLength)
	}
	return nil
}

// CheckLoopback refuses an address other computers can reach: the server
// trusts the identity header, which is only true behind `tailscale serve`.
func CheckLoopback(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("reading the address %q: %w", address, err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("%q is not a loopback address; listen on 127.0.0.1 and publish it with `tailscale serve`", address)
}

// Handler is the whole API.
func Handler(b Backend, o Options) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, _ *http.Request) {
		write(w, http.StatusOK, map[string]any{"ok": true, "version": o.Version})
	})
	mux.HandleFunc("GET /v1/machines", func(w http.ResponseWriter, r *http.Request) {
		v, err := b.Machines(r.Context())
		answer(w, map[string]any{"machines": v}, err)
	})
	mux.HandleFunc("GET /v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		v, err := b.Workspaces(r.Context())
		answer(w, map[string]any{"workspaces": v}, err)
	})
	mux.HandleFunc("GET /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		v, err := b.Sessions(r.Context(), r.URL.Query()["workspace"])
		answer(w, map[string]any{"workspaces": v}, err)
	})
	mux.HandleFunc("GET /v1/machines/{machine}/stats", func(w http.ResponseWriter, r *http.Request) {
		v, err := b.Stats(r.Context(), r.PathValue("machine"))
		answer(w, v, err)
	})
	mux.HandleFunc("POST /v1/workspaces/{workspace}/sessions", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name      string `json:"name"`
			Directory string `json:"directory"`
			Command   string `json:"command"`
		}
		if !read(w, r, &body) {
			return
		}
		if !sessions.ValidName(body.Name) {
			fail(w, sessions.ErrBadName)
			return
		}
		ws := r.PathValue("workspace")
		err := b.CreateSession(r.Context(), ws, sessions.CreateRequest{
			Name: body.Name, Directory: body.Directory, Command: body.Command,
		})
		if err != nil {
			fail(w, err)
			return
		}
		write(w, http.StatusCreated, map[string]any{"workspace": ws, "name": body.Name})
	})
	mux.HandleFunc("POST /v1/workspaces/{workspace}/sessions/{session}/input", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text   *string  `json:"text"`
			Submit *bool    `json:"submit"`
			Keys   []string `json:"keys"`
		}
		if !read(w, r, &body) {
			return
		}
		ws, name := r.PathValue("workspace"), r.PathValue("session")
		switch {
		case (body.Text == nil) == (len(body.Keys) == 0):
			problem(w, http.StatusBadRequest, "bad-request", "send `text` or `keys`, one of the two")
		case body.Text != nil:
			submit := body.Submit == nil || *body.Submit
			answer(w, map[string]any{"ok": true}, b.Send(r.Context(), ws, name, *body.Text, submit))
		default:
			answer(w, map[string]any{"ok": true}, b.Keys(r.Context(), ws, name, body.Keys))
		}
	})
	mux.HandleFunc("GET /v1/workspaces/{workspace}/sessions/{session}/screen", func(w http.ResponseWriter, r *http.Request) {
		lines := 0
		if raw := r.URL.Query().Get("lines"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				problem(w, http.StatusBadRequest, "bad-request", "lines is a whole number above zero")
				return
			}
			lines = n
		}
		ws, name := r.PathValue("workspace"), r.PathValue("session")
		screen, err := b.Screen(r.Context(), ws, name, lines)
		answer(w, map[string]any{"workspace": ws, "name": name, "screen": screen}, err)
	})
	mux.HandleFunc("POST /v1/workspaces/{workspace}/run", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Command string `json:"command"`
			Timeout int    `json:"timeout_seconds"`
		}
		if !read(w, r, &body) {
			return
		}
		if strings.TrimSpace(body.Command) == "" {
			problem(w, http.StatusBadRequest, "bad-request", "`command` is what to run")
			return
		}
		if body.Timeout < 0 || body.Timeout > MaxRunSeconds {
			problem(w, http.StatusBadRequest, "bad-request",
				fmt.Sprintf("`timeout_seconds` is 1 to %d", MaxRunSeconds))
			return
		}
		ctx := r.Context()
		if body.Timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(body.Timeout)*time.Second)
			defer cancel()
		} else if o.Timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, o.Timeout)
			defer cancel()
		}
		result, err := b.Exec(ctx, r.PathValue("workspace"), body.Command)
		answer(w, result, err)
	})
	mux.HandleFunc("DELETE /v1/workspaces/{workspace}/sessions/{session}", func(w http.ResponseWriter, r *http.Request) {
		err := b.Kill(r.Context(), r.PathValue("workspace"), r.PathValue("session"))
		answer(w, map[string]any{"ok": true}, err)
	})
	return logged(o, guarded(o, bounded(o, named(mux))))
}

// named refuses a session name that is not plain before a machine is
// reached for it. The path value is only known once the mux has matched, so
// the name is read from the path itself.
func named(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) >= 5 && parts[1] == "workspaces" && parts[3] == "sessions" && !sessions.ValidName(parts[4]) {
			fail(w, sessions.ErrBadName)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func guarded(o Options, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clients, err := o.Clients()
		if err != nil {
			// What is wrong with the token file is for the log, not the caller.
			note(r, "token file: "+err.Error())
			problem(w, http.StatusServiceUnavailable, "unavailable", "the server cannot read its tokens")
			return
		}
		given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		name, known := who(clients, given)
		if !ok || !known {
			w.Header().Set("WWW-Authenticate", "Bearer")
			problem(w, http.StatusUnauthorized, "unauthorized", "send the token as `Authorization: Bearer <token>`")
			return
		}
		note(r, name)
		if len(o.Logins) > 0 && !allowed(o.Logins, r.Header.Get(identityHeader)) {
			problem(w, http.StatusForbidden, "forbidden", "this tailnet login is not allowed here")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type clientKey struct{}

// note leaves, for the log line, which client called.
func note(r *http.Request, client string) {
	if p, ok := r.Context().Value(clientKey{}).(*string); ok {
		*p = client
	}
}

func allowed(logins []string, login string) bool {
	for _, l := range logins {
		if login != "" && strings.EqualFold(l, login) {
			return true
		}
	}
	return false
}

func bounded(o Options, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		// `run` sets its own limit, which the caller can raise.
		if o.Timeout > 0 && !strings.HasSuffix(r.URL.Path, "/run") {
			ctx, cancel := context.WithTimeout(r.Context(), o.Timeout)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func logged(o Options, next http.Handler) http.Handler {
	if o.Log == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		client := "-"
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), clientKey{}, &client)))
		login := r.Header.Get(identityHeader)
		if login == "" {
			login = "-"
		}
		// The path names machines, workspaces and sessions; the query is left
		// out and a body is never read here.
		fmt.Fprintf(o.Log, "%s %s %s %d %s %s %s\n", start.UTC().Format(time.RFC3339), r.Method,
			strconv.Quote(r.URL.Path), sw.status, time.Since(start).Round(time.Millisecond),
			strconv.Quote(client), strconv.Quote(login))
	})
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		problem(w, http.StatusBadRequest, "bad-request", "the body is not the JSON this call reads: "+err.Error())
		return false
	}
	return true
}

func answer(w http.ResponseWriter, v any, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	write(w, http.StatusOK, v)
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnknown):
		problem(w, http.StatusNotFound, "not-configured", err.Error())
	case errors.Is(err, ErrNoConfiguration):
		problem(w, http.StatusServiceUnavailable, "no-configuration", err.Error())
	case errors.Is(err, ErrUnavailable):
		problem(w, http.StatusNotImplemented, "unavailable", err.Error())
	case errors.Is(err, sessions.ErrBadKey):
		problem(w, http.StatusBadRequest, "bad-key", err.Error())
	case errors.Is(err, sessions.ErrBadFolder):
		problem(w, http.StatusBadRequest, "bad-request", err.Error())
	case errors.Is(err, sessions.ErrNotFound):
		problem(w, http.StatusNotFound, "session-not-found", err.Error())
	case errors.Is(err, sessions.ErrExists):
		problem(w, http.StatusConflict, "session-exists", err.Error())
	case errors.Is(err, sessions.ErrBadName):
		problem(w, http.StatusBadRequest, "bad-name", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		problem(w, http.StatusGatewayTimeout, "timeout", "the machine did not answer in time")
	default:
		problem(w, http.StatusBadGateway, "machine-error", err.Error())
	}
}

func problem(w http.ResponseWriter, status int, kind, message string) {
	write(w, status, map[string]any{"error": map[string]string{"kind": kind, "message": message}})
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Run serves until ctx ends, then lets requests in flight finish.
func Run(ctx context.Context, listener net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err := <-done:
		return fmt.Errorf("serving: %w", err)
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(stop); err != nil {
		return fmt.Errorf("stopping the server: %w", err)
	}
	return nil
}
