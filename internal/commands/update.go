package commands

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/credentials"
	"github.com/mydevmachine/devmachine/internal/doctor"
	"github.com/mydevmachine/devmachine/internal/provision"
	"github.com/mydevmachine/devmachine/internal/release"
	"github.com/mydevmachine/devmachine/internal/selfupdate"
	agentskills "github.com/mydevmachine/devmachine/internal/skills"
	"github.com/spf13/cobra"
)

// The seams `update` reaches the world through. A test replaces each one, so
// no test ever replaces a real binary, runs a real brew or reads a real home.
var (
	executablePath  = os.Executable
	findBrew        = func() (string, error) { return exec.LookPath("brew") }
	selfDownloadURL = selfupdate.DownloadURL
	commandLineArgs = func() []string { return os.Args[1:] }
	execBinary      = func(path string, argv []string) error { return syscall.Exec(path, argv, os.Environ()) }
	localSkills     = func() (agentskills.Installer, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return agentskills.Installer{}, fmt.Errorf("finding your home directory: %w", err)
		}
		return agentskills.Installer{Home: home}, nil
	}
)

// The words a step ends with in the summary.
const (
	stepUpdated    = "updated"
	stepLatest     = "already latest"
	stepOK         = "ok"
	stepNothing    = "nothing to do"
	stepSkipped    = "skipped"
	stepFailed     = "failed"
	maxChangeLines = 15
)

type stepResult struct {
	name   string
	status string
	detail string
}

type updateFlags struct {
	skipCLI      bool
	skipPackages bool
	yes          bool
	cliOnly      bool
	noMachines   bool
	continueFrom string
	check        bool
	rollback     string
	binary       string
}

// How the running CLI was installed, as `update --cli-only --format json`
// names it.
const (
	methodHomebrew = "homebrew"
	methodDownload = "download"
	methodSource   = "source"
)

// noMachinesResult is what `update --no-machines --format json` prints. Every
// field is always there: a `to` equal to its `from` is a step that changed
// nothing.
type noMachinesResult struct {
	CLI struct {
		From    string `json:"from"`
		To      string `json:"to"`
		Updated bool   `json:"updated"`
	} `json:"cli"`
	Packages struct {
		From   string `json:"from"`
		To     string `json:"to"`
		Pinned bool   `json:"pinned"`
	} `json:"packages"`
	Skills struct {
		Updated bool `json:"updated"`
	} `json:"skills"`
}

// cliOnlyResult is what `update --cli-only --format json` prints last.
type cliOnlyResult struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Method string `json:"method"`
	Status string `json:"status"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

func newUpdateCmd(opts *options) *cobra.Command {
	var flags updateFlags
	c := &cobra.Command{
		Use:   "update",
		Short: "Bring the CLI, packages pin and skills up to date, then the machines and the network",
		Long: "In order: updates the CLI itself, pins the newest packages release, refreshes " +
			"the skills on your computer, runs doctor, runs `sync --check` on every " +
			"reachable machine, and plans the network: each machine whose hub or sentinel runs " +
			"another version, hubs first.\n\n" +
			"Nothing on a machine changes unless you answer yes to the one question at the " +
			"end, or pass --yes. Without a terminal and without --yes, it stops and prints " +
			"the commands to run later. --check prints the plan and changes nothing.\n\n" +
			"A machine is upgraded next to the version it had: the new binary goes in, the hub " +
			"restarts and must answer, then the sentinel restarts and must answer through a hub. " +
			"If either does not, the previous binary goes back. Sessions run in tmux and are " +
			"never ended. `--rollback <machine>` puts the previous version back later.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			u := &updater{cmd: cmd, opts: opts, flags: flags, out: cmd.OutOrStdout()}
			if flags.cliOnly {
				if err := cliOnlyConflict(cmd, opts); err != nil {
					return err
				}
				if opts.format == formatJSON {
					u.out = cmd.ErrOrStderr()
				}
				return u.runCLIOnly(cmd.Context())
			}
			if flags.noMachines {
				if err := noMachinesConflict(cmd, opts); err != nil {
					return err
				}
				if opts.format == formatJSON {
					u.out = cmd.ErrOrStderr()
				}
				return u.runNoMachines(cmd.Context())
			}
			if flags.rollback != "" {
				if err := u.prepare(); err != nil {
					return err
				}
				return u.rollbackMachine(cmd.Context(), flags.rollback)
			}
			if flags.check {
				if opts.format == formatJSON {
					u.out = cmd.ErrOrStderr()
				}
				return u.runCheck(cmd.Context())
			}
			if opts.format == formatJSON {
				return errors.New("update is for a person to read; --format json is supported only with " +
					"--cli-only, --no-machines or --check")
			}
			return u.run(cmd.Context())
		},
	}
	c.Flags().BoolVar(&flags.cliOnly, "cli-only", false,
		"update only the CLI itself, then stop: no packages, skills, doctor or sync")
	c.Flags().BoolVar(&flags.noMachines, "no-machines", false,
		"update the CLI, packages pin and skills, then stop: no doctor, no sync, no question")
	c.Flags().BoolVar(&flags.skipCLI, "skip-cli", false, "do not update the CLI itself")
	c.Flags().BoolVar(&flags.skipPackages, "skip-packages", false, "do not move the packages pin")
	c.Flags().BoolVar(&flags.yes, "yes", false, "apply the sync and upgrade the network without asking; this changes machines")
	c.Flags().BoolVar(&flags.check, "check", false,
		"print what the sync and the network upgrade would change, and change nothing")
	c.Flags().StringVar(&flags.rollback, "rollback", "",
		"put back, on this machine, the hub and sentinel version it ran before its last upgrade")
	c.Flags().StringVar(&flags.binary, "binary", "",
		"the devmachine binary built for the machines (default: this CLI's release, downloaded on each machine)")
	c.Flags().StringVar(&flags.continueFrom, selfupdate.ContinueFlag, "", "the version the CLI was updated from")
	_ = c.Flags().MarkHidden(selfupdate.ContinueFlag)
	return c
}

type updater struct {
	cmd   *cobra.Command
	opts  *options
	flags updateFlags
	out   io.Writer

	dir       string
	cfg       config.Config
	cfgErr    error
	machines  []config.Machine
	reachable map[string]bool
	results   []stepResult
	steps     int
}

// cliOnlyConflict refuses a flag that belongs to a step --cli-only never runs,
// rather than ignoring it.
func cliOnlyConflict(cmd *cobra.Command, opts *options) error {
	for _, name := range []string{"skip-cli", "skip-packages", "yes", "no-machines", "check", "rollback", "binary"} {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("--cli-only updates only the CLI; it cannot be combined with --%s", name)
		}
	}
	if opts.machine != "" {
		return errors.New("--cli-only updates only the CLI on this computer; it cannot be combined with --machine")
	}
	return nil
}

// noMachinesConflict refuses what would reach a machine or ask a question,
// rather than ignoring it.
func noMachinesConflict(cmd *cobra.Command, opts *options) error {
	if cmd.Flags().Changed("yes") {
		return errors.New("--no-machines never syncs, so there is nothing for --yes to answer")
	}
	for _, name := range []string{"check", "rollback", "binary"} {
		if cmd.Flags().Changed(name) {
			return fmt.Errorf("--no-machines never reaches a machine; it cannot be combined with --%s", name)
		}
	}
	if opts.machine != "" {
		return errors.New("--no-machines never reaches a machine; it cannot be combined with --machine")
	}
	return nil
}

// runNoMachines is steps 1 to 3: everything update changes on this
// computer, and nothing it would change on a machine.
func (u *updater) runNoMachines(ctx context.Context) error {
	if err := u.prepare(); err != nil {
		return err
	}
	u.steps = 3
	pinnedBefore := u.cfg.Packages

	u.header(1, "CLI")
	cli, handedOver := u.cliStep(ctx)
	if handedOver {
		return nil
	}
	u.finish(cli)

	u.header(2, "Packages")
	packagesStep := u.packagesStep(ctx)
	u.finish(packagesStep)

	u.header(3, "Skills")
	skills := u.skillsStep(ctx)
	u.finish(skills)

	err := u.summary()
	if u.opts.format != formatJSON {
		return err
	}
	var result noMachinesResult
	result.CLI.From, result.CLI.To = version, version
	result.CLI.Updated = cli.status == stepUpdated
	if result.CLI.Updated {
		result.CLI.From = u.flags.continueFrom
	}
	result.Packages.From, result.Packages.To = pinnedBefore, u.cfg.Packages
	result.Packages.Pinned = packagesStep.status == stepUpdated
	result.Skills.Updated = skills.status == stepUpdated
	if jsonErr := writeJSON(u.cmd.OutOrStdout(), result); jsonErr != nil {
		return jsonErr
	}
	return err
}

// runCLIOnly is the CLI step alone. It reads no configuration and never
// reaches a machine, the packages pin or the skills.
func (u *updater) runCLIOnly(ctx context.Context) error {
	u.say("==> CLI")
	r, handedOver := u.cliStep(ctx)
	if handedOver {
		return nil
	}
	failed := r.status == stepFailed
	if !failed {
		u.finish(r)
	}
	if u.opts.format == formatJSON {
		result := cliOnlyResult{
			From: version, To: version, Method: u.installMethod(ctx), Status: r.status, OK: !failed,
		}
		if u.flags.continueFrom != "" {
			result.From = u.flags.continueFrom
		}
		if failed {
			result.Error = r.detail
		}
		if err := writeJSON(u.cmd.OutOrStdout(), result); err != nil {
			return err
		}
	}
	if failed {
		return fmt.Errorf("updating the CLI: %s", r.detail)
	}
	return nil
}

// installMethod names how the running binary was installed, or "" when the
// binary cannot be found.
func (u *updater) installMethod(ctx context.Context) string {
	if _, ok := release.Compare(version, "0"); !ok {
		return methodSource
	}
	executable, err := executablePath()
	if err != nil {
		return ""
	}
	var brewPrefix string
	if brewPath, err := findBrew(); err == nil {
		brewPrefix, _ = selfupdate.Brew{Path: brewPath}.Prefix(ctx)
	}
	if selfupdate.HomebrewPrefix(executable, brewPrefix) != "" {
		return methodHomebrew
	}
	return methodDownload
}

// prepare finds the configuration directory and reads the configuration.
func (u *updater) prepare() error {
	dir, _, err := config.Dir(u.opts.configDir)
	if err != nil {
		return err
	}
	u.dir = dir
	return u.loadConfig()
}

func (u *updater) run(ctx context.Context) error {
	if err := u.prepare(); err != nil {
		return err
	}
	u.steps = 6

	u.header(1, "CLI")
	cli, handedOver := u.cliStep(ctx)
	if handedOver {
		return nil
	}
	u.finish(cli)

	u.header(2, "Packages")
	u.finish(u.packagesStep(ctx))

	u.header(3, "Skills")
	u.finish(u.skillsStep(ctx))

	u.header(4, "Doctor")
	u.finish(u.doctorStep(ctx))

	u.header(5, "Sync check")
	sync := u.syncCheck(ctx)
	if sync.done != nil {
		u.finish(*sync.done)
	}

	u.header(6, "Network")
	network := u.networkCheck(ctx)
	if !network.pending() {
		u.finish(u.networkApply(ctx, network, false))
	}

	if question := applyQuestion(sync.done == nil, network.pending()); question != "" {
		apply, err := u.approve(question)
		if err != nil {
			u.finish(stepResult{"sync", stepFailed, err.Error()})
			return u.summary()
		}
		if sync.done == nil {
			u.finish(u.syncApply(ctx, sync, apply))
		}
		if network.pending() {
			u.finish(u.networkApply(ctx, network, apply))
		}
	}

	return u.summary()
}

// loadConfig reads the configuration once, up front. Only an unknown
// --machine stops the whole run: a missing or broken configuration is what
// the steps that need it report.
func (u *updater) loadConfig() error {
	u.cfg, u.cfgErr = loadConfig(u.opts)
	if u.cfgErr != nil {
		return nil
	}
	if u.opts.machine != "" {
		m, err := u.cfg.Machine(u.opts.machine)
		if err != nil {
			return err
		}
		if err := requireAdministrator(m, "update it, since that converges it as root"); err != nil {
			return err
		}
		u.machines = []config.Machine{m}
		return nil
	}
	// A machine devmachine holds one account of has nothing of devmachine's
	// on its system to update, so it is left out rather than failed.
	for _, m := range u.cfg.Machines {
		if !m.AccountOnly() {
			u.machines = append(u.machines, m)
		}
	}
	return nil
}

// configProblem is why a step that needs the configuration cannot run, or
// nil when it can.
func (u *updater) configProblem(name string) *stepResult {
	switch {
	case u.cfgErr == nil:
		return nil
	case errors.Is(u.cfgErr, os.ErrNotExist):
		return &stepResult{name, stepSkipped, "no configuration yet: run `devmachine setup`"}
	default:
		return &stepResult{name, stepFailed, u.cfgErr.Error()}
	}
}

func (u *updater) header(n int, title string) {
	if n > 1 {
		u.say("")
	}
	u.say(fmt.Sprintf("==> %d/%d %s", n, u.steps, title))
}

func (u *updater) say(line string) {
	fmt.Fprintln(u.out, line)
}

func (u *updater) finish(r stepResult) {
	line := "  " + r.status
	if r.detail != "" {
		line += ": " + r.detail
	}
	u.say(line)
	u.results = append(u.results, r)
}

func (u *updater) summary() error {
	u.say("")
	u.say("Summary")
	var failed []string
	for _, r := range u.results {
		line := fmt.Sprintf("  %-9s %s", r.name, r.status)
		if r.detail != "" {
			line += " (" + r.detail + ")"
		}
		u.say(line)
		if r.status == stepFailed {
			failed = append(failed, r.name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("update: %s failed", strings.Join(failed, ", "))
	}
	return nil
}

// cliStep updates the CLI itself. When it replaced the binary it starts the
// new one for the remaining steps and reports handedOver: the rest of this
// process is the old code, and the new code is what should run them.
func (u *updater) cliStep(ctx context.Context) (stepResult, bool) {
	const name = "cli"
	if u.flags.continueFrom != "" {
		if release.Newer(version, u.flags.continueFrom) {
			return stepResult{name, stepUpdated, u.flags.continueFrom + " → " + version}, false
		}
		return stepResult{name, stepFailed, fmt.Sprintf(
			"still %s after the upgrade; see https://github.com/mydevmachine/devmachine/releases", version)}, false
	}
	if u.flags.skipCLI {
		return stepResult{name, stepSkipped, "--skip-cli"}, false
	}
	if _, ok := release.Compare(version, "0"); !ok && u.flags.cliOnly {
		return stepResult{name, stepFailed, fmt.Sprintf(
			"%q was built from source, so update cannot tell how to replace it: build it again from source, "+
				"or install a release with `curl -fsSL https://mydevmachine.sh/install.sh | sh`", version)}, false
	}
	if _, ok := release.Compare(version, "0"); !ok {
		return stepResult{name, stepSkipped, fmt.Sprintf("%q is a development build; it is never replaced", version)}, false
	}

	latest, err := releaseCache().Refresh(ctx, cacheKeyCLI, fetchLatestCLI)
	if err != nil {
		return stepResult{name, stepFailed, err.Error()}, false
	}
	if !release.Newer(latest, version) {
		return stepResult{name, stepLatest, version}, false
	}
	u.say(fmt.Sprintf("  %s → %s", version, latest))

	newBinary, err := u.installCLI(ctx, latest)
	if err != nil {
		return stepResult{name, stepFailed, err.Error()}, false
	}

	next, retry := "for the remaining steps", "run `devmachine update --skip-cli`"
	if u.flags.cliOnly {
		next, retry = "to confirm it", "run `devmachine version` to check it"
	}
	u.say("  starting the new version " + next)
	argv := append([]string{newBinary}, selfupdate.ContinueArgs(commandLineArgs(), version)...)
	if err := execBinary(newBinary, argv); err != nil {
		return stepResult{name, stepFailed, fmt.Sprintf(
			"installed %s, but could not start it (%v): %s", latest, err, retry)}, false
	}
	return stepResult{}, true
}

// installCLI puts release tag in place of the running binary and returns the
// path to start the new one from.
//
// Homebrew owns a binary it installed, so that one is upgraded through brew;
// writing over it by hand would leave brew believing in a version that is
// not there.
func (u *updater) installCLI(ctx context.Context, tag string) (string, error) {
	executable, err := executablePath()
	if err != nil {
		return "", fmt.Errorf("finding the running binary: %w", err)
	}

	brewPath, brewErr := findBrew()
	var brewPrefix string
	brew := selfupdate.Brew{Path: brewPath, Stdout: u.out, Stderr: u.cmd.ErrOrStderr()}
	if brewErr == nil {
		brewPrefix, _ = brew.Prefix(ctx)
	}

	if prefix := selfupdate.HomebrewPrefix(executable, brewPrefix); prefix != "" {
		if brewErr != nil {
			return "", fmt.Errorf("%s was installed by Homebrew, but brew is not on PATH: upgrade with `brew upgrade %s`",
				executable, selfupdate.Formula)
		}
		u.say("  upgrading through Homebrew")
		if err := brew.Upgrade(ctx); err != nil {
			return "", err
		}
		return selfupdate.BinaryUnder(prefix), nil
	}

	u.say(fmt.Sprintf("  downloading %s for %s/%s", tag, runtime.GOOS, runtime.GOARCH))
	downloader := selfupdate.Downloader{BaseURL: selfDownloadURL, OS: runtime.GOOS, Arch: runtime.GOARCH}
	if err := downloader.Replace(ctx, tag, executable); err != nil {
		return "", err
	}
	return executable, nil
}

// packagesStep moves the pin to the newest packages release. It only edits
// config.yml: no machine sees the new release until a sync.
func (u *updater) packagesStep(ctx context.Context) stepResult {
	const name = "packages"
	if u.flags.skipPackages {
		return stepResult{name, stepSkipped, "--skip-packages"}
	}
	if problem := u.configProblem(name); problem != nil {
		return *problem
	}
	pinned := u.cfg.Packages
	if pinned == "" {
		return stepResult{name, stepSkipped, "no packages release is pinned; `devmachine packages pin` pins the latest"}
	}

	latest, err := releaseCache().Refresh(ctx, cacheKeyPackages, fetchLatestPackages)
	if err != nil {
		return stepResult{name, stepFailed, err.Error()}
	}
	if !release.Newer(latest, pinned) {
		return stepResult{name, stepLatest, pinned}
	}

	u.say(fmt.Sprintf("  packages %s → %s", pinned, latest))
	if _, err := pinPackages(ctx, u.dir, u.cfg, latest); err != nil {
		return stepResult{name, stepFailed, err.Error()}
	}
	u.cfg.Packages = latest
	return stepResult{name, stepUpdated, pinned + " → " + latest}
}

// skillsStep is `devmachine skills update --yes`, in this process.
//
// It runs after the pin moves, so the official skills come from the release
// the machines are about to get rather than the one they are leaving.
func (u *updater) skillsStep(ctx context.Context) stepResult {
	const name = "skills"
	installer, err := localSkills()
	if err != nil {
		return stepResult{name, stepFailed, err.Error()}
	}
	records, err := installer.List()
	if err != nil {
		return stepResult{name, stepFailed, err.Error()}
	}
	if len(records) == 0 {
		return stepResult{name, stepSkipped, "no skills are managed here; `devmachine skills add` installs them"}
	}

	results, err := refreshSkills(ctx, u.dir, installer, records)
	if err != nil {
		return stepResult{name, stepFailed, err.Error()}
	}
	changed := 0
	for _, r := range results {
		changed += r.Changed
		origin := r.Origin
		if origin == "" {
			origin = r.Source
		}
		u.say(fmt.Sprintf("  %s from %s for %s", strings.Join(r.Skills, ", "), origin, joinAgents(r.Agents)))
	}
	if changed == 0 {
		return stepResult{name, stepLatest, ""}
	}
	return stepResult{name, stepUpdated, fmt.Sprintf("%d filesystem change(s)", changed)}
}

// doctorStep runs doctor on every machine it acts on. What doctor finds is
// shown and never fails update: a warning or a failed check is about a
// machine, not about update's own steps. An unreachable machine only loses its
// sync check, since there is nothing to check it against.
func (u *updater) doctorStep(ctx context.Context) stepResult {
	const name = "doctor"
	u.reachable = map[string]bool{}
	if problem := u.configProblem(name); problem != nil {
		if problem.status == stepFailed {
			return stepResult{name, stepSkipped, "the configuration is not usable"}
		}
		return *problem
	}
	if len(u.machines) == 0 {
		return stepResult{name, stepSkipped, "no machine is configured"}
	}

	var unreachable, failures []string
	warnings := 0
	for _, m := range u.machines {
		machineOpts := *u.opts
		machineOpts.machine = m.Name
		var wanted []credentials.Declared
		if found, err := credentialsOnMachine(ctx, &machineOpts); err == nil {
			wanted = found.wanted
		}
		checks := doctor.RunWithScanner(ctx, u.dir, m.Name, dial, scanHostKey, wanted)

		u.say("  machine " + m.Name + ":")
		width := 18
		for _, c := range checks {
			width = max(width, len(c.Name))
		}
		failed := 0
		for _, c := range checks {
			u.say(fmt.Sprintf("    %-4s  %-*s  %s", c.Status, width, c.Name, c.Detail))
			switch c.Status {
			case doctor.StatusWarn:
				warnings++
			case doctor.StatusFail:
				failed++
			}
		}
		u.reachable[m.Name] = reachable(m, checks)
		switch {
		case !u.reachable[m.Name]:
			unreachable = append(unreachable, "machine "+m.Name+" unreachable")
		case failed > 0:
			failures = append(failures, fmt.Sprintf("%d failed check(s) on %s", failed, m.Name))
		}
	}

	findings := append(unreachable, failures...)
	if warnings > 0 {
		findings = append(findings, fmt.Sprintf("%d warning(s)", warnings))
	}
	if len(findings) > 0 {
		return stepResult{name, strings.Join(findings, "; "), ""}
	}
	return stepResult{name, stepOK, fmt.Sprintf("%d machine(s)", len(u.machines))}
}

// reachable says whether a sync could reach a machine, from its doctor
// checks: a configuration, host key or connection failure means it could
// not. A self machine has no connection check; its operating system check
// is what dials it.
func reachable(m config.Machine, checks []doctor.Check) bool {
	blocking := map[string]bool{
		doctor.CheckConfiguration: true,
		doctor.CheckHostKey:       true,
		doctor.CheckConnection:    true,
	}
	if m.Self {
		blocking[doctor.CheckOperatingSystem] = true
	}
	for _, c := range checks {
		if blocking[c.Name] && c.Status == doctor.StatusFail {
			return false
		}
	}
	return true
}

// syncPlan is what the sync check found: the machines a sync would change,
// and the ones it could not check.
type syncPlan struct {
	pending, failed, unreachable []string
	// done is the step's result when there is nothing to apply.
	done *stepResult
}

func (p syncPlan) withUnreachable(r stepResult) stepResult {
	if len(p.unreachable) > 0 {
		r.detail = strings.Join(append([]string{r.detail}, p.unreachable...), "; ")
	}
	return r
}

// syncCheck runs `sync --check` on every reachable machine and says what
// would change. It applies nothing: that waits for the one question.
func (u *updater) syncCheck(ctx context.Context) syncPlan {
	const name = "sync"
	var p syncPlan
	if problem := u.configProblem(name); problem != nil {
		p.done = problem
		return p
	}
	if len(u.machines) == 0 {
		p.done = &stepResult{name, stepSkipped, "no machine is configured"}
		return p
	}
	for _, m := range u.machines {
		if !u.reachable[m.Name] {
			u.say("  " + m.Name + ": unreachable, so its sync check is skipped")
			p.unreachable = append(p.unreachable, m.Name+" skipped (unreachable)")
			continue
		}
		changes, err := u.checkMachine(ctx, m.Name)
		if err != nil {
			u.say(fmt.Sprintf("  %s: the sync check failed: %v", m.Name, err))
			p.failed = append(p.failed, m.Name)
			continue
		}
		if changes > 0 {
			p.pending = append(p.pending, m.Name)
		}
	}
	if len(p.pending) == 0 {
		var r stepResult
		switch {
		case len(p.failed) > 0:
			r = p.withUnreachable(stepResult{name, stepFailed, "the check failed on " + strings.Join(p.failed, ", ")})
		case len(p.unreachable) == len(u.machines):
			r = stepResult{name, stepSkipped, strings.Join(p.unreachable, "; ")}
		case len(p.unreachable) > 0:
			r = p.withUnreachable(stepResult{name, stepNothing, "every reachable machine matches the configuration"})
		default:
			r = stepResult{name, stepNothing, "every machine matches the configuration"}
		}
		p.done = &r
	}
	return p
}

// syncApply applies what syncCheck found, or says how to apply it later.
func (u *updater) syncApply(ctx context.Context, p syncPlan, apply bool) stepResult {
	const name = "sync"
	if p.done != nil {
		return *p.done
	}
	if !apply {
		u.say("")
		u.say("  Nothing was applied. To apply it later:")
		var commands []string
		for _, m := range p.pending {
			command := u.syncCommand(m)
			commands = append(commands, "`"+command+"`")
			u.say("    " + command)
		}
		return p.withUnreachable(stepResult{name, stepSkipped, "not applied; run " + strings.Join(commands, ", ")})
	}
	failed := p.failed
	var applied []string
	for _, m := range p.pending {
		if err := u.applyMachine(ctx, m); err != nil {
			u.say(fmt.Sprintf("  %s: the sync failed: %v", m, err))
			failed = append(failed, m)
			continue
		}
		applied = append(applied, m)
	}
	if len(failed) > 0 {
		return p.withUnreachable(stepResult{name, stepFailed, "failed on " + strings.Join(failed, ", ")})
	}
	return p.withUnreachable(stepResult{name, stepUpdated, "applied to " + strings.Join(applied, ", ")})
}

// checkMachine runs a dry run on one machine and prints what it would change.
// Ansible's own output is kept back unless the run fails: the changed tasks
// are what somebody deciding yes or no needs to read.
func (u *updater) checkMachine(ctx context.Context, machine string) (int, error) {
	machineOpts := *u.opts
	machineOpts.machine = machine
	prep, err := prepareSync(ctx, &machineOpts, "")
	if err != nil {
		return 0, err
	}

	output := &bytes.Buffer{}
	result, err := prep.apply(ctx, &machineOpts, true, nil, output)
	if err != nil {
		u.say(indent(tail(output.String(), 20), "    "))
		return 0, err
	}
	if result.Changed == 0 {
		u.say("  " + machine + ": nothing would change")
		return 0, nil
	}

	u.say(fmt.Sprintf("  %s: %d change(s) would be made", machine, result.Changed))
	tasks := provision.ChangedTasks(output.String())
	for i, task := range tasks {
		if i == maxChangeLines {
			u.say(fmt.Sprintf("    … and %d more", len(tasks)-maxChangeLines))
			break
		}
		u.say("    ~ " + task)
	}
	return result.Changed, nil
}

// approve is the one question `update` asks. Nobody at a terminal, and no
// --yes, is a no: a machine never changes on an answer nobody gave.
func (u *updater) approve(question string) (bool, error) {
	if u.flags.yes {
		return true, nil
	}
	in := u.cmd.InOrStdin()
	if !fromATerminal(in) {
		return false, nil
	}
	return confirm(in, u.out, question)
}

func (u *updater) applyMachine(ctx context.Context, machine string) error {
	machineOpts := *u.opts
	machineOpts.machine = machine
	prep, err := prepareSync(ctx, &machineOpts, "")
	if err != nil {
		return err
	}
	u.say("")
	u.say("==> sync " + machine)
	result, err := prep.apply(ctx, &machineOpts, false, nil, u.out)
	if err != nil {
		return err
	}
	u.say(fmt.Sprintf("  %s: ok=%d changed=%d failed=%d", machine, result.Ok, result.Changed, result.Failed))
	return nil
}

// syncCommand is the exact command that applies what update left pending on
// one machine. With several machines, `sync` alone refuses to guess.
func (u *updater) syncCommand(machine string) string {
	command := "devmachine"
	if u.opts.configDir != "" {
		command += " --config " + u.opts.configDir
	}
	command += " sync"
	if len(u.cfg.Machines) > 1 {
		command += " --machine " + machine
	}
	return command
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}
