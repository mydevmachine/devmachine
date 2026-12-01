package themes

import "sort"

// The origins of a theme, which are the origins of its package.
const (
	OriginRelease = "release"
	OriginLocal   = "local"
)

// Whose word a theme is. A theme runs nothing, so trust is only shown, never
// asked about.
const (
	TrustOfficial   = "official"
	TrustLocal      = "local"
	TrustThirdParty = "third-party"
)

// PackageThemes is one package with a themes folder, and the copy of it that
// won: yours over the release's, as everywhere else.
type PackageThemes struct {
	Package string
	Origin  string
	Version string
	// Trust is official, local or third-party; empty reads as official for
	// the release and local otherwise.
	Trust string
	// Root is the themes folder.
	Root string
}

// Entry is one usable theme, as `themes list --format json` prints it.
type Entry struct {
	Name       string             `json:"name"`
	Package    string             `json:"package"`
	Theme      string             `json:"theme"`
	Title      string             `json:"title"`
	Summary    string             `json:"summary"`
	Origin     string             `json:"origin"`
	Trust      string             `json:"trust"`
	Version    string             `json:"version"`
	Path       string             `json:"path"`
	Appearance string             `json:"appearance"`
	Colors     map[string]Color   `json:"colors"`
	Radii      map[string]float64 `json:"radii"`
	Terminal   *Terminal          `json:"terminal"`
	Syntax     map[string]Color   `json:"syntax"`
}

// Catalog is every theme this configuration can reach.
type Catalog struct {
	Format          int       `json:"format"`
	PackagesRelease string    `json:"packages_release"`
	Themes          []Entry   `json:"themes"`
	Problems        []Problem `json:"problems"`
}

// Resolve builds the catalog from the packages that carry themes.
func Resolve(release string, pkgs []PackageThemes) Catalog {
	catalog := Catalog{Format: Format, PackagesRelease: release, Themes: []Entry{}, Problems: []Problem{}}
	for _, pkg := range pkgs {
		if pkg.Trust == "" {
			pkg.Trust = TrustLocal
			if pkg.Origin == OriginRelease {
				pkg.Trust = TrustOfficial
			}
		}
		found, problems := LoadAll(pkg.Root)
		catalog.Problems = append(catalog.Problems, problems...)
		for _, theme := range found {
			catalog.Themes = append(catalog.Themes, Entry{
				Name:       pkg.Package + "/" + theme.Name,
				Package:    pkg.Package,
				Theme:      theme.Name,
				Title:      theme.Title,
				Summary:    theme.Summary,
				Origin:     pkg.Origin,
				Trust:      pkg.Trust,
				Version:    pkg.Version,
				Path:       theme.Path,
				Appearance: theme.Appearance,
				Colors:     theme.Colors,
				Radii:      theme.Radii,
				Terminal:   theme.Terminal,
				Syntax:     theme.Syntax,
			})
		}
	}
	sort.Slice(catalog.Themes, func(i, j int) bool { return catalog.Themes[i].Name < catalog.Themes[j].Name })
	return catalog
}
