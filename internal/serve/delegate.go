package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/delegate"
)

// delegateCalls are the only calls a delegate's key opens, and the level
// each one needs. A call added to the API stays closed to delegates until it
// is added here.
var delegateCalls = map[string]delegate.Level{
	"GET /v1/health":       delegate.Read,
	"GET /v1/openapi.json": delegate.Read,
	"GET /v1/workspaces":   delegate.Read,
	"GET /v1/sessions":     delegate.Read,
	"GET /v1/workspaces/{workspace}/sessions/{session}/screen": delegate.Read,
	"GET /v1/workspaces/{workspace}/sessions/{session}/stream": delegate.Read,
	"POST /v1/workspaces/{workspace}/sessions":                 delegate.Sessions,
	"POST /v1/workspaces/{workspace}/sessions/{session}/input": delegate.Sessions,
	"DELETE /v1/workspaces/{workspace}/sessions/{session}":     delegate.Sessions,
	"POST /v1/workspaces/{workspace}/run":                      delegate.Run,
	"POST /v1/workspaces/{workspace}/files":                    delegate.Run,
}

// delegateCheckEvery is how often a call that stays open looks whether the
// delegate still reaches the workspace.
var delegateCheckEvery = 5 * time.Second

// delegateOf is who signed the request, when it is a delegate.
func delegateOf(o Options, r *http.Request) (delegate.Delegate, bool) {
	d, ok := caller(r)
	if !ok || d.Role != delegate.Role || o.Delegates == nil {
		return delegate.Delegate{}, false
	}
	list, err := o.Delegates()
	if err != nil {
		return delegate.Delegate{}, false
	}
	pub, err := d.PublicKey()
	if err != nil {
		return delegate.Delegate{}, false
	}
	found, ok := list.Find(ssh.FingerprintSHA256(pub))
	// An empty list would read as every workspace further on.
	return found, ok && len(found.To) > 0
}

// delegated holds a delegate to its own list, and lets everybody else by. It
// asks the mux which call the request is, so what is checked is what runs.
func delegated(o Options, b Backend, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d, ok := caller(r); !ok || d.Role != delegate.Role {
			mux.ServeHTTP(w, r)
			return
		}
		refuse := func(message string) { problem(w, http.StatusForbidden, "forbidden", message) }
		d, ok := delegateOf(o, r)
		if !ok {
			refuse("this workspace is no longer a delegate")
			return
		}
		_, pattern := mux.Handler(r)
		level, open := delegateCalls[pattern]
		if !open {
			refuse("a delegate's key does not open this call")
			return
		}
		switch pattern {
		case "GET /v1/workspaces":
			delegateWorkspaces(w, r, b, d)
			return
		case "GET /v1/sessions":
			q := r.URL.Query()
			for _, name := range q["workspace"] {
				if !d.Reaches(name, level) {
					refuse(d.Name + " does not work in " + name)
					return
				}
			}
			if len(q["workspace"]) == 0 {
				q["workspace"] = d.To
				r = r.Clone(r.Context())
				r.URL.RawQuery = q.Encode()
			}
		}
		if strings.Contains(pattern, "{workspace}") {
			// The segment as the mux matched it, before any %2F is a slash.
			segment := strings.Split(r.URL.EscapedPath(), "/")[3]
			workspace, err := url.PathUnescape(segment)
			if err != nil || !slices.Contains(d.To, workspace) {
				refuse(d.Name + " does not work in " + workspace)
				return
			}
			if !d.Reaches(workspace, level) {
				refuse(d.Name + " may only " + string(d.Can) + " in " + workspace + ", and this needs " + string(level))
				return
			}
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			asked := r
			go func() {
				tick := time.NewTicker(delegateCheckEvery)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-tick.C:
						if now, ok := delegateOf(o, asked); !ok || !now.Reaches(workspace, level) {
							cancel()
							return
						}
					}
				}
			}()
			r = r.WithContext(ctx)
		}
		mux.ServeHTTP(w, r)
	})
}

// delegateWorkspaces answers the workspaces a delegate reaches by name and
// machine: their settings and accounts are the operator's.
func delegateWorkspaces(w http.ResponseWriter, r *http.Request, b Backend, d delegate.Delegate) {
	v, err := b.Workspaces(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	type row struct {
		Name    string         `json:"name"`
		Machine string         `json:"machine"`
		Can     delegate.Level `json:"can"`
	}
	var all []row
	body, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(body, &all)
	}
	if err != nil {
		fail(w, err)
		return
	}
	rows := []row{}
	for _, one := range all {
		if slices.Contains(d.To, one.Name) {
			one.Can = d.Can
			rows = append(rows, one)
		}
	}
	write(w, http.StatusOK, map[string]any{"workspaces": rows})
}

// signersOf are the keys a request may be signed with: the devices, and the
// delegates whose key no device holds.
func signersOf(o Options, devices auth.File) auth.File {
	if o.Delegates == nil {
		return devices
	}
	list, err := o.Delegates()
	if err != nil {
		return devices
	}
	all := auth.File{Format: devices.Format, Devices: slices.Clone(devices.Devices)}
	all.Devices = append(all.Devices, list.Devices().Devices...)
	return all
}
