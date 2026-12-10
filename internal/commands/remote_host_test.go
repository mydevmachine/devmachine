package commands

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/hostkeys"
	"github.com/mydevmachine/devmachine/internal/packages"
)

const remoteTestKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIexamplekeyexamplekeyexamplekeyexamplekeyexa devmachine-remote"

// remoteConfig is two machines, a Remote on one of them, and three ordinary
// workspaces, with both packages written as local ones.
func remoteConfig(t *testing.T) string {
	t.Helper()
	dir := configWith(t, "machines:\n"+
		"  - name: office\n    hosts: [100.64.0.7]\n    packages: [secret-thing]\n"+
		"  - name: main\n    hosts: [203.0.113.10]\n    port: 2222\n"+
		"  - name: other\n    hosts: [203.0.113.11]\n"+
		"workspaces:\n"+
		"  - name: devmachine-remote\n    machine: office\n    packages: [devmachine-remote]\n"+
		"  - name: alice\n    machine: main\n"+
		"  - name: bob\n    machine: main\n"+
		"  - name: carol\n    machine: other\n")
	write := func(name, manifest string) {
		pkgDir := filepath.Join(packages.LocalDir(dir), name)
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(packages.ManifestPath(pkgDir), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("devmachine-remote", "format: 1\nname: devmachine-remote\nscope: workspace\nsummary: A Remote, for a test.\n")
	write("secret-thing", "format: 1\nname: secret-thing\nscope: machine\nsummary: What a Remote must not learn.\n")
	write("devmachine-remote-gate", "format: 1\nname: devmachine-remote-gate\nscope: workspace\nsummary: The gate, for a test.\n"+
		"variables:\n  remotes:\n    summary: The Remotes let in.\n    type: list\n    default: []\n    items:\n      fields:\n"+
		"        name: {summary: Its name., required: true}\n        key: {summary: Its key., required: true}\n"+
		"        from: {summary: Its address., required: true}\n")

	store, err := hostkeys.Open(filepath.Join(dir, config.KnownHostsFileName))
	if err != nil {
		t.Fatal(err)
	}
	for name, port := range map[string]int{"office": 22, "main": 2222, "other": 22} {
		if err := store.Put(name, port, commandHostKey(t)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// remoteAnswers stands in for the Remote: it answers the package's commands
// and keeps what it was sent.
type remoteAnswers struct {
	status  remoteStatus
	asked   [][]string
	sent    [][]byte
	pairErr error
}

func standInRemote(t *testing.T) *remoteAnswers {
	t.Helper()
	r := &remoteAnswers{status: remoteStatus{Version: "1.2.3", Port: 7433, Running: true, PublicKey: remoteTestKey}}
	r.status.Tailnet.Name = "office.example.ts.net"
	r.status.Tailnet.Addresses = []string{"100.64.0.7", "fd7a:115c:a1e0::7"}
	t.Cleanup(swap(&askRemote, func(_ context.Context, _ *options, host config.Workspace, args ...string) (string, error) {
		r.asked = append(r.asked, append([]string{host.Name}, args...))
		switch args[0] {
		case "status":
			b, _ := json.Marshal(r.status)
			return string(b), nil
		case "pair":
			if r.pairErr != nil {
				return "", r.pairErr
			}
			return `{"name":"` + args[1] + `","token":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}`, nil
		}
		return "", nil
	}))
	t.Cleanup(swap(&sendRemoteConfig, func(_ context.Context, _ *options, _ config.Workspace, archive []byte) error {
		r.sent = append(r.sent, archive)
		return nil
	}))
	return r
}

func unpack(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Mode != 0o600 {
			t.Fatalf("%s is packed as %o", h.Name, h.Mode)
		}
		b, _ := io.ReadAll(tr)
		files[h.Name] = string(b)
	}
}

func TestRemoteAllowWritesTheGateAndSendsTheRemoteOnlyWhatItMayUse(t *testing.T) {
	dir := remoteConfig(t)
	r := standInRemote(t)
	out, err := execute(t, "--config", dir, "remote", "allow", "alice")
	if err != nil {
		t.Fatal(err, out)
	}

	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	alice, _ := cfg.Workspace("alice")
	got := gateRemotes(alice)
	want := gateRemote{Name: "devmachine-remote", Key: remoteTestKey, From: "100.64.0.7,fd7a:115c:a1e0::7"}
	if len(got) != 1 || got[0] != want || !letsIn(alice, "devmachine-remote") {
		t.Fatalf("alice lets in %+v with packages %v", got, alice.Packages)
	}
	if bob, _ := cfg.Workspace("bob"); letsIn(bob, "devmachine-remote") {
		t.Fatal("bob was not asked for and lets the Remote in")
	}

	if len(r.sent) != 1 {
		t.Fatalf("the configuration was sent %d times", len(r.sent))
	}
	files := unpack(t, r.sent[0])
	sent := files["config.yml"]
	for _, wanted := range []string{"name: alice", "name: main", "203.0.113.10", "port: 2222"} {
		if !strings.Contains(sent, wanted) {
			t.Fatalf("the Remote's configuration lacks %q:\n%s", wanted, sent)
		}
	}
	for _, never := range []string{"bob", "carol", "other", "203.0.113.11", "office", "secret-thing", "packages", "settings", "AAAA"} {
		if strings.Contains(sent, never) {
			t.Fatalf("the Remote was told about %q:\n%s", never, sent)
		}
	}
	known := files["known_hosts"]
	if !strings.Contains(known, hostkeys.Lookup("main", 2222)) || strings.Contains(known, hostkeys.Lookup("other", 22)) {
		t.Fatalf("the host keys sent are not those of the machines it reaches:\n%s", known)
	}
	if !strings.Contains(out, "devmachine-remote now knows alice.") || !strings.Contains(out, "devmachine sync --workspace alice") {
		t.Fatalf("got %q", out)
	}
}

func TestRemoteAllowTwiceKeepsOneEntryAndFromCanBeSaid(t *testing.T) {
	dir := remoteConfig(t)
	standInRemote(t)
	if out, err := execute(t, "--config", dir, "remote", "allow", "alice"); err != nil {
		t.Fatal(err, out)
	}
	if out, err := execute(t, "--config", dir, "remote", "allow", "alice", "--from", "192.0.2.5"); err != nil {
		t.Fatal(err, out)
	}
	cfg, _ := config.Load(dir)
	alice, _ := cfg.Workspace("alice")
	if got := gateRemotes(alice); len(got) != 1 || got[0].From != "192.0.2.5" {
		t.Fatalf("got %+v", got)
	}
}

func TestRemoteDenyTakesTheRemoteOutAndTellsItAtOnce(t *testing.T) {
	dir := remoteConfig(t)
	r := standInRemote(t)
	if out, err := execute(t, "--config", dir, "remote", "allow", "alice", "carol"); err != nil {
		t.Fatal(err, out)
	}
	out, err := execute(t, "--config", dir, "remote", "deny", "alice")
	if err != nil {
		t.Fatal(err, out)
	}
	cfg, _ := config.Load(dir)
	alice, _ := cfg.Workspace("alice")
	if letsIn(alice, "devmachine-remote") {
		t.Fatal("alice still lets the Remote in")
	}
	// The package stays with an empty list: that is what makes the next sync
	// take the key out of the account.
	if list, ok := alice.Settings[remoteGateSetting].([]any); !ok || len(list) != 0 {
		t.Fatalf("the list is %#v", alice.Settings[remoteGateSetting])
	}
	sent := unpack(t, r.sent[len(r.sent)-1])["config.yml"]
	if strings.Contains(sent, "alice") || !strings.Contains(sent, "carol") {
		t.Fatalf("the Remote now holds:\n%s", sent)
	}
	if _, err := execute(t, "--config", dir, "remote", "deny", "bob"); err == nil || !strings.Contains(err.Error(), "does not let") {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out, "devmachine sync --workspace alice") {
		t.Fatalf("got %q", out)
	}
}

func TestRemoteAllowRefusesWhatCannotWork(t *testing.T) {
	dir := remoteConfig(t)
	r := standInRemote(t)
	for want, args := range map[string][]string{
		`no workspace named "dave"`: {"dave"},
		"is the Remote itself":      {"devmachine-remote"},
	} {
		if _, err := execute(t, append([]string{"--config", dir, "remote", "allow"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: got %v", args, err)
		}
	}
	r.status.Tailnet.Addresses = nil
	if _, err := execute(t, "--config", dir, "remote", "allow", "alice"); err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("got %v", err)
	}
	r.status.PublicKey = ""
	if _, err := execute(t, "--config", dir, "remote", "allow", "alice"); err == nil || !strings.Contains(err.Error(), "has no key yet") {
		t.Fatalf("got %v", err)
	}
	if len(r.sent) != 0 {
		t.Fatal("a refused allow still sent a configuration")
	}
}

func TestRemoteCommandsSayWhenThereIsNoRemoteOrSeveral(t *testing.T) {
	standInRemote(t)
	none := configWith(t, sessionsConfig)
	if _, err := execute(t, "--config", none, "remote", "status"); err == nil || !strings.Contains(err.Error(), "no Remote is set up") {
		t.Fatalf("got %v", err)
	}
	dir := remoteConfig(t)
	body, _ := os.ReadFile(filepath.Join(dir, "config.yml"))
	more := string(body) + "  - name: second\n    machine: other\n    packages: [devmachine-remote]\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte(more), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "--config", dir, "remote", "status"); err == nil || !strings.Contains(err.Error(), "--remote") {
		t.Fatalf("got %v", err)
	}
	if out, err := execute(t, "--config", dir, "remote", "status", "--remote", "second"); err != nil || !strings.Contains(out, "second on other") {
		t.Fatalf("got %q (%v)", out, err)
	}
	if _, err := execute(t, "--config", dir, "remote", "status", "--remote", "alice"); err == nil || !strings.Contains(err.Error(), "is not a Remote") {
		t.Fatalf("got %v", err)
	}
}

func TestRemoteStatusSaysWhereItAnswersAndWhatItReaches(t *testing.T) {
	dir := remoteConfig(t)
	standInRemote(t)
	if out, err := execute(t, "--config", dir, "remote", "allow", "alice"); err != nil {
		t.Fatal(err, out)
	}
	out, err := execute(t, "--config", dir, "--format", "json", "remote", "status")
	if err != nil {
		t.Fatal(err, out)
	}
	var got struct {
		Remote, Machine, URL string
		Running              bool
		Workspaces, Clients  []string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err, out)
	}
	if got.URL != "https://office.example.ts.net:7433" || got.Machine != "office" || !got.Running ||
		strings.Join(got.Workspaces, ",") != "alice" {
		t.Fatalf("got %+v", got)
	}
	out, _ = execute(t, "--config", dir, "remote", "status")
	for _, want := range []string{"devmachine-remote on office", "running, CLI 1.2.3", "https://office.example.ts.net:7433", "alice"} {
		if !strings.Contains(out, want) {
			t.Fatalf("status lacks %q:\n%s", want, out)
		}
	}
}

func TestRemotePairShowsTheAddressAndTheTokenAndRevokeAsksTheRemote(t *testing.T) {
	dir := remoteConfig(t)
	r := standInRemote(t)
	out, err := execute(t, "--config", dir, "--format", "json", "remote", "pair", "phone")
	if err != nil {
		t.Fatal(err, out)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil || got["client"] != "phone" || len(got["token"]) != 64 ||
		got["url"] != "https://office.example.ts.net:7433" {
		t.Fatalf("got %q (%v)", out, err)
	}
	r.pairErr = errors.New("a client with that name already has a token: phone")
	if _, err := execute(t, "--config", dir, "remote", "pair", "phone"); err == nil || !strings.Contains(err.Error(), "already has a token") {
		t.Fatalf("got %v", err)
	}
	if out, err := execute(t, "--config", dir, "remote", "revoke", "phone"); err != nil || !strings.Contains(out, "phone can no longer call") {
		t.Fatalf("got %q (%v)", out, err)
	}
	last := r.asked[len(r.asked)-1]
	if strings.Join(last, " ") != "devmachine-remote revoke phone" {
		t.Fatalf("asked %v", last)
	}
}

func TestAMachineWithNoTrustedKeyIsNotSentToTheRemote(t *testing.T) {
	dir := remoteConfig(t)
	r := standInRemote(t)
	if err := os.Remove(filepath.Join(dir, config.KnownHostsFileName)); err != nil {
		t.Fatal(err)
	}
	_, err := execute(t, "--config", dir, "remote", "allow", "alice")
	if err == nil || !strings.Contains(err.Error(), "machines trust main") {
		t.Fatalf("got %v", err)
	}
	if len(r.sent) != 0 {
		t.Fatal("a configuration went out without the host key")
	}
}

func TestRemotePairDrawsACodeThatHoldsTheAddressAndTheToken(t *testing.T) {
	dir := remoteConfig(t)
	standInRemote(t)
	out, err := execute(t, "--config", dir, "remote", "pair", "phone", "--qr")
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "address  https://office.example.ts.net:7433") || !strings.Contains(out, "token    ") {
		t.Fatalf("the two lines are gone:\n%s", out)
	}
	drawn := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "\x1b[30;107m") && strings.HasSuffix(line, "\x1b[0m") {
			drawn++
		}
	}
	if drawn < 15 {
		t.Fatalf("no code was drawn (%d lines):\n%s", drawn, out)
	}
	if out, _ := execute(t, "--config", dir, "remote", "pair", "tablet"); strings.Contains(out, "\x1b[") {
		t.Fatalf("a code was drawn without --qr:\n%s", out)
	}
}

func TestPairingCodeIsTheObjectAClientReads(t *testing.T) {
	var got map[string]any
	if err := json.Unmarshal([]byte(pairingCode("https://office.example.ts.net:7433", "abc")), &got); err != nil {
		t.Fatal(err)
	}
	if got["devmachine-remote"] != float64(1) || got["address"] != "https://office.example.ts.net:7433" || got["token"] != "abc" {
		t.Fatalf("got %v", got)
	}
}

func TestWriteQRKeepsAMarginAndIsSquare(t *testing.T) {
	var b strings.Builder
	if err := writeQR(&b, pairingCode("https://office.example.ts.net:7433", strings.Repeat("a", 64))); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	first := strings.TrimSuffix(strings.TrimPrefix(lines[0], "\x1b[30;107m"), "\x1b[0m")
	if strings.TrimSpace(first) != "" {
		t.Fatalf("the first line is not margin: %q", first)
	}
	width := len([]rune(first))
	if rows := len(lines) * 2; rows != width && rows != width+1 {
		t.Fatalf("%d columns and %d rows", width, rows)
	}
}
