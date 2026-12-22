package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/doctor"
	"github.com/mydevmachine/devmachine/internal/remote"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/spf13/cobra"
)

// errAccountOnly marks a refusal on a machine devmachine may not
// administer, so a caller can tell it from a machine that did not answer.
var errAccountOnly = errors.New("this account only")

// accessName is the level as JSON carries it.
func accessName(m config.Machine) string {
	if m.AccountOnly() {
		return config.AccessAccount
	}
	return config.AccessAdministrator
}

// requireAdministrator refuses a job only an administrator can do, on a
// machine where devmachine holds one account. ways are what to do instead,
// before raising the machine's level, which is always offered last.
func requireAdministrator(m config.Machine, job string, ways ...string) error {
	if !m.AccountOnly() {
		return nil
	}
	ways = append(ways, fmt.Sprintf("`devmachine machines elevate %s` if you may administer it", m.Name))
	return fmt.Errorf("%w: devmachine uses one account on %s (%s), so it cannot %s there; instead, %s",
		errAccountOnly, m.Name, m.User, job, strings.Join(ways, ", or "))
}

// useAWorkspace is the way out for a command that ran as the machine's
// administrator: the same command inside one of its workspaces.
func useAWorkspace(cfg config.Config, m config.Machine, how string) string {
	names := make([]string, 0)
	for _, w := range cfg.WorkspacesOn(m.Name) {
		names = append(names, w.Name)
	}
	if len(names) == 0 {
		return "add the account as a workspace and " + how
	}
	return fmt.Sprintf("%s (%s)", how, strings.Join(names, ", "))
}

// accessCheck is what doctor reports for a machine devmachine holds one
// account of: whether that account still answers. The machine's own checks
// need an administrator, so they are not run, and saying so is not a failure.
func accessCheck(ctx context.Context, m config.Machine) doctor.Check {
	check := doctor.Check{Name: "access"}
	client, _, err := dial(ctx, m, m.User)
	if err != nil {
		check.Status = doctor.StatusFail
		check.Detail = fmt.Sprintf("%s does not answer as %s: %v", m.Name, m.User, err)
		return check
	}
	_ = client.Close()
	check.Status = doctor.StatusPass
	check.Detail = fmt.Sprintf("this account only: %s answers as %s; the machine's own checks need an administrator "+
		"(`devmachine machines elevate %s`)", m.Name, m.User, m.Name)
	return check
}

type elevateOptions struct {
	user          string
	passwordStdin bool
}

func newMachinesElevateCmd(opts *options) *cobra.Command {
	var o elevateOptions
	c := &cobra.Command{
		Use:   "elevate <machine>",
		Short: "Let devmachine administer a machine it held one account of",
		Long: "Raises a machine added as \"this account only\" to administrator, without adding it again. " +
			"It logs in as the administrator with the machine's key, or, when that key does not log in " +
			"there yet, asks for the administrator's password once to install it. The configuration is written " +
			"only once the login is proved to reach root; a key installed for a login that cannot stays " +
			"in its authorized_keys.\n\n" +
			"Afterwards `devmachine setup --machine <machine>` installs Ansible, and `sync` works there.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			return runMachinesElevate(cmd.Context(), dir, cmd.InOrStdin(), cmd.OutOrStdout(), args[0], o)
		},
	}
	c.Flags().StringVar(&o.user, "user", config.DefaultAdminUser,
		"the admin login: root, or an account with passwordless sudo")
	c.Flags().BoolVar(&o.passwordStdin, "password-stdin", false,
		"read the admin password from stdin, used once to install the key")
	return c
}

func runMachinesElevate(ctx context.Context, dir string, in io.Reader, out io.Writer, name string,
	o elevateOptions) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	m, err := cfg.Machine(name)
	if err != nil {
		return err
	}
	if !m.AccountOnly() {
		return fmt.Errorf("devmachine already administers %s: there is nothing to raise", m.Name)
	}
	if o.user == "" {
		return errors.New("--user names the admin login: root, or an account with passwordless sudo")
	}
	var password passwordSource
	if o.passwordStdin {
		given, err := readPasswordStdin(in)
		if err != nil {
			return err
		}
		password = givenPassword(given)
	} else {
		password = askingPassword(bufio.NewReader(in), in, out)
	}

	admin := m
	admin.User, admin.Access = o.user, ""
	client, err := adminLogin(ctx, out, admin, password)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	if err := checkRoot(ctx, client, admin.User); err != nil {
		return err
	}

	if err := config.SetMachineAccess(dir, m.Name, config.AccessAdministrator, admin.User); err != nil {
		return err
	}
	repo.AutoCommit(ctx, dir, "chore(config): let devmachine administer "+m.Name)
	fmt.Fprintf(out, "devmachine administers %s now, as %s.\n", m.Name, admin.User)
	fmt.Fprintf(out, "Next: `devmachine setup --machine %s` installs Ansible, then `devmachine sync --machine %s`.\n",
		m.Name, m.Name)
	return nil
}

// adminLogin logs in as the administrator with the machine's own key, and
// installs that key with the password when it does not log in there yet. The
// connection it returns is one the key opened on its own.
func adminLogin(ctx context.Context, out io.Writer, m config.Machine, password passwordSource) (remote.Client, error) {
	client, address, err := dial(ctx, m, m.User)
	if err == nil {
		fmt.Fprintf(out, "the machine's key already logs in as %s@%s.\n", m.User, address)
		return client, nil
	}
	if !errors.Is(err, remote.ErrAuthRefused) {
		return nil, err
	}
	public, err := machinePublicKey(m)
	if err != nil {
		return nil, err
	}
	if public == "" {
		return nil, fmt.Errorf("the key does not log in as %s, and %s names no one key to install there "+
			"(it logs in with whatever the SSH agent offers): add that key to %s's authorized_keys, then run this again",
			m.User, m.Name, m.User)
	}
	key := chosenKey{Path: m.KeyPath(), Public: public}
	proved, _, err := installWithPassword(ctx, out, m, key, password)
	return proved, err
}

func newMachinesRestrictCmd(opts *options) *cobra.Command {
	var user string
	c := &cobra.Command{
		Use:   "restrict <machine>",
		Short: "Make devmachine use one account of a machine, and nothing on the system",
		Long: "Lowers a machine to \"this account only\", for a server whose owner withdrew administrator " +
			"access or never gave it. devmachine then runs sessions, commands and apps inside that account, " +
			"and refuses, with the reason and what to do, anything that needs an administrator: `sync`, " +
			"`setup`, system packages, new workspaces, `expose add` without --via, and `run` or `ssh` " +
			"without a workspace.\n\n" +
			"--user is the account; left out, it is the machine's only workspace. It proves the machine's " +
			"key logs in there before it writes anything. Nothing on the machine changes: " +
			"`devmachine machines elevate` raises it again.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			return runMachinesRestrict(cmd.Context(), dir, cmd.OutOrStdout(), args[0], user)
		},
	}
	c.Flags().StringVar(&user, "user", "", "the account devmachine keeps; left out, the machine's only workspace's")
	return c
}

func runMachinesRestrict(ctx context.Context, dir string, out io.Writer, name, user string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	m, err := cfg.Machine(name)
	if err != nil {
		return err
	}
	if m.Self {
		return fmt.Errorf("%s is your computer (self: true): devmachine reaches it as you, never through another account",
			m.Name)
	}
	if m.AccountOnly() {
		return fmt.Errorf("devmachine already uses one account on %s (%s)", m.Name, m.User)
	}
	workspaces := cfg.WorkspacesOn(m.Name)
	if user == "" {
		if len(workspaces) != 1 {
			return fmt.Errorf("%s has %d workspaces: say which account devmachine keeps with --user", m.Name, len(workspaces))
		}
		user = workspaces[0].LinuxUser()
	}
	if user == config.DefaultAdminUser {
		return errors.New("root is the administrator: --user names the one account devmachine keeps")
	}

	for _, w := range workspaces {
		if w.LinuxUser() == config.DefaultAdminUser {
			return fmt.Errorf("workspace %s logs in as root on %s, which an account-only machine cannot keep: "+
				"give it another account first (`devmachine workspaces edit %s --user <account>`)", w.Name, m.Name, w.Name)
		}
	}
	account := m
	account.User = user
	client, address, err := dial(ctx, account, user)
	if err != nil {
		return fmt.Errorf("the machine's key has to log in as %s before devmachine can keep that account: %w", user, err)
	}
	_ = client.Close()

	if err := config.SetMachineAccess(dir, m.Name, config.AccessAccount, user); err != nil {
		return err
	}
	repo.AutoCommit(ctx, dir, "chore(config): use one account on "+m.Name)
	fmt.Fprintf(out, "devmachine uses only %s@%s on %s now; nothing on the machine was changed.\n", user, address, m.Name)
	adopted := false
	for _, w := range workspaces {
		adopted = adopted || w.LinuxUser() == user
	}
	if !adopted {
		fmt.Fprintf(out, "No workspace owns %s yet: commands reach it once one does (`user: %s` on a workspace of %s).\n",
			user, user, m.Name)
	}
	return nil
}

// checkAccessFlags refuses a `machines add` whose access flags contradict
// each other, before anything connects.
func checkAccessFlags(opts setupOptions) error {
	switch opts.access {
	case "", config.AccessAdministrator:
		if opts.workspace != "" {
			return errors.New("--workspace names the account of a machine added with --access account")
		}
		return nil
	case config.AccessAccount:
	default:
		return fmt.Errorf("--access is %s or %s, not %q", config.AccessAdministrator, config.AccessAccount, opts.access)
	}
	if opts.unattended() && (opts.user == "" || opts.user == config.DefaultAdminUser) {
		return errors.New("--access account keeps one account, not root's: name it with --user")
	}
	if opts.tailscale {
		return errors.New("--tailscale installs a system package, which --access account leaves to the machine's administrator")
	}
	return nil
}

// accountCanBeKept refuses, before anything connects or is written, an
// account an account-only machine cannot keep: root, which is the
// administrator, or one whose workspace name is already taken.
func accountCanBeKept(cfg config.Config, user, workspace string) error {
	if user == "" || user == config.DefaultAdminUser {
		return errors.New("an account-only machine keeps one account, not root's: give the account's login instead")
	}
	if workspace == "" {
		workspace = user
	}
	if _, err := cfg.Workspace(workspace); err == nil {
		return fmt.Errorf("the account would become the workspace %q, which already exists: name another with --workspace",
			workspace)
	}
	return nil
}

// finishAccountOnly ends `machines add` for a machine devmachine holds one
// account of: the account becomes a workspace, the only door commands have.
func finishAccountOnly(ctx context.Context, dir string, out io.Writer, m config.Machine, opts setupOptions) error {
	name := opts.workspace
	if name == "" {
		name = m.User
	}
	w := config.Workspace{Name: name, Machine: m.Name}
	if name != m.User {
		w.User = m.User
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	if _, err := cfg.Workspace(name); err == nil {
		return fmt.Errorf("%s was added, but a workspace named %q already exists: add one for %s's account with "+
			"`user: %s` and `machine: %s` in %s", m.Name, name, m.User, m.User, m.Name, config.FileName)
	}
	if err := config.AddWorkspace(dir, w); err != nil {
		return err
	}
	repo.AutoCommit(ctx, dir, "chore(config): add workspace "+name)
	fmt.Fprintf(out, "devmachine uses only %s's account on %s, as the workspace %s.\n", m.User, m.Name, name)
	fmt.Fprintf(out, "\nNext: `devmachine run --workspace %s -- uptime`, or `devmachine ssh %s`.\n", name, name)
	return nil
}
