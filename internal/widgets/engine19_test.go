package widgets

import (
	"strings"
	"testing"
)

func TestEveryViewAddedInEngine19IsInTheContract(t *testing.T) {
	views := CurrentContract().Views
	for _, kind := range engine19Views {
		if _, ok := views[kind]; !ok {
			t.Errorf("%s is not a view of the contract", kind)
		}
	}
}

func TestWhatEngine19AddedRefusesEngine18(t *testing.T) {
	web := `format: 1
name: page
summary: A page.
requires: {engine: ">= 1.9"}
fits: [canvas]
source: {kind: url, url: "https://example.com", every: 60s}
view: {kind: web, border: false}
sizes: [medium]
default_size: medium
`
	cases := []struct{ name, folder, body, what string }{
		{"a view", "fan", selectWidget, "the select view"},
		{"border on web", "page", web, "view.border"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			older := strings.Replace(tc.body, `">= 1.9"`, `">= 1.8"`, 1)
			want := `a widget with ` + tc.what + ` needs requires.engine ">= 1.9": an app on engine 1.8 does not know it`
			_, problems := Load(writeWidget(t, t.TempDir(), tc.folder, older))
			if len(problems) != 1 || problems[0].Message != want || problems[0].Path == "" {
				t.Fatalf("want %q, got %+v", want, problems)
			}
			if _, problems := Load(writeWidget(t, t.TempDir(), tc.folder, tc.body)); len(problems) != 0 {
				t.Fatalf("with >= 1.9: %+v", problems)
			}
		})
	}
}

func TestAViewEngine18KnowsStillTakesAnyEngine(t *testing.T) {
	if _, problems := Load(writeWidget(t, t.TempDir(), "usage", usageWidget)); len(problems) != 0 {
		t.Fatal(problems)
	}
}
