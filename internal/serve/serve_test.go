package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	hubpkg "github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/mydevmachine/devmachine/internal/upload"
)

const token = "0123456789abcdef0123456789abcdef"

type fakeBackend struct {
	err      error
	created  sessions.CreateRequest
	sentText string
	submit   bool
	lines    int
	asked    []string
	killed   string
	keys     []string
	ran      string
	deadline time.Time
	file     sessions.File
	saved    string
}

func (f *fakeBackend) Machines(context.Context) (any, error)   { return []string{"main"}, f.err }
func (f *fakeBackend) Workspaces(context.Context) (any, error) { return []string{"alice"}, f.err }
func (f *fakeBackend) Sessions(_ context.Context, ws []string) (any, error) {
	f.asked = ws
	return []string{}, f.err
}
func (f *fakeBackend) Stats(_ context.Context, m string) (any, error) {
	return map[string]any{"machine": m}, f.err
}
func (f *fakeBackend) CreateSession(_ context.Context, _ string, r sessions.CreateRequest) error {
	f.created = r
	return f.err
}
func (f *fakeBackend) Send(_ context.Context, _, _, text string, submit bool) error {
	f.sentText, f.submit = text, submit
	return f.err
}
func (f *fakeBackend) Screen(_ context.Context, _, _ string, lines int) (string, error) {
	f.lines = lines
	return "$ ls", f.err
}
func (f *fakeBackend) Keys(_ context.Context, _, _ string, keys []string) error {
	f.keys = keys
	return f.err
}
func (f *fakeBackend) Exec(ctx context.Context, _, command string) (sessions.ExecResult, error) {
	f.ran = command
	f.deadline, _ = ctx.Deadline()
	return sessions.ExecResult{Output: "ok\n", ExitCode: 2}, f.err
}
func (f *fakeBackend) SaveFile(ctx context.Context, ws string, file sessions.File) (string, error) {
	body, err := io.ReadAll(file.Body)
	if err != nil {
		return "", err
	}
	f.file, f.saved = file, string(body)
	f.deadline, _ = ctx.Deadline()
	return "/home/" + ws + "/up/" + file.Name, f.err
}
func (f *fakeBackend) Kill(_ context.Context, ws, name string) error {
	f.killed = ws + "/" + name
	return f.err
}

func call(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s %s answered no JSON: %q", method, path, rec.Body.String())
	}
	return rec.Code, got
}

func kind(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	k, _ := e["kind"].(string)
	return k
}

func TestNoTokenOrAWrongOneIsRefused(t *testing.T) {
	h := Handler(&fakeBackend{}, Options{Clients: OneToken(token)})
	for _, auth := range []string{"", "Bearer nope", token, "Basic " + token} {
		code, body := call(t, h, "GET", "/v1/machines", "", map[string]string{"Authorization": auth})
		if code != http.StatusUnauthorized || kind(body) != "unauthorized" {
			t.Fatalf("%q: got %d %v", auth, code, body)
		}
	}
}

func TestEvenHealthNeedsTheToken(t *testing.T) {
	h := Handler(&fakeBackend{}, Options{Clients: OneToken(token), Version: "1.2.3"})
	if code, _ := call(t, h, "GET", "/v1/health", "", map[string]string{"Authorization": ""}); code != http.StatusUnauthorized {
		t.Fatalf("got %d", code)
	}
	code, body := call(t, h, "GET", "/v1/health", "", nil)
	if code != http.StatusOK || body["version"] != "1.2.3" {
		t.Fatalf("got %d %v", code, body)
	}
}

func TestHealthListsWhatThisServerCanDo(t *testing.T) {
	plain := Handler(&fakeBackend{}, Options{Clients: OneToken(token)})
	_, body := call(t, plain, "GET", "/v1/health", "", nil)
	if fmt.Sprint(body["capabilities"]) != "[files]" {
		t.Fatalf("remote serve lists %v", body["capabilities"])
	}
	hub := Handler(&fakeBackend{}, Options{Clients: OneToken(token), Devices: func() (auth.File, error) { return auth.File{}, nil },
		Hub: hubpkg.NewRegistry(hubpkg.NewBroker())})
	_, body = call(t, hub, "GET", "/v1/health", "", nil)
	if fmt.Sprint(body["capabilities"]) != "[files signatures sentinels events events.stats events.ports events.git]" {
		t.Fatalf("a hub lists %v", body["capabilities"])
	}
}

func TestOnlyTheAllowedTailnetLoginsAreAnswered(t *testing.T) {
	h := Handler(&fakeBackend{}, Options{Clients: OneToken(token), Logins: []string{"alice@example.com"}})
	for login, want := range map[string]int{
		"":                  http.StatusForbidden,
		"bob@example.com":   http.StatusForbidden,
		"Alice@Example.com": http.StatusOK,
	} {
		code, _ := call(t, h, "GET", "/v1/machines", "", map[string]string{"Tailscale-User-Login": login})
		if code != want {
			t.Fatalf("%q: got %d, want %d", login, code, want)
		}
	}
}

func TestTheReadCallsAnswerUnderTheirOwnKey(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	for path, key := range map[string]string{
		"/v1/machines": "machines", "/v1/workspaces": "workspaces", "/v1/sessions?workspace=alice&workspace=bob": "workspaces",
	} {
		code, body := call(t, h, "GET", path, "", nil)
		if _, ok := body[key]; code != http.StatusOK || !ok {
			t.Fatalf("%s: got %d %v", path, code, body)
		}
	}
	if fmt.Sprint(b.asked) != "[alice bob]" {
		t.Fatalf("the workspace filter was lost: %v", b.asked)
	}
	code, body := call(t, h, "GET", "/v1/machines/main/stats", "", nil)
	if code != http.StatusOK || body["machine"] != "main" {
		t.Fatalf("got %d %v", code, body)
	}
}

func TestCreatingASessionPassesTheFolderAndCommand(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	code, body := call(t, h, "POST", "/v1/workspaces/alice/sessions",
		`{"name":"checkout","directory":"~/dev/acme-web","command":"claude"}`, nil)
	if code != http.StatusCreated || body["name"] != "checkout" || body["workspace"] != "alice" {
		t.Fatalf("got %d %v", code, body)
	}
	want := sessions.CreateRequest{Name: "checkout", Directory: "~/dev/acme-web", Command: "claude"}
	if b.created != want {
		t.Fatalf("got %+v", b.created)
	}
}

func TestInputSubmitsUnlessToldNotTo(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	if code, _ := call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input", `{"text":"go on"}`, nil); code != http.StatusOK {
		t.Fatalf("got %d", code)
	}
	if b.sentText != "go on" || !b.submit {
		t.Fatalf("got %q submit=%v", b.sentText, b.submit)
	}
	call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input", `{"text":"x","submit":false}`, nil)
	if b.submit {
		t.Fatal("Return was pressed against the request")
	}
}

func TestScreenReadsTheLinesAsked(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	code, body := call(t, h, "GET", "/v1/workspaces/alice/sessions/checkout/screen?lines=40", "", nil)
	if code != http.StatusOK || body["screen"] != "$ ls" || b.lines != 40 {
		t.Fatalf("got %d %v lines=%d", code, body, b.lines)
	}
	for _, bad := range []string{"0", "-3", "many"} {
		code, body := call(t, h, "GET", "/v1/workspaces/alice/sessions/checkout/screen?lines="+bad, "", nil)
		if code != http.StatusBadRequest || kind(body) != "bad-request" {
			t.Fatalf("%q: got %d %v", bad, code, body)
		}
	}
}

func TestANameThatIsNotPlainNeverReachesTheBackend(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	for _, c := range [][3]string{
		{"POST", "/v1/workspaces/alice/sessions", `{"name":"a b"}`},
		{"DELETE", "/v1/workspaces/alice/sessions/a.b", ""},
		{"GET", "/v1/workspaces/alice/sessions/a%20b/screen", ""},
		{"POST", "/v1/workspaces/alice/sessions/a;b/input", `{"text":"x"}`},
	} {
		code, body := call(t, h, c[0], c[1], c[2], nil)
		if code != http.StatusBadRequest || kind(body) != "bad-name" {
			t.Fatalf("%s %s: got %d %v", c[0], c[1], code, body)
		}
	}
	if b.killed != "" || b.sentText != "" || b.created.Name != "" {
		t.Fatalf("the backend was reached: %+v", b)
	}
}

func TestDeleteEndsTheSession(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	if code, _ := call(t, h, "DELETE", "/v1/workspaces/alice/sessions/checkout", "", nil); code != http.StatusOK {
		t.Fatalf("got %d", code)
	}
	if b.killed != "alice/checkout" {
		t.Fatalf("got %q", b.killed)
	}
}

func TestABodyThatIsNotTheCallsJSONIsRefused(t *testing.T) {
	h := Handler(&fakeBackend{}, Options{Clients: OneToken(token)})
	for _, body := range []string{"", "{", `{"name":"a","sudo":true}`} {
		code, got := call(t, h, "POST", "/v1/workspaces/alice/sessions", body, nil)
		if code != http.StatusBadRequest || kind(got) != "bad-request" {
			t.Fatalf("%q: got %d %v", body, code, got)
		}
	}
	big := `{"text":"` + strings.Repeat("a", maxBody+1) + `"}`
	if code, _ := call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input", big, nil); code != http.StatusBadRequest {
		t.Fatalf("a body over the limit got %d", code)
	}
}

func TestEachFailureHasItsOwnStatusAndKind(t *testing.T) {
	cases := []struct {
		err  error
		code int
		kind string
	}{
		{fmt.Errorf("workspace %q: %w", "carol", ErrUnknown), http.StatusNotFound, "not-configured"},
		{sessions.ErrNotFound, http.StatusNotFound, "session-not-found"},
		{sessions.ErrExists, http.StatusConflict, "session-exists"},
		{sessions.ErrBadName, http.StatusBadRequest, "bad-name"},
		{context.DeadlineExceeded, http.StatusGatewayTimeout, "timeout"},
		{errors.New("no address answered"), http.StatusBadGateway, "machine-error"},
	}
	for _, c := range cases {
		h := Handler(&fakeBackend{err: c.err}, Options{Clients: OneToken(token)})
		code, body := call(t, h, "DELETE", "/v1/workspaces/alice/sessions/checkout", "", nil)
		if code != c.code || kind(body) != c.kind {
			t.Fatalf("%v: got %d %v", c.err, code, body)
		}
	}
}

func TestAnUnknownPathOrMethodIsNotAnswered(t *testing.T) {
	h := Handler(&fakeBackend{}, Options{Clients: OneToken(token)})
	for _, c := range [][2]string{{"GET", "/v1/sync"}, {"POST", "/v1/machines"}, {"GET", "/"}} {
		req := httptest.NewRequest(c[0], c[1], nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s: got %d", c[0], c[1], rec.Code)
		}
	}
}

func TestTheLogNamesTheCallAndTheCallerButNeverTheTokenOrBody(t *testing.T) {
	var log bytes.Buffer
	h := Handler(&fakeBackend{}, Options{Clients: OneToken(token), Log: &log})
	call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input?x=secretquery", `{"text":"secretbody"}`,
		map[string]string{"Tailscale-User-Login": "alice@example.com"})
	call(t, h, "GET", "/v1/machines", "", map[string]string{"Authorization": "Bearer wrong"})
	got := log.String()
	for _, want := range []string{`POST "/v1/workspaces/alice/sessions/checkout/input" 200`, `"alice@example.com"`, `GET "/v1/machines" 401`} {
		if !strings.Contains(got, want) {
			t.Fatalf("log lacks %q:\n%s", want, got)
		}
	}
	for _, never := range []string{token, "secretbody", "secretquery", "wrong"} {
		if strings.Contains(got, never) {
			t.Fatalf("log holds %q:\n%s", never, got)
		}
	}
}

func TestOnlyALoopbackAddressIsAccepted(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:7433", "localhost:7433", "[::1]:7433"} {
		if err := CheckLoopback(ok); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0:7433", ":7433", "100.64.0.5:7433", "203.0.113.10:80", "nonsense"} {
		if err := CheckLoopback(bad); err == nil {
			t.Fatalf("%s was accepted", bad)
		}
	}
}

func TestAShortTokenIsRefused(t *testing.T) {
	if err := CheckToken("short"); err == nil {
		t.Fatal("a short token was accepted")
	}
	if err := CheckToken(token); err != nil {
		t.Fatal(err)
	}
}

func TestRunServesUntilTheContextEnds(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, l, Handler(&fakeBackend{}, Options{Clients: OneToken(token)})) }()

	req, _ := http.NewRequest("GET", "http://"+l.Addr().String()+"/v1/health", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("got %d", res.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not stop")
	}
}

func TestInputPressesKeysInPlaceOfText(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	if code, _ := call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input", `{"keys":["Escape","C-c"]}`, nil); code != http.StatusOK {
		t.Fatalf("got %d", code)
	}
	if fmt.Sprint(b.keys) != "[Escape C-c]" || b.sentText != "" {
		t.Fatalf("keys=%v text=%q", b.keys, b.sentText)
	}
	for _, body := range []string{`{}`, `{"text":"a","keys":["Enter"]}`, `{"keys":[]}`} {
		code, got := call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input", body, nil)
		if code != http.StatusBadRequest || kind(got) != "bad-request" {
			t.Fatalf("%s: got %d %v", body, code, got)
		}
	}
	// An empty text is still text: it presses Return and nothing else.
	if code, _ := call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input", `{"text":""}`, nil); code != http.StatusOK {
		t.Fatalf("got %d", code)
	}
	h = Handler(&fakeBackend{err: sessions.ErrBadKey}, Options{Clients: OneToken(token)})
	code, got := call(t, h, "POST", "/v1/workspaces/alice/sessions/checkout/input", `{"keys":["x"]}`, nil)
	if code != http.StatusBadRequest || kind(got) != "bad-key" {
		t.Fatalf("got %d %v", code, got)
	}
}

func TestRunGivesTheOutputAndExitCodeAndTakesItsOwnTimeLimit(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token), Timeout: 30 * time.Second})
	code, body := call(t, h, "POST", "/v1/workspaces/alice/run", `{"command":"make test","timeout_seconds":300}`, nil)
	if code != http.StatusOK || body["output"] != "ok\n" || body["exit_code"] != float64(2) || body["truncated"] != false {
		t.Fatalf("got %d %v", code, body)
	}
	if b.ran != "make test" {
		t.Fatalf("ran %q", b.ran)
	}
	if left := time.Until(b.deadline); left < 250*time.Second || left > 300*time.Second {
		t.Fatalf("the limit asked for was not the one used: %v left", left)
	}
	call(t, h, "POST", "/v1/workspaces/alice/run", `{"command":"ls"}`, nil)
	if left := time.Until(b.deadline); left > 30*time.Second {
		t.Fatalf("with no limit asked, the server's own applies: %v left", left)
	}
	for _, bad := range []string{`{"command":" "}`, `{"command":"ls","timeout_seconds":601}`, `{"command":"ls","timeout_seconds":-1}`} {
		code, got := call(t, h, "POST", "/v1/workspaces/alice/run", bad, nil)
		if code != http.StatusBadRequest || kind(got) != "bad-request" {
			t.Fatalf("%s: got %d %v", bad, code, got)
		}
	}
}

func TestEachClientHasItsOwnTokenAndLosesItAlone(t *testing.T) {
	file := t.TempDir() + "/tokens"
	phone, err := AddToken(file, "phone")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := AddToken(file, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddToken(file, "phone"); !errors.Is(err, ErrClientExists) {
		t.Fatalf("a second token for the same name: %v", err)
	}
	if _, err := AddToken(file, "bad name"); err == nil {
		t.Fatal("a name with a space was accepted")
	}
	raw, _ := os.ReadFile(file)
	if strings.Contains(string(raw), phone) || strings.Contains(string(raw), agent) {
		t.Fatalf("the file keeps a token in the clear:\n%s", raw)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Fatalf("the file is %v", info.Mode().Perm())
	}

	var log bytes.Buffer
	h := Handler(&fakeBackend{}, Options{Clients: FromFile(file), Log: &log})
	as := func(tok string) int {
		code, _ := call(t, h, "GET", "/v1/machines", "", map[string]string{"Authorization": "Bearer " + tok})
		return code
	}
	if as(phone) != 200 || as(agent) != 200 || as(token) != 401 {
		t.Fatal("the tokens made were not the ones accepted")
	}
	if !strings.Contains(log.String(), `"phone"`) || !strings.Contains(log.String(), `"agent"`) {
		t.Fatalf("the log does not say which client called:\n%s", log.String())
	}

	// No restart: the same handler sees the file change.
	if found, err := RemoveToken(file, "phone"); err != nil || !found {
		t.Fatalf("rm: %v %v", found, err)
	}
	if as(phone) != 401 || as(agent) != 200 {
		t.Fatal("taking one client away touched the wrong one")
	}
	if found, _ := RemoveToken(file, "phone"); found {
		t.Fatal("a client was taken away twice")
	}
}

func TestATokenFileOthersCanReadOrThatIsBrokenAnswersNoOne(t *testing.T) {
	file := t.TempDir() + "/tokens"
	if err := os.WriteFile(file, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := Handler(&fakeBackend{}, Options{Clients: FromFile(file)})
	if code, _ := call(t, h, "GET", "/v1/machines", "", nil); code != 200 {
		t.Fatalf("a bare token in the file is the client default: got %d", code)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	code, body := call(t, h, "GET", "/v1/machines", "", nil)
	if code != http.StatusServiceUnavailable || kind(body) != "unavailable" {
		t.Fatalf("got %d %v", code, body)
	}
	if strings.Contains(fmt.Sprint(body), file) {
		t.Fatalf("the caller was told where the file is: %v", body)
	}
	for _, bad := range []string{"short\n", "phone sha256:zz\n", "phone md5:abc\n", "a b c\n"} {
		if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(file, 0o600)
		if _, err := ReadTokens(file); err == nil {
			t.Fatalf("%q was read as a token file", bad)
		}
	}
}

func TestNoConfigurationIsItsOwnAnswer(t *testing.T) {
	h := Handler(&fakeBackend{err: fmt.Errorf("%w: no config.yml", ErrNoConfiguration)}, Options{Clients: OneToken(token)})
	code, body := call(t, h, "GET", "/v1/machines", "", nil)
	if code != http.StatusServiceUnavailable || kind(body) != "no-configuration" {
		t.Fatalf("got %d %v", code, body)
	}
}

func TestAFileIsHandedOverWithItsNameAndSizeAndItsPathAnswered(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token), Timeout: time.Second})
	big := strings.Repeat("x", maxBody+1)
	code, body := call(t, h, "POST", "/v1/workspaces/alice/files?name=my%20photo.png", big, nil)
	if code != http.StatusCreated || body["path"] != "/home/alice/up/my photo.png" || body["bytes"] != float64(len(big)) {
		t.Fatalf("got %d %v", code, body)
	}
	if b.saved != big || b.file.Size != int64(len(big)) || b.file.At.IsZero() {
		t.Fatalf("handed over %d bytes, size %d", len(b.saved), b.file.Size)
	}
	if time.Until(b.deadline) < time.Minute {
		t.Fatal("a file got the short time limit of the other calls")
	}
}

func TestAFileTooLargeOrOfUnknownSizeIsRefusedBeforeItIsRead(t *testing.T) {
	b := &fakeBackend{}
	h := Handler(b, Options{Clients: OneToken(token)})
	for size, want := range map[int64]int{MaxFileBytes + 1: http.StatusRequestEntityTooLarge, -1: http.StatusLengthRequired} {
		req := httptest.NewRequest("POST", "/v1/workspaces/alice/files?name=a", strings.NewReader("x"))
		req.Header.Set("Authorization", "Bearer "+token)
		req.ContentLength = size
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want || b.saved != "" {
			t.Fatalf("size %d: got %d, saved %q", size, rec.Code, b.saved)
		}
	}
}

func TestAFileThatCannotBeSavedSaysWhy(t *testing.T) {
	for err, want := range map[error]struct {
		code int
		kind string
	}{
		sessions.ErrBadFileName: {400, "bad-request"},
		sessions.ErrCutShort:    {400, "bad-request"},
		sessions.ErrGated:       {501, "unavailable"},
		upload.ErrNotTheFile:    {400, "bad-request"},
	} {
		h := Handler(&fakeBackend{err: err}, Options{Clients: OneToken(token)})
		code, body := call(t, h, "POST", "/v1/workspaces/alice/files?name=a", "x", nil)
		if code != want.code || kind(body) != want.kind {
			t.Fatalf("%v: got %d %v", err, code, body)
		}
	}
}
