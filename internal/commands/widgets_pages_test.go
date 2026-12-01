package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/widgets"
)

func TestWidgetsAddWithPageMakesAnEmptyPageAndLeavesHomeAlone(t *testing.T) {
	dir := widgetConfig(t)
	out, err := execute(t, "--config", dir, "widgets", "add", "devmachine-app/clock", "--page", "panel")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "to the home/panel board") {
		t.Fatalf("got %q", out)
	}
	body := readCommandFile(t, widgets.PagePath(dir, "home", "panel"))
	want := "format: 1\nsurface: home\nwidgets:\n" +
		"  - id: clock\n    type: devmachine-app/clock\n    frame: {x: 24, y: 24, w: 320, h: 160}\n    size: medium\n    minimized: false\n    z: 1\n"
	if body != want {
		t.Fatalf("got\n%s", body)
	}
	if _, err := os.Stat(widgets.BoardPath(dir, "home")); !os.IsNotExist(err) {
		t.Fatalf("home.yml was written: %v", err)
	}
}

func TestWidgetsSetAndRemoveReachAPage(t *testing.T) {
	dir := widgetConfig(t)
	if out, err := execute(t, "--config", dir, "widgets", "add", "devmachine-app/clock", "--page", "panel"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := execute(t, "--config", dir, "widgets", "set", "clock", "--board", "home", "--page", "panel", "--title", "Now"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if body := readCommandFile(t, widgets.PagePath(dir, "home", "panel")); !strings.Contains(body, "title: Now") {
		t.Fatalf("got\n%s", body)
	}
	if out, err := execute(t, "--config", dir, "widgets", "remove", "clock", "--page", "panel"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if body := readCommandFile(t, widgets.PagePath(dir, "home", "panel")); body != "format: 1\nsurface: home\nwidgets: []\n" {
		t.Fatalf("got\n%s", body)
	}
}

func TestWidgetsRemoveOnAMissingPageIsAnError(t *testing.T) {
	dir := widgetConfig(t)
	_, err := execute(t, "--config", dir, "widgets", "remove", "clock", "--page", "panel")
	if err == nil || !strings.Contains(err.Error(), "there is no home/panel board") {
		t.Fatalf("got %v", err)
	}
}

func TestWidgetsPageIsRefusedOffHomeAndWithABadName(t *testing.T) {
	dir := widgetConfig(t)
	cases := map[string][]string{
		"--page is for Home":                 {"widgets", "add", "devmachine-app/clock", "--board", "sidebar", "--page", "panel"},
		"use lower case letters":             {"widgets", "add", "devmachine-app/clock", "--page", "My Panel"},
		"leave --page out":                   {"widgets", "add", "devmachine-app/clock", "--page", "home"},
		"use lower case letters, digits and": {"widgets", "add", "devmachine-app/clock", "--page", "../escape"},
	}
	for want, args := range cases {
		_, err := execute(t, append([]string{"--config", dir}, args...)...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: got %v, want %q", args, err, want)
		}
	}
	if entries, _ := os.ReadDir(widgets.PagesDir(dir, "home")); len(entries) != 0 {
		t.Fatalf("a refused page left files: %v", entries)
	}
}

func TestWidgetsPagesListsHomeFirstThenEveryFileInItsFolder(t *testing.T) {
	dir := widgetConfig(t)
	if out, err := execute(t, "--config", dir, "widgets", "add", "devmachine-app/clock", "--page", "panel"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	byHand := filepath.Join(widgets.PagesDir(dir, "home"), "By Hand.yml")
	if err := os.WriteFile(byHand, []byte("format: 1\nsurface: home\nwidgets: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := execute(t, "--config", dir, "--format", "json", "widgets", "pages")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var pages []pageInfo
	if err := json.Unmarshal([]byte(out), &pages); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, p := range pages {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "home,By Hand,panel" {
		t.Fatalf("got %v", names)
	}
}

func TestWidgetsValidateChecksPagesAndAcceptsTheirSurface(t *testing.T) {
	dir := widgetConfig(t)
	if out, err := execute(t, "--config", dir, "widgets", "add", "devmachine-app/clock", "--page", "panel"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := execute(t, "--config", dir, "widgets", "validate"); err != nil {
		t.Fatalf("a valid page was refused: %v\n%s", err, out)
	}
	broken := widgets.PagePath(dir, "home", "broken")
	if err := os.WriteFile(broken, []byte("format: 1\nsurface: sidebar\nwidgets: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := execute(t, "--config", dir, "widgets", "validate")
	if err == nil || !strings.Contains(out+err.Error(), "broken.yml") {
		t.Fatalf("a page with another surface passed: %v\n%s", err, out)
	}
}
