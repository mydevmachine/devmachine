package apps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const webApp = `format: 1
name: chat
title: Chat
icon: bubble.left.and.bubble.right
sidebar: true
order: 10
screen:
  kind: web
  url: https://chat.example.com
  profile: 0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e
`

func problemsOf(t *testing.T, body string) []string {
	t.Helper()
	_, problems := Parse([]byte(body), "apps/chat.yml", "chat")
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		out = append(out, p.Error())
	}
	return out
}

func TestParseReadsAWebApp(t *testing.T) {
	app, problems := Parse([]byte(webApp), "apps/chat.yml", "chat")
	if len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
	want := App{Name: "chat", Title: "Chat", Icon: "bubble.left.and.bubble.right", Rail: true, Order: 10, Path: "apps/chat.yml",
		Screen: Screen{Kind: KindWeb, URL: "https://chat.example.com", Profile: "0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e"}}
	if app != want {
		t.Fatalf("got %+v", app)
	}
}

func TestParseFillsWhatAnAppLeavesOut(t *testing.T) {
	app, problems := Parse([]byte("format: 1\nname: chat\ntitle: Chat\nscreen: {kind: board}\n"), "apps/chat.yml", "chat")
	if len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
	if !app.Rail || app.Order != 0 || app.Icon != "" || app.Screen.Page != "" {
		t.Fatalf("got %+v", app)
	}
}

func TestParseSaysWhatIsWrongAndWhere(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"format":   {strings.Replace(webApp, "format: 1", "format: 2", 1), "apps/chat.yml:1: format 2 is not one this CLI reads: it reads format 1"},
		"name":     {strings.Replace(webApp, "name: chat", "name: talk", 1), `apps/chat.yml:2: name "talk" does not match where the app lives: it is "chat" there`},
		"title":    {strings.Replace(webApp, "title: Chat", "title: ''", 1), "apps/chat.yml:3: title is empty: it is what the sidebar calls the app"},
		"icon":     {strings.Replace(webApp, "icon: bubble.left.and.bubble.right", "icon: Not A Symbol", 1), `apps/chat.yml:4: icon "Not A Symbol" is not an SF Symbol name, such as globe or bubble.left.and.bubble.right`},
		"sidebar":  {strings.Replace(webApp, "sidebar: true", "sidebar: sometimes", 1), "apps/chat.yml:5: sidebar is true or false"},
		"oldkey":   {strings.Replace(webApp, "sidebar: true", "rail: sometimes", 1), "apps/chat.yml:5: rail is true or false"},
		"twice":    {strings.Replace(webApp, "sidebar: true\n", "sidebar: true\nrail: false\n", 1), "apps/chat.yml:5: sidebar is written twice: rail is its old name, so keep only sidebar"},
		"order":    {strings.Replace(webApp, "order: 10", "order: -1", 1), "apps/chat.yml:6: order is a whole number from 0 to 9999"},
		"kind":     {strings.Replace(webApp, "kind: web", "kind: native", 1), `apps/chat.yml:7: screen.kind "native" is not one this CLI knows: web, board or views`},
		"scheme":   {strings.Replace(webApp, "https://chat.example.com", "file:///etc/passwd", 1), `apps/chat.yml:9: screen.url "file:///etc/passwd" must start with https:// or http://`},
		"password": {strings.Replace(webApp, "https://chat.example.com", "https://alice:secret@chat.example.com", 1), `apps/chat.yml:9: screen.url "https://alice:secret@chat.example.com" must not carry a user or a password`},
		"profile":  {strings.Replace(webApp, "0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e", "mine", 1), "apps/chat.yml:10: screen.profile \"mine\" is not a lower case UUID: `devmachine apps add` writes one"},
		"unknown":  {webApp + "color: red\n", `apps/chat.yml:11: unknown key "color": an app takes format, name, title, summary, icon, sidebar, order, screen`},
		"mixed":    {strings.Replace(webApp, "  profile:", "  page: chat\n  profile:", 1), `apps/chat.yml:10: unknown key "page": a web screen takes kind, url, profile, chrome`},
		"page":     {"format: 1\nname: chat\ntitle: Chat\nscreen:\n  kind: board\n  page: home\n", `apps/chat.yml:6: screen.page "home": use lower case letters, digits and dashes, at most 32, and not "home"`},
		"noscreen": {"format: 1\nname: chat\ntitle: Chat\n", "apps/chat.yml: screen is missing: write screen: {kind: web, url: https://example.com}"},
	}
	for name, tc := range cases {
		got := problemsOf(t, tc.body)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestEncodeWritesWhatParseReadsBack(t *testing.T) {
	app, _ := Parse([]byte(webApp), "apps/chat.yml", "chat")
	body, err := Encode(app)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != webApp {
		t.Fatalf("got\n%s", body)
	}
	back, problems := Parse(body, "apps/chat.yml", "chat")
	if len(problems) != 0 || back != app {
		t.Fatalf("%v %+v", problems, back)
	}
}

func TestAnAppWithNoIconIsWrittenWithoutOne(t *testing.T) {
	app, _ := Parse([]byte(webApp), "apps/chat.yml", "chat")
	app.Icon = ""
	body, err := Encode(app)
	if err != nil || strings.Contains(string(body), "icon") {
		t.Fatalf("%v\n%s", err, body)
	}
	if back, problems := Parse(body, "apps/chat.yml", "chat"); len(problems) != 0 || back.Icon != "" {
		t.Fatalf("%v %+v", problems, back)
	}
}

func TestAnEmptyIconWrittenByHandMeansTheAppsOwn(t *testing.T) {
	app, problems := Parse([]byte(strings.Replace(webApp, "icon: bubble.left.and.bubble.right", `icon: ""`, 1)), "apps/chat.yml", "chat")
	if len(problems) != 0 || app.Icon != "" {
		t.Fatalf("%v %+v", problems, app)
	}
}

func TestAnAppWrittenWithTheOldRailKeyStillReadsAndIsWrittenBackAsSidebar(t *testing.T) {
	old := strings.Replace(webApp, "sidebar: true", "rail: false", 1)
	app, problems := Parse([]byte(old), "apps/chat.yml", "chat")
	if len(problems) != 0 || app.Rail {
		t.Fatalf("%v %+v", problems, app)
	}
	body, err := Encode(app)
	if err != nil || string(body) != strings.Replace(webApp, "sidebar: true", "sidebar: false", 1) {
		t.Fatalf("%v\n%s", err, body)
	}
}

func TestWriteRefusesAnAppThatWouldNotReadBack(t *testing.T) {
	dir := t.TempDir()
	app := App{Name: "chat", Title: "Chat", Icon: "globe", Rail: true, Screen: Screen{Kind: KindWeb, URL: "chat.example.com"}}
	err := Write(dir, app)
	if err == nil || !strings.Contains(err.Error(), "must start with https:// or http://") {
		t.Fatalf("got %v", err)
	}
	if _, statErr := os.Stat(Path(dir, "chat")); !os.IsNotExist(statErr) {
		t.Fatalf("the file was written: %v", statErr)
	}
}

func TestANewProfileIsAUUIDAndNeverTheSame(t *testing.T) {
	first, err := NewProfile()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := NewProfile()
	if !uuidPattern.MatchString(first) || first == second {
		t.Fatalf("got %q and %q", first, second)
	}
}

func TestADerivedProfileIsTheSameForTheSameApp(t *testing.T) {
	first, again, other := DerivedProfile("acme-desk/console"), DerivedProfile("acme-desk/console"), DerivedProfile("acme-desk/status")
	if !uuidPattern.MatchString(first) || first != again || first == other {
		t.Fatalf("got %q, %q and %q", first, again, other)
	}
}

func fixturePackage(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "acme-desk")
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("testdata", "packages", "acme-desk"))); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestLoadAllReadsEveryAppOfAPackage(t *testing.T) {
	found, problems := LoadAll("acme-desk", filepath.Join(fixturePackage(t), "apps"))
	if len(problems) != 0 || len(found) != 2 {
		t.Fatalf("%v %+v", problems, found)
	}
	if found[0].Name != "console" || found[0].Screen.URL != "https://console.example.com" || found[0].Screen.Profile != "" {
		t.Fatalf("got %+v", found[0])
	}
	if found[1].Name != "status" || found[1].Rail || found[1].Screen.Kind != KindBoard {
		t.Fatalf("got %+v", found[1])
	}
	if shipped, ok := ShippedBoard(found[1]); !ok || filepath.Base(shipped) != "board.yml" {
		t.Fatalf("got %q %v", shipped, ok)
	}
}

func TestLoadAllRefusesWhatAPackageMustNotWrite(t *testing.T) {
	pkg := fixturePackage(t)
	console := filepath.Join(pkg, "apps", "console", "app.yml")
	body, _ := os.ReadFile(console)
	if err := os.WriteFile(console, append(body, []byte("  profile: 0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(pkg, "apps", "status", "board.yml")
	body, _ = os.ReadFile(board)
	if err := os.WriteFile(board, []byte(strings.Replace(string(body), "surface: home", "surface: sidebar", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "apps", "console", "board.yml"), body, 0o644); err != nil {
		t.Fatal(err)
	}

	found, problems := LoadAll("acme-desk", filepath.Join(pkg, "apps"))
	if len(found) != 0 || len(problems) != 3 {
		t.Fatalf("%+v %v", found, problems)
	}
	for i, want := range []string{
		"screen.profile is not written in a package",
		"only a board app ships a board.yml: this screen is web",
		`surface "sidebar": a board app is a page of Home, so its board says surface: home`,
	} {
		if !strings.Contains(problems[i].Message, want) {
			t.Errorf("problem %d: got %q", i, problems[i].Message)
		}
	}
}

func TestLoadAllSaysWhenTheFolderHoldsNoApp(t *testing.T) {
	root := t.TempDir()
	_, problems := LoadAll("acme-desk", root)
	if len(problems) != 1 || problems[0].Message != "the apps folder holds no folder with an app.yml" {
		t.Fatalf("got %v", problems)
	}
	_, problems = LoadAll("acme-desk", filepath.Join(root, "missing"))
	if len(problems) != 1 || !strings.HasPrefix(problems[0].Message, "the apps folder is not there") {
		t.Fatalf("got %v", problems)
	}
}

func TestResolveListsYourAppsAndAPackagesInSidebarOrder(t *testing.T) {
	config := t.TempDir()
	chat, _ := Parse([]byte(webApp), Path(config, "chat"), "chat")
	if err := Write(config, chat); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(config, "broken"), []byte("format: 1\nname: broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := PackageApps{Package: "acme-desk", Scope: "machine", Origin: OriginRelease, Version: "v40",
		Root: filepath.Join(fixturePackage(t), "apps")}

	catalog := Resolve(config, "v40", []PackageApps{pkg}, func(string) bool { return false })

	if catalog.Format != 1 || catalog.PackagesRelease != "v40" || len(catalog.Apps) != 3 || len(catalog.Problems) != 2 {
		t.Fatalf("got %+v", catalog)
	}
	status, chatEntry, console := catalog.Apps[0], catalog.Apps[1], catalog.Apps[2]
	if status.ID != "acme-desk/status" || chatEntry.ID != "chat" || console.ID != "acme-desk/console" {
		t.Fatalf("got %s, %s, %s", status.ID, chatEntry.ID, console.ID)
	}
	if chatEntry.Origin != OriginConfig || chatEntry.Trust != TrustLocal || !chatEntry.Available ||
		chatEntry.Screen.Profile != "0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e" {
		t.Fatalf("got %+v", chatEntry)
	}
	if console.Trust != TrustOfficial || console.Version != "v40" || console.Available ||
		console.UnavailableReason != "add the package: devmachine packages add acme-desk --machine <name>" ||
		console.Screen.Profile != DerivedProfile("acme-desk/console") {
		t.Fatalf("got %+v", console)
	}
	if status.Screen.Page != "acme-desk-status" ||
		status.Screen.Board != filepath.Join(config, "boards", "home", "acme-desk-status.yml") ||
		filepath.Base(status.Screen.DefaultBoard) != "board.yml" {
		t.Fatalf("got %+v", status.Screen)
	}

	catalog = Resolve(config, "v40", []PackageApps{pkg}, func(name string) bool { return name == "acme-desk" })
	if entry, ok := catalog.Find("acme-desk/console"); !ok || !entry.Available || entry.UnavailableReason != "" {
		t.Fatalf("got %+v", entry)
	}
}

func TestResolveWithNoAppsFolderIsEmptyNotAProblem(t *testing.T) {
	catalog := Resolve(t.TempDir(), "", nil, func(string) bool { return false })
	if catalog.Apps == nil || len(catalog.Apps) != 0 || catalog.Problems == nil || len(catalog.Problems) != 0 {
		t.Fatalf("got %+v", catalog)
	}
}

func TestTheReferenceNamesEveryKeyAndKind(t *testing.T) {
	text := ReferenceTables()
	for _, want := range []string{"`format`", "`name`", "`title`", "`icon`", "`sidebar`", "`order`", "`screen`",
		"`screen.kind: web`", "`url`", "`profile`", "`screen.kind: board`", "`page`"} {
		if !strings.Contains(text, want) {
			t.Errorf("the reference does not name %s", want)
		}
	}
}

func TestLoadAllRefusesALinkedAppFile(t *testing.T) {
	pkg := fixturePackage(t)
	outside := filepath.Join(t.TempDir(), "secret.yml")
	if err := os.WriteFile(outside, []byte("token: hunter2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(pkg, "apps", "console", "app.yml")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	found, problems := LoadAll("acme-desk", filepath.Join(pkg, "apps"))
	if len(found) != 1 || len(problems) != 1 || !strings.HasPrefix(problems[0].Message, "app.yml must be a real file") ||
		strings.Contains(problems[0].Message, "token") {
		t.Fatalf("%+v %v", found, problems)
	}
}

func TestLoadAllRefusesADefaultPageThatIsTooLong(t *testing.T) {
	root := filepath.Join(fixturePackage(t), "apps")
	_, problems := LoadAll("acme-desk-with-a-very-long-package-name", root)
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "longer than 32: write a shorter screen.page") {
		t.Fatalf("got %v", problems)
	}
}

func TestResolveLeavesOutABoardAppOfYoursThatWouldOpenHomeItself(t *testing.T) {
	config := t.TempDir()
	if err := os.MkdirAll(Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(config, "home"), []byte("format: 1\nname: home\ntitle: Home\nscreen: {kind: board}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog := Resolve(config, "", nil, func(string) bool { return false })
	if len(catalog.Apps) != 0 || len(catalog.Problems) != 1 || !strings.Contains(catalog.Problems[0].Message, `the page "home" of Home`) {
		t.Fatalf("got %+v", catalog)
	}
}
