package sentinel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
)

// Caller is what a Client needs from the hub: one call to one machine.
type Caller interface {
	Call(ctx context.Context, machine string, req hub.Request) (hub.Response, error)
}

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
	if stdin != nil {
		in, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("reading the input for %q: %w", command, err)
		}
		a["stdin"] = string(in)
	}
	resp, err := c.Hub.Call(ctx, c.Machine, hub.Request{Op: OpRun, User: c.User, Args: a})
	if err != nil {
		return "", err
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
