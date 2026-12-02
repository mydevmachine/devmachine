package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/packages"
	"github.com/mydevmachine/devmachine/internal/themes"
)

func themeFixture(t *testing.T, parts ...string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(append([]string{"..", "themes", "testdata"}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func exampleThemeYAML(t *testing.T) string {
	t.Helper()
	return themeFixture(t, "packages", "acme-look", "themes", "harbor.yml")
}

func writeThemePackageAt(t *testing.T, parent, pkg string, themeFiles map[string]string) {
	t.Helper()
	dir := filepath.Join(parent, pkg)
	writeCommandFile(t, filepath.Join(dir, "package.yml"),
		"format: 1\nname: "+pkg+"\nscope: workspace\nsummary: Test themes.\nthemes: themes\n")
	writeCommandFile(t, filepath.Join(dir, "tasks", "main.yml"), "---\n[]\n")
	for name, body := range themeFiles {
		writeCommandFile(t, filepath.Join(dir, "themes", name+".yml"), body)
	}
}

// themeConfig pins release v40, already in the cache with one package that
// has no themes, so nothing reaches the network.
func themeConfig(t *testing.T) string {
	t.Helper()
	return widgetConfig(t)
}

// goldenThemeConfig is the configuration the golden catalog was printed
// from: the example package and one holding the app's built-ins, both yours.
func goldenThemeConfig(t *testing.T) string {
	t.Helper()
	dir := themeConfig(t)
	local := packages.LocalDir(dir)
	writeThemePackageAt(t, local, "acme-look", map[string]string{"harbor": exampleThemeYAML(t)})
	writeThemePackageAt(t, local, "app-builtin", map[string]string{
		"obsidian": themeFixture(t, "builtin", "obsidian.yml"),
		"daylight": themeFixture(t, "builtin", "daylight.yml"),
		"campfire": themeFixture(t, "builtin", "campfire.yml"),
	})
	return dir
}

func TestThemesListJSONIsTheGoldenCatalog(t *testing.T) {
	dir := goldenThemeConfig(t)
	out, err := execute(t, "--config", dir, "--format", "json", "themes", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	out = strings.ReplaceAll(out, filepath.ToSlash(abs)+"/", "/config/")
	var got, want any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := json.Unmarshal([]byte(themeFixture(t, "themes-list.json")), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the list drifted from internal/themes/testdata/themes-list.json, which the app vendors\n%s", out)
	}
}

func TestThemesListPrintsOneLinePerTheme(t *testing.T) {
	out, err := execute(t, "--config", goldenThemeConfig(t), "themes", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "acme-look/harbor  (local)  Harbor — Blue-grey surfaces, pale text and a sea-green accent  [dark]\n" +
		"app-builtin/campfire  (local)  Campfire — Warm brown-black surfaces, cream text and an amber accent  [dark]\n" +
		"app-builtin/daylight  (local)  Daylight — White content on a pale grey frame, dark text and a blue accent  [light]\n" +
		"app-builtin/obsidian  (local)  Obsidian — Near-black neutral surfaces, hairline edges and a monochrome accent  [dark]\n"
	if out != want {
		t.Fatalf("got\n%s", out)
	}
}

func TestThemesListWithNoThemesIsEmptyNotAnError(t *testing.T) {
	out, err := execute(t, "--config", themeConfig(t), "--format", "json", "themes", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var catalog themes.Catalog
	if err := json.Unmarshal([]byte(out), &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.Format != 1 || catalog.PackagesRelease != "v40" || catalog.Themes == nil || len(catalog.Themes) != 0 || catalog.Problems == nil {
		t.Fatalf("got %s", out)
	}
}

func TestThemesListReadsAReleasePackageAsOfficial(t *testing.T) {
	dir := themeConfig(t)
	release := filepath.Join(packages.CacheDir(dir, "v40"), "packages")
	writeThemePackageAt(t, release, "acme-look", map[string]string{"harbor": exampleThemeYAML(t)})
	out, err := execute(t, "--config", dir, "themes", "list")
	if err != nil || !strings.HasPrefix(out, "acme-look/harbor  (release v40)  Harbor") {
		t.Fatalf("%v\n%s", err, out)
	}
	// Your own package of the same name wins, as everywhere else.
	writeThemePackageAt(t, packages.LocalDir(dir), "acme-look", map[string]string{"harbor": exampleThemeYAML(t)})
	out, err = execute(t, "--config", dir, "themes", "list")
	if err != nil || !strings.HasPrefix(out, "acme-look/harbor  (local)  Harbor") || strings.Count(out, "\n") != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestThemesListKeepsGoingPastABrokenTheme(t *testing.T) {
	dir := themeConfig(t)
	writeThemePackageAt(t, packages.LocalDir(dir), "acme-look", map[string]string{
		"harbor": exampleThemeYAML(t),
		"dock":   strings.Replace(exampleThemeYAML(t), "appearance: dark", "appearance: dusk", 1),
	})
	out, err := execute(t, "--config", dir, "themes", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "acme-look/harbor  (local)") || strings.Contains(out, "acme-look/dock") {
		t.Fatalf("got\n%s", out)
	}
	if !strings.Contains(out, "dock.yml:3: name is \"harbor\" but the file is dock.yml") ||
		!strings.Contains(out, "dock.yml:6: appearance is \"dusk\": write dark or light") {
		t.Fatalf("got\n%s", out)
	}
}

func TestThemesSchemaJSONIsTheGoldenContract(t *testing.T) {
	out, err := execute(t, "themes", "schema", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(themeFixture(t, "contract.json")), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %s", out)
	}
	text, err := execute(t, "themes", "schema")
	if err != nil || !strings.Contains(text, "| `content` | the center of the window |") {
		t.Fatalf("%v\n%s", err, text)
	}
}

func TestThemesValidateChecksEachKindOfPath(t *testing.T) {
	dir := themeConfig(t)
	local := packages.LocalDir(dir)
	writeThemePackageAt(t, local, "acme-look", map[string]string{"harbor": exampleThemeYAML(t)})
	for _, path := range []string{
		filepath.Join(local, "acme-look", "themes", "harbor.yml"),
		filepath.Join(local, "acme-look", "themes"),
		filepath.Join(local, "acme-look"),
	} {
		out, err := execute(t, "--config", dir, "themes", "validate", path)
		if err != nil || out != "acme-look/harbor is fine\n" {
			t.Errorf("%s: %v\n%s", path, err, out)
		}
	}
}

func TestThemesValidateNamesAThemeOutsideAPackageByItsName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harbor.yml")
	writeCommandFile(t, path, exampleThemeYAML(t))
	out, err := execute(t, "themes", "validate", path)
	if err != nil || out != "harbor is fine\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestThemesValidateReportsEveryProblemAndFails(t *testing.T) {
	dir := themeConfig(t)
	local := packages.LocalDir(dir)
	broken := strings.NewReplacer("appearance: dark", "appearance: dusk", `link: "#7CC4FF"`, "link: sky").Replace(exampleThemeYAML(t))
	writeThemePackageAt(t, local, "acme-look", map[string]string{"harbor": broken})
	path := filepath.Join(local, "acme-look", "themes", "harbor.yml")

	out, err := execute(t, "--config", dir, "themes", "validate", path)
	if err == nil || err.Error() != "2 problem(s)" {
		t.Fatalf("got %v\n%s", err, out)
	}
	if !strings.Contains(out, path+":6: appearance is \"dusk\"") || !strings.Contains(out, path+":31: link is \"sky\"") {
		t.Fatalf("got\n%s", out)
	}

	out, err = execute(t, "--config", dir, "--format", "json", "themes", "validate", path)
	if err == nil {
		t.Fatal("a broken theme must fail")
	}
	var report struct {
		OK       bool             `json:"ok"`
		Checked  []string         `json:"checked"`
		Themes   []validTheme     `json:"themes"`
		Problems []themes.Problem `json:"problems"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if report.OK || len(report.Checked) != 1 || report.Themes == nil || len(report.Themes) != 0 || len(report.Problems) != 2 || report.Problems[0].Line != 6 {
		t.Fatalf("got %s", out)
	}
}

func TestThemesValidateWithNoPathChecksYourPackages(t *testing.T) {
	dir := themeConfig(t)
	out, err := execute(t, "--config", dir, "themes", "validate")
	if err != nil || !strings.Contains(out, "nothing to check") {
		t.Fatalf("%v\n%s", err, out)
	}
	local := packages.LocalDir(dir)
	writeThemePackageAt(t, local, "acme-look", map[string]string{"harbor": exampleThemeYAML(t)})
	writeWidgetPackageAt(t, local, "mine", "machine", map[string]string{"clock": clockWidgetYAML})
	out, err = execute(t, "--config", dir, "--format", "json", "themes", "validate")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var report struct {
		OK      bool         `json:"ok"`
		Checked []string     `json:"checked"`
		Themes  []validTheme `json:"themes"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if !report.OK || len(report.Checked) != 1 || len(report.Themes) != 1 || report.Themes[0].Name != "acme-look/harbor" {
		t.Fatalf("got %s", out)
	}

	writeCommandFile(t, filepath.Join(local, "broken", "package.yml"), "format: [1\n")
	if out, err = execute(t, "--config", dir, "themes", "validate"); err == nil || !strings.Contains(out, filepath.Join(local, "broken")) {
		t.Fatalf("a broken own package must be reported: %v\n%s", err, out)
	}
}

func TestThemesValidateRefusesWhatIsNotATheme(t *testing.T) {
	dir := themeConfig(t)
	local := packages.LocalDir(dir)
	writeWidgetPackageAt(t, local, "mine", "machine", map[string]string{"clock": clockWidgetYAML})
	out, err := execute(t, "--config", dir, "themes", "validate", filepath.Join(local, "mine"))
	if err == nil || !strings.Contains(out, "package mine declares no `themes:` folder") {
		t.Fatalf("%v\n%s", err, out)
	}
	notes := filepath.Join(t.TempDir(), "notes.txt")
	writeCommandFile(t, notes, "x\n")
	if _, err := execute(t, "themes", "validate", notes); err == nil || !strings.Contains(err.Error(), "is neither a theme file, a themes folder nor a package") {
		t.Fatalf("got %v", err)
	}
	if _, err := execute(t, "themes", "validate", filepath.Join(t.TempDir(), "gone.yml")); err == nil || !strings.Contains(err.Error(), "reading ") {
		t.Fatalf("got %v", err)
	}
}

func TestThemesUnknownSubcommandFails(t *testing.T) {
	if _, err := execute(t, "themes", "apply"); err == nil {
		t.Fatal("an unknown subcommand must fail")
	}
}
