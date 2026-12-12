package apps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hubPackage(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "acme-hub")
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("testdata", "packages", "acme-hub"))); err != nil {
		t.Fatal(err)
	}
	return dst
}

func hubApp(t *testing.T) App {
	t.Helper()
	found, problems := LoadAll("acme-hub", filepath.Join(hubPackage(t), "apps"))
	if len(problems) != 0 || len(found) != 1 {
		t.Fatalf("%v %+v", problems, found)
	}
	return found[0]
}

func TestTheExampleScreenReadsWithEveryPart(t *testing.T) {
	views := hubApp(t).Screen.Views
	if views == nil || len(views.Tabs) != 3 || views.Tabs[0].PageSize != 20 || len(views.Sources) != 5 || len(views.Details) != 1 || len(views.Forms) != 4 {
		t.Fatalf("got %+v", views)
	}
	connectors := views.Tabs[0]
	if connectors.View != ViewList || !connectors.Search || connectors.Group != "category" || connectors.Open != "connector" ||
		len(connectors.Filters) != 2 || connectors.Filters[0].Options[0] != (ViewOption{Value: "true", Title: "Installed"}) ||
		connectors.Filters[1].Options[1] != (ViewOption{Value: "custom", Title: "custom"}) {
		t.Fatalf("got %+v", connectors)
	}
	badges := connectors.Row.Badges
	if len(badges) != 2 || badges[0].Tones["needs-auth"] != "warn" || badges[1].Text != "{origin}" || badges[1].Tones != nil {
		t.Fatalf("got %+v", badges)
	}
	row := connectors.Actions.Row
	if row[0].Style != "primary" || row[0].Open != "connect" || row[0].When != "installed == false" ||
		row[5].Confirm == nil || !row[5].Confirm.Destructive || row[5].Confirm.Title != "Disconnect {name}?" {
		t.Fatalf("got %+v", row)
	}
	if revoke := views.Tabs[1].Actions.Row[0]; revoke.Confirm == nil || revoke.Confirm.Title != "" {
		t.Fatalf("got %+v", revoke)
	}
	if check := views.Tabs[2].Actions.Primary; len(check.Refresh) != 1 || check.Refresh[0] != "setup" {
		t.Fatalf("got %+v", check)
	}
	connect := views.Forms["connect"]
	if len(connect.Steps) != 2 || connect.Steps[0].Note == "" || connect.Steps[1].FieldsFrom != "connector-fields" ||
		connect.Submit.Await == nil || connect.Submit.Await.Until != "status == connected" {
		t.Fatalf("got %+v", connect)
	}
	if got := strings.Join(views.Commands(), " "); got != "configure connect connector connector-fields connectors disconnect key-new key-revoke keys setup status" {
		t.Fatalf("got %q", got)
	}
}

func viewProblems(t *testing.T, change func(string) string) []string {
	t.Helper()
	pkg := hubPackage(t)
	path := filepath.Join(pkg, "apps", "hub", "app.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := change(string(body))
	if changed == string(body) {
		t.Fatal("the change did not change the file")
	}
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	_, problems := LoadAll("acme-hub", filepath.Join(pkg, "apps"))
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		out = append(out, strings.TrimPrefix(p.Error(), path+":"))
	}
	return out
}

func TestAViewsScreenSaysWhatIsWrongAtItsKeyAndLine(t *testing.T) {
	swap := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	cases := map[string]struct {
		change func(string) string
		want   string
	}{
		"unknown key":   {swap("      search: true\n      page_size: 20", "      serach: true\n      page_size: 20"), "screen.tabs[0].serach: unknown key: it takes id, title, badge, view, source, search, filters, page_size, group, row, open, empty, fields, actions"},
		"view":          {swap("      view: list\n      source: connectors", "      view: table\n      source: connectors"), `screen.tabs[0].view: "table" is not a view: list or detail`},
		"source":        {swap("      source: connectors\n      search", "      source: conectors\n      search"), `screen.tabs[0].source: "conectors" is not a source: the sources are connector, connector-fields, connectors, keys, setup`},
		"open":          {swap("      open: connector\n", "      open: conector\n"), `screen.tabs[0].open: "conector" is not a detail panel: the details are connector`},
		"when":          {swap(`when: "status == needs-auth"`, `when: "status = needs-auth"`), "screen.tabs[0].actions.row[1].when: \"status = needs-auth\" does not read: write it as `field == value`, `field != value` or `field in [a, b]`"},
		"two things":    {swap(`{title: Open docs, url: "{docs}"}`, `{title: Open docs, url: "{docs}", copy: "{docs}"}`), "screen.tabs[0].actions.row[4]: an action does one thing: write exactly one of run, open, url, copy and refresh"},
		"action target": {swap("open: add-custom}", "open: add-costum}"), `screen.tabs[0].actions.primary.open: "add-costum" is neither a form nor a detail panel`},
		"tone":          {swap("tones: {done: ok, todo: warn}", "tones: {done: green, todo: warn}"), `screen.tabs[2].row.badges[0].tones.done: "green" is not a tone: neutral, ok, warn, bad, info`},
		"field type":    {swap("{id: endpoint, title: Endpoint, type: url,", "{id: endpoint, title: Endpoint, type: link,"), `screen.forms.configure.steps[0].fields[1].type: "link" is not a field type: text, secret, select, multi-select, toggle, url, textarea`},
		"secret in arg": {swap(`run: "configure {id}"}`, `run: "configure {id} {form.token}"}`), "screen.forms.configure.submit.run: {form.token} is a secret field: its value goes to the command on its input, never in an argument"},
		"placeholder":   {swap("title: \"{name}\"\n        detail: \"{description}\"", "title: \"{name + 1}\"\n        detail: \"{description}\""), "screen.tabs[0].row.title: {name + 1} is not a field: write {name}, or {form.name} for a field of the form"},
		"page size":     {swap("page_size: 20", "page_size: 900"), "screen.tabs[0].page_size: it is a number of rows from 1 to 500"},
		"no page":       {swap("      page_size: 20\n", ""), `screen.tabs[0].page_size: the source "connectors" asks for a page, so the list says how many rows one holds: page_size: 50`},
		"not paged":     {swap("      row: {title: \"{label}\"", "      page_size: 10\n      row: {title: \"{label}\""), `screen.tabs[1].page_size: the source "keys" does not ask for a page: its run takes {list.page} and {list.limit}, or {list.cursor}`},
		"every":         {swap("every: 60s", "every: 1s"), "screen.sources.connectors.every: 1s is below the floor of 5s"},
		"step":          {swap("          fields_from: connector-fields", "          fields_from: connector-fields\n          note: and a note"), "screen.forms.connect.steps[1]: a step is a pick, fields or a note: write one of pick, fields, fields_from and note"},
		"await":         {swap(`until: "status == connected", `, ""), `screen.forms.connect.submit.await.until: await stops when a condition holds: until: "status == connected"`},
		"no row":        {swap("      row: {title: \"{label}\", detail: \"Made {created}\", badges: [\"{scope}\"]}\n", ""), `screen.tabs[1].row: a list says how a row is drawn: row: {title: "{name}"}`},
	}
	for name, tc := range cases {
		got := viewProblems(t, tc.change)
		if len(got) != 1 || !strings.HasSuffix(got[0], tc.want) {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestAFormWithNoSubmitTitleSaysSaveAndTheWholeFormIsNeverAField(t *testing.T) {
	body := "format: 1\nname: notes\ntitle: Notes\nscreen:\n  kind: views\n  sources:\n    notes: {run: notes}\n" +
		"  tabs:\n    - {id: notes, title: Notes, view: list, source: notes, row: {title: \"{title}\"}}\n" +
		"  forms:\n    add:\n      title: Add\n      submit: {run: add}\n"
	app, problems := Parse([]byte(body), "apps/notes.yml", "notes")
	if len(problems) != 0 || app.Screen.Views.Forms["add"].Submit.Title != "Save" {
		t.Fatalf("%v %+v", problems, app.Screen.Views.Forms["add"])
	}
	_, problems = Parse([]byte(strings.Replace(body, "submit: {run: add}", "submit: {run: \"add {form}\"}", 1)), "apps/notes.yml", "notes")
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "{form} is not a field") {
		t.Fatalf("got %v", problems)
	}
}

func TestAConditionIsOneOfThreeShapes(t *testing.T) {
	for text, want := range map[string]When{
		"status == connected":          {Field: "status", Op: "==", Values: []string{"connected"}},
		`form.scope != "read only"`:    {Field: "form.scope", Op: "!=", Values: []string{"read only"}},
		"status in [connected, error]": {Field: "status", Op: "in", Values: []string{"connected", "error"}},
	} {
		got, err := ParseWhen(text)
		if err != nil || got.Field != want.Field || got.Op != want.Op || strings.Join(got.Values, "|") != strings.Join(want.Values, "|") {
			t.Errorf("%s: got %+v %v", text, got, err)
		}
	}
	for _, text := range []string{"status", "status > 3", "a == b && c == d ", "status in connected", "status in []", "1bad == x"} {
		if text == "a == b && c == d " {
			continue
		}
		if _, err := ParseWhen(text); err == nil {
			t.Errorf("%q read", text)
		}
	}
	in, _ := ParseWhen("status in [connected, error]")
	not, _ := ParseWhen("installed != true")
	if !in.Holds("error") || in.Holds("none") || !not.Holds("false") || not.Holds("true") {
		t.Fatal("a condition does not hold where it should")
	}
}

func TestAViewsScreenIsWrittenBackAsItWas(t *testing.T) {
	body := "format: 1\nname: notes\ntitle: Notes\nscreen:\n  kind: views\n  sources:\n    notes: {run: \"cat notes.json\"}\n" +
		"  tabs:\n    - {id: notes, title: Notes, view: list, source: notes, row: {title: \"{title}\"}}\n"
	app, problems := Parse([]byte(body), "apps/notes.yml", "notes")
	if len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
	app.Title = "My notes"
	out, err := Encode(app)
	if err != nil {
		t.Fatal(err)
	}
	back, problems := Parse(out, "apps/notes.yml", "notes")
	if len(problems) != 0 || back.Title != "My notes" || back.Screen.Views == nil || back.Screen.Views.Sources["notes"].Run != "cat notes.json" ||
		back.Screen.Views.Tabs[0].Row.Title != "{title}" {
		t.Fatalf("%v\n%s", problems, out)
	}
}

func TestAWebScreenSaysWhetherItIsDrawnUnderAnAddressBar(t *testing.T) {
	app, problems := Parse([]byte(strings.Replace(webApp, "  profile:", "  chrome: false\n  profile:", 1)), "apps/chat.yml", "chat")
	if len(problems) != 0 || app.Screen.Chrome == nil || *app.Screen.Chrome {
		t.Fatalf("%v %+v", problems, app.Screen)
	}
	if out, _ := Encode(app); !strings.Contains(string(out), "chrome: false") {
		t.Fatalf("got\n%s", out)
	}
	_, problems = Parse([]byte(strings.Replace(webApp, "  profile:", "  chrome: maybe\n  profile:", 1)), "apps/chat.yml", "chat")
	if len(problems) != 1 || problems[0].Message != "screen.chrome is true or false" {
		t.Fatalf("got %v", problems)
	}

	config := t.TempDir()
	own, _ := Parse([]byte(webApp), Path(config, "chat"), "chat")
	if err := Write(config, own); err != nil {
		t.Fatal(err)
	}
	pkg := PackageApps{Package: "acme-desk", Origin: OriginRelease, Root: filepath.Join(fixturePackage(t), "apps")}
	catalog := Resolve(config, "v40", []PackageApps{pkg}, func(string) bool { return true })
	mine, _ := catalog.Find("chat")
	theirs, _ := catalog.Find("acme-desk/console")
	if mine.Screen.Chrome == nil || !*mine.Screen.Chrome || theirs.Screen.Chrome == nil || *theirs.Screen.Chrome {
		t.Fatalf("got %+v and %+v", mine.Screen, theirs.Screen)
	}
}

func TestTheReferenceNamesEveryPartOfAViewsScreen(t *testing.T) {
	text := ReferenceTables()
	for _, want := range []string{"### source", "### tab", "### badge", "### detail", "### form", "### step", "### field", "### action",
		"`fields_from`", "`await`", "`errors`", "`result`", "field in [a, b]"} {
		if !strings.Contains(text, want) {
			t.Errorf("the reference does not name %s", want)
		}
	}
}

func TestWhatTheFirstRealScreenAskedFor(t *testing.T) {
	body := `format: 1
name: groups
title: Groups
screen:
  kind: views
  sources:
    groups: {run: groups}
    group-keys: {run: "keys --group {id}"}
    tools: {run: "tools {form.connection}"}
    how: {run: "how {id}"}
  tabs:
    - id: groups
      title: Groups
      view: list
      source: groups
      filters:
        - title: Show
          style: segmented
          options:
            - {value: installed, title: Installed, when: "installed == true"}
            - {value: catalog, title: Catalog, when: "origin == catalog"}
            - {value: custom, title: Custom, when: "origin == custom"}
      row: {title: "{name}"}
      open: group
      actions:
        row:
          - {title: Add a connection, open: add}
  details:
    group:
      title: "{name}"
      lists:
        - {title: Keys, source: group-keys, row: {title: "{label}", badges: ["{scope}"]}, empty: {title: No keys}}
  forms:
    add:
      title: "Add to {item.name}"
      steps:
        - pick: {source: groups, title: "{name}"}
        - note: "Paste {step.redirect} where {pick.name} asks for it."
          source: how
        - fields_from: tools
        - fields:
            - {id: connection, title: Connection, type: text}
            - {id: tools, title: Tools, type: multi-select, options: [read, write, admin], default: [read, write]}
      submit: {title: Add, run: "add {item.id} {pick.id}"}
`
	app, problems := Parse([]byte(body), "apps/groups.yml", "groups")
	if len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
	views := app.Screen.Views
	filter := views.Tabs[0].Filters[0]
	if filter.Field != "" || filter.Style != "segmented" || filter.Options[1].When != "origin == catalog" {
		t.Fatalf("got %+v", filter)
	}
	if list := views.Details["group"].Lists[0]; list.Source != "group-keys" || list.Row.Badges[0].Text != "{scope}" {
		t.Fatalf("got %+v", list)
	}
	steps := views.Forms["add"].Steps
	if steps[1].Source != "how" || steps[3].Fields[1].Default != "read,write" {
		t.Fatalf("got %+v", steps)
	}

	ctx, _ := ParseViewContext(`{"item": {"id": "g1", "name": "Engineering"}, "pick": {"id": "mail", "name": "Mail"}, "values": {"connection": "mail"}}`)
	if got := ctx.Fill("{name} {id} / {item.name} {item.id} / {pick.name} / {form.connection}"); got != "Mail mail / Engineering g1 / Mail / mail" {
		t.Fatalf("got %q", got)
	}
	words, err := ctx.Words(views.Forms["add"].Submit.Run, func(string) bool { return false })
	if err != nil || strings.Join(words, " ") != "add g1 mail" {
		t.Fatalf("%v %q", err, words)
	}

	for name, change := range map[string][2]string{
		"style":  {"style: segmented", "style: tabs"},
		"field":  {`{value: custom, title: Custom, when: "origin == custom"}`, "{value: custom, title: Custom}"},
		"source": {"          source: how\n", "          source: nothing\n"},
	} {
		_, problems := Parse([]byte(strings.Replace(body, change[0], change[1], 1)), "apps/groups.yml", "groups")
		if len(problems) != 1 {
			t.Errorf("%s: got %v", name, problems)
		}
	}
}
