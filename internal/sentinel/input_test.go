package sentinel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/hub"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/upload"
)

// connected starts a hub and a sentinel that runs commands on this computer,
// and returns a client that reaches it through the hub.
func connected(t *testing.T, handle func(context.Context, hub.Request) hub.Response) Client {
	t.Helper()
	signer, f := sentinelKey(t)
	hubKey, _ := sentinelKey(t)
	reg := hub.NewRegistry(hub.NewBroker())
	reg.SetSigner(hubKey)
	address, stop := startHub(t, "", f, reg)
	t.Cleanup(stop)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if handle == nil {
		handle = Ops{Local: remote.Local(), Current: "me"}.Handle
	}
	go func() {
		_ = Run(ctx, Options{
			Hub: "http://" + address, Signer: signer, HubKey: hubKey.PublicKey(), Machine: "server", Handle: handle,
		})
	}()
	waitFor(t, "the sentinel to connect", func() bool { return reg.Online("server") })
	return Client{Hub: reg, Machine: "server"}
}

func TestAFileTooLongForARequestArrivesWholeThroughTheSentinel(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	c := connected(t, nil)
	body := make([]byte, 3<<20)
	if _, err := rand.Read(body); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	size := int64(len(body))
	path, err := upload.Send(context.Background(), c, upload.Request{
		Dir: "up", Stem: "photo", Ext: ".png", Mode: "0600", Size: &size, SHA256: hex.EncodeToString(sum[:]),
	}, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, body) || filepath.Dir(path) != filepath.Join(home, "up") {
		t.Fatalf("%s: %d bytes arrived (%v)", path, len(got), err)
	}
}

func TestShortTextInputStillTravelsInTheRequest(t *testing.T) {
	var ops []string
	c := connected(t, func(ctx context.Context, r hub.Request) hub.Response {
		ops = append(ops, r.Op)
		return Ops{Local: remote.Local(), Current: "me"}.Handle(ctx, r)
	})
	out, err := c.RunInput(context.Background(), "cat", strings.NewReader("hello\n"))
	if err != nil || out != "hello\n" || len(ops) != 1 || ops[0] != OpRun {
		t.Fatalf("got %q, %v, ops %v", out, err, ops)
	}
	out, err = c.RunInput(context.Background(), "wc -c", bytes.NewReader([]byte{0xff, 0x00}))
	if err != nil || strings.TrimSpace(out) != "2" || ops[1] != OpRunInput {
		t.Fatalf("binary input: got %q, %v, ops %v", out, err, ops)
	}
}

func TestASentinelThatDoesNotKnowInputsSaysToUpdateIt(t *testing.T) {
	listed := Capabilities
	Capabilities = nil
	t.Cleanup(func() { Capabilities = listed })
	c := connected(t, func(_ context.Context, r hub.Request) hub.Response {
		if r.Op == OpRunInput {
			return hub.Response{Kind: KindBadOp, Error: `this sentinel does not know the operation: "run.input"`}
		}
		return hub.Response{OK: true}
	})
	_, err := c.RunInput(context.Background(), "cat", strings.NewReader(strings.Repeat("x", InlineInput+1)))
	if !errors.Is(err, ErrOldSentinel) || !strings.Contains(err.Error(), "server") {
		t.Fatalf("got %v", err)
	}
}

func TestTheHubNeverSendsAnInputToASentinelThatDoesNotListIt(t *testing.T) {
	listed := Capabilities
	Capabilities = []string{CapFilesSave}
	t.Cleanup(func() { Capabilities = listed })
	var ops []string
	c := connected(t, func(_ context.Context, r hub.Request) hub.Response {
		ops = append(ops, r.Op)
		return hub.Response{OK: true}
	})
	reg := c.Hub.(*hub.Registry)
	waitFor(t, "the sentinel's list", func() bool { known, _ := reg.Capable("server", CapFilesSave); return known })
	_, err := c.RunInput(context.Background(), "cat", strings.NewReader(strings.Repeat("x", InlineInput+1)))
	if !errors.Is(err, ErrOldSentinel) || !strings.Contains(err.Error(), "server") || len(ops) != 0 {
		t.Fatalf("got %v, sent %v", err, ops)
	}
	if _, err := c.Run(context.Background(), "true"); err != nil || len(ops) != 1 || ops[0] != OpRun {
		t.Fatalf("a plain command: %v, sent %v", err, ops)
	}
}

func TestAFileThatBreaksOffIsRefusedAndLeavesNothingBehind(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	c := connected(t, nil)
	size := int64(InlineInput * 4)
	broken := io.MultiReader(strings.NewReader(strings.Repeat("x", InlineInput*2)), failing{})
	_, err = upload.Send(context.Background(), c, upload.Request{Dir: "up", Stem: "a", Mode: "0600", Size: &size}, broken)
	if err == nil {
		t.Fatal("a file that broke off was kept")
	}
	if left, _ := os.ReadDir(filepath.Join(home, "up")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("the phone went away") }
