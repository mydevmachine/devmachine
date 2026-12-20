package commands

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/pair"
	"github.com/mydevmachine/devmachine/internal/serve"
)

// pairingHub is a hub with pairing on that trusts what the configuration's
// auth.yml says, and a principal device that trusts that hub.
func pairingHub(t *testing.T) (cfg string, srv *httptest.Server) {
	t.Helper()
	cfg = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "config.yml"), []byte("machines: []\nworkspaces: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVMACHINE_CONFIG", cfg)
	t.Setenv(device.EnvVar, t.TempDir())
	if _, err := execute(t, "auth", "join"); err != nil {
		t.Fatal(err)
	}
	hubState := t.TempDir()
	signer, err := device.Key(hubState)
	if err != nil {
		t.Fatal(err)
	}
	store, err := pair.Open(hubState)
	if err != nil {
		t.Fatal(err)
	}
	srv = httptest.NewServer(serve.Handler(nil, serve.Options{
		Devices: func() (auth.File, error) { return auth.Read(cfg) },
		Pair:    &serve.PairOptions{Store: store, Signer: signer},
	}))
	t.Cleanup(srv.Close)
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	hubs := "format: 1\nhubs:\n  - name: test-hub\n    address: " + srv.URL + "\n    key: " + key + "\n"
	if err := os.WriteFile(filepath.Join(cfg, hubFileName), []byte(hubs), 0o600); err != nil {
		t.Fatal(err)
	}
	old := pairPoll
	pairPoll = 20 * time.Millisecond
	t.Cleanup(func() { pairPoll = old })
	return cfg, srv
}

func TestAMachineJoinsWithItsOneLineAndRunsItsSentinelOnceApproved(t *testing.T) {
	cfg, srv := pairingHub(t)
	out, err := execute(t, "pair", "new", "--machine", "acme-01", "--format", "json")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var made struct{ Link, Command string }
	if err := json.Unmarshal([]byte(out), &made); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(made.Command, "install.sh | sh && sudo") || !strings.Contains(made.Command, made.Link) {
		t.Fatalf("the one line: %q", made.Command)
	}

	sentinelState := t.TempDir()
	installed := make(chan hubTarget, 1)
	seams(t, func() int { return 0 }, sentinelState, func(_ context.Context, h hubTarget) error {
		installed <- h
		return nil
	})
	joined := make(chan error, 1)
	var joinOut string
	go func() {
		var err error
		joinOut, err = execute(t, "pair", "join", "--yes", made.Link)
		joined <- err
	}()

	var req pair.Request
	deadline := time.Now().Add(5 * time.Second)
	for {
		reqs, err := pendingRequests(context.Background(), &options{configDir: cfg}, "")
		if err == nil && len(reqs) == 1 {
			req = reqs[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the machine never asked: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	line, _ := device.PublicKey(sentinelState)
	if req.Name != "acme-01" || req.Role != auth.Sentinel || req.Key != line {
		t.Fatalf("the request: %+v", req)
	}
	link, _ := pair.ParseLink(made.Link)
	code := pair.Code(link.Secret, line, auth.Sentinel, "acme-01")
	if out, err := execute(t, "pair", "approve", req.ID, "--code", "000 000"); err == nil || strings.Contains(out+err.Error(), code) {
		t.Fatalf("a wrong code was taken, or told the right one: %v %s", err, out)
	}
	if out, err := execute(t, "pair", "approve", req.ID, "--code", code); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	select {
	case err := <-joined:
		if err != nil {
			t.Fatalf("%v: %s", err, joinOut)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("join never finished")
	}
	if !strings.Contains(joinOut, "Code: "+code) {
		t.Fatalf("the machine did not show its code: %s", joinOut)
	}
	h := <-installed
	if h.URL != srv.URL || !strings.HasPrefix(h.Key, "ssh-ed25519 ") {
		t.Fatalf("installed for %+v", h)
	}
	f, _ := auth.Read(cfg)
	d, ok := f.Named("acme-01")
	if !ok || d.Role != auth.Sentinel || strings.TrimSpace(d.Key) != line {
		t.Fatalf("acme-01 trusted as %+v, %v", d, ok)
	}
	if st, _ := device.Load(sentinelState); st.Name != "acme-01" {
		t.Fatalf("the sentinel is named %q", st.Name)
	}
}

func TestAMachineJoinNeedsRootAndAYes(t *testing.T) {
	_, _ = pairingHub(t)
	out, err := execute(t, "pair", "new", "--machine", "acme-02", "--format", "json")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var made struct{ Link string }
	_ = json.Unmarshal([]byte(out), &made)
	seams(t, func() int { return 501 }, t.TempDir(), nil)
	if _, err := execute(t, "pair", "join", made.Link); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatalf("a join without root: %v", err)
	}
	seams(t, func() int { return 0 }, t.TempDir(), nil)
	if _, err := execute(t, "pair", "join", made.Link); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("a join nobody accepted: %v", err)
	}
	old := joinConfirmInput
	joinConfirmInput = func(*cobra.Command) (io.Reader, bool) { return strings.NewReader("n\n"), true }
	t.Cleanup(func() { joinConfirmInput = old })
	if _, err := execute(t, "pair", "join", made.Link); err == nil || !strings.Contains(err.Error(), "not enrolled") {
		t.Fatalf("a declined join: %v", err)
	}
}

func TestAMachineAlreadyTrustedCannotJoinAgain(t *testing.T) {
	cfg, _ := pairingHub(t)
	f, _ := auth.Read(cfg)
	f.Devices[0].Name = "acme-03"
	if err := auth.Write(cfg, f); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "pair", "new", "--machine", "acme-03", "--name", "x"); err == nil {
		t.Fatal("--machine and --name were both taken")
	}
	out, err := execute(t, "pair", "new", "--machine", "acme-03", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var made struct{ Link string }
	_ = json.Unmarshal([]byte(out), &made)
	seams(t, func() int { return 0 }, t.TempDir(), func(context.Context, hubTarget) error {
		t.Error("a refused machine installed its sentinel")
		return nil
	})
	if _, err := execute(t, "pair", "join", "--yes", made.Link); err == nil || !strings.Contains(err.Error(), "already trusted") {
		t.Fatalf("a machine already trusted joined: %v", err)
	}
}

func seams(t *testing.T, euid func() int, state string, install func(context.Context, hubTarget) error) {
	t.Helper()
	oldEuid, oldState, oldInstall := geteuid, machineStateDir, installMachine
	geteuid, machineStateDir = euid, func() string { return state }
	if install != nil {
		installMachine = install
	}
	t.Cleanup(func() { geteuid, machineStateDir, installMachine = oldEuid, oldState, oldInstall })
}

func TestAnApprovalTheHubDidNotSignIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"state":"approved","signature":"AAAA"}`)
	}))
	defer srv.Close()
	signer, _ := device.Key(t.TempDir())
	hub, _ := device.Key(t.TempDir())
	_, err := waitPairState(context.Background(), signer, hub.PublicKey(), srv.URL, "id-1", time.Now().Add(time.Minute))
	if err == nil || !strings.Contains(err.Error(), "not signed") {
		t.Fatalf("an unsigned approval was taken: %v", err)
	}
}

func TestTheSentinelsStateIsNeverALinkOrAFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := rootOnlyDir(filepath.Join(dir, "link")); err == nil {
		t.Fatal("a link was taken as the sentinel's state")
	}
	made := filepath.Join(dir, "state")
	if err := os.MkdirAll(made, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := rootOnlyDir(made); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(made); info.Mode().Perm() != 0o700 {
		t.Fatalf("the state is %v", info.Mode().Perm())
	}
}

func TestOnlyTheDeviceThatMadeTheTicketApprovesIt(t *testing.T) {
	cfg, _ := pairingHub(t)
	out, err := execute(t, "pair", "new", "--machine", "acme-03", "--format", "json")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var made struct{ Link string }
	_ = json.Unmarshal([]byte(out), &made)
	sentinelState := t.TempDir()
	seams(t, func() int { return 0 }, sentinelState, func(context.Context, hubTarget) error { return nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	go func() {
		defer close(done)
		cmd := NewRootCmd()
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"pair", "join", "--yes", made.Link})
		_ = cmd.ExecuteContext(ctx)
	}()
	var req pair.Request
	deadline := time.Now().Add(5 * time.Second)
	for {
		reqs, err := pendingRequests(context.Background(), &options{configDir: cfg}, "")
		if err == nil && len(reqs) == 1 {
			req = reqs[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the machine never asked: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	link, _ := pair.ParseLink(made.Link)
	code := pair.Code(link.Secret, req.Key, req.Role, req.Name)
	path, _ := pairTicketsPath()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "pair", "approve", req.ID, "--code", code); err == nil || !strings.Contains(err.Error(), "did not make the ticket") {
		t.Fatalf("a device without the ticket's secret approved it: %v", err)
	}
}

func TestRootOwnedParentsRefusesAFolderAnotherAccountOwns(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root owns the temporary folder")
	}
	mine := filepath.Join(t.TempDir(), "libexec")
	if err := os.Mkdir(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rootOwnedParents(filepath.Join(mine, "devmachine")); err == nil || !strings.Contains(err.Error(), "belongs to another account") {
		t.Fatalf("a folder this account owns was taken as root's: %v", err)
	}
	if err := rootOwnedParents("/usr/bin/not-made/devmachine"); err != nil {
		t.Fatalf("root's own folders, with one not made yet, were refused: %v", err)
	}
}
