package commands

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/delegate"
	"github.com/mydevmachine/devmachine/internal/device"
	"github.com/mydevmachine/devmachine/internal/layer"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/serve"
	"github.com/spf13/cobra"
)

// delegateHubsFile lists, in a delegate's state directory, the hubs it asks.
// A delegate has no configuration to read them from.
const delegateHubsFile = "delegate-hubs.json"

//go:embed delegate_skill.md
var delegateSkill string

type delegateHubs struct {
	Format int           `json:"format"`
	Hubs   []delegateHub `json:"hubs"`
}

type delegateHub struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// ---- the operator's side -------------------------------------------------

func newWorkspacesDelegateCmd(opts *options) *cobra.Command {
	var (
		to     []string
		can    string
		remove bool
		yes    bool
	)
	c := &cobra.Command{
		Use:   "delegate [workspace]",
		Short: "Let a workspace work in other workspaces you name, or list the ones that do",
		Long: "A delegate reaches the workspaces in --to and no other, through the hubs, at one of three levels:\n\n" +
			"  read      list sessions and read what they show\n" +
			"  sessions  that, and start, type into and end sessions\n" +
			"  run       that, and run commands and send files\n\n" +
			"Typing into a shell runs commands, so `sessions` is nearly as much as `run`. A delegate cannot change " +
			"machines, packages or the configuration, and cannot pass its access on.\n\n" +
			"The workspace makes a key of its own, which never leaves it. The list is in the private layer the hubs " +
			"hold, signed by this device, and not in the repository. Naming a delegate again replaces its list. " +
			"With no workspace it lists the delegates.",
		Example: "  devmachine workspaces delegate alice --to bob,carol --can run\n" +
			"  devmachine workspaces delegate alice --remove\n" +
			"  devmachine workspaces delegate",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			f, err := readHubs(dir)
			if err != nil {
				return err
			}
			if len(f.Hubs) == 0 {
				return errors.New("a delegate works through a hub, and there is none: `devmachine hub deploy` makes one")
			}
			switch {
			case len(args) == 0 && (len(to) > 0 || remove):
				return errors.New("name the workspace that is the delegate")
			case len(args) == 0:
				return listDelegates(cmd, opts, dir, f.Hubs)
			case remove && len(to) > 0:
				return errors.New("give --to or --remove, not both")
			case remove:
				return removeDelegate(cmd, opts, dir, f.Hubs, args[0])
			case len(to) == 0:
				return errors.New("--to names the workspaces it may work in")
			}
			return addDelegate(cmd, opts, dir, f.Hubs, args[0], to, delegate.Level(can), yes)
		},
	}
	c.Flags().StringSliceVar(&to, "to", nil, "the workspaces it may work in, one by one")
	c.Flags().StringVar(&can, "can", string(delegate.Read), "what it may do there: read, sessions or run")
	c.Flags().BoolVar(&remove, "remove", false, "take the delegate's access away")
	c.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return c
}

// editDelegates changes the list on the hubs, signed by this device.
func editDelegates(ctx context.Context, dir string, hubs []hubEntry, edit func(*delegate.File) error) (privateSync, error) {
	return syncPrivateWith(ctx, dir, hubs, false, func(files map[string]string) error {
		list, err := delegate.Parse(files)
		if err != nil {
			return err
		}
		if err := edit(&list); err != nil {
			return err
		}
		return list.Put(files)
	})
}

func readDelegates(ctx context.Context, dir string, hubs []hubEntry) (delegate.File, error) {
	var list delegate.File
	_, err := editDelegates(ctx, dir, hubs, func(f *delegate.File) error {
		list = *f
		return errOnlyReading
	})
	if errors.Is(err, errOnlyReading) {
		err = nil
	}
	return list, err
}

var errOnlyReading = errors.New("only reading")

func listDelegates(cmd *cobra.Command, opts *options, dir string, hubs []hubEntry) error {
	// A round of its own, not only a read: it settles versions made apart.
	var list delegate.File
	s, err := editDelegates(cmd.Context(), dir, hubs, func(f *delegate.File) error {
		list = *f
		if base, err := layer.OpenBase(dir).Held(); err == nil && base == nil && len(f.Delegates) == 0 {
			return errOnlyReading
		}
		return nil
	})
	if err != nil && !errors.Is(err, errOnlyReading) {
		return err
	}
	reportMissed(cmd.ErrOrStderr(), s)
	if opts.format == formatJSON {
		if list.Delegates == nil {
			list.Delegates = []delegate.Delegate{}
		}
		return writeJSON(cmd.OutOrStdout(), map[string]any{"delegates": list.Delegates})
	}
	if len(list.Delegates) == 0 {
		cmd.Println("No workspace is a delegate. `devmachine workspaces delegate <workspace> --to <others>` makes one.")
		return nil
	}
	for _, d := range list.Delegates {
		cmd.Printf("%-20s %-9s %s\n", d.Name, d.Can, strings.Join(d.To, ", "))
	}
	return nil
}

func addDelegate(cmd *cobra.Command, opts *options, dir string, hubs []hubEntry, name string, to []string, can delegate.Level, yes bool) error {
	ctx := cmd.Context()
	cfg, err := loadConfig(opts)
	if err != nil {
		return err
	}
	for _, t := range append([]string{name}, to...) {
		if _, err := cfg.Workspace(t); err != nil {
			return err
		}
	}
	devices, err := trustedDevicesFor(dir)
	if err != nil {
		return err
	}
	// Refused before a machine is reached, with a key that is only a stand-in.
	stand := delegate.Delegate{Name: name, To: to, Can: can, Key: standInKey}
	if err := (&delegate.File{}).Set(stand, auth.File{}); err != nil {
		return err
	}
	able, err := hubsWithDelegates(ctx, cmd, hubs)
	if err != nil {
		return err
	}
	before, err := readDelegates(ctx, dir, hubs)
	if err != nil {
		return err
	}
	cmd.Printf("%s would work in %s, and could %s there.\n", name, strings.Join(to, ", "), describeLevel(can))
	for _, line := range before.Chains(stand) {
		cmd.Printf("Note: %s.\n", line)
	}
	if !yes {
		ok, err := confirm(cmd.InOrStdin(), cmd.OutOrStdout(), "Give it that access?")
		if err != nil {
			return err
		}
		if !ok {
			return errDeclined
		}
	}

	m, w, err := cfg.MachineFor(name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client, _, err := dialMux(ctx, m, w.LinuxUser())
	if err != nil {
		return err
	}
	defer client.Close()
	binary, key, err := delegateKey(ctx, client, name)
	if err != nil {
		return err
	}
	s, err := editDelegates(ctx, dir, hubs, func(f *delegate.File) error {
		return f.Set(delegate.Delegate{Name: name, Key: key, To: to, Can: can, Since: now().UTC()}, devices)
	})
	if err != nil {
		return err
	}
	reportMissed(cmd.ErrOrStderr(), s)
	if err := setUpDelegate(ctx, client, binary, able); err != nil {
		return fmt.Errorf("%s has the access, but was not set up to use it: run this again: %w", name, err)
	}
	if out, err := client.Run(ctx, quoteForShell(binary)+" delegate list 2>&1"); err != nil {
		return fmt.Errorf("%s has the access, but reaches no hub from its machine: %s", name, firstOf(strings.TrimSpace(out), err.Error()))
	}
	cmd.Printf("%s works in %s now. An agent there finds the skill work-in-other-workspaces in its next session.\n", name, strings.Join(to, ", "))
	return nil
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func describeLevel(l delegate.Level) string {
	switch l {
	case delegate.Run:
		return "run commands, send files and use sessions"
	case delegate.Sessions:
		return "start, type into and end sessions, which runs commands too"
	}
	return "read sessions"
}

// hubsWithDelegates are the hubs that know delegates. One that does not
// refuses a delegate's key, so it is named and left out.
func hubsWithDelegates(ctx context.Context, cmd *cobra.Command, hubs []hubEntry) ([]delegateHub, error) {
	var able []delegateHub
	var errs []error
	for _, h := range hubs {
		caps, err := hubCapabilities(ctx, h.Address)
		if err == nil && !containsString(caps, serve.CapDelegates) {
			err = errors.New("is too old for delegates: update it with `devmachine update`")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
			continue
		}
		able = append(able, delegateHub{Name: h.Name, Address: h.Address})
	}
	if len(able) == 0 {
		return nil, fmt.Errorf("no hub can hold a delegate:\n%w", errors.Join(errs...))
	}
	for _, err := range errs {
		cmd.PrintErrf("Left out: %v\n", err)
	}
	return able, nil
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// delegateKey finds a CLI in the workspace that knows this command, and the
// key it makes for itself.
func delegateKey(ctx context.Context, client remote.Client, name string) (binary, key string, err error) {
	out, err := client.Run(ctx, `for b in "$HOME/.local/bin/devmachine" `+sentinelBinary+` "$(command -v devmachine 2>/dev/null)"; do
  if [ -n "$b" ] && [ -x "$b" ] && "$b" delegate list --help >/dev/null 2>&1; then echo "$b"; exec "$b" --format json device show; fi
done
echo none`)
	if err != nil {
		return "", "", fmt.Errorf("reading the key of %s: %w", name, err)
	}
	binary, body, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if binary == "none" {
		return "", "", fmt.Errorf("%s has no devmachine CLI that knows delegates: `devmachine sentinel deploy` its machine, "+
			"which puts this release there", name)
	}
	var info deviceInfo
	if err := json.Unmarshal([]byte(body), &info); err != nil || info.PublicKey == "" {
		return "", "", fmt.Errorf("reading the key of %s from %q", name, body)
	}
	return binary, strings.TrimSpace(info.PublicKey), nil
}

const (
	delegateSkillDir  = ".agents/skills/work-in-other-workspaces"
	delegateSkillLink = ".claude/skills/work-in-other-workspaces"
)

// setUpDelegate leaves the hubs' addresses and the skill in the workspace. A
// skill of that name somebody else wrote is not touched.
func setUpDelegate(ctx context.Context, client remote.Client, binary string, hubs []delegateHub) error {
	body, err := json.Marshal(delegateHubs{Format: 1, Hubs: hubs})
	if err != nil {
		return err
	}
	q := quoteForShell
	skill := strings.ReplaceAll(delegateSkill, "{{BINARY}}", binary)
	_, err = client.Run(ctx, `set -e; umask 077; cd "$HOME"
state=${DEVMACHINE_STATE:-${XDG_STATE_HOME:+$XDG_STATE_HOME/devmachine}}; state=${state:-$HOME/.local/state/devmachine}
printf '%s' `+q(string(body))+` > "$state/`+delegateHubsFile+`"
if [ ! -e `+delegateSkillDir+` ] || [ -e `+delegateSkillDir+`/.devmachine-delegate ]; then
  mkdir -p `+delegateSkillDir+` .claude/skills
  : > `+delegateSkillDir+`/.devmachine-delegate
  printf '%s' `+q(skill)+` > `+delegateSkillDir+`/SKILL.md
  [ -e `+delegateSkillLink+` ] || ln -s ../../`+delegateSkillDir+` `+delegateSkillLink+`
fi`)
	return err
}

const removeDelegateScript = `cd "$HOME"
state=${DEVMACHINE_STATE:-${XDG_STATE_HOME:+$XDG_STATE_HOME/devmachine}}; state=${state:-$HOME/.local/state/devmachine}
rm -f "$state/` + delegateHubsFile + `"
if [ -e ` + delegateSkillDir + `/.devmachine-delegate ]; then
  [ -L ` + delegateSkillLink + ` ] && rm -f ` + delegateSkillLink + `
  rm -f ` + delegateSkillDir + `/SKILL.md ` + delegateSkillDir + `/.devmachine-delegate
  rmdir ` + delegateSkillDir + ` 2>/dev/null || true
fi`

func removeDelegate(cmd *cobra.Command, opts *options, dir string, hubs []hubEntry, name string) error {
	s, err := editDelegates(cmd.Context(), dir, hubs, func(f *delegate.File) error {
		if !f.Remove(name) {
			return fmt.Errorf("%s is not a delegate", name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	cmd.Printf("%s no longer works in any other workspace.\n", name)
	for _, h := range hubs {
		if err := s.Missed[h.Name]; err != nil {
			cmd.PrintErrf("%s did not hear of it (%v). Until it copies the change from another hub, it still lets %s in: "+
				"run `devmachine workspaces delegate` once it answers, to be sure.\n", h.Name, err, name)
		}
	}
	if s.Saved != "" {
		reportMissed(cmd.ErrOrStderr(), privateSync{Saved: s.Saved, Ours: s.Ours})
	}
	// The access is gone; what is left in the workspace opens nothing.
	left := func(err error) {
		cmd.PrintErrf("Its skill and list of hubs are still in the workspace, and open nothing: %v\n", err)
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		return err
	}
	m, w, err := cfg.MachineFor(name)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	client, _, err := dialMux(ctx, m, w.LinuxUser())
	if err != nil {
		left(err)
		return nil
	}
	defer client.Close()
	if _, err := client.Run(ctx, removeDelegateScript); err != nil {
		left(err)
	}
	return nil
}

// forgetDelegations takes a workspace that is gone out of the delegates, so
// that one made later under its name does not inherit anything.
func forgetDelegations(cmd *cobra.Command, dir, name string) {
	hubs, err := readHubs(dir)
	if errors.Is(err, errHubAddresses) {
		cmd.PrintErrf("%s may still be a delegate, or be named in one, on the hubs: %v\n"+
			"Run `devmachine workspaces delegate` once this computer has the private layer.\n", name, err)
		return
	}
	if err != nil || len(hubs.Hubs) == 0 {
		return
	}
	// The hubs' list, and not this computer's copy, which may be older.
	s, err := editDelegates(cmd.Context(), dir, hubs.Hubs, func(f *delegate.File) error {
		if !f.Forget(name) {
			return errOnlyReading
		}
		return nil
	})
	switch {
	case errors.Is(err, errOnlyReading), errors.Is(err, errHubTooOld):
	case err != nil:
		cmd.PrintErrf("The hubs could not be asked whether %s is a delegate, or worked in by one. A workspace made later under this name "+
			"would get that access: `devmachine workspaces delegate` lists it, and --remove takes it away. %v\n", name, err)
	default:
		cmd.Printf("%s is out of the delegates.\n", name)
		reportMissed(cmd.ErrOrStderr(), s)
	}
}

// ---- the delegate's side ---------------------------------------------------

func newDelegateCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "delegate",
		Short: "Work in the other workspaces this one was given",
		Long: "Run in a workspace that is a delegate: it reaches the workspaces the operator named, through a hub, " +
			"with this workspace's own key. On your own computer, `devmachine workspaces delegate` gives and takes " +
			"that access.",
	}
	c.AddCommand(newDelegateListCmd(opts), newDelegateSessionsCmd(), newDelegateScreenCmd(), newDelegateNewCmd(),
		newDelegateSendCmd(), newDelegateKeysCmd(), newDelegateKillCmd(), newDelegateRunCmd())
	return c
}

func readDelegateHubs() (delegateHubs, string, error) {
	var f delegateHubs
	stateDir, err := device.Dir()
	if err != nil {
		return f, "", err
	}
	body, err := os.ReadFile(filepath.Join(stateDir, delegateHubsFile))
	if errors.Is(err, os.ErrNotExist) {
		return f, "", errors.New("this workspace is not a delegate: `devmachine workspaces delegate`, on the operator's computer, makes it one")
	}
	if err != nil {
		return f, "", err
	}
	if err := json.Unmarshal(body, &f); err != nil {
		return f, "", fmt.Errorf("reading %s: %w", delegateHubsFile, err)
	}
	return f, stateDir, nil
}

// askHub calls the first hub that can be reached, signed with this
// workspace's key, and reads its answer into out. Another hub is tried only
// when the connection was never made, so nothing is done twice.
func askHub(ctx context.Context, method, path string, in, out any) error {
	f, stateDir, err := readDelegateHubs()
	if err != nil {
		return err
	}
	signer, err := device.Key(stateDir)
	if err != nil {
		return err
	}
	var body []byte
	if in != nil {
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	var errs []error
	for _, h := range f.Hubs {
		err := askOneHub(ctx, h, signer, method, path, body, out)
		var op *net.OpError
		if !errors.As(err, &op) || op.Op != "dial" {
			return err
		}
		errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
	}
	return fmt.Errorf("no hub answers: %w", errors.Join(errs...))
}

func askOneHub(ctx context.Context, h delegateHub, signer ssh.Signer, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(h.Address, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if err := auth.Sign(req, signer, body, now()); err != nil {
		return err
	}
	client := http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		_, message := hubProblem(resp)
		return fmt.Errorf("%s refused: %s", h.Name, message)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
		return fmt.Errorf("reading the answer of %s: %w", h.Name, err)
	}
	return nil
}

func workspacePath(parts ...string) string {
	path := "/v1/workspaces"
	for _, p := range parts {
		path += "/" + url.PathEscape(p)
	}
	return path
}

func newDelegateListCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "The workspaces this one works in, and what it may do there", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var a struct {
				Workspaces []struct {
					Name    string         `json:"name"`
					Machine string         `json:"machine"`
					Can     delegate.Level `json:"can"`
				} `json:"workspaces"`
			}
			if err := askHub(cmd.Context(), http.MethodGet, "/v1/workspaces", nil, &a); err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), a)
			}
			for _, w := range a.Workspaces {
				cmd.Printf("%-20s %-9s on %s\n", w.Name, w.Can, w.Machine)
			}
			return nil
		},
	}
}

func newDelegateSessionsCmd() *cobra.Command {
	return &cobra.Command{
		Use: "sessions [workspace]", Short: "The sessions there, as JSON", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "/v1/sessions"
			if len(args) == 1 {
				path += "?workspace=" + url.QueryEscape(args[0])
			}
			var a map[string]any
			if err := askHub(cmd.Context(), http.MethodGet, path, nil, &a); err != nil {
				return err
			}
			return writeJSON(cmd.OutOrStdout(), a)
		},
	}
}

func newDelegateScreenCmd() *cobra.Command {
	var lines int
	c := &cobra.Command{
		Use: "screen <workspace> <session>", Short: "Print what a session shows", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var a struct {
				Screen string `json:"screen"`
			}
			if err := askHub(cmd.Context(), http.MethodGet,
				workspacePath(args[0], "sessions", args[1], "screen")+"?lines="+strconv.Itoa(lines), nil, &a); err != nil {
				return err
			}
			cmd.Println(a.Screen)
			return nil
		},
	}
	c.Flags().IntVar(&lines, "lines", 300, "how many lines back to reach")
	return c
}

func newDelegateNewCmd() *cobra.Command {
	var directory, command string
	c := &cobra.Command{
		Use: "new <workspace> <session>", Short: "Start a session", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var a map[string]any
			in := map[string]string{"name": args[1], "directory": directory, "command": command}
			if err := askHub(cmd.Context(), http.MethodPost, workspacePath(args[0], "sessions"), in, &a); err != nil {
				return err
			}
			cmd.Printf("Started %s in %s.\n", args[1], args[0])
			return nil
		},
	}
	c.Flags().StringVar(&directory, "directory", "", "the folder it starts in (default: the account's home)")
	c.Flags().StringVar(&command, "command", "", "what to type into it first, such as claude")
	return c
}

func delegateInput(cmd *cobra.Command, workspace, session string, in any) error {
	var a map[string]any
	return askHub(cmd.Context(), http.MethodPost, workspacePath(workspace, "sessions", session, "input"), in, &a)
}

func newDelegateSendCmd() *cobra.Command {
	var noSubmit bool
	c := &cobra.Command{
		Use: "send <workspace> <session> <text>", Short: "Type text into a session and press Return", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return delegateInput(cmd, args[0], args[1], map[string]any{"text": args[2], "submit": !noSubmit})
		},
	}
	c.Flags().BoolVar(&noSubmit, "no-submit", false, "do not press Return")
	return c
}

func newDelegateKeysCmd() *cobra.Command {
	return &cobra.Command{
		Use: "keys <workspace> <session> <key>...", Short: "Press keys by name, such as Escape or C-c", Args: cobra.MinimumNArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return delegateInput(cmd, args[0], args[1], map[string]any{"keys": args[2:]})
		},
	}
}

func newDelegateKillCmd() *cobra.Command {
	return &cobra.Command{
		Use: "kill <workspace> <session>", Short: "End a session and every program in it", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var a map[string]any
			return askHub(cmd.Context(), http.MethodDelete, workspacePath(args[0], "sessions", args[1]), nil, &a)
		},
	}
}

func newDelegateRunCmd() *cobra.Command {
	var timeout time.Duration
	c := &cobra.Command{
		Use: "run <workspace> <command>", Short: "Run a command there, and exit with its code", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			seconds := int(timeout.Seconds())
			if seconds < 1 || seconds > serve.MaxRunSeconds {
				return fmt.Errorf("--timeout is 1s to %ds", serve.MaxRunSeconds)
			}
			var a struct {
				Output    string `json:"output"`
				ExitCode  int    `json:"exit_code"`
				Truncated bool   `json:"truncated"`
			}
			if err := askHub(cmd.Context(), http.MethodPost, workspacePath(args[0], "run"),
				map[string]any{"command": args[1], "timeout_seconds": seconds}, &a); err != nil {
				return err
			}
			cmd.Print(a.Output)
			if a.Truncated {
				return errors.New("the output passed 1 MiB: the rest is dropped and the command was stopped")
			}
			if a.ExitCode != 0 {
				return &exitError{code: a.ExitCode, err: fmt.Errorf("the command exited with %d", a.ExitCode), quiet: true}
			}
			return nil
		},
	}
	c.Flags().DurationVar(&timeout, "timeout", time.Minute, "how long to wait for it, up to 10m")
	return c
}

// standInKey lets the rest of a delegate be checked before its workspace is
// asked for its key. It is nobody's: its private half was never kept.
const standInKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// refuseDelegateKey stops a delegate's key from being trusted as a device:
// it would reach everything, and still show as a delegate.
func refuseDelegateKey(dir, key string) error {
	base, err := layer.OpenBase(dir).Held()
	if err != nil || base == nil {
		return err
	}
	list, err := delegate.Parse(base.Files)
	if err != nil {
		return err
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return nil // Refused by who adds it, with a better message.
	}
	if d, ok := list.Find(ssh.FingerprintSHA256(pub)); ok {
		return fmt.Errorf("this key is the delegate %s's, and trusting it would give that workspace everything: "+
			"`devmachine workspaces delegate %s --remove` first if you mean it", d.Name, d.Name)
	}
	return nil
}
