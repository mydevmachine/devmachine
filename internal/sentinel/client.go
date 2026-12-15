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

// Client is a remote.Client that runs each command through a machine's
// sentinel instead of over SSH, so code written for SSH works unchanged.
type Client struct {
	Hub     Caller
	Machine string
	// User is the account to run as; empty is the sentinel's own.
	User string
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
			id, withdraw, err := c.Hub.Offer(c.Machine, io.MultiReader(bytes.NewReader(head), stdin))
			if err != nil {
				return "", err
			}
			defer withdraw()
			op, a["input"] = OpRunInput, id
		}
	}
	resp, err := c.Hub.Call(ctx, c.Machine, hub.Request{Op: op, User: c.User, Args: a})
	if err != nil {
		return "", err
	}
	if resp.Kind == KindBadOp {
		return "", fmt.Errorf("%w (%s)", ErrOldSentinel, resp.Error)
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
