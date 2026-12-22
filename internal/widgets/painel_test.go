package widgets

import (
	"strings"
	"testing"
)

func TestEveryPainelViewReadsItsFamilysFields(t *testing.T) {
	views := CurrentContract().Views
	for _, v := range painelViews {
		view, ok := views[v.name]
		if !ok {
			t.Fatalf("%s is not a view of the contract", v.name)
		}
		family := views[v.family]
		if strings.Join(view.Accepts, ",") != strings.Join(family.Accepts, ",") {
			t.Errorf("%s accepts %v, its family %s %v", v.name, view.Accepts, v.family, family.Accepts)
		}
		for key := range family.Fields {
			if _, ok := view.Fields[key]; !ok {
				t.Errorf("%s lacks %s.%s", v.name, v.family, key)
			}
		}
		if view.Grows {
			t.Errorf("%s grows", v.name)
		}
		if Family(v.name) != v.family {
			t.Errorf("Family(%s) = %s", v.name, Family(v.name))
		}
	}
	if Family(ViewTop) != ViewTop {
		t.Error("a view that is not PainelKit's is its own family")
	}
}

func TestAPainelViewChecksLikeItsFamily(t *testing.T) {
	body := strings.Replace(topWidget, `">= 1.9"`, `">= 1.10"`, 1)
	donut := strings.Replace(body, "kind: top,", "kind: painel.donut,", 1)
	if _, problems := Load(writeWidget(t, t.TempDir(), "processes", donut)); len(problems) != 0 {
		t.Fatal(problems)
	}
	missing := strings.Replace(donut, `value: "{{item.cpu}}", `, "", 1)
	wantOneProblem(t, missing, "a top view needs view.value")
}

func TestThePainelOnlyFieldsAreChecked(t *testing.T) {
	body := strings.Replace(topWidget, `">= 1.9"`, `">= 1.10"`, 1)
	lines := strings.Replace(body, "kind: top,", `kind: painel.lines, labels: "{{json.hours}}",`, 1)
	if _, problems := Load(writeWidget(t, t.TempDir(), "processes", lines)); len(problems) != 0 {
		t.Fatal(problems)
	}
	wantOneProblem(t, strings.Replace(lines, `"{{json.hours}}"`, `"hours"`, 1), "view.labels")
	wantOneProblem(t, strings.Replace(body, "kind: top,", `kind: painel.donut, labels: "{{json.hours}}",`, 1),
		"view.labels is not a field of the painel.donut view")

	grid := strings.Replace(gridWidget, `">= 1.9"`, `">= 1.10"`, 1)
	events := strings.Replace(grid, "kind: grid,", `kind: painel.event-list, detail: "{{item.note}}", time: "{{item.at}}",`, 1)
	if _, problems := Load(writeWidget(t, t.TempDir(), "services", events)); len(problems) != 0 {
		t.Fatal(problems)
	}
	wantOneProblem(t, strings.Replace(events, `"{{item.note}}"`, `"{{json.note}}"`, 1), "view.detail")
}

func TestAPainelViewRefusesEngine19(t *testing.T) {
	body := strings.Replace(topWidget, "kind: top,", "kind: painel.hbars,", 1)
	want := `a widget with the painel.hbars view needs requires.engine ">= 1.10": an app on engine 1.9 does not know it`
	_, problems := Load(writeWidget(t, t.TempDir(), "processes", body))
	if len(problems) != 1 || problems[0].Message != want {
		t.Fatalf("want %q, got %+v", want, problems)
	}
}
