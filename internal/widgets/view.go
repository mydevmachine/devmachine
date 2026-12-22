package widgets

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ViewRef is how a widget is drawn: a view, and the fields that view takes.
type ViewRef struct {
	Kind       string    `yaml:"kind" json:"kind"`
	Wrap       *bool     `yaml:"wrap,omitempty" json:"wrap,omitempty"`
	Tail       int       `yaml:"tail,omitempty" json:"tail,omitempty"`
	Unit       string    `yaml:"unit,omitempty" json:"unit,omitempty"`
	Format     string    `yaml:"format,omitempty" json:"format,omitempty"`
	HideZero   *bool     `yaml:"hide_zero,omitempty" json:"hide_zero,omitempty"`
	Value      string    `yaml:"value,omitempty" json:"value,omitempty"`
	Min        any       `yaml:"min,omitempty" json:"min,omitempty"`
	Max        any       `yaml:"max,omitempty" json:"max,omitempty"`
	Warn       any       `yaml:"warn,omitempty" json:"warn,omitempty"`
	Crit       any       `yaml:"crit,omitempty" json:"crit,omitempty"`
	OK         any       `yaml:"ok,omitempty" json:"ok,omitempty"`
	Zoom       any       `yaml:"zoom,omitempty" json:"zoom,omitempty"`
	Border     *bool     `yaml:"border,omitempty" json:"border,omitempty"`
	Icon       string    `yaml:"icon,omitempty" json:"icon,omitempty"`
	Label      string    `yaml:"label,omitempty" json:"label,omitempty"`
	Hold       *bool     `yaml:"hold,omitempty" json:"hold,omitempty"`
	IsOn       any       `yaml:"is_on,omitempty" json:"is_on,omitempty"`
	TurnOn     *Action   `yaml:"turn_on,omitempty" json:"turn_on,omitempty"`
	TurnOff    *Action   `yaml:"turn_off,omitempty" json:"turn_off,omitempty"`
	Step       any       `yaml:"step,omitempty" json:"step,omitempty"`
	Set        *Action   `yaml:"set,omitempty" json:"set,omitempty"`
	Buttons    []Button  `yaml:"buttons,omitempty" json:"buttons,omitempty"`
	Options    []Option  `yaml:"options,omitempty" json:"options,omitempty"`
	Columns    any       `yaml:"columns,omitempty" json:"columns,omitempty"`
	URL        string    `yaml:"url,omitempty" json:"url,omitempty"`
	Workspace  string    `yaml:"workspace,omitempty" json:"workspace,omitempty"`
	Session    string    `yaml:"session,omitempty" json:"session,omitempty"`
	Window     string    `yaml:"window,omitempty" json:"window,omitempty"`
	Good       string    `yaml:"good,omitempty" json:"good,omitempty"`
	Goal       any       `yaml:"goal,omitempty" json:"goal,omitempty"`
	Slices     any       `yaml:"slices,omitempty" json:"slices,omitempty"`
	Items      string    `yaml:"items,omitempty" json:"items,omitempty"`
	Name       string    `yaml:"name,omitempty" json:"name,omitempty"`
	State      string    `yaml:"state,omitempty" json:"state,omitempty"`
	Limit      any       `yaml:"limit,omitempty" json:"limit,omitempty"`
	Sort       string    `yaml:"sort,omitempty" json:"sort,omitempty"`
	Range      string    `yaml:"range,omitempty" json:"range,omitempty"`
	Date       string    `yaml:"date,omitempty" json:"date,omitempty"`
	Labels     string    `yaml:"labels,omitempty" json:"labels,omitempty"`
	Detail     string    `yaml:"detail,omitempty" json:"detail,omitempty"`
	Time       string    `yaml:"time,omitempty" json:"time,omitempty"`
	Pattern    string    `yaml:"pattern,omitempty" json:"pattern,omitempty"`
	IgnoreCase *bool     `yaml:"ignore_case,omitempty" json:"ignore_case,omitempty"`
	Item       *ListItem `yaml:"item,omitempty" json:"item,omitempty"`
}

// Action is one command a control view runs on a press. It takes what a
// command source takes to say what runs and where; it has no schedule, no
// script and no parse, because it runs when pressed and only whether it
// worked is shown.
type Action struct {
	Run     string   `yaml:"run,omitempty" json:"run,omitempty"`
	Args    []string `yaml:"args,omitempty" json:"args,omitempty"`
	Shell   bool     `yaml:"shell,omitempty" json:"shell,omitempty"`
	Target  Target   `yaml:"target,omitempty" json:"target,omitzero"`
	Timeout string   `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// Button is one button of a buttons view: an Action, and how its tile looks.
type Button struct {
	Label  string `yaml:"label,omitempty" json:"label,omitempty"`
	Icon   string `yaml:"icon,omitempty" json:"icon,omitempty"`
	Hold   *bool  `yaml:"hold,omitempty" json:"hold,omitempty"`
	Action `yaml:",inline"`
}

// Option is one option of a select view: an Action, its words, and what the
// state command prints while this option is the current one (its label when
// Value is not set).
type Option struct {
	Label  string `yaml:"label,omitempty" json:"label,omitempty"`
	Value  any    `yaml:"value,omitempty" json:"value,omitempty"`
	Action `yaml:",inline"`
}

// reads is what the state has to say for this option to be the current one.
func (o Option) reads() string {
	if o.Value != nil {
		return strings.ToLower(strings.TrimSpace(fmt.Sprint(o.Value)))
	}
	return strings.ToLower(strings.TrimSpace(o.Label))
}

// namedAction is one of a view's commands with the name a problem calls it.
type namedAction struct {
	label  string
	action *Action
}

// actions lists every command a press on the view can run, beside its
// source. The app's approval of the widget covers all of them.
func (v ViewRef) actions() []namedAction {
	var all []namedAction
	if v.TurnOn != nil {
		all = append(all, namedAction{"view.turn_on", v.TurnOn})
	}
	if v.TurnOff != nil {
		all = append(all, namedAction{"view.turn_off", v.TurnOff})
	}
	if v.Set != nil {
		all = append(all, namedAction{"view.set", v.Set})
	}
	for i := range v.Buttons {
		all = append(all, namedAction{fmt.Sprintf("view.buttons[%d]", i), &v.Buttons[i].Action})
	}
	for i := range v.Options {
		all = append(all, namedAction{fmt.Sprintf("view.options[%d]", i), &v.Options[i].Action})
	}
	return all
}

// ListItem is how a list view draws each item of its source.
type ListItem struct {
	Title    string `yaml:"title,omitempty" json:"title,omitempty"`
	Subtitle string `yaml:"subtitle,omitempty" json:"subtitle,omitempty"`
	Status   string `yaml:"status,omitempty" json:"status,omitempty"`
	Link     string `yaml:"link,omitempty" json:"link,omitempty"`
}

var (
	jsonReference = regexp.MustCompile(`^json(\.[A-Za-z0-9_-]+)+$`)
	sizeRule      = regexp.MustCompile(`^[<>]`)
	statusRule    = regexp.MustCompile(`^(?:(?:<=|>=|<|>|==|!=)\s*-?\d+(?:\.\d+)?|(?:==|!=)\s*"[^"]*")$`)
)

func checkView(v ViewRef, node *yaml.Node, s Source, scope sourceScope, c Contract, at reporter) {
	view, ok := c.Views[v.Kind]
	switch {
	case v.Kind == "":
		at("view", "every widget needs view.kind")
		return
	case !ok:
		at("view.kind", "view.kind %q is not a view engine %s knows: %s", v.Kind, Engine, strings.Join(viewNames(c), ", "))
		return
	}
	for _, key := range mappingKeys(node) {
		if _, ok := view.Fields[key]; !ok && key != "kind" {
			at("view."+key, "view.%s is not a field of the %s view: %s", key, v.Kind, fieldList(view.Fields))
		}
	}
	output, known := sourceOutput(s, scope, c)
	if !known {
		return
	}
	if !accepts(view, s.Kind, output) {
		if s.Kind == SourceProvider && !IsPackageProvider(s.Name) {
			at("view.kind", "view.kind %q draws %s, not %s", v.Kind, strings.Join(view.Accepts, ", "), s.Name)
			return
		}
		gives := output
		if gives == "" {
			gives = "a screen"
		}
		at("view.kind", "view.kind %q takes %s, and this %s source gives %s", v.Kind, strings.Join(view.Accepts, ", "), s.Kind, gives)
		return
	}
	checkViewFields(v, node, view, s, output, scope, c, at)
}

func checkViewFields(v ViewRef, node *yaml.Node, view View, s Source, output string, scope sourceScope, c Contract, at reporter) {
	itemNode := field(node, "item")
	// A top view's and a heatmap's value is read once per item, so
	// checkMetric checks it.
	if _, takesValue := view.Fields["value"]; takesValue && Family(v.Kind) != ViewTop && Family(v.Kind) != ViewHeatmap {
		switch {
		case output == ParseJSON && v.Value == "":
			at("view", `view.value picks what to show out of the JSON: write it like "{{json.used}}"`)
		case output != ParseJSON && v.Value != "":
			at("view.value", "view.value only applies when source.parse is json")
		case v.Value != "":
			checkJSONTemplate(v.Value, at)
		}
	}

	numbers := map[string]any{"min": v.Min, "max": v.Max, "warn": v.Warn, "crit": v.Crit, "zoom": v.Zoom, "step": v.Step}
	for _, name := range sortedKeys(numbers) {
		if f, takes := view.Fields[name]; takes && f.Type == FieldNumber && numbers[name] != nil {
			checkNumber(name, numbers[name], f, at)
		}
	}
	if Family(v.Kind) == "gauge" {
		low, lowOK := floatOf(orAny(v.Min, view.Fields["min"].Default))
		high, highOK := floatOf(orAny(v.Max, view.Fields["max"].Default))
		if lowOK && highOK && low >= high {
			at("view.max", "view.max %v must be above view.min %v", high, low)
		}
	}
	if f, takes := view.Fields["tail"]; takes && v.Tail != 0 && (v.Tail < intOf(f.Min) || v.Tail > intOf(f.Max)) {
		at("view.tail", "view.tail %d is outside %v to %v lines", v.Tail, f.Min, f.Max)
	}
	if f, takes := view.Fields["format"]; takes && v.Format != "" && !slices.Contains(f.Values, v.Format) {
		at("view.format", "view.format %q: the %s view takes %s", v.Format, v.Kind, strings.Join(f.Values, ", "))
	}

	rules := map[string]any{"ok": v.OK, "warn": v.Warn, "is_on": v.IsOn}
	for _, name := range sortedKeys(rules) {
		f, takes := view.Fields[name]
		if !takes || f.Type != FieldRule || rules[name] == nil {
			continue
		}
		text, isText := rules[name].(string)
		text = strings.TrimSpace(text)
		switch {
		case !isText || !statusRule.MatchString(text):
			at("view."+name, `view.%s %v is not a rule: write it like "< 300" or '== "ok"'`, name, rules[name])
		case output == ParseText && sizeRule.MatchString(text):
			at("view."+name, "view.%s %q compares by size, and this %s source gives text: use == or !=", name, text, s.Kind)
		}
	}

	if v.Kind == "web" && s.Parse != "" {
		at("source.parse", "the web view loads the page itself: remove source.parse")
	}

	checkMetric(v, view, output, scope, at)

	if Family(v.Kind) == ViewButton {
		checkButton(s, at)
	}
	if v.Kind == ViewLauncher {
		checkLauncher(v, at)
	}
	if v.Kind == ViewButtons {
		checkButtons(v, node, view, scope, c, at)
	}
	if v.Kind == ViewLog && v.Pattern != "" {
		checkPattern(v.Pattern, at)
	}
	if v.Kind == ViewSelect {
		checkOptions(v, node, view, scope, c, at)
	}
	if v.Kind == ViewSlider {
		checkSlider(v, view, at)
		checkAction(v.Set, field(node, "set"), "view.set", v.Kind, view.Fields["set"], scope, c, at)
	}
	if Family(v.Kind) == ViewToggle {
		checkAction(v.TurnOn, field(node, "turn_on"), "view.turn_on", v.Kind, view.Fields["turn_on"], scope, c, at)
		checkAction(v.TurnOff, field(node, "turn_off"), "view.turn_off", v.Kind, view.Fields["turn_off"], scope, c, at)
	}

	item, takesItem := view.Fields["item"]
	if !takesItem {
		return
	}
	for _, key := range mappingKeys(itemNode) {
		if _, ok := item.Fields[key]; !ok {
			at("view.item", "view.item.%s is not a field of a list item: it takes %s", key, strings.Join(sortedKeys(item.Fields), ", "))
		}
	}
	if v.Item == nil {
		return
	}
	for _, f := range []struct{ name, value string }{
		{"title", v.Item.Title}, {"subtitle", v.Item.Subtitle}, {"status", v.Item.Status}, {"link", v.Item.Link},
	} {
		checkItemTemplates(f.value, "view.item."+f.name, output, scope, at)
	}
}

// checkAction checks one command a press runs with the rules of a command
// source, and names it by its own place in the view: view.turn_on.run, not
// source.run.
func checkAction(a *Action, node *yaml.Node, label, view string, spec Field, scope sourceScope, c Contract, at reporter) {
	if a == nil {
		at("view", "a %s view needs %s: the command a press runs, such as {run: say, args: [hello]}", view, label)
		return
	}
	for _, key := range mappingKeys(node) {
		if _, ok := spec.Fields[key]; !ok {
			at(label, "%s.%s is not a field of what a press runs: it takes %s", label, key, strings.Join(sortedKeys(spec.Fields), ", "))
		}
	}
	if strings.TrimSpace(a.Run) == "" {
		at(label, "%s needs run: the program or shell line it runs", label)
		return
	}
	renamed := func(_, format string, args ...any) {
		at(label, "%s", strings.ReplaceAll(fmt.Sprintf(format, args...), "source.", label+"."))
	}
	checkCommand(Source{
		Kind: SourceCommand, Run: a.Run, Args: a.Args, Shell: a.Shell, Target: a.Target, Timeout: a.Timeout, Every: EveryManual,
	}, scope, c.Sources[SourceCommand], renamed)
}

// checkPattern reads a log view's pattern as a regular expression. The app
// reads it with another engine, so the page says to keep to what both read.
func checkPattern(pattern string, at reporter) {
	if len([]rune(pattern)) > LogPatternMax {
		at("view.pattern", "view.pattern is %d characters long, and a pattern holds at most %d", len([]rune(pattern)), LogPatternMax)
		return
	}
	if _, err := regexp.Compile(pattern); err != nil {
		at("view.pattern", "view.pattern %q is not a regular expression: %s", pattern, strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
}

// checkOptions checks a select: how many options it has, each one's label
// and command, and that no two of them read the same state.
func checkOptions(v ViewRef, node *yaml.Node, view View, scope sourceScope, c Contract, at reporter) {
	spec := view.Fields["options"]
	least, most := intOf(spec.Min), intOf(spec.Max)
	list := field(node, "options")
	switch {
	case len(v.Options) == 0:
		at("view", "a select view needs view.options: a list such as [{label: Low, run: fan, args: [low]}, {label: High, run: fan, args: [high]}]")
		return
	case len(v.Options) < least:
		at("view.options", "view.options has %d option, and a select needs at least %d: one option is a button", len(v.Options), least)
		return
	case len(v.Options) > most:
		at("view.options", "view.options has %d options, and a select holds at most %d", len(v.Options), most)
		return
	}
	command := map[string]Field{}
	for name, f := range spec.Fields {
		if name != "label" && name != "value" {
			command[name] = f
		}
	}
	seen := map[string]int{}
	for i := range v.Options {
		label := fmt.Sprintf("view.options[%d]", i)
		var item *yaml.Node
		if list != nil && list.Kind == yaml.SequenceNode && i < len(list.Content) {
			item = list.Content[i]
		}
		unknown := false
		for _, key := range mappingKeys(item) {
			if _, ok := spec.Fields[key]; !ok {
				at("view.options", "%s.%s is not a field of an option: it takes %s", label, key, strings.Join(sortedKeys(spec.Fields), ", "))
				unknown = true
			}
		}
		_, isList := v.Options[i].Value.([]any)
		_, isMap := v.Options[i].Value.(map[string]any)
		switch {
		case unknown:
		case strings.TrimSpace(v.Options[i].Label) == "":
			at("view.options", "%s needs label: the words of the option", label)
		case isList || isMap:
			at("view.options", "%s.value must be text or a number: what the state reads while this option is the current one", label)
		default:
			if first, twice := seen[v.Options[i].reads()]; twice {
				at("view.options", "%s reads the same state as view.options[%d] (%q): give one of them its own value", label, first, v.Options[i].reads())
			}
			seen[v.Options[i].reads()] = i
			checkAction(&v.Options[i].Action, nil, label, v.Kind, Field{Fields: command}, scope, c, func(_, format string, args ...any) {
				at("view.options", format, args...)
			})
		}
	}
}

// checkSlider checks the range a slider moves in. The app's approval of the
// widget covers this range, and a value outside it never reaches the command.
func checkSlider(v ViewRef, view View, at reporter) {
	low, lowOK := floatOf(orAny(v.Min, view.Fields["min"].Default))
	high, highOK := floatOf(orAny(v.Max, view.Fields["max"].Default))
	step, stepOK := floatOf(orAny(v.Step, view.Fields["step"].Default))
	if !lowOK || !highOK || !stepOK {
		return
	}
	switch {
	case low >= high:
		at("view.max", "view.max %v must be above view.min %v", high, low)
	case step <= 0:
		at("view.step", "view.step %v must be above 0", step)
	case step > high-low:
		at("view.step", "view.step %v is wider than the range %v to %v", step, low, high)
	}
}

// checkButtons checks a grid: how many buttons it has, and each one's label
// and command.
func checkButtons(v ViewRef, node *yaml.Node, view View, scope sourceScope, c Contract, at reporter) {
	spec := view.Fields["buttons"]
	most := intOf(spec.Max)
	list := field(node, "buttons")
	switch {
	case len(v.Buttons) == 0:
		at("view", "a buttons view needs view.buttons: a list such as [{label: Hello, run: say, args: [hello]}]")
		return
	case len(v.Buttons) > most:
		at("view.buttons", "view.buttons has %d buttons, and a grid holds at most %d", len(v.Buttons), most)
		return
	}
	command := map[string]Field{}
	for name, f := range spec.Fields {
		if name != "label" && name != "icon" && name != "hold" {
			command[name] = f
		}
	}
	for i := range v.Buttons {
		label := fmt.Sprintf("view.buttons[%d]", i)
		var item *yaml.Node
		if list != nil && list.Kind == yaml.SequenceNode && i < len(list.Content) {
			item = list.Content[i]
		}
		unknown := false
		for _, key := range mappingKeys(item) {
			if _, ok := spec.Fields[key]; !ok {
				at("view.buttons", "%s.%s is not a field of a button: it takes %s", label, key, strings.Join(sortedKeys(spec.Fields), ", "))
				unknown = true
			}
		}
		switch {
		case unknown:
		case strings.TrimSpace(v.Buttons[i].Label) == "":
			at("view.buttons", "%s needs label: the words on the button", label)
		default:
			checkAction(&v.Buttons[i].Action, nil, label, v.Kind, Field{Fields: command}, scope, c, func(_, format string, args ...any) {
				at("view.buttons", format, args...)
			})
		}
	}
	if v.Columns != nil {
		f := view.Fields["columns"]
		if n, ok := floatOf(v.Columns); !ok || n != float64(int(n)) || int(n) < intOf(f.Min) || int(n) > intOf(f.Max) {
			at("view.columns", "view.columns %v is outside %v to %v", v.Columns, f.Min, f.Max)
		}
	}
}

// checkLauncher checks what a launcher opens: one thing, named outright,
// and for an address a web page only. A launcher runs nothing.
func checkLauncher(v ViewRef, at reporter) {
	address, workspace, session := strings.TrimSpace(v.URL), strings.TrimSpace(v.Workspace), strings.TrimSpace(v.Session)
	for _, f := range []struct{ name, value string }{{"url", address}, {"workspace", workspace}, {"session", session}} {
		if template.MatchString(f.value) {
			at("view."+f.name, "view.%s cannot hold a template: it names one thing to open", f.name)
			return
		}
	}
	switch {
	case address != "" && (workspace != "" || session != ""):
		at("view.url", "view.url opens a web page, so the launcher takes no workspace or session beside it")
	case address != "":
		parsed, err := url.Parse(address)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			at("view.url", "view.url %q starts with http:// or https://", address)
		}
	case workspace == "" && session == "":
		at("view", "a launcher view needs something to open: view.url, view.workspace, or view.session (with view.workspace, or alone for a session on this Mac)")
	}
}

// checkButton says why a source cannot sit under a button: a button runs
// its command on a press, so the command never runs by itself.
func checkButton(s Source, at reporter) {
	switch {
	case s.Mode == ModeStream:
		at("source.mode", "a button runs its command when it is pressed, and a stream runs all the time: remove source.mode")
	case s.Every != "" && s.Every != EveryManual:
		at("source.every", "a button runs its command when it is pressed: write source.every: manual")
	}
}

func checkNumber(name string, value any, f Field, at reporter) {
	n, isNumber := floatOf(value)
	low, hasLow := floatOf(f.Min)
	high, hasHigh := floatOf(f.Max)
	switch {
	case !isNumber:
		at("view."+name, "view.%s is %v, and it has to be a number", name, value)
	case hasLow && n < low:
		at("view."+name, "view.%s %v is below %v", name, value, f.Min)
	case hasHigh && n > high:
		at("view."+name, "view.%s %v is above %v", name, value, f.Max)
	}
}

func checkJSONTemplate(value string, at reporter) {
	matches := template.FindAllStringSubmatch(value, -1)
	if len(matches) == 0 {
		at("view.value", `view.value %q names no field: write it like "{{json.used}}"`, value)
	}
	for _, match := range matches {
		if !jsonReference.MatchString(match[1]) {
			at("view.value", "template %s in view.value names json.<path>, like {{json.disk.used}}", match[0])
		}
	}
}

func checkItemTemplates(value, label, output string, scope sourceScope, at reporter) {
	for _, match := range template.FindAllStringSubmatch(value, -1) {
		switch ref := match[1]; {
		case ref == "item":
		case listReference.MatchString(ref):
			if output != ParseJSON {
				at("view.item", "template %s in %s reads a field, and only JSON items have fields: use {{item}}", match[0], label)
			}
		default:
			checkTemplates(match[0], label, "view.item", scope, at)
		}
	}
}

func fieldList(fields map[string]Field) string {
	if len(fields) == 0 {
		return "it takes only kind"
	}
	return "it takes kind, " + strings.Join(sortedKeys(fields), ", ")
}

func orAny(value, fallback any) any {
	if value == nil {
		return fallback
	}
	return value
}
