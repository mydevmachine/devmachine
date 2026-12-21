package sentinel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/hub"
)

// KindForbidden is the answer to a request the sentinel will not run on the
// hub's word alone.
const KindForbidden = "forbidden"

// OpFilesSave keeps a file the device sent, after checking it against the
// hash the device signed.
const OpFilesSave = "files.save"

// ErrNeedsDevice means a request that changes the machine came without a
// device's signature the sentinel could check.
var ErrNeedsDevice = errors.New("this sentinel runs a change only with the signature of the device that asked")

// Verifier decides which requests a sentinel runs on its hub's word and
// which need the device's own signature. A nil Verifier runs everything the
// hub signed, as a sentinel always did.
type Verifier struct {
	// Devices are the devices the registry trusts, from the sentinel's own
	// verified copy.
	Devices func() (auth.File, error)
	// Accounts maps each workspace on this machine to its account, as
	// pinned at deploy: the account the hub names is never used.
	Accounts map[string]string
	// HubCommandsUntil is when the hub's own shell commands stop being run.
	// Zero runs them forever, which is the behavior before verification.
	HubCommandsUntil time.Time
	// SeenFile, when set, keeps the changes already run across a restart:
	// without it, a restart would let the hub send one it already relayed
	// once more while its signature is still in time.
	SeenFile string
	Now      func() time.Time

	once sync.Once
	seen *seenChanges
}

// reads are answered on the hub's word: their commands are the sentinel's
// own, so a hub cannot turn one into a change.
var reads = map[string]bool{
	OpStats: true, OpLockTake: true, OpLockRelease: true, OpLockShow: true,
}

// workspaceReads are reads inside one workspace: they run as its pinned
// account, never as an account the hub names.
var workspaceReads = map[string]bool{OpSessionsList: true, OpSessionsScreen: true, OpSessionsStream: true}

// deviceReads are the reads that show what a session holds. Past the
// cut-over they need the device's signature like a change, so a hub alone
// cannot watch a terminal.
var deviceReads = map[string]bool{OpSessionsScreen: true, OpSessionsStream: true}

// Check says whether the sentinel may run req. For a change it also fills
// req.User from the pinned accounts.
func (v *Verifier) Check(req *hub.Request) error {
	if v == nil {
		return nil
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	pastCutOver := !v.HubCommandsUntil.IsZero() && !now().Before(v.HubCommandsUntil)
	switch {
	case deviceReads[req.Op] && pastCutOver:
		// Checked below, as a change is.
	case workspaceReads[req.Op]:
		account, ok := v.Accounts[req.Workspace]
		if !ok {
			return fmt.Errorf("%w: %q is not a workspace on this machine", ErrNeedsDevice, req.Workspace)
		}
		req.User = account
		return nil
	case reads[req.Op]:
		req.User = ""
		return nil
	case req.Op == OpRun || req.Op == OpRunInput:
		if !pastCutOver {
			return nil
		}
		return fmt.Errorf("%w: the hub's own commands stopped being run on %s", ErrNeedsDevice, v.HubCommandsUntil.Format(time.RFC3339))
	}
	if req.Origin == nil {
		if deviceReads[req.Op] {
			return fmt.Errorf("%w: past %s a session's screen is read only with the signature of the device that asked",
				ErrNeedsDevice, v.HubCommandsUntil.Format(time.RFC3339))
		}
		return ErrNeedsDevice
	}
	devices, err := v.Devices()
	if err != nil {
		return fmt.Errorf("reading the registry: %w", err)
	}
	d, err := verifyOrigin(*req.Origin, devices, now())
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNeedsDevice, err)
	}
	if d.Role != auth.Principal {
		return fmt.Errorf("%w: %s is a %s, not a principal", ErrNeedsDevice, d.Name, d.Role)
	}
	want, err := Expected(*req.Origin)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNeedsDevice, err)
	}
	account, ok := v.Accounts[want.Workspace]
	if !ok {
		return fmt.Errorf("%w: %s is not a workspace on this machine", ErrNeedsDevice, want.Workspace)
	}
	if req.Op != want.Op || !sameArgs(signedArgs(req), want.Args) {
		return fmt.Errorf("%w: the request is not what the device signed", ErrNeedsDevice)
	}
	v.once.Do(func() { v.seen = loadSeen(v.SeenFile, now()) })
	key := req.Origin.Key + " " + req.Origin.Nonce
	var fresh bool
	if deviceReads[req.Op] {
		fresh = v.seen.freshRead(key, now())
	} else if fresh, err = v.seen.fresh(key, now()); err != nil {
		return fmt.Errorf("%w: %v", ErrNeedsDevice, err)
	}
	if !fresh {
		return fmt.Errorf("%w: %v", ErrNeedsDevice, auth.ErrReplayed)
	}
	req.Workspace, req.User = want.Workspace, account
	return nil
}

func verifyOrigin(o hub.Origin, devices auth.File, now time.Time) (auth.Device, error) {
	r, err := http.NewRequest(o.Method, o.URI, bytes.NewReader(o.Body))
	if err != nil {
		return auth.Device{}, err
	}
	r.Header.Set(auth.KeyHeader, o.Key)
	r.Header.Set(auth.TimeHeader, o.Time)
	r.Header.Set(auth.NonceHeader, o.Nonce)
	r.Header.Set(auth.SignatureHeader, o.Signature)
	if o.BodySHA256 != "" {
		if len(o.Body) > 0 {
			return auth.Device{}, errors.New("an origin carries a body or its hash, not both")
		}
		r.Header.Set(auth.BodyHashHeader, o.BodySHA256)
		return auth.VerifyHash(r, devices, now)
	}
	return auth.Verify(r, o.Body, devices, now)
}

// Expected is the operation a device's request means, read from the
// request alone.
func Expected(o hub.Origin) (hub.Request, error) {
	u, err := url.Parse(o.URI)
	if err != nil {
		return hub.Request{}, err
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "v1" || parts[1] != "workspaces" {
		return hub.Request{}, fmt.Errorf("%s %s changes nothing a sentinel runs", o.Method, u.Path)
	}
	ws := parts[2]
	files := o.Method == http.MethodPost && len(parts) == 4 && parts[3] == "files"
	switch {
	case files && !validSHA256(o.BodySHA256):
		return hub.Request{}, errors.New("a file's request must carry the SHA-256 the device signed")
	case !files && o.BodySHA256 != "":
		return hub.Request{}, errors.New("only a file's request carries a body hash in place of its body")
	case !files && o.Method == http.MethodPost && len(o.Body) == 0:
		return hub.Request{}, errors.New("the request has no body")
	}
	var body map[string]any
	if len(o.Body) > 0 {
		dec := json.NewDecoder(bytes.NewReader(o.Body))
		dec.UseNumber()
		if err := dec.Decode(&body); err != nil {
			return hub.Request{}, fmt.Errorf("the body is not JSON: %w", err)
		}
	}
	str := func(k string) string { s, _ := body[k].(string); return s }
	switch {
	case o.Method == http.MethodPost && len(parts) == 4 && parts[3] == "sessions":
		return hub.Request{Op: OpSessionsCreate, Workspace: ws, Args: map[string]any{
			"name": str("name"), "directory": str("directory"), "command": str("command")}}, nil
	case o.Method == http.MethodPost && len(parts) == 6 && parts[3] == "sessions" && parts[5] == "input":
		if keys, ok := body["keys"].([]any); ok && len(keys) > 0 {
			return hub.Request{Op: OpSessionsKeys, Workspace: ws, Args: map[string]any{"name": parts[4], "keys": keys}}, nil
		}
		text, ok := body["text"].(string)
		if !ok {
			return hub.Request{}, errors.New("the input names neither text nor keys")
		}
		submit := true
		if raw, given := body["submit"]; given && raw != nil {
			b, ok := raw.(bool)
			if !ok {
				return hub.Request{}, errors.New("submit is not true or false")
			}
			submit = b
		}
		return hub.Request{Op: OpSessionsSend, Workspace: ws, Args: map[string]any{"name": parts[4], "text": text, "submit": submit}}, nil
	case o.Method == http.MethodGet && len(parts) == 6 && parts[3] == "sessions" && parts[5] == "screen":
		lines := 0
		if raw := u.Query().Get("lines"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				return hub.Request{}, errors.New("lines is a whole number above zero")
			}
			lines = n
		}
		return hub.Request{Op: OpSessionsScreen, Workspace: ws, Args: map[string]any{"name": parts[4], "lines": lines}}, nil
	case o.Method == http.MethodGet && len(parts) == 6 && parts[3] == "sessions" && parts[5] == "stream":
		return hub.Request{Op: OpSessionsStream, Workspace: ws, Args: map[string]any{"name": parts[4]}}, nil
	case o.Method == http.MethodDelete && len(parts) == 5 && parts[3] == "sessions":
		return hub.Request{Op: OpSessionsKill, Workspace: ws, Args: map[string]any{"name": parts[4]}}, nil
	case o.Method == http.MethodPost && len(parts) == 4 && parts[3] == "run":
		a := map[string]any{"command": str("command")}
		if t, ok := body["timeout_seconds"].(json.Number); ok {
			if n, err := t.Int64(); err == nil && n > 0 {
				a["timeout_seconds"] = n
			}
		}
		return hub.Request{Op: OpExec, Workspace: ws, Args: a}, nil
	case o.Method == http.MethodPost && len(parts) == 4 && parts[3] == "files":
		return hub.Request{Op: OpFilesSave, Workspace: ws, Args: map[string]any{
			"name": u.Query().Get("name"), "sha256": strings.ToLower(o.BodySHA256)}}, nil
	}
	return hub.Request{}, fmt.Errorf("%s %s changes nothing a sentinel runs", o.Method, u.Path)
}

// sameArgs compares arguments as JSON would carry them, so a number or a
// list decoded one way equals the same value decoded another.
func sameArgs(a, b map[string]any) bool {
	norm := func(m map[string]any) any {
		raw, _ := json.Marshal(m)
		var out any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

// signedArgs are the arguments a device's signature speaks for. A file's
// size and the id of its bytes on the hub are not among them: the hash is,
// and the file is checked against it before it is kept.
//
// A stream's output id is the hub's too: it names where the sentinel posts
// the frames on the hub, which the device's request cannot know.
func signedArgs(req *hub.Request) map[string]any {
	var drop map[string]bool
	switch req.Op {
	case OpFilesSave:
		drop = map[string]bool{"size": true, "input": true}
	case OpSessionsStream:
		drop = map[string]bool{"output": true}
	default:
		return req.Args
	}
	out := map[string]any{}
	for k, v := range req.Args {
		if !drop[k] {
			out[k] = v
		}
	}
	return out
}

func validSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range strings.ToLower(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
