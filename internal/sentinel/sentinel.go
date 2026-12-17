// Package sentinel is the program that runs on a machine and answers for it:
// it dials the hub, keeps that one connection open, and does what the hub asks
// on the machine itself, so the machine opens no port and nobody has to log in
// to it to ask.
package sentinel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/hub"
	"golang.org/x/crypto/ssh"
)

// Backoff bounds the wait between two attempts to reach the hub.
var (
	BackoffMin = time.Second
	BackoffMax = 30 * time.Second
)

// Options is how a sentinel reaches its hub and what it answers with.
type Options struct {
	// Hub is the hub's base URL, such as http://100.64.0.1:7433.
	Hub     string
	Signer  ssh.Signer
	Version string
	Handle  func(context.Context, hub.Request) hub.Response
	// Stats is what each beat carries; nil sends beats without figures.
	Stats func(context.Context) (any, error)
	HTTP  *http.Client
	Log   io.Writer
	Now   func() time.Time
}

// Run keeps the sentinel connected until ctx ends, reconnecting with a
// growing wait when the hub cannot be reached.
func Run(ctx context.Context, o Options) error {
	if o.HTTP == nil {
		o.HTTP = &http.Client{}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	o.Hub = strings.TrimRight(o.Hub, "/")
	wait := BackoffMin
	for {
		started := o.Now()
		err := session(ctx, o)
		if ctx.Err() != nil {
			return nil
		}
		if o.Now().Sub(started) > BackoffMax {
			wait = BackoffMin
		}
		fmt.Fprintf(o.Log, "the hub connection ended: %v; trying again in %s\n", err, wait)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = min(wait*2, BackoffMax)
	}
}

// session is one connection: the stream of requests, and the beats beside it.
func session(ctx context.Context, o Options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := o.signed(ctx, "GET", "/v1/sentinel/stream", nil)
	if err != nil {
		return err
	}
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("reaching the hub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	fmt.Fprintf(o.Log, "connected to %s\n", o.Hub)
	go o.beats(ctx)

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var call hub.Request
		if err := json.Unmarshal([]byte(data), &call); err != nil {
			fmt.Fprintf(o.Log, "a request the sentinel could not read: %v\n", err)
			continue
		}
		go o.answer(ctx, call)
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("reading the hub's stream: %w", err)
	}
	return errors.New("the hub closed the stream")
}

func (o Options) answer(ctx context.Context, call hub.Request) {
	resp := o.Handle(ctx, call)
	resp.ID = call.ID
	if err := o.post(ctx, "/v1/sentinel/answer", resp); err != nil {
		fmt.Fprintf(o.Log, "sending the answer to %s: %v\n", call.Op, err)
	}
}

func (o Options) beats(ctx context.Context) {
	tick := time.NewTicker(hub.BeatEvery)
	defer tick.Stop()
	for {
		o.beat(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (o Options) beat(ctx context.Context) {
	b := hub.Beat{Version: o.Version}
	if o.Stats != nil {
		if s, err := o.Stats(ctx); err == nil {
			if body, err := json.Marshal(s); err == nil {
				b.Stats = body
			}
		}
	}
	if err := o.post(ctx, "/v1/sentinel/beat", b); err != nil && ctx.Err() == nil {
		fmt.Fprintf(o.Log, "sending a beat: %v\n", err)
	}
}

func (o Options) post(ctx context.Context, path string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encoding: %w", err)
	}
	req, err := o.signed(ctx, "POST", path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (o Options) signed(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, o.Hub+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	if err := auth.Sign(req, o.Signer, body, o.Now()); err != nil {
		return nil, err
	}
	return req, nil
}
