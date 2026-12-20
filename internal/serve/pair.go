package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/pair"
)

// PairPrefix starts the pairing calls of a hub run with pairing on.
const PairPrefix = "/v1/pair/"

// CapPairing says the hub pairs new devices with a ticket.
const CapPairing = "pairing"

// PairOptions turns pairing on. Off by default.
type PairOptions struct {
	Store *pair.Store
	// Signer is the hub's own key: it signs its answer to a new device,
	// which checks it against the key the link names.
	Signer ssh.Signer
}

const maxPairBody = 8 << 10

// pairing answers the two calls a device not yet trusted makes, which no
// device key can sign yet, and passes everything else on.
func pairing(o Options, next http.Handler) http.Handler {
	if o.Pair == nil || o.Pair.Store == nil {
		return next
	}
	replays := &auth.ReplayGuard{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == PairPrefix+"requests":
			redeem(o, w, r)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, PairPrefix+"requests/") && strings.HasSuffix(r.URL.Path, "/state"):
			requestState(o, replays, w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// redeem takes a ticket and a new device's public key, and answers what the
// device checks: the hub's signature over the request, the key and the
// ticket. The code both screens show is made from a secret the hub never
// sees.
func redeem(o Options, w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ticket string `json:"ticket"`
		Name   string `json:"name"`
		Device string `json:"device_name"`
		Key    string `json:"key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxPairBody)).Decode(&body); err != nil {
		problem(w, http.StatusBadRequest, "bad-request", "the body is not the JSON this call reads")
		return
	}
	req, err := o.Pair.Store.Redeem(body.Ticket, body.Name, body.Device, body.Key, func(name, fp string) error {
		if o.Devices == nil {
			return nil
		}
		f, err := o.Devices()
		if err != nil {
			return err
		}
		_, named := f.Named(name)
		_, known := f.Find(fp)
		if named || known {
			return fmt.Errorf("the name or the key is %w: ask for another name, or use another key", pair.ErrTaken)
		}
		return nil
	})
	switch {
	case errors.Is(err, pair.ErrNoTicket):
		problem(w, http.StatusForbidden, "no-ticket", err.Error())
		return
	case errors.Is(err, pair.ErrTaken):
		problem(w, http.StatusConflict, "taken", err.Error())
		return
	case err != nil:
		problem(w, http.StatusBadRequest, "bad-request", err.Error())
		return
	}
	sig, err := auth.SignBytes(o.Pair.Signer, pair.AnswerBytes(req.ID, req.Fingerprint, req.Ticket, req.Role, req.Name))
	if err != nil {
		problem(w, http.StatusInternalServerError, "error", err.Error())
		return
	}
	note(r, "pairing request "+req.ID+" for "+req.Name)
	write(w, http.StatusCreated, map[string]any{
		"id": req.ID, "name": req.Name, "role": req.Role, "fingerprint": req.Fingerprint,
		"expires": req.Expires, "hub_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(o.Pair.Signer.PublicKey()))),
		"signature": sig,
	})
}

// requestState tells the new device where its request stands. Only the key
// the request came with may ask.
func requestState(o Options, replays *auth.ReplayGuard, w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, PairPrefix+"requests/"), "/state")
	req, ok := o.Pair.Store.Get(id)
	if !ok {
		problem(w, http.StatusNotFound, "not-found", pair.ErrNotFound.Error())
		return
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	only := auth.File{Devices: []auth.Device{{Name: req.Name, Role: req.Role, Key: req.Key}}}
	_, err := auth.Verify(r, nil, only, now())
	if err == nil && !replays.Fresh(r.Header.Get(auth.KeyHeader)+" "+r.Header.Get(auth.NonceHeader), now()) {
		err = auth.ErrReplayed
	}
	if err != nil {
		problem(w, http.StatusUnauthorized, "unauthorized", "sign with the key the request came with")
		return
	}
	sig, err := auth.SignBytes(o.Pair.Signer, pair.StateBytes(req.ID, req.State))
	if err != nil {
		problem(w, http.StatusInternalServerError, "error", err.Error())
		return
	}
	write(w, http.StatusOK, map[string]any{"id": req.ID, "state": req.State, "expires": req.Expires, "signature": sig})
}

// mountPair adds the calls a principal makes.
func mountPair(mux *http.ServeMux, o Options) {
	store := o.Pair.Store
	mux.HandleFunc("POST "+PairPrefix+"tickets", func(w http.ResponseWriter, r *http.Request) {
		d, ok := principal(w, r)
		if !ok {
			return
		}
		var body struct {
			Hash       string    `json:"hash"`
			Role       auth.Role `json:"role"`
			Name       string    `json:"name"`
			TTLSeconds int       `json:"ttl_seconds"`
		}
		if !read(w, r, &body) {
			return
		}
		if body.Role == "" {
			body.Role = auth.Principal
		}
		t, err := store.NewTicket(d.Name, body.Hash, body.Role, body.Name, time.Duration(body.TTLSeconds)*time.Second)
		if err != nil {
			problem(w, http.StatusBadRequest, "bad-request", err.Error())
			return
		}
		write(w, http.StatusCreated, t)
	})
	mux.HandleFunc("GET "+PairPrefix+"requests", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principal(w, r); !ok {
			return
		}
		write(w, http.StatusOK, map[string]any{"requests": store.Pending()})
	})
	decide := func(approve bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			d, ok := principal(w, r)
			if !ok {
				return
			}
			req, err := store.Decide(r.PathValue("id"), d.Name, approve)
			switch {
			case errors.Is(err, pair.ErrNotFound):
				problem(w, http.StatusNotFound, "not-found", err.Error())
			case errors.Is(err, pair.ErrAnswered):
				problem(w, http.StatusConflict, "answered", err.Error()+": "+req.State)
			case errors.Is(err, pair.ErrTaken):
				problem(w, http.StatusConflict, "taken", err.Error())
			case err != nil:
				problem(w, http.StatusBadRequest, "bad-request", err.Error())
			default:
				write(w, http.StatusOK, req)
			}
		}
	}
	mux.HandleFunc("POST "+PairPrefix+"requests/{id}/approve", decide(true))
	mux.HandleFunc("POST "+PairPrefix+"requests/{id}/deny", decide(false))
	mux.HandleFunc("POST "+PairPrefix+"revoke", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principal(w, r); !ok {
			return
		}
		var body struct {
			Fingerprint string `json:"fingerprint"`
		}
		if !read(w, r, &body) {
			return
		}
		if !strings.HasPrefix(body.Fingerprint, "SHA256:") {
			problem(w, http.StatusBadRequest, "bad-request", "fingerprint is a key's SHA256: fingerprint")
			return
		}
		if body.Fingerprint == r.Header.Get(auth.KeyHeader) {
			problem(w, http.StatusBadRequest, "bad-request", "a device cannot revoke its own key here")
			return
		}
		var added time.Time
		if o.Devices != nil {
			if f, err := o.Devices(); err == nil {
				if d, ok := f.Find(body.Fingerprint); ok {
					added = d.Added
				}
			}
		}
		answer(w, map[string]any{"ok": true}, store.Revoke(body.Fingerprint, added))
	})
	mux.HandleFunc("GET "+PairPrefix+"devices", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principal(w, r); !ok {
			return
		}
		write(w, http.StatusOK, map[string]any{"last_seen": store.LastSeen()})
	})
}

// principal is the device that signed the request, when it is a principal.
// A token opens no pairing call: it stands for no device.
func principal(w http.ResponseWriter, r *http.Request) (auth.Device, bool) {
	d, ok := caller(r)
	if !ok || d.Role != auth.Principal {
		problem(w, http.StatusForbidden, "forbidden", "only a principal's own key may do this")
		return auth.Device{}, false
	}
	return d, true
}

// watchRevoked refuses a revoked key and lets a revocation end what the key
// has open. It reports false when it already answered.
func watchRevoked(o Options, w http.ResponseWriter, r *http.Request, d auth.Device) (context.Context, func(), bool) {
	if o.Pair == nil || o.Pair.Store == nil {
		return r.Context(), func() {}, true
	}
	fp, err := d.Fingerprint()
	if err != nil {
		problem(w, http.StatusUnauthorized, "unauthorized", "this device's key does not parse")
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(r.Context())
	forget, ok := o.Pair.Store.Track(fp, d.Added, cancel)
	if !ok {
		cancel()
		problem(w, http.StatusUnauthorized, "unauthorized", "this device's key was revoked")
		return nil, nil, false
	}
	return ctx, func() { forget(); cancel() }, true
}
