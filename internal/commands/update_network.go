package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/release"
	"github.com/mydevmachine/devmachine/internal/remote"
)

// What the network step plans for one machine.
const (
	layoutUpgrade      = "upgrade"
	layoutCurrent      = "current"
	layoutOffline      = "offline"
	layoutNone         = "no sentinel or hub"
	layoutNewer        = "newer than this CLI"
	layoutNoBinary     = "no binary to install"
	layoutFailed       = "failed"
	layoutUpgraded     = "upgraded"
	layoutRolledBack   = "rolled back"
	layoutKeptPrevious = "kept the previous version"
)

// The seams the network step waits through. A test shortens them.
var (
	layoutWait  = 90 * time.Second
	layoutPause = time.Second
)

// machineLayout is what runs on a machine for the network, and what the
// network step would do to it. It is also the JSON `update --check` gives.
type machineLayout struct {
	Machine  string `json:"machine"`
	Plan     string `json:"plan"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Hub      bool   `json:"hub"`
	Sentinel bool   `json:"sentinel"`
	Detail   string `json:"detail,omitempty"`

	goos     string
	previous string
	machine  config.Machine
}

// networkPlan is the network step's plan for every machine, hubs first.
type networkPlan struct {
	Machines []machineLayout `json:"machines"`
	done     *stepResult
}

func (p networkPlan) pending() bool {
	for _, m := range p.Machines {
		if m.Plan == layoutUpgrade {
			return true
		}
	}
	return false
}

// applyQuestion is the one question update asks, or "" when nothing waits
// for an answer.
func applyQuestion(syncPending, networkPending bool) string {
	switch {
	case syncPending && networkPending:
		return "Apply these changes with sync, and upgrade the network?"
	case syncPending:
		return "Apply these changes with sync?"
	case networkPending:
		return "Upgrade the network?"
	}
	return ""
}

// The script that says what the network has on a machine: the system, the
// version of the binary the hub and sentinel run, the one kept before it,
// and which services are installed.
const layoutScript = `b=` + sentinelBinary + `
k=$(uname -s)
v=""; [ -x "$b" ] && v=$("$b" version 2>/dev/null | head -n 1)
p=""; [ -x "$b.previous" ] && p=$("$b.previous" version 2>/dev/null | head -n 1)
hub=0; sentinel=0
if [ "$k" = Darwin ]; then
  [ -f ` + hubPlist + ` ] && hub=1
  [ -f ` + sentinelPlist + ` ] && sentinel=1
else
  [ -f ` + hubUnit + ` ] && hub=1
  [ -f ` + sentinelUnit + ` ] && sentinel=1
fi
printf 'kernel=%s\nversion=%s\nprevious=%s\nhub=%s\nsentinel=%s\n' "$k" "$v" "$p" "$hub" "$sentinel"
`

// readLayout runs layoutScript as root on one machine.
func readLayout(ctx context.Context, root remote.Client, m config.Machine) (machineLayout, error) {
	out, err := root.Run(ctx, layoutScript)
	if err != nil {
		return machineLayout{}, fmt.Errorf("reading what runs on %s: %w", m.Name, err)
	}
	l := machineLayout{Machine: m.Name, machine: m, goos: "linux"}
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "kernel":
			if value == remote.KernelDarwin {
				l.goos = "darwin"
			}
		case "version":
			l.From = value
		case "previous":
			l.previous = value
		case "hub":
			l.Hub = value == "1"
		case "sentinel":
			l.Sentinel = value == "1"
		}
	}
	return l, nil
}

// planLayout decides what the network step does to a machine it has read.
func planLayout(l machineLayout, binary string) machineLayout {
	switch {
	case !l.Hub && !l.Sentinel:
		l.Plan = layoutNone
	case l.From == version:
		l.Plan = layoutCurrent
	case release.Newer(l.From, version):
		l.Plan, l.Detail = layoutNewer, "update this CLI before the machine"
	case binary == "" && !isRelease(version):
		l.Plan, l.Detail = layoutNoBinary, "this CLI is a development build, which has no release: give --binary"
	default:
		l.Plan, l.To = layoutUpgrade, version
	}
	return l
}

func isRelease(v string) bool {
	_, ok := release.Compare(v, "0")
	return ok
}

// networkCheck reads every reachable machine and says what the network step
// would change on it. Machines with a hub come first: a new hub still serves
// older sentinels, so the hubs move before the sentinels that dial them.
func (u *updater) networkCheck(ctx context.Context) networkPlan {
	const name = "network"
	var p networkPlan
	if problem := u.configProblem(name); problem != nil {
		if problem.status == stepFailed {
			p.done = &stepResult{name, stepSkipped, "the configuration is not usable"}
		} else {
			p.done = problem
		}
		return p
	}
	var hubs, others []machineLayout
	for _, m := range u.machines {
		if m.Self {
			continue
		}
		if u.reachable != nil && !u.reachable[m.Name] {
			others = append(others, machineLayout{Machine: m.Name, Plan: layoutOffline, Detail: "picked up the next time it is reachable"})
			continue
		}
		l, err := u.layoutOf(ctx, m)
		if err != nil {
			others = append(others, machineLayout{Machine: m.Name, Plan: layoutFailed, Detail: err.Error()})
			continue
		}
		l = planLayout(l, u.flags.binary)
		if l.Hub {
			hubs = append(hubs, l)
		} else {
			others = append(others, l)
		}
	}
	p.Machines = append(hubs, others...)
	for _, l := range p.Machines {
		u.say("  " + describeLayout(l))
	}
	if len(p.Machines) == 0 {
		p.done = &stepResult{name, stepSkipped, "no machine is configured"}
	}
	return p
}

func (u *updater) layoutOf(ctx context.Context, m config.Machine) (machineLayout, error) {
	raw, _, err := dial(ctx, m, "")
	if err != nil {
		return machineLayout{}, err
	}
	defer raw.Close()
	return readLayout(ctx, elevate(raw), m)
}

func describeLayout(l machineLayout) string {
	var runs []string
	if l.Hub {
		runs = append(runs, "hub")
	}
	if l.Sentinel {
		runs = append(runs, "sentinel")
	}
	what := ""
	if len(runs) > 0 {
		what = " (" + strings.Join(runs, " and ") + ")"
	}
	line := l.Machine + what + ": " + l.Plan
	switch {
	case l.Plan == layoutUpgrade || l.Plan == layoutUpgraded:
		line += " " + orUnknown(l.From) + " → " + l.To
	case l.From != "" && l.Plan != layoutNone:
		line += " at " + l.From
	}
	if l.Detail != "" {
		line += ": " + l.Detail
	}
	return line
}

func orUnknown(v string) string {
	if v == "" {
		return "unknown"
	}
	return v
}

// networkApply upgrades every machine the plan names, in order, or says how
// to do it later.
func (u *updater) networkApply(ctx context.Context, p networkPlan, apply bool) stepResult {
	const name = "network"
	if p.done != nil {
		return *p.done
	}
	if !p.pending() {
		status := stepNothing
		for _, l := range p.Machines {
			switch l.Plan {
			case layoutFailed:
				return stepResult{name, stepFailed, summarizeLayouts(p.Machines)}
			case layoutNoBinary, layoutNewer, layoutOffline:
				status = stepSkipped
			}
		}
		return stepResult{name, status, summarizeLayouts(p.Machines)}
	}
	if !apply {
		return stepResult{name, stepSkipped, "not applied; run `" + u.updateCommand() + "`"}
	}
	var failed []string
	for i, l := range p.Machines {
		if l.Plan != layoutUpgrade {
			continue
		}
		u.say("")
		u.say("==> upgrade " + l.Machine)
		p.Machines[i] = u.upgradeMachine(ctx, l)
		u.say("  " + describeLayout(p.Machines[i]))
		if p.Machines[i].Plan != layoutUpgraded {
			failed = append(failed, l.Machine)
		}
	}
	if len(failed) > 0 {
		return stepResult{name, stepFailed, "failed on " + strings.Join(failed, ", ") + "; they kept the version they had"}
	}
	return stepResult{name, stepUpdated, summarizeLayouts(p.Machines)}
}

func summarizeLayouts(ls []machineLayout) string {
	counts := map[string]int{}
	var order []string
	for _, l := range ls {
		if counts[l.Plan] == 0 {
			order = append(order, l.Plan)
		}
		counts[l.Plan]++
	}
	parts := make([]string, 0, len(order))
	for _, plan := range order {
		parts = append(parts, fmt.Sprintf("%d %s", counts[plan], plan))
	}
	return strings.Join(parts, ", ")
}

func (u *updater) updateCommand() string {
	command := "devmachine"
	if u.opts.configDir != "" {
		command += " --config " + u.opts.configDir
	}
	command += " update --skip-cli"
	if u.flags.binary != "" {
		command += " --binary " + u.flags.binary
	}
	return command
}

// upgradeMachine puts this CLI's version on one machine next to the one it
// had, restarts the hub and then the sentinel, and proves each answers. Any
// failure puts the previous binary back and restarts it, so the machine
// keeps the version it had.
func (u *updater) upgradeMachine(ctx context.Context, l machineLayout) machineLayout {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	raw, _, err := dial(ctx, l.machine, "")
	if err != nil {
		l.Plan, l.Detail = layoutFailed, err.Error()
		return l
	}
	defer raw.Close()
	root := elevate(raw)
	q := sentinelQuote(sentinelBinary)
	if _, err := root.Run(ctx, "set -e; cp -p "+q+" "+q+".previous"); err != nil {
		l.Plan, l.Detail = layoutFailed, fmt.Sprintf("keeping the previous binary: %v", err)
		return l
	}
	// Both installs write beside the binary and rename over it, so a failed
	// one leaves the running version in place: there is nothing to restore.
	if err := u.installBinary(ctx, raw, root); err != nil {
		l.Plan, l.Detail = layoutFailed, err.Error()
		return l
	}
	if got, err := root.Run(ctx, q+" version | head -n 1"); err == nil {
		l.To = strings.TrimSpace(got)
	}
	if err := u.restartAndVerify(ctx, root, l, l.To); err != nil {
		l.Detail = err.Error()
		if rbErr := restorePrevious(ctx, root, l); rbErr != nil {
			l.Plan, l.Detail = layoutFailed, l.Detail+"; putting the previous binary back also failed: "+rbErr.Error()
			return l
		}
		l.Plan = layoutKeptPrevious
		return l
	}
	l.Plan = layoutUpgraded
	return l
}

func (u *updater) installBinary(ctx context.Context, raw, root remote.Client) error {
	if u.flags.binary != "" {
		return uploadBinary(ctx, raw, root, u.flags.binary)
	}
	return downloadRelease(ctx, root)
}

// restorePrevious swaps the kept binary back in and restarts the services.
func restorePrevious(ctx context.Context, root remote.Client, l machineLayout) error {
	q := sentinelQuote(sentinelBinary)
	if _, err := root.Run(ctx, "set -e; [ -x "+q+".previous ]; mv -f "+q+".previous "+q+".swap; cp -p "+q+" "+q+".previous; mv -f "+q+".swap "+q); err != nil {
		return err
	}
	return restartServices(ctx, root, l)
}

func restartServices(ctx context.Context, root remote.Client, l machineLayout) error {
	if l.Hub {
		if _, err := root.Run(ctx, restartCommand(l.goos, "devmachine-hub", hubLabel)); err != nil {
			return fmt.Errorf("restarting the hub: %w", err)
		}
	}
	if l.Sentinel {
		if _, err := root.Run(ctx, restartCommand(l.goos, "devmachine-sentinel", sentinelLabel)); err != nil {
			return fmt.Errorf("restarting the sentinel: %w", err)
		}
	}
	return nil
}

func restartCommand(goos, unit, label string) string {
	if goos == "darwin" {
		return "launchctl kickstart -k system/" + label
	}
	return "systemctl restart " + unit
}

// restartAndVerify restarts the hub, waits for it to answer with want, then
// restarts the sentinel and waits for it to answer through a hub.
func (u *updater) restartAndVerify(ctx context.Context, root remote.Client, l machineLayout, want string) error {
	if l.Hub {
		if _, err := root.Run(ctx, restartCommand(l.goos, "devmachine-hub", hubLabel)); err != nil {
			return fmt.Errorf("restarting the hub: %w", err)
		}
		if err := u.verifyHub(ctx, root, l, want); err != nil {
			return err
		}
	}
	if l.Sentinel {
		if _, err := root.Run(ctx, restartCommand(l.goos, "devmachine-sentinel", sentinelLabel)); err != nil {
			return fmt.Errorf("restarting the sentinel: %w", err)
		}
		if err := u.verifySentinel(ctx, root, l, want); err != nil {
			return err
		}
	}
	return nil
}

// verifyHub waits until the machine's hub answers its health call with want.
// A hub missing from hub.yml is checked as a running service instead.
func (u *updater) verifyHub(ctx context.Context, root remote.Client, l machineLayout, want string) error {
	address := u.hubAddress(l.Machine + "-hub")
	if address == "" || !deviceCanSign() {
		return waitService(ctx, root, l.goos, "devmachine-hub", hubLabel, "the hub")
	}
	var last error
	deadline := time.Now().Add(layoutWait)
	for time.Now().Before(deadline) {
		got, err := hubHealth(ctx, address)
		if err == nil && got == want {
			return nil
		}
		if errors.Is(err, errNotTrusted) {
			return waitService(ctx, root, l.goos, "devmachine-hub", hubLabel, "the hub")
		}
		if err == nil {
			err = fmt.Errorf("it answers as %s", got)
		}
		last = err
		if !pause(ctx) {
			break
		}
	}
	return fmt.Errorf("the hub at %s did not answer as %s: %v", address, want, last)
}

func (u *updater) hubAddress(name string) string {
	f, err := readHubs(u.dir)
	if err != nil {
		return ""
	}
	for _, h := range f.Hubs {
		if h.Name == name {
			return h.Address
		}
	}
	return ""
}

// hubHealth asks a hub's health call, signed with this device's key: a hub
// answers no unsigned call, its health included.
func hubHealth(ctx context.Context, address string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := signedGetAt(ctx, address, "/v1/health")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", errNotTrusted
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil {
		return "", fmt.Errorf("reading its health: %w", err)
	}
	return body.Version, nil
}

// errNotTrusted is a hub refusing this device: the step cannot ask through
// it, and checks the service on the machine instead.
var errNotTrusted = errors.New("the hub does not trust this device")

// verifySentinel waits until a hub sees the machine's sentinel online at
// want, then asks it a real question: the sessions of each workspace on the
// machine. Without a hub that trusts this device it checks the service.
func (u *updater) verifySentinel(ctx context.Context, root remote.Client, l machineLayout, want string) error {
	if !u.anyHub() || !deviceCanSign() {
		return waitService(ctx, root, l.goos, "devmachine-sentinel", sentinelLabel, "the sentinel")
	}
	var last error
	deadline := time.Now().Add(layoutWait)
	for time.Now().Before(deadline) {
		err := u.askSentinel(ctx, l.Machine, want)
		if err == nil {
			return nil
		}
		if errors.Is(err, errNotTrusted) {
			return waitService(ctx, root, l.goos, "devmachine-sentinel", sentinelLabel, "the sentinel")
		}
		last = err
		if !pause(ctx) {
			break
		}
	}
	return fmt.Errorf("the sentinel on %s did not answer as %s: %v", l.Machine, want, last)
}

// deviceCanSign says whether this computer has a device key to sign with,
// without making one: asking a hub must not give the computer an identity.
func deviceCanSign() bool {
	dir, err := device.Dir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, device.KeyFileName))
	return err == nil
}

func (u *updater) anyHub() bool {
	f, err := readHubs(u.dir)
	return err == nil && len(f.Hubs) > 0
}

func (u *updater) askSentinel(ctx context.Context, machine, want string) error {
	var list struct {
		Machines []struct {
			Name    string `json:"name"`
			Online  bool   `json:"online"`
			Version string `json:"sentinel_version"`
		} `json:"machines"`
	}
	if err := u.hubJSON(ctx, "/v1/machines", &list); err != nil {
		return err
	}
	seen := false
	for _, r := range list.Machines {
		if r.Name != machine {
			continue
		}
		seen = true
		if !r.Online {
			return errors.New("it is not online yet")
		}
		if r.Version != want {
			return fmt.Errorf("it answers as %s", orUnknown(r.Version))
		}
	}
	if !seen {
		return fmt.Errorf("the hub does not know %s", machine)
	}
	for _, w := range u.cfg.WorkspacesOn(machine) {
		var sessions struct {
			Workspaces []sessionsWorkspace `json:"workspaces"`
		}
		if err := u.hubJSON(ctx, "/v1/sessions?workspace="+url.QueryEscape(w.Name), &sessions); err != nil {
			return fmt.Errorf("listing the sessions of %s: %w", w.Name, err)
		}
		for _, ws := range sessions.Workspaces {
			// An account without tmux is an answer: the sentinel ran there.
			if ws.Error != nil && ws.Error.Kind != kindTmuxMissing {
				return fmt.Errorf("listing the sessions of %s: %s", ws.Name, ws.Error.Message)
			}
		}
	}
	return nil
}

func (u *updater) hubJSON(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := signedGet(ctx, u.opts, "", path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errNotTrusted
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into)
}

// waitService waits until the service runs, for a machine the step cannot
// ask through a hub.
func waitService(ctx context.Context, root remote.Client, goos, unit, label, what string) error {
	check := "systemctl is-active --quiet " + unit
	if goos == "darwin" {
		check = "launchctl print system/" + label + " | grep -q 'state = running'"
	}
	deadline := time.Now().Add(layoutWait)
	for time.Now().Before(deadline) {
		if _, err := root.Run(ctx, check); err == nil {
			return nil
		}
		if !pause(ctx) {
			break
		}
	}
	return fmt.Errorf("%s is not running after the restart", what)
}

func pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(layoutPause):
		return true
	}
}

// rollbackMachine is `update --rollback <machine>`: the binary kept before
// the last upgrade goes back in place, and the hub and sentinel restart on it.
func (u *updater) rollbackMachine(ctx context.Context, name string) error {
	if u.cfgErr != nil {
		return u.cfgErr
	}
	m, err := u.cfg.Machine(name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	raw, _, err := dial(ctx, m, "")
	if err != nil {
		return err
	}
	defer raw.Close()
	root := elevate(raw)
	l, err := readLayout(ctx, root, m)
	if err != nil {
		return err
	}
	if l.previous == "" {
		return fmt.Errorf("%s has no previous version kept: nothing to roll back to", name)
	}
	u.say(fmt.Sprintf("Rolling %s back from %s to %s.", name, orUnknown(l.From), l.previous))
	if err := restorePrevious(ctx, root, l); err != nil {
		return fmt.Errorf("putting the previous binary back on %s: %w", name, err)
	}
	if err := u.verifyAfterRestart(ctx, root, l, l.previous); err != nil {
		return err
	}
	u.say(fmt.Sprintf("%s runs %s again.", name, l.previous))
	return nil
}

// verifyAfterRestart proves the services answer after restorePrevious
// restarted them.
func (u *updater) verifyAfterRestart(ctx context.Context, root remote.Client, l machineLayout, want string) error {
	if l.Hub {
		if err := u.verifyHub(ctx, root, l, want); err != nil {
			return err
		}
	}
	if l.Sentinel {
		return u.verifySentinel(ctx, root, l, want)
	}
	return nil
}

// checkResult is what `update --check --format json` prints.
type checkResult struct {
	Sync struct {
		Pending     []string `json:"pending"`
		Failed      []string `json:"failed"`
		Unreachable []string `json:"unreachable"`
	} `json:"sync"`
	Machines []machineLayout `json:"machines"`
}

// runCheck is doctor, the sync check and the network plan, and nothing
// else: no CLI, pin or skills change, and no machine is touched.
func (u *updater) runCheck(ctx context.Context) error {
	if err := u.prepare(); err != nil {
		return err
	}
	u.steps = 3
	u.header(1, "Doctor")
	u.finish(u.doctorStep(ctx))
	u.header(2, "Sync check")
	sync := u.syncCheck(ctx)
	u.header(3, "Network")
	network := u.networkCheck(ctx)
	var syncResult stepResult
	if sync.done != nil {
		syncResult = *sync.done
	} else {
		syncResult = sync.withUnreachable(stepResult{"sync", "pending", "would change " + strings.Join(sync.pending, ", ")})
	}
	u.finish(syncResult)
	networkResult := stepResult{"network", stepNothing, summarizeLayouts(network.Machines)}
	switch {
	case network.done != nil:
		networkResult = *network.done
	case network.pending():
		networkResult = stepResult{"network", "pending", summarizeLayouts(network.Machines)}
	}
	u.finish(networkResult)
	err := u.summary()
	if u.opts.format != formatJSON {
		return err
	}
	var result checkResult
	result.Sync.Pending = nonNil(sync.pending)
	result.Sync.Failed = nonNil(sync.failed)
	result.Sync.Unreachable = nonNil(sync.unreachable)
	result.Machines = network.Machines
	if result.Machines == nil {
		result.Machines = []machineLayout{}
	}
	if jsonErr := writeJSON(u.cmd.OutOrStdout(), result); jsonErr != nil {
		return jsonErr
	}
	return err
}
