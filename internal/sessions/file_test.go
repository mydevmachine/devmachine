package sessions

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
)

var at = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func saveFiles(t *testing.T, c remote.Client, home string) {
	t.Helper()
	ctx := context.Background()
	body := strings.Repeat("\x00\xff\nline", 50000)
	file := func(size int) File {
		return File{Name: "it's a photo.png", Size: int64(size), Body: strings.NewReader(body), At: at}
	}
	for _, want := range []string{"it's a photo-20260102-030405.png", "it's a photo-20260102-030405-2.png"} {
		path, err := SaveFile(ctx, c, file(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(path) != want || !filepath.IsAbs(path) {
			t.Fatalf("landed at %q", path)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != body {
			t.Fatalf("%d bytes arrived (%v)", len(got), err)
		}
	}
	if _, err := SaveFile(ctx, c, file(len(body)+1)); !errors.Is(err, ErrCutShort) {
		t.Fatalf("a file cut short: %v", err)
	}
	left, err := os.ReadDir(filepath.Join(home, ".cache/devmachine/uploads"))
	if err != nil || len(left) != 2 {
		t.Fatalf("%d files left (%v)", len(left), err)
	}
}

// lineClient runs the whole command line in a shell, as sshd does for a key
// that opens one.
type lineClient struct {
	fakeClient
	home string
}

func (c *lineClient) RunInput(ctx context.Context, command string, stdin io.Reader) (string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Env = append(os.Environ(), "HOME="+c.home)
	cmd.Stdin = stdin
	out, err := cmd.Output()
	return string(out), err
}

func TestWithAShellAFileArrivesWhole(t *testing.T) {
	home := t.TempDir()
	saveFiles(t, &lineClient{home: home}, home)
}

func TestTheGateTakesNoFiles(t *testing.T) {
	c := Gated(&scriptClient{})
	_, err := SaveFile(context.Background(), c, File{Name: "a.png", Size: 1, Body: strings.NewReader("x"), At: at})
	if !errors.Is(err, ErrGated) {
		t.Fatalf("got %v", err)
	}
}

func TestAFileWithTheWrongHashIsNotKept(t *testing.T) {
	home := t.TempDir()
	c := &lineClient{home: home}
	_, err := SaveFile(context.Background(), c, File{
		Name: "a.png", Size: 1, Body: strings.NewReader("x"), At: at, SHA256: strings.Repeat("0", 64),
	})
	if err == nil {
		t.Fatal("a file whose hash differs was kept")
	}
	if left, _ := os.ReadDir(filepath.Join(home, ".cache/devmachine/uploads")); len(left) != 0 {
		t.Fatalf("%d files left", len(left))
	}
}

func TestANameThatIsAPathIsRefused(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "../a", "a\nb"} {
		if _, err := SaveFile(context.Background(), &scriptClient{}, File{Name: name, At: at}); !errors.Is(err, ErrBadFileName) {
			t.Fatalf("%q: got %v", name, err)
		}
	}
}
