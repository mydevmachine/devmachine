package themes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	body, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

// goldenConfig lays the golden catalog's two packages out under a temporary
// configuration: the example package and one holding the app's built-ins.
func goldenConfig(t *testing.T) (string, []PackageThemes) {
	t.Helper()
	dir := t.TempDir()
	local := filepath.Join(dir, "packages")
	copyFile(t, filepath.Join("testdata", "packages", "acme-look", "themes", "harbor.yml"),
		filepath.Join(local, "acme-look", "themes", "harbor.yml"))
	for _, name := range []string{"obsidian", "daylight", "campfire"} {
		copyFile(t, filepath.Join("testdata", "builtin", name+".yml"),
			filepath.Join(local, "app-builtin", "themes", name+".yml"))
	}
	return dir, []PackageThemes{
		{Package: "acme-look", Origin: OriginLocal, Root: filepath.Join(local, "acme-look", "themes")},
		{Package: "app-builtin", Origin: OriginLocal, Root: filepath.Join(local, "app-builtin", "themes")},
	}
}

// underConfig rewrites a catalog's paths as if the configuration lived at
// /config, which is what the golden file holds.
func underConfig(t *testing.T, catalog Catalog, dir string) Catalog {
	t.Helper()
	for i := range catalog.Themes {
		rel, err := filepath.Rel(dir, catalog.Themes[i].Path)
		if err != nil {
			t.Fatal(err)
		}
		catalog.Themes[i].Path = "/config/" + filepath.ToSlash(rel)
	}
	return catalog
}

func TestTheCatalogMatchesTheGoldenFile(t *testing.T) {
	dir, pkgs := goldenConfig(t)
	sameAsGolden(t, "themes-list.json", underConfig(t, Resolve("v40", pkgs), dir))
}

func TestResolveNamesSortsAndFillsEachTheme(t *testing.T) {
	_, pkgs := goldenConfig(t)
	pkgs[1].Origin, pkgs[1].Version = OriginRelease, "v40"
	catalog := Resolve("v40", pkgs)
	var names []string
	for _, e := range catalog.Themes {
		names = append(names, e.Name)
	}
	if strings.Join(names, " ") != "acme-look/harbor app-builtin/campfire app-builtin/daylight app-builtin/obsidian" {
		t.Fatalf("got %v", names)
	}
	harbor, campfire := catalog.Themes[0], catalog.Themes[1]
	if harbor.Trust != TrustLocal || harbor.Origin != OriginLocal || harbor.Version != "" || harbor.Syntax != nil || harbor.Terminal == nil {
		t.Fatalf("got %+v", harbor)
	}
	if campfire.Trust != TrustOfficial || campfire.Version != "v40" || campfire.Radii["card"] != 18 || campfire.Radii["key_cap"] != 5 {
		t.Fatalf("got %+v", campfire)
	}
	if catalog.Format != Format || catalog.PackagesRelease != "v40" || len(catalog.Problems) != 0 {
		t.Fatalf("got %+v", catalog)
	}
}

func TestAnEmptyCatalogPrintsEmptyListsNotNull(t *testing.T) {
	body, err := json.Marshal(Resolve("", nil))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"format":1,"packages_release":"","themes":[],"problems":[]}` {
		t.Fatalf("got %s", body)
	}
}

func TestLoadAllKeepsGoodThemesBesideABrokenOne(t *testing.T) {
	dir, pkgs := goldenConfig(t)
	root := pkgs[1].Root
	broken := filepath.Join(root, "broken.yml")
	if err := os.WriteFile(broken, []byte("format: 1\nname: broken\ntitle: Broken\nappearance: dark\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("not a theme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "packages", "acme-look", "themes", "harbor.yml"), filepath.Join(root, "linked.yml")); err != nil {
		t.Fatal(err)
	}
	found, problems := LoadAll(root)
	if len(found) != 3 {
		t.Fatalf("got %d themes", len(found))
	}
	if len(problems) != 2 {
		t.Fatalf("got %#v", problems)
	}
	if problems[0].Path != broken || !strings.Contains(problems[0].Message, "colors is missing") {
		t.Fatalf("got %#v", problems[0])
	}
	if !strings.Contains(problems[1].Message, "a theme must not be a link") {
		t.Fatalf("got %#v", problems[1])
	}
}

func TestLoadAllSaysWhatIsWrongWithTheFolder(t *testing.T) {
	dir := t.TempDir()
	if _, problems := LoadAll(filepath.Join(dir, "gone")); len(problems) != 1 || !strings.Contains(problems[0].Message, "the themes folder is not there") {
		t.Fatalf("got %#v", problems)
	}
	if _, problems := LoadAll(dir); len(problems) != 1 || !strings.Contains(problems[0].Message, "the themes folder holds no .yml theme") {
		t.Fatalf("got %#v", problems)
	}
	file := filepath.Join(dir, "themes")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, problems := LoadAll(file); len(problems) != 1 || !strings.Contains(problems[0].Message, "must be a real folder") {
		t.Fatalf("got %#v", problems)
	}
}
