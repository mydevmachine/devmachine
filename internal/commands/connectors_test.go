package commands

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
)

const connectorsConfig = "machines:\n  - name: main\n    hosts: [203.0.113.10]\n" +
	"  - name: box\n    hosts: [100.64.0.7]\n    packages: [connectors]\n"

type connectorsCallSeen struct {
	machine string
	stdin   string
	args    []string
}

// fakeConnectors answers for the machine: replies maps "METHOD /path" to
// what the entrypoint prints, and a reply holding "error" fails like one.
func fakeConnectors(t *testing.T, replies map[string]string) *[]connectorsCallSeen {
	t.Helper()
	var seen []connectorsCallSeen
	before, beforeOpen, beforePause := askConnectors, openInBrowser, connectorsPause
	t.Cleanup(func() { askConnectors, openInBrowser, connectorsPause = before, beforeOpen, beforePause })
	connectorsPause = time.Millisecond
	openInBrowser = func(string) error { return nil }
	askConnectors = func(_ context.Context, _ *options, m config.Machine, stdin string, args ...string) (string, error) {
		seen = append(seen, connectorsCallSeen{m.Name, stdin, args})
		key := strings.Join(args[1:], " ")
		if args[0] == "status" {
			key = "status"
		}
		reply, ok := replies[key]
		if !ok {
			t.Fatalf("unexpected call %q", key)
		}
		if strings.HasPrefix(reply, `{"error":{`) {
			return reply, errors.New("exit status 1")
		}
		return reply, nil
	}
	return &seen
}

func connectors(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	return execute(t, append([]string{"--config", dir, "connectors"}, args...)...)
}

func TestConnectorsFindsTheMachineThatHasThePackage(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	seen := fakeConnectors(t, map[string]string{"GET /api/v1/connections": `{"connections":[]}`})

	out, err := connectors(t, dir, "list")
	if err != nil {
		t.Fatal(err)
	}
	if (*seen)[0].machine != "box" {
		t.Fatalf("asked %q, want box", (*seen)[0].machine)
	}
	if !strings.Contains(out, "No connections") {
		t.Fatalf("got %q", out)
	}
}

func TestConnectorsSaysHowToInstallWhenNoMachineHasIt(t *testing.T) {
	dir := writeConfigDir(t, "machines:\n  - name: main\n    hosts: [203.0.113.10]\n")
	_, err := connectors(t, dir, "list")
	if err == nil || !strings.Contains(err.Error(), "devmachine packages add connectors --machine <machine>") {
		t.Fatalf("got %v", err)
	}
}

func TestConnectorsAsksWhichMachineWhenSeveralHaveIt(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig+"  - name: lab\n    hosts: [100.64.0.8]\n    packages: [connectors]\n")
	fakeConnectors(t, map[string]string{"GET /api/v1/groups": `{"groups":[]}`})

	if _, err := connectors(t, dir, "groups", "list"); err == nil || !strings.Contains(err.Error(), "box, lab") {
		t.Fatalf("got %v", err)
	}
	if _, err := execute(t, "--config", dir, "--machine", "lab", "connectors", "groups", "list"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "--config", dir, "--machine", "main", "connectors", "groups", "list"); err == nil ||
		!strings.Contains(err.Error(), "does not have the connectors package") {
		t.Fatalf("got %v", err)
	}
}

func TestConnectorsListPrintsATableAndTheSameFactsAsJSON(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	reply := `{"connections":[{"name":"linear-work","title":"Linear","origin":"catalog","catalog":"linear","status":"needs_auth",` +
		`"tools":{"total":0,"enabled":0},"groups":[]},{"name":"petstore","origin":"custom","catalog":null,"status":"connected",` +
		`"tools":{"total":19,"enabled":18},"groups":["work","personal"]}]}`
	fakeConnectors(t, map[string]string{
		"GET /api/v1/connections": reply,
		"GET /api/v1/connections?origin=custom&q=pet+%26+shop&status=needs_auth": `{"connections":[]}`,
	})

	out, err := connectors(t, dir, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"linear-work", "catalog (linear)", "needs auth", "petstore", "18/19", "work, personal"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	out, err = execute(t, "--config", dir, "--format", "json", "connectors", "list")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Connections []connectionRow `json:"connections"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Connections) != 2 {
		t.Fatalf("got %q (%v)", out, err)
	}
	if _, err := connectors(t, dir, "list", "--origin", "custom", "--status", "needs-auth", "pet", "&", "shop"); err != nil {
		t.Fatal(err)
	}
}

func TestConnectorsAddFromTheCatalogSendsOnlyTheEntryAndTheName(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	seen := fakeConnectors(t, map[string]string{
		"POST /api/v1/connections": `{"name":"linear-work","origin":"catalog","catalog":"linear","status":"needs_auth","tools":{}}`})

	out, err := connectors(t, dir, "add", "linear", "--name", "linear-work")
	if err != nil {
		t.Fatal(err)
	}
	if (*seen)[0].stdin != `{"catalog":"linear","name":"linear-work"}` {
		t.Fatalf("sent %q", (*seen)[0].stdin)
	}
	if !strings.Contains(out, "devmachine connectors connect linear-work") {
		t.Fatalf("got %q", out)
	}
}

func TestConnectorsAddYourOwnKeepsASecretOutOfTheWords(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	seen := fakeConnectors(t, map[string]string{
		"POST /api/v1/connections": `{"name":"pets","origin":"custom","status":"connected","tools":{"total":19,"enabled":19}}`})

	_, err := connectors(t, dir, "add", "--name", "pets", "--openapi", "https://pets.example.com/openapi.json",
		"--base-url", "https://pets.example.com", "--header", "X-Api-Key=s3cr3t")
	if err != nil {
		t.Fatal(err)
	}
	call := (*seen)[0]
	if strings.Contains(strings.Join(call.args, " "), "s3cr3t") {
		t.Fatalf("the secret is in the words: %q", call.args)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(call.stdin), &body); err != nil {
		t.Fatal(err)
	}
	if body["kind"] != "openapi" || body["spec_url"] != "https://pets.example.com/openapi.json" ||
		body["headers"].(map[string]any)["X-Api-Key"] != "s3cr3t" {
		t.Fatalf("sent %v", body)
	}
}

func TestConnectorsAddAnHTTPConnectionReadsItsEndpoints(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	seen := fakeConnectors(t, map[string]string{"POST /api/v1/connections": `{"name":"hooks","status":"connected","tools":{}}`})

	if _, err := connectors(t, dir, "add", "--name", "hooks", "--http", "https://hooks.example.com",
		"--endpoint", "ping=get /ping"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*seen)[0].stdin, `"endpoints":[{"method":"GET","name":"ping","path":"/ping"}]`) {
		t.Fatalf("sent %q", (*seen)[0].stdin)
	}
}

func TestConnectorsAddRefusesWhatDoesNotGoTogether(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, nil)
	for _, args := range [][]string{
		{"add"},
		{"add", "linear", "--mcp", "https://x.example.com/mcp"},
		{"add", "linear", "--header", "A=b"},
		{"add", "--mcp", "https://x.example.com/mcp"},
		{"add", "--name", "x", "--mcp", "https://x.example.com/mcp", "--openapi", "https://x.example.com/o.json"},
		{"add", "--name", "x", "--http", "https://x.example.com", "--endpoint", "ping"},
		{"add", "--name", "x", "--mcp", "https://x.example.com/mcp", "--header", "=v"},
	} {
		if _, err := connectors(t, dir, args...); err == nil {
			t.Fatalf("%v was accepted", args)
		}
	}
}

func TestConnectorsShowsTheServicesOwnRefusal(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{
		"GET /api/v1/connections/nope": `{"error":{"kind":"not_found","message":"no connection is called 'nope'"}}`})

	_, err := connectors(t, dir, "show", "nope")
	var refused *connectorsError
	if !errors.As(err, &refused) || refused.Kind != "not_found" || err.Error() != "no connection is called 'nope'" {
		t.Fatalf("got %v", err)
	}
}

func TestConnectorsConnectWaitsUntilTheSignInIsDone(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	looks := 0
	fakeConnectors(t, map[string]string{
		"POST /api/v1/connections/linear/connect": `{"connected":false,"url":"https://provider.example.com/authorize?x=1","redirect_url":"https://box.example.ts.net:7480/oauth/callback"}`,
	})
	inner := askConnectors
	askConnectors = func(ctx context.Context, o *options, m config.Machine, stdin string, args ...string) (string, error) {
		if strings.Join(args[1:], " ") == "GET /api/v1/connections/linear" {
			looks++
			if looks < 3 {
				return `{"name":"linear","status":"needs_auth","tools":{}}`, nil
			}
			return `{"name":"linear","status":"connected","tools":{"total":23,"enabled":23}}`, nil
		}
		return inner(ctx, o, m, stdin, args...)
	}

	out, err := connectors(t, dir, "connect", "linear")
	if err != nil {
		t.Fatal(err)
	}
	if looks != 3 || !strings.Contains(out, "https://provider.example.com/authorize?x=1") ||
		!strings.Contains(out, "linear is signed in, with 23 tools.") {
		t.Fatalf("looked %d times, got %q", looks, out)
	}
}

func TestConnectorsConnectGivesUpAfterItsTimeout(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{
		"POST /api/v1/connections/linear/connect": `{"connected":false,"url":"https://provider.example.com/authorize"}`,
		"GET /api/v1/connections/linear":          `{"name":"linear","status":"needs_auth","tools":{}}`,
	})
	_, err := connectors(t, dir, "connect", "linear", "--timeout", "20ms")
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("got %v", err)
	}
}

func TestConnectorsConnectSaysWhenItIsAlreadySignedIn(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{"POST /api/v1/connections/linear/connect": `{"connected":true,"url":null}`})
	out, err := connectors(t, dir, "connect", "linear")
	if err != nil || !strings.Contains(out, "already signed in") {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestConnectorsSetupSetSendsValuesOnTheInputAndNeverPrintsASecret(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	seen := fakeConnectors(t, map[string]string{"PUT /api/v1/setup/slack": `{"connection":"slack","title":"Slack","complete":true,` +
		`"redirect_url":"https://box.example.ts.net:7480/oauth/callback","instructions":["Create an app."],` +
		`"fields":[{"name":"client_id","label":"Client ID","secret":false,"required":true,"set":true,"value":"A1"},` +
		`{"name":"client_secret","label":"Client secret","secret":true,"required":true,"set":true}]}`})

	out, err := connectors(t, dir, "setup", "set", "slack", "client_id=A1", "client_secret=shh-9")
	if err != nil {
		t.Fatal(err)
	}
	call := (*seen)[0]
	if strings.Contains(strings.Join(call.args, " "), "shh-9") || !strings.Contains(call.stdin, `"client_secret":"shh-9"`) {
		t.Fatalf("sent %q with %q", call.args, call.stdin)
	}
	if strings.Contains(out, "shh-9") || !strings.Contains(out, "https://box.example.ts.net:7480/oauth/callback") ||
		!strings.Contains(out, "configured") {
		t.Fatalf("got %q", out)
	}
}

func TestConnectorsToolsAreTurnedOffByNameOrAll(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	seen := fakeConnectors(t, map[string]string{"PATCH /api/v1/connections/pets/tools": `{"tools":[` +
		`{"name":"addPet","enabled":false,"read_only":false,"description":"Add a pet"},{"name":"getPet","enabled":true,"read_only":true},` +
		`{"name":"odd","enabled":true,"read_only":null}]}`})

	out, err := connectors(t, dir, "tools", "disable", "pets", "addPet")
	if err != nil {
		t.Fatal(err)
	}
	if (*seen)[0].stdin != `{"disable":["addPet"]}` {
		t.Fatalf("sent %q", (*seen)[0].stdin)
	}
	for _, want := range []string{"addPet  no   no", "getPet  yes  yes", "odd     yes  unknown"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if _, err := connectors(t, dir, "tools", "enable", "pets", "--all"); err != nil || (*seen)[1].stdin != `{"enable":["*"]}` {
		t.Fatalf("sent %q, %v", (*seen)[1].stdin, err)
	}
	if _, err := connectors(t, dir, "tools", "enable", "pets"); err == nil {
		t.Fatal("no tool and no --all was accepted")
	}
}

func TestConnectorsGroupsAddChoosesAllReadOnlyOrNamedTools(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	group := `{"name":"work","url":"https://box.example.ts.net:7480/g/work/mcp","keys":[{"label":"laptop"}],` +
		`"connections":[{"name":"pets","mode":"specific","tools":2,"tool_names":["getPet","findPets"]}]}`
	seen := fakeConnectors(t, map[string]string{"PUT /api/v1/groups/work/connections/pets": group})

	for i, c := range []struct{ flag, want string }{
		{"", `{"tools":"all"}`}, {"read-only", `{"tools":"read-only"}`}, {"getPet, findPets", `{"tools":["getPet","findPets"]}`},
	} {
		args := []string{"groups", "add", "work", "pets"}
		if c.flag != "" {
			args = append(args, "--tools", c.flag)
		}
		out, err := connectors(t, dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		if (*seen)[i].stdin != c.want {
			t.Fatalf("sent %q, want %q", (*seen)[i].stdin, c.want)
		}
		if !strings.Contains(out, "getPet, findPets") || !strings.Contains(out, "/g/work/mcp") {
			t.Fatalf("got %q", out)
		}
	}
}

func TestConnectorsKeyIsShownOnceWithTheConfigThatHoldsIt(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{
		"POST /api/v1/groups/work/keys": `{"id":"k1","label":"laptop","prefix":"abcd","key":"cmd_abcd_secret","group":"work",` +
			`"url":"https://box.example.ts.net:7480/g/work/mcp","mcp_config":{"claude_code":"claude mcp add --transport http connectors-work https://box.example.ts.net:7480/g/work/mcp --header \"Authorization: Bearer cmd_abcd_secret\""}}`,
		"GET /api/v1/groups/work/keys": `{"keys":[{"id":"k1","label":"laptop","prefix":"abcd","created_at":"2026-01-01T00:00:00Z"}]}`,
	})

	out, err := connectors(t, dir, "keys", "create", "work", "--label", "laptop")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cmd_abcd_secret", "claude mcp add", "only time the key is shown"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	out, err = connectors(t, dir, "keys", "list", "work")
	if err != nil || strings.Contains(out, "secret") || !strings.Contains(out, "laptop") {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestConnectorsDestructiveCommandsAskFirst(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	seen := fakeConnectors(t, map[string]string{
		"DELETE /api/v1/connections/pets":         `{"removed":"pets"}`,
		"DELETE /api/v1/groups/work":              `{"removed":"work"}`,
		"DELETE /api/v1/groups/work/keys/k1":      `{"revoked":"laptop"}`,
		"POST /api/v1/groups/work/keys/k1/rotate": `{"key":"cmd_new","label":"laptop","group":"work","mcp_config":{}}`,
	})
	for _, args := range [][]string{
		{"remove", "pets"}, {"groups", "delete", "work"}, {"keys", "revoke", "work", "k1"}, {"keys", "rotate", "work", "k1"},
	} {
		if _, err := connectors(t, dir, args...); !errors.Is(err, errDeclined) {
			t.Fatalf("%v without --yes: %v", args, err)
		}
		if len(*seen) != 0 {
			t.Fatalf("%v reached the machine without a yes", args)
		}
		if _, err := connectors(t, dir, append(args, "--yes")...); err != nil {
			t.Fatalf("%v --yes: %v", args, err)
		}
		*seen = nil
	}
}

func TestConnectorsMCPConfigPrintsOneClientOrAll(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{"GET /api/v1/groups/work/mcp-config": `{"name":"connectors-work",` +
		`"url":"https://box.example.ts.net:7480/g/work/mcp","claude_code":"claude mcp add X","codex":"[mcp_servers.x]\n","json":"{}"}`})

	out, err := connectors(t, dir, "mcp-config", "work", "--client", "codex")
	if err != nil || out != "[mcp_servers.x]\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	out, err = connectors(t, dir, "url", "work")
	if err != nil || out != "https://box.example.ts.net:7480/g/work/mcp\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	if _, err := connectors(t, dir, "mcp-config", "work", "--client", "cursor"); err == nil {
		t.Fatal("an unknown client was accepted")
	}
	out, err = connectors(t, dir, "mcp-config", "work")
	if err != nil || !strings.Contains(out, "Claude Code:") || !strings.Contains(out, "Any MCP client:") {
		t.Fatalf("got %q, %v", out, err)
	}
}

const healthyConnectors = `{"installed":true,"running":true,"base_url":"https://box.example.ts.net:7480","publish":"tailnet",` +
	`"admin_token":true,"tailnet":{"state":"Running","name":"box.example.ts.net"},"service":{"version":"0.1.0",` +
	`"engine":{"name":"comind-mcp","ok":true,"message":""},"connections":3,"groups":1,"connected":1,"needs_auth":1,"needs_configuration":1,"error":0}}`

func TestConnectorsStatusSaysWhereItRunsAndWhatWaits(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{"status": healthyConnectors})

	out, err := connectors(t, dir, "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"machine      box", "running", "https://box.example.ts.net:7480",
		"3 (1 connected, 1 need auth, 1 need configuration, 0 in error)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if out, err = connectors(t, dir, "doctor"); err != nil || strings.Contains(out, "FAIL") {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestConnectorsDoctorFailsAndNamesTheFix(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{"status": `{"installed":true,"running":true,"publish":"tailnet","admin_token":false,` +
		`"tailnet":{"state":"NeedsLogin","name":""}}`})

	out, err := connectors(t, dir, "doctor")
	if err == nil || !strings.Contains(err.Error(), "2 of 4 checks failed") {
		t.Fatalf("got %v", err)
	}
	for _, want := range []string{"devmachine login tailscale --machine box", "devmachine secrets set connectors && devmachine credentials push"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestConnectorsOpenPrintsACodeForTheWebPageAndWritesNothing(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{"POST /api/v1/session/codes": `{"code":"ABCD2345","expires_in":300,` +
		`"url":"https://box.example.ts.net:7480/#code=ABCD2345"}`})

	out, err := connectors(t, dir, "open", "--no-browser")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ABCD2345") || !strings.Contains(out, "address  https://box.example.ts.net:7480\n") {
		t.Fatalf("got %q", out)
	}
	body, err := os.ReadFile(filepath.Join(dir, "config.yml"))
	if err != nil || string(body) != connectorsConfig {
		t.Fatalf("config is %q (%v)", body, err)
	}
}

func TestConnectorsAGroupCanHoldEveryConnection(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	group := `{"name":"everything","all":true,"url":"https://box.example.ts.net:7480/g/everything/mcp","keys":[],` +
		`"connections":[{"name":"pets","mode":"all","tools":19}]}`
	seen := fakeConnectors(t, map[string]string{
		"POST /api/v1/groups":                            group,
		"PATCH /api/v1/groups/everything":                group,
		"GET /api/v1/groups":                             `{"groups":[{"name":"everything","all":true,"url":"https://box.example.ts.net:7480/g/everything/mcp","connections":[{"name":"pets"}],"keys":1},{"name":"work","all":false,"url":"u","connections":[{"name":"pets"}],"keys":0}]}`,
		"PUT /api/v1/groups/everything/connections/pets": `{"error":{"kind":"holds_all","message":"everything holds every connection, so there is nothing to add or take out by hand: turn that off first with ` + "`devmachine connectors groups edit everything --no-all`" + `"}}`,
	})

	out, err := connectors(t, dir, "groups", "create", "everything", "--all")
	if err != nil {
		t.Fatal(err)
	}
	if (*seen)[0].stdin != `{"all":true,"description":"","name":"everything"}` || !strings.Contains(out, "holds    every connection") {
		t.Fatalf("sent %q, got %q", (*seen)[0].stdin, out)
	}
	if _, err := connectors(t, dir, "groups", "edit", "everything", "--no-all"); err != nil || (*seen)[1].stdin != `{"all":false}` {
		t.Fatalf("sent %q, %v", (*seen)[1].stdin, err)
	}
	if _, err := connectors(t, dir, "groups", "edit", "everything", "--all"); err != nil || (*seen)[2].stdin != `{"all":true}` {
		t.Fatalf("sent %q, %v", (*seen)[2].stdin, err)
	}
	if _, err := connectors(t, dir, "groups", "edit", "everything", "--all", "--no-all"); err == nil {
		t.Fatal("--all with --no-all was accepted")
	}
	out, err = connectors(t, dir, "groups", "list")
	if err != nil || !strings.Contains(out, "everything  all") || !strings.Contains(out, "work        pets") {
		t.Fatalf("got %q, %v", out, err)
	}
	_, err = connectors(t, dir, "groups", "add", "everything", "pets")
	if err == nil || !strings.Contains(err.Error(), "groups edit everything --no-all") {
		t.Fatalf("got %v", err)
	}
}

func TestConnectorsWithNoGroupNamesTheFirstStep(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	fakeConnectors(t, map[string]string{
		"status":             strings.Replace(healthyConnectors, `"groups":1`, `"groups":0,"all_groups":[]`, 1),
		"GET /api/v1/groups": `{"groups":[]}`,
	})
	for _, args := range [][]string{{"status"}, {"doctor"}, {"groups", "list"}} {
		out, err := connectors(t, dir, args...)
		if err != nil || !strings.Contains(out, "devmachine connectors groups create everything --all") {
			t.Fatalf("%v: got %q, %v", args, out, err)
		}
	}
}

func TestConnectorsBrowseListsEveryConnectorWithItsNextStep(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	rows := `{"rows":[` +
		`{"key":"connection:pets","connection":"pets","catalog":null,"title":"pets","origin":"custom","installed":true,"state":"connected","action":"none"},` +
		`{"key":"connection:slack","connection":"slack","catalog":"slack","title":"Slack","origin":"catalog","installed":true,"state":"needs_setup","action":"configure"},` +
		`{"key":"connection:linear","connection":"linear","catalog":"linear","title":"Linear","origin":"catalog","installed":true,"state":"needs_auth","action":"sign_in"},` +
		`{"key":"catalog:notion","connection":null,"catalog":"notion","title":"Notion","origin":"catalog","installed":false,"state":"available","action":"add"}]}`
	fakeConnectors(t, map[string]string{
		"GET /api/v1/browse":                        rows,
		"GET /api/v1/browse?filter=installed&q=lin": `{"rows":[]}`,
	})

	out, err := connectors(t, dir, "browse")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"connected    -", "needs setup  connectors setup show slack", "needs auth   connectors connect linear",
		"available    connectors add notion"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	out, err = execute(t, "--config", dir, "--format", "json", "connectors", "browse")
	if err != nil || !strings.Contains(out, `"action": "sign_in"`) {
		t.Fatalf("got %q, %v", out, err)
	}
	if out, err = connectors(t, dir, "browse", "--filter", "installed", "lin"); err != nil || !strings.Contains(out, "Nothing matches") {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestConnectorsRegistryIsListedAddedAndRefreshed(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	status := `{"source":"https://integrations.sh/api.json","fetched_at":1797000000,"entries":3432,"problem":"",` +
		`"counts":{"mcp":1300,"openapi":2132,"ours":47,"same_address":37,"same_name":2,"api_of_an_mcp":75}}`
	seen := fakeConnectors(t, map[string]string{
		"GET /api/v1/browse?filter=registry&q=mail": `{"rows":[{"key":"registry:curated/google-mail","connection":null,"catalog":null,` +
			`"registry":"curated/google-mail","title":"Mail","origin":"registry","installed":false,"state":"available","action":"add"}]}`,
		"POST /api/v1/connections":      `{"name":"google-mail","origin":"registry","status":"needs_configuration","tools":{}}`,
		"GET /api/v1/registry":          status,
		"POST /api/v1/registry/refresh": strings.Replace(status, `"problem":""`, `"problem":"no route to host"`, 1),
	})

	out, err := connectors(t, dir, "browse", "--filter", "registry", "mail")
	if err != nil || !strings.Contains(out, "registry  available  connectors add curated/google-mail") {
		t.Fatalf("got %q, %v", out, err)
	}
	for _, id := range []string{"curated/google-mail", "registry:curated/google-mail"} {
		*seen = nil
		out, err = connectors(t, dir, "add", id)
		if err != nil || (*seen)[0].stdin != `{"registry":"curated/google-mail"}` || !strings.Contains(out, "connectors setup show google-mail") {
			t.Fatalf("%s: sent %q, got %q, %v", id, (*seen)[0].stdin, out, err)
		}
	}
	out, err = connectors(t, dir, "registry", "status")
	if err != nil || !strings.Contains(out, "listed     3432 (1300 MCP servers, 2132 APIs)") ||
		!strings.Contains(out, "47 verified here already, 39 listed twice, 75 APIs of a listed MCP server") {
		t.Fatalf("got %q, %v", out, err)
	}
	if _, err = connectors(t, dir, "registry", "refresh"); err == nil || !strings.Contains(err.Error(), "no route to host") {
		t.Fatalf("got %v", err)
	}
}

func TestConnectorsAGroupIsPublishedAloneAndTakenOffAgain(t *testing.T) {
	dir := writeConfigDir(t, connectorsConfig)
	published := `{"name":"work","url":"https://box.example.ts.net:7480/g/work/mcp","public_url":"https://connectors.example.com/g/work/mcp","keys":[],"connections":[]}`
	config := `{"name":"connectors-work","url":"https://box.example.ts.net:7480/g/work/mcp","public_url":"https://connectors.example.com/g/work/mcp",` +
		`"claude":"In Claude, open Settings > Connectors > Add custom connector and paste https://connectors.example.com/g/work/mcp as the address.","claude_code":"c","codex":"x","json":"{}"}`
	seen := fakeConnectors(t, map[string]string{
		"PUT /api/v1/groups/work/public":         published,
		"DELETE /api/v1/groups/work/public":      strings.Replace(published, `"public_url":"https://connectors.example.com/g/work/mcp"`, `"public_url":""`, 1),
		"GET /api/v1/groups/work/mcp-config":     config,
		"GET /api/v1/groups/personal/mcp-config": `{"url":"https://box.example.ts.net:7480/g/personal/mcp","public_url":"","claude":"","claude_code":"c","codex":"x","json":"{}"}`,
		"PUT /api/v1/groups/personal/public":     `{"error":{"kind":"no_public_host","message":"this machine has no public host: set connectors.public_host on the machine and sync, then publish the group"}}`,
	})

	out, err := connectors(t, dir, "groups", "publish", "work")
	if err != nil || !strings.Contains(out, "public   https://connectors.example.com/g/work/mcp") || (*seen)[0].stdin != "" {
		t.Fatalf("got %q, %v", out, err)
	}
	if out, err = connectors(t, dir, "groups", "unpublish", "work"); err != nil || strings.Contains(out, "public ") {
		t.Fatalf("got %q, %v", out, err)
	}
	if out, err = connectors(t, dir, "url", "work", "--public"); err != nil || out != "https://connectors.example.com/g/work/mcp\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	if out, err = connectors(t, dir, "mcp-config", "work", "--client", "claude"); err != nil || !strings.Contains(out, "Add custom connector") {
		t.Fatalf("got %q, %v", out, err)
	}
	if _, err = connectors(t, dir, "url", "personal", "--public"); err == nil || !strings.Contains(err.Error(), "groups publish personal") {
		t.Fatalf("got %v", err)
	}
	if _, err = connectors(t, dir, "mcp-config", "personal", "--client", "claude"); err == nil {
		t.Fatal("claude config without a public address was printed")
	}
	if _, err = connectors(t, dir, "groups", "publish", "personal"); err == nil || !strings.Contains(err.Error(), "connectors.public_host") {
		t.Fatalf("got %v", err)
	}
}
