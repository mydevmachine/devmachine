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
	"net/url"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"golang.org/x/crypto/ssh"
)

// Backoff bounds the wait between two attempts to reach the hub.
var (
	BackoffFirst   = time.Second
	BackoffLongest = 30 * time.Second
)

// Options is how a sentinel reaches its hub and what it answers with.
type Options struct {
	// Hub is the hub's base URL, such as http://100.64.0.1:7433.
	Hub    string
	Signer ssh.Signer
	// HubKey is the hub's public key: a request it did not sign is never run.
	HubKey ssh.PublicKey
	// Machine is the machine this sentinel answers for, as the hub names it:
	// a request for any other machine is refused.
	Machine string
	Version string
	Handle  func(context.Context, hub.Request) hub.Response
	// Stats is what each beat carries; nil sends beats without figures.
	Stats func(context.Context) (any, error)
	// Verifies, when it answers true, tells the hub this sentinel checks the
	// asking device, so the hub sends it typed operations with their origin.
	Verifies func() bool
	// Watch, when set, is the machine's latest reading in the devmachine-app
	// shape: each beat carries it, and a change sends a beat at once, at
	// most one every MinBetween.
	Watch *Watch
	HTTP  *http.Client
	Log   io.Writer
	Now   func() time.Time
}

// MaxLine is the longest request line a sentinel reads. The hub accepts
// bodies of at most 1 MiB, which JSON escaping can grow several times.
const MaxLine = 16 << 20

// Run keeps the sentinel connected until ctx ends, reconnecting with a
// growing wait when the hub cannot be reached.
func Run(ctx context.Context, o Options) error {
	if o.HubKey == nil {
		return errors.New("the sentinel needs the hub's public key, to run only what the hub signed")
	}
	if o.Machine == "" {
		return errors.New("the sentinel needs the name of the machine it answers for")
	}
	seen := &auth.ReplayGuard{}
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
	wait := BackoffFirst
	for {
		started := o.Now()
		err := session(ctx, o, seen)
		if ctx.Err() != nil {
			return nil
		}
		if o.Now().Sub(started) > BackoffLongest {
			wait = BackoffFirst
		}
		fmt.Fprintf(o.Log, "the hub connection ended: %v; trying again in %s\n", err, wait)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = min(wait*2, BackoffLongest)
	}
}

// session is one connection: the stream of requests, and the beats beside it.
func session(ctx context.Context, o Options, seen *auth.ReplayGuard) error {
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

	rd := bufio.NewReaderSize(resp.Body, 64*1024)
	for {
		line, err := readLine(rd)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("the hub closed the stream")
			}
			return fmt.Errorf("reading the hub's stream: %w", err)
		}
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		call, err := o.open([]byte(data), seen)
		if err != nil {
			fmt.Fprintf(o.Log, "refused a request: %v\n", err)
			continue
		}
		go o.answer(ctx, call)
	}
}

// readLine reads one line, refusing one longer than MaxLine.
func readLine(rd *bufio.Reader) (string, error) {
	var buf []byte
	for {
		chunk, err := rd.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > MaxLine {
			return "", fmt.Errorf("a line longer than %d bytes", MaxLine)
		}
		switch {
		case err == nil:
			return strings.TrimRight(string(buf), "\r\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return "", err
		}
	}
}

// open checks one stream line: signed by the hub, meant for this machine,
// recent, and not seen before. Only then is it run.
func (o Options) open(line []byte, seen *auth.ReplayGuard) (hub.Request, error) {
	var env hub.Envelope
	if err := json.Unmarshal(line, &env); err != nil {
		return hub.Request{}, fmt.Errorf("unreadable: %w", err)
	}
	if err := auth.VerifyBytes(o.HubKey, env.Request, env.Signature); err != nil {
		return hub.Request{}, errors.New("not signed by the hub's key")
	}
	var call hub.Request
	if err := json.Unmarshal(env.Request, &call); err != nil {
		return hub.Request{}, fmt.Errorf("unreadable: %w", err)
	}
	if call.Machine != o.Machine {
		return hub.Request{}, fmt.Errorf("meant for %q, not %q", call.Machine, o.Machine)
	}
	now := o.Now()
	if skew := now.Sub(time.Unix(call.Time, 0)); skew > auth.MaxSkew || skew < -auth.MaxSkew {
		return hub.Request{}, auth.ErrStale
	}
	if call.ID == "" || !seen.Fresh(call.ID, now) {
		return hub.Request{}, auth.ErrReplayed
	}
	return call, nil
}

func (o Options) answer(ctx context.Context, call hub.Request) {
	resp := o.Handle(WithOutput(WithInput(ctx, o.input), o.output), call)
	resp.ID = call.ID
	if err := o.post(ctx, "/v1/sentinel/answer", resp); err != nil {
		fmt.Fprintf(o.Log, "sending the answer to %s: %v\n", call.Op, err)
	}
}

// output posts frames to this sentinel's hub under the id a request named.
func (o Options) output(ctx context.Context, id string, frames []sessions.Frame) error {
	if frames == nil {
		frames = []sessions.Frame{}
	}
	body, err := json.Marshal(map[string]any{"frames": frames})
	if err != nil {
		return fmt.Errorf("encoding: %w", err)
	}
	req, err := o.signed(ctx, "POST", "/v1/sentinel/output/"+url.PathEscape(id), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusGone:
		return hub.ErrOutputGone
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(msg)))
}

// input reads, from this sentinel's hub, what it holds for a request.
func (o Options) input(ctx context.Context, id string) (io.ReadCloser, error) {
	req, err := o.signed(ctx, "GET", "/v1/sentinel/input/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reading the input from the hub: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("reading the input from the hub: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return resp.Body, nil
}

func (o Options) beats(ctx context.Context) {
	tick := time.NewTicker(hub.BeatEvery)
	defer tick.Stop()
	var changed <-chan struct{}
	if o.Watch != nil {
		ch, stop := o.Watch.subscribe()
		defer stop()
		changed = ch
	}
	var sent uint64
	if o.Watch != nil {
		sent = o.Watch.sentTo(o.Hub)
	}
	sent = o.beat(ctx, true, sent)
	last := o.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			sent = o.beat(ctx, true, sent)
			last = o.Now()
		case <-changed:
			if wait := MinBetween - o.Now().Sub(last); wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
			sent = o.beat(ctx, false, sent)
			last = o.Now()
		}
	}
}

// beat posts a beat; full adds the figures read for it, which a beat for a
// change leaves out, the hub keeping the last ones. It carries the
// repository changes after the one numbered sent, and returns the number of
// the last one the hub took.
func (o Options) beat(ctx context.Context, full bool, sent uint64) uint64 {
	b := hub.Beat{Version: o.Version, Verifies: o.Verifies != nil && o.Verifies(), Capabilities: Capabilities}
	next := sent
	if o.Watch != nil {
		b.Capabilities = append(append([]string{}, Capabilities...), CapEventsStats, CapEventsPorts)
		b.Machine = o.Watch.Latest()
		if o.Watch.Git {
			b.Capabilities = append(b.Capabilities, CapEventsGit)
			b.Git, next = o.Watch.gitSince(sent)
		}
	}
	if full && o.Stats != nil {
		if s, err := o.Stats(ctx); err == nil {
			if body, err := json.Marshal(s); err == nil {
				b.Stats = body
			}
		}
	}
	if err := o.post(ctx, "/v1/sentinel/beat", b); err != nil {
		if ctx.Err() == nil {
			fmt.Fprintf(o.Log, "sending a beat: %v\n", err)
		}
		return sent
	}
	if o.Watch != nil && next != sent {
		o.Watch.markSent(o.Hub, next)
	}
	return next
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
