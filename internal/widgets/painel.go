package widgets

import "slices"

// The PainelKit views engine 1.10 added. Each reads its data like an older
// view, its family: the same fields, the same source and the same history,
// so a board switches a widget between them by changing view.kind only. A
// few take a field of their own.
type painelView struct {
	name   string
	family string
	extras map[string]Field
}

var painelViews = []painelView{
	{"painel.delta-card", ViewStat, map[string]Field{"icon": {Type: FieldString}}},
	{"painel.metric-card", ViewStat, map[string]Field{"icon": {Type: FieldString}}},
	{"painel.status-spark", ViewStat, nil},
	{"painel.area-trend", ViewTimeseries, nil},
	{"painel.range-trend", ViewTimeseries, nil},
	{"painel.bar-series", ViewTimeseries, nil},
	{"painel.band", ViewTimeseries, nil},
	{"painel.brush", ViewTimeseries, nil},
	{"painel.curve", ViewTimeseries, nil},
	{"painel.ring", ViewProgress, nil},
	{"painel.ring-stats", ViewProgress, nil},
	{"painel.meter", ViewProgress, nil},
	{"painel.arc-gauge", "gauge", nil},
	{"painel.hbars", ViewTop, nil},
	{"painel.donut", ViewTop, nil},
	{"painel.rings", ViewTop, nil},
	{"painel.breakdown", ViewTop, nil},
	{"painel.numeric-table", ViewTop, nil},
	{"painel.lines", ViewTop, map[string]Field{"labels": {Type: FieldTemplate}}},
	{"painel.stream", ViewTop, map[string]Field{"labels": {Type: FieldTemplate}}},
	{"painel.columns", ViewTop, map[string]Field{"labels": {Type: FieldTemplate}}},
	{"painel.spark-table", ViewTop, nil},
	{"painel.status-header", ViewGrid, nil},
	{"painel.event-list", ViewGrid, map[string]Field{"detail": {Type: FieldTemplate}, "time": {Type: FieldTemplate}}},
	{"painel.pipeline-list", ViewGrid, map[string]Field{"detail": {Type: FieldTemplate}, "time": {Type: FieldTemplate}}},
	{"painel.uptime-row", ViewUptime, nil},
	{"painel.provider-card", ViewUptime, map[string]Field{"icon": {Type: FieldString}}},
	{"painel.timeline-strip", ViewUptime, nil},
	{"painel.day-columns", ViewHeatmap, nil},
	{"painel.action-tile", ViewButton, nil},
	{"painel.toggle-tile", ViewToggle, nil},
}

// Family is the older view a view reads its data like: a PainelKit view's
// family, and every other view itself.
func Family(kind string) string {
	for _, v := range painelViews {
		if v.name == kind {
			return v.family
		}
	}
	return kind
}

// addPainelViews adds the PainelKit views to views: each is its family's
// view with its own fields added. None grows: each draws in its frame.
func addPainelViews(views map[string]View) map[string]View {
	for _, v := range painelViews {
		family, ok := views[v.family]
		if !ok {
			continue
		}
		fields := make(map[string]Field, len(family.Fields)+len(v.extras))
		for key, f := range family.Fields {
			fields[key] = f
		}
		for key, f := range v.extras {
			fields[key] = f
		}
		views[v.name] = View{Accepts: slices.Clone(family.Accepts), Fields: fields, Layouts: slices.Clone(family.Layouts)}
	}
	return views
}

// needsPainelViewEngine names the PainelKit view in w an app on engine 1.9
// does not know, when the widget's requires.engine still lets that app
// try. It returns "" when nothing does.
func needsPainelViewEngine(w Widget) string {
	constraint, err := parseEngineConstraint(w.Requires.Engine)
	if err != nil || !constraint.allows(LastEngineWithoutPainelViews) {
		return ""
	}
	if Family(w.View.Kind) != w.View.Kind {
		return "the " + w.View.Kind + " view"
	}
	return ""
}
