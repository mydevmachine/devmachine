package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"

	"github.com/mydevmachine/devmachine/internal/apps"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/dns"
	"github.com/mydevmachine/devmachine/internal/provision"
	"github.com/spf13/cobra"
)

// viewsAnswer is what `apps data` and `apps run --await` print: always one
// JSON object, so the app reads a failure the same way it reads data.
type viewsAnswer struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	// Data is what a source printed.
	Data any `json:"data,omitempty"`
	// Done is whether an awaited condition holds, and Item what the second
	// command printed.
	Done *bool `json:"done,omitempty"`
	Item any   `json:"item,omitempty"`
	// What a source read a page at a time says beside its rows.
	apps.ViewPage
}

// runViewCommand runs one command of a screen and returns what it printed.
// A seam, so a test answers for the machine.
var runViewCommand = func(ctx context.Context, _ *options, dir string, entry apps.Entry, words []string, stdin string) (string, string, error) {
	return runViewCommandOn(ctx, dir, entry, viewMachine, words, stdin)
}

// viewMachine is the --machine of the command that is running.
var viewMachine string

func runViewCommandOn(ctx context.Context, dir string, entry apps.Entry, on string, words []string, stdin string) (string, string, error) {
	var out, errOut bytes.Buffer
	if entry.Package == "" {
		// One of your own apps: a program on this computer, with no shell.
		run := exec.CommandContext(ctx, words[0], words[1:]...)
		run.Dir, run.Stdin, run.Stdout, run.Stderr = dir, strings.NewReader(stdin), &out, &errOut
		err := run.Run()
		return out.String(), errOut.String(), err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return "", "", err
	}
	machine, workspace, user, err := packageHome(cfg, entry.Package, on)
	if err != nil {
		return "", "", err
	}
	client, _, err := dialMux(ctx, machine, user)
	if err != nil {
		return "", "", err
	}
	defer client.Close()
	if user == "" {
		client = elevate(client)
	}
	base, err := provision.Base(machine)
	if err != nil {
		return "", "", err
	}
	ext, err := dns.Any(dir, machine.Name, workspace, base, entry.Package, client)
	if err != nil {
		return "", "", err
	}
	err = ext.CallInput(ctx, words, stdin, &out, &errOut)
	if err != nil && out.Len() == 0 && errOut.Len() == 0 {
		err = explainHostKey(ctx, machine, err)
	}
	return out.String(), errOut.String(), err
}

// packageMachines are the machines a package's commands can run on: each
// one that has it, then each one with a workspace that does.
func packageMachines(cfg config.Config, pkg string) []string {
	var names []string
	for _, m := range cfg.Machines {
		if slices.Contains(m.Packages, pkg) {
			names = append(names, m.Name)
		}
	}
	for _, w := range cfg.Workspaces {
		if slices.Contains(w.Packages, pkg) && !slices.Contains(names, w.Machine) {
			names = append(names, w.Machine)
		}
	}
	return names
}

// packageHome is where a package's commands run: the first machine that has
// it, else the first workspace that does; with on, only that machine.
func packageHome(cfg config.Config, pkg, on string) (config.Machine, string, string, error) {
	if on != "" && !slices.Contains(packageMachines(cfg, pkg), on) {
		return config.Machine{}, "", "", fmt.Errorf("machine %q does not have the %s package", on, pkg)
	}
	for _, m := range cfg.Machines {
		if slices.Contains(m.Packages, pkg) && (on == "" || m.Name == on) {
			return m, "", "", nil
		}
	}
	for _, w := range cfg.Workspaces {
		if !slices.Contains(w.Packages, pkg) || (on != "" && w.Machine != on) {
			continue
		}
		for _, m := range cfg.Machines {
			if m.Name == w.Machine {
				return m, w.Name, w.LinuxUser(), nil
			}
		}
	}
	return config.Machine{}, "", "", fmt.Errorf("no machine or workspace has the %s package: add it with `devmachine packages add %s`, then sync", pkg, pkg)
}

// viewsApp is the app with this id and its views screen.
func viewsApp(ctx context.Context, opts *options, id string) (apps.Entry, string, error) {
	catalog, dir, err := loadApps(ctx, opts)
	if err != nil {
		return apps.Entry{}, "", err
	}
	entry, ok := catalog.Find(id)
	switch {
	case !ok:
		return apps.Entry{}, "", fmt.Errorf("no app named %q: `devmachine apps list` shows every app there is", id)
	case entry.Screen.Views == nil:
		return apps.Entry{}, "", fmt.Errorf("%s opens a %s screen: only a views screen has sources and actions", id, entry.Screen.Kind)
	case !entry.Available:
		return apps.Entry{}, "", fmt.Errorf("%s is not available: %s", id, entry.UnavailableReason)
	}
	return entry, dir, nil
}

func readViewContext(in io.Reader) (apps.ViewContext, string, error) {
	body, err := io.ReadAll(in)
	if err != nil {
		return apps.ViewContext{}, "", fmt.Errorf("reading the input: %w", err)
	}
	ctx, err := apps.ParseViewContext(string(body))
	return ctx, string(body), err
}

func newAppsDataCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "data <app> <source>",
		Short: "Read one source of a views screen, as the app does",
		Long: "Runs the source's command and prints {\"ok\": true, \"data\": ...}, or " +
			"{\"ok\": false, \"message\": ...} when the command failed. A package's command " +
			"runs on the machine that has the package; one of your own apps' runs on this " +
			"computer. The item a `{field}` of the command is read from comes on the input, " +
			"as {\"item\": {...}}.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			entry, dir, err := viewsApp(cmd.Context(), opts, args[0])
			if err != nil {
				return err
			}
			source, ok := entry.Screen.Views.Sources[args[1]]
			if !ok {
				return fmt.Errorf("%s has no source named %q", args[0], args[1])
			}
			// The input is read only when the source takes a field: a
			// source with none must not wait on a pipe nobody closes.
			var view apps.ViewContext
			if len(apps.Placeholders(source.Run)) > 0 {
				view, _, err = readViewContext(cmd.InOrStdin())
			} else {
				view, err = apps.ParseViewContext("")
			}
			if err != nil {
				return err
			}
			// A source may read a form's values, so a later step can depend
			// on an earlier field. The app sends it no secret.
			words, err := view.Words(source.Run, func(string) bool { return true })
			if err != nil {
				return err
			}
			stdout, stderr, runErr := runViewCommand(cmd.Context(), opts, dir, entry, words, "")
			if runErr != nil {
				return writeJSON(cmd.OutOrStdout(), viewsAnswer{Message: failureOf(stdout, stderr, runErr)})
			}
			data, page, err := apps.SourcePage(source, stdout)
			if err != nil {
				return writeJSON(cmd.OutOrStdout(), viewsAnswer{Message: err.Error()})
			}
			return writeJSON(cmd.OutOrStdout(), viewsAnswer{OK: true, Data: data, ViewPage: page})
		},
	}
	c.Flags().StringVar(&viewMachine, "machine", "", "the machine to run a package's command on, when more than one has the package")
	return c
}

func failureOf(stdout, stderr string, err error) string {
	for _, said := range []string{strings.TrimSpace(stderr), strings.TrimSpace(stdout)} {
		if said != "" {
			return said
		}
	}
	return err.Error()
}

func newAppsRunCmd(opts *options) *cobra.Command {
	var await bool
	c := &cobra.Command{
		Use:   "run <app> <action>",
		Short: "Run one action of a views screen, as the app does",
		Long: "An action is named by where it is written: tabs.<id>.primary, tabs.<id>.row.<n>, " +
			"details.<name>.<n> or forms.<name>.submit. The item it is about and a form's values " +
			"come on the input, as {\"item\": {...}, \"values\": {...}}, and go on to the command " +
			"on its input: a value never becomes an argument unless the screen wrote {form.<id>}, " +
			"and a secret never does. It prints what the command answered, " +
			"{\"ok\": true, ...} or {\"ok\": false, \"errors\": {...}}. --await runs the action's " +
			"second command once and prints {\"ok\": true, \"done\": true|false}.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			entry, dir, err := viewsApp(cmd.Context(), opts, args[0])
			if err != nil {
				return err
			}
			action, form, err := entry.Screen.Views.FindAction(args[1])
			if err != nil {
				return err
			}
			view, sent, err := readViewContext(cmd.InOrStdin())
			if err != nil {
				return err
			}
			run := action.Run
			if await {
				if action.Await == nil {
					return fmt.Errorf("%s does not wait for anything: it has no await", args[1])
				}
				run = action.Await.Run
			}
			if run == "" {
				return fmt.Errorf("%s runs no command: the app does it by itself", args[1])
			}
			allowed := form.ArgumentFields()
			words, err := view.Words(run, func(field string) bool { return allowed[field] })
			if err != nil {
				return err
			}
			if strings.TrimSpace(sent) == "" {
				sent = `{"item":{},"values":{}}`
			}
			stdout, stderr, runErr := runViewCommand(cmd.Context(), opts, dir, entry, words, sent)
			if !await {
				return writeJSON(cmd.OutOrStdout(), apps.ParseViewResult(stdout, stderr, runErr))
			}
			if runErr != nil {
				return writeJSON(cmd.OutOrStdout(), viewsAnswer{Message: failureOf(stdout, stderr, runErr)})
			}
			item, err := apps.SourceItems(apps.ViewSource{}, stdout)
			object, isObject := item.(map[string]any)
			if err != nil || !isObject {
				return writeJSON(cmd.OutOrStdout(), viewsAnswer{Message: "the command an action waits on prints one JSON object"})
			}
			done := apps.ViewContext{Item: object, Values: view.Values}.Holds(action.Await.Until)
			return writeJSON(cmd.OutOrStdout(), viewsAnswer{OK: true, Done: &done, Item: object})
		},
	}
	c.Flags().BoolVar(&await, "await", false, "run the action's second command once, and say whether what it waits for is done")
	c.Flags().StringVar(&viewMachine, "machine", "", "the machine to run a package's command on, when more than one has the package")
	return c
}
