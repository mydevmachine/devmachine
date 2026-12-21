package hub

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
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

// answering attaches a sentinel that answers every request with its own
// name, and returns the requests it saw.
func answering(t *testing.T, r *Registry, id Sentinel) *[]Request {
	t.Helper()
	l := r.AttachSentinel(id)
	t.Cleanup(func() { r.Detach(l) })
	var seen []Request
	var mu sync.Mutex
	go func() {
		for {
			select {
			case <-l.Done():
				return
			case req := <-l.Requests():
				mu.Lock()
				seen = append(seen, req)
				mu.Unlock()
				_ = r.Answer(id.Name, Response{ID: req.ID, OK: true, Result: json.RawMessage(strconv.Quote(id.Name))})
			}
		}
	}()
	return &seen
}

func callWho(t *testing.T, r *Registry, workspace string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	resp, err := r.Call(ctx, "main", Request{Op: "run", Workspace: workspace})
	if err != nil {
		return "", err
	}
	var who string
	_ = json.Unmarshal(resp.Result, &who)
	return who, nil
}

func TestAWorkspaceRequestGoesToItsOwnSentinelAndTheRestToTheMachines(t *testing.T) {
	r := testRegistry(t)
	answering(t, r, Sentinel{Name: "main.web", Machine: "main", Workspace: "web"})
	if who, err := callWho(t, r, ""); err == nil {
		t.Fatalf("a request for the machine went to web's sentinel, %q", who)
	}
	if who, err := callWho(t, r, "web"); err != nil || who != "main.web" {
		t.Fatalf("web's request: %q %v", who, err)
	}
	if _, err := callWho(t, r, "api"); err == nil || !strings.Contains(err.Error(), "api") {
		t.Fatalf("another workspace went to web's sentinel: %v", err)
	}
	answering(t, r, Sentinel{Name: "main", Machine: "main"})
	for workspace, want := range map[string]string{"web": "main.web", "api": "main", "": "main"} {
		if who, err := callWho(t, r, workspace); err != nil || who != want {
			t.Fatalf("%q went to %q (%v), not %q", workspace, who, err, want)
		}
	}
	if !r.Online("main") || !r.Serves("main", "api") {
		t.Fatal("the machine is not online")
	}
}

func TestOnlyTheSentinelARequestWentToMayAnswerItOrTakeItsInput(t *testing.T) {
	r := testRegistry(t)
	web := r.AttachSentinel(Sentinel{Name: "main.web", Machine: "main", Workspace: "web"})
	defer r.Detach(web)
	api := r.AttachSentinel(Sentinel{Name: "main.api", Machine: "main", Workspace: "api"})
	id, withdraw, err := r.OfferFor("main", "web", strings.NewReader("secret"))
	if err != nil {
		t.Fatal(err)
	}
	defer withdraw()
	if _, ok := r.TakeInput("main.api", id); ok {
		t.Fatal("api's sentinel took web's input")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := r.Call(ctx, "main", Request{Op: "run", Workspace: "web"})
		done <- err
	}()
	req := <-web.Requests()
	if err := r.Answer("main.api", Response{ID: req.ID, OK: true}); err == nil {
		t.Fatal("api's sentinel answered web's request")
	}
	_ = r.Answer("main.web", Response{ID: req.ID, OK: true})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r.Detach(api)
	if !r.Online("main") {
		t.Fatal("the machine went offline while web's sentinel is connected")
	}
}

func TestOnlyTheMachinesSentinelSetsItsFiguresAndASilentOneDoesNotHideTheOthers(t *testing.T) {
	r := testRegistry(t)
	clock := time.Unix(1_800_000_000, 0)
	r.now = func() time.Time { return clock }
	whole := r.AttachSentinel(Sentinel{Name: "main", Machine: "main"})
	defer r.Detach(whole)
	web := r.AttachSentinel(Sentinel{Name: "main.web", Machine: "main", Workspace: "web"})
	defer r.Detach(web)
	r.Beat("main", "1.0.0", json.RawMessage(`{"load":1}`))
	r.Beat("main.web", "2.0.0", json.RawMessage(`{"load":9}`))
	if s, _ := r.State("main"); s.Version != "1.0.0" || string(s.Stats) != `{"load":1}` {
		t.Fatalf("web's beat replaced the machine's figures: %+v", s)
	}
	r.Beat("ghost", "1.0.0", nil)
	if _, ok := r.State("ghost"); ok {
		t.Fatal("a beat from no open link made up a machine")
	}
	clock = clock.Add(OfflineAfter / 2)
	r.Beat("main.web", "2.0.0", nil)
	clock = clock.Add(OfflineAfter/2 + time.Second)
	r.Sweep()
	if r.Serves("main", "") {
		t.Fatal("the silent machine sentinel still takes the machine's requests")
	}
	if !r.Online("main") || !r.Serves("main", "web") {
		t.Fatal("web's live sentinel went offline with the silent one")
	}
}

func TestAWorkspacesSentinelGivesTheMachinesFiguresOnlyWhenTheMachineHasNoneOfItsOwn(t *testing.T) {
	r := testRegistry(t)
	web := r.AttachSentinel(Sentinel{Name: "main.web", Machine: "main", Workspace: "web"})
	defer r.Detach(web)
	r.Beat("main.web", "2.0.0", json.RawMessage(`{"load":9}`))
	if s, _ := r.State("main"); string(s.Stats) != `{"load":9}` {
		t.Fatalf("a machine served by workspaces alone has no figures: %+v", s)
	}
	whole := r.AttachSentinel(Sentinel{Name: "main", Machine: "main"})
	defer r.Detach(whole)
	r.Beat("main", "1.0.0", json.RawMessage(`{"load":1}`))
	r.Beat("main.web", "2.0.0", json.RawMessage(`{"load":9}`))
	if s, _ := r.State("main"); string(s.Stats) != `{"load":1}` {
		t.Fatalf("web's figures replaced the machine sentinel's: %+v", s)
	}
}

func TestAReadingPublishesItselfAndThePortsThatOpenedOrClosed(t *testing.T) {
	broker := NewBroker()
	events, stop := broker.Subscribe()
	defer stop()
	r := NewRegistry(broker)
	l := r.Attach("main")
	defer r.Detach(l)
	beat := func(machine string) {
		if err := r.ReadBeat(strings.NewReader(`{"version":"1","machine":`+machine+`}`), "main"); err != nil {
			t.Fatal(err)
		}
	}
	beat(`{"load":{"load1":0.1},"ports":[{"port":22,"owner":"root"}]}`)
	beat(`{"load":{"load1":0.1},"ports":[{"port":22,"owner":"root"}]}`)
	beat(`{"load":{"load1":0.2},"ports":[{"port":3000,"owner":"alice"}]}`)
	var got []string
	deadline := time.After(time.Second)
	for len(got) < 5 {
		select {
		case e := <-events:
			switch d := e.Data.(type) {
			case PortEvent:
				got = append(got, fmt.Sprintf("%s %d %s", d.Change, d.Port, *d.Owner))
			case MachineStatsEvent:
				got = append(got, e.Type)
			default:
				got = append(got, e.Type)
			}
		case <-deadline:
			t.Fatalf("events so far: %v", got)
		}
	}
	if strings.Join(got, ",") != "machine,machine_stats,machine_stats,closed 22 root,opened 3000 alice" {
		t.Fatalf("events = %v", got)
	}
}

func TestReadingsAndPortsReachOnlyAClientThatAsksForThem(t *testing.T) {
	r := testRegistry(t)
	l := r.Attach("main")
	defer r.Detach(l)
	_ = r.ReadBeat(strings.NewReader(`{"version":"1","machine":{"ports":[{"port":22,"owner":null}]}}`), "main")
	read := func(query string) string {
		srv := httptest.NewServer(http.HandlerFunc(r.ServeEvents))
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+query, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		go func() {
			time.Sleep(200 * time.Millisecond)
			_ = r.ReadBeat(strings.NewReader(`{"version":"1","machine":{"ports":[]}}`), "main")
			time.Sleep(200 * time.Millisecond)
			cancel()
		}()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	if plain := read("/events"); strings.Contains(plain, "machine_stats") || strings.Contains(plain, "event: port") {
		t.Fatalf("a client that asked for nothing got readings: %s", plain)
	}
	asked := read("/events?machine_stats=1&ports=1")
	if !strings.Contains(asked, "event: machine_stats") {
		t.Fatalf("no reading: %s", asked)
	}
	_ = r.ReadBeat(strings.NewReader(`{"version":"1","machine":{"ports":[{"port":22,"owner":null}]}}`), "main")
	if again := read("/events?ports=1"); !strings.Contains(again, `"change":"closed"`) {
		t.Fatalf("no port event: %s", again)
	}
}

func TestTwoWorkspacesSentinelsNeverTakeTurnsAsTheMachinesReading(t *testing.T) {
	broker := NewBroker()
	events, stop := broker.Subscribe()
	defer stop()
	r := NewRegistry(broker)
	api := r.AttachSentinel(Sentinel{Name: "main.api", Machine: "main", Workspace: "api"})
	defer r.Detach(api)
	web := r.AttachSentinel(Sentinel{Name: "main.web", Machine: "main", Workspace: "web"})
	defer r.Detach(web)
	for range 3 {
		_ = r.ReadBeat(strings.NewReader(`{"version":"1","machine":{"ports":[{"port":22,"owner":"api"}]}}`), "main.api")
		_ = r.ReadBeat(strings.NewReader(`{"version":"1","machine":{"ports":[{"port":3000,"owner":"web"}]}}`), "main.web")
	}
	if s, _ := r.State("main"); !strings.Contains(string(s.Machine), `"api"`) {
		t.Fatalf("the reading came from web's sentinel: %s", s.Machine)
	}
	for {
		select {
		case e := <-events:
			if e.Type == EventPort {
				t.Fatalf("a port event from two views taking turns: %+v", e.Data)
			}
		default:
			return
		}
	}
}

func TestAPortThatChangesOwnerClosesForTheOldOneFirst(t *testing.T) {
	alice := "alice"
	s := &MachineState{}
	s.portChanges("main", json.RawMessage(`{"ports":[{"port":3000,"owner":"bob"}]}`))
	got := s.portChanges("main", json.RawMessage(`{"ports":[{"port":3000,"owner":"alice"}]}`))
	if len(got) != 2 || got[0].Change != "closed" || *got[0].Owner != "bob" || got[1].Change != "opened" || *got[1].Owner != alice {
		t.Fatalf("got %+v", got)
	}
}

func TestAMachineBackFromOfflineStartsFromItsNextReading(t *testing.T) {
	r := testRegistry(t)
	l := r.Attach("main")
	_ = r.ReadBeat(strings.NewReader(`{"version":"1","machine":{"ports":[{"port":22,"owner":null}]}}`), "main")
	r.Detach(l)
	if s, _ := r.State("main"); s.Machine != nil {
		t.Fatalf("an offline machine kept its reading: %s", s.Machine)
	}
	broker := r.broker
	events, stop := broker.Subscribe()
	defer stop()
	l = r.Attach("main")
	defer r.Detach(l)
	_ = r.ReadBeat(strings.NewReader(`{"version":"1","machine":{"ports":[]}}`), "main")
	for {
		select {
		case e := <-events:
			if e.Type == EventPort {
				t.Fatalf("ports from before the outage were closed: %+v", e.Data)
			}
		default:
			return
		}
	}
}

func TestAWorkspacesSentinelsRepositoriesCountOnlyWithoutTheMachinesOwn(t *testing.T) {
	broker := NewBroker()
	events, stop := broker.Subscribe()
	defer stop()
	r := NewRegistry(broker)
	web := r.AttachSentinel(Sentinel{Name: "main.web", Machine: "main", Workspace: "web"})
	defer r.Detach(web)
	beat := func(who string) {
		_ = r.ReadBeat(strings.NewReader(`{"version":"1","git":[{"path":"/home/web/app","owner":"web","changed":["head"]}]}`), who)
	}
	beat("main.web")
	whole := r.Attach("main")
	beat("main.web")
	beat("main")
	r.Detach(whole)
	var got []string
	for {
		select {
		case e := <-events:
			if g, ok := e.Data.(GitEvent); ok {
				got = append(got, g.Workspace)
			}
			continue
		default:
		}
		break
	}
	if strings.Join(got, ",") != "web," {
		t.Fatalf("git events from %q", got)
	}
}

func TestAWorkspacesSentinelSpeaksOnlyForItsWorkspaceAboutRepositories(t *testing.T) {
	got := gitEvents("main", "web", []GitChange{
		{Path: "/home/web/app", Owner: "api", Changed: []string{"head", "head", "rm -rf"}},
		{Path: "relative", Changed: []string{"head"}},
		{Path: "/home/web/x", Changed: []string{"nothing"}},
	})
	if len(got) != 1 || got[0].Owner != "" || got[0].Workspace != "web" || strings.Join(got[0].Changed, ",") != "head" {
		t.Fatalf("got %+v", got)
	}
	if own := gitEvents("main", "", []GitChange{{Path: "/home/web/app", Owner: "web", Changed: []string{"refs"}}}); own[0].Owner != "web" {
		t.Fatalf("the machine's sentinel lost the owner: %+v", own)
	}
}

type flushProbe struct {
	*httptest.ResponseRecorder
	onFlush func()
}

func (f flushProbe) Flush() {
	f.onFlush()
	f.ResponseRecorder.Flush()
}

func TestASentinelsFirstBeatIsTakenOnceItLearnsItIsConnected(t *testing.T) {
	r := NewRegistry(NewBroker())
	ctx, cancel := context.WithCancel(context.Background())
	took := make(chan bool, 1)
	w := flushProbe{ResponseRecorder: httptest.NewRecorder(), onFlush: func() {
		select {
		case took <- func() bool {
			_ = r.ReadBeat(strings.NewReader(`{"capabilities":["x"]}`), "server")
			listed, has := r.Capable("server", "x")
			return listed && has
		}():
		default:
		}
		cancel()
	}}
	req := httptest.NewRequest(http.MethodGet, "/stream", nil).WithContext(ctx)
	r.ServeStream(w, req, "server")
	select {
	case ok := <-took:
		if !ok {
			t.Fatal("the beat sent as the stream opened found no link and was dropped")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream never told the sentinel it was connected")
	}
}

func TestARecoveryKeyUseReachesOnlyAClientThatAsksForIt(t *testing.T) {
	r := testRegistry(t)
	read := func(query string) string {
		srv := httptest.NewServer(http.HandlerFunc(r.ServeEvents))
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+query, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		go func() {
			time.Sleep(200 * time.Millisecond)
			r.broker.Publish(Event{Type: EventRecovery, Data: map[string]any{"seq": 4, "op": "remove", "device": "laptop"}})
			time.Sleep(200 * time.Millisecond)
			cancel()
		}()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	if plain := read("/events"); strings.Contains(plain, "recovery") {
		t.Fatalf("a client that did not ask got a recovery event: %s", plain)
	}
	if asked := read("/events?recovery=1"); !strings.Contains(asked, "event: recovery") || !strings.Contains(asked, `"device":"laptop"`) {
		t.Fatalf("no recovery event: %s", asked)
	}
}
