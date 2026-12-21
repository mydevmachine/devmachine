// Package serve is the HTTP door to an operator: the read and session
// commands of the CLI, as JSON, for a client that is not at this computer.
package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/delegate"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/mydevmachine/devmachine/internal/upload"
)

const (
	// MinTokenLength refuses a token short enough to guess.
	MinTokenLength = 32
	maxBody        = 1 << 20
	// MaxRunSeconds is the longest one `run` call may take.
	MaxRunSeconds = 600
	// MaxFileBytes is the largest file one `files` call takes.
	MaxFileBytes = 100 << 20
	// FileTimeout bounds one `files` call: a phone on a slow network needs
	// minutes for a file that size.
	FileTimeout = 10 * time.Minute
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

// ErrForbidden means the machine refused to run what the hub passed on
// without the asking device's own signature.
var ErrForbidden = errors.New("the machine refused the request")

// Follower is a Backend that can follow a session live. send is called with
// each frame, the screen first; Follow ends when the session does, ctx is
// done or send fails. An error before the first frame is the call's answer.
type Follower interface {
	Follow(ctx context.Context, workspace, session string, send func(sessions.Frame) error) error
}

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
	SaveFile(ctx context.Context, workspace string, f sessions.File) (string, error)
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
	// Devices are the keys a signed request may carry, read again on every
	// request. Nil answers bearer tokens only.
	Devices func() (auth.File, error)
	// Hub, when set, serves the sentinel channel and the event stream.
	Hub *hub.Registry
	// RefreshSessions reads the sessions of the workspaces in scope (every
	// one when empty) into the hub's feed, for a snapshot that is current.
	RefreshSessions func(ctx context.Context, scope []string)
	// Now is the clock signatures are checked against; nil is time.Now.
	Now func() time.Time
	// Trust, when set, serves the trust registry's log. Off by default.
	Trust *TrustOptions
	// Pair, when set, pairs new devices with a ticket. Off by default.
	Pair *PairOptions
	// Delegates are the workspaces that may work in other ones, read again on
	// every request. Nil knows none.
	Delegates func() (delegate.File, error)
	// Private, when set, holds the private layer of a split configuration.
	Private *PrivateOptions
}

const sentinelPrefix = "/v1/sentinel/"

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
		caps := o.capabilities()
		if _, ok := b.(Follower); ok {
			caps = append(caps, CapSessionsStream)
		}
		write(w, http.StatusOK, map[string]any{"ok": true, "version": o.Version, "capabilities": caps})
	})
	mountOpenAPI(mux)
	if lib, ok := b.(Library); ok {
		mountLibrary(mux, lib)
	}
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
	mux.HandleFunc("GET /v1/workspaces/{workspace}/sessions/{session}/stream", func(w http.ResponseWriter, r *http.Request) {
		follow(w, r, b)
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
	mux.HandleFunc("POST /v1/workspaces/{workspace}/files", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.ContentLength < 0:
			problem(w, http.StatusLengthRequired, "bad-request", "send the file's size as Content-Length")
			return
		case r.ContentLength > MaxFileBytes:
			tooLarge(w)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), FileTimeout)
		defer cancel()
		path, err := b.SaveFile(ctx, r.PathValue("workspace"), sessions.File{
			Name: r.URL.Query().Get("name"), Size: r.ContentLength, Body: r.Body, At: time.Now(),
			SHA256: r.Header.Get(auth.BodyHashHeader),
		})
		if err != nil {
			fail(w, err)
			return
		}
		write(w, http.StatusCreated, map[string]any{"path": path, "bytes": r.ContentLength})
	})
	mux.HandleFunc("DELETE /v1/workspaces/{workspace}/sessions/{session}", func(w http.ResponseWriter, r *http.Request) {
		err := b.Kill(r.Context(), r.PathValue("workspace"), r.PathValue("session"))
		answer(w, map[string]any{"ok": true}, err)
	})
	if o.Pair != nil && o.Pair.Store != nil {
		mountPair(mux, o)
	}
	h := logged(o, trusted(o, private(o, pairing(o, guarded(o, bounded(o, named(delegated(o, b, mux))))))))
	if o.Hub != nil {
		mountHub(mux, o.Hub, o.RefreshSessions)
		return shuttable{Handler: h, shutdown: o.Hub.Close}
	}
	return h
}

// shuttable is a handler with streams that must end when the server stops.
type shuttable struct {
	http.Handler
	shutdown func()
}

// named refuses a session name that is not plain before a machine is
// reached for it. The path value is only known once the mux has matched, so
// the name is read from the path itself.
func named(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Split as the mux does, before %2F is a slash: a name holding one
		// is refused whole, and not read as its first part.
		parts := strings.Split(strings.Trim(r.URL.EscapedPath(), "/"), "/")
		if len(parts) >= 5 && parts[1] == "workspaces" && parts[3] == "sessions" {
			if name, err := url.PathUnescape(parts[4]); err != nil || !sessions.ValidName(name) {
				fail(w, sessions.ErrBadName)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func guarded(o Options, next http.Handler) http.Handler {
	replays := &auth.ReplayGuard{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.Devices != nil && auth.Signed(r) {
			signedRequest(o, replays, next, w, r)
			return
		}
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
		if strings.HasPrefix(r.URL.Path, sentinelPrefix) {
			problem(w, http.StatusForbidden, "forbidden", "only a sentinel's own key opens the sentinel channel")
			return
		}
		if len(o.Logins) > 0 && !allowed(o.Logins, r.Header.Get(identityHeader)) {
			problem(w, http.StatusForbidden, "forbidden", "this tailnet login is not allowed here")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// signedRequest lets in a request signed by a trusted device: a sentinel to
// its channel only, a principal everywhere else.
func signedRequest(o Options, replays *auth.ReplayGuard, next http.Handler, w http.ResponseWriter, r *http.Request) {
	devices, err := o.Devices()
	if err != nil {
		note(r, "auth file: "+err.Error())
		problem(w, http.StatusServiceUnavailable, "unavailable", "the server cannot read its auth file")
		return
	}
	devices = signersOf(o, devices)
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	var d auth.Device
	if isFile(r) {
		// A file is too long to read before answering: the signature covers
		// its hash, and the machine checks the file against it before keeping it.
		d, err = auth.VerifyHash(r, devices, now())
	} else {
		body, rerr := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if rerr != nil || len(body) > maxBody {
			problem(w, http.StatusBadRequest, "bad-request", "the body could not be read")
			return
		}
		d, err = auth.Verify(r, body, devices, now())
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	if err == nil && !replays.Fresh(r.Header.Get(auth.KeyHeader)+" "+r.Header.Get(auth.NonceHeader), now()) {
		err = auth.ErrReplayed
	}
	if err != nil {
		message := err.Error()
		if errors.Is(err, auth.ErrUnknownDevice) && o.Trust != nil {
			message = "the trust registry holds no device with this key"
		}
		problem(w, http.StatusUnauthorized, "unauthorized", message)
		return
	}
	if d.Role == delegate.Role {
		note(r, "delegate "+d.Name)
	} else {
		note(r, d.Name)
	}
	sentinelPath := strings.HasPrefix(r.URL.Path, sentinelPrefix)
	switch {
	case d.Role == auth.Sentinel && !sentinelPath:
		problem(w, http.StatusForbidden, "forbidden", "a sentinel's key opens only the sentinel channel")
		return
	case d.Role != auth.Sentinel && sentinelPath:
		problem(w, http.StatusForbidden, "forbidden", "only a sentinel's own key opens the sentinel channel")
		return
	case d.Role != auth.Sentinel && len(o.Logins) > 0 && !allowed(o.Logins, r.Header.Get(identityHeader)):
		problem(w, http.StatusForbidden, "forbidden", "this tailnet login is not allowed here")
		return
	}
	ctx, done, ok := watchRevoked(o, w, r, d)
	if !ok {
		return
	}
	defer done()
	ctx = context.WithValue(ctx, deviceKey{}, d)
	if !sentinelPath {
		ctx = hub.WithOrigin(ctx, originOf(r))
	}
	next.ServeHTTP(w, r.WithContext(ctx))
}

// originOf is what the device signed, for a sentinel to check again: the
// body itself, or for a file the hash the signature covers.
func originOf(r *http.Request) hub.Origin {
	o := hub.Origin{
		Method: r.Method, URI: r.URL.RequestURI(),
		Key: r.Header.Get(auth.KeyHeader), Time: r.Header.Get(auth.TimeHeader),
		Nonce: r.Header.Get(auth.NonceHeader), Signature: r.Header.Get(auth.SignatureHeader),
	}
	if isFile(r) {
		o.BodySHA256 = strings.ToLower(r.Header.Get(auth.BodyHashHeader))
		return o
	}
	if body, err := io.ReadAll(r.Body); err == nil {
		o.Body = body
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	return o
}

type deviceKey struct{}

// caller is the device that signed the request, when one did.
func caller(r *http.Request) (auth.Device, bool) {
	d, ok := r.Context().Value(deviceKey{}).(auth.Device)
	return d, ok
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
		if isFile(r) {
			// The server's read limit is for a small body; this one is long.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(FileTimeout))
			r.Body = http.MaxBytesReader(w, r.Body, MaxFileBytes)
			next.ServeHTTP(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		// `run` sets its own limit, which the caller can raise, and a stream
		// stays open for as long as its reader does.
		if o.Timeout > 0 && !strings.HasSuffix(r.URL.Path, "/run") && !streaming(r.URL.Path) {
			ctx, cancel := context.WithTimeout(r.Context(), o.Timeout)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

func isFile(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/files")
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the connection, which a stream
// needs to flush and a file needs for its own read deadline.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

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
	case errors.Is(err, errBadBody):
		problem(w, http.StatusBadRequest, "bad-request", err.Error())
	case errors.Is(err, ErrUnknown):
		problem(w, http.StatusNotFound, "not-configured", err.Error())
	case errors.Is(err, ErrNoConfiguration):
		problem(w, http.StatusServiceUnavailable, "no-configuration", err.Error())
	case errors.Is(err, ErrUnavailable):
		problem(w, http.StatusNotImplemented, "unavailable", err.Error())
	case errors.Is(err, ErrForbidden):
		problem(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, sessions.ErrBadKey):
		problem(w, http.StatusBadRequest, "bad-key", err.Error())
	case errors.Is(err, sessions.ErrBadFileName), errors.Is(err, sessions.ErrCutShort), errors.Is(err, upload.ErrNotTheFile):
		problem(w, http.StatusBadRequest, "bad-request", err.Error())
	case errors.Is(err, sessions.ErrNoStream):
		problem(w, http.StatusNotImplemented, "no-stream", err.Error())
	case errors.Is(err, sessions.ErrGated):
		problem(w, http.StatusNotImplemented, "unavailable", err.Error())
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

func tooLarge(w http.ResponseWriter) {
	problem(w, http.StatusRequestEntityTooLarge, "too-large", fmt.Sprintf("a file is at most %d MiB", MaxFileBytes>>20))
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
	if s, ok := h.(shuttable); ok {
		srv.RegisterOnShutdown(s.shutdown)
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

// Capabilities a server lists on /v1/health, beyond the calls every release
// answers. A name never changes meaning: a new behavior gets a new name, and
// a server that lists nothing predates the list.
const (
	CapFiles      = "files"
	CapSignatures = "signatures"
	CapSentinels  = "sentinels"
	CapEvents     = "events"
	CapTrust      = "trust"
	// CapPrivate: the hub holds the private layer of a split configuration.
	CapPrivate = "private"
	// CapPrivateSettings: the hub reads a private layer that holds package
	// settings (private.yml format 2).
	CapPrivateSettings = "private.settings"
	// CapPrivateHubs: the hub finds the other hubs' addresses in the private
	// layer (hub.yml format 2).
	CapPrivateHubs = "private.hubs"
	// CapDelegates: a workspace's own key opens the workspaces it was given.
	CapDelegates = "delegates"
	// CapEventsStats and CapEventsPorts: /v1/events relays machine_stats and
	// port events when asked. Each machine's sentinel_capabilities says
	// whether its sentinel sends them.
	CapEventsStats = "events.stats"
	CapEventsPorts = "events.ports"
	CapEventsGit   = "events.git"
	// CapSessionsStream: GET .../sessions/{session}/stream follows a session
	// live.
	CapSessionsStream = "sessions.stream"
)

func (o Options) capabilities() []string {
	out := []string{CapFiles}
	if o.Devices != nil {
		out = append(out, CapSignatures)
	}
	if o.Hub != nil {
		out = append(out, CapSentinels, CapEvents, CapEventsStats, CapEventsPorts, CapEventsGit)
	}
	if o.Trust != nil {
		out = append(out, CapTrust)
	}
	if o.Private != nil {
		out = append(out, CapPrivate, CapPrivateSettings, CapPrivateHubs)
	}
	if o.Delegates != nil {
		out = append(out, CapDelegates)
	}
	if o.Pair != nil {
		out = append(out, CapPairing)
	}
	return out
}
