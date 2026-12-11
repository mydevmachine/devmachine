package commands

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/apps"
	"github.com/mydevmachine/devmachine/internal/packages"
	"github.com/mydevmachine/devmachine/internal/widgets"
)

func appFixturePackage() string {
	return filepath.Join("..", "apps", "testdata", "packages", "acme-desk")
}

func copyAppPackage(t *testing.T, parent string) {
	t.Helper()
	if err := os.CopyFS(filepath.Join(parent, "acme-desk"), os.DirFS(appFixturePackage())); err != nil {
		t.Fatal(err)
	}
}

func listApps(t *testing.T, dir string) apps.Catalog {
	t.Helper()
	out, err := execute(t, "--config", dir, "--format", "json", "apps", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var catalog apps.Catalog
	if err := json.Unmarshal([]byte(out), &catalog); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return catalog
}

func TestAppsAddWritesAWebAppWithAProfileOfItsOwn(t *testing.T) {
	dir := widgetConfig(t)
	out, err := execute(t, "--config", dir, "apps", "add", "chat", "--title", "Chat",
		"--url", "https://chat.example.com", "--icon", "bubble.left.and.bubble.right", "--order", "10")
	if err != nil || out != "added chat: web https://chat.example.com\n" {
		t.Fatalf("%v\n%s", err, out)
	}
	body, err := os.ReadFile(filepath.Join(dir, "apps", "chat.yml"))
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`^format: 1
name: chat
title: Chat
icon: bubble\.left\.and\.bubble\.right
sidebar: true
order: 10
screen:
  kind: web
  url: https://chat\.example\.com
  profile: [0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}
$`)
	if !want.Match(body) {
		t.Fatalf("got\n%s", body)
	}
}

func TestAppsListIsWhatTheAppReads(t *testing.T) {
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--url", "https://chat.example.com", "--rail=false"); err != nil {
		t.Fatal(err)
	}
	catalog := listApps(t, dir)
	if catalog.Format != 1 || catalog.PackagesRelease != "v40" || len(catalog.Apps) != 1 || len(catalog.Problems) != 0 {
		t.Fatalf("got %+v", catalog)
	}
	chat := catalog.Apps[0]
	abs, _ := filepath.Abs(dir)
	if chat.ID != "chat" || chat.Title != "chat" || chat.Icon != "" || chat.Sidebar || chat.Rail || chat.Origin != "config" ||
		chat.Trust != "local" || !chat.Available || chat.Screen.Kind != "web" || len(chat.Screen.Profile) != 36 ||
		chat.Path != filepath.Join(abs, "apps", "chat.yml") {
		t.Fatalf("got %+v", chat)
	}
}

func TestAppsListWithNoAppsIsEmptyNotAnError(t *testing.T) {
	out, err := execute(t, "--config", widgetConfig(t), "--format", "json", "apps", "list")
	if err != nil || !strings.Contains(out, `"apps": []`) || !strings.Contains(out, `"problems": []`) {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestAppsAddABoardNamesThePageToFill(t *testing.T) {
	dir := widgetConfig(t)
	out, err := execute(t, "--config", dir, "apps", "add", "monitoring", "--board")
	want := "added monitoring: board home/monitoring\n" +
		"its page is empty: devmachine widgets add <package/widget> --board home --page monitoring\n"
	if err != nil || out != want {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := execute(t, "--config", dir, "widgets", "add", "devmachine-app/clock", "--board", "home", "--page", "monitoring"); err != nil {
		t.Fatal(err)
	}
	board := listApps(t, dir).Apps[0].Screen
	if board.Page != "monitoring" || board.Board != widgets.PagePath(mustAbs(t, dir), "home", "monitoring") || !fileExists(board.Board) {
		t.Fatalf("got %+v", board)
	}
}

func mustAbs(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestAppsAddRefusesWhatItCannotWrite(t *testing.T) {
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--url", "https://chat.example.com"); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		args []string
		want string
	}{
		"twice":   {[]string{"chat", "--url", "https://chat.example.com"}, "there is already an app named chat"},
		"name":    {[]string{"My_App", "--url", "https://chat.example.com"}, `name "My_App": use lower case letters`},
		"neither": {[]string{"other"}, "say what it opens"},
		"both":    {[]string{"other", "--url", "https://chat.example.com", "--board"}, "say what it opens"},
		"url":     {[]string{"other", "--url", "chat.example.com"}, "must start with https:// or http://"},
		"icon":    {[]string{"other", "--url", "https://chat.example.com", "--icon", "Not A Symbol"}, "is not an SF Symbol name"},
		"home":    {[]string{"home", "--board"}, "name another with --page"},
	}
	for name, tc := range cases {
		_, err := execute(t, append([]string{"--config", dir, "apps", "add"}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if fileExists(filepath.Join(dir, "apps", "other.yml")) {
		t.Fatal("a refused app was written")
	}
}

func TestAppsEditChangesOnlyWhatWasGivenAndKeepsTheLogin(t *testing.T) {
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--title", "Chat", "--url", "https://chat.example.com"); err != nil {
		t.Fatal(err)
	}
	before := listApps(t, dir).Apps[0]
	out, err := execute(t, "--config", dir, "apps", "edit", "chat", "--url", "https://talk.example.com", "--sidebar=false")
	if err != nil || out != "updated chat: web https://talk.example.com\n" {
		t.Fatalf("%v\n%s", err, out)
	}
	after := listApps(t, dir).Apps[0]
	if after.Title != "Chat" || after.Sidebar || after.Screen.URL != "https://talk.example.com" ||
		after.Screen.Profile != before.Screen.Profile {
		t.Fatalf("got %+v", after)
	}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"nothing": {[]string{"chat"}, "nothing to change"},
		"page":    {[]string{"chat", "--page", "other"}, "--page is for a board app"},
		"missing": {[]string{"nobody", "--title", "x"}, `no app of your own named "nobody"`},
		"package": {[]string{"acme-desk/console", "--title", "x"}, `no app of your own named "acme-desk/console"`},
	} {
		_, err := execute(t, append([]string{"--config", dir, "apps", "edit"}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestAppsEditWithAnEmptyIconGoesBackToTheAppsOwn(t *testing.T) {
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--url", "https://chat.example.com", "--icon", "globe"); err != nil {
		t.Fatal(err)
	}
	if got := listApps(t, dir).Apps[0].Icon; got != "globe" {
		t.Fatalf("got %q", got)
	}
	if _, err := execute(t, "--config", dir, "apps", "edit", "chat", "--icon", ""); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(dir, "apps", "chat.yml"))
	if got := listApps(t, dir).Apps[0].Icon; got != "" || strings.Contains(string(body), "icon") {
		t.Fatalf("got %q\n%s", got, body)
	}
}

func TestAppsHelpSaysSidebarAndTheOldFlagStillWorks(t *testing.T) {
	out, err := execute(t, "apps", "add", "--help")
	if err != nil || !strings.Contains(out, "--sidebar") || strings.Contains(out, "rail") {
		t.Fatalf("%v\n%s", err, out)
	}
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--url", "https://chat.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, "--config", dir, "apps", "edit", "chat", "--rail=false"); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(dir, "apps", "chat.yml"))
	if !strings.Contains(string(body), "sidebar: false") || strings.Contains(string(body), "rail") {
		t.Fatalf("got\n%s", body)
	}
	if out, _ := execute(t, "--config", dir, "apps", "list"); !strings.Contains(out, "command palette  order 0") {
		t.Fatalf("got\n%s", out)
	}
}

func TestAppsRemoveTakesTheFileAway(t *testing.T) {
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--url", "https://chat.example.com"); err != nil {
		t.Fatal(err)
	}
	out, err := execute(t, "--config", dir, "apps", "remove", "chat")
	if err != nil || out != "removed chat\n" || fileExists(filepath.Join(dir, "apps", "chat.yml")) {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := execute(t, "--config", dir, "apps", "rm", "chat"); err == nil || !strings.Contains(err.Error(), "no app of your own") {
		t.Fatalf("got %v", err)
	}
}

func TestAppsChangesAreCommittedWithTheirOwnMessages(t *testing.T) {
	dir := gitRepoDir(t, widgetConfig(t))
	steps := []struct {
		args []string
		want string
	}{
		{[]string{"add", "chat", "--url", "https://chat.example.com"}, "chore(config): add app chat"},
		{[]string{"edit", "chat", "--title", "Chat"}, "chore(config): update app chat"},
		{[]string{"remove", "chat"}, "chore(config): remove app chat"},
	}
	for _, step := range steps {
		if _, err := execute(t, append([]string{"--config", dir, "apps"}, step.args...)...); err != nil {
			t.Fatal(err)
		}
		if got := lastCommitMessage(t, dir); got != step.want {
			t.Fatalf("got %q", got)
		}
	}
}

func TestAppsListShowsAPackagesAppsOnceThePackageIsInUse(t *testing.T) {
	dir := widgetConfig(t)
	copyAppPackage(t, filepath.Join(packages.CacheDir(dir, "v40"), "packages"))

	catalog := listApps(t, dir)
	if len(catalog.Apps) != 2 || len(catalog.Problems) != 0 {
		t.Fatalf("got %+v", catalog)
	}
	for _, app := range catalog.Apps {
		if app.Available || app.Trust != "official" || app.Origin != "release" || app.Version != "v40" ||
			app.UnavailableReason != "add the package: devmachine packages add acme-desk --machine <name>" {
			t.Fatalf("got %+v", app)
		}
	}

	writeCommandFile(t, filepath.Join(dir, "config.yml"),
		"machines:\n  - name: main\n    hosts: [203.0.113.10]\n    user: root\n    packages: [acme-desk]\npackages: v40\n")
	catalog = listApps(t, dir)
	for _, app := range catalog.Apps {
		if !app.Available || app.UnavailableReason != "" {
			t.Fatalf("got %+v", app)
		}
	}
	status, _ := catalog.Find("acme-desk/status")
	if status.Sidebar || status.Screen.Page != "acme-desk-status" || filepath.Base(status.Screen.DefaultBoard) != "board.yml" {
		t.Fatalf("got %+v", status)
	}
}

func TestAppsListTrustsYourOwnPackageAsLocalAndAFetchedOneAsThirdParty(t *testing.T) {
	dir := widgetConfig(t)
	copyAppPackage(t, packages.LocalDir(dir))
	console, _ := listApps(t, dir).Find("acme-desk/console")
	if console.Trust != "local" || console.Origin != "local" {
		t.Fatalf("got %+v", console)
	}

	writeCommandFile(t, filepath.Join(packages.LocalDir(dir), "acme-desk", packages.OriginFile),
		"url: https://github.com/acme/desk\nref: main\ncommit: 0123456789abcdef0123456789abcdef01234567\n")
	console, _ = listApps(t, dir).Find("acme-desk/console")
	if console.Trust != "third-party" || console.PackageSource == nil || console.PackageSource.URL != "https://github.com/acme/desk" {
		t.Fatalf("got %+v", console)
	}
}

func TestAppsListKeepsGoingPastABrokenApp(t *testing.T) {
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--url", "https://chat.example.com"); err != nil {
		t.Fatal(err)
	}
	writeCommandFile(t, filepath.Join(dir, "apps", "broken.yml"), "format: 1\nname: broken\ntitle: Broken\n")
	out, err := execute(t, "--config", dir, "apps", "list")
	if err != nil || !strings.HasPrefix(out, "chat  (config)  chat\n  web https://chat.example.com  sidebar  order 0  available\n") ||
		!strings.Contains(out, "problem: ") || !strings.Contains(out, "broken.yml: screen is missing") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestAppsListStillShowsYourAppsWhenThePackagesCannotBeRead(t *testing.T) {
	dir := configWith(t, "machines: []\npackages: v41\n")
	forbidDial(t)
	writeCommandFile(t, filepath.Join(dir, "apps", "chat.yml"),
		"format: 1\nname: chat\ntitle: Chat\nscreen: {kind: web, url: https://chat.example.com}\n")
	previous := openStore
	openStore = func(context.Context, string, string) (*packages.Store, error) {
		return nil, errors.New("no route to host")
	}
	t.Cleanup(func() { openStore = previous })
	catalog := listApps(t, dir)
	if len(catalog.Apps) != 1 || catalog.Apps[0].ID != "chat" || len(catalog.Problems) != 1 ||
		!strings.Contains(catalog.Problems[0].Message, "only your own apps are listed") {
		t.Fatalf("got %+v", catalog)
	}
}

func TestAppsSchemaPrintsTheFormat(t *testing.T) {
	out, err := execute(t, "apps", "schema", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var contract apps.Contract
	if err := json.Unmarshal([]byte(out), &contract); err != nil || contract.Format != 1 || len(contract.Screens) != 3 || len(contract.Views.Parts) == 0 {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err = execute(t, "apps", "schema"); err != nil || !strings.HasPrefix(out, "App format **1**.") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestPackagesValidateAcceptsTheExampleAppPackage(t *testing.T) {
	out, err := execute(t, "packages", "validate", appFixturePackage())
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// goldenAppConfig is the configuration the golden list was printed from: an
// app of your own, and the example package in the release and on a machine.
func goldenAppConfig(t *testing.T) string {
	t.Helper()
	dir := widgetConfig(t)
	copyAppPackage(t, filepath.Join(packages.CacheDir(dir, "v40"), "packages"))
	writeCommandFile(t, filepath.Join(dir, "config.yml"),
		"machines:\n  - name: main\n    hosts: [203.0.113.10]\n    user: root\n    packages: [acme-desk]\npackages: v40\n")
	writeCommandFile(t, filepath.Join(dir, "apps", "chat.yml"), "format: 1\nname: chat\ntitle: Chat\n"+
		"summary: The team chat, signed in once.\nicon: bubble.left.and.bubble.right\norder: 10\n"+
		"screen:\n  kind: web\n  url: https://chat.example.com\n  profile: 0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e\n")
	writeCommandFile(t, filepath.Join(dir, "apps", "broken.yml"), "format: 1\nname: broken\ntitle: Broken\n")
	writeCommandFile(t, filepath.Join(dir, "apps", "notes.yml"), "format: 1\nname: notes\ntitle: Team Notes\norder: 30\n"+
		"screen:\n  kind: web\n  url: https://notes.example.com\n  profile: 5e4d3c2b-1a0f-4e9d-8c7b-6a5f4e3d2c1b\n")
	return dir
}

func TestAppsListJSONIsTheGoldenCatalog(t *testing.T) {
	dir := goldenAppConfig(t)
	out, err := execute(t, "--config", dir, "--format", "json", "apps", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out = strings.ReplaceAll(out, filepath.ToSlash(mustAbs(t, dir))+"/", "/config/")
	body, err := os.ReadFile(filepath.Join("..", "apps", "testdata", "apps-list.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if err := json.Unmarshal(body, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the list drifted from internal/apps/testdata/apps-list.json, which the app vendors\n%s", out)
	}
}

func TestAppsListStillShowsYourAppsWhenTheLockDoesNotRead(t *testing.T) {
	dir := widgetConfig(t)
	if _, err := execute(t, "--config", dir, "apps", "add", "chat", "--url", "https://chat.example.com"); err != nil {
		t.Fatal(err)
	}
	writeCommandFile(t, filepath.Join(dir, "packages.lock"), "machines: [not, a, map\n")
	catalog := listApps(t, dir)
	if len(catalog.Apps) != 1 || catalog.Apps[0].ID != "chat" || len(catalog.Problems) != 1 ||
		!strings.Contains(catalog.Problems[0].Message, "only your own apps are listed") {
		t.Fatalf("got %+v", catalog)
	}
}
