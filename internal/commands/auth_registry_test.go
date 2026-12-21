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
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/doctor"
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

	pushed := "format: 1\ndevices:\n  - name: mallory\n    role: principal\n    key: " + w.key("mallory") + "\n    added: 2026-12-19T00:00:00Z\n"
	writeCommandFile(t, filepath.Join(w.config, auth.FileName), pushed)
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
	head := "2:" + strings.Repeat("cd", 32)
	script, err = hubServiceScript(hubPlace{GOOS: "linux", State: hubStateLinux, User: "root", Port: 7533, Anchor: anchor, Head: head})
	if err != nil || !strings.Contains(script, "--trust-anchor "+anchor+" --trust-head "+head) {
		t.Fatalf("the unit does not carry the head: %v\n%s", err, script)
	}
	if _, err := hubServiceScript(hubPlace{GOOS: "linux", State: hubStateLinux, User: "root", Port: 7533, Anchor: anchor, Head: "1:x; rm"}); err == nil {
		t.Fatal("a head that is not seq:hash went into the unit")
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

func TestAuthYmlFreezesOnceEveryHubTakesTheLog(t *testing.T) {
	w := newRegistryWorld(t)
	w.as("operator", "", "auth", "join")
	out, _ := w.as("operator", "", "auth", "registry", "init", "--yes")
	w.startHubs(anchorLine.FindStringSubmatch(out)[1])
	out, err := w.as("operator", "", "auth", "registry", "push")
	if err != nil || !strings.Contains(out, "frozen") {
		t.Fatalf("push did not freeze auth.yml: %v\n%s", err, out)
	}
	f, err := auth.Read(w.config)
	if err != nil || f.Format != auth.FormatFrozen || len(f.Devices) != 1 {
		t.Fatalf("auth.yml after the freeze: %+v %v", f, err)
	}
	if _, err := w.as("mallory", "", "auth", "join"); err == nil || !strings.Contains(err.Error(), "frozen") {
		t.Fatalf("a device without the registry wrote a frozen auth.yml: %v", err)
	}
	cmd := NewRootCmd()
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetContext(t.Context())
	mainKey := w.key("main")
	t.Setenv(device.EnvVar, w.states["operator"])
	if err := trustSentinel(cmd, w.config, "main", mainKey); err != nil {
		t.Fatalf("sentinel deploy's trust step: %v", err)
	}
	if !w.health("operator", 1) {
		t.Fatal("the operator lost trust")
	}
	anchor, _ := readAnchor(w.states["operator"])
	st, err := trust.Replay(anchor, mustLog(t, w.states["operator"]))
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := st.Named("main"); !ok || d.Role != auth.Sentinel || d.Machine != "main" {
		t.Fatalf("main is not a trusted sentinel in the registry: %+v %v", d, ok)
	}
	if f, _ := auth.Read(w.config); len(f.Devices) != 1 {
		t.Fatal("the sentinel went to the frozen auth.yml")
	}
}

func TestDoctorNamesAHubStillTrustingAuthYml(t *testing.T) {
	w := newRegistryWorld(t)
	w.as("operator", "", "auth", "join")
	out, _ := w.as("operator", "", "auth", "registry", "init", "--yes")
	anchor := anchorLine.FindStringSubmatch(out)[1]
	w.startHubs(anchor)
	plain := httptest.NewServer(serve.Handler(serveBackend{}, serve.Options{
		Clients: func() ([]serve.Client, error) { return nil, nil },
		Devices: func() (auth.File, error) { return auth.Read(w.config) },
	}))
	t.Cleanup(plain.Close)
	body := mustRead(t, filepath.Join(w.config, hubFileName)) +
		"  - name: old-hub\n    address: " + plain.URL + "\n    key: " + w.key("old-hub-key") + "\n    since: 2026-12-19T00:00:00Z\n"
	writeCommandFile(t, filepath.Join(w.config, hubFileName), body)
	w.t.Setenv(device.EnvVar, w.states["operator"])
	c, ok := trustRegistryCheck(t.Context(), &options{configDir: w.config})
	if !ok || c.Status != "warn" || !strings.Contains(c.Detail, "old-hub (trusts auth.yml)") || strings.Contains(c.Detail, "a-hub") {
		t.Fatalf("%+v %v", c, ok)
	}
}

func TestAuthYmlIsNotFrozenWhileItTrustsADeviceTheRegistryDoesNot(t *testing.T) {
	w := newRegistryWorld(t)
	w.as("operator", "", "auth", "join")
	out, _ := w.as("operator", "", "auth", "registry", "init", "--yes")
	w.startHubs(anchorLine.FindStringSubmatch(out)[1])
	f, _ := auth.Read(w.config)
	if err := f.Add(auth.Device{Name: "legacy", Role: auth.Principal, Key: "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQDIvRYpTRvYk/LHuAhR1gXzKl9SsPzFn9NMvQ/vmQ0SkYqj4NIbyLW1kLx8c1a8WMMWg5GKPKdWxJEo5JL0ZPy0zGFMNbJePdnXT1YX7sKbW+7QjF5kbB5aYU7MZQZo+Pmh/GSuGlNj2DiH0fPo8ZrxSeO4J7s9N5lKrJK1y1dxmw=="}); err != nil {
		t.Fatal(err)
	}
	if err := auth.Write(w.config, f); err != nil {
		t.Fatal(err)
	}
	out, err := w.as("operator", "", "auth", "registry", "push")
	if err != nil || !strings.Contains(out, "is not frozen") || !strings.Contains(out, "legacy") {
		t.Fatalf("%v\n%s", err, out)
	}
	if f, _ := auth.Read(w.config); f.Format == auth.FormatFrozen {
		t.Fatal("auth.yml was frozen with a device the registry lacks")
	}
}

func TestTheRecoveryKeyRemovesAStolenPrincipalAndIsReplaced(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	out, err := w.as("operator", "", "auth", "registry", "init", "--yes")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	anchor, line := anchorLine.FindStringSubmatch(out)[1], recoveryLine.FindString(out)
	w.startHubs(anchor)
	if _, err := w.as("operator", "", "auth", "registry", "push"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("laptop", "", "auth", "join", "--anchor", anchor); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("operator", "", "auth", "add", "laptop", "--key", w.key("laptop")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("operator", "", "auth", "rm", "laptop"); err == nil {
		t.Fatal("one principal removed another")
	}
	if _, err := w.as("operator", "", "auth", "registry", "recover", "--remove", "laptop", "--rotate"); err == nil {
		t.Fatal("--remove and --rotate were both taken")
	}
	if out, err := w.as("operator", line, "auth", "registry", "recover", "--remove", "laptop"); err != nil {
		t.Fatalf("recover --remove: %v\n%s", err, out)
	}
	if w.health("laptop", 0) || w.health("laptop", 1) {
		t.Fatal("the stolen laptop is still trusted")
	}
	out, err = w.as("operator", line, "auth", "registry", "recover", "--rotate")
	if err != nil {
		t.Fatalf("recover --rotate: %v\n%s", err, out)
	}
	next := recoveryLine.FindString(out)
	if next == "" || next == line {
		t.Fatalf("no new recovery line:\n%s", out)
	}
	if out, err := w.as("phone", line, "auth", "registry", "recover", "--anchor", anchor); err == nil {
		t.Fatal("the old recovery line still works")
	} else if !strings.Contains(out+err.Error(), "400 Bad Request: ") || strings.HasSuffix(strings.TrimSpace(out), "400 Bad Request:") {
		t.Fatalf("the hub's reason for refusing the old line is not shown: %v\n%s", err, out)
	}
	if out, err := w.as("phone", next, "auth", "registry", "recover", "--anchor", anchor); err != nil || !w.health("phone", 0) {
		t.Fatalf("the new recovery line does not work: %v\n%s", err, out)
	}
	listed, err := w.as("operator", "", "auth", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Signed with the recovery key:`, `remove\s+laptop`, `rotate-recovery`, `add\s+phone`} {
		if !regexp.MustCompile(want).MatchString(listed) {
			t.Fatalf("auth list does not show %q:\n%s", want, listed)
		}
	}
}

func TestRegistryInitCarriesAWorkspaceSentinelsScope(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	f, err := auth.Read(w.config)
	if err != nil {
		t.Fatal(err)
	}
	f.Devices = append(f.Devices, auth.Device{Name: "main.web", Role: auth.Sentinel, Machine: "main", Workspace: "web", Key: w.key("main.web"), Added: time.Now().UTC()})
	if err := auth.Write(w.config, f); err != nil {
		t.Fatal(err)
	}
	out, err := w.as("operator", "", "auth", "registry", "init", "--yes")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	anchor := anchorLine.FindStringSubmatch(out)[1]
	store, err := trust.Open(w.states["operator"], anchor)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.State()
	if err != nil {
		t.Fatal(err)
	}
	d, ok := st.Named("main.web")
	if !ok || d.Machine != "main" || d.Workspace != "web" {
		t.Fatalf("main.web carried as %+v, %v", d, ok)
	}
}

func TestADeviceWhoseEntryLostAForkFollowsTheNetworkAndSignsItAgain(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	out, err := w.as("operator", "", "auth", "registry", "init", "--yes")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	anchor := anchorLine.FindStringSubmatch(out)[1]
	w.startHubs(anchor)
	if _, err := w.as("operator", "", "auth", "registry", "push"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("laptop", "", "auth", "join", "--anchor", anchor); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("operator", "", "auth", "add", "laptop", "--key", w.key("laptop")); err != nil {
		t.Fatal(err)
	}
	xKey, yKey := w.key("x"), w.key("y")

	// Each principal signs an add at the same position, on a different hub,
	// and the operator's is the one the fork rule drops.
	mine, err := trust.Open(w.states["operator"], anchor)
	if err != nil {
		t.Fatal(err)
	}
	state, err := mine.State()
	if err != nil {
		t.Fatal(err)
	}
	opKey, _ := device.Key(w.states["operator"])
	lapKey, _ := device.Key(w.states["laptop"])
	var ours, theirs trust.Entry
	for at := time.Now(); ; at = at.Add(time.Second) {
		ours, _ = state.Write(trust.OpAdd, &trust.Device{Name: "x", Role: auth.Principal, Key: xKey}, "", opKey, at)
		theirs, _ = state.Write(trust.OpAdd, &trust.Device{Name: "y", Role: auth.Principal, Key: yKey}, "", lapKey, at)
		a, _ := ours.Hash()
		b, _ := theirs.Hash()
		if a > b {
			break
		}
	}
	ctx := context.Background()
	if err := postEntry(ctx, w.hubs[0].URL, ours); err != nil {
		t.Fatal(err)
	}
	if err := postEntry(ctx, w.hubs[1].URL, theirs); err != nil {
		t.Fatal(err)
	}
	if err := mine.Append(ours); err != nil {
		t.Fatal(err)
	}

	listed, err := w.as("operator", "", "auth", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, listed)
	}
	if strings.Contains(listed, "cannot be merged") || !strings.Contains(listed, "lost a fork") ||
		!strings.Contains(listed, "devmachine auth add x --key") {
		t.Fatalf("the operator did not follow the merge and name its dropped entry:\n%s", listed)
	}
	if !strings.Contains(listed, "y ") || regexp.MustCompile(`(?m)^x `).MatchString(listed) {
		t.Fatalf("the list is not the winning branch's:\n%s", listed)
	}
	got, err := w.as("operator", "", "hub", "get", "--hub", w.hubs[1].URL, "/v1/trust")
	if err != nil || strings.Contains(got, `"name":"x"`) {
		t.Fatalf("the dropped entry was signed again without being asked: %v\n%s", err, got)
	}

	// The operator signs it again; it is then in the registry and no longer named.
	if out, err := w.as("operator", "", "auth", "add", "x", "--key", xKey); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	listed, err = w.as("operator", "", "auth", "list")
	if err != nil || !regexp.MustCompile(`(?m)^x `).MatchString(listed) || strings.Contains(listed, "lost a fork") {
		t.Fatalf("after signing it again: %v\n%s", err, listed)
	}
}

func TestADroppedAddIsNotSuggestedBackOverARemoval(t *testing.T) {
	x, _ := device.Key(t.TempDir())
	line := trust.PublicLine(x.PublicKey())
	log := []trust.Entry{
		{Seq: 3, Op: trust.OpAdd, Device: &trust.Device{Name: "x", Key: line}},
		{Seq: 4, Op: trust.OpRemove, Device: &trust.Device{Name: "x"}},
	}
	if !removedSince(log, "x", 3) || removedSince(log, "x", 5) || removedSince(log, "y", 0) {
		t.Fatal("removedSince does not find the removal after the dropped entry")
	}
}

func TestARemovalWinsTheForkAndTheDroppedAddIsNamed(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	out, err := w.as("operator", "", "auth", "registry", "init", "--yes")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	anchor := anchorLine.FindStringSubmatch(out)[1]
	w.startHubs(anchor)
	if _, err := w.as("operator", "", "auth", "registry", "push"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("laptop", "", "auth", "join", "--anchor", anchor); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("operator", "", "auth", "add", "laptop", "--key", w.key("laptop")); err != nil {
		t.Fatal(err)
	}
	xKey := w.key("x")
	if _, err := w.as("operator", "", "auth", "add", "x", "--key", xKey, "--role", "principal"); err != nil {
		t.Fatal(err)
	}
	mine, err := trust.Open(w.states["operator"], anchor)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := mine.State()
	opKey, _ := device.Key(w.states["operator"])
	newKey := w.key("z")
	at := time.Now()
	// While the operator adds z on one hub, x removes itself on another. The
	// removal wins the fork whatever the hashes, so the operator's add of z is
	// dropped and named, and x, gone, is never suggested back.
	xSigner, _ := device.Key(w.states["x"])
	readd, err := state.Write(trust.OpRemove, &trust.Device{Name: "x"}, "", xSigner, at)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := postEntry(ctx, w.hubs[1].URL, readd); err != nil {
		t.Fatal(err)
	}
	add, err := state.Write(trust.OpAdd, &trust.Device{Name: "z", Role: auth.Principal, Key: newKey}, "", opKey, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := postEntry(ctx, w.hubs[0].URL, add); err != nil {
		t.Fatal(err)
	}
	if err := mine.Append(add); err != nil {
		t.Fatal(err)
	}
	listed, err := w.as("operator", "", "auth", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, listed)
	}
	if !strings.Contains(listed, "devmachine auth add z") || strings.Contains(listed, "auth add x") || regexp.MustCompile(`(?m)^x `).MatchString(listed) {
		t.Fatalf("after a removal won the fork:\n%s", listed)
	}
}

func TestAuthRegistryResolveCarriesTheOtherBranchsRevocations(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("operator", "", "auth", "add", "box", "--role", "sentinel", "--key", w.key("box")); err != nil {
		t.Fatal(err)
	}
	out, err := w.as("operator", "", "auth", "registry", "init", "--yes")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	anchor, line := anchorLine.FindStringSubmatch(out)[1], recoveryLine.FindString(out)
	w.startHubs(anchor)
	if _, err := w.as("operator", "", "auth", "registry", "push"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("operator", "", "auth", "add", "phone", "--key", w.key("phone")); err != nil {
		t.Fatal(err)
	}
	if out, err := w.as("operator", "", "auth", "registry", "resolve"); err != nil || !strings.Contains(out, "nothing to sign") {
		t.Fatalf("resolve with no fork: %v\n%s", err, out)
	}

	// On a-hub the operator removes the sentinel; on b-hub the recovery key
	// removes the phone. Both branches revoke, so the hubs cannot settle it.
	mine, err := trust.Open(w.states["operator"], anchor)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := mine.State()
	opKey, _ := device.Key(w.states["operator"])
	recovery, err := trust.ParseRecovery(line)
	if err != nil {
		t.Fatal(err)
	}
	ours, _ := state.Write(trust.OpRemove, &trust.Device{Name: "box"}, "", opKey, time.Now())
	theirs, _ := state.Write(trust.OpRemove, &trust.Device{Name: "phone"}, "", recovery, time.Now())
	ctx := context.Background()
	if err := postEntry(ctx, w.hubs[0].URL, ours); err != nil {
		t.Fatal(err)
	}
	if err := postEntry(ctx, w.hubs[1].URL, theirs); err != nil {
		t.Fatal(err)
	}
	if err := mine.Append(ours); err != nil {
		t.Fatal(err)
	}
	status, _ := w.as("operator", "", "auth", "registry", "status")
	if !strings.Contains(status, "forked: run `devmachine auth registry resolve`") {
		t.Fatalf("status does not name the fork:\n%s", status)
	}
	opts := &options{configDir: w.config}
	if c, ok := trustRegistryCheck(ctx, opts); !ok || c.Status != doctor.StatusFail || !strings.Contains(c.Detail, "b-hub") {
		t.Fatalf("doctor does not fail on the fork: %+v", c)
	}

	if _, err := w.as("operator", "", "auth", "registry", "resolve"); err == nil {
		t.Fatal("resolve removed a principal without the recovery key")
	}
	out, err = w.as("operator", line, "auth", "registry", "resolve")
	if err != nil || !strings.Contains(out, "remove phone, with the recovery key") || !strings.Contains(out, "The fork is settled") {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	logs := [2][]trust.Entry{}
	for i, h := range w.hubs {
		a, err := fetchLog(ctx, h.URL, opKey)
		if err != nil {
			t.Fatal(err)
		}
		logs[i] = a.Entries
	}
	merged, _, err := trust.Merge(anchor, logs[1], logs[0])
	if err != nil {
		t.Fatalf("the hubs' logs still do not merge: %v", err)
	}
	end, _ := trust.Replay(anchor, merged)
	if _, ok := end.Named("phone"); ok {
		t.Fatal("the phone the recovery key removed is trusted again")
	}
	if _, ok := end.Named("box"); ok {
		t.Fatal("the sentinel the operator removed is trusted again")
	}
	if c, _ := trustRegistryCheck(ctx, opts); c.Status == doctor.StatusFail {
		t.Fatalf("doctor still fails once a-hub holds the settled branch: %+v", c)
	}
}

func TestAuthRegistryResolveRotatesToTheOtherBranchsRecoveryKeyOnlyWithYes(t *testing.T) {
	w := newRegistryWorld(t)
	if _, err := w.as("operator", "", "auth", "join"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as("operator", "", "auth", "add", "box", "--role", "sentinel", "--key", w.key("box")); err != nil {
		t.Fatal(err)
	}
	out, err := w.as("operator", "", "auth", "registry", "init", "--yes")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	anchor, line := anchorLine.FindStringSubmatch(out)[1], recoveryLine.FindString(out)
	w.startHubs(anchor)
	if _, err := w.as("operator", "", "auth", "registry", "push"); err != nil {
		t.Fatal(err)
	}
	mine, _ := trust.Open(w.states["operator"], anchor)
	state, _ := mine.State()
	opKey, _ := device.Key(w.states["operator"])
	recovery, _ := trust.ParseRecovery(line)
	next, _, err := trust.NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	ours, _ := state.Write(trust.OpRemove, &trust.Device{Name: "box"}, "", opKey, time.Now())
	theirs, err := state.Write(trust.OpRotateRecovery, nil, trust.PublicLine(next.PublicKey()), recovery, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := postEntry(ctx, w.hubs[0].URL, ours); err != nil {
		t.Fatal(err)
	}
	if err := postEntry(ctx, w.hubs[1].URL, theirs); err != nil {
		t.Fatal(err)
	}
	if err := mine.Append(ours); err != nil {
		t.Fatal(err)
	}
	fp := ssh.FingerprintSHA256(next.PublicKey())
	if out, err := w.as("operator", line, "auth", "registry", "resolve"); err == nil || !strings.Contains(out+err.Error(), fp) {
		t.Fatalf("resolve rotated without --yes, or did not name the key: %v\n%s", err, out)
	}
	if a, _ := fetchLog(ctx, w.hubs[0].URL, opKey); len(a.Entries) != len(mine.Log()) {
		t.Fatal("an entry was sent before --yes")
	}
	out, err = w.as("operator", line, "auth", "registry", "resolve", "--yes")
	if err != nil || !strings.Contains(out, "rotate the recovery key") {
		t.Fatalf("resolve --yes: %v\n%s", err, out)
	}
	a, _ := fetchLog(ctx, w.hubs[0].URL, opKey)
	b, _ := fetchLog(ctx, w.hubs[1].URL, opKey)
	merged, _, err := trust.Merge(anchor, b.Entries, a.Entries)
	if err != nil {
		t.Fatal(err)
	}
	end, _ := trust.Replay(anchor, merged)
	if end.Recovery != trust.PublicLine(next.PublicKey()) {
		t.Fatal("the settled log does not end on the other branch's recovery key")
	}
	if _, ok := end.Named("box"); ok {
		t.Fatal("the removed sentinel is trusted again")
	}
}
