package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type catalogEntry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Summary  string   `json:"summary"`
	Kind     string   `json:"kind"`
	URL      string   `json:"url"`
	SpecURL  string   `json:"spec_url"`
	BaseURL  string   `json:"base_url"`
	Docs     string   `json:"docs"`
	Added    []string `json:"added"`
	Auth     struct {
		Type   string   `json:"type"`
		Scopes []string `json:"scopes"`
	} `json:"auth"`
	Setup        []setupField `json:"setup"`
	Instructions []string     `json:"instructions"`
}

type setupField struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Secret   bool   `json:"secret"`
	Required bool   `json:"required"`
	Help     string `json:"help"`
	Set      bool   `json:"set"`
	Value    string `json:"value"`
}

type connectionRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Origin  string `json:"origin"`
	Catalog string `json:"catalog"`
	Auth    string `json:"auth"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Tools   struct {
		Total   int `json:"total"`
		Enabled int `json:"enabled"`
	} `json:"tools"`
	Groups []string `json:"groups"`
}

type connectorTool struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	ReadOnly    *bool  `json:"read_only"`
}

type setupView struct {
	Connection   string       `json:"connection"`
	Title        string       `json:"title"`
	Catalog      string       `json:"catalog"`
	Docs         string       `json:"docs"`
	Instructions []string     `json:"instructions"`
	RedirectURL  string       `json:"redirect_url"`
	Fields       []setupField `json:"fields"`
	Complete     bool         `json:"complete"`
}

func authWord(auth string, setup []setupField) string {
	switch {
	case auth == "none":
		return "none"
	case auth == "bearer":
		return "token"
	case len(setup) > 0:
		return "sign-in, your own app"
	}
	return "sign-in"
}

func newConnectorsCatalogCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "catalog",
		Short: "The services Connectors knows how to add",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	var category string
	list := &cobra.Command{
		Use:     "list [words]",
		Aliases: []string{"search"},
		Short:   "List the catalog, or the entries that match some words",
		RunE: func(cmd *cobra.Command, args []string) error {
			asked := query("q", strings.Join(args, " "), "category", category)
			var reply struct {
				Entries []catalogEntry `json:"entries"`
			}
			raw, err := connectorsInto(cmd, opts, "GET", "/catalog"+asked, nil, &reply)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			if len(reply.Entries) == 0 {
				cmd.Println("Nothing in the catalog matches. Add it yourself: `devmachine connectors add --name <name> --mcp <url>`.")
				return nil
			}
			w := newTable(cmd.OutOrStdout())
			fmt.Fprintln(w, "ID\tNAME\tCATEGORY\tAUTH\tADDED AS")
			for _, e := range reply.Entries {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.ID, e.Name, e.Category, authWord(e.Auth.Type, e.Setup), orDash(strings.Join(e.Added, ", ")))
			}
			return w.Flush()
		},
	}
	list.Flags().StringVar(&category, "category", "", "only this category, such as Cloud or Payments")
	show := &cobra.Command{
		Use:   "show <id>",
		Short: "One catalog entry: where it answers, how it signs in and what it needs from you first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var e catalogEntry
			raw, err := connectorsInto(cmd, opts, "GET", "/catalog/"+seg(args[0]), nil, &e)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			cmd.Printf("%s (%s)\n%s\n\n", e.Name, e.ID, e.Summary)
			cmd.Printf("category  %s\n", e.Category)
			cmd.Printf("kind      %s\n", e.Kind)
			cmd.Printf("address   %s\n", orDash(strings.TrimSpace(e.URL+e.SpecURL)))
			cmd.Printf("auth      %s\n", authWord(e.Auth.Type, e.Setup))
			cmd.Printf("docs      %s\n", e.Docs)
			printSetupSteps(cmd, e.Instructions, e.Setup)
			return nil
		},
	}
	c.AddCommand(list, show)
	return c
}

func printSetupSteps(cmd *cobra.Command, instructions []string, fields []setupField) {
	if len(instructions) > 0 {
		cmd.Println()
		for i, line := range instructions {
			cmd.Printf("%d. %s\n", i+1, line)
		}
	}
	if len(fields) == 0 {
		return
	}
	cmd.Println()
	w := newTable(cmd.OutOrStdout())
	fmt.Fprintln(w, "FIELD\tWHAT\tSECRET\tSET")
	for _, f := range fields {
		set := "no"
		switch {
		case f.Set && !f.Secret && f.Value != "":
			set = f.Value
		case f.Set:
			set = "yes"
		case !f.Required:
			set = "no (optional)"
		}
		secret := "no"
		if f.Secret {
			secret = "yes"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", f.Name, f.Label, secret, set)
	}
	_ = w.Flush()
}

func printConnections(cmd *cobra.Command, rows []connectionRow) error {
	if len(rows) == 0 {
		cmd.Println("No connections. See `devmachine connectors catalog list`, then `devmachine connectors add <id>`.")
		return nil
	}
	w := newTable(cmd.OutOrStdout())
	fmt.Fprintln(w, "NAME\tORIGIN\tSTATUS\tTOOLS\tGROUPS")
	for _, r := range rows {
		origin := r.Origin
		if r.Catalog != "" && r.Catalog != r.Name {
			origin += " (" + r.Catalog + ")"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d/%d\t%s\n", r.Name, origin, statusWord(r.Status), r.Tools.Enabled, r.Tools.Total,
			orDash(strings.Join(r.Groups, ", ")))
	}
	return w.Flush()
}

type browseRow struct {
	Key        string `json:"key"`
	Connection string `json:"connection"`
	Catalog    string `json:"catalog"`
	Registry   string `json:"registry"`
	Title      string `json:"title"`
	Category   string `json:"category"`
	Origin     string `json:"origin"`
	Installed  bool   `json:"installed"`
	State      string `json:"state"`
	Action     string `json:"action"`
}

// nextStep is the command behind the action a browse row names.
func nextStep(r browseRow) string {
	switch r.Action {
	case "add":
		if r.Registry != "" {
			return "connectors add " + r.Registry
		}
		return "connectors add " + r.Catalog
	case "configure":
		return "connectors setup show " + r.Connection
	case "sign_in":
		return "connectors connect " + r.Connection
	case "test":
		return "connectors test " + r.Connection
	}
	return "-"
}

func newConnectorsBrowseCmd(opts *options) *cobra.Command {
	var filter string
	c := &cobra.Command{
		Use:   "browse [words]",
		Short: "Everything there is to connect: what you added, then what the catalog still offers",
		Long: "One list of every connector, each with its state and the one thing to do next. " +
			"A catalog entry you have not added is `available`; one you added is `needs setup`, " +
			"`needs auth`, `connected` or `error`. --filter narrows it: installed for what you " +
			"added, catalog for what came from the catalog, custom for what you added by hand.\n\n" +
			"With --format json each row carries `state` and `action` (add, configure, sign_in, " +
			"test or none), so a screen draws the list without joining anything itself.",
		RunE: func(cmd *cobra.Command, args []string) error {
			var reply struct {
				Rows []browseRow `json:"rows"`
			}
			raw, err := connectorsInto(cmd, opts, "GET", "/browse"+query("filter", filter, "q", strings.Join(args, " ")), nil, &reply)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			if len(reply.Rows) == 0 {
				cmd.Println("Nothing matches. Add one of your own: `devmachine connectors add --name <name> --mcp <url>`.")
				return nil
			}
			w := newTable(cmd.OutOrStdout())
			fmt.Fprintln(w, "CONNECTOR\tNAME\tORIGIN\tSTATE\tNEXT")
			for _, r := range reply.Rows {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Title, orDash(r.Connection), r.Origin,
					strings.ReplaceAll(r.State, "_", " "), nextStep(r))
			}
			return w.Flush()
		},
	}
	c.Flags().StringVar(&filter, "filter", "", "installed, catalog (the verified ones), registry or custom")
	return c
}

func newConnectorsListCmd(opts *options) *cobra.Command {
	var origin, status string
	c := &cobra.Command{
		Use:   "list [words]",
		Short: "List the connections: where each came from, its status and the groups that use it",
		RunE: func(cmd *cobra.Command, args []string) error {
			wanted := strings.ReplaceAll(strings.ReplaceAll(status, " ", "_"), "-", "_")
			asked := query("origin", origin, "status", wanted, "q", strings.Join(args, " "))
			var reply struct {
				Connections []connectionRow `json:"connections"`
			}
			raw, err := connectorsInto(cmd, opts, "GET", "/connections"+asked, nil, &reply)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			return printConnections(cmd, reply.Connections)
		},
	}
	c.Flags().StringVar(&origin, "origin", "", "catalog, or custom for the ones added by hand")
	c.Flags().StringVar(&status, "status", "", "connected, needs-auth, needs-configuration or error")
	return c
}

func printConnection(cmd *cobra.Command, opts *options, raw []byte, r connectionRow) error {
	if opts.format == formatJSON {
		return writeRawJSON(cmd.OutOrStdout(), raw)
	}
	cmd.Printf("name    %s\n", r.Name)
	cmd.Printf("origin  %s\n", strings.TrimSpace(r.Origin+" "+r.Catalog))
	cmd.Printf("kind    %s\n", r.Kind)
	cmd.Printf("status  %s\n", statusWord(r.Status))
	if r.Message != "" {
		cmd.Printf("note    %s\n", r.Message)
	}
	cmd.Printf("tools   %d of %d on\n", r.Tools.Enabled, r.Tools.Total)
	cmd.Printf("groups  %s\n", orDash(strings.Join(r.Groups, ", ")))
	switch r.Status {
	case "needs_configuration":
		cmd.Printf("Next: `devmachine connectors setup show %s`.\n", r.Name)
	case "needs_auth":
		cmd.Printf("Next: `devmachine connectors connect %s`.\n", r.Name)
	}
	return nil
}

func newConnectorsShowCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "show <connection>",
		Short: "One connection",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var r connectionRow
			raw, err := connectorsInto(cmd, opts, "GET", "/connections/"+seg(args[0]), nil, &r)
			if err != nil {
				return err
			}
			return printConnection(cmd, opts, raw, r)
		},
	}
}

// headerValue reads one --header: `Name=value`, or `Name` alone to be asked
// for the value without echoing it.
func headerValue(cmd *cobra.Command, raw string) (string, string, error) {
	name, value, given := strings.Cut(raw, "=")
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", fmt.Errorf("--header %q: write it as Name=value, or Name alone to be asked for the value", raw)
	}
	if !given {
		asked, err := readSecret(cmd.ErrOrStderr(), "header "+name)
		if err != nil {
			return "", "", err
		}
		value = asked
	}
	if strings.TrimSpace(value) == "" {
		return "", "", fmt.Errorf("--header %s has no value", name)
	}
	return name, strings.TrimSpace(value), nil
}

// endpointValue reads one --endpoint, written `name=METHOD /path`.
func endpointValue(raw string) (map[string]string, error) {
	name, rest, _ := strings.Cut(raw, "=")
	parts := strings.Fields(rest)
	if strings.TrimSpace(name) == "" || len(parts) != 2 || !strings.HasPrefix(parts[1], "/") {
		return nil, fmt.Errorf("--endpoint %q: write it as name=METHOD /path, such as health=GET /health", raw)
	}
	return map[string]string{"name": strings.TrimSpace(name), "method": strings.ToUpper(parts[0]), "path": parts[1]}, nil
}

func newConnectorsAddCmd(opts *options) *cobra.Command {
	var name, mcp, openapi, httpBase, baseURL, transport string
	var headers, endpoints []string
	var oauth bool
	c := &cobra.Command{
		Use:   "add [catalog-id]",
		Short: "Add a connection, from the catalog or one of your own",
		Long: "From the catalog: `connectors add linear`. --name gives it another name, which is how " +
			"the same service is added twice, once for each account.\n\n" +
			"From the registry: `connectors add curated/axiom-co-mcp`, with the id that " +
			"`connectors browse --filter registry` lists. A registry entry is not checked by this " +
			"project: it says where a service answers, and the connection finds out the rest.\n\n" +
			"Your own, with --name and one of:\n" +
			"  --mcp <url>                 an MCP server; --oauth when it signs in through a browser\n" +
			"  --openapi <spec-url>        an API described by an OpenAPI 3 document, as JSON\n" +
			"  --http <base-url>           an API without one, with each --endpoint name=\"METHOD /path\"\n\n" +
			"--header Name=value sends a header with every call. The value is kept as a secret on " +
			"the machine and never shown again. Write --header Name alone to be asked for the value, " +
			"so it stays out of your shell history.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			custom := mcp != "" || openapi != "" || httpBase != ""
			switch {
			case len(args) == 1 && custom:
				return errors.New("name a catalog entry, or describe your own with --mcp, --openapi or --http, not both")
			case len(args) == 1:
				if len(headers)+len(endpoints) > 0 || oauth || baseURL != "" || transport != "" {
					return errors.New("a catalog entry already knows its address and how it signs in: only --name applies")
				}
				if id, isRegistry := strings.CutPrefix(args[0], "registry:"); isRegistry || strings.Contains(args[0], "/") {
					body["registry"] = id
				} else {
					body["catalog"] = args[0]
				}
				if name != "" {
					body["name"] = name
				}
			case !custom:
				return errors.New("say what to add: a catalog id, or --name with --mcp, --openapi or --http")
			default:
				if name == "" {
					return errors.New("a connection of your own needs --name")
				}
				body["name"] = name
				switch {
				case mcp != "" && openapi == "" && httpBase == "":
					body["kind"], body["url"] = "mcp", mcp
					if transport != "" {
						body["transport"] = transport
					}
					if oauth {
						body["auth"] = "oauth"
					}
				case openapi != "" && mcp == "" && httpBase == "":
					body["kind"], body["spec_url"] = "openapi", openapi
					if baseURL != "" {
						body["base_url"] = baseURL
					}
				case httpBase != "" && mcp == "" && openapi == "":
					body["kind"], body["base_url"] = "http", httpBase
					var list []map[string]string
					for _, raw := range endpoints {
						endpoint, err := endpointValue(raw)
						if err != nil {
							return err
						}
						list = append(list, endpoint)
					}
					body["endpoints"] = list
				default:
					return errors.New("--mcp, --openapi and --http are three kinds of connection: give one")
				}
				sent := map[string]string{}
				for _, raw := range headers {
					header, value, err := headerValue(cmd, raw)
					if err != nil {
						return err
					}
					sent[header] = value
				}
				if len(sent) > 0 {
					body["headers"] = sent
				}
			}
			var r connectionRow
			raw, err := connectorsInto(cmd, opts, "POST", "/connections", body, &r)
			if err != nil {
				return err
			}
			return printConnection(cmd, opts, raw, r)
		},
	}
	f := c.Flags()
	f.StringVar(&name, "name", "", "what to call the connection: lower case letters, digits, dashes and underscores")
	f.StringVar(&mcp, "mcp", "", "the address of an MCP server")
	f.StringVar(&openapi, "openapi", "", "the address of an OpenAPI 3 document, as JSON")
	f.StringVar(&httpBase, "http", "", "the base address of an API described with --endpoint")
	f.StringVar(&baseURL, "base-url", "", "with --openapi: where the API answers, when the document does not say")
	f.StringVar(&transport, "transport", "", "with --mcp: http (the default) or sse")
	f.BoolVar(&oauth, "oauth", false, "with --mcp: the server signs in through a browser")
	f.StringArrayVar(&headers, "header", nil, "a header sent with every call, as Name=value or Name alone to be asked; repeat it")
	f.StringArrayVar(&endpoints, "endpoint", nil, "with --http: one call, as name=\"METHOD /path\"; repeat it")
	return c
}

func newConnectorsRenameCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <connection> <name>",
		Short: "Give a connection another name",
		Long:  "Its tools are named after it, so agents see them under the new name from then on.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var r connectionRow
			raw, err := connectorsInto(cmd, opts, "PATCH", "/connections/"+seg(args[0]), map[string]string{"name": args[1]}, &r)
			if err != nil {
				return err
			}
			return printConnection(cmd, opts, raw, r)
		},
	}
}

// agreed asks before something that cannot be taken back, unless --yes said
// so already.
func agreed(cmd *cobra.Command, yes bool, question string) error {
	if yes {
		return nil
	}
	ok, err := confirm(cmd.InOrStdin(), cmd.ErrOrStderr(), question)
	if err != nil {
		return err
	}
	if !ok {
		return errDeclined
	}
	return nil
}

func newConnectorsRemoveCmd(opts *options) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "remove <connection>",
		Short: "Remove a connection, with its stored account and its tools",
		Long:  "Its tools leave every group, and the account it held is deleted from the machine.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := agreed(cmd, yes, fmt.Sprintf("Remove %s and the account it holds?", args[0])); err != nil {
				return err
			}
			raw, err := connectorsCall(cmd, opts, "DELETE", "/connections/"+seg(args[0]), nil)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			cmd.Printf("removed %s\n", args[0])
			return nil
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return c
}

func newConnectorsTestCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "test <connection>",
		Short: "Ask the service behind a connection whether it answers with the stored account",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var result struct {
				OK      bool   `json:"ok"`
				Message string `json:"message"`
			}
			raw, err := connectorsInto(cmd, opts, "POST", "/connections/"+seg(args[0])+"/test", nil, &result)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				if err := writeRawJSON(cmd.OutOrStdout(), raw); err != nil {
					return err
				}
			} else if result.OK {
				cmd.Printf("%s answers: %s\n", args[0], orDash(result.Message))
			}
			if !result.OK {
				return fmt.Errorf("%s does not answer: %s", args[0], orDash(result.Message))
			}
			return nil
		},
	}
}

func newConnectorsRefreshCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "refresh <connection>",
		Short: "Read a connection's tools again, to pick up what the service added or dropped",
		Long:  "A group that took all of the connection's tools, or its read-only ones, takes the new ones too.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var result struct {
				Total, Created, Removed int
			}
			raw, err := connectorsInto(cmd, opts, "POST", "/connections/"+seg(args[0])+"/refresh", nil, &result)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			cmd.Printf("%s has %d tools: %d new, %d gone\n", args[0], result.Total, result.Created, result.Removed)
			return nil
		},
	}
}

func newConnectorsConnectCmd(opts *options) *cobra.Command {
	var noBrowser, noWait bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:     "connect <connection>",
		Aliases: []string{"reconnect"},
		Short:   "Sign a connection in to its account, in a browser, and wait until it is done",
		Long: "It prints the provider's sign-in page and opens it. The provider sends the browser " +
			"back to the Connectors machine, over HTTPS inside your tailnet, so the browser you sign " +
			"in with has to be on a device in the tailnet. The command waits until the account is " +
			"stored, then brings the connection's tools in.\n\n" +
			"A connection that is already signed in says so. Run it again later when the provider " +
			"has ended the session.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "/connections/" + seg(args[0])
			var started struct {
				Connected   bool   `json:"connected"`
				URL         string `json:"url"`
				RedirectURL string `json:"redirect_url"`
			}
			raw, err := connectorsInto(cmd, opts, "POST", path+"/connect", nil, &started)
			if err != nil {
				return err
			}
			asJSON := opts.format == formatJSON
			if started.Connected {
				if asJSON {
					return writeRawJSON(cmd.OutOrStdout(), raw)
				}
				cmd.Printf("%s is already signed in.\n", args[0])
				return nil
			}
			if asJSON && noWait {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			cmd.PrintErrf("Sign in here:\n\n  %s\n\n", started.URL)
			if !noBrowser && isTerminal(cmd.OutOrStdout()) {
				_ = openInBrowser(started.URL)
			}
			if noWait {
				return nil
			}
			cmd.PrintErrf("Waiting for the sign-in to finish (Ctrl-C stops waiting, not the sign-in)...\n")
			row, raw, err := awaitConnection(cmd, opts, path, timeout)
			if err != nil {
				return err
			}
			if asJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			cmd.Printf("%s is signed in, with %d tools.\n", row.Name, row.Tools.Total)
			return nil
		},
	}
	c.Flags().BoolVar(&noBrowser, "no-browser", false, "print the sign-in page without opening a browser")
	c.Flags().BoolVar(&noWait, "no-wait", false, "print the sign-in page and return at once")
	c.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "how long to wait for the sign-in")
	return c
}

func awaitConnection(cmd *cobra.Command, opts *options, path string, timeout time.Duration) (connectionRow, []byte, error) {
	ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
	defer cancel()
	for {
		var row connectionRow
		raw, err := connectorsInto(cmd, opts, "GET", path, nil, &row)
		if err != nil {
			return row, nil, err
		}
		if row.Status == "connected" {
			return row, raw, nil
		}
		select {
		case <-ctx.Done():
			return row, nil, fmt.Errorf("the sign-in did not finish in %s: it is still %s. Run the command again when you are ready",
				timeout, statusWord(row.Status))
		case <-time.After(connectorsPause):
		}
	}
}

func printSetup(cmd *cobra.Command, v setupView) {
	state := "needs configuration"
	if v.Complete {
		state = "configured"
	}
	cmd.Printf("%s (%s): %s\n", v.Connection, v.Title, state)
	if v.RedirectURL != "" {
		cmd.Printf("redirect URL to register: %s\n", v.RedirectURL)
	}
	printSetupSteps(cmd, v.Instructions, v.Fields)
	if !v.Complete {
		cmd.Printf("\nSet a value with `devmachine connectors setup set %s <field>=<value>`, or <field> alone to be asked.\n", v.Connection)
	}
}

func newConnectorsSetupCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "setup",
		Short: "What a connection needs from you before it can sign in: your own app's ids, or a token",
		Long: "Some services only answer an app or a token of your own. `setup show` says what to " +
			"create and where, with the exact redirect address to register, and `setup set` stores the values.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "The connections that take configuration, and whether each has it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var reply struct {
				Setup []setupView `json:"setup"`
			}
			raw, err := connectorsInto(cmd, opts, "GET", "/setup", nil, &reply)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			if len(reply.Setup) == 0 {
				cmd.Println("Nothing needs configuration.")
				return nil
			}
			w := newTable(cmd.OutOrStdout())
			fmt.Fprintln(w, "CONNECTION\tSERVICE\tSTATE\tMISSING")
			for _, v := range reply.Setup {
				var missing []string
				for _, f := range v.Fields {
					if f.Required && !f.Set {
						missing = append(missing, f.Name)
					}
				}
				state := "needs configuration"
				if v.Complete {
					state = "configured"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", v.Connection, v.Title, state, orDash(strings.Join(missing, ", ")))
			}
			return w.Flush()
		},
	}
	show := &cobra.Command{
		Use:   "show <connection>",
		Short: "What to create for a connection, where, and which fields are still missing",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var v setupView
			raw, err := connectorsInto(cmd, opts, "GET", "/setup/"+seg(args[0]), nil, &v)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			printSetup(cmd, v)
			return nil
		},
	}
	var fromStdin bool
	set := &cobra.Command{
		Use:   "set <connection> <field>[=<value>]...",
		Short: "Store the values a connection needs",
		Long: "Write <field>=<value>, or <field> alone to be asked for the value without echoing it: " +
			"that keeps a secret out of your shell history. With --stdin, one field takes its value " +
			"from standard input. A secret value is never shown again by any command.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			values := map[string]string{}
			for _, raw := range args[1:] {
				field, value, given := strings.Cut(raw, "=")
				switch {
				case given:
				case fromStdin:
					if len(args) != 2 {
						return errors.New("--stdin gives the value of one field")
					}
					line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
					if err != nil && line == "" {
						return fmt.Errorf("reading the value: %w", err)
					}
					value = strings.TrimRight(line, "\r\n")
				default:
					asked, err := readSecret(cmd.ErrOrStderr(), field)
					if err != nil {
						return err
					}
					value = asked
				}
				if strings.TrimSpace(value) == "" {
					return fmt.Errorf("%s has no value", field)
				}
				values[field] = value
			}
			var v setupView
			raw, err := connectorsInto(cmd, opts, "PUT", "/setup/"+seg(args[0]), map[string]any{"values": values}, &v)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			printSetup(cmd, v)
			return nil
		},
	}
	set.Flags().BoolVar(&fromStdin, "stdin", false, "read the value of the one field from standard input")
	c.AddCommand(list, show, set)
	return c
}

func newConnectorsToolsCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "tools",
		Short: "The tools a connection brings, and which of them agents may see at all",
		Long: "A tool turned off is hidden from every group. To give one group fewer tools than " +
			"another, leave them on here and choose per group with `connectors groups add --tools`.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	printTools := func(cmd *cobra.Command, raw []byte, tools []connectorTool) error {
		if opts.format == formatJSON {
			return writeRawJSON(cmd.OutOrStdout(), raw)
		}
		if len(tools) == 0 {
			cmd.Println("No tools yet. A connection brings its tools in once it is connected.")
			return nil
		}
		w := newTable(cmd.OutOrStdout())
		fmt.Fprintln(w, "TOOL\tON\tREAD-ONLY\tWHAT")
		for _, t := range tools {
			on, reads := "yes", "unknown"
			if !t.Enabled {
				on = "no"
			}
			if t.ReadOnly != nil {
				reads = map[bool]string{true: "yes", false: "no"}[*t.ReadOnly]
			}
			what := strings.Join(strings.Fields(t.Description), " ")
			if len(what) > 70 {
				what = what[:67] + "..."
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.Name, on, reads, what)
		}
		return w.Flush()
	}
	list := &cobra.Command{
		Use:   "list <connection>",
		Short: "List a connection's tools",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var reply struct {
				Tools []connectorTool `json:"tools"`
			}
			raw, err := connectorsInto(cmd, opts, "GET", "/connections/"+seg(args[0])+"/tools", nil, &reply)
			if err != nil {
				return err
			}
			return printTools(cmd, raw, reply.Tools)
		},
	}
	toggle := func(verb, key, short string) *cobra.Command {
		var all bool
		t := &cobra.Command{
			Use:   verb + " <connection> <tool>...",
			Short: short,
			Args:  cobra.MinimumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				names := args[1:]
				switch {
				case all && len(names) > 0:
					return errors.New("name the tools or pass --all, not both")
				case all:
					names = []string{"*"}
				case len(names) == 0:
					return errors.New("name the tools, or pass --all")
				}
				var reply struct {
					Tools []connectorTool `json:"tools"`
				}
				raw, err := connectorsInto(cmd, opts, "PATCH", "/connections/"+seg(args[0])+"/tools", map[string]any{key: names}, &reply)
				if err != nil {
					return err
				}
				return printTools(cmd, raw, reply.Tools)
			},
		}
		t.Flags().BoolVar(&all, "all", false, "every tool of the connection")
		return t
	}
	c.AddCommand(list,
		toggle("enable", "enable", "Turn tools of a connection on"),
		toggle("disable", "disable", "Turn tools of a connection off, for every group"))
	return c
}

type registryStatus struct {
	Source    string         `json:"source"`
	FetchedAt int64          `json:"fetched_at"`
	Entries   int            `json:"entries"`
	Counts    map[string]int `json:"counts"`
	Problem   string         `json:"problem"`
}

func newConnectorsRegistryCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "registry",
		Short: "The public registry of connectors, beside the ones this project verified",
		Long: "The package ships a catalog of connectors it checked against the live services. The " +
			"machine also fetches the public registry at integrations.sh: thousands more MCP servers " +
			"and APIs, not checked by this project. One service is listed once, and a verified entry " +
			"wins. The machine reads the registry again every day; with no network it keeps the copy " +
			"it has, and with no copy it lists the verified ones only.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	show := func(cmd *cobra.Command, method, path string) error {
		var s registryStatus
		raw, err := connectorsInto(cmd, opts, method, path, nil, &s)
		if err != nil {
			return err
		}
		if opts.format == formatJSON {
			if err := writeRawJSON(cmd.OutOrStdout(), raw); err != nil {
				return err
			}
		} else {
			read := "never"
			if s.FetchedAt > 0 {
				read = time.Unix(s.FetchedAt, 0).UTC().Format("2006-01-02 15:04 UTC")
			}
			cmd.Printf("source     %s\n", s.Source)
			cmd.Printf("read       %s\n", read)
			cmd.Printf("listed     %d (%d MCP servers, %d APIs)\n", s.Entries, s.Counts["mcp"], s.Counts["openapi"])
			cmd.Printf("left out   %d verified here already, %d listed twice, %d APIs of a listed MCP server\n",
				s.Counts["ours"], s.Counts["same_address"]+s.Counts["same_name"], s.Counts["api_of_an_mcp"])
		}
		if s.Problem != "" {
			return fmt.Errorf("the registry was not read: %s. The copy from before, if there is one, is still in use", s.Problem)
		}
		return nil
	}
	c.AddCommand(
		&cobra.Command{
			Use: "status", Short: "When the registry was last read and how many connectors it adds", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error { return show(cmd, "GET", "/registry") },
		},
		&cobra.Command{
			Use: "refresh", Short: "Read the registry again now", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error { return show(cmd, "POST", "/registry/refresh") },
		},
	)
	return c
}
