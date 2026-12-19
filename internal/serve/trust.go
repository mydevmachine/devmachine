package serve

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/trust"
)

// TrustPath is the trust registry's log on a hub that has an anchor, and
// TrustHeadPath where it stands, which a computer not yet trusted reads to
// write the entry that admits it.
const (
	TrustPath     = "/v1/trust"
	TrustHeadPath = "/v1/trust/head"
)

const maxEntry = 64 << 10

// TrustOptions turns the trust registry on. Off by default: a hub without
// them trusts auth.yml, as before.
type TrustOptions struct {
	Store *trust.Store
	// Readers are the other hubs' keys, from hub.yml, allowed to read the
	// log so they can merge it. hub.yml only says who may read: what is read
	// is verified from the anchor.
	Readers func() []ssh.PublicKey
}

// trusted sends the registry's own path to trustHandler and everything else
// to next. The log is reached outside the usual guard: an entry carries its
// own signatures, and the genesis entry must be taken before anybody is
// trusted.
func trusted(o Options, next http.Handler) http.Handler {
	if o.Trust == nil || o.Trust.Store == nil {
		return next
	}
	t := trustHandler(o)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == TrustPath {
			t.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == TrustHeadPath && r.Method == http.MethodGet {
			write(w, http.StatusOK, headAnswer(o.Trust.Store))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func trustHandler(o Options) http.Handler {
	store := o.Trust.Store
	replays := &auth.ReplayGuard{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !readerSigned(o, replays, w, r) {
				return
			}
			write(w, http.StatusOK, logAnswer(store))
		case http.MethodPost:
			body, err := io.ReadAll(io.LimitReader(r.Body, maxEntry+1))
			if err != nil || len(body) > maxEntry {
				problem(w, http.StatusBadRequest, "bad-request", "the entry could not be read")
				return
			}
			var e trust.Entry
			if err := json.Unmarshal(body, &e); err != nil {
				problem(w, http.StatusBadRequest, "bad-request", "the body is not an entry: "+err.Error())
				return
			}
			// A POST is not signed, so its answer names the head only: the log
			// itself is for a signed GET.
			err = store.Append(e)
			switch {
			case errors.Is(err, trust.ErrConflict):
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "conflict", "message": err.Error(), "head": headAnswer(store)})
			case err != nil:
				problem(w, http.StatusBadRequest, "invalid-entry", err.Error())
			default:
				note(r, "trust entry "+string(e.Op))
				write(w, http.StatusCreated, headAnswer(store))
			}
		default:
			w.Header().Set("Allow", "GET, POST")
			problem(w, http.StatusMethodNotAllowed, "method-not-allowed", "use GET or POST")
		}
	})
}

// LogAnswer is what GET /v1/trust returns.
type LogAnswer struct {
	Anchor  string        `json:"anchor"`
	Next    int           `json:"next"`
	Head    string        `json:"head"`
	Entries []trust.Entry `json:"entries"`
	Orphans []trust.Entry `json:"orphans,omitempty"`
}

func logAnswer(store *trust.Store) LogAnswer {
	a := LogAnswer{Anchor: store.Anchor(), Entries: store.Log(), Orphans: store.Orphans()}
	if a.Entries == nil {
		a.Entries = []trust.Entry{}
	}
	if s, err := store.State(); err == nil {
		a.Next, a.Head = s.Next, s.Head
	}
	return a
}

// HeadAnswer is where the log stands, without its entries.
type HeadAnswer struct {
	Anchor string `json:"anchor"`
	Next   int    `json:"next"`
	Head   string `json:"head"`
}

func headAnswer(store *trust.Store) HeadAnswer {
	a := HeadAnswer{Anchor: store.Anchor()}
	if s, err := store.State(); err == nil {
		a.Next, a.Head = s.Next, s.Head
	}
	return a
}

// readerSigned lets in a request signed by a trusted device or by another
// hub.
func readerSigned(o Options, replays *auth.ReplayGuard, w http.ResponseWriter, r *http.Request) bool {
	if !auth.Signed(r) {
		problem(w, http.StatusUnauthorized, "unauthorized", "sign the request with a trusted device's or a hub's key")
		return false
	}
	readers, _ := o.Trust.Store.AuthFile()
	if o.Trust.Readers != nil {
		for _, k := range o.Trust.Readers() {
			readers.Devices = append(readers.Devices, auth.Device{Name: "hub " + ssh.FingerprintSHA256(k), Role: auth.Sentinel, Key: string(ssh.MarshalAuthorizedKey(k))})
		}
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	d, err := auth.Verify(r, nil, readers, now())
	if err == nil && !replays.Fresh(r.Header.Get(auth.KeyHeader)+" "+r.Header.Get(auth.NonceHeader), now()) {
		err = auth.ErrReplayed
	}
	if err != nil {
		problem(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return false
	}
	note(r, d.Name)
	return true
}
