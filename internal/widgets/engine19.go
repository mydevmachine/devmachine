package widgets

import "slices"

// engine19Views are the view kinds engine 1.9 added.
var engine19Views = []string{
	"button", "toggle", "buttons", "launcher", "slider", "select",
	"stat", "progress", "uptime", "grid", "top", "timeseries", "heatmap", "log",
	"app.agent-approvals", "app.agent-sessions", "app.agent-usage-summary",
	"app.scheduled-tasks", "app.quick-prompt", "app.pull-request-checks",
}

// needsControlViewEngine names what in w an app on engine 1.8 does not know,
// when the widget's requires.engine still lets that app try. It returns ""
// when nothing does.
func needsControlViewEngine(w Widget) string {
	constraint, err := parseEngineConstraint(w.Requires.Engine)
	if err != nil || !constraint.allows(LastEngineWithoutControlViews) {
		return ""
	}
	switch {
	case slices.Contains(engine19Views, w.View.Kind):
		return "the " + w.View.Kind + " view"
	case w.Source.Kind == SourceNone:
		return "source kind none"
	case w.View.Border != nil:
		return "view.border"
	}
	return ""
}
