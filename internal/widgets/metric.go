package widgets

import (
	"slices"
	"strings"
	"time"
)

// checkMetric checks the fields only the dashboard views take: how far back
// a view with a past looks, and which way of a number is the good one.
func checkMetric(v ViewRef, view View, at reporter) {
	if f, takes := view.Fields["window"]; takes && v.Window != "" {
		checkWindow(v.Window, f, at)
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
