package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/sessions"
)

type followBackend struct {
	*fakeBackend
	frames []sessions.Frame
	err    error
	asked  string
}

func (f *followBackend) Follow(_ context.Context, workspace, session string, send func(sessions.Frame) error) error {
	f.asked = workspace + "/" + session
	for _, fr := range f.frames {
		if err := send(fr); err != nil {
			return err
		}
	}
	return f.err
}

func TestAStreamSendsTheScreenThenTheOutputThenItsEnd(t *testing.T) {
	b := &followBackend{fakeBackend: &fakeBackend{}, frames: []sessions.Frame{
		{Kind: sessions.FrameScreen, Data: []byte("\x1b[H$ "), Width: 80, Height: 24},
		{Kind: sessions.FrameOutput, Data: []byte("ls\r\n")},
	}}
	h := Handler(b, Options{Clients: OneToken(token)})
	req := httptest.NewRequest("GET", "/v1/workspaces/alice/sessions/checkout/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	want := "event: screen\ndata: {\"data\":\"G1tIJCA=\",\"height\":24,\"width\":80}\n\n" +
		"event: output\ndata: {\"data\":\"bHMNCg==\"}\n\n" +
		"event: end\ndata: {}\n\n"
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" || rec.Body.String() != want {
		t.Fatalf("got %d %q:\n%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if b.asked != "alice/checkout" {
		t.Fatalf("followed %q", b.asked)
	}
}

func TestAStreamThatFailsBeforeItStartsAnswersAnError(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
		kind string
	}{
		{sessions.ErrNotFound, http.StatusNotFound, "session-not-found"},
		{sessions.ErrNoStream, http.StatusNotImplemented, "no-stream"},
	} {
		h := Handler(&followBackend{fakeBackend: &fakeBackend{}, err: c.err}, Options{Clients: OneToken(token)})
		code, body := call(t, h, "GET", "/v1/workspaces/alice/sessions/checkout/stream", "", nil)
		if code != c.code || body["error"].(map[string]any)["kind"] != c.kind {
			t.Fatalf("%v: got %d %v", c.err, code, body)
		}
	}
	code, body := call(t, Handler(&fakeBackend{}, Options{Clients: OneToken(token)}), "GET", "/v1/workspaces/alice/sessions/checkout/stream", "", nil)
	if code != http.StatusNotImplemented || body["error"].(map[string]any)["kind"] != "no-stream" {
		t.Fatalf("a backend that cannot stream: %d %v", code, body)
	}
}

func TestAStreamThatBreaksOffSaysWhyInItsEnd(t *testing.T) {
	b := &followBackend{fakeBackend: &fakeBackend{}, frames: []sessions.Frame{{Kind: sessions.FrameScreen, Data: []byte("x")}},
		err: sessions.ErrTmuxMissing}
	h := Handler(b, Options{Clients: OneToken(token)})
	req := httptest.NewRequest("GET", "/v1/workspaces/alice/sessions/checkout/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.HasSuffix(rec.Body.String(), "event: end\ndata: {\"error\":\""+sessions.ErrTmuxMissing.Error()+"\"}\n\n") {
		t.Fatalf("got %s", rec.Body.String())
	}
}

func TestHealthListsStreamingOnlyForABackendThatStreams(t *testing.T) {
	_, body := call(t, Handler(&followBackend{fakeBackend: &fakeBackend{}}, Options{Clients: OneToken(token)}), "GET", "/v1/health", "", nil)
	if !strings.Contains(strings.Join(anyStrings(body["capabilities"]), " "), CapSessionsStream) {
		t.Fatalf("got %v", body)
	}
	_, body = call(t, Handler(&fakeBackend{}, Options{Clients: OneToken(token)}), "GET", "/v1/health", "", nil)
	if strings.Contains(strings.Join(anyStrings(body["capabilities"]), " "), CapSessionsStream) {
		t.Fatalf("got %v", body)
	}
}

func anyStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
