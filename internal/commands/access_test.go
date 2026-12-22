package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/doctor"
	"github.com/mydevmachine/devmachine/internal/hostkeys"
	"github.com/mydevmachine/devmachine/internal/remote"
)

const accountOnlyNetwork = `machines:
  - name: main
    hosts: [203.0.113.10]
    packages: [base, caddy]
  - name: client
    hosts: [203.0.113.30]
    user: alice
    access: account
workspaces:
  - name: web
    machine: main
  - name: alice
    machine: client
`

func TestEveryAdministratorJobIsRefusedOnAnAccountOnlyMachine(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)
	connected := false
	t.Cleanup(swap(&dial, asAdministratorOnly(func(context.Context, config.Machine, string) (remote.Client, string, error) {
		connected = true
		return nopClient{}, "203.0.113.30", nil
	})))
	t.Cleanup(swap(&dialMux, dial))

	for _, args := range [][]string{
		{"sync", "--machine", "client"},
		{"sync", "--workspace", "alice"},
		{"update", "--machine", "client"},
		{"setup", "--machine", "client"},
		{"run", "--machine", "client", "uptime"},
		{"ssh", "--machine", "client"},
		{"stats", "--machine", "client"},
		{"workspaces", "new", "bob", "--machine", "client"},
		{"packages", "add", "docker", "--machine", "client"},
		{"expose", "add", "alice", "3000", "--host", "app.example.com", "--yes"},
		{"hub", "deploy", "client"},
		{"sentinel", "deploy", "client"},
		{"machines", "password-login", "client", "--off", "--yes"},
		{"machines", "replace", "client", "--address", "203.0.113.40", "--fingerprint", "SHA256:x"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out, err := execute(t, append([]string{"--config", dir}, args...)...)
			if err == nil {
				t.Fatalf("it was not refused:\n%s", out)
			}
			if !strings.Contains(err.Error(), "machines elevate client") || !strings.Contains(err.Error(), "one account on client") {
				t.Fatalf("the refusal does not say why and what to do: %v", err)
			}
		})
	}
	if connected {
		t.Fatal("a refused command connected to the machine anyway")
	}
}

func TestARefusalOffersTheWayThatStillWorks(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)

	_, err := execute(t, "--config", dir, "run", "--machine", "client", "uptime")
	if err == nil || !strings.Contains(err.Error(), "name one of its workspaces (alice)") {
		t.Fatalf("run without a workspace should point at alice: %v", err)
	}
	_, err = execute(t, "--config", dir, "expose", "add", "alice", "3000", "--host", "app.example.com", "--yes")
	if err == nil || !strings.Contains(err.Error(), "--via <machine>") {
		t.Fatalf("expose add should offer --via: %v", err)
	}
	_, err = execute(t, "--config", dir, "packages", "add", "docker", "--machine", "client")
	if err == nil || !strings.Contains(err.Error(), "--workspace") {
		t.Fatalf("packages add should offer the workspace: %v", err)
	}
}

func TestTheNetRefusesAnAdministratorLoginOnlyWhereItIsNotAllowed(t *testing.T) {
	var users []string
	guarded := asAdministratorOnly(func(_ context.Context, _ config.Machine, user string) (remote.Client, string, error) {
		users = append(users, user)
		return nopClient{}, "", nil
	})
	client := config.Machine{Name: "client", User: "alice", Access: config.AccessAccount}
	main := config.Machine{Name: "main", User: "root"}

	if _, _, err := guarded(context.Background(), client, ""); !errors.Is(err, errAccountOnly) {
		t.Fatalf("the administrator login on an account-only machine: %v", err)
	}
	if _, _, err := guarded(context.Background(), client, "alice"); err != nil {
		t.Fatalf("the account itself: %v", err)
	}
	if _, _, err := guarded(context.Background(), main, ""); err != nil {
		t.Fatalf("an administered machine: %v", err)
	}
	if strings.Join(users, ",") != "alice," {
		t.Fatalf("logins that went through: %q", users)
	}
}

func TestMachinesAddWithAccountAccessTouchesNothingButTheKey(t *testing.T) {
	dir := writeConfigDir(t, oneMachine)
	steps := stubBootstrap(t, bootstrapStubs{keyWorks: false})

	out, err := executeWithInput(t, "alice's password\n", "--config", dir, "machines", "add", "--name", "client",
		"--address", "203.0.113.30", "--fingerprint", hostkeys.Fingerprint(steps.hostKey), "--user", "alice",
		"--access", "account", "--password-stdin", "--no-aliases")
	if err != nil {
		t.Fatalf("add returned %v (%s)", err, out)
	}
	if !steps.installedKey || !steps.proved {
		t.Fatalf("the key was not installed and proved: %q", steps.events)
	}
	if steps.checkedRoot || steps.hardened || steps.ansible {
		t.Fatalf("it reached for the administrator's part of the machine: %q", steps.events)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := cfg.Machine("client")
	if err != nil {
		t.Fatal(err)
	}
	if !m.AccountOnly() || m.User != "alice" || len(m.Packages) != 0 {
		t.Fatalf("access %q, user %q, packages %v", m.Access, m.User, m.Packages)
	}
	w, err := cfg.Workspace("alice")
	if err != nil || w.Machine != "client" || w.LinuxUser() != "alice" || len(w.Packages) != 0 {
		t.Fatalf("the account is not the workspace alice on client: %+v %v", w, err)
	}
	if !strings.Contains(out, "devmachine run --workspace alice") || strings.Contains(out, "sync --machine client") {
		t.Fatalf("the next step is not one that works there:\n%s", out)
	}
}

func TestMachinesAddNamesTheAccountsWorkspace(t *testing.T) {
	dir := writeConfigDir(t, oneMachine)
	steps := stubBootstrap(t, bootstrapStubs{keyWorks: true})

	if out, err := execute(t, "--config", dir, "machines", "add", "--name", "client", "--address", "203.0.113.30",
		"--fingerprint", hostkeys.Fingerprint(steps.hostKey), "--user", "alice", "--access", "account",
		"--workspace", "acme", "--no-aliases"); err != nil {
		t.Fatalf("add returned %v (%s)", err, out)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := cfg.Workspace("acme"); err != nil || w.LinuxUser() != "alice" {
		t.Fatalf("workspace acme: %+v %v", w, err)
	}
}

func TestMachinesAddRefusesAccessFlagsThatContradictEachOther(t *testing.T) {
	dir := writeConfigDir(t, oneMachine)
	before := readConfigFile(t, dir)
	base := []string{"--config", dir, "machines", "add", "--name", "client", "--address", "203.0.113.30",
		"--fingerprint", "SHA256:x", "--no-aliases"}

	for _, extra := range [][]string{
		{"--access", "account"},
		{"--access", "account", "--user", "root"},
		{"--access", "tenant", "--user", "alice"},
		{"--access", "account", "--user", "alice", "--tailscale"},
		{"--workspace", "acme"},
	} {
		if _, err := execute(t, append(base, extra...)...); err == nil {
			t.Errorf("%v was accepted", extra)
		}
	}
	if readConfigFile(t, dir) != before {
		t.Fatal("a refused add changed config.yml")
	}
}

func TestMachinesAddOffersThisAccountOnlyWhenTheLoginCannotReachRoot(t *testing.T) {
	dir := writeConfigDir(t, oneMachine)
	steps := stubBootstrap(t, bootstrapStubs{keyWorks: true, noRoot: true})

	var out strings.Builder
	err := runMachinesAdd(context.Background(), dir,
		answers("client", "203.0.113.30", "alice", "22", "", "1", "y"), &out, setupOptions{noAliases: true, key: "new"})
	if err != nil {
		t.Fatalf("add returned %v\n%s", err, out.String())
	}
	if steps.hardened || steps.ansible {
		t.Fatalf("it changed the machine anyway: %q", steps.events)
	}
	if !strings.Contains(out.String(), "May devmachine use alice's account only") {
		t.Fatalf("the question was not asked:\n%s", out.String())
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := cfg.Machine("client"); err != nil || !m.AccountOnly() || len(m.Packages) != 0 {
		t.Fatalf("client: %+v %v", m, err)
	}
}

func TestMachinesAddStillStopsWhenTheOfferIsDeclined(t *testing.T) {
	dir := writeConfigDir(t, oneMachine)
	before := readConfigFile(t, dir)
	stubBootstrap(t, bootstrapStubs{keyWorks: true, noRoot: true})

	var out strings.Builder
	err := runMachinesAdd(context.Background(), dir,
		answers("client", "203.0.113.30", "alice", "22", "", "1", "n"), &out, setupOptions{noAliases: true, key: "new"})
	if !errors.Is(err, remote.ErrNoRoot) {
		t.Fatalf("got %v\n%s", err, out.String())
	}
	if readConfigFile(t, dir) != before {
		t.Fatal("a declined add changed config.yml")
	}
}

func TestMachinesRestrictKeepsTheOnlyWorkspacesAccount(t *testing.T) {
	dir := writeConfigDir(t, "machines:\n  - name: client\n    hosts: [203.0.113.30]\nworkspaces:\n  - name: acme\n    user: alice\n")
	var asUser string
	t.Cleanup(swap(&dial, func(_ context.Context, _ config.Machine, user string) (remote.Client, string, error) {
		asUser = user
		return nopClient{}, "203.0.113.30", nil
	}))

	out, err := execute(t, "--config", dir, "machines", "restrict", "client")
	if err != nil {
		t.Fatalf("restrict returned %v (%s)", err, out)
	}
	if asUser != "alice" {
		t.Fatalf("it proved the login as %q", asUser)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := cfg.Machine("client"); !m.AccountOnly() || m.User != "alice" {
		t.Fatalf("access %q, user %q", m.Access, m.User)
	}
}

func TestMachinesRestrictWritesNothingWithoutProof(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)
	before := readConfigFile(t, dir)
	t.Cleanup(swap(&dial, func(context.Context, config.Machine, string) (remote.Client, string, error) {
		return nil, "", fmt.Errorf("%w: refused", remote.ErrAuthRefused)
	}))

	if _, err := execute(t, "--config", dir, "machines", "restrict", "main", "--user", "web"); err == nil {
		t.Fatal("a key that does not log in as the account was accepted")
	}
	if _, err := execute(t, "--config", dir, "machines", "restrict", "main", "--user", "root"); err == nil {
		t.Fatal("root was accepted as the one account")
	}
	if _, err := execute(t, "--config", dir, "machines", "restrict", "client"); err == nil {
		t.Fatal("an account-only machine was lowered again")
	}
	if readConfigFile(t, dir) != before {
		t.Fatal("a refused restrict changed config.yml")
	}
}

func TestMachinesElevateWithAKeyThatAlreadyLogsIn(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)
	var asUser string
	t.Cleanup(swap(&dial, func(_ context.Context, _ config.Machine, user string) (remote.Client, string, error) {
		asUser = user
		return nopClient{}, "203.0.113.30", nil
	}))
	rootChecked := false
	t.Cleanup(swap(&checkRoot, func(context.Context, remote.Client, string) error {
		rootChecked = true
		return nil
	}))

	out, err := execute(t, "--config", dir, "machines", "elevate", "client")
	if err != nil {
		t.Fatalf("elevate returned %v (%s)", err, out)
	}
	if asUser != "root" || !rootChecked {
		t.Fatalf("it logged in as %q, root checked %v", asUser, rootChecked)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := cfg.Machine("client"); m.AccountOnly() || m.User != "root" {
		t.Fatalf("access %q, user %q", m.Access, m.User)
	}
	if !strings.Contains(out, "devmachine setup --machine client") {
		t.Fatalf("it does not say what to run next:\n%s", out)
	}
}

func TestMachinesElevateInstallsTheKeyWithThePasswordOnce(t *testing.T) {
	keyPath := t.TempDir() + "/client"
	if err := os.WriteFile(keyPath+".pub", []byte("ssh-ed25519 AAAAexample devmachine-client\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := writeConfigDir(t, strings.Replace(accountOnlyNetwork, "    access: account\n",
		"    access: account\n    key: "+keyPath+"\n", 1))
	t.Cleanup(swap(&dial, func(context.Context, config.Machine, string) (remote.Client, string, error) {
		return nil, "", fmt.Errorf("%w: refused", remote.ErrAuthRefused)
	}))
	var steps struct {
		password, publicKey               string
		installedKey, proved, checkedRoot bool
		events                            []string
	}
	t.Cleanup(swap(&dialWith, func(_ context.Context, _ config.Machine, user string, a remote.Auth) (remote.Client, string, error) {
		steps.events = append(steps.events, "password login as "+user)
		steps.password = a.Password
		return nopClient{}, "203.0.113.30", nil
	}))
	t.Cleanup(swap(&detectSystem, func(context.Context, remote.Client) (remote.System, error) {
		return remote.System{Kernel: "Linux", ID: "debian"}, nil
	}))
	t.Cleanup(swap(&installKey, func(_ context.Context, _ remote.Client, publicKey string) error {
		steps.installedKey, steps.publicKey = true, publicKey
		return nil
	}))
	t.Cleanup(swap(&proveAuth, func(context.Context, config.Machine, string, remote.Auth) (remote.Client, error) {
		steps.proved = true
		return nopClient{}, nil
	}))
	t.Cleanup(swap(&checkRoot, func(context.Context, remote.Client, string) error {
		steps.checkedRoot = true
		return nil
	}))

	out, err := executeWithInput(t, "root password\n", "--config", dir, "machines", "elevate", "client",
		"--password-stdin")
	if err != nil {
		t.Fatalf("elevate returned %v (%s)", err, out)
	}
	if steps.password != "root password" || !steps.installedKey || !steps.proved || !steps.checkedRoot {
		t.Fatalf("the key was not installed with the password and proved: %q", steps.events)
	}
	if steps.publicKey != "ssh-ed25519 AAAAexample devmachine-client" {
		t.Fatalf("it installed %q, not the machine's own key", steps.publicKey)
	}
}

func TestMachinesElevateWritesNothingWhenTheLoginCannotReachRoot(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)
	before := readConfigFile(t, dir)
	t.Cleanup(swap(&dial, func(context.Context, config.Machine, string) (remote.Client, string, error) {
		return nopClient{}, "203.0.113.30", nil
	}))
	t.Cleanup(swap(&checkRoot, func(_ context.Context, _ remote.Client, user string) error {
		return fmt.Errorf("%w: %q", remote.ErrNoRoot, user)
	}))

	if _, err := execute(t, "--config", dir, "machines", "elevate", "client", "--user", "bob"); !errors.Is(err, remote.ErrNoRoot) {
		t.Fatalf("got %v", err)
	}
	if _, err := execute(t, "--config", dir, "machines", "elevate", "main"); err == nil {
		t.Fatal("an administered machine was raised again")
	}
	if readConfigFile(t, dir) != before {
		t.Fatal("a refused elevate changed config.yml")
	}
}

func TestDoctorOnAnAccountOnlyMachineChecksOnlyTheAccount(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)
	var asUser string
	t.Cleanup(swap(&dial, func(_ context.Context, _ config.Machine, user string) (remote.Client, string, error) {
		asUser = user
		return nopClient{}, "203.0.113.30", nil
	}))

	checks := machineChecks(context.Background(), &options{configDir: dir}, dir, "client")
	if len(checks) != 1 || checks[0].Name != "access" || checks[0].Status != doctor.StatusPass {
		t.Fatalf("checks = %+v", checks)
	}
	if asUser != "alice" {
		t.Fatalf("it logged in as %q", asUser)
	}
}

func TestMachinesListShowsTheLevelOnlyWhereItIsNotTheDefault(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)

	out, err := execute(t, "--config", dir, "machines", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "client (account only)") || strings.Contains(out, "main (") {
		t.Fatalf("table:\n%s", out)
	}
	out, err = execute(t, "--config", dir, "--format", "json", "machines", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"access": "account"`) || !strings.Contains(out, `"access": "administrator"`) {
		t.Fatalf("json:\n%s", out)
	}
}

func TestUpdateWithoutAMachineLeavesAccountOnlyMachinesOut(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)
	u := &updater{opts: &options{configDir: dir}}
	if err := u.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if len(u.machines) != 1 || u.machines[0].Name != "main" {
		t.Fatalf("machines = %+v", u.machines)
	}
}

func TestAnAccountOnlyMachineCannotKeepARootWorkspace(t *testing.T) {
	cfg := strings.Replace(accountOnlyNetwork, "  - name: alice\n    machine: client\n",
		"  - name: alice\n    machine: client\n    user: root\n", 1)
	dir := writeConfigDir(t, cfg)
	if _, err := execute(t, "--config", dir, "run", "--workspace", "alice", "id"); err == nil ||
		!strings.Contains(err.Error(), "logs in as root") {
		t.Fatalf("a root workspace on an account-only machine was accepted: %v", err)
	}
}

func TestMachinesRestrictRefusesWhileAWorkspaceLogsInAsRoot(t *testing.T) {
	dir := writeConfigDir(t, "machines:\n  - name: client\n    hosts: [203.0.113.30]\nworkspaces:\n"+
		"  - name: ops\n    user: root\n  - name: acme\n    user: alice\n")
	before := readConfigFile(t, dir)
	t.Cleanup(swap(&dial, func(context.Context, config.Machine, string) (remote.Client, string, error) {
		return nopClient{}, "203.0.113.30", nil
	}))
	if _, err := execute(t, "--config", dir, "machines", "restrict", "client", "--user", "alice"); err == nil ||
		!strings.Contains(err.Error(), "workspace ops logs in as root") {
		t.Fatalf("got %v", err)
	}
	if readConfigFile(t, dir) != before {
		t.Fatal("a refused restrict changed config.yml")
	}
}

func TestMachinesAddRefusesAnAccountItCannotKeepBeforeConnecting(t *testing.T) {
	dir := writeConfigDir(t, accountOnlyNetwork)
	before := readConfigFile(t, dir)
	steps := stubBootstrap(t, bootstrapStubs{keyWorks: true})

	var out strings.Builder
	err := runMachinesAdd(context.Background(), dir, answers("other", "203.0.113.40", "", "22", "", "1"), &out,
		setupOptions{noAliases: true, key: "new", access: config.AccessAccount})
	if err == nil || !strings.Contains(err.Error(), "not root's") {
		t.Fatalf("the default root login was kept as the account: %v", err)
	}
	if _, err := execute(t, "--config", dir, "machines", "add", "--name", "other", "--address", "203.0.113.40",
		"--fingerprint", hostkeys.Fingerprint(steps.hostKey), "--user", "alice", "--access", "account",
		"--no-aliases"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("a taken workspace name was accepted: %v", err)
	}
	if len(steps.events) != 0 {
		t.Fatalf("it connected before refusing: %q", steps.events)
	}
	if readConfigFile(t, dir) != before {
		t.Fatal("a refused add changed config.yml")
	}
}

func TestARemoteLearnsThatAMachineIsAccountOnly(t *testing.T) {
	cfg := config.Config{
		Machines: []config.Machine{{Name: "client", Hosts: []config.Host{{Address: "203.0.113.30"}}, User: "alice",
			Access: config.AccessAccount}},
		Workspaces: []config.Workspace{{Name: "alice", Machine: "client", Packages: []string{remoteGatePackage},
			Settings: map[string]any{remoteGateSetting: []any{map[string]any{"name": "phone"}}}}},
	}
	reduced := reducedConfig(cfg, "phone")
	if len(reduced.Machines) != 1 || !reduced.Machines[0].AccountOnly() {
		t.Fatalf("the Remote's copy lost the level: %+v", reduced.Machines)
	}
}
