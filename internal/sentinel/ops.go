package sentinel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/mydevmachine/devmachine/internal/stats"
)

// The operations a sentinel answers. The hub sends one per request.
const (
	OpSessionsList   = "sessions.list"
	OpSessionsCreate = "sessions.create"
	OpSessionsSend   = "sessions.send"
	OpSessionsKeys   = "sessions.keys"
	OpSessionsScreen = "sessions.screen"
	OpSessionsKill   = "sessions.kill"
	// OpSessionsStream follows a session until it ends or the hub's reader
	// leaves, posting its frames under the id in the "output" argument.
	OpSessionsStream = "sessions.stream"
	OpExec           = "exec"
	OpStats          = "stats"
	OpLockTake       = "lock.take"
	OpLockRelease    = "lock.release"
	OpLockShow       = "lock.show"
	// OpRun runs one command as the request's account (or the sentinel's own
	// when none is named) and returns its output, so whatever the hub does
	// over SSH it can do the same way through the sentinel.
	OpRun = "run"
	// OpRunInput is OpRun with its input read from the hub, under the id in
	// the "input" argument: a file, or anything too long for the request.
	OpRunInput = "run.input"
)

// RunResult is OpRun's answer. Output is there even when the command failed.
type RunResult struct {
	Output string `json:"output"`
}

// Error kinds an answer carries, so the hub can give its own caller the same
// error a session command over SSH would have given.
const (
	KindBadName   = "bad-name"
	KindBadKey    = "bad-key"
	KindBadFolder = "bad-folder"
	KindNotFound  = "session-not-found"
	KindExists    = "session-exists"
	KindNoTmux    = "no-tmux"
	KindLocked    = "locked"
	KindBadOp     = "unknown-op"
	KindBadArgs   = "bad-args"
	KindError     = "error"
)

// Ops answers requests on the machine the sentinel runs on.
type Ops struct {
	// Local runs commands on this machine as the sentinel's own account.
	Local remote.Client
	// Current is the account the sentinel runs as.
	Current string
	Lock    *Lock
	// Verify, when set, decides which requests need the device's own
	// signature. Nil runs whatever the hub signed.
	Verify *Verifier
	// Only, when set, is the one account this sentinel runs anything as: a
	// sentinel that is not root refuses a request for another account
	// rather than try sudo.
	Only string
	// Workspace, when set, is the one workspace this sentinel answers for:
	// it refuses any other request, whatever the hub routed to it.
	Workspace string
}

// Handle answers one request. It never fails: what went wrong is in the
// answer.
func (o Ops) Handle(ctx context.Context, req hub.Request) hub.Response {
	if err := o.Verify.Check(&req); err != nil {
		return hub.Response{ID: req.ID, Kind: KindForbidden, Error: err.Error()}
	}
	if o.Workspace != "" && req.Workspace != o.Workspace {
		return hub.Response{ID: req.ID, Kind: KindForbidden,
			Error: fmt.Sprintf("this sentinel answers for the workspace %s only, not %q", o.Workspace, req.Workspace)}
	}
	if o.Only != "" && req.User != "" && req.User != o.Only {
		return hub.Response{ID: req.ID, Kind: KindForbidden,
			Error: fmt.Sprintf("this sentinel runs as %s only, not %s", o.Only, req.User)}
	}
	if req.Op == OpRun || req.Op == OpRunInput {
		return o.run(ctx, req)
	}
	result, err := o.do(ctx, req)
	if err != nil {
		return hub.Response{ID: req.ID, Kind: KindOf(err), Error: err.Error()}
	}
	body, err := json.Marshal(result)
	if err != nil {
		return hub.Response{ID: req.ID, Kind: KindError, Error: fmt.Sprintf("encoding the answer: %v", err)}
	}
	return hub.Response{ID: req.ID, OK: true, Result: body}
}

func (o Ops) run(ctx context.Context, req hub.Request) hub.Response {
	a := args(req.Args)
	c := AsUser(o.Local, req.User, o.Current)
	var stdin io.Reader
	if in, ok := req.Args["stdin"].(string); ok {
		stdin = strings.NewReader(in)
	}
	if req.Op == OpRunInput {
		open, ok := ctx.Value(inputKey{}).(OpenInput)
		if !ok || a.str("input") == "" {
			return hub.Response{ID: req.ID, Kind: KindBadArgs, Error: "the request names no input this sentinel can read"}
		}
		body, err := open(ctx, a.str("input"))
		if err != nil {
			return hub.Response{ID: req.ID, Kind: KindError, Error: err.Error()}
		}
		defer body.Close()
		// An input that breaks off reaches the command as its end, and the
		// break comes back as the command's error. The command is not killed:
		// one that checks what it read, as an upload checks a file's size,
		// then refuses it and cleans up after itself.
		stdin = body
	}
	out, err := c.RunInput(ctx, a.str("command"), stdin)
	body, _ := json.Marshal(RunResult{Output: out})
	if err != nil {
		return hub.Response{ID: req.ID, Kind: KindError, Error: err.Error(), Result: body}
	}
	return hub.Response{ID: req.ID, OK: true, Result: body}
}

// SendOutput posts frames to the hub under an id; an empty batch says the
// stream is still there. It fails with hub.ErrOutputGone once nobody reads.
type SendOutput func(ctx context.Context, id string, frames []sessions.Frame) error

type outputKey struct{}

// WithOutput lets the request handled under ctx send output to the hub that
// sent it.
func WithOutput(ctx context.Context, send SendOutput) context.Context {
	return context.WithValue(ctx, outputKey{}, send)
}

// OpenInput reads what the hub holds under an id for this sentinel.
type OpenInput func(ctx context.Context, id string) (io.ReadCloser, error)

type inputKey struct{}

// WithInput lets the request handled under ctx read its input from the hub
// that sent it.
func WithInput(ctx context.Context, open OpenInput) context.Context {
	return context.WithValue(ctx, inputKey{}, open)
}

var errBadArgs = errors.New("the request is missing an argument")

func (o Ops) do(ctx context.Context, req hub.Request) (any, error) {
	a := args(req.Args)
	switch req.Op {
	case OpStats:
		return stats.Collect(ctx, o.Local)
	case OpLockTake:
		return o.Lock.Take(a.str("holder"))
	case OpLockRelease:
		return map[string]bool{"ok": true}, o.Lock.Release(a.str("holder"))
	case OpLockShow:
		h, held := o.Lock.Show()
		return map[string]any{"held": held, "holder": h.Holder, "since": h.Since}, nil
	}
	if req.User == "" {
		return nil, fmt.Errorf("%w: a workspace request names the account to run as", errBadArgs)
	}
	c := AsUser(o.Local, req.User, o.Current)
	switch req.Op {
	case OpSessionsList:
		return sessions.Collect(ctx, c)
	case OpSessionsCreate:
		return map[string]bool{"ok": true}, sessions.Create(ctx, c, sessions.CreateRequest{
			Name: a.str("name"), Directory: a.str("directory"), Command: a.str("command"),
		})
	case OpSessionsSend:
		return map[string]bool{"ok": true}, sessions.Send(ctx, c, a.str("name"), a.str("text"), a.boolean("submit"))
	case OpSessionsKeys:
		return map[string]bool{"ok": true}, sessions.Keys(ctx, c, a.str("name"), a.strings("keys"))
	case OpSessionsScreen:
		screen, err := sessions.Screen(ctx, c, a.str("name"), a.integer("lines"))
		return map[string]string{"screen": screen}, err
	case OpSessionsKill:
		return map[string]bool{"ok": true}, sessions.Kill(ctx, c, a.str("name"))
	case OpSessionsStream:
		send, ok := ctx.Value(outputKey{}).(SendOutput)
		if !ok || a.str("output") == "" {
			return nil, fmt.Errorf("%w: the request names no output this sentinel can send", errBadArgs)
		}
		// Its own process group, so stopping the stream stops tmux too.
		return map[string]bool{"ok": true}, stream(remote.OwnProcessGroup(ctx), c, a.str("name"), func(ctx context.Context, frames []sessions.Frame) error {
			return send(ctx, a.str("output"), frames)
		})
	case OpFilesSave:
		open, ok := ctx.Value(inputKey{}).(OpenInput)
		if !ok || a.str("input") == "" {
			return nil, fmt.Errorf("%w: the request names no file this sentinel can read", errBadArgs)
		}
		body, err := open(ctx, a.str("input"))
		if err != nil {
			return nil, err
		}
		defer body.Close()
		path, err := sessions.SaveFile(ctx, c, sessions.File{
			Name: a.str("name"), Size: int64(a.integer("size")), Body: body, At: time.Now(), SHA256: a.str("sha256"),
		})
		return map[string]any{"path": path, "bytes": a.integer("size")}, err
	case OpExec:
		if seconds := a.integer("timeout_seconds"); seconds > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
			defer cancel()
		}
		return sessions.Exec(ctx, c, a.str("command"))
	}
	return nil, fmt.Errorf("%w: %q", errUnknownOp, req.Op)
}

var errUnknownOp = errors.New("this sentinel does not know the operation")

// KindOf names an error for the answer.
func KindOf(err error) string {
	switch {
	case errors.Is(err, sessions.ErrBadName):
		return KindBadName
	case errors.Is(err, sessions.ErrBadKey):
		return KindBadKey
	case errors.Is(err, sessions.ErrBadFolder):
		return KindBadFolder
	case errors.Is(err, sessions.ErrNotFound):
		return KindNotFound
	case errors.Is(err, sessions.ErrExists):
		return KindExists
	case errors.Is(err, sessions.ErrTmuxMissing):
		return KindNoTmux
	case errors.Is(err, ErrLocked):
		return KindLocked
	case errors.Is(err, errUnknownOp):
		return KindBadOp
	case errors.Is(err, errBadArgs):
		return KindBadArgs
	}
	return KindError
}

// ErrorOf turns an answer's kind back into the error a caller tests for.
func ErrorOf(resp hub.Response) error {
	base := map[string]error{
		KindBadName:   sessions.ErrBadName,
		KindBadKey:    sessions.ErrBadKey,
		KindBadFolder: sessions.ErrBadFolder,
		KindNotFound:  sessions.ErrNotFound,
		KindExists:    sessions.ErrExists,
		KindNoTmux:    sessions.ErrTmuxMissing,
		KindLocked:    ErrLocked,
	}[resp.Kind]
	if base == nil {
		return errors.New(resp.Error)
	}
	return fmt.Errorf("%w (%s)", base, resp.Error)
}

type args map[string]any

func (a args) str(key string) string {
	s, _ := a[key].(string)
	return s
}

func (a args) boolean(key string) bool {
	b, _ := a[key].(bool)
	return b
}

func (a args) integer(key string) int {
	switch v := a[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func (a args) strings(key string) []string {
	raw, _ := a[key].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
