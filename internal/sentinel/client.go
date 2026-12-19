package sentinel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
)

// Caller is what a Client needs from the hub: one call to one machine, and
// a place to hold an input too long for the call itself.
type Caller interface {
	Call(ctx context.Context, machine string, req hub.Request) (hub.Response, error)
	Offer(machine string, body io.Reader) (id string, withdraw func(), err error)
}

// InlineInput is the most input a request carries in itself. Anything longer,
// or anything that is not text, the sentinel reads from the hub beside the
// request, at the pace it arrives.
const InlineInput = 64 << 10

// ErrOldSentinel means the machine's sentinel predates an operation the hub sent.
var ErrOldSentinel = errors.New("the sentinel on this machine is too old for this: " +
	"update it with `devmachine sentinel deploy <machine>`")

// Capabilities a sentinel lists in its beat, beyond what every sentinel
// does. A name never changes meaning: a new behavior gets a new name.
const (
	CapRunInput  = "run.input"
	CapFilesSave = "files.save"
	// CapSessionsStream: it follows a session live, posting what it prints
	// under the id the request names.
	CapSessionsStream = "sessions.stream"
)

// Capabilities is what this release's sentinel lists.
var Capabilities = []string{CapRunInput, CapFilesSave, CapSessionsStream}

// Capable is the part of the hub that knows what each machine's sentinel
// listed.
type Capable interface {
	Capable(machine, name string) (listed, has bool)
}

// oldSentinel names the machine whose sentinel needs updating.
func oldSentinel(machine, detail string) error {
	if detail == "" {
		return fmt.Errorf("%w (%s)", ErrOldSentinel, machine)
	}
	return fmt.Errorf("%w (%s: %s)", ErrOldSentinel, machine, detail)
}

// Client is a remote.Client that runs each command through a machine's
// sentinel instead of over SSH, so code written for SSH works unchanged.
type Client struct {
	Hub     Caller
	Machine string
	// Workspace and User are the workspace the command is for and its
	// account; empty runs as the sentinel's own account. The hub sends a
	// workspace's request to that workspace's sentinel when it has one.
	Workspace string
	User      string
}

// workspaceCaller is a hub that can tell the sentinels of one machine apart.
type workspaceCaller interface {
	OfferFor(machine, workspace string, body io.Reader) (string, func(), error)
	CapableFor(machine, workspace, name string) (listed, has bool)
}

var _ remote.Client = Client{}

// Run runs a command and returns its standard output.
func (c Client) Run(ctx context.Context, command string) (string, error) {
	return c.RunInput(ctx, command, nil)
}

// RunInput runs a command with stdin fed from the reader.
func (c Client) RunInput(ctx context.Context, command string, stdin io.Reader) (string, error) {
	a := map[string]any{"command": command}
	op := OpRun
	if stdin != nil {
		head, err := io.ReadAll(io.LimitReader(stdin, InlineInput+1))
		if err != nil {
			return "", fmt.Errorf("reading the input for %q: %w", command, err)
		}
		if len(head) <= InlineInput && utf8.Valid(head) {
			a["stdin"] = string(head)
		} else {
			body := io.MultiReader(bytes.NewReader(head), stdin)
			var (
				id       string
				withdraw func()
				err      error
			)
			if wc, ok := c.Hub.(workspaceCaller); ok {
				if listed, has := wc.CapableFor(c.Machine, c.Workspace, CapRunInput); listed && !has {
					return "", oldSentinel(c.Machine, "it does not list "+CapRunInput)
				}
				id, withdraw, err = wc.OfferFor(c.Machine, c.Workspace, body)
			} else {
				if cc, ok := c.Hub.(Capable); ok {
					if listed, has := cc.Capable(c.Machine, CapRunInput); listed && !has {
						return "", oldSentinel(c.Machine, "it does not list "+CapRunInput)
					}
				}
				id, withdraw, err = c.Hub.Offer(c.Machine, body)
			}
			if err != nil {
				return "", err
			}
			defer withdraw()
			op, a["input"] = OpRunInput, id
		}
	}
	resp, err := c.Hub.Call(ctx, c.Machine, hub.Request{Op: op, Workspace: c.Workspace, User: c.User, Args: a})
	if err != nil {
		return "", err
	}
	if resp.Kind == KindBadOp {
		return "", oldSentinel(c.Machine, resp.Error)
	}
	var r RunResult
	if len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, &r); err != nil {
			return "", fmt.Errorf("reading the sentinel's answer: %w", err)
		}
	}
	if !resp.OK {
		return r.Output, errors.New(resp.Error)
	}
	return r.Output, nil
}

// Stream runs a command and writes its output once it is done: the channel
// carries whole answers, not a live stream.
func (c Client) Stream(ctx context.Context, command string, stdout, _ io.Writer) error {
	out, err := c.Run(ctx, command)
	if _, werr := io.Copy(stdout, bytes.NewReader([]byte(out))); werr != nil && err == nil {
		err = werr
	}
	return err
}

// Upload is not offered through a sentinel.
func (c Client) Upload(context.Context, string, io.Reader) error { return errNoUpload }

// Close has nothing to close: the sentinel's connection belongs to the hub.
func (c Client) Close() error { return nil }
