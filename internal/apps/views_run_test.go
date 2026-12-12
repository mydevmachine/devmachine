package apps

import (
	"errors"
	"strings"
	"testing"
)

func TestAContextFillsTextFromTheItemAndTheForm(t *testing.T) {
	ctx, err := ParseViewContext(`{"item": {"id": "mail", "owner": {"name": "alice"}, "installed": true, "groups": ["a", "b"], "count": 3},
		"values": {"label": "My mail", "token": "s3cret"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := ctx.Fill("{id} of {owner.name}: {installed}, {groups}, {count}, {form.label}, [{nothing}]"); got != "mail of alice: true, a, b, 3, My mail, []" {
		t.Fatalf("got %q", got)
	}
	if !ctx.Holds("installed == true") || ctx.Holds("id in [tracker, wiki]") || !ctx.Holds("form.label != other") || !ctx.Holds("") || ctx.Holds("not a condition") {
		t.Fatal("a condition does not hold where it should")
	}
	empty, err := ParseViewContext("  ")
	if err != nil || empty.Item == nil || empty.Values == nil {
		t.Fatalf("%v %+v", err, empty)
	}
	if _, err := ParseViewContext("[1]"); err == nil {
		t.Fatal("a list read as a context")
	}
}

func TestACommandLineIsSplitBeforeItIsFilled(t *testing.T) {
	ctx, _ := ParseViewContext(`{"item": {"id": "a b; rm -rf /"}, "values": {"label": "x y", "token": "s3cret"}}`)
	allowed := func(field string) bool { return field == "label" }
	words, err := ctx.Words("configure {id} --label {form.label}", allowed)
	if err != nil || strings.Join(words, "|") != "configure|a b; rm -rf /|--label|x y" {
		t.Fatalf("%v %q", err, words)
	}
	if words, err := ctx.Words("configure {id} {missing}", allowed); err != nil || len(words) != 2 {
		t.Fatalf("%v %q", err, words)
	}
	if _, err := ctx.Words("configure {missing} {id}", allowed); err == nil || !strings.Contains(err.Error(), "is empty here") {
		t.Fatalf("an empty value shifted the arguments: %v", err)
	}
	dashed, _ := ParseViewContext(`{"item": {"id": "--force"}, "values": {"token": "s3cret"}}`)
	if _, err := dashed.Words("remove {id}", allowed); err == nil || !strings.Contains(err.Error(), "starts with a dash") {
		t.Fatalf("a value became an option: %v", err)
	}
	if words, err := dashed.Words("remove --id={id}", allowed); err != nil || words[1] != "--id=--force" {
		t.Fatalf("%v %q", err, words)
	}
	if got := dashed.Fill("{form} {item} {pick}"); strings.Contains(got, "s3cret") || strings.TrimSpace(got) != "" {
		t.Fatalf("the whole form became text: %q", got)
	}
	if _, err := ctx.Words("configure {form.token}", allowed); err == nil || !strings.Contains(err.Error(), "never a secret") {
		t.Fatalf("got %v", err)
	}
	if _, err := ctx.Words("   ", allowed); err == nil {
		t.Fatal("an empty command ran")
	}
}

func TestAnActionIsFoundByWhereItIsWritten(t *testing.T) {
	views := hubApp(t).Screen.Views
	for path, title := range map[string]string{
		"tabs.connectors.primary": "Add custom", "tabs.connectors.row.5": "Disconnect",
		"details.connector.1": "Refresh", "forms.new-key.submit": "Make key",
	} {
		action, form, err := views.FindAction(path)
		if err != nil || action.Title != title || (form != nil) != strings.HasPrefix(path, "forms.") {
			t.Errorf("%s: got %+v %v", path, action, err)
		}
	}
	for _, path := range []string{"tabs.connectors.row.6", "tabs.nothing.primary", "details.connector.x", "forms.nothing.submit", "tabs"} {
		if _, _, err := views.FindAction(path); err == nil {
			t.Errorf("%s was found", path)
		}
	}
	form := views.Forms["configure"]
	allowed := form.ArgumentFields()
	if !allowed["label"] || allowed["token"] || (*ViewForm)(nil).ArgumentFields()["label"] {
		t.Fatalf("got %v", allowed)
	}
}

func TestACommandsAnswerIsReadOrIsAFailureThatSaysWhy(t *testing.T) {
	ok := ParseViewResult(`{"ok": true, "message": "Saved.", "refresh": ["a"], "result": {"title": "Key", "fields": [{"title": "Key", "value": "k", "copy": true}]}}`, "", nil)
	if !ok.OK || ok.Message != "Saved." || ok.Result == nil || !ok.Result.Fields[0].Copy {
		t.Fatalf("got %+v", ok)
	}
	refused := ParseViewResult(`{"ok": false, "errors": {"label": "taken"}}`, "", errors.New("exit status 1"))
	if refused.OK || refused.Errors["label"] != "taken" {
		t.Fatalf("got %+v", refused)
	}
	if bare := ParseViewResult(`{"ok": true, "result": {"title": "Done"}}`, "", nil); bare.Result == nil || bare.Result.Fields == nil {
		t.Fatalf("got %+v", bare)
	}
	for name, got := range map[string]ViewResult{
		"stderr":  ParseViewResult("", "no route to host\n", errors.New("exit status 255")),
		"text":    ParseViewResult("plain words", "", nil),
		"nothing": ParseViewResult("", "", nil),
		"exit":    ParseViewResult("", "", errors.New("exit status 2")),
		"bad url": ParseViewResult(`{"ok": true, "url": "file:///etc/passwd"}`, "", nil),
	} {
		if got.OK || got.Message == "" {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestAListAsksItsSourceForWhatItShows(t *testing.T) {
	ctx, err := ParseViewContext(`{"list": {"search": "feed two", "page": 2, "limit": 20, "cursor": ""}, "filter": {"installed": "true", "origin": ""}}`)
	if err != nil {
		t.Fatal(err)
	}
	words, err := ctx.Words("connectors --search={list.search} --installed={filter.installed} --origin={filter.origin} --page={list.page} --limit={list.limit}", func(string) bool { return false })
	if err != nil || strings.Join(words, "|") != "connectors|--search=feed two|--installed=true|--origin=|--page=2|--limit=20" {
		t.Fatalf("%v %q", err, words)
	}
	if got := ctx.Fill("{list}{filter}"); got != "" {
		t.Fatalf("got %q", got)
	}

	rows, page, err := SourcePage(ViewSource{Items: "items"}, `{"items": [{"id": "a"}], "total": 3486, "more": true, "next": "c2"}`)
	if err != nil || len(rows.([]any)) != 1 || page.Total == nil || *page.Total != 3486 || page.More == nil || !*page.More || page.Next != "c2" {
		t.Fatalf("%v %v %+v", rows, err, page)
	}
	_, silent, _ := SourcePage(ViewSource{Items: "items"}, `{"items": []}`)
	if silent.Total != nil || silent.More != nil || silent.Next != "" {
		t.Fatalf("got %+v", silent)
	}
	one := ParseViewResult(`{"ok": true, "item": {"id": "mail", "status": "connected"}, "removed": "old"}`, "", nil)
	if !one.OK || one.Item["status"] != "connected" || one.Removed != "old" {
		t.Fatalf("got %+v", one)
	}
}

func TestASourcesListIsReadFromWhereItSays(t *testing.T) {
	list, err := SourceItems(ViewSource{Items: "keys"}, `{"keys": [{"id": "k1"}]}`)
	if got, _ := list.([]any); err != nil || len(got) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if whole, err := SourceItems(ViewSource{}, `[1, 2]`); err != nil || len(whole.([]any)) != 2 {
		t.Fatalf("%v %v", whole, err)
	}
	for _, text := range []string{"not json", `[1]`, `{"keys": 3}`} {
		if _, err := SourceItems(ViewSource{Items: "keys"}, text); err == nil {
			t.Errorf("%q read", text)
		}
	}
}
