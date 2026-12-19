package hub

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func streamServer(t *testing.T, r *Registry, machine string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/stream":
			r.ServeStream(w, req, machine)
		case "/answer":
			if err := r.ReadAnswer(req.Body, machine); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
			}
		case "/events":
			r.ServeEvents(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// openStream connects like a sentinel and returns the requests it reads.
func openStream(t *testing.T, ctx context.Context, url string) <-chan Request {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan Request, 4)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var env Envelope
				var r Request
				if json.Unmarshal([]byte(data), &env) == nil && json.Unmarshal(env.Request, &r) == nil {
					out <- r
				}
			}
		}
		close(out)
	}()
	return out
}

// testRegistry is a registry with a key to sign its requests, as `hub serve` gives it.
func testRegistry(t *testing.T) *Registry {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRegistry(NewBroker())
	r.SetSigner(s)
	return r
}

func waitOnline(t *testing.T, r *Registry, machine string, want bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for r.Online(machine) != want {
		if time.Now().After(deadline) {
			t.Fatalf("%s online = %v; want %v", machine, !want, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestACallReachesTheSentinelAndItsAnswerComesBack(t *testing.T) {
	r := testRegistry(t)
	srv := streamServer(t, r, "server")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := openStream(t, ctx, srv.URL)
	waitOnline(t, r, "server", true)

	go func() {
		got := <-requests
		body, _ := json.Marshal(Response{ID: got.ID, OK: true, Result: json.RawMessage(`{"op":"` + got.Op + `"}`)})
		resp, err := http.Post(srv.URL+"/answer", "application/json", strings.NewReader(string(body)))
		if err == nil {
			resp.Body.Close()
		}
	}()
	resp, err := r.Call(ctx, "server", Request{Op: "stats"})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.OK || string(resp.Result) != `{"op":"stats"}` {
		t.Fatalf("Call() = %+v", resp)
	}
}

func TestACallToAMachineWithoutASentinelIsOffline(t *testing.T) {
	r := testRegistry(t)
	if _, err := r.Call(context.Background(), "server", Request{Op: "stats"}); !errors.Is(err, ErrOffline) {
		t.Fatalf("Call() = %v; want ErrOffline", err)
	}
}

func TestACallUnansweredEndsWithItsContext(t *testing.T) {
	r := testRegistry(t)
	srv := streamServer(t, r, "server")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	openStream(t, ctx, srv.URL)
	waitOnline(t, r, "server", true)
	short, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	if _, err := r.Call(short, "server", Request{Op: "stats"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Call() = %v; want a deadline", err)
	}
}

func TestAStreamThatClosesTakesTheMachineOfflineAndWakesItsCalls(t *testing.T) {
	r := testRegistry(t)
	srv := streamServer(t, r, "server")
	ctx, cancel := context.WithCancel(context.Background())
	openStream(t, ctx, srv.URL)
	waitOnline(t, r, "server", true)
	done := make(chan error, 1)
	go func() {
		_, err := r.Call(context.Background(), "server", Request{Op: "stats"})
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	waitOnline(t, r, "server", false)
	select {
	case err := <-done:
		if !errors.Is(err, ErrOffline) {
			t.Fatalf("Call() = %v; want ErrOffline", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the waiting call was never woken")
	}
}

func TestASentinelCannotAnswerAnotherMachinesRequest(t *testing.T) {
	r := testRegistry(t)
	r.pending["abc"] = pendingCall{machine: "server", answer: make(chan Response, 1)}
	if err := r.Answer("other", Response{ID: "abc", OK: true}); !errors.Is(err, ErrNoCall) {
		t.Fatalf("Answer() = %v; want ErrNoCall", err)
	}
}

func TestASilentSentinelIsSweptOfflineAndEveryChangeIsAnEvent(t *testing.T) {
	broker := NewBroker()
	events, stop := broker.Subscribe()
	defer stop()
	r := NewRegistry(broker)
	clock := time.Unix(1_800_000_000, 0)
	r.now = func() time.Time { return clock }

	l := r.Attach("server")
	r.Beat("server", "1.2.3", json.RawMessage(`{"load":1}`))
	clock = clock.Add(OfflineAfter + time.Second)
	r.Sweep()
	if r.Online("server") {
		t.Fatal("a silent sentinel stayed online")
	}
	var kinds []string
	for len(kinds) < 3 {
		select {
		case e := <-events:
			kinds = append(kinds, e.Type)
		case <-time.After(time.Second):
			t.Fatalf("events so far: %v", kinds)
		}
	}
	if strings.Join(kinds, ",") != "machine,stats,machine" {
		t.Fatalf("events = %v; want online, stats, offline", kinds)
	}
	s, _ := r.State("server")
	if s.Version != "1.2.3" || string(s.Stats) != `{"load":1}` {
		t.Fatalf("State() = %+v", s)
	}
	r.Beat("server", "1.2.3", nil)
	if !r.Online("server") {
		t.Fatal("a beat on an open link did not bring the machine back")
	}
	r.Detach(l)
}

func TestEventsStartWithTheCurrentState(t *testing.T) {
	r := testRegistry(t)
	r.Attach("server")
	srv := streamServer(t, r, "server")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Scan()
	if sc.Text() != "event: machine" {
		t.Fatalf("first line %q", sc.Text())
	}
	sc.Scan()
	if !strings.Contains(sc.Text(), `"name":"server"`) || !strings.Contains(sc.Text(), `"online":true`) {
		t.Fatalf("first event %q", sc.Text())
	}
}

func TestAHubWithoutAKeyRefusesToSendRatherThanSendUnsigned(t *testing.T) {
	r := NewRegistry(NewBroker())
	srv := streamServer(t, r, "server")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	openStream(t, ctx, srv.URL)
	waitOnline(t, r, "server", true)
	resp, err := r.Call(ctx, "server", Request{Op: "stats"})
	if err != nil || resp.OK || resp.Kind != "hub-error" {
		t.Fatalf("Call() = %+v, %v", resp, err)
	}
}

func TestACallStuckOnAFullLinkEndsWhenTheLinkCloses(t *testing.T) {
	r := testRegistry(t)
	l := r.Attach("server")
	errs := make(chan error, 32)
	for range 20 {
		go func() {
			_, err := r.Call(context.Background(), "server", Request{Op: "stats"})
			errs <- err
		}()
	}
	time.Sleep(50 * time.Millisecond)
	r.Detach(l)
	for range 20 {
		select {
		case err := <-errs:
			if !errors.Is(err, ErrOffline) {
				t.Fatalf("Call() = %v; want ErrOffline", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("a call with no deadline hung after its link closed")
		}
	}
}

func TestAnOfferIsTakenOnceAndOnlyByItsOwnMachine(t *testing.T) {
	reg := NewRegistry(NewBroker())
	id, withdraw, err := reg.Offer("server", strings.NewReader("a file"))
	if err != nil {
		t.Fatal(err)
	}
	defer withdraw()
	if _, ok := reg.TakeInput("laptop", id); ok {
		t.Fatal("another machine took the offer")
	}
	body, ok := reg.TakeInput("server", id)
	if !ok {
		t.Fatal("its own machine could not take the offer")
	}
	if b, _ := io.ReadAll(body); string(b) != "a file" {
		t.Fatalf("read %q", b)
	}
	if _, ok := reg.TakeInput("server", id); ok {
		t.Fatal("the offer was taken twice")
	}
	other, withdrawOther, _ := reg.Offer("server", strings.NewReader("x"))
	withdrawOther()
	if _, ok := reg.TakeInput("server", other); ok {
		t.Fatal("a withdrawn offer was taken")
	}
}

func TestAnInputIsNotReadPastTheRequestThatOwnsIt(t *testing.T) {
	reg := NewRegistry(NewBroker())
	id, withdraw, err := reg.Offer("server", strings.NewReader("a file"))
	if err != nil {
		t.Fatal(err)
	}
	body, ok := reg.TakeInput("server", id)
	if !ok {
		t.Fatal("not taken")
	}
	withdraw()
	if n, err := body.Read(make([]byte, 8)); n != 0 || err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("read %d bytes after the request ended (%v)", n, err)
	}
}
