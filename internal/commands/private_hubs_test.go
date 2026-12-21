package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/config"
)

func TestASplitTakesTheHubsAddressesOutOfHubYml(t *testing.T) {
	n, a, b := splitNet(t)
	shared, _ := os.ReadFile(filepath.Join(a.dir, hubFileName))
	if !strings.Contains(string(shared), "format: 2") || strings.Contains(string(shared), "127.0.0.1") || !strings.Contains(string(shared), "main-hub") {
		t.Fatalf("hub.yml:\n%s", shared)
	}
	for _, d := range []string{a.dir, b.dir, n.hubs[0].dir, n.hubs[1].dir} {
		f, err := readHubs(d)
		if err != nil || len(f.Hubs) != 2 || f.Hubs[0].Address != n.hubs[0].url || f.Hubs[1].Address != n.hubs[1].url {
			t.Fatalf("%s reads the hubs as %+v, %v", d, f.Hubs, err)
		}
	}
	// A hub keeps reaching the other one, from the private layer.
	if peers := otherHubs(n.hubs[0].dir, n.hubs[0].key.PublicKey()); len(peers) != 1 || peers[0].Address != n.hubs[1].url {
		t.Fatalf("peers %+v", peers)
	}
}

func TestAHubThatHasNotGotTheLayerStillKnowsItsPeersKeys(t *testing.T) {
	n, a, _ := splitNet(t)
	fresh := t.TempDir()
	n.git(a, fresh)
	writeText(t, filepath.Join(fresh, config.FileName), mustReadFile(t, filepath.Join(a.dir, config.FileName)))
	if _, err := readHubs(fresh); err == nil || !strings.Contains(err.Error(), "config sync --hub") {
		t.Fatalf("got %v", err)
	}
	if readers := hubReaders(fresh, n.hubs[0].key.PublicKey())(); len(readers) != 1 {
		t.Fatalf("a hub without the layer lost its peers' keys: %d", len(readers))
	}
}

func TestTheHubsAddressesStayWhileAHubCannotFindThemElsewhere(t *testing.T) {
	n := newLayerNet(t, "main-hub", "office-hub")
	a := n.device("laptop", wholeConfig)
	n.hubs[1].oldHubs = true
	out := a.must(t, "config", "split", "--yes")
	if !strings.Contains(out, "stay in hub.yml") {
		t.Fatalf("split:\n%s", out)
	}
	shared, _ := os.ReadFile(filepath.Join(a.dir, hubFileName))
	if strings.Contains(string(shared), "format: 2") || !strings.Contains(string(shared), n.hubs[0].url) {
		t.Fatalf("hub.yml:\n%s", shared)
	}
	n.hubs[1].oldHubs = false
	plan := a.must(t, "config", "split")
	if !strings.Contains(plan, "main-hub") {
		t.Fatalf("plan:\n%s", plan)
	}
	a.must(t, "config", "split", "--yes")
	shared, _ = os.ReadFile(filepath.Join(a.dir, hubFileName))
	if !strings.Contains(string(shared), "format: 2") || strings.Contains(string(shared), n.hubs[0].url) {
		t.Fatalf("hub.yml after:\n%s", shared)
	}
}

func TestJoinPutsTheHubsAddressesBack(t *testing.T) {
	n, a, _ := splitNet(t)
	a.must(t, "config", "join")
	shared, _ := os.ReadFile(filepath.Join(a.dir, hubFileName))
	if strings.Contains(string(shared), "format: 2") || !strings.Contains(string(shared), n.hubs[1].url) {
		t.Fatalf("hub.yml:\n%s", shared)
	}
	if f, err := readHubs(a.dir); err != nil || len(f.Hubs) != 2 {
		t.Fatalf("%+v %v", f, err)
	}
	if config.IsSplit(a.dir) {
		t.Fatal("private.yml is still there")
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
