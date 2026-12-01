package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/packages"
	"github.com/mydevmachine/devmachine/internal/themes"
	"github.com/spf13/cobra"
)

func newThemesCmd(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "themes",
		Short: "The looks the app can wear, beyond the ones it ships",
		Long: "Themes come from packages: a release's and your own. A theme is a " +
			"file of named colours; nothing in it runs. Local only: these commands " +
			"never connect to a machine.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		newThemesListCmd(opts),
		newThemesValidateCmd(opts),
		newThemesSchemaCmd(opts),
	)
	return cmd
}

func newThemesListCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List every theme the pinned release and your own packages carry",
		Long: "A theme with a problem is left out and listed under problems; the " +
			"command still succeeds, so one broken theme never hides the rest. " +
			"The app's own themes are not listed: they ship with the app.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			catalog, err := loadThemes(cmd.Context(), opts)
			if err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), catalog)
			}
			for _, e := range catalog.Themes {
				origin := e.Origin
				if e.Version != "" {
					origin += " " + e.Version
				}
				if e.Trust == themes.TrustThirdParty {
					origin = themes.TrustThirdParty
				}
				title := e.Title
				if e.Summary != "" {
					title += " — " + e.Summary
				}
				cmd.Printf("%s  (%s)  %s  [%s]\n", e.Name, origin, title, e.Appearance)
			}
			for _, p := range catalog.Problems {
				cmd.Printf("problem: %s\n", p.Error())
			}
			return nil
		},
	}
}

func newThemesSchemaCmd(opts *options) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "schema",
		Short: "Print the theme format: colour tokens, radii, terminal, syntax and contrast",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if asJSON || opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), themes.CurrentContract())
			}
			cmd.Print(themes.ReferenceTables())
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the format as JSON")
	return c
}

func newThemesValidateCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "validate [path...]",
		Short: "Check themes, and say what is wrong and where",
		Long: "A path is a theme file, a themes folder or a package folder. With " +
			"none, every theme of your own packages is checked. Every problem is " +
			"reported at once.",
		RunE: func(cmd *cobra.Command, args []string) error {
			targets := args
			problems := []themes.Problem{}
			if len(targets) == 0 {
				dir, _, err := config.Dir(opts.configDir)
				if err != nil {
					return err
				}
				var broken []themes.Problem
				targets, broken = ownThemePackages(dir)
				problems = append(problems, broken...)
			}

			valid := []validTheme{}
			for _, target := range targets {
				found, wrong, err := validateThemeTarget(target)
				if err != nil {
					return err
				}
				valid = append(valid, found...)
				problems = append(problems, wrong...)
			}

			if opts.format == formatJSON {
				if err := writeJSON(cmd.OutOrStdout(), struct {
					OK       bool             `json:"ok"`
					Checked  []string         `json:"checked"`
					Themes   []validTheme     `json:"themes"`
					Problems []themes.Problem `json:"problems"`
				}{len(problems) == 0, nonNil(targets), valid, problems}); err != nil {
					return err
				}
			} else {
				if len(targets) == 0 && len(problems) == 0 {
					cmd.Println("nothing to check: none of your own packages declares `themes:`")
				}
				for _, v := range valid {
					cmd.Printf("%s is fine\n", v.Name)
				}
				for _, p := range problems {
					cmd.Println(p.Error())
				}
			}
			if len(problems) > 0 {
				return fmt.Errorf("%d problem(s)", len(problems))
			}
			return nil
		},
	}
}

// validTheme is a theme that passed.
type validTheme struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// validateThemeTarget checks one path, whichever of the three things it is.
func validateThemeTarget(path string) ([]validTheme, []themes.Problem, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if !info.IsDir() {
		if !strings.HasSuffix(path, themes.Extension) {
			return nil, nil, fmt.Errorf("%s is neither a theme file, a themes folder nor a package", path)
		}
		theme, problems := themes.Load(path)
		if len(problems) > 0 {
			return nil, problems, nil
		}
		return validThemes(themePackageOf(path), []themes.Theme{theme}), nil, nil
	}
	pkg, root := "", path
	if manifest := packages.ManifestPath(path); fileExists(manifest) {
		m, err := packages.ParseManifest(path)
		if err != nil {
			return nil, []themes.Problem{{Path: manifest, Message: err.Error()}}, nil
		}
		declared, ok := packages.ThemesDir(m)
		if !ok {
			return nil, []themes.Problem{{Path: manifest, Message: fmt.Sprintf("package %s declares no `themes:` folder", m.Name)}}, nil
		}
		pkg, root = m.Name, declared
	} else {
		pkg = themePackageOf(filepath.Join(path, "any"+themes.Extension))
	}
	found, problems := themes.LoadAll(root)
	return validThemes(pkg, found), problems, nil
}

func validThemes(pkg string, found []themes.Theme) []validTheme {
	out := make([]validTheme, 0, len(found))
	for _, theme := range found {
		name := theme.Name
		if pkg != "" {
			name = pkg + "/" + name
		}
		out = append(out, validTheme{Path: theme.Path, Name: name})
	}
	return out
}

// themePackageOf is the name of the package whose themes folder holds the
// theme file at path, or "" when no package claims it.
func themePackageOf(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	folder := filepath.Dir(abs)
	for at := folder; ; at = filepath.Dir(at) {
		if fileExists(packages.ManifestPath(at)) {
			m, err := packages.ParseManifest(at)
			if err != nil {
				return ""
			}
			if root, ok := packages.ThemesDir(m); ok && filepath.Clean(root) == folder {
				return m.Name
			}
			return ""
		}
		if filepath.Dir(at) == at {
			return ""
		}
	}
}

// ownThemePackages is every own package that declares themes. An own package
// whose package.yml does not read is a problem, never skipped.
func ownThemePackages(dir string) ([]string, []themes.Problem) {
	found, broken := packages.OpenCached(dir, "").Scan()
	var targets []string
	for _, f := range found {
		if _, ok := packages.ThemesDir(f.Manifest); ok {
			targets = append(targets, f.Manifest.Path)
		}
	}
	problems := make([]themes.Problem, 0, len(broken))
	for _, b := range broken {
		problems = append(problems, themes.Problem{Path: b.Path, Message: b.Err.Error()})
	}
	return targets, problems
}

// loadThemes resolves the theme catalog from the pinned release, or from the
// latest one when nothing is pinned yet, plus your own packages.
func loadThemes(ctx context.Context, opts *options) (themes.Catalog, error) {
	dir, _, err := config.Dir(opts.configDir)
	if err != nil {
		return themes.Catalog{}, err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return themes.Catalog{}, fmt.Errorf("finding the configuration directory: %w", err)
	}
	cfg, err := loadConfigOrEmpty(dir)
	if err != nil {
		return themes.Catalog{}, err
	}
	version := cfg.Packages
	if version == "" {
		if version, err = latestPackagesRelease(ctx); err != nil {
			return themes.Catalog{}, err
		}
	}
	store, err := openStore(ctx, dir, version)
	if err != nil {
		return themes.Catalog{}, err
	}
	return themesFrom(store), nil
}

// themesFrom lists the themes of every package the store reaches. A broken
// package.yml and an origin file that does not read are problems beside the
// themes' own.
func themesFrom(store *packages.Store) themes.Catalog {
	all, broken := store.Scan()
	problems := make([]themes.Problem, 0, len(broken))
	for _, b := range broken {
		problems = append(problems, themes.Problem{Path: b.Path, Message: b.Err.Error()})
	}
	var pkgs []themes.PackageThemes
	for _, f := range all {
		root, ok := packages.ThemesDir(f.Manifest)
		if !ok {
			continue
		}
		pkg := themes.PackageThemes{Package: f.Manifest.Name, Origin: themes.OriginLocal, Trust: themes.TrustLocal, Root: root}
		if f.Source == packages.SourceRelease {
			pkg.Origin, pkg.Version, pkg.Trust = themes.OriginRelease, store.Version(), themes.TrustOfficial
		} else {
			_, fetched, err := packages.ReadOrigin(f.Manifest.Path)
			if err != nil {
				problems = append(problems, themes.Problem{
					Path:    filepath.Join(f.Manifest.Path, packages.OriginFile),
					Message: err.Error() + ": its themes are listed as third-party",
				})
			}
			if err != nil || fetched {
				pkg.Trust = themes.TrustThirdParty
			}
		}
		pkgs = append(pkgs, pkg)
	}
	catalog := themes.Resolve(store.Version(), pkgs)
	catalog.Problems = append(problems, catalog.Problems...)
	return catalog
}
