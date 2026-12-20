package sentinel

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// loadSeen is a replay guard holding the changes path says were run while
// their signatures can still be in time, and rewrites path without the rest.
func loadSeen(path string, now time.Time) *auth.ReplayGuard {
	g := &auth.ReplayGuard{}
	if path == "" {
		return g
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return g
	}
	var kept bytes.Buffer
	scan := bufio.NewScanner(bytes.NewReader(body))
	for scan.Scan() {
		at, key, ok := strings.Cut(scan.Text(), "\t")
		seconds, err := strconv.ParseInt(at, 10, 64)
		if !ok || err != nil || now.Sub(time.Unix(seconds, 0)) > 2*auth.MaxSkew {
			continue
		}
		g.Fresh(key, time.Unix(seconds, 0))
		kept.WriteString(scan.Text() + "\n")
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, kept.Bytes(), 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
	return g
}

// keepSeen notes a change as run before it runs, so a restart cannot run it
// twice.
func keepSeen(path, key string, now time.Time) error {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(f, "%d\t%s\n", now.Unix(), key); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
