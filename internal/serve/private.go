package serve

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/layer"
)

// PrivatePath is the private layer of a split configuration, on a hub.
const PrivatePath = "/v1/private"

// PrivateOptions lets a hub hold the private layer.
type PrivateOptions struct {
	Store *layer.Store
	// Readers are the other hubs' keys, allowed to copy the layer. What they
	// copy is checked against the signature of the principal that made it.
	Readers func() []ssh.PublicKey
	// Changed is called after the store took a new layer.
	Changed func()
}

// private sends the layer's path to its handler and everything else to next.
// It has a guard of its own: other hubs read it, whose keys open nothing
// else, and a token never does, because the layer is more than any one
// client was given.
func private(o Options, next http.Handler) http.Handler {
	if o.Private == nil || o.Private.Store == nil || o.Devices == nil {
		return next
	}
	replays := &auth.ReplayGuard{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != PrivatePath {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if err != nil || len(body) > maxBody {
			problem(w, http.StatusBadRequest, "bad-request", "the body could not be read")
			return
		}
		devices, err := o.Devices()
		if err != nil {
			note(r, "auth file: "+err.Error())
			problem(w, http.StatusServiceUnavailable, "unavailable", "the server cannot read its auth file")
			return
		}
		if !layerCaller(o, devices, replays, body, w, r) {
			return
		}
		switch r.Method {
		case http.MethodGet:
			held, err := o.Private.Store.Held()
			switch {
			case err != nil:
				note(r, err.Error())
				problem(w, http.StatusServiceUnavailable, "unavailable", "the hub cannot read its private layer")
			case held == nil:
				problem(w, http.StatusNotFound, "no-private-layer", "this hub holds no private layer yet")
			default:
				write(w, http.StatusOK, held)
			}
		case http.MethodPost:
			var l layer.Layer
			if err := json.Unmarshal(body, &l); err != nil {
				problem(w, http.StatusBadRequest, "bad-request", "the body is not a private layer: "+err.Error())
				return
			}
			err := o.Private.Store.Put(l, devices)
			switch {
			case errors.Is(err, layer.ErrConflict), errors.Is(err, layer.ErrOlder):
				problem(w, http.StatusConflict, "conflict", err.Error())
			case errors.Is(err, layer.ErrNotPrincipal):
				problem(w, http.StatusForbidden, "forbidden", err.Error())
			case err != nil:
				problem(w, http.StatusBadRequest, "bad-request", err.Error())
			default:
				if o.Private.Changed != nil {
					o.Private.Changed()
				}
				write(w, http.StatusCreated, map[string]any{"version": l.Version})
			}
		default:
			w.Header().Set("Allow", "GET, POST")
			problem(w, http.StatusMethodNotAllowed, "method-not-allowed", "use GET or POST")
		}
	})
}

// layerCaller lets in a request signed by a principal or, to read, by
// another hub.
func layerCaller(o Options, devices auth.File, replays *auth.ReplayGuard, body []byte, w http.ResponseWriter, r *http.Request) bool {
	if !auth.Signed(r) {
		problem(w, http.StatusUnauthorized, "unauthorized", "sign the request with a principal's key: a token does not open the private layer")
		return false
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	var may auth.File
	for _, d := range devices.Devices {
		if d.Role == auth.Principal {
			may.Devices = append(may.Devices, d)
		}
	}
	if r.Method == http.MethodGet && o.Private.Readers != nil {
		for _, k := range o.Private.Readers() {
			may.Devices = append(may.Devices, auth.Device{Name: "hub " + ssh.FingerprintSHA256(k), Key: string(ssh.MarshalAuthorizedKey(k))})
		}
	}
	d, err := auth.Verify(r, body, may, now())
	if err == nil && !replays.Fresh(r.Header.Get(auth.KeyHeader)+" "+r.Header.Get(auth.NonceHeader), now()) {
		err = auth.ErrReplayed
	}
	if err != nil {
		message := err.Error()
		if errors.Is(err, auth.ErrUnknownDevice) {
			message = "only a principal's key or another hub's opens the private layer"
		}
		problem(w, http.StatusUnauthorized, "unauthorized", message)
		return false
	}
	note(r, d.Name)
	if d.Role == auth.Principal && len(o.Logins) > 0 && !allowed(o.Logins, r.Header.Get(identityHeader)) {
		problem(w, http.StatusForbidden, "forbidden", "this tailnet login is not allowed here")
		return false
	}
	return true
}
