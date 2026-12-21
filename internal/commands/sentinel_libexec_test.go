package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/remote"
)

func TestTheSentinelsFolderMustBeRootsAllTheWayUp(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a folder root made is root's")
	}
	dir := filepath.Join(t.TempDir(), "libexec", "devmachine")
	out, err := remote.Local().Run(context.Background(), "set -e\n"+placeLibexecIn(dir))
	if err == nil || !strings.Contains(out+err.Error(), "must belong to root") {
		t.Fatalf("installed under a folder that is not root's: %v %s", err, out)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	out, err = remote.Local().Run(context.Background(), "set -e\n"+placeLibexecIn(link))
	if err == nil || !strings.Contains(out+err.Error(), "is a link") {
		t.Fatalf("installed through a link: %v %s", err, out)
	}
}

func TestADownloadedReleaseMustMatchItsChecksums(t *testing.T) {
	body := []byte("a release")
	sum := sha256.Sum256(body)
	// The script removes its folder when it refuses, so each run gets its own.
	run := func(checksums string) error {
		tmp := filepath.Join(t.TempDir(), "release")
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "release.tar.gz"), body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "checksums.txt"), []byte(checksums), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := remote.Local().Run(context.Background(), "set -e\ntmp="+sentinelQuote(tmp)+
			"\nfile=devmachine_1.0.0_linux_arm64.tar.gz\n"+checkReleaseSum+"echo ok")
		return err
	}
	if err := run(hex.EncodeToString(sum[:]) + "  devmachine_1.0.0_linux_arm64.tar.gz\n"); err != nil {
		t.Fatalf("a matching release was refused: %v", err)
	}
	if err := run(strings.Repeat("0", 64) + "  devmachine_1.0.0_linux_arm64.tar.gz\n"); err == nil {
		t.Fatal("a release that does not match was installed")
	}
	if err := run(hex.EncodeToString(sum[:]) + "  another_file.tar.gz\n"); err == nil {
		t.Fatal("a release the checksums do not name was installed")
	}
}

func TestTheSentinelsFolderIsCheckedThroughALinkedParent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a folder root made is root's")
	}
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "usr-local")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	out, err := remote.Local().Run(context.Background(), "set -e\n"+placeLibexecIn(filepath.Join(link, "libexec", "devmachine")))
	// The folder the link points at is this user's, not root's.
	if err == nil || !strings.Contains(out+err.Error(), "must belong to root") || !strings.Contains(out+err.Error(), "sudo chown root") {
		t.Fatalf("installed through a linked parent: %v %s", err, out)
	}
}
