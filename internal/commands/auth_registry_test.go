package commands

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/mydevmachine/devmachine/internal/trust"
)

// registryWorld is a configuration with two hubs that keep the registry,
// and devices, each with its own state directory.
type registryWorld struct {
	t      *testing.T
	config string
	states map[string]string
	hubs   []*httptest.Server
}

func newRegistryWorld(t *testing.T) *registryWorld {
	t.Helper()
	w := &registryWorld{t: t, config: t.TempDir(), states: map[string]string{}}
	writeCommandFile(t, filepath.Join(w.config, "config.yml"), "domain: example.com\nmachines: []\n")
	return w
}

// as runs the CLI as one device.
func (w *registryWorld) as(name, stdin string, args ...string) (string, error) {
	w.t.Helper()
	dir, ok := w.states[name]
	if !ok {
		dir = w.t.TempDir()
		w.states[name] = dir
		w.t.Setenv(device.EnvVar, dir)
		if _, err := execute(w.t, "device", "name", name); err != nil {
			w.t.Fatal(err)
		}
	}
	w.t.Setenv(device.EnvVar, dir)
	return executeIn(w.t, stdin, append([]string{"--config", w.config}, args...)...)
}

func (w *registryWorld) key(name string) string {
	w.t.Helper()
	w.as(name, "", "device", "show")
	line, err := device.PublicKey(w.states[name])
	if err != nil {
		w.t.Fatal(err)
	}
	return line
}

// startHubs serves two hubs anchored at anchor and lists them in hub.yml.
func (w *registryWorld) startHubs(anchor string) {
	w.t.Helper()
	var yml strings.Builder
	yml.WriteString("format: 1\nhubs:\n")
	for _, name := range []string{"a-hub", "b-hub"} {
		state := w.t.TempDir()
		hubKey, err := device.Key(state)
		if err != nil {
			w.t.Fatal(err)
		}
		store, err := trust.Open(state, anchor)
		if err != nil {
			w.t.Fatal(err)
		}
		srv := httptest.NewServer(serve.Handler(serveBackend{}, serve.Options{
			Clients: func() ([]serve.Client, error) { return nil, nil },
			Devices: store.AuthFile,
			Trust:   &serve.TrustOptions{Store: store, Readers: hubReaders(w.config, hubKey.PublicKey())},
			Version: "0.25.99",
		}))
		w.t.Cleanup(srv.Close)
		w.hubs = append(w.hubs, srv)
		yml.WriteString("  - name: " + name + "\n    address: " + srv.URL + "\n    key: " + trust.PublicLine(hubKey.PublicKey()) + "\n    since: 2026-12-19T00:00:00Z\n")
	}
	writeCommandFile(w.t, filepath.Join(w.config, hubFileName), yml.String())
}

func (w *registryWorld) health(name string, hub int) bool {
	w.t.Helper()
	out, err := w.as(name, "", "hub", "get", "--hub", w.hubs[hub].URL, "/v1/health")
	return err == nil && strings.Contains(out, `"ok":true`)
}

var anchorLine = regexp.MustCompile(`anchor: ([0-9a-f]{64})`)
var recoveryLine = regexp.MustCompile(`devmachine-recovery-1:[A-Za-z0-9_-]+`)

func TestTheRegistryTrustsWhatItsLogSaysAndNothingPushedToGit(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	sentinelKey := w.key("main")
	if _, err := w.as("operator", "", "auth", "add", "main", "--role", "sentinel", "--key", sentinelKey); err != nil {
		t.Fatal(err)
	}

	out, err := w.as("operator", "", "auth", "registry", "init", "--yes")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	anchor := anchorLine.FindStringSubmatch(out)
	line := recoveryLine.FindString(out)
	if anchor == nil || line == "" || !strings.Contains(out, "main") {
		t.Fatalf("init did not show the anchor, the recovery key and the carried devices:\n%s", out)
	}
	for _, dir := range w.states {
		body, _ := os.ReadFile(filepath.Join(dir, trust.LogFileName))
		if bytes.Contains(body, []byte(line[len("devmachine-recovery-1:"):])) {
			t.Fatal("the recovery key was written to disk")
		}
	}
	if _, err := w.as("operator", "", "auth", "registry", "init", "--yes"); err == nil {
		t.Fatal("a second init was taken")
	}

	w.startHubs(anchor[1])
	if w.health("operator", 0) {
		t.Fatal("a hub trusted the operator before the log reached it")
	}
	if out, err := w.as("operator", "", "auth", "registry", "push"); err != nil || !strings.Contains(out, "2 of 2 hubs") {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if !w.health("operator", 0) || !w.health("operator", 1) {
		t.Fatal("the operator is not trusted after the push")
	}

	if _, err := w.as("mallory", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	if f, _ := auth.Read(w.config); len(f.Devices) != 3 {
		t.Fatalf("mallory did not reach auth.yml: %+v", f.Devices)
	}
	if w.health("mallory", 0) {
		t.Fatal("a key written to auth.yml was trusted")
	}

	out, err = w.as("laptop", "", "auth", "join", "--anchor", anchor[1])
	if err != nil || !strings.Contains(out, "devmachine auth add laptop --key") || strings.Contains(out, "401") {
		t.Fatalf("join: %v\n%s", err, out)
	}
	if _, err := w.as("operator", "", "auth", "add", "laptop", "--key", w.key("laptop")); err != nil {
		t.Fatal(err)
	}
	if !w.health("laptop", 0) || !w.health("laptop", 1) {
		t.Fatal("the approved laptop is not trusted")
	}
	out, err = w.as("laptop", "", "auth", "list")
	if err != nil || !strings.Contains(out, "operator") || !strings.Contains(out, "laptop") || strings.Contains(out, "mallory") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if _, err := w.as("laptop", "", "auth", "rm", "operator"); err == nil {
		t.Fatal("one principal removed another")
	}

	if _, err := w.as("phone", "devmachine-recovery-1:AAAA", "auth", "registry", "recover", "--anchor", anchor[1]); err == nil {
		t.Fatal("a wrong recovery line was taken")
	}
	if out, err := w.as("phone", line, "auth", "registry", "recover", "--anchor", anchor[1]); err != nil {
		t.Fatalf("recover: %v\n%s", err, out)
	}
	if !w.health("phone", 1) {
		t.Fatal("the recovered phone is not trusted")
	}
	if _, err := w.as("laptop", "", "auth", "rm", "laptop"); err != nil {
		t.Fatalf("a principal could not leave: %v", err)
	}
	if w.health("laptop", 0) {
		t.Fatal("the laptop is still trusted after it left")
	}
}

func TestTheRegistryIsOffUntilADevicePinsAnAnchor(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	if f, _ := auth.Read(w.config); len(f.Devices) != 1 {
		t.Fatal("without an anchor, join did not write auth.yml")
	}
	if _, err := w.as("operator", "", "auth", "registry", "push"); err == nil || !strings.Contains(err.Error(), "trusts no registry") {
		t.Fatalf("push without an anchor: %v", err)
	}
}

func TestAHubDeployedFromADeviceWithAnAnchorTrustsTheRegistry(t *testing.T) {
	anchor := strings.Repeat("ab", 32)
	script, err := hubServiceScript(hubPlace{GOOS: "linux", State: hubStateLinux, User: "root", Port: 7533, Anchor: anchor})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "--trust-anchor "+anchor) {
		t.Fatalf("the unit does not carry the anchor:\n%s", script)
	}
	script, _ = hubServiceScript(hubPlace{GOOS: "linux", State: hubStateLinux, User: "root", Port: 7533})
	if strings.Contains(script, "trust-anchor") {
		t.Fatal("a hub deployed without an anchor got one")
	}
	if _, err := hubServiceScript(hubPlace{GOOS: "linux", State: hubStateLinux, User: "root", Port: 7533, Anchor: "x; rm -rf /"}); err == nil {
		t.Fatal("an anchor that is not one reached the unit")
	}
}

func TestAMistypedAnchorIsNeverPinned(t *testing.T) {
	w := newRegistryWorld(t)
	w.as("operator", "", "auth", "join")
	out, _ := w.as("operator", "", "auth", "registry", "init", "--yes")
	anchor := anchorLine.FindStringSubmatch(out)[1]
	w.startHubs(anchor)
	w.as("operator", "", "auth", "registry", "push")
	wrong := strings.Repeat("0", 64)
	if _, err := w.as("laptop", "", "auth", "join", "--anchor", wrong); err == nil || !strings.Contains(err.Error(), "no hub") {
		t.Fatalf("a mistyped anchor was taken: %v", err)
	}
	if a, _ := readAnchor(w.states["laptop"]); a != "" {
		t.Fatal("the mistyped anchor was pinned")
	}
	if _, err := w.as("laptop", "", "auth", "join", "--anchor", anchor); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("laptop", "anything", "auth", "registry", "recover", "--anchor", wrong); err == nil || !strings.Contains(err.Error(), "already trusts") {
		t.Fatalf("recover for another anchor went ahead: %v", err)
	}
}

func TestAnEntryNoHubTookIsNotKept(t *testing.T) {
	w := newRegistryWorld(t)
	w.as("operator", "", "auth", "join")
	out, _ := w.as("operator", "", "auth", "registry", "init", "--yes")
	w.startHubs(anchorLine.FindStringSubmatch(out)[1])
	w.as("operator", "", "auth", "registry", "push")
	before := len(mustLog(t, w.states["operator"]))
	for _, h := range w.hubs {
		h.Close()
	}
	if _, err := w.as("operator", "", "auth", "add", "laptop", "--key", w.key("laptop")); err == nil {
		t.Fatal("an entry no hub took was reported as done")
	}
	if got := len(mustLog(t, w.states["operator"])); got != before {
		t.Fatalf("the device kept an entry no hub took: %d entries, was %d", got, before)
	}
}

func mustLog(t *testing.T, stateDir string) []trust.Entry {
	t.Helper()
	anchor, err := readAnchor(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := trust.Open(stateDir, anchor)
	if err != nil {
		t.Fatal(err)
	}
	return s.Log()
}

func TestAnAnchoredHubIsNotDeployedBackToAuthYml(t *testing.T) {
	anchor := strings.Repeat("cd", 32)
	unit, _ := hubServiceScript(hubPlace{GOOS: "linux", State: hubStateLinux, User: "root", Port: 7533, Anchor: anchor})
	plist, _ := hubServiceScript(hubPlace{GOOS: "darwin", State: hubStateMac, User: "admin", Port: 7533, Anchor: anchor})
	for _, c := range []struct {
		goos, installed string
	}{{"linux", unit}, {"darwin", plist}} {
		m := &pushAnswers{}
		root := fixedAnswer{m, c.installed}
		if err := keepHubAnchor(t.Context(), root, "main", hubPlace{GOOS: c.goos}); err == nil || !strings.Contains(err.Error(), "pinned none") {
			t.Fatalf("%s: an anchored hub was deployed without its anchor: %v", c.goos, err)
		}
		if err := keepHubAnchor(t.Context(), root, "main", hubPlace{GOOS: c.goos, Anchor: strings.Repeat("ef", 32)}); err == nil {
			t.Fatalf("%s: an anchored hub was moved to another anchor", c.goos)
		}
		if err := keepHubAnchor(t.Context(), root, "main", hubPlace{GOOS: c.goos, Anchor: anchor}); err != nil {
			t.Fatalf("%s: the same anchor was refused: %v", c.goos, err)
		}
	}
	if err := keepHubAnchor(t.Context(), fixedAnswer{&pushAnswers{}, ""}, "main", hubPlace{GOOS: "linux"}); err != nil {
		t.Fatalf("a hub without an anchor: %v", err)
	}
}

// fixedAnswer answers every command with the same text.
type fixedAnswer struct {
	*pushAnswers
	out string
}

func (f fixedAnswer) Run(context.Context, string) (string, error) { return f.out, nil }
