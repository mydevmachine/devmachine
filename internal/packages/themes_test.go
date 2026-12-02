package packages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func exampleTheme(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "themes", "testdata", "packages", "acme-look", "themes", "harbor.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func writeThemePackage(t *testing.T, manifestTail, theme string) string {
	t.Helper()
	dir := writePackage(t, "acme-look", "format: 1\nname: acme-look\nscope: workspace\nsummary: The Acme look.\n"+manifestTail)
	write(t, filepath.Join(dir, "tasks", "main.yml"), "---\n[]\n")
	if theme != "" {
		write(t, filepath.Join(dir, "themes", "harbor.yml"), theme)
	}
	return dir
}

func TestValidateAcceptsAPackageWithThemesAndNoCLIRequirement(t *testing.T) {
	dir := writeThemePackage(t, "themes: themes\n", exampleTheme(t))
	problems, err := Validate(dir)
	if err != nil || len(problems) != 0 {
		t.Fatalf("%v %#v", err, problems)
	}
}

func TestValidateReportsAThemeProblemAtItsFileAndLine(t *testing.T) {
	dir := writeThemePackage(t, "themes: themes\n", strings.Replace(exampleTheme(t), "appearance: dark", "appearance: dusk", 1))
	problems, err := Validate(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := problemAbout(t, problems, `appearance is "dusk"`)
	if p.File != filepath.Join("themes", "harbor.yml") || p.Line != 6 {
		t.Fatalf("got %#v", p)
	}
}

func TestValidateRefusesAThemesFolderOutsideThePackage(t *testing.T) {
	dir := writeThemePackage(t, "themes: ../themes\n", "")
	problems, err := Validate(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := problemAbout(t, problems, `themes "../themes" must stay inside the package`)
	if p.File != FileName || p.Line != 5 {
		t.Fatalf("got %#v", p)
	}
}

func TestValidateSaysWhenTheThemesFolderIsMissing(t *testing.T) {
	dir := writeThemePackage(t, "themes: themes\n", "")
	problems, err := Validate(dir)
	if err != nil {
		t.Fatal(err)
	}
	problemAbout(t, problems, "the themes folder is not there")
}

func TestThemesDir(t *testing.T) {
	if _, ok := ThemesDir(Manifest{}); ok {
		t.Fatal("a package with no themes: has no themes folder")
	}
	if got, ok := ThemesDir(Manifest{Path: "/p/acme-look", Themes: "themes"}); !ok || got != filepath.Join("/p/acme-look", "themes") {
		t.Fatalf("got %q %v", got, ok)
	}
}
