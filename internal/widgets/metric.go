package widgets

import (
	"slices"
	"strings"
	"time"
)

// checkMetric checks the fields only the dashboard views take: how far back
// a view with a past looks, and which way of a number is the good one.
func checkMetric(v ViewRef, view View, output string, at reporter) {
	if _, takes := view.Fields["goal"]; takes && v.Goal != nil {
		checkGoal(v.Goal, output, at)
	}
	if f, takes := view.Fields["window"]; takes && v.Window != "" {
		checkWindow(v.Window, f, at)
	}
	if f, takes := view.Fields["slices"]; takes && v.Slices != nil {
		if n, ok := floatOf(v.Slices); !ok || n != float64(int(n)) || int(n) < intOf(f.Min) || int(n) > intOf(f.Max) {
			at("view.slices", "view.slices %v is outside %v to %v", v.Slices, f.Min, f.Max)
		}
	}
	if f, takes := view.Fields["good"]; takes && v.Good != "" && !slices.Contains(f.Values, v.Good) {
		at("view.good", "view.good %q is one of %s", v.Good, strings.Join(f.Values, ", "))
	}
}

// checkWindow reads a window as a duration inside the field's own limits.
// The app keeps a bounded history, so a window has an upper limit too.
func checkWindow(text string, f Field, at reporter) {
	low, _ := f.Min.(string)
	high, _ := f.Max.(string)
	d, err := time.ParseDuration(text)
	if err != nil {
		at("view.window", "view.window %s is not a duration such as %v", text, f.Default)
		return
	}
	least, _ := time.ParseDuration(low)
	most, _ := time.ParseDuration(high)
	if d < least || d > most {
		at("view.window", "view.window %s is outside %s to %s", text, low, high)
	}
}

// checkGoal reads what a progress view measures against: a number above 0,
// or a template that reads one out of the same JSON answer.
func checkGoal(goal any, output string, at reporter) {
	text, isText := goal.(string)
	switch {
	case isText && strings.Contains(text, "{{"):
		if output != ParseJSON {
			at("view.goal", "view.goal reads a field only when source.parse is json: write a number")
			return
		}
		for _, match := range template.FindAllStringSubmatch(text, -1) {
			if !jsonReference.MatchString(match[1]) {
				at("view.goal", "template %s in view.goal names json.<path>, like {{json.disk.used}}", match[0])
			}
		}
	case isText:
		at("view.goal", `view.goal %s is a number, or a template such as "{{json.total}}"`, text)
	default:
		if n, ok := floatOf(goal); !ok {
			at("view.goal", `view.goal %v is a number, or a template such as "{{json.total}}"`, goal)
		} else if n <= 0 {
			at("view.goal", "view.goal %v must be above 0", goal)
		}
	}
}
