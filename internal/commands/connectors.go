package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/dns"
	"github.com/mydevmachine/devmachine/internal/provision"
	"github.com/spf13/cobra"
)

const (
	connectorsPackage = "connectors"
	connectorsAPI     = "/api/v1"
	// connectorsAddress is the setting the package's app reads its address
	// from, and the one the package builds its sign-in redirects on.
	connectorsAddress = connectorsPackage + ".base_url"
)

// connectorsError is a refusal from the Connectors service, with the kind
// the service gave it.
type connectorsError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func (e *connectorsError) Error() string { return e.Message }

// askConnectors calls the package's entrypoint on its machine, with stdin on
// its input, and returns what it printed. A seam, so a test answers for the
// machine.
var askConnectors = func(ctx context.Context, opts *options, m config.Machine, stdin string, args ...string) (string, error) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return "", err
	}
	client, _, err := dialMux(ctx, m, "")
	if err != nil {
		return "", err
	}
	defer client.Close()
	// The admin token is root's alone, and an admin login is not always
	// root: on a Mac it never is.
	client = elevate(client)
	base, err := provision.Base(m)
	if err != nil {
		return "", err
	}
	ext, err := dns.Any(dir, m.Name, "", base, connectorsPackage, client)
	if err != nil {
		return "", err
	}
	var out, errOut bytes.Buffer
	if err := ext.CallInput(ctx, args, stdin, &out, &errOut); err != nil {
		if out.Len() > 0 {
			return out.String(), err
		}
		if said := strings.TrimSpace(errOut.String()); said != "" {
			return "", errors.New(said)
		}
		return "", explainHostKey(ctx, m, err)
	}
	return out.String(), nil
}

// openInBrowser opens a page on this computer. A seam, so a test opens none.
var openInBrowser = func(address string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, address).Start()
}

// connectorsPause is how long `connect` waits between two looks at a
// sign-in. A variable, so a test does not wait.
var connectorsPause = 3 * time.Second

// connectorsMachine is the machine the package is on.
func connectorsMachine(cfg config.Config, name string) (config.Machine, error) {
	var hosts []config.Machine
	for _, m := range cfg.Machines {
		if slices.Contains(m.Packages, connectorsPackage) {
			hosts = append(hosts, m)
		}
	}
	if name != "" {
		for _, m := range hosts {
			if m.Name == name {
				return m, nil
			}
		}
		return config.Machine{}, fmt.Errorf("machine %q does not have the %s package: add it with "+
			"`devmachine packages add %s --machine %s`, then sync", name, connectorsPackage, connectorsPackage, name)
	}
	switch len(hosts) {
	case 0:
		return config.Machine{}, fmt.Errorf("no machine has the %s package. Pick a machine in your tailnet that stays on, "+
			"then `devmachine packages add %s --machine <machine>` and `devmachine sync --machine <machine>`",
			connectorsPackage, connectorsPackage)
	case 1:
		return hosts[0], nil
	}
	names := make([]string, len(hosts))
	for i, m := range hosts {
		names[i] = m.Name
	}
	return config.Machine{}, fmt.Errorf("several machines have the %s package (%s): say which with --machine",
		connectorsPackage, strings.Join(names, ", "))
}

func connectorsTarget(opts *options) (config.Machine, error) {
	cfg, err := loadConfig(opts)
	if err != nil {
		return config.Machine{}, err
	}
	return connectorsMachine(cfg, opts.machine)
}

// refusal reads the error a reply carries, when it carries one.
func refusal(out string) error {
	var reply struct {
		Error *connectorsError `json:"error"`
	}
	if json.Unmarshal([]byte(out), &reply) == nil && reply.Error != nil && reply.Error.Message != "" {
		return reply.Error
	}
	return nil
}

// connectorsCall makes one call to the Connectors API and returns the JSON
// it answered. body travels on the entrypoint's input, never as a word.
func connectorsCall(cmd *cobra.Command, opts *options, method, path string, body any) ([]byte, error) {
	m, err := connectorsTarget(opts)
	if err != nil {
		return nil, err
	}
	stdin := ""
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("writing the request: %w", err)
		}
		stdin = string(raw)
	}
	out, err := askConnectors(cmd.Context(), opts, m, stdin, "api", method, connectorsAPI+path)
	if refused := refusal(out); refused != nil {
		return nil, refused
	}
	if err != nil {
		return nil, fmt.Errorf("asking connectors on %s: %w", m.Name, err)
	}
	return []byte(out), nil
}

// connectorsInto makes a call and reads its answer into v.
func connectorsInto(cmd *cobra.Command, opts *options, method, path string, body, v any) ([]byte, error) {
	raw, err := connectorsCall(cmd, opts, method, path, body)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return nil, fmt.Errorf("reading what connectors answered: %w", err)
	}
	return raw, nil
}

// writeRawJSON prints an answer of the API as this CLI prints JSON.
func writeRawJSON(w io.Writer, raw []byte) error {
	var buf bytes.Buffer
	if err := json.Indent(&buf, bytes.TrimSpace(raw), "", "  "); err != nil {
		return fmt.Errorf("rendering JSON: %w", err)
	}
	_, err := fmt.Fprintf(w, "%s\n", buf.Bytes())
	return err
}

func seg(s string) string { return url.PathEscape(s) }

// query writes pairs of name and value as the query of an API path.
func query(pairs ...string) string {
	values := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			values.Set(pairs[i], pairs[i+1])
		}
	}
	if len(values) == 0 {
		return ""
	}
	return "?" + values.Encode()
}

func newTable(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0) }

var connectorStatus = map[string]string{
	"connected":           "connected",
	"needs_auth":          "needs auth",
	"needs_configuration": "needs configuration",
	"error":               "error",
}

func statusWord(s string) string {
	if word, ok := connectorStatus[s]; ok {
		return word
	}
	return s
}

func newConnectorsCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "connectors",
		Short: "The accounts your agents use: connections, groups of them, and the keys to each group",
		Long: "Connectors holds your integrations (MCP servers and APIs) on one machine of your " +
			"tailnet, the one with the " + connectorsPackage + " package. A group is a set of connections " +
			"with an MCP address and keys of its own, so each agent gets what it should reach and " +
			"nothing else, and none of them signs in again.\n\n" +
			"Every command here asks that machine over SSH, as `devmachine run` does, and the service " +
			"answers on the machine itself. The screen in the app and these commands use the same API.\n\n" +
			"With one machine that has the package, --machine is not needed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	c.AddCommand(
		newConnectorsStatusCmd(opts),
		newConnectorsDoctorCmd(opts),
		newConnectorsOpenCmd(opts),
		newConnectorsBrowseCmd(opts),
		newConnectorsCatalogCmd(opts),
		newConnectorsListCmd(opts),
		newConnectorsShowCmd(opts),
		newConnectorsAddCmd(opts),
		newConnectorsRenameCmd(opts),
		newConnectorsRemoveCmd(opts),
		newConnectorsTestCmd(opts),
		newConnectorsRefreshCmd(opts),
		newConnectorsConnectCmd(opts),
		newConnectorsSetupCmd(opts),
		newConnectorsToolsCmd(opts),
		newConnectorsGroupsCmd(opts),
		newConnectorsKeysCmd(opts),
		newConnectorsURLCmd(opts),
		newConnectorsMCPConfigCmd(opts),
	)
	return c
}

// connectorsReport is what the package's entrypoint says about the machine.
type connectorsReport struct {
	Installed    bool   `json:"installed"`
	Running      bool   `json:"running"`
	BaseURL      string `json:"base_url"`
	Publish      string `json:"publish"`
	EngineCommit string `json:"engine_commit"`
	AdminToken   bool   `json:"admin_token"`
	Tailnet      struct {
		State string `json:"state"`
		Name  string `json:"name"`
	} `json:"tailnet"`
	Service *struct {
		Version string `json:"version"`
		Engine  struct {
			Name    string `json:"name"`
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		} `json:"engine"`
		Connections        int      `json:"connections"`
		Groups             int      `json:"groups"`
		AllGroups          []string `json:"all_groups"`
		Connected          int      `json:"connected"`
		NeedsAuth          int      `json:"needs_auth"`
		NeedsConfiguration int      `json:"needs_configuration"`
		Error              int      `json:"error"`
	} `json:"service,omitempty"`
}

func readConnectorsReport(cmd *cobra.Command, opts *options) (config.Machine, connectorsReport, error) {
	var report connectorsReport
	m, err := connectorsTarget(opts)
	if err != nil {
		return m, report, err
	}
	out, err := askConnectors(cmd.Context(), opts, m, "", "status")
	if err != nil {
		return m, report, fmt.Errorf("asking connectors on %s: %w", m.Name, err)
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		return m, report, fmt.Errorf("reading what %s said about connectors: %w", m.Name, err)
	}
	return m, report, nil
}

// connectorsCheck is one line of `connectors doctor`.
type connectorsCheck struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Note string `json:"note,omitempty"`
	Fix  string `json:"fix,omitempty"`
}

func connectorsChecks(m config.Machine, r connectorsReport) []connectorsCheck {
	checks := []connectorsCheck{
		{Name: "installed", OK: r.Installed, Fix: "devmachine sync --machine " + m.Name},
	}
	if r.Publish != "none" {
		joined := r.Tailnet.State == "Running"
		checks = append(checks, connectorsCheck{Name: "tailnet", OK: joined,
			Note: orDash(r.Tailnet.Name), Fix: "devmachine login tailscale --machine " + m.Name})
	}
	checks = append(checks,
		connectorsCheck{Name: "service", OK: r.Running, Fix: "devmachine sync --machine " + m.Name},
		connectorsCheck{Name: "admin token", OK: r.AdminToken,
			Fix: "devmachine secrets set " + connectorsPackage + " && devmachine credentials push"})
	if r.Service != nil {
		checks = append(checks, connectorsCheck{Name: "engine", OK: r.Service.Engine.OK,
			Note: strings.TrimSpace(r.Service.Engine.Name + " " + r.Service.Engine.Message),
			Fix:  "read the engine's log on " + m.Name + ": the package's README says where it is"})
	}
	if r.Service != nil && r.Service.Engine.OK {
		checks = append(checks, connectorsCheck{Name: "groups", OK: true, Note: groupsNote(r.Service.Groups, r.Service.AllGroups)})
	}
	for i := range checks {
		if checks[i].OK {
			checks[i].Fix = ""
		}
	}
	return checks
}

// groupsNote says how many groups there are, and names the first step when
// there is none: an agent has nothing to connect to without a group.
func groupsNote(groups int, all []string) string {
	switch {
	case groups == 0:
		return "none yet: `devmachine connectors groups create everything --all` makes one with everything"
	case len(all) > 0:
		return fmt.Sprintf("%d, and %s holds every connection", groups, strings.Join(all, ", "))
	}
	return fmt.Sprintf("%d", groups)
}

func newConnectorsStatusCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Where Connectors runs, whether it answers, and how many connections wait for you",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			m, r, err := readConnectorsReport(cmd, opts)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), struct {
					Machine string `json:"machine"`
					connectorsReport
				}{m.Name, r})
			}
			state := "not answering"
			if r.Running {
				state = "running"
			}
			cmd.Printf("machine      %s\n", m.Name)
			cmd.Printf("state        %s\n", state)
			cmd.Printf("address      %s\n", orDash(r.BaseURL))
			if s := r.Service; s != nil {
				cmd.Printf("engine       %s\n", s.Engine.Name)
				cmd.Printf("connections  %d (%d connected, %d need auth, %d need configuration, %d in error)\n",
					s.Connections, s.Connected, s.NeedsAuth, s.NeedsConfiguration, s.Error)
				cmd.Printf("groups       %d\n", s.Groups)
				if s.Groups == 0 {
					cmd.Println(noGroupsHint)
				}
			}
			for _, check := range connectorsChecks(m, r) {
				if !check.OK {
					cmd.Printf("problem      %s: %s\n", check.Name, check.Fix)
				}
			}
			return nil
		},
	}
}

func newConnectorsDoctorCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check each thing Connectors needs, and say how to fix what is missing",
		Long:  "It ends with an error when a check fails, so a script can rely on it.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			m, r, err := readConnectorsReport(cmd, opts)
			if err != nil {
				return err
			}
			checks := connectorsChecks(m, r)
			failed := 0
			for _, check := range checks {
				if !check.OK {
					failed++
				}
			}
			if opts.format == formatJSON {
				if err := writeJSON(cmd.OutOrStdout(), map[string]any{"machine": m.Name, "checks": checks, "ok": failed == 0}); err != nil {
					return err
				}
			} else {
				for _, check := range checks {
					mark := "ok  "
					if !check.OK {
						mark = "FAIL"
					}
					line := fmt.Sprintf("%s  %-12s %s", mark, check.Name, check.Note)
					cmd.Println(strings.TrimRight(line, " "))
					if check.Fix != "" {
						cmd.Printf("      fix: %s\n", check.Fix)
					}
				}
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d checks failed on %s", failed, len(checks), m.Name)
			}
			return nil
		},
	}
}

func newConnectorsOpenCmd(opts *options) *cobra.Command {
	var noBrowser bool
	c := &cobra.Command{
		Use:   "open",
		Short: "Make a sign-in code for the Connectors screen, and open it",
		Long: "The screen asks for a code the first time, in the app and in a browser. This makes " +
			"one: it works once and for five minutes. In a terminal the page opens already signed " +
			"in; in the app, type the code.\n\n" +
			"It also remembers the address in your configuration, as the machine's " + connectorsAddress +
			" setting. That is where the app reads which page its Connectors place opens.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var made struct {
				Code      string `json:"code"`
				ExpiresIn int    `json:"expires_in"`
				URL       string `json:"url"`
			}
			if _, err := connectorsInto(cmd, opts, "POST", "/session/codes", nil, &made); err != nil {
				return err
			}
			address, _, _ := strings.Cut(made.URL, "/#")
			saved, saveErr := rememberConnectorsAddress(cmd, opts, address)
			if saveErr != nil {
				cmd.PrintErrf("The address was not remembered (%v). Set it with `devmachine machines edit <machine> --set %s=%s`.\n",
					saveErr, connectorsAddress, address)
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{
					"code": made.Code, "expires_in": made.ExpiresIn, "url": made.URL, "address": address, "address_saved": saved})
			}
			cmd.Printf("address  %s\n", address)
			cmd.Printf("code     %s\n", made.Code)
			cmd.PrintErrf("The code works once, for %d minutes.\n", made.ExpiresIn/60)
			if saved {
				cmd.PrintErrf("Remembered the address as %s, so the app's Connectors place opens it.\n", connectorsAddress)
			}
			if noBrowser || !isTerminal(cmd.OutOrStdout()) {
				return nil
			}
			if err := openInBrowser(made.URL); err != nil {
				cmd.PrintErrf("The browser did not open (%v). Open %s yourself.\n", err, made.URL)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&noBrowser, "no-browser", false, "print the address and the code without opening a browser")
	return c
}

// rememberConnectorsAddress writes the address the service is published on
// as the machine's setting, when it is not there yet. The package's app
// reads it, and the package builds the same address when it is left empty,
// so writing it changes nothing on the machine.
func rememberConnectorsAddress(cmd *cobra.Command, opts *options, address string) (bool, error) {
	if !strings.HasPrefix(address, "https://") {
		return false, nil
	}
	m, err := connectorsTarget(opts)
	if err != nil {
		return false, err
	}
	if known, _ := m.Settings[connectorsAddress].(string); known == address {
		return false, nil
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	defer func() {
		cmd.SetOut(out)
		cmd.SetErr(errOut)
	}()
	edit := machineEditOptions{set: []string{connectorsAddress + "=" + address}, yes: true}
	if err := runMachineEdit(cmd, opts, m.Name, edit); err != nil {
		return false, fmt.Errorf("remembering the address of connectors: %w", err)
	}
	return true, nil
}
