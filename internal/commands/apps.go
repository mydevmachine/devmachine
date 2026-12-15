package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mydevmachine/devmachine/internal/apps"
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/packages"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/widgets"
	"github.com/spf13/cobra"
)

func newAppsCmd(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apps",
		Short: "The places the app adds to its sidebar: web pages, boards and views screens",
		Long: "An app is a named place that opens one full-page screen: a web page " +
			"that stays logged in, a board of widgets, or a views screen the app " +
			"draws from YAML and feeds with commands. Your own live in " +
			"<config>/apps/, one file each; a package can carry some too. Local " +
			"only: these commands never connect to a machine.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		newAppsListCmd(opts),
		newAppsAddCmd(opts),
		newAppsEditCmd(opts),
		newAppsRemoveCmd(opts),
		newAppsSchemaCmd(opts),
		newAppsDataCmd(opts),
		newAppsRunCmd(opts),
	)
	return cmd
}

func newAppsListCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List your own apps and the ones your packages carry",
		Long: "An app with a problem is left out and listed under problems; the " +
			"command still succeeds, so one broken app never hides the rest. A " +
			"package's app is listed either way, and available once the package " +
			"is on a machine or a workspace.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			catalog, _, err := loadApps(cmd.Context(), opts)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), catalog)
			}
			for _, e := range catalog.Apps {
				origin := e.Origin
				if e.Version != "" {
					origin += " " + e.Version
				}
				if e.Trust == apps.TrustThirdParty {
					origin = apps.TrustThirdParty
					if e.PackageSource != nil && e.PackageSource.URL != "" {
						origin += " from " + e.PackageSource.URL
					}
				}
				where := "sidebar"
				if !e.Sidebar {
					where = "command palette"
				}
				state := "available"
				if !e.Available {
					state = "unavailable: " + e.UnavailableReason
				}
				cmd.Printf("%s  (%s)  %s\n  %s  %s  order %d  %s\n",
					e.ID, origin, e.Title, screenLine(e.Screen), where, e.Order, state)
			}
			for _, p := range catalog.Problems {
				cmd.Printf("problem: %s\n", p.Error())
			}
			return nil
		},
	}
}

func screenLine(s apps.ScreenEntry) string {
	if s.Kind == apps.KindBoard {
		return "board " + apps.BoardSurface + "/" + s.Page
	}
	if s.Kind == apps.KindViews {
		return s.Kind
	}
	return s.Kind + " " + s.URL
}

// appChange is what add, edit and remove print as JSON.
type appChange struct {
	App     *apps.Entry `json:"app,omitempty"`
	Path    string      `json:"path"`
	Removed string      `json:"removed,omitempty"`
}

// appFlags are the keys add and edit both take.
type appFlags struct {
	title, summary, icon, url, page string
	rail, chrome                    bool
	order                           int
}

var appFlagNames = []string{"title", "summary", "icon", "sidebar", "order", "url", "page", "chrome"}

// oldSidebarFlag is --sidebar under the name it first had. It still works,
// and is left out of the help.
const oldSidebarFlag = "rail"

func (f *appFlags) register(c *cobra.Command) {
	c.Flags().StringVar(&f.title, "title", "", "what the sidebar calls it")
	c.Flags().StringVar(&f.summary, "summary", "", "one line saying what it is for")
	c.Flags().StringVar(&f.icon, "icon", "", `an SF Symbol name, such as globe; left out, or "" on edit, the app finds its own icon`)
	c.Flags().StringVar(&f.url, "url", "", "a web screen: the address it opens on")
	c.Flags().StringVar(&f.page, "page", "", "a board screen: the page of Home it opens, <config>/boards/home/<page>.yml")
	c.Flags().BoolVar(&f.rail, "sidebar", true, "whether it sits in the app's sidebar; --sidebar=false leaves it to the command palette")
	c.Flags().BoolVar(&f.rail, oldSidebarFlag, true, "the old name of --sidebar")
	_ = c.Flags().MarkHidden(oldSidebarFlag)
	c.Flags().BoolVar(&f.chrome, "chrome", true, "a web screen: whether the page is drawn under an address bar with back, forward and reload; --chrome=false shows the page alone")
	c.Flags().IntVar(&f.order, "order", 0, "its place among the apps in the sidebar, lowest first")
}

// apply writes every flag that was given onto app.
func (f *appFlags) apply(cmd *cobra.Command, app *apps.App) error {
	given := cmd.Flags().Changed
	if given("title") {
		app.Title = strings.TrimSpace(f.title)
	}
	if given("summary") {
		app.Summary = strings.TrimSpace(f.summary)
	}
	if given("icon") {
		app.Icon = strings.TrimSpace(f.icon)
	}
	if given("sidebar") || given(oldSidebarFlag) {
		app.Rail = f.rail
	}
	if given("order") {
		app.Order = f.order
	}
	if given("chrome") {
		if app.Screen.Kind != apps.KindWeb {
			return fmt.Errorf("--chrome is for a web app: %s opens a %s screen", app.Name, app.Screen.Kind)
		}
		chrome := f.chrome
		app.Screen.Chrome = &chrome
	}
	switch {
	case given("url") && app.Screen.Kind != apps.KindWeb:
		return fmt.Errorf("--url is for a web app: %s opens a board", app.Name)
	case given("page") && app.Screen.Kind != apps.KindBoard:
		return fmt.Errorf("--page is for a board app: %s opens a web page", app.Name)
	case given("url"):
		app.Screen.URL = strings.TrimSpace(f.url)
	case given("page"):
		app.Screen.Page = strings.TrimSpace(f.page)
	}
	return nil
}

func newAppsAddCmd(opts *options) *cobra.Command {
	var flags appFlags
	var board bool
	c := &cobra.Command{
		Use:   "add <name>",
		Short: "Add an app of your own: a web page with --url, or a board with --board",
		Long: "The app is written to <config>/apps/<name>.yml. A web app keeps its " +
			"cookies and storage under a profile of its own, made here, so it stays " +
			"logged in and shares nothing with another app. A board app is a page " +
			"of Home with a place of its own: fill it with `widgets add --page`.",
		Example: "  devmachine apps add chat --title Chat --url https://chat.example.com --icon bubble.left.and.bubble.right\n" +
			"  devmachine apps add monitoring --board --icon chart.bar\n" +
			"  devmachine widgets add devmachine-app/clock --board home --page monitoring",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := appsConfigDir(opts)
			if err != nil {
				return err
			}
			name := args[0]
			given := cmd.Flags().Changed
			switch {
			case !apps.ValidName(name):
				return fmt.Errorf("name %q: use lower case letters, digits and dashes, starting with a letter, at most %d", name, apps.NameMax)
			case fileExists(apps.Path(dir, name)):
				return fmt.Errorf("there is already an app named %s: `devmachine apps edit %s` changes it", name, name)
			case given("url") == (board || given("page")):
				return errors.New("say what it opens: --url <address> for a web page, or --board for a board of widgets")
			}
			app := apps.App{Name: name, Title: name, Rail: true, Screen: apps.Screen{Kind: apps.KindBoard}}
			if given("url") {
				app.Screen.Kind = apps.KindWeb
				if app.Screen.Profile, err = apps.NewProfile(); err != nil {
					return err
				}
			}
			if err := flags.apply(cmd, &app); err != nil {
				return err
			}
			if err := writeOwnApp(dir, app); err != nil {
				return err
			}
			repo.AutoCommit(cmd.Context(), dir, "chore(config): add app "+name)
			return printAppChange(cmd, opts, dir, name, "added")
		},
	}
	flags.register(c)
	c.Flags().BoolVar(&board, "board", false, "a board screen, on the page named after the app unless --page says another")
	return c
}

func newAppsEditCmd(opts *options) *cobra.Command {
	var flags appFlags
	c := &cobra.Command{
		Use:   "edit <name>",
		Short: "Change one of your own apps: only the flags given are written",
		Long: "A package's app is not edited here: it is the package's file. A web " +
			"app keeps its profile, so changing its address does not log it out.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := appsConfigDir(opts)
			if err != nil {
				return err
			}
			name := args[0]
			app, err := ownApp(dir, name)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(append([]string{oldSidebarFlag}, appFlagNames...), cmd.Flags().Changed) {
				return fmt.Errorf("nothing to change: give at least one of --%s", strings.Join(appFlagNames, ", --"))
			}
			if err := flags.apply(cmd, &app); err != nil {
				return err
			}
			if err := writeOwnApp(dir, app); err != nil {
				return err
			}
			repo.AutoCommit(cmd.Context(), dir, "chore(config): update app "+name)
			return printAppChange(cmd, opts, dir, name, "updated")
		},
	}
	flags.register(c)
	return c
}

func newAppsRemoveCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:     "remove <name>",
		Aliases: []string{"rm"},
		Short:   "Remove one of your own apps",
		Long: "The file goes; the app then forgets a web app's cookies and storage. " +
			"A board app's page of Home stays: it is a board like any other.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := appsConfigDir(opts)
			if err != nil {
				return err
			}
			name := args[0]
			path := apps.Path(dir, name)
			if !apps.ValidName(name) || !fileExists(path) {
				return noOwnApp(name)
			}
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("removing %s: %w", path, err)
			}
			repo.AutoCommit(cmd.Context(), dir, "chore(config): remove app "+name)
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), appChange{Path: path, Removed: name})
			}
			cmd.Printf("removed %s\n", name)
			return nil
		},
	}
}

func newAppsSchemaCmd(opts *options) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "schema",
		Short: "Print the app format: its keys and the kinds of screen",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if asJSON || opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), apps.CurrentContract())
			}
			cmd.Print(apps.ReferenceTables())
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the format as JSON")
	return c
}

func appsConfigDir(opts *options) (string, error) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return "", err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", fmt.Errorf("finding the configuration directory: %w", err)
	}
	return dir, nil
}

// writeOwnApp writes one of your own apps, refusing a board app whose page
// is not one `widgets add --page` can reach.
func writeOwnApp(dir string, app apps.App) error {
	if page, ok := apps.BoardPage(app, app.Name); app.Screen.Kind == apps.KindBoard && !ok {
		return fmt.Errorf("%s would open the page %q of Home, which is not a page of its own: name another with --page", app.Name, page)
	}
	return apps.Write(dir, app)
}

// ownAppsOnly is the list when the packages cannot be read: your own apps,
// and the reason as one more problem.
func ownAppsOnly(dir string, err error) apps.Catalog {
	catalog := apps.Resolve(dir, "", nil, func(string) bool { return false })
	catalog.Problems = append(catalog.Problems, apps.Problem{Path: dir,
		Message: "the packages were not read, so only your own apps are listed: " + err.Error()})
	return catalog
}

func noOwnApp(name string) error {
	return fmt.Errorf("no app of your own named %q: `devmachine apps list` shows every app there is", name)
}

// ownApp reads one app of <config>/apps, refusing one that does not read.
func ownApp(dir, name string) (apps.App, error) {
	path := apps.Path(dir, name)
	if !apps.ValidName(name) || !fileExists(path) {
		return apps.App{}, noOwnApp(name)
	}
	app, problems := apps.Load(path, name)
	if len(problems) > 0 {
		return apps.App{}, fmt.Errorf("%s does not read, so it is not rewritten: %s", path, problems[0].Error())
	}
	return app, nil
}

// printAppChange reads the app back the way `apps list` shows it, without
// the packages: an add must not wait on a release.
func printAppChange(cmd *cobra.Command, opts *options, dir, name, verb string) error {
	entry, _ := apps.Resolve(dir, "", nil, func(string) bool { return false }).Find(name)
	if opts.format == formatJSON {
		return writeJSON(cmd.OutOrStdout(), appChange{App: &entry, Path: entry.Path})
	}
	cmd.Printf("%s %s: %s\n", verb, name, screenLine(entry.Screen))
	if entry.Screen.Kind == apps.KindBoard && !fileExists(entry.Screen.Board) {
		cmd.Printf("its page is empty: devmachine widgets add <package/widget> --board %s --page %s\n",
			apps.BoardSurface, entry.Screen.Page)
	}
	return nil
}

// loadApps resolves the app catalog: your own apps, and those of the pinned
// release's packages and your own. A release that cannot be reached is a
// problem beside your own apps, never a reason to hide them.
func loadApps(ctx context.Context, opts *options) (apps.Catalog, string, error) {
	dir, err := appsConfigDir(opts)
	if err != nil {
		return apps.Catalog{}, "", err
	}
	cfg, err := loadConfigOrEmpty(dir)
	if err != nil {
		return apps.Catalog{}, "", err
	}
	version := cfg.Packages
	if version == "" {
		version, err = latestPackagesRelease(ctx)
	}
	var store *packages.Store
	if err == nil {
		store, err = openStore(ctx, dir, version)
	}
	if err != nil {
		return ownAppsOnly(dir, err), dir, nil
	}
	catalog, err := appsFrom(dir, cfg, store)
	if err != nil {
		return ownAppsOnly(dir, err), dir, nil
	}
	return catalog, dir, nil
}

// appsFrom lists your own apps and the apps of every package the store
// reaches. A broken package.yml and an origin file that does not read are
// problems beside the apps' own.
func appsFrom(dir string, cfg config.Config, store *packages.Store) (apps.Catalog, error) {
	all, broken := store.Scan()
	lock, err := packages.LoadLock(dir)
	if err != nil {
		return apps.Catalog{}, err
	}
	problems := make([]apps.Problem, 0, len(broken))
	for _, b := range broken {
		problems = append(problems, apps.Problem{Path: b.Path, Message: b.Err.Error()})
	}
	var pkgs []apps.PackageApps
	for _, f := range all {
		root, ok := packages.AppsDir(f.Manifest)
		if !ok {
			continue
		}
		pkg := apps.PackageApps{Package: f.Manifest.Name, Scope: f.Manifest.Scope,
			Origin: apps.OriginLocal, Trust: apps.TrustLocal, Root: root}
		if f.Source == packages.SourceRelease {
			pkg.Origin, pkg.Version, pkg.Trust = apps.OriginRelease, store.Version(), apps.TrustOfficial
		} else {
			origin, fetched, err := packages.ReadOrigin(f.Manifest.Path)
			switch {
			case err != nil:
				pkg.Trust = apps.TrustThirdParty
				problems = append(problems, apps.Problem{
					Path:    filepath.Join(f.Manifest.Path, packages.OriginFile),
					Message: err.Error() + ": its apps are listed as third-party",
				})
			case fetched:
				pkg.Trust = apps.TrustThirdParty
				pkg.Source = &widgets.PackageSource{URL: origin.URL, Ref: origin.Ref, Commit: origin.Commit}
			}
		}
		pkgs = append(pkgs, pkg)
	}
	installed := installedState(cfg, lock)
	catalog := apps.Resolve(dir, store.Version(), pkgs, func(pkg string) bool { return installed(pkg).Added })
	catalog.Problems = append(problems, catalog.Problems...)
	for i, entry := range catalog.Apps {
		if entry.Screen.Views == nil || entry.Package == "" {
			continue
		}
		homes := packageMachines(cfg, entry.Package)
		if len(homes) > 0 {
			catalog.Apps[i].Screen.Machine, catalog.Apps[i].Screen.Machines = homes[0], homes
		}
	}
	return catalog, nil
}
