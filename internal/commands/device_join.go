package commands

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/keys"
	"github.com/mydevmachine/devmachine/internal/pair"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/sessions"
	"github.com/spf13/cobra"
)

type deviceJoinOptions struct {
	link, hub, name, self string
	none                  bool
}

// gitClone is the seam a test replaces so nothing is fetched.
var gitClone = func(ctx context.Context, repository, dir string) error {
	cmd := exec.CommandContext(ctx, "git", "clone", "--quiet", "--", repository, dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cloning %s: %w: %s", repository, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// hubRun runs one command in a workspace through a hub, signed by this
// device. A seam, so a test needs no hub.
var hubRun = func(ctx context.Context, hubURL, workspace, command string) (sessions.ExecResult, error) {
	var result sessions.ExecResult
	err := signedJSON(ctx, hubURL, http.MethodPost, "/v1/workspaces/"+workspace+"/run",
		map[string]any{"command": command, "timeout_seconds": 60}, &result)
	return result, err
}

func newDeviceJoinCmd(opts *options) *cobra.Command {
	var o deviceJoinOptions
	c := &cobra.Command{
		Use:   "join <repository>",
		Short: "Bring this computer into an existing network in one step",
		Long: "Clones the configuration's repository into the configuration folder, names this device, says " +
			"which machine it is (--self, or --none), and asks to be trusted as a principal: with --link, a " +
			"ticket from `devmachine pair new` that a principal approves; without it, `auth join`, which the " +
			"push proves, or, once the trust registry is on, a principal's `auth add`. A split configuration " +
			"then takes its private layer from the hubs.\n\n" +
			"Every machine logs in with a key of its own. Where this computer has none for a machine, it makes " +
			"one in the configuration's keys folder and has each workspace on that machine authorize it through " +
			"a hub: one line in the account's authorized_keys, nothing else. No private key is copied between " +
			"computers. A machine's administrator login is left to a computer that already has it, and the " +
			"command prints what to run there.\n\n" +
			"--hub says which hub to ask when the repository does not hold the hubs' addresses, as a split " +
			"configuration does not; a --link already names one. `device name`, `device self` and `auth join` " +
			"still work one by one.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeviceJoin(cmd, opts, args[0], o)
		},
	}
	c.Flags().StringVar(&o.link, "link", "", "a ticket's link from `devmachine pair new`, for a principal to approve")
	c.Flags().StringVar(&o.hub, "hub", "", "the hub to ask, as http://<address>:7533")
	c.Flags().StringVar(&o.name, "name", "", "the name this device goes by; this computer's without it")
	c.Flags().StringVar(&o.self, "self", "", "the machine of the configuration this computer is")
	c.Flags().BoolVar(&o.none, "none", false, "this computer is no machine of the configuration")
	return c
}

func runDeviceJoin(cmd *cobra.Command, opts *options, repository string, o deviceJoinOptions) error {
	if o.none && o.self != "" {
		return errors.New("--self names the machine this computer is, and --none says it is none: give one")
	}
	var link pair.Link
	if o.link != "" {
		var err error
		if link, err = pair.ParseLink(o.link); err != nil {
			return err
		}
		if link.Machine {
			return errors.New("that link enrolls a machine: make one for a device with `devmachine pair new`")
		}
		if o.hub == "" {
			o.hub = link.Hub
		}
	}
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if err := cloneConfiguration(cmd.Context(), out, repository, dir); err != nil {
		return err
	}

	step := func(args ...string) error {
		root := NewRootCmd()
		root.SetOut(out)
		root.SetErr(cmd.ErrOrStderr())
		root.SetIn(cmd.InOrStdin())
		root.SetContext(cmd.Context())
		root.SetArgs(append([]string{"--config", dir}, args...))
		return root.Execute()
	}
	if o.name != "" {
		if err := step("device", "name", o.name); err != nil {
			return err
		}
	}
	switch {
	case o.self != "":
		err = step("device", "self", o.self)
	case o.none:
		err = step("device", "self", "--none")
	default:
		fmt.Fprintln(out, "Not saying which machine this computer is: the configuration's `self: true` stands. "+
			"`devmachine device self <machine>` or `--none` changes it.")
	}
	if err != nil {
		return err
	}

	if trusted, name := alreadyTrusted(dir); trusted {
		fmt.Fprintf(out, "This device is already trusted, as %s.\n", name)
	} else if o.link != "" {
		err = step("pair", "join", o.link)
	} else {
		if err = step("auth", "join"); err == nil && repo.IsRepo(dir) {
			if err = repo.Push(cmd.Context(), dir); err != nil {
				err = fmt.Errorf("this device is trusted in auth.yml, but the push failed, so no hub knows it yet: "+
					"push the configuration, then run this again: %w", err)
			}
		}
	}
	if err != nil {
		return err
	}

	hubURL := o.hub
	if hubURL == "" {
		for _, h := range knownHubs(dir) {
			if h.Address != "" {
				hubURL = h.Address
				break
			}
		}
	}
	split, err := config.Guarded(dir)
	if err != nil {
		return err
	}
	if split {
		if hubURL == "" {
			return errors.New("the configuration is split and names no hub address: run this again with " +
				"--hub http://<a hub's tailnet address>:7533")
		}
		if err := waitHubTrusts(cmd.Context(), hubURL); err != nil {
			return err
		}
		if err := step("hub", "sync"); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "hub sync did not finish (%v); going on with %s\n", err, hubURL)
		}
		if err := step("config", "sync", "--hub", hubURL); err != nil {
			return err
		}
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	if hubURL != "" {
		if err := waitHubTrusts(cmd.Context(), hubURL); err != nil {
			return err
		}
	}
	admins, missed := authorizeMachines(cmd.Context(), out, dir, cfg, hubURL)
	printLeftToBring(out, admins)
	if missed > 0 {
		return fmt.Errorf("%d workspace(s) did not authorize this computer's key: run this again once the hub answers", missed)
	}
	return nil
}

// cloneConfiguration puts the repository in dir, or accepts a dir that
// already holds a configuration cloned from it.
func cloneConfiguration(ctx context.Context, out io.Writer, repository, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, config.FileName)); err == nil {
		fmt.Fprintf(out, "%s already holds a configuration: using it.\n", dir)
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty and holds no %s: clone into an empty folder, or pass --config",
			dir, config.FileName)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	if err := gitClone(ctx, repository, dir); err != nil {
		return err
	}
	fmt.Fprintf(out, "Cloned the configuration into %s.\n", dir)
	return nil
}

// adminLeft is a machine whose administrator login this computer cannot
// authorize itself, with the key to authorize there.
type adminLeft struct{ machine, user, public string }

// authorizeMachines gives this computer a key for every machine it has none
// for, and has each workspace authorize it through the hub.
// A key this computer already has is authorized again: the command adds a
// line only when it is missing, and a join that stopped halfway must finish.
func authorizeMachines(ctx context.Context, out io.Writer, dir string, cfg config.Config, hubURL string) ([]adminLeft, int) {
	var left []adminLeft
	missed := 0
	for _, m := range cfg.Machines {
		switch {
		case m.Self || m.OtherDevice:
			continue
		case m.Key == "" && m.AgentKey != "":
			fmt.Fprintf(out, "%s logs in with a key the SSH agent holds: nothing to make here.\n", m.Name)
			continue
		case m.Key == "":
			fmt.Fprintf(out, "%s logs in with whatever the SSH agent offers: nothing to make here.\n", m.Name)
			continue
		}
		var public string
		if _, err := os.Stat(m.KeyPath()); err == nil {
			if public, err = keys.PublicFor(m.KeyPath()); err != nil {
				fmt.Fprintf(out, "%s: cannot read this computer's key: %v\n", m.Name, err)
				missed++
				continue
			}
			fmt.Fprintf(out, "%s: this computer already has its key.\n", m.Name)
		} else {
			path, made, err := keys.Generate(keys.Dir(dir), filepath.Base(m.Key))
			if err != nil {
				fmt.Fprintf(out, "%s: could not make a key: %v\n", m.Name, err)
				missed++
				continue
			}
			public = made
			fmt.Fprintf(out, "%s: made a key for this computer at %s.\n", m.Name, path)
		}
		for _, w := range cfg.WorkspacesOn(m.Name) {
			if hubURL == "" {
				fmt.Fprintf(out, "  %s: no hub to ask; authorize it from a computer that reaches it.\n", w.Name)
				missed++
				continue
			}
			result, err := hubRun(ctx, hubURL, w.Name, authorizeKeyCommand(public))
			switch {
			case err != nil:
				fmt.Fprintf(out, "  %s: not authorized: %v\n", w.Name, err)
				missed++
			case result.ExitCode != 0:
				fmt.Fprintf(out, "  %s: not authorized: exit %d: %s\n", w.Name, result.ExitCode, strings.TrimSpace(result.Output))
				missed++
			default:
				fmt.Fprintf(out, "  %s: authorized.\n", w.Name)
			}
		}
		if !m.AccountOnly() {
			left = append(left, adminLeft{machine: m.Name, user: m.User, public: public})
		}
	}
	return left, missed
}

// authorizeKeyCommand adds one line to the account's authorized_keys, once.
func authorizeKeyCommand(public string) string {
	line := quoteForShell(strings.TrimSpace(public))
	return "umask 077; mkdir -p ~/.ssh && touch ~/.ssh/authorized_keys && " +
		"{ grep -qxF " + line + " ~/.ssh/authorized_keys || printf '%s\\n' " + line + " >> ~/.ssh/authorized_keys; }"
}

func printLeftToBring(out io.Writer, admins []adminLeft) {
	w := bufio.NewWriter(out)
	defer func() { _ = w.Flush() }()
	if len(admins) > 0 {
		fmt.Fprintln(w, "\nAdministrator logins are left to a computer that already has them. There, run:")
		for _, a := range admins {
			fmt.Fprintf(w, "  devmachine run --machine %s -- %s\n", a.machine, quoteForShell(authorizeKeyCommand(a.public)))
		}
	}
	fmt.Fprintln(w, "\nSecrets stay on the computer that set them: `devmachine secrets list` names the ones to set again here.")
}

// alreadyTrusted says whether auth.yml already holds this device's key, so a
// second join, after one that stopped halfway, does not ask again.
func alreadyTrusted(dir string) (bool, string) {
	stateDir, err := device.Dir()
	if err != nil {
		return false, ""
	}
	line, err := device.PublicKey(stateDir)
	if err != nil {
		return false, ""
	}
	f, err := auth.Read(dir)
	if err != nil {
		return false, ""
	}
	d, ok := f.Find(fingerprintOf(line))
	return ok && d.Role == auth.Principal, d.Name
}

// waitHubTrusts waits until the hub answers this device's signed requests.
// It asks /v1/health, which every hub serves, rather than the pairing
// endpoints, which a hub without pairing does not.
func waitHubTrusts(ctx context.Context, hubURL string) error {
	deadline := time.Now().Add(pairTrustWait)
	for {
		if signedJSON(ctx, hubURL, http.MethodGet, "/v1/health", nil, nil) == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s does not trust this device yet: the change that trusts it may not have reached it. "+
				"Run this again in a minute", hubURL)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pairPoll):
		}
	}
}
