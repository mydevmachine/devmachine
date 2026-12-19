package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/spf13/cobra"
)

func TestInstallScriptsRunTheSentinelAgainstEveryHub(t *testing.T) {
	key, _ := device.PublicKey(t.TempDir())
	other, _ := device.PublicKey(t.TempDir())
	two := []hubTarget{{URL: "http://100.64.0.1:7533", Key: key}, {URL: "http://100.64.0.2:7533", Key: other}}
	linux, err := installScript("linux", two, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ExecStart=" + sentinelBinary + " sentinel run --hub http://100.64.0.1:7533 --hub-key \"ssh-ed25519 ",
		" --hub http://100.64.0.2:7533 --hub-key \"ssh-ed25519 ",
		device.EnvVar + "=" + sentinelStateLinux, "systemctl restart devmachine-sentinel"} {
		if !strings.Contains(linux, want) {
			t.Fatalf("the Linux script lacks %q:\n%s", want, linux)
		}
	}
	mac, err := installScript("darwin", []hubTarget{{URL: "https://hub.example.com", Key: key}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mac, "<string>https://hub.example.com</string><string>--hub-key</string><string>ssh-ed25519 ") ||
		!strings.Contains(mac, "while launchctl print system/"+sentinelLabel) || !strings.Contains(mac, "launchctl bootstrap system") {
		t.Fatalf("the macOS script:\n%s", mac)
	}
	for _, bad := range []string{
		"100.64.0.1:7433",
		"http://100.64.0.1:7433\nExecStartPre=/bin/sh -c id",
		"http://100.64.0.1:7433 --extra",
		"http://hub.example.com/<x>&",
		"http://hub.example.com/?a=b",
		"http://hub\".example.com",
	} {
		if _, err := installScript("linux", []hubTarget{{URL: bad, Key: key}}, nil); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	if _, err := installScript("linux", []hubTarget{{URL: "http://100.64.0.1:7433", Key: "not a key"}}, nil); err == nil {
		t.Fatal("a hub key that is not a key was accepted")
	}
	if _, err := installScript("linux", nil, nil); err == nil {
		t.Fatal("no hub was accepted")
	}
	if _, err := installScript("windows", two, nil); err == nil {
		t.Fatal("an unsupported system was accepted")
	}
}

func TestPairHubsWantsAKeyForEachHub(t *testing.T) {
	key, _ := device.PublicKey(t.TempDir())
	if _, err := pairHubs([]string{"http://100.64.0.1:7533", "http://100.64.0.2:7533"}, []string{key}); err == nil {
		t.Fatal("two hubs with one key were accepted")
	}
	hubs, err := pairHubs([]string{"http://100.64.0.1:7533"}, []string{key + " a comment"})
	if err != nil || len(hubs) != 1 || strings.Contains(hubs[0].Key, "comment") {
		t.Fatalf("pairHubs = %+v, %v; want one hub with the key in one canonical line", hubs, err)
	}
}

func TestHubServiceScriptRunsTheHubAsTheAdmin(t *testing.T) {
	p := hubPlace{GOOS: "linux", State: hubStateLinux, User: "alice", Port: 7533}
	unit, err := hubServiceScript(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"User=alice", config.EnvVar + "=" + hubStateLinux + "/config",
		sentinelBinary + " hub serve --listen 127.0.0.1:7533 --git-sync 1m", "systemctl restart devmachine-hub"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("the unit lacks %q:\n%s", want, unit)
		}
	}
	p.GOOS, p.State = "darwin", hubStateMac
	plist, err := hubServiceScript(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plist, "<key>UserName</key><string>alice</string>") || !strings.Contains(plist, "launchctl bootstrap system "+hubPlist) {
		t.Fatalf("the plist:\n%s", plist)
	}
	for _, bad := range []hubPlace{
		{GOOS: "linux", State: hubStateLinux, User: "alice\nExecStartPre=id", Port: 7533},
		{GOOS: "linux", State: hubStateLinux, User: "alice", Port: 0},
		{GOOS: "windows", State: hubStateLinux, User: "alice", Port: 7533},
	} {
		if _, err := hubServiceScript(bad); err == nil {
			t.Fatalf("%+v was accepted", bad)
		}
	}
}

func TestGithubRepoReadsTheConfigurationsRemote(t *testing.T) {
	for url, want := range map[string]string{
		"git@github.com:alice/devmachine-config.git":        "alice/devmachine-config",
		"https://github.com/alice/devmachine-config":        "alice/devmachine-config",
		"ssh://git@github.com/alice/devmachine-config.git/": "alice/devmachine-config",
	} {
		if m := githubRepo.FindStringSubmatch(url); m == nil || m[1] != want {
			t.Fatalf("%s read as %v; want %s", url, m, want)
		}
	}
	if githubRepo.MatchString("git@gitlab.example.com:alice/config.git") {
		t.Fatal("a remote that is not GitHub matched")
	}
}

func TestDeployingAgainReplacesTheSentinelsOldKey(t *testing.T) {
	dir := writeConfigDir(t, twoMacsConfig)
	cmd := &cobra.Command{}
	first, _ := device.PublicKey(t.TempDir())
	second, _ := device.PublicKey(t.TempDir())
	for _, key := range []string{first, first, second} {
		if err := trustSentinel(cmd, dir, "server", key); err != nil {
			t.Fatal(err)
		}
	}
	f, err := auth.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Devices) != 1 || f.Devices[0].Key != second || f.Devices[0].Role != auth.Sentinel {
		t.Fatalf("auth.yml = %+v", f.Devices)
	}
}

func TestASentinelIsUsedOnlyWhenConnectedAndNeverThroughTheGate(t *testing.T) {
	reg := hub.NewRegistry(hub.NewBroker())
	m := config.Machine{Name: "server"}
	alice := &config.Workspace{Name: "alice"}
	if _, ok := (reach{sentinels: reg}).sentinelFor(m, alice); ok {
		t.Fatal("a machine with no sentinel went through one")
	}
	l := reg.Attach("server")
	defer reg.Detach(l)
	if _, ok := (reach{sentinels: reg}).sentinelFor(m, alice); !ok {
		t.Fatal("a connected sentinel was not used")
	}
	if _, ok := (reach{sentinels: reg, gate: true}).sentinelFor(m, alice); ok {
		t.Fatal("a gated key went through a sentinel")
	}
	if _, ok := (reach{}).sentinelFor(m, alice); ok {
		t.Fatal("`remote serve`, which has no hub, went through a sentinel")
	}
}

func TestMachinesSayWhetherASentinelAnswersForThem(t *testing.T) {
	reg := hub.NewRegistry(hub.NewBroker())
	reg.Attach("server")
	rows, err := withSentinels([]map[string]any{{"name": "server"}, {"name": "laptop"}}, reg)
	if err != nil {
		t.Fatal(err)
	}
	list := rows.([]map[string]any)
	if list[0]["online"] != true || list[0]["sentinel"] != true {
		t.Fatalf("server = %v", list[0])
	}
	if list[1]["online"] != false || list[1]["sentinel"] != false {
		t.Fatalf("laptop = %v", list[1])
	}
}

func TestMachinesListTheSentinelsCapabilitiesOnlyWhenItSentThem(t *testing.T) {
	reg := hub.NewRegistry(hub.NewBroker())
	reg.Attach("server")
	reg.Attach("old")
	if err := reg.ReadBeat(strings.NewReader(`{"version":"0.26.0","capabilities":["run.input","files.save"]}`), "server"); err != nil {
		t.Fatal(err)
	}
	if err := reg.ReadBeat(strings.NewReader(`{"version":"0.24.0"}`), "old"); err != nil {
		t.Fatal(err)
	}
	rows, _ := withSentinels([]map[string]any{{"name": "server"}, {"name": "old"}}, reg)
	list := rows.([]map[string]any)
	if fmt.Sprint(list[0]["sentinel_capabilities"]) != "[run.input files.save]" {
		t.Fatalf("server = %v", list[0])
	}
	if _, ok := list[1]["sentinel_capabilities"]; ok {
		t.Fatalf("a sentinel that sent no list got one: %v", list[1])
	}
	if listed, _ := reg.Capable("old", "run.input"); listed {
		t.Fatal("a sentinel that sent no list counts as listing")
	}
	reg.Attach("server")
	if listed, _ := reg.Capable("server", "run.input"); listed {
		t.Fatal("a reconnected sentinel kept the list of the one before it")
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func TestTwoDevicesJoiningAtOnceBothLandInTheHubList(t *testing.T) {
	root := t.TempDir()
	bare := filepath.Join(root, "origin.git")
	gitIn(t, root, "init", "-q", "--bare", "-b", "main", bare)
	a := filepath.Join(root, "a")
	gitIn(t, root, "clone", "-q", bare, a)
	if err := os.WriteFile(filepath.Join(a, "config.yml"), []byte(twoMacsConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, a, "add", "-A")
	gitIn(t, a, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "first")
	gitIn(t, a, "push", "-q", "-u", "origin", "main")
	b := filepath.Join(root, "b")
	gitIn(t, root, "clone", "-q", bare, b)
	gitIn(t, a, "config", "commit.gpgsign", "false")
	gitIn(t, b, "config", "commit.gpgsign", "false")
	// A file git does not track neither blocks the change nor goes in it.
	if err := os.WriteFile(filepath.Join(b, "notes.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	add := func(dir, name string) error {
		return updateHubs(t.Context(), dir, "chore(config): add hub "+name, func(f *hubFile) error {
			f.put(hubEntry{Name: name, Address: "http://100.64.0.9:7533", Key: "ssh-ed25519 AAAA"})
			return nil
		})
	}
	// b has pulled and committed its entry when a pushes its own.
	beforeHubPush = func() {
		beforeHubPush = func() {}
		if err := add(a, "alice-hub"); err != nil {
			t.Errorf("a's join: %v", err)
		}
	}
	t.Cleanup(func() { beforeHubPush = func() {} })
	if err := add(b, "bob-hub"); err != nil {
		t.Fatalf("b's join: %v", err)
	}
	f, err := readHubs(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Hubs) != 2 || f.Hubs[0].Name != "alice-hub" || f.Hubs[1].Name != "bob-hub" {
		t.Fatalf("hubs = %+v; want alice-hub then bob-hub", f.Hubs)
	}
	// The same entry again commits nothing and takes back nothing.
	head := func() string {
		out, _ := exec.Command("git", "-C", b, "rev-parse", "HEAD").Output()
		return strings.TrimSpace(string(out))
	}
	before := head()
	beforeHubPush = func() { t.Error("pushed with nothing committed") }
	if err := updateHubs(t.Context(), b, "chore(config): add hub bob-hub", func(f *hubFile) error {
		f.put(f.Hubs[1])
		return nil
	}); err != nil || head() != before {
		t.Fatalf("an unchanged list = %v, HEAD %s; want nil and HEAD %s", err, head(), before)
	}
	beforeHubPush = func() {}
	tracked, _ := repo.Tracked(t.Context(), b)
	for _, name := range tracked {
		if name == "notes.txt" {
			t.Fatal("the untracked file went in the commit")
		}
	}
	if err := updateHubs(t.Context(), b, "chore(config): remove hub alice-hub", func(f *hubFile) error {
		f.remove("alice-hub")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	gitIn(t, a, "pull", "-q", "--ff-only")
	f, _ = readHubs(a)
	if len(f.Hubs) != 1 || f.Hubs[0].Name != "bob-hub" {
		t.Fatalf("a sees %+v; want only bob-hub", f.Hubs)
	}
}

func TestReadHubsRefusesANewerFormat(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, hubFileName), []byte("format: 9\nhubs: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readHubs(dir); err == nil {
		t.Fatal("a newer hub.yml was read")
	}
	f, err := readHubs(t.TempDir())
	if err != nil || len(f.Hubs) != 0 {
		t.Fatalf("no hub.yml = %+v, %v; want an empty list", f, err)
	}
}

func TestHubEventsTurnsTheStreamIntoJSONLines(t *testing.T) {
	freshState(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Devmachine-Signature") == "" {
			http.Error(w, "unsigned", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, ": ping\n\nevent: machine\ndata: {\"name\":\"server\",\"online\":true}\n\nevent: stats\ndata: {\"name\":\"server\",\"stats\":{}}\n\n")
	}))
	defer srv.Close()
	var buf bytes.Buffer
	err := followEvents(t.Context(), &options{}, srv.URL, "/v1/events", json.NewEncoder(&buf))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"data":{"connected":true},"type":"hub"}
{"data":{"name":"server","online":true},"type":"machine"}
{"data":{"name":"server","stats":{}},"type":"stats"}
`
	if buf.String() != want {
		t.Fatalf("got:\n%s", buf.String())
	}
}

func TestHubEventsStopsOnARefusal(t *testing.T) {
	freshState(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"kind":"unauthorized"}}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	err := followEvents(t.Context(), &options{}, srv.URL, "/v1/events", json.NewEncoder(io.Discard))
	if !errors.Is(err, errHubRefused) {
		t.Fatalf("err = %v", err)
	}
}

func TestHubGetAsksTheNextHubWhenOneIsDown(t *testing.T) {
	freshState(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"from":"second"}`)
	}))
	defer srv.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close()
	dir := writeConfigDir(t, twoMacsConfig)
	if err := writeHubs(dir, hubFile{Hubs: []hubEntry{
		{Name: "alice-hub", Address: downURL, Key: "ssh-ed25519 AAAA"},
		{Name: "bob-hub", Address: srv.URL, Key: "ssh-ed25519 AAAA"},
	}}); err != nil {
		t.Fatal(err)
	}
	out, err := execute(t, "--config", dir, "hub", "get", "/v1/health")
	if err != nil || !strings.Contains(out, "second") {
		t.Fatalf("hub get = %q, %v; want the second hub's answer", out, err)
	}
}

func TestMachinesListTheirConnectedSentinels(t *testing.T) {
	reg := hub.NewRegistry(hub.NewBroker())
	reg.AttachSentinel(hub.Sentinel{Name: "main.web", Machine: "main", Workspace: "web"})
	reg.AttachSentinel(hub.Sentinel{Name: "main", Machine: "main"})
	rows, _ := withSentinels([]map[string]any{{"name": "main"}, {"name": "other"}}, reg)
	list := rows.([]map[string]any)
	if fmt.Sprint(list[0]["sentinels"]) != "[main main.web]" {
		t.Fatalf("main = %v", list[0])
	}
	if _, ok := list[1]["sentinels"]; ok {
		t.Fatalf("a machine with no sentinel listed some: %v", list[1])
	}
}

func TestRetiringWaitsForEveryHubToSeeTheWorkspacesSentinels(t *testing.T) {
	t.Setenv(device.EnvVar, t.TempDir())
	listed := `["main.web"]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"machines":[{"name":"main","sentinels":` + listed + `}]}`))
	}))
	defer srv.Close()
	old := sentinelsWait
	sentinelsWait = 500 * time.Millisecond
	defer func() { sentinelsWait = old }()
	err := waitForSentinels(context.Background(), "main", []string{"main.web", "main.api"}, []string{srv.URL})
	if err == nil || !strings.Contains(err.Error(), "main.api") {
		t.Fatalf("retiring went on with api's sentinel unseen: %v", err)
	}
	listed = `["main.web","main.api"]`
	if err := waitForSentinels(context.Background(), "main", []string{"main.web", "main.api"}, []string{srv.URL}); err != nil {
		t.Fatal(err)
	}
}
