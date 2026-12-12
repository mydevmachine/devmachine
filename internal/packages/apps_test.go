package packages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeAppPackage(t *testing.T, manifestTail string) string {
	t.Helper()
	dir := writePackage(t, "acme-desk", "format: 1\nname: acme-desk\nscope: machine\nsummary: The Acme desk.\n"+manifestTail)
	write(t, filepath.Join(dir, "tasks", "main.yml"), "---\n[]\n")
	fixture := os.DirFS(filepath.Join("..", "apps", "testdata", "packages", "acme-desk", "apps"))
	if err := os.CopyFS(filepath.Join(dir, "apps"), fixture); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestValidateAcceptsAPackageWithAppsAndNoCLIRequirement(t *testing.T) {
	problems, err := Validate(writeAppPackage(t, "apps: apps\n"))
	if err != nil || len(problems) != 0 {
		t.Fatalf("%v %#v", err, problems)
	}
}

func TestValidateReportsAnAppProblemAtItsFileAndLine(t *testing.T) {
	dir := writeAppPackage(t, "apps: apps\n")
	path := filepath.Join(dir, "apps", "console", "app.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, strings.Replace(string(body), "https://console.example.com", "console.example.com", 1))

	problems, err := Validate(dir)
	if err != nil || len(problems) != 1 {
		t.Fatalf("%v %#v", err, problems)
	}
	got := problems[0]
	if got.File != filepath.Join("apps", "console", "app.yml") || got.Line != 9 ||
		got.What != `screen.url "console.example.com" must start with https:// or http://` {
		t.Fatalf("got %#v", got)
	}
}

func TestValidateRefusesAppsOutsideThePackage(t *testing.T) {
	problems, err := Validate(writeAppPackage(t, "apps: ../elsewhere\n"))
	if err != nil || len(problems) != 1 || problems[0].What != `apps "../elsewhere" must stay inside the package` || problems[0].Line != 5 {
		t.Fatalf("%v %#v", err, problems)
	}
}

func TestSchemaListsApps(t *testing.T) {
	for _, f := range Schema().Fields {
		if f.Name == "apps" {
			return
		}
	}
	t.Fatal("the schema does not list apps")
}

func writeHubPackage(t *testing.T, change func(string) string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "acme-hub")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "apps", "testdata", "packages", "acme-hub"))); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "bin", "hub"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "package.yml")
	body, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	write(t, manifest, change(string(body)))
	return dir
}

func TestValidateAcceptsThePackageWhoseScreenUsesEveryPart(t *testing.T) {
	problems, err := Validate(writeHubPackage(t, func(s string) string { return s }))
	if err != nil || len(problems) != 0 {
		t.Fatalf("%v %#v", err, problems)
	}
}

func TestValidateRefusesAScreenThatRunsACommandThePackageDoesNotHave(t *testing.T) {
	dir := writeHubPackage(t, func(s string) string { return strings.Replace(s, "key-revoke, ", "", 1) })
	problems, err := Validate(dir)
	if err != nil || len(problems) != 1 || problems[0].File != filepath.Join("apps", "hub", "app.yml") ||
		problems[0].What != "the screen runs \"key-revoke\", which is not one of the package's commands: add it to `commands` in package.yml" {
		t.Fatalf("%v %#v", err, problems)
	}
}
