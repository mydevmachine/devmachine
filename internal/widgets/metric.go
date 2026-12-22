package widgets

import (
	"slices"
	"strings"
	"time"
)

// checkMetric checks the fields only the dashboard views take: how far back
// a view with a past looks, and which way of a number is the good one.
func checkMetric(v ViewRef, view View, output string, scope sourceScope, at reporter) {
	if _, takes := view.Fields["items"]; takes && v.Items != "" {
		checkItems(v.Items, output, at)
	}
	if _, takes := view.Fields["labels"]; takes && v.Labels != "" {
		checkItems(v.Labels, output, func(_ string, format string, args ...any) {
			at("view.labels", strings.ReplaceAll(strings.ReplaceAll(format, "view.items", "view.labels"), "the list", "a list"), args...)
		})
	}
	for _, f := range []struct{ key, value string }{
		{"name", v.Name}, {"state", v.State}, {"date", v.Date}, {"detail", v.Detail}, {"time", v.Time},
	} {
		if spec, takes := view.Fields[f.key]; takes && spec.Type == FieldTemplate {
			checkItemField(f.key, f.value, scope, at)
		}
	}
	if _, takes := view.Fields["goal"]; takes && v.Goal != nil {
		checkGoal(v.Goal, output, at)
	}
	if f, takes := view.Fields["window"]; takes && v.Window != "" {
		checkWindow(v.Window, f, at)
	}
	if Family(v.Kind) == ViewTop {
		if strings.TrimSpace(v.Value) == "" {
			at("view", `a top view needs view.value: the number of each item, such as "{{item.cpu}}"`)
		} else {
			checkItemField("value", v.Value, scope, at)
		}
	}
	if Family(v.Kind) == ViewHeatmap {
		checkItemField("value", v.Value, scope, at)
	}
	if f, takes := view.Fields["limit"]; takes && v.Limit != nil {
		if n, ok := floatOf(v.Limit); !ok || n != float64(int(n)) || int(n) < intOf(f.Min) || int(n) > intOf(f.Max) {
			at("view.limit", "view.limit %v is outside %v to %v", v.Limit, f.Min, f.Max)
		}
	}
	if f, takes := view.Fields["sort"]; takes && v.Sort != "" && !slices.Contains(f.Values, v.Sort) {
		at("view.sort", "view.sort %q is one of %s", v.Sort, strings.Join(f.Values, ", "))
	}
	if f, takes := view.Fields["slices"]; takes && v.Slices != nil {
		if n, ok := floatOf(v.Slices); !ok || n != float64(int(n)) || int(n) < intOf(f.Min) || int(n) > intOf(f.Max) {
			at("view.slices", "view.slices %v is outside %v to %v", v.Slices, f.Min, f.Max)
		}
	}
	if f, takes := view.Fields["range"]; takes && v.Range != "" && !slices.Contains(f.Values, v.Range) {
		at("view.range", "view.range %q is one of %s", v.Range, strings.Join(f.Values, ", "))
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

// checkItems reads where a view finds its array: one template naming a
// field of the JSON answer.
func checkItems(items, output string, at reporter) {
	if output != ParseJSON {
		at("view.items", "view.items only applies when source.parse is json")
		return
	}
	match := template.FindStringSubmatch(strings.TrimSpace(items))
	if match == nil || match[0] != strings.TrimSpace(items) || !jsonReference.MatchString(match[1]) {
		at("view.items", `view.items %q names the list as one template, like "{{json.services}}"`, items)
	}
}

// checkItemField checks a template filled once per item, such as
// "{{item.name}}": it has to read the item, and any other template in it
// follows the rules of the widget's scope.
func checkItemField(key, value string, scope sourceScope, at reporter) {
	if strings.TrimSpace(value) == "" {
		return
	}
	label := "view." + key
	reads, refused := false, false
	for _, match := range template.FindAllStringSubmatch(value, -1) {
		if listReference.MatchString(match[1]) {
			reads = true
			continue
		}
		checkTemplates(match[0], label, label, scope, func(field, format string, args ...any) {
			refused = true
			at(field, format, args...)
		})
	}
	if !reads && !refused {
		at(label, `%s %q reads each item: write it like "{{item.%s}}"`, label, value, key)
	}
}
