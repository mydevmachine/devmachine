package commands

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

type groupConnection struct {
	Name      string   `json:"name"`
	Mode      string   `json:"mode"`
	Tools     int      `json:"tools"`
	ToolNames []string `json:"tool_names"`
}

type mcpConfig struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	PublicURL  string `json:"public_url"`
	Claude     string `json:"claude"`
	ClaudeCode string `json:"claude_code"`
	Codex      string `json:"codex"`
	JSON       string `json:"json"`
}

type groupKey struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Prefix    string `json:"prefix"`
	CreatedAt string `json:"created_at"`
}

type groupSummary struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	URL         string            `json:"url"`
	All         bool              `json:"all"`
	Connections []groupConnection `json:"connections"`
	Keys        int               `json:"keys"`
}

type groupDetail struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	URL         string            `json:"url"`
	PublicURL   string            `json:"public_url"`
	All         bool              `json:"all"`
	Connections []groupConnection `json:"connections"`
	Keys        []groupKey        `json:"keys"`
	MCPConfig   mcpConfig         `json:"mcp_config"`
}

type madeKey struct {
	groupKey
	Key       string    `json:"key"`
	Group     string    `json:"group"`
	URL       string    `json:"url"`
	MCPConfig mcpConfig `json:"mcp_config"`
}

const noGroupsHint = "No groups. For one MCP address with everything: `devmachine connectors groups create everything --all`. " +
	"For a group you pick: `devmachine connectors groups create <name>`."

func printGroup(cmd *cobra.Command, opts *options, raw []byte, g groupDetail) error {
	if opts.format == formatJSON {
		return writeRawJSON(cmd.OutOrStdout(), raw)
	}
	cmd.Printf("group    %s\n", g.Name)
	if g.Description != "" {
		cmd.Printf("about    %s\n", g.Description)
	}
	cmd.Printf("address  %s\n", g.URL)
	if g.PublicURL != "" {
		cmd.Printf("public   %s\n", g.PublicURL)
	}
	if g.All {
		cmd.Println("holds    every connection, and each new one by itself")
	}
	labels := make([]string, len(g.Keys))
	for i, k := range g.Keys {
		labels[i] = k.Label
	}
	cmd.Printf("keys     %s\n", orDash(strings.Join(labels, ", ")))
	if len(g.Connections) == 0 {
		if g.All {
			cmd.Println("Nothing is connected yet: `devmachine connectors add <id>` puts the first connection in it.")
			return nil
		}
		cmd.Printf("It has no connections yet: `devmachine connectors groups add %s <connection>`.\n", g.Name)
		return nil
	}
	cmd.Println()
	w := newTable(cmd.OutOrStdout())
	fmt.Fprintln(w, "CONNECTION\tTOOLS\tWHICH")
	for _, c := range g.Connections {
		which := c.Mode
		if c.Mode == "specific" {
			which = strings.Join(c.ToolNames, ", ")
		}
		fmt.Fprintf(w, "%s\t%d\t%s\n", c.Name, c.Tools, which)
	}
	return w.Flush()
}

func newConnectorsGroupsCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "groups",
		Short: "Groups of connections, each with an MCP address and keys of its own",
		Long: "A group is what an agent connects to: the tools of the connections you put in it, " +
			"at one address. Make one for each agent or each part of your life, such as work and " +
			"personal, so no agent reaches more than it should.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List the groups",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var reply struct {
				Groups []groupSummary `json:"groups"`
			}
			raw, err := connectorsInto(cmd, opts, "GET", "/groups", nil, &reply)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			if len(reply.Groups) == 0 {
				cmd.Println(noGroupsHint)
				return nil
			}
			w := newTable(cmd.OutOrStdout())
			fmt.Fprintln(w, "GROUP\tCONNECTIONS\tKEYS\tADDRESS")
			for _, g := range reply.Groups {
				names := make([]string, len(g.Connections))
				for i, c := range g.Connections {
					names[i] = c.Name
				}
				held := orDash(strings.Join(names, ", "))
				if g.All {
					held = "all"
				}
				fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", g.Name, held, g.Keys, g.URL)
			}
			return w.Flush()
		},
	}
	show := &cobra.Command{
		Use:   "show <group>",
		Short: "One group: its address, its connections and tools, and its keys",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var g groupDetail
			raw, err := connectorsInto(cmd, opts, "GET", "/groups/"+seg(args[0]), nil, &g)
			if err != nil {
				return err
			}
			return printGroup(cmd, opts, raw, g)
		},
	}
	var description string
	var everything bool
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Make a group: one that holds every connection with --all, or one you fill yourself",
		Long: "The name is part of the group's address: lower case letters, digits, dashes and underscores.\n\n" +
			"With --all the group holds every connection, with every tool that is turned on, and " +
			"takes each new connection by itself: one MCP address with everything. Nothing is added " +
			"to it or taken out of it by hand. Without --all it starts empty, and " +
			"`connectors groups add` fills it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var g groupDetail
			raw, err := connectorsInto(cmd, opts, "POST", "/groups",
				map[string]any{"name": args[0], "description": description, "all": everything}, &g)
			if err != nil {
				return err
			}
			return printGroup(cmd, opts, raw, g)
		},
	}
	create.Flags().StringVar(&description, "description", "", "what the group is for")
	create.Flags().BoolVar(&everything, "all", false, "it holds every connection, now and later")
	var newName, newDescription string
	var all, noAll bool
	edit := &cobra.Command{
		Use:   "edit <group>",
		Short: "Change a group's name or description, or whether it holds every connection",
		Long: "The address keeps the name the group was made with, so agents that use it are not cut off.\n\n" +
			"--all makes the group hold every connection from now on, in place of what you chose for " +
			"it. --no-all stops that: the group keeps the connections it has, with all their tools, " +
			"takes no new one, and `connectors groups add` and `remove` work on it again.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && noAll {
				return errors.New("--all and --no-all say opposite things: give one")
			}
			body := map[string]any{}
			if all || noAll {
				body["all"] = all
			}
			if cmd.Flags().Changed("name") {
				body["name"] = newName
			}
			if cmd.Flags().Changed("description") {
				body["description"] = newDescription
			}
			if len(body) == 0 {
				return errors.New("say what to change: --name, --description, --all or --no-all")
			}
			var g groupDetail
			raw, err := connectorsInto(cmd, opts, "PATCH", "/groups/"+seg(args[0]), body, &g)
			if err != nil {
				return err
			}
			return printGroup(cmd, opts, raw, g)
		},
	}
	edit.Flags().StringVar(&newName, "name", "", "the new name")
	edit.Flags().StringVar(&newDescription, "description", "", "the new description")
	edit.Flags().BoolVar(&all, "all", false, "it holds every connection, now and later")
	edit.Flags().BoolVar(&noAll, "no-all", false, "it keeps what it holds and takes no new connection by itself")
	var yes bool
	del := &cobra.Command{
		Use:   "delete <group>",
		Short: "Delete a group and its keys",
		Long:  "Every agent that uses the group stops reaching it at once. The connections stay.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := agreed(cmd, yes, fmt.Sprintf("Delete the group %s and its keys?", args[0])); err != nil {
				return err
			}
			raw, err := connectorsCall(cmd, opts, "DELETE", "/groups/"+seg(args[0]), nil)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			cmd.Printf("deleted %s\n", args[0])
			return nil
		},
	}
	del.Flags().BoolVar(&yes, "yes", false, "do not ask")
	var tools string
	add := &cobra.Command{
		Use:   "add <group> <connection>",
		Short: "Put a connection in a group: all of its tools, the read-only ones, or the ones you name",
		Long: "--tools all (the default) gives the group every tool of the connection, and the ones " +
			"a later refresh brings. --tools read-only gives only the tools known to read: an " +
			"OpenAPI or HTTP connection says so through each call's method, and an MCP server does " +
			"not, so there you name the tools. --tools a,b,c gives exactly those.\n\n" +
			"Running it again replaces the choice for that connection and leaves the others alone.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var chosen any = tools
			if tools != "all" && tools != "read-only" {
				var names []string
				for _, name := range strings.Split(tools, ",") {
					if name = strings.TrimSpace(name); name != "" {
						names = append(names, name)
					}
				}
				if len(names) == 0 {
					return errors.New("--tools is all, read-only or tool names separated by commas")
				}
				chosen = names
			}
			var g groupDetail
			raw, err := connectorsInto(cmd, opts, "PUT", "/groups/"+seg(args[0])+"/connections/"+seg(args[1]),
				map[string]any{"tools": chosen}, &g)
			if err != nil {
				return err
			}
			return printGroup(cmd, opts, raw, g)
		},
	}
	add.Flags().StringVar(&tools, "tools", "all", "all, read-only, or tool names separated by commas")
	remove := &cobra.Command{
		Use:   "remove <group> <connection>",
		Short: "Take a connection out of a group",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var g groupDetail
			raw, err := connectorsInto(cmd, opts, "DELETE", "/groups/"+seg(args[0])+"/connections/"+seg(args[1]), nil, &g)
			if err != nil {
				return err
			}
			return printGroup(cmd, opts, raw, g)
		},
	}
	publish := func(use, method, short, long string) *cobra.Command {
		return &cobra.Command{
			Use: use + " <group>", Short: short, Long: long, Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				var g groupDetail
				raw, err := connectorsInto(cmd, opts, method, "/groups/"+seg(args[0])+"/public", nil, &g)
				if err != nil {
					return err
				}
				return printGroup(cmd, opts, raw, g)
			},
		}
	}
	c.AddCommand(list, show, create, edit, del, add, remove,
		publish("publish", "PUT", "Give one group an MCP address on the internet",
			"A group's address answers inside your tailnet only, and a client that runs somewhere else cannot "+
				"reach it: Claude's own connectors are called from Anthropic's cloud. Publishing gives this one group "+
				"an address on the machine's public host, set with connectors.public_host. Only that group's MCP "+
				"endpoint and its own sign-in are there. Every other group, and everything else on the machine, "+
				"answers 404 on that host.\n\n"+
				"The public address takes a key of the group, as the tailnet one does. A client that cannot send a "+
				"key, such as Claude, signs in instead: it opens a page where you paste a key of the group to approve, "+
				"and gets a token of its own, listed with the group's keys and revoked like one."),
		publish("unpublish", "DELETE", "Take a group's address off the internet, at once",
			"Its public address answers 404 from then on and every sign-in approved for it is ended. Its tailnet "+
				"address and its own keys keep working."))
	return c
}

// printMadeKey shows a key the one time it exists in the clear, with the
// configuration that already holds it.
func printMadeKey(cmd *cobra.Command, opts *options, raw []byte, k madeKey) error {
	if opts.format == formatJSON {
		return writeRawJSON(cmd.OutOrStdout(), raw)
	}
	cmd.Printf("group    %s\n", k.Group)
	cmd.Printf("label    %s\n", k.Label)
	cmd.Printf("address  %s\n", k.URL)
	cmd.Printf("key      %s\n", k.Key)
	cmd.Printf("\nClaude Code:\n  %s\n", k.MCPConfig.ClaudeCode)
	cmd.PrintErrf("\nThis is the only time the key is shown. `devmachine connectors mcp-config %s` prints the "+
		"configuration for other clients, with a placeholder where the key goes.\n", k.Group)
	return nil
}

func newConnectorsKeysCmd(opts *options) *cobra.Command {
	c := &cobra.Command{
		Use:   "keys",
		Short: "The keys that open a group's MCP address",
		Long: "A key opens one group and nothing else. Give each agent a key of its own, with a " +
			"label that says whose it is, so one can be taken away without cutting off the others. " +
			"The machine keeps only a hash: a key is shown once, when it is made.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	list := &cobra.Command{
		Use:   "list <group>",
		Short: "List a group's keys: labels and when each was made, never the keys",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var reply struct {
				Keys []groupKey `json:"keys"`
			}
			raw, err := connectorsInto(cmd, opts, "GET", "/groups/"+seg(args[0])+"/keys", nil, &reply)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			if len(reply.Keys) == 0 {
				cmd.Printf("No keys. Make one with `devmachine connectors keys create %s`.\n", args[0])
				return nil
			}
			w := newTable(cmd.OutOrStdout())
			fmt.Fprintln(w, "LABEL\tSTARTS WITH\tMADE\tID")
			for _, k := range reply.Keys {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", k.Label, k.Prefix, k.CreatedAt, k.ID)
			}
			return w.Flush()
		},
	}
	var label string
	create := &cobra.Command{
		Use:   "create <group>",
		Short: "Make a key for a group and show it, once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var k madeKey
			raw, err := connectorsInto(cmd, opts, "POST", "/groups/"+seg(args[0])+"/keys", map[string]string{"label": label}, &k)
			if err != nil {
				return err
			}
			return printMadeKey(cmd, opts, raw, k)
		},
	}
	create.Flags().StringVar(&label, "label", "", "whose key it is, such as the agent that will use it (default: default)")
	var yes bool
	rotate := &cobra.Command{
		Use:   "rotate <group> <key>",
		Short: "Replace a key with a new one under the same label, and show it, once",
		Long:  "The old key stops working at once. Name the key by its label or its id.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := agreed(cmd, yes, fmt.Sprintf("Rotate the key %s of %s? The old one stops working at once.", args[1], args[0])); err != nil {
				return err
			}
			var k madeKey
			raw, err := connectorsInto(cmd, opts, "POST", "/groups/"+seg(args[0])+"/keys/"+seg(args[1])+"/rotate", nil, &k)
			if err != nil {
				return err
			}
			return printMadeKey(cmd, opts, raw, k)
		},
	}
	rotate.Flags().BoolVar(&yes, "yes", false, "do not ask")
	var revokeYes bool
	revoke := &cobra.Command{
		Use:   "revoke <group> <key>",
		Short: "Take a key away, at once",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := agreed(cmd, revokeYes, fmt.Sprintf("Revoke the key %s of %s?", args[1], args[0])); err != nil {
				return err
			}
			raw, err := connectorsCall(cmd, opts, "DELETE", "/groups/"+seg(args[0])+"/keys/"+seg(args[1]), nil)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			cmd.Printf("revoked %s of %s\n", args[1], args[0])
			return nil
		},
	}
	revoke.Flags().BoolVar(&revokeYes, "yes", false, "do not ask")
	c.AddCommand(list, create, rotate, revoke)
	return c
}

func newConnectorsURLCmd(opts *options) *cobra.Command {
	var public bool
	c := &cobra.Command{
		Use:   "url <group>",
		Short: "Print a group's MCP address: the tailnet one, or with --public the one on the internet",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var config mcpConfig
			if _, err := connectorsInto(cmd, opts, "GET", "/groups/"+seg(args[0])+"/mcp-config", nil, &config); err != nil {
				return err
			}
			if public && config.PublicURL == "" {
				return fmt.Errorf("%s has no public address: `devmachine connectors groups publish %s` gives it one", args[0], args[0])
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]string{"group": args[0], "url": config.URL, "public_url": config.PublicURL})
			}
			if public {
				cmd.Println(config.PublicURL)
				return nil
			}
			cmd.Println(config.URL)
			return nil
		},
	}
	c.Flags().BoolVar(&public, "public", false, "the address on the internet, for a group that is published")
	return c
}

func newConnectorsMCPConfigCmd(opts *options) *cobra.Command {
	var client string
	c := &cobra.Command{
		Use:   "mcp-config <group>",
		Short: "Print ready-to-paste configuration for the agents that will use a group",
		Long: "For Claude Code, Codex, and any client that reads an `mcpServers` JSON. The key is " +
			"written as <KEY>: put a key of the group there, from `devmachine connectors keys create`, " +
			"which prints the same configuration with the key already in it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var config mcpConfig
			raw, err := connectorsInto(cmd, opts, "GET", "/groups/"+seg(args[0])+"/mcp-config", nil, &config)
			if err != nil {
				return err
			}
			snippets := map[string]string{"claude-code": config.ClaudeCode, "codex": config.Codex, "json": config.JSON}
			if client == "claude" {
				if config.Claude == "" {
					return fmt.Errorf("the connectors of Claude need an address on the internet: `devmachine connectors groups publish %s` first", args[0])
				}
				snippets["claude"] = config.Claude
			}
			if client != "" {
				snippet, known := snippets[client]
				if !known {
					return fmt.Errorf("--client %q: use claude, claude-code, codex or json", client)
				}
				if opts.format == formatJSON {
					return writeJSON(cmd.OutOrStdout(), map[string]string{"group": args[0], "url": config.URL, "client": client, "config": snippet})
				}
				cmd.Println(strings.TrimRight(snippet, "\n"))
				return nil
			}
			if opts.format == formatJSON {
				return writeRawJSON(cmd.OutOrStdout(), raw)
			}
			if config.Claude != "" {
				cmd.Printf("public address: %s\n\nClaude (claude.ai, desktop, mobile):\n%s\n\n", config.PublicURL, config.Claude)
			}
			cmd.Printf("address: %s\n\nClaude Code:\n%s\n\nCodex:\n%s\nAny MCP client:\n%s\n",
				config.URL, config.ClaudeCode, config.Codex, config.JSON)
			return nil
		},
	}
	c.Flags().StringVar(&client, "client", "", "only one: claude (its own connectors), claude-code, codex or json")
	return c
}
