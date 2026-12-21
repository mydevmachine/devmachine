package commands

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/delegate"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/layer"
	"github.com/mydevmachine/devmachine/internal/serve"
)

const wholeConfig = `domain: example.com
machines:
  - name: main
    hosts: [203.0.113.10]
    packages: [base]
  - name: office
    hosts: [203.0.113.11]
    port: 2222
workspaces:
  - name: alice
    machine: main
    packages: [workspace]
`

// layerNet is a network of hubs, each with a configuration of its own, that
// share hub.yml and auth.yml as git would bring them.
type layerNet struct {
	t       *testing.T
	hubs    []*layerHub
	hubYML  string
	authYML auth.File
}

type layerHub struct {
	name  string
	url   string
	key   ssh.Signer
	dir   string
	store *layer.Store
	log   bytes.Buffer
	down  bool
	old   bool
	// oldSettings is a hub that holds the private layer but not package
	// settings in it, as v0.27 did.
	oldSettings bool
	// oldHubs is a hub that holds package settings but finds its peers in
	// hub.yml only.
	oldHubs bool
}

type layerDevice struct{ dir, state string }

func newLayerNet(t *testing.T, names ...string) *layerNet {
	t.Helper()
	n := &layerNet{t: t, hubYML: "format: 1\nhubs:\n", authYML: auth.File{Format: 1}}
	for _, name := range names {
		h := &layerHub{name: name, key: ed25519Signer(t), dir: t.TempDir(), store: layer.Open(t.TempDir())}
		srv := httptest.NewUnstartedServer(nil)
		srv.Config.Handler = hubSwitch(h)
		srv.Start()
		h.url = srv.URL
		t.Cleanup(srv.Close)
		n.hubYML += "  - name: " + name + "\n    address: " + srv.URL + "\n    key: " +
			strings.TrimSpace(string(ssh.MarshalAuthorizedKey(h.key.PublicKey()))) + "\n    since: 2026-01-01T00:00:00Z\n"
		n.hubs = append(n.hubs, h)
	}
	return n
}

// device adds a computer with its own configuration folder and key.
func (n *layerNet) device(name, configYML string) layerDevice {
	n.t.Helper()
	d := layerDevice{dir: n.t.TempDir(), state: n.t.TempDir()}
	key, err := device.PublicKey(d.state)
	if err != nil {
		n.t.Fatal(err)
	}
	if err := n.authYML.Add(auth.Device{Name: name, Role: auth.Principal, Key: key}); err != nil {
		n.t.Fatal(err)
	}
	writeText(n.t, filepath.Join(d.dir, config.FileName), configYML)
	n.share(d)
	return d
}

func (n *layerNet) share(devices ...layerDevice) {
	n.t.Helper()
	dirs := []string{}
	for _, d := range devices {
		dirs = append(dirs, d.dir)
	}
	for _, h := range n.hubs {
		dirs = append(dirs, h.dir)
	}
	for _, dir := range dirs {
		writeText(n.t, filepath.Join(dir, hubFileName), n.hubYML)
		if err := auth.Write(dir, n.authYML); err != nil {
			n.t.Fatal(err)
		}
	}
}

// git brings a device's config.yml to dir, as a push and a pull would.
func (n *layerNet) git(from layerDevice, to ...string) {
	n.t.Helper()
	body, err := os.ReadFile(filepath.Join(from.dir, config.FileName))
	if err != nil {
		n.t.Fatal(err)
	}
	hubs, err := os.ReadFile(filepath.Join(from.dir, hubFileName))
	if err != nil {
		n.t.Fatal(err)
	}
	for _, dir := range to {
		writeText(n.t, filepath.Join(dir, config.FileName), string(body))
		writeText(n.t, filepath.Join(dir, hubFileName), string(hubs))
	}
}

func (d layerDevice) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	t.Setenv(device.EnvVar, d.state)
	root := NewRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"--config", d.dir}, args...))
	err := root.Execute()
	return out.String(), err
}

func (d layerDevice) must(t *testing.T, args ...string) string {
	t.Helper()
	out, err := d.run(t, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

func writeText(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func hostOf(t *testing.T, dir, machine string) string {
	t.Helper()
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Machine(machine)
	if err != nil {
		t.Fatal(err)
	}
	return m.Hosts[0].Address
}

func TestSplittingWithHubsKeepsThemAnsweringAndAnotherComputerJoins(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a := n.device("laptop", wholeConfig)
	b := n.device("desktop", wholeConfig)
	n.share(a, b)
	n.git(a, n.hubs[0].dir, n.hubs[1].dir)

	if out := a.must(t, "config", "split"); !strings.Contains(out, "The hubs would hold them") {
		t.Fatalf("plan: %s", out)
	}
	a.must(t, "config", "split", "--yes")
	for _, h := range n.hubs {
		// The repository has not moved yet: the hub still answers from it.
		activatePrivate(h.dir, h.store, &h.log)
		if config.IsSplit(h.dir) || hostOf(t, h.dir, "main") != "203.0.113.10" {
			t.Fatalf("%s changed before git did", h.name)
		}
	}
	n.git(a, n.hubs[0].dir, n.hubs[1].dir, b.dir)
	for _, h := range n.hubs {
		activatePrivate(h.dir, h.store, &h.log)
		if got := hostOf(t, h.dir, "main"); got != "203.0.113.10" {
			t.Fatalf("%s reaches main at %s\n%s", h.name, got, h.log.String())
		}
	}
	shared, _ := os.ReadFile(filepath.Join(b.dir, config.FileName))
	if strings.Contains(string(shared), "203.0.113") || strings.Contains(string(shared), "example.com") {
		t.Fatalf("the shared half still holds an address:\n%s", shared)
	}
	if out, err := b.run(t, "machines", "list"); err == nil || !strings.Contains(err.Error(), "config sync") {
		t.Fatalf("a computer without the private layer: %v\n%s", err, out)
	}
	if out := b.must(t, "config", "sync", "--hub", n.hubs[0].url); !strings.Contains(out, "Taken from the hubs: version 1") {
		t.Fatal(out)
	}
	if hostOf(t, b.dir, "office") != "203.0.113.11" {
		t.Fatal("desktop did not get the private layer")
	}
	if out := b.must(t, "config", "sync"); !strings.Contains(out, "Already in step") {
		t.Fatal(out)
	}

	// Joined again, the hubs drop their private half once git brings it.
	a.must(t, "config", "join")
	n.git(a, n.hubs[0].dir)
	activatePrivate(n.hubs[0].dir, n.hubs[0].store, &n.hubs[0].log)
	if config.IsSplit(n.hubs[0].dir) || hostOf(t, n.hubs[0].dir, "main") != "203.0.113.10" {
		t.Fatalf("after join:\n%s", n.hubs[0].log.String())
	}
}

func splitNet(t *testing.T) (*layerNet, layerDevice, layerDevice) {
	t.Helper()
	n := newLayerNet(t, "main-hub", "office-hub")
	a, b := n.device("laptop", wholeConfig), n.device("desktop", wholeConfig)
	n.share(a, b)
	n.git(a, n.hubs[0].dir, n.hubs[1].dir)
	a.must(t, "config", "split", "--yes")
	n.git(a, n.hubs[0].dir, n.hubs[1].dir, b.dir)
	b.must(t, "config", "sync", "--hub", n.hubs[0].url)
	for _, h := range n.hubs {
		activatePrivate(h.dir, h.store, &h.log)
	}
	return n, a, b
}

func setHost(t *testing.T, d layerDevice, machine, address string) {
	t.Helper()
	if err := config.SetMachineHosts(d.dir, machine, []string{address}); err != nil {
		t.Fatal(err)
	}
}

func TestChangesOnTwoComputersAreJoinedAndTheSameFieldStops(t *testing.T) {
	n, a, b := splitNet(t)
	setHost(t, a, "main", "203.0.113.20")
	setHost(t, b, "office", "203.0.113.21")
	// Any command that ends well sends the change.
	a.must(t, "config", "path")
	if out := b.must(t, "config", "sync"); !strings.Contains(out, "Joined") {
		t.Fatal(out)
	}
	a.must(t, "config", "sync")
	for _, dir := range []string{a.dir, b.dir} {
		if hostOf(t, dir, "main") != "203.0.113.20" || hostOf(t, dir, "office") != "203.0.113.21" {
			t.Fatal("the two changes were not joined")
		}
	}
	for _, h := range n.hubs {
		activatePrivate(h.dir, h.store, &h.log)
		if hostOf(t, h.dir, "office") != "203.0.113.21" {
			t.Fatalf("%s: %s", h.name, h.log.String())
		}
	}

	setHost(t, a, "main", "203.0.113.30")
	setHost(t, b, "main", "203.0.113.31")
	a.must(t, "config", "sync")
	_, err := b.run(t, "config", "sync")
	if err == nil || !strings.Contains(err.Error(), "machines.main.hosts") {
		t.Fatalf("both changed one field: %v", err)
	}
	if hostOf(t, b.dir, "main") != "203.0.113.31" {
		t.Fatal("the refused sync changed this computer")
	}
	// The command before it still works, and says what was not sent.
	if out := b.must(t, "config", "path"); !strings.Contains(out, "on this computer only") {
		t.Fatal(out)
	}
}

func TestAHubThatWasDownCopiesTheLayerFromTheOther(t *testing.T) {
	n, a, _ := splitNet(t)
	n.hubs[1].down = true
	setHost(t, a, "main", "203.0.113.40")
	if out := a.must(t, "config", "sync"); !strings.Contains(out, "office-hub was left out") {
		t.Fatal(out)
	}
	n.hubs[1].down = false
	h := n.hubs[1]
	devices := func() (auth.File, error) { return auth.Read(h.dir) }
	if !copyPrivate(t.Context(), h.store, h.dir, h.key, devices, &h.log) {
		t.Fatalf("nothing was copied: %s", h.log.String())
	}
	activatePrivate(h.dir, h.store, &h.log)
	if hostOf(t, h.dir, "main") != "203.0.113.40" {
		t.Fatal(h.log.String())
	}
	if copyPrivate(t.Context(), h.store, h.dir, h.key, devices, &h.log) {
		t.Fatal("the same layer was copied twice")
	}
}

func TestAHubThatLostItsLayerDoesNotTakeAComputerBack(t *testing.T) {
	n, a, _ := splitNet(t)
	first, _ := n.hubs[0].store.Held()
	setHost(t, a, "main", "203.0.113.50")
	a.must(t, "config", "sync")
	for _, h := range n.hubs {
		if err := h.store.Set(*first); err != nil {
			t.Fatal(err)
		}
	}
	a.must(t, "config", "sync")
	if hostOf(t, a.dir, "main") != "203.0.113.50" {
		t.Fatal("an older layer replaced a newer one")
	}
	held, _ := n.hubs[0].store.Held()
	if held.Version != 2 {
		t.Fatalf("the hub was not brought forward: %d", held.Version)
	}
}

func TestTheHubWaitsForTheConfigThatGoesWithTheLayer(t *testing.T) {
	n, a, _ := splitNet(t)
	if err := config.AddMachine(a.dir, config.Machine{Name: "spare", Hosts: []config.Host{{Address: "203.0.113.60"}}}); err != nil {
		t.Fatal(err)
	}
	a.must(t, "config", "sync")
	h := n.hubs[0]
	activatePrivate(h.dir, h.store, &h.log)
	if hostOf(t, h.dir, "main") != "203.0.113.10" || !strings.Contains(h.log.String(), "waits for the config.yml") {
		t.Fatalf("the hub did not keep the pair it had: %s", h.log.String())
	}
	n.git(a, h.dir)
	activatePrivate(h.dir, h.store, &h.log)
	if hostOf(t, h.dir, "spare") != "203.0.113.60" {
		t.Fatal(h.log.String())
	}
}

func TestOnlyAPrincipalReachesTheLayerAndARemovedOneLosesItsHold(t *testing.T) {
	n, a, b := splitNet(t)
	stranger := layerDevice{dir: b.dir, state: t.TempDir()}
	if _, err := stranger.run(t, "config", "sync"); err == nil || !strings.Contains(err.Error(), "not a trusted principal") {
		t.Fatal(err)
	}
	t.Setenv(device.EnvVar, stranger.state)
	key, _ := device.Key(stranger.state)
	f, _ := readHubs(a.dir)
	if _, err := fetchPrivate(t.Context(), f.Hubs[0].Address, key); err == nil || !strings.Contains(err.Error(), "only a principal") {
		t.Fatalf("a stranger read the layer: %v", err)
	}
	// A hub reads it, and cannot write it.
	if _, err := fetchPrivate(t.Context(), f.Hubs[0].Address, n.hubs[1].key); err != nil {
		t.Fatal(err)
	}
	held, _ := n.hubs[0].store.Held()
	forged, _ := layer.Next(map[string]string{"private.yml": "x"}, n.hubs[1].key, now(), *held)
	if err := postPrivate(t.Context(), f.Hubs[0].Address, n.hubs[1].key, forged); err == nil {
		t.Fatal("a hub wrote the layer")
	}

	// desktop publishes a change nobody else took, and is then removed.
	setHost(t, b, "main", "203.0.113.70")
	b.must(t, "config", "sync")
	n.authYML.Remove("desktop")
	n.share(a)
	if _, err := a.run(t, "config", "sync"); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Fatalf("what a removed device had changed was replaced without asking: %v", err)
	}
	out := a.must(t, "config", "sync", "--replace")
	_, path, _ := strings.Cut(out, "which is in ")
	path, _, _ = strings.Cut(path, ": look")
	if kept, err := os.ReadFile(path); err != nil || !strings.Contains(string(kept), "203.0.113.70") || hostOf(t, a.dir, "main") != "203.0.113.10" {
		t.Fatalf("%v\n%s", err, out)
	}
	held, _ = n.hubs[1].store.Held()
	trusted, _ := auth.Read(a.dir)
	if err := held.Verify(trusted); err != nil {
		t.Fatalf("the hub kept what a removed device signed: %v", err)
	}
	if _, err := b.run(t, "config", "sync"); err == nil {
		t.Fatal("a removed device still reaches the layer")
	}
}

func TestASplitNeedsEveryHubUpAndNewEnough(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a := n.device("laptop", wholeConfig)
	n.hubs[1].old = true
	if _, err := a.run(t, "config", "split", "--yes"); err == nil || !strings.Contains(err.Error(), "office-hub: is too old") {
		t.Fatal(err)
	}
	n.hubs[1].old, n.hubs[1].down = false, true
	if _, err := a.run(t, "config", "split", "--yes"); err == nil || !strings.Contains(err.Error(), "every hub must be up") {
		t.Fatal(err)
	}
	if config.IsSplit(a.dir) || hostOf(t, a.dir, "main") != "203.0.113.10" {
		t.Fatal("a refused split changed the configuration")
	}
}

// hubSwitch is a hub that can be down, or from before the private layer.
func hubSwitch(h *layerHub) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.down {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		if h.oldHubs && r.URL.Path == "/v1/health" {
			_, _ = io.WriteString(w, `{"ok":true,"version":"0.28.0","capabilities":["files","signatures","private","private.settings"]}`)
			return
		}
		if h.oldSettings && r.URL.Path == "/v1/health" {
			_, _ = io.WriteString(w, `{"ok":true,"version":"0.27.1","capabilities":["files","signatures","private"]}`)
			return
		}
		o := serve.Options{
			Clients: func() ([]serve.Client, error) { return nil, nil },
			Devices: func() (auth.File, error) { return auth.Read(h.dir) },
		}
		if !h.old {
			o.Delegates = delegatesIn(h.store, o.Devices)
			o.Private = &serve.PrivateOptions{Store: h.store, Readers: hubReaders(h.dir, h.key.PublicKey())}
		}
		serve.Handler(serveBackend{opts: &options{configDir: h.dir}}, o).ServeHTTP(w, r)
	})
}

func TestRemovingADeviceKeepsWhatItChangedBefore(t *testing.T) {
	n, a, b := splitNet(t)
	setHost(t, b, "main", "203.0.113.80")
	b.must(t, "config", "sync")
	a.must(t, "auth", "rm", "desktop")
	if hostOf(t, a.dir, "main") != "203.0.113.80" {
		t.Fatal("the change the removed device had made was lost")
	}
	trusted, _ := auth.Read(a.dir)
	for _, h := range n.hubs {
		held, _ := h.store.Held()
		if err := held.Verify(trusted); err != nil {
			t.Fatalf("%s holds a layer signed by the removed device: %v", h.name, err)
		}
	}
}

func TestVersionsMadeApartAreSettledAndTheOtherIsKept(t *testing.T) {
	n, a, b := splitNet(t)
	n.hubs[1].down = true
	setHost(t, a, "main", "203.0.113.90")
	a.must(t, "config", "sync")
	n.hubs[0].down, n.hubs[1].down = true, false
	setHost(t, b, "main", "203.0.113.91")
	b.must(t, "config", "sync")
	n.hubs[0].down = false
	first := a.must(t, "config", "sync")
	second := b.must(t, "config", "sync")
	a.must(t, "config", "sync")
	got := hostOf(t, a.dir, "main")
	if got != hostOf(t, b.dir, "main") {
		t.Fatalf("the two computers did not settle\n%s\n%s", first, second)
	}
	left, _ := n.hubs[0].store.Held()
	right, _ := n.hubs[1].store.Held()
	if left.Hash() != right.Hash() {
		t.Fatal("the two hubs did not settle")
	}
	_, path, ok := strings.Cut(first+second, " is in ")
	path, _, _ = strings.Cut(path, ": ")
	kept, err := os.ReadFile(path)
	lost := map[string]string{"203.0.113.90": "203.0.113.91", "203.0.113.91": "203.0.113.90"}[got]
	if !ok || err != nil || !strings.Contains(string(kept), lost) {
		t.Fatalf("the version not kept is gone: %v\n%s\n%s", err, first, second)
	}
}

func TestJoinDoesNotThrowAwayAChangeOnlyThisComputerHas(t *testing.T) {
	n, a, b := splitNet(t)
	setHost(t, b, "main", "203.0.113.95")
	a.must(t, "config", "join")
	n.git(a, b.dir)
	if _, err := b.run(t, "config", "join"); err == nil || !strings.Contains(err.Error(), "says something else") {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(b.dir, config.PrivateFileName))
	if err != nil || !strings.Contains(string(body), "203.0.113.95") {
		t.Fatalf("the change is gone: %v", err)
	}
}

// give makes a workspace a delegate as `workspaces delegate` does, without
// the machine it runs on.
func (n *layerNet) give(d layerDevice, name string, can delegate.Level, to ...string) layerDevice {
	n.t.Helper()
	ws := layerDevice{dir: n.t.TempDir(), state: n.t.TempDir()}
	key, err := device.PublicKey(ws.state)
	if err != nil {
		n.t.Fatal(err)
	}
	n.t.Setenv(device.EnvVar, d.state)
	f, err := readHubs(d.dir)
	if err != nil {
		n.t.Fatal(err)
	}
	if _, err := editDelegates(n.t.Context(), d.dir, f.Hubs, func(l *delegate.File) error {
		return l.Set(delegate.Delegate{Name: name, Key: key, To: to, Can: can, Since: now()}, n.authYML)
	}); err != nil {
		n.t.Fatal(err)
	}
	hubs := delegateHubs{Format: 1}
	for _, h := range f.Hubs {
		hubs.Hubs = append(hubs.Hubs, delegateHub{Name: h.Name, Address: h.Address})
	}
	body, _ := json.Marshal(hubs)
	writeText(n.t, filepath.Join(ws.state, delegateHubsFile), string(body))
	return ws
}

const twoWorkspaces = wholeConfig + `  - name: bob
    machine: main
    packages: [workspace]
`

func TestADelegateNeedsNoSplitAndIsNeverInTheRepository(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a := n.device("laptop", twoWorkspaces)
	n.git(a, n.hubs[0].dir, n.hubs[1].dir)
	alice := n.give(a, "alice", delegate.Run, "bob")
	if out := alice.must(t, "delegate", "list"); !strings.Contains(out, "bob") || strings.Contains(out, "alice") {
		t.Fatal(out)
	}
	if _, err := alice.run(t, "delegate", "run", "alice", "id"); err == nil || !strings.Contains(err.Error(), "does not work in alice") {
		t.Fatal(err)
	}
	if out := a.must(t, "workspaces", "delegate"); !strings.Contains(out, "alice") || !strings.Contains(out, "run") {
		t.Fatal(out)
	}
	for _, dir := range []string{a.dir, n.hubs[0].dir} {
		if config.IsSplit(dir) {
			t.Fatal("a delegate split the configuration")
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if body, _ := os.ReadFile(filepath.Join(dir, e.Name())); strings.Contains(string(body), "delegates") {
				t.Fatalf("%s holds the delegates", e.Name())
			}
		}
	}

	// Splitting and joining later keep it.
	a.must(t, "config", "split", "--yes")
	alice.must(t, "delegate", "list")
	setHost(t, a, "main", "203.0.113.99")
	a.must(t, "config", "sync")
	a.must(t, "config", "join")
	if out := a.must(t, "workspaces", "delegate"); !strings.Contains(out, "bob") {
		t.Fatal(out)
	}

	// Forgetting the workspace takes it out, on every hub.
	a.must(t, "workspaces", "rm", "bob", "--yes")
	if out := a.must(t, "workspaces", "delegate"); !strings.Contains(out, "No workspace is a delegate") {
		t.Fatal(out)
	}
	if _, err := alice.run(t, "delegate", "list"); err == nil {
		t.Fatal("alice still gets in")
	}
}

func TestADelegateDoesNotOutliveThePrincipalThatMadeIt(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a, b := n.device("laptop", twoWorkspaces), n.device("desktop", twoWorkspaces)
	n.share(a, b)
	n.git(a, n.hubs[0].dir, n.hubs[1].dir)
	alice := n.give(b, "alice", delegate.Read, "bob")
	alice.must(t, "delegate", "list")
	n.authYML.Remove("desktop")
	n.share(a)
	if _, err := alice.run(t, "delegate", "list"); err == nil {
		t.Fatal("a removed principal's delegate still gets in")
	}
}

func TestOnlyAHubThatKnowsDelegatesIsUsed(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a := n.device("laptop", twoWorkspaces)
	n.hubs[0].old, n.hubs[1].old = true, true
	if _, err := a.run(t, "workspaces", "delegate", "alice", "--to", "bob", "--yes"); err == nil || !strings.Contains(err.Error(), "too old for delegates") {
		t.Fatal(err)
	}
	for want, args := range map[string][]string{
		"--to names":       {"alice"},
		"not both":         {"alice", "--to", "bob", "--remove"},
		"name the work":    {"--to", "bob"},
		"not a level":      {"alice", "--to", "bob", "--can", "all"},
		"reaches itself":   {"alice", "--to", "alice"},
		"no workspace nam": {"alice", "--to", "carol"},
	} {
		if _, err := a.run(t, append([]string{"workspaces", "delegate", "--yes"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := a.run(t, "delegate", "list"); err == nil || !strings.Contains(err.Error(), "not a delegate") {
		t.Fatal(err)
	}
}

func TestARemovalIsNotUndoneByAnEditMadeApart(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a, b := n.device("laptop", twoWorkspaces), n.device("desktop", twoWorkspaces)
	n.share(a, b)
	n.git(a, n.hubs[0].dir, n.hubs[1].dir)
	alice := n.give(a, "alice", delegate.Run, "bob")
	b.must(t, "workspaces", "delegate")
	edit := func(d layerDevice, change func(*delegate.File) error) {
		t.Helper()
		t.Setenv(device.EnvVar, d.state)
		f, _ := readHubs(d.dir)
		if _, err := editDelegates(t.Context(), d.dir, f.Hubs, change); err != nil {
			t.Fatal(err)
		}
	}
	for round := range 6 {
		n.hubs[0].down, n.hubs[1].down = false, true
		edit(a, func(f *delegate.File) error { f.Remove("alice"); return nil })
		n.hubs[0].down, n.hubs[1].down = true, false
		edit(b, func(f *delegate.File) error { f.Delegates[0].Since = now(); return nil })
		n.hubs[0].down = false
		a.must(t, "workspaces", "delegate")
		b.must(t, "workspaces", "delegate")
		if _, err := alice.run(t, "delegate", "list"); err == nil {
			t.Fatalf("round %d: the removed delegate is back", round)
		}
		// Given again, from both computers' last version.
		n.hubs[0].down, n.hubs[1].down = false, false
		alice = n.give(a, "alice", delegate.Run, "bob")
		b.must(t, "workspaces", "delegate")
	}
}

func TestADelegatesKeyIsNotTrustedAsADevice(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a := n.device("laptop", twoWorkspaces)
	alice := n.give(a, "alice", delegate.Read, "bob")
	key, err := device.PublicKey(alice.state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.run(t, "auth", "add", "box", "--key", key); err == nil || !strings.Contains(err.Error(), "is the delegate alice's") {
		t.Fatal(err)
	}
}
