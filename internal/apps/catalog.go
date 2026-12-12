package apps

import (
	"fmt"
	"sort"

	"github.com/mydevmachine/devmachine/internal/widgets"
)

// The origins of an app: your configuration, or the origin of its package.
const (
	OriginConfig  = "config"
	OriginRelease = "release"
	OriginLocal   = "local"
)

// Whose word an app is, as a widget's is.
const (
	TrustOfficial   = widgets.TrustOfficial
	TrustLocal      = widgets.TrustLocal
	TrustThirdParty = widgets.TrustThirdParty
)

// PackageApps is one package with an apps folder, and the copy of it that
// won: yours over the release's, as everywhere else.
type PackageApps struct {
	Package string
	// Scope is the package's scope: it decides which flag the "add the
	// package" hint names.
	Scope   string
	Origin  string
	Version string
	// Trust is official, local or third-party; empty reads as official for
	// the release and local otherwise.
	Trust string
	// Source is where a third-party package was fetched from, nil otherwise.
	Source *widgets.PackageSource
	// Root is the apps folder.
	Root string
}

// ScreenEntry is an app's screen as `apps list --format json` prints it,
// with nothing left for the reader to work out.
type ScreenEntry struct {
	Kind string `json:"kind"`
	// URL and Profile are a web screen's.
	URL     string `json:"url,omitempty"`
	Profile string `json:"profile,omitempty"`
	// Page and Board are a board screen's: the page of Home and its file.
	// DefaultBoard is the board the package ships, which the page starts as.
	Page         string `json:"page,omitempty"`
	Board        string `json:"board,omitempty"`
	DefaultBoard string `json:"default_board,omitempty"`
	// Chrome is whether a web screen is drawn under an address bar: what
	// the file says, else yes for one of your own apps and no for a
	// package's.
	Chrome *bool `json:"chrome,omitempty"`
	// Views is a views screen whole, as the app draws it.
	Views *Views `json:"views,omitempty"`
	// Machine is where a package's views screen runs its commands, and
	// Machines every machine that could: the app says which in the screen's
	// heading, and names one back with --machine.
	Machine  string   `json:"machine,omitempty"`
	Machines []string `json:"machines,omitempty"`
}

// Entry is one app, as `apps list --format json` prints it.
type Entry struct {
	ID      string `json:"id"`
	Package string `json:"package"`
	App     string `json:"app"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Icon    string `json:"icon"`
	Sidebar bool   `json:"sidebar"`
	// Rail is Sidebar under its old name, for an app built before the
	// rename.
	Rail              bool                   `json:"rail"`
	Order             int                    `json:"order"`
	Origin            string                 `json:"origin"`
	Trust             string                 `json:"trust"`
	PackageSource     *widgets.PackageSource `json:"package_source,omitempty"`
	Version           string                 `json:"version"`
	Path              string                 `json:"path"`
	Screen            ScreenEntry            `json:"screen"`
	Available         bool                   `json:"available"`
	UnavailableReason string                 `json:"unavailable_reason"`
}

// Catalog is every app this configuration can reach.
type Catalog struct {
	Format          int       `json:"format"`
	PackagesRelease string    `json:"packages_release"`
	Apps            []Entry   `json:"apps"`
	Problems        []Problem `json:"problems"`
}

// Resolve builds the catalog from your own apps and the packages that carry
// some. added answers whether a package is on a machine or a workspace: a
// package's app is listed either way, and available only then.
func Resolve(configDir, release string, pkgs []PackageApps, added func(pkg string) bool) Catalog {
	catalog := Catalog{Format: Format, PackagesRelease: release, Apps: []Entry{}, Problems: []Problem{}}

	own, problems := LoadOwn(configDir)
	catalog.Problems = append(catalog.Problems, problems...)
	for _, app := range own {
		if page, ok := BoardPage(app, app.Name); app.Screen.Kind == KindBoard && !ok {
			catalog.Problems = append(catalog.Problems, Problem{Path: app.Path, Message: PageProblem(app.Name, page)})
			continue
		}
		entry := entryFor(app, app.Name)
		entry.Origin, entry.Trust, entry.Available = OriginConfig, TrustLocal, true
		entry.Screen = screenEntry(configDir, app, app.Name, app.Name)
		catalog.Apps = append(catalog.Apps, entry)
	}

	for _, pkg := range pkgs {
		if pkg.Trust == "" {
			pkg.Trust = TrustLocal
			if pkg.Origin == OriginRelease {
				pkg.Trust = TrustOfficial
			}
		}
		found, problems := LoadAll(pkg.Package, pkg.Root)
		catalog.Problems = append(catalog.Problems, problems...)
		for _, app := range found {
			id := pkg.Package + "/" + app.Name
			entry := entryFor(app, id)
			entry.Package, entry.Origin, entry.Trust = pkg.Package, pkg.Origin, pkg.Trust
			entry.PackageSource, entry.Version = pkg.Source, pkg.Version
			entry.Screen = screenEntry(configDir, app, id, PackagePage(pkg.Package, app.Name))
			entry.Available, entry.UnavailableReason = true, ""
			if !added(pkg.Package) {
				flag := "--machine"
				if pkg.Scope == "workspace" {
					flag = "--workspace"
				}
				entry.Available = false
				entry.UnavailableReason = fmt.Sprintf("add the package: devmachine packages add %s %s <name>", pkg.Package, flag)
			}
			catalog.Apps = append(catalog.Apps, entry)
		}
	}

	sort.SliceStable(catalog.Apps, func(i, j int) bool {
		a, b := catalog.Apps[i], catalog.Apps[j]
		switch {
		case a.Order != b.Order:
			return a.Order < b.Order
		case a.Title != b.Title:
			return a.Title < b.Title
		}
		return a.ID < b.ID
	})
	return catalog
}

// PageProblem says why one of your own board apps cannot open page.
func PageProblem(name, page string) string {
	return fmt.Sprintf("%s would open the page %q of Home, which is not a page of its own: give it another with screen.page, or `devmachine apps edit %s --page <page>`", name, page, name)
}

// Find returns the app with this id: its name for one of your own,
// <package>/<app> for a package's.
func (c Catalog) Find(id string) (Entry, bool) {
	for _, e := range c.Apps {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

func entryFor(app App, id string) Entry {
	return Entry{ID: id, App: app.Name, Title: app.Title, Summary: app.Summary, Icon: app.Icon,
		Sidebar: app.Rail, Rail: app.Rail, Order: app.Order, Path: app.Path}
}

// screenEntry resolves what the file leaves out: the profile of a web screen
// that wrote none, and the page of a board screen with the file behind it.
func screenEntry(configDir string, app App, id, defaultPage string) ScreenEntry {
	screen := ScreenEntry{Kind: app.Screen.Kind}
	switch app.Screen.Kind {
	case KindWeb:
		screen.URL, screen.Profile = app.Screen.URL, app.Screen.Profile
		if screen.Profile == "" {
			screen.Profile = DerivedProfile(id)
		}
		chrome := id == app.Name
		if app.Screen.Chrome != nil {
			chrome = *app.Screen.Chrome
		}
		screen.Chrome = &chrome
	case KindViews:
		screen.Views = app.Screen.Views
	case KindBoard:
		screen.Page = app.Screen.Page
		if screen.Page == "" {
			screen.Page = defaultPage
		}
		screen.Board = widgets.PagePath(configDir, BoardSurface, screen.Page)
		if shipped, ok := ShippedBoard(app); ok {
			screen.DefaultBoard = shipped
		}
	}
	return screen
}
