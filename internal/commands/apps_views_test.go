package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/apps"
	"github.com/mydevmachine/devmachine/internal/packages"
)

// hubConfig has the example views package in the release and on a machine,
// and answers for that machine by running the package's own entrypoint here.
func hubConfig(t *testing.T) (string, *[][]string) {
	t.Helper()
	dir := widgetConfig(t)
	release := filepath.Join(packages.CacheDir(dir, "v40"), "packages")
	fixture := filepath.Join("..", "apps", "testdata", "packages", "acme-hub")
	if err := os.CopyFS(filepath.Join(release, "acme-hub"), os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	writeCommandFile(t, filepath.Join(dir, "config.yml"),
		"machines:\n  - name: main\n    hosts: [203.0.113.10]\n    user: root\n    packages: [acme-hub]\npackages: v40\n")
	entrypoint, err := filepath.Abs(filepath.Join(fixture, "bin", "hub"))
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	calls := &[][]string{}
	previous := runViewCommand
	runViewCommand = func(ctx context.Context, _ *options, _ string, entry apps.Entry, words []string, stdin string) (string, string, error) {
		*calls = append(*calls, append([]string{entry.Package, stdin}, words...))
		var out, errOut bytes.Buffer
		run := exec.CommandContext(ctx, "python3", append([]string{entrypoint}, words...)...)
		run.Env = append(os.Environ(), "ACME_HUB_STATE="+state)
		run.Stdin, run.Stdout, run.Stderr = strings.NewReader(stdin), &out, &errOut
		err := run.Run()
		return out.String(), errOut.String(), err
	}
	t.Cleanup(func() { runViewCommand = previous })
	return dir, calls
}

func viewsCall(t *testing.T, dir, stdin string, args ...string) map[string]any {
	t.Helper()
	out, err := executeWithInput(t, stdin, append([]string{"--config", dir, "apps"}, args...)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var answer map[string]any
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return answer
}

func TestAppsListCarriesAViewsScreenWhole(t *testing.T) {
	dir, _ := hubConfig(t)
	hub, ok := listApps(t, dir).Find("acme-hub/hub")
	if !ok || !hub.Available || hub.Screen.Kind != "views" || hub.Screen.Views == nil || len(hub.Screen.Views.Tabs) != 3 ||
		hub.Screen.Views.Forms["connect"].Submit.Await == nil || hub.Screen.Machine != "main" || len(hub.Screen.Machines) != 1 {
		t.Fatalf("got %+v", hub)
	}
}

func TestAppsDataReadsASourceWhereThePackageIs(t *testing.T) {
	dir, calls := hubConfig(t)
	answer := viewsCall(t, dir, "", "data", "acme-hub/hub", "connectors")
	list, _ := answer["data"].([]any)
	if answer["ok"] != true || len(list) != 44 || answer["total"] != float64(44) || answer["more"] != false {
		t.Fatalf("got %v", answer)
	}
	if got := (*calls)[0]; strings.Join(got, "|") != "acme-hub||connectors|--search=|--installed=|--origin=|--page=|--limit=" {
		t.Fatalf("got %q", got)
	}
	paged := viewsCall(t, dir, `{"list": {"search": "feed", "page": 2, "limit": 15}, "filter": {"origin": "catalog"}}`, "data", "acme-hub/hub", "connectors")
	if rows, _ := paged["data"].([]any); len(rows) != 15 || paged["total"] != float64(40) || paged["more"] != true ||
		rows[0].(map[string]any)["id"] != "feed-16" {
		t.Fatalf("got %v", paged)
	}

	keys := viewsCall(t, dir, "", "data", "acme-hub/hub", "keys")
	if list, _ := keys["data"].([]any); len(list) != 1 {
		t.Fatalf("the list under `items` was not read: %v", keys)
	}

	one := viewsCall(t, dir, `{"item": {"id": "mail; rm -rf /"}}`, "data", "acme-hub/hub", "connector")
	if one["ok"] != false || !strings.Contains(one["message"].(string), "no connector named mail; rm -rf /") {
		t.Fatalf("got %v", one)
	}
	if got := (*calls)[3]; len(got) != 4 || got[3] != "mail; rm -rf /" {
		t.Fatalf("a value did not stay one argument: %q", got)
	}
}

func TestAppsRunSendsAFormToTheCommandOnItsInputAndPrintsItsAnswer(t *testing.T) {
	dir, calls := hubConfig(t)
	made := viewsCall(t, dir, `{"values": {"label": "phone", "scope": "read"}}`, "run", "acme-hub/hub", "forms.new-key.submit")
	result, _ := made["result"].(map[string]any)
	if made["ok"] != true || result["title"] != "Your new key" || len(result["fields"].([]any)) != 2 {
		t.Fatalf("got %v", made)
	}
	if got := (*calls)[0]; len(got) != 3 || got[2] != "key-new" || !strings.Contains(got[1], `"label": "phone"`) {
		t.Fatalf("got %q", got)
	}

	refused := viewsCall(t, dir, `{"values": {"label": "laptop"}}`, "run", "acme-hub/hub", "forms.new-key.submit")
	if refused["ok"] != false || refused["errors"].(map[string]any)["label"] != "There is already a key called laptop." {
		t.Fatalf("got %v", refused)
	}
}

func TestAppsRunNeverPutsASecretInAnArgument(t *testing.T) {
	dir, calls := hubConfig(t)
	sent := `{"item": {"id": "warehouse"}, "values": {"label": "Warehouse", "token": "s3cret-value"}}`
	viewsCall(t, dir, sent, "run", "acme-hub/hub", "forms.configure.submit")
	got := (*calls)[0]
	if strings.Join(got[2:], " ") != "configure warehouse" || !strings.Contains(got[1], "s3cret-value") {
		t.Fatalf("got %q", got)
	}
}

func TestAppsRunWaitsOnASecondCommand(t *testing.T) {
	dir, _ := hubConfig(t)
	item := `{"item": {"id": "mail"}}`
	started := viewsCall(t, dir, item, "run", "acme-hub/hub", "forms.connect.submit")
	if started["ok"] != true || started["url"] != "https://example.com/signin/mail" {
		t.Fatalf("got %v", started)
	}
	waited := viewsCall(t, dir, item, "run", "acme-hub/hub", "forms.connect.submit", "--await")
	if waited["ok"] != true || waited["done"] != true || waited["item"].(map[string]any)["status"] != "connected" {
		t.Fatalf("got %v", waited)
	}
	never := viewsCall(t, dir, `{"item": {"id": "wiki"}}`, "run", "acme-hub/hub", "forms.connect.submit", "--await")
	if never["done"] != false {
		t.Fatalf("got %v", never)
	}
}

func TestAppsRunRefusesWhatIsNotAnActionThatRuns(t *testing.T) {
	dir, _ := hubConfig(t)
	for path, want := range map[string]string{
		"tabs.connectors.row.9":   "is not an action of this screen",
		"tabs.connectors.row.3":   "runs no command",
		"tabs.keys.row.0 --await": "does not wait for anything",
		"forms.nothing.submit":    "is not an action of this screen",
	} {
		_, err := executeWithInput(t, "", append([]string{"--config", dir, "apps", "run", "acme-hub/hub"}, strings.Fields(path)...)...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", path, err)
		}
	}
	if _, err := executeWithInput(t, "", "--config", dir, "apps", "data", "acme-hub/hub", "nothing"); err == nil {
		t.Fatal("a source that is not there was read")
	}
}

func TestOneOfYourOwnAppsRunsAProgramOnThisComputer(t *testing.T) {
	dir := widgetConfig(t)
	writeCommandFile(t, filepath.Join(dir, "notes.json"), `[{"id": "1", "title": "Buy milk"}]`)
	writeCommandFile(t, filepath.Join(dir, "apps", "notes.yml"), "format: 1\nname: notes\ntitle: Notes\nscreen:\n  kind: views\n"+
		"  sources:\n    notes: {run: \"cat notes.json\"}\n"+
		"  tabs:\n    - {id: notes, title: Notes, view: list, source: notes, row: {title: \"{title}\"}}\n")
	answer := viewsCall(t, dir, "", "data", "notes", "notes")
	list, _ := answer["data"].([]any)
	if answer["ok"] != true || len(list) != 1 || list[0].(map[string]any)["title"] != "Buy milk" {
		t.Fatalf("got %v", answer)
	}
}

type neverEnds struct{}

func (neverEnds) Read([]byte) (int, error) { select {} }

func TestAppsDataDoesNotWaitOnAnInputItDoesNotNeed(t *testing.T) {
	dir, _ := hubConfig(t)
	cmd := NewRootCmd()
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetIn(neverEnds{})
	cmd.SetArgs([]string{"--config", dir, "apps", "data", "acme-hub/hub", "keys"})
	done := make(chan error, 1)
	go func() { done <- cmd.Execute() }()
	select {
	case err := <-done:
		if err != nil || !strings.Contains(out.String(), `"ok": true`) {
			t.Fatalf("%v\n%s", err, out.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("it waited on an input that never ends")
	}
}
