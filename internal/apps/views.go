package apps

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// KindViews is a screen the app draws itself from a closed set of parts:
// tabs, lists, detail panels, forms and the actions between them.
const KindViews = "views"

// The parts a tab can be.
const (
	ViewList   = "list"
	ViewDetail = "detail"
)

// InputTypes are the fields a form can hold. `required` is the only rule
// the app checks; every other rule is the command's, which answers with
// errors by field.
var InputTypes = []string{"text", "secret", "select", "multi-select", "toggle", "url", "textarea"}

// Tones are the colours a badge can take, by what they mean.
var Tones = []string{"neutral", "ok", "warn", "bad", "info"}

// ActionStyles are how an action's button is drawn.
var ActionStyles = []string{"plain", "primary", "destructive"}

// The floors and the defaults of the times a screen names.
const (
	ViewEveryFloor      = 5 * time.Second
	ViewAwaitEvery      = 3 * time.Second
	ViewAwaitTimeout    = 5 * time.Minute
	ViewAwaitTimeoutMax = 30 * time.Minute
)

// Views is what `screen` holds when its kind is views.
type Views struct {
	Kind string `yaml:"kind" json:"-"`
	// Sources are the commands the screen reads, by name. Each prints JSON.
	Sources map[string]ViewSource `yaml:"sources" json:"sources"`
	Tabs    []ViewTab             `yaml:"tabs" json:"tabs"`
	// Details and Forms are what an action's `open` names.
	Details map[string]ViewDetailPanel `yaml:"details" json:"details"`
	Forms   map[string]ViewForm        `yaml:"forms" json:"forms"`
}

// ViewSource is one command that prints JSON: a list of items, or one item.
type ViewSource struct {
	// Run is the command and its arguments, as words. In a package it is a
	// command of the package's entrypoint, run where the package is; in one
	// of your own apps it is a program on this computer. No shell reads it.
	Run string `yaml:"run" json:"run"`
	// Items is the key that holds the list when the JSON is an object.
	Items string `yaml:"items" json:"items,omitempty"`
	// Every reads it again on that interval while it is on screen.
	Every string `yaml:"every" json:"every,omitempty"`
}

// ViewTab is one tab: a list of a source's items, or the fields of one item.
type ViewTab struct {
	ID      string       `yaml:"id" json:"id"`
	Title   string       `yaml:"title" json:"title"`
	Badge   *ViewCount   `yaml:"badge" json:"badge,omitempty"`
	View    string       `yaml:"view" json:"view"`
	Source  string       `yaml:"source" json:"source"`
	Search  bool         `yaml:"search" json:"search,omitempty"`
	Filters []ViewFilter `yaml:"filters" json:"filters,omitempty"`
	// PageSize makes the list ask its source for a page at a time: the
	// source's command takes {list.page} and {list.limit}, or {list.cursor}.
	PageSize int `yaml:"page_size" json:"page_size,omitempty"`
	// Group is the field whose value puts a row under a heading.
	Group string   `yaml:"group" json:"group,omitempty"`
	Row   *ViewRow `yaml:"row" json:"row,omitempty"`
	// Open is the detail panel a press on a row opens.
	Open    string      `yaml:"open" json:"open,omitempty"`
	Empty   *ViewEmpty  `yaml:"empty" json:"empty,omitempty"`
	Fields  []ViewLine  `yaml:"fields" json:"fields,omitempty"`
	Actions ViewActions `yaml:"actions" json:"actions"`
}

// ViewCount is the number on a tab: how many items a source has, or how
// many of them pass `when`. Zero draws nothing.
type ViewCount struct {
	Source string `yaml:"source" json:"source"`
	When   string `yaml:"when" json:"when,omitempty"`
}

// ViewFilter narrows a list to the rows whose field has the chosen value.
// A value is compared as text, so a boolean field is "true" or "false".
type ViewFilter struct {
	// Field is the field compared with the chosen option's value. It is
	// left out when every option carries a `when` of its own.
	Field string `yaml:"field" json:"field,omitempty"`
	Title string `yaml:"title" json:"title,omitempty"`
	// Style is menu, or segmented for a row of buttons.
	Style   string       `yaml:"style" json:"style,omitempty"`
	Options []ViewOption `yaml:"options" json:"options"`
	// Default is the value chosen when the list opens; left out, every row
	// shows.
	Default string `yaml:"default" json:"default,omitempty"`
}

// ViewRow is how one item is drawn in a list.
type ViewRow struct {
	Title  string      `yaml:"title" json:"title"`
	Detail string      `yaml:"detail" json:"detail,omitempty"`
	Icon   string      `yaml:"icon" json:"icon,omitempty"`
	Badges []ViewBadge `yaml:"badges" json:"badges,omitempty"`
}

// ViewBadge is a small label on a row. Written as text alone, it is neutral.
type ViewBadge struct {
	Text string `yaml:"text" json:"text"`
	// Tones gives the badge a tone by what its text is.
	Tones map[string]string `yaml:"tones" json:"tones,omitempty"`
	When  string            `yaml:"when" json:"when,omitempty"`
}

// UnmarshalYAML reads a badge written as text alone.
func (b *ViewBadge) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		b.Text = node.Value
		return nil
	}
	type plain ViewBadge
	return node.Decode((*plain)(b))
}

// ViewEmpty is what a list says when it has no item.
type ViewEmpty struct {
	Title  string `yaml:"title" json:"title"`
	Detail string `yaml:"detail" json:"detail,omitempty"`
}

// ViewActions are a list's buttons: one at the top right, and each row's.
type ViewActions struct {
	Primary *ViewAction  `yaml:"primary" json:"primary,omitempty"`
	Row     []ViewAction `yaml:"row" json:"row,omitempty"`
}

// ViewLine is one labelled value of an item.
type ViewLine struct {
	Title string `yaml:"title" json:"title"`
	Value string `yaml:"value" json:"value"`
	Copy  bool   `yaml:"copy" json:"copy,omitempty"`
	// Secret draws the value hidden until it is asked for.
	Secret bool   `yaml:"secret" json:"secret,omitempty"`
	When   string `yaml:"when" json:"when,omitempty"`
}

// ViewDetailPanel is the panel for one item: the row it was opened on, or
// what its own source prints for that row.
type ViewDetailPanel struct {
	Title   string        `yaml:"title" json:"title"`
	Source  string        `yaml:"source" json:"source,omitempty"`
	Fields  []ViewLine    `yaml:"fields" json:"fields"`
	Lists   []ViewSublist `yaml:"lists" json:"lists,omitempty"`
	Actions []ViewAction  `yaml:"actions" json:"actions,omitempty"`
}

// ViewSublist is a short list inside a detail panel: what a source prints
// for the panel's item, such as the keys of a group. Its rows are read, not
// pressed.
type ViewSublist struct {
	Title  string     `yaml:"title" json:"title"`
	Source string     `yaml:"source" json:"source"`
	Row    ViewRow    `yaml:"row" json:"row"`
	Empty  *ViewEmpty `yaml:"empty" json:"empty,omitempty"`
}

// ViewForm is a form of one or more steps, and the command it ends with.
type ViewForm struct {
	Title  string     `yaml:"title" json:"title"`
	Steps  []ViewStep `yaml:"steps" json:"steps"`
	Submit ViewAction `yaml:"submit" json:"submit"`
}

// ViewStep is one page of a form: a pick from a source, fields, or a note
// to read. The fields are written here, or come from a source that prints
// them. A step whose `when` does not hold is skipped.
type ViewStep struct {
	Title      string      `yaml:"title" json:"title,omitempty"`
	When       string      `yaml:"when" json:"when,omitempty"`
	Pick       *ViewPick   `yaml:"pick" json:"pick,omitempty"`
	Fields     []ViewInput `yaml:"fields" json:"fields,omitempty"`
	FieldsFrom string      `yaml:"fields_from" json:"fields_from,omitempty"`
	Note       string      `yaml:"note" json:"note,omitempty"`
	// Source is read when a note's step opens: the one object it prints is
	// what the note's {step.field} are filled from.
	Source string `yaml:"source" json:"source,omitempty"`
}

// ViewPick is a step that chooses one item of a source.
type ViewPick struct {
	Source string `yaml:"source" json:"source"`
	Title  string `yaml:"title" json:"title"`
	Detail string `yaml:"detail" json:"detail,omitempty"`
	Search bool   `yaml:"search" json:"search,omitempty"`
}

// ViewInput is one field of a form. A source named by `fields_from` prints
// a list of these, as JSON with the same keys.
type ViewInput struct {
	ID          string       `yaml:"id" json:"id"`
	Title       string       `yaml:"title" json:"title"`
	Type        string       `yaml:"type" json:"type"`
	Required    bool         `yaml:"required" json:"required,omitempty"`
	Default     ViewDefault  `yaml:"default" json:"default,omitempty"`
	Placeholder string       `yaml:"placeholder" json:"placeholder,omitempty"`
	Help        string       `yaml:"help" json:"help,omitempty"`
	Options     []ViewOption `yaml:"options" json:"options,omitempty"`
	When        string       `yaml:"when" json:"when,omitempty"`
}

// ViewDefault is what a field starts as: text, or for a multi-select a list
// of the values checked. A list is kept as text, its values joined by a
// comma, which is how a multi-select's default was always written.
type ViewDefault string

// UnmarshalYAML reads a default written as a list or as a boolean.
func (d *ViewDefault) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.SequenceNode {
		var values []string
		if err := node.Decode(&values); err != nil {
			return err
		}
		*d = ViewDefault(strings.Join(values, ","))
		return nil
	}
	*d = ViewDefault(node.Value)
	return nil
}

// ViewOption is one choice of a select. Written as text alone, its title
// is its value.
type ViewOption struct {
	Value string `yaml:"value" json:"value"`
	Title string `yaml:"title" json:"title"`
	// When is a filter option's own condition: a row shows under this
	// option when it holds, whatever the filter's field says.
	When string `yaml:"when" json:"when,omitempty"`
}

// UnmarshalYAML reads an option written as text alone.
func (o *ViewOption) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		o.Value, o.Title = node.Value, node.Value
		return nil
	}
	type plain ViewOption
	if err := node.Decode((*plain)(o)); err != nil {
		return err
	}
	if o.Title == "" {
		o.Title = o.Value
	}
	return nil
}

// ViewAction is a button. It does exactly one of run, open, url, copy and
// refresh.
type ViewAction struct {
	Title string `yaml:"title" json:"title"`
	Icon  string `yaml:"icon" json:"icon,omitempty"`
	Style string `yaml:"style" json:"style,omitempty"`
	When  string `yaml:"when" json:"when,omitempty"`
	// Confirm asks first. Written as true, the question is made from the
	// title.
	Confirm *ViewConfirm `yaml:"confirm" json:"confirm,omitempty"`
	// Run is a command and its arguments, read like a source's.
	Run string `yaml:"run" json:"run,omitempty"`
	// Await looks again with a second command after Run, until it says the
	// work somebody does elsewhere, such as a sign-in in the browser, is done.
	Await *ViewAwait `yaml:"await" json:"await,omitempty"`
	// Open is a form or a detail panel.
	Open string `yaml:"open" json:"open,omitempty"`
	// URL is opened in the browser.
	URL  string `yaml:"url" json:"url,omitempty"`
	Copy string `yaml:"copy" json:"copy,omitempty"`
	// Refresh reads these sources again; written as true, every one.
	Refresh ViewRefresh `yaml:"refresh" json:"refresh,omitempty"`
}

// ViewRefresh is the sources an action reads again. "*" is every one.
type ViewRefresh []string

// UnmarshalYAML reads `refresh: true`.
func (r *ViewRefresh) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		var all bool
		if err := node.Decode(&all); err != nil {
			return fmt.Errorf("refresh is true or a list of sources")
		}
		if all {
			*r = ViewRefresh{"*"}
		}
		return nil
	}
	var names []string
	if err := node.Decode(&names); err != nil {
		return err
	}
	*r = names
	return nil
}

// ViewConfirm is the question an action asks before it runs.
type ViewConfirm struct {
	Title       string `yaml:"title" json:"title,omitempty"`
	Detail      string `yaml:"detail" json:"detail,omitempty"`
	Destructive bool   `yaml:"destructive" json:"destructive,omitempty"`
}

// UnmarshalYAML reads `confirm: true`.
func (c *ViewConfirm) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		var yes bool
		if err := node.Decode(&yes); err != nil || !yes {
			return fmt.Errorf("confirm is true, or a mapping with title, detail and destructive")
		}
		return nil
	}
	type plain ViewConfirm
	return node.Decode((*plain)(c))
}

// ViewAwait is the second command of an action that waits.
type ViewAwait struct {
	Run     string `yaml:"run" json:"run"`
	Until   string `yaml:"until" json:"until"`
	Every   string `yaml:"every" json:"every,omitempty"`
	Timeout string `yaml:"timeout" json:"timeout,omitempty"`
}

var (
	viewID       = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	viewField    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	placeholder  = regexp.MustCompile(`\{([^{}]*)\}`)
	whenPattern  = regexp.MustCompile(`^\s*(\S+)\s+(==|!=|in)\s+(.+?)\s*$`)
	whenList     = regexp.MustCompile(`^\[(.*)\]$`)
	viewDuration = regexp.MustCompile(`^[0-9]+(s|m|h)$`)
)

// Placeholders are the names written between braces in text, in order.
func Placeholders(text string) []string {
	var names []string
	for _, match := range placeholder.FindAllStringSubmatch(text, -1) {
		names = append(names, strings.TrimSpace(match[1]))
	}
	return names
}

// When is a condition read: a field, one of ==, != and in, and the values
// it is compared with.
type When struct {
	Field  string
	Op     string
	Values []string
}

// ParseWhen reads a condition. It is the whole language: there is no and,
// no or and no arithmetic, on purpose.
func ParseWhen(text string) (When, error) {
	match := whenPattern.FindStringSubmatch(text)
	if match == nil {
		return When{}, fmt.Errorf("write it as `field == value`, `field != value` or `field in [a, b]`")
	}
	w := When{Field: match[1], Op: match[2]}
	if !viewField.MatchString(w.Field) {
		return When{}, fmt.Errorf("%q is not the name of a field", w.Field)
	}
	unquote := func(v string) string { return strings.Trim(strings.TrimSpace(v), `"'`) }
	if w.Op == "in" {
		list := whenList.FindStringSubmatch(match[3])
		if list == nil {
			return When{}, fmt.Errorf("`in` takes a list, such as [a, b]")
		}
		for _, v := range strings.Split(list[1], ",") {
			if unquote(v) != "" {
				w.Values = append(w.Values, unquote(v))
			}
		}
		if len(w.Values) == 0 {
			return When{}, fmt.Errorf("the list of `in` is empty")
		}
		return w, nil
	}
	w.Values = []string{unquote(match[3])}
	return w, nil
}

// Holds says whether the condition is true of the value its field has.
func (w When) Holds(value string) bool {
	has := slices.Contains(w.Values, value)
	if w.Op == "!=" {
		return !has
	}
	return has
}

// viewChecker collects what is wrong with a views screen, each problem at
// the key it is about.
type viewChecker struct {
	path     string
	lines    map[string]int
	problems []Problem
}

func (c *viewChecker) at(key, format string, args ...any) {
	c.problems = append(c.problems, Problem{Path: c.path, Line: c.lines[key], Message: key + ": " + fmt.Sprintf(format, args...)})
}

// knownKeys walks node against the shape of t, reporting each key the
// format does not have, and remembers the line of every key it meets.
func (c *viewChecker) knownKeys(node *yaml.Node, t reflect.Type, key string) {
	c.lines[key] = node.Line
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t.Kind() == reflect.Struct && node.Kind == yaml.MappingNode:
		fields := map[string]reflect.Type{}
		var names []string
		for i := 0; i < t.NumField(); i++ {
			name := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]
			if name != "" && name != "-" {
				fields[name] = t.Field(i).Type
				names = append(names, name)
			}
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			name := node.Content[i].Value
			child := key + "." + name
			if next, ok := fields[name]; ok {
				c.knownKeys(node.Content[i+1], next, child)
				continue
			}
			c.lines[child] = node.Content[i].Line
			c.at(child, "unknown key: it takes %s", strings.Join(names, ", "))
		}
	case t.Kind() == reflect.Slice && node.Kind == yaml.SequenceNode:
		for i, item := range node.Content {
			c.knownKeys(item, t.Elem(), fmt.Sprintf("%s[%d]", key, i))
		}
	case t.Kind() == reflect.Map && node.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			c.knownKeys(node.Content[i+1], t.Elem(), key+"."+node.Content[i].Value)
		}
	}
}

// parseViews reads and checks a views screen.
func parseViews(path string, node *yaml.Node) (*Views, []Problem) {
	c := &viewChecker{path: path, lines: map[string]int{}}
	c.knownKeys(node, reflect.TypeOf(Views{}), "screen")
	views := &Views{}
	if err := node.Decode(views); err != nil {
		line := 0
		if typed, ok := err.(*yaml.TypeError); ok && len(typed.Errors) > 0 {
			return views, append(c.problems, Problem{Path: path, Line: node.Line, Message: "screen: " + strings.Join(typed.Errors, "; ")})
		}
		return views, append(c.problems, Problem{Path: path, Line: line, Message: "screen: " + err.Error()})
	}
	c.check(views)
	sort.SliceStable(c.problems, func(i, j int) bool { return c.problems[i].Line < c.problems[j].Line })
	return views, c.problems
}

func (c *viewChecker) check(v *Views) {
	if len(v.Tabs) == 0 {
		c.at("screen.tabs", "a views screen has at least one tab")
	}
	for name, source := range v.Sources {
		key := "screen.sources." + name
		c.id(key, name)
		c.run(key+".run", source.Run, nil)
		if source.Every != "" {
			c.duration(key+".every", source.Every, ViewEveryFloor, 0)
		}
	}
	for name := range v.Details {
		if _, both := v.Forms[name]; both {
			c.at("screen.forms."+name, "a detail panel has this name too: `open` could mean either")
		}
	}
	seen := map[string]bool{}
	for i, tab := range v.Tabs {
		key := fmt.Sprintf("screen.tabs[%d]", i)
		c.id(key+".id", tab.ID)
		if seen[tab.ID] {
			c.at(key+".id", "%q is the id of another tab", tab.ID)
		}
		seen[tab.ID] = true
		c.need(key+".title", tab.Title)
		c.source(v, key+".source", tab.Source, true)
		if tab.Badge != nil {
			c.source(v, key+".badge.source", tab.Badge.Source, true)
			c.when(key+".badge.when", tab.Badge.When)
		}
		switch tab.View {
		case ViewList:
			if tab.Row == nil {
				c.at(key+".row", "a list says how a row is drawn: row: {title: \"{name}\"}")
			} else {
				c.need(key+".row.title", tab.Row.Title)
				c.text(key+".row.title", tab.Row.Title)
				c.text(key+".row.detail", tab.Row.Detail)
				for j, badge := range tab.Row.Badges {
					c.badge(fmt.Sprintf("%s.row.badges[%d]", key, j), badge)
				}
			}
			if len(tab.Fields) > 0 {
				c.at(key+".fields", "fields are a detail view's: a list draws rows")
			}
			for j, filter := range tab.Filters {
				at := fmt.Sprintf("%s.filters[%d]", key, j)
				conditions := 0
				for k, option := range filter.Options {
					if option.When != "" {
						conditions++
						c.when(fmt.Sprintf("%s.options[%d].when", at, k), option.When)
					}
				}
				if filter.Field != "" || conditions != len(filter.Options) {
					c.field(at+".field", filter.Field)
				}
				if filter.Style != "" && filter.Style != "menu" && filter.Style != "segmented" {
					c.at(at+".style", "%q is not a filter style: menu or segmented", filter.Style)
				}
				if len(filter.Options) == 0 {
					c.at(at+".options", "a filter lists the values to choose from")
				}
				if filter.Default != "" && !slices.ContainsFunc(filter.Options, func(o ViewOption) bool { return o.Value == filter.Default }) {
					c.at(at+".default", "%q is not one of the filter's options", filter.Default)
				}
			}
			if tab.Group != "" {
				c.field(key+".group", tab.Group)
			}
			c.paging(v, key, tab)
			if tab.Open != "" {
				if _, ok := v.Details[tab.Open]; !ok {
					c.at(key+".open", "%q is not a detail panel: the details are %s", tab.Open, namesOf(v.Details))
				}
			}
		case ViewDetail:
			if len(tab.Fields) == 0 {
				c.at(key+".fields", "a detail view lists the fields it shows")
			}
			if tab.Row != nil || tab.Search || len(tab.Filters) > 0 || tab.Group != "" || tab.Open != "" || len(tab.Actions.Row) > 0 {
				c.at(key+".view", "row, search, filters, group, open and row actions are a list's")
			}
			c.lineList(key+".fields", tab.Fields)
		default:
			c.at(key+".view", "%q is not a view: %s or %s", tab.View, ViewList, ViewDetail)
		}
		if tab.Empty != nil {
			c.need(key+".empty.title", tab.Empty.Title)
		}
		if tab.Actions.Primary != nil {
			c.action(v, key+".actions.primary", *tab.Actions.Primary, nil)
		}
		for j, action := range tab.Actions.Row {
			c.action(v, fmt.Sprintf("%s.actions.row[%d]", key, j), action, nil)
		}
	}
	for name, detail := range v.Details {
		key := "screen.details." + name
		c.id(key, name)
		c.need(key+".title", detail.Title)
		c.text(key+".title", detail.Title)
		c.source(v, key+".source", detail.Source, false)
		if len(detail.Fields) == 0 && len(detail.Lists) == 0 {
			c.at(key+".fields", "a detail panel lists the fields it shows")
		}
		c.lineList(key+".fields", detail.Fields)
		for j, list := range detail.Lists {
			at := fmt.Sprintf("%s.lists[%d]", key, j)
			c.need(at+".title", list.Title)
			c.source(v, at+".source", list.Source, true)
			c.need(at+".row.title", list.Row.Title)
			c.text(at+".row.title", list.Row.Title)
			c.text(at+".row.detail", list.Row.Detail)
		}
		for j, action := range detail.Actions {
			c.action(v, fmt.Sprintf("%s.actions[%d]", key, j), action, nil)
		}
	}
	for name, form := range v.Forms {
		c.form(v, "screen.forms."+name, name, form)
	}
}

func (c *viewChecker) form(v *Views, key, name string, form ViewForm) {
	c.id(key, name)
	c.need(key+".title", form.Title)
	secrets := map[string]bool{}
	ids := map[string]bool{}
	for i, step := range form.Steps {
		at := fmt.Sprintf("%s.steps[%d]", key, i)
		kinds := 0
		if step.Pick != nil {
			kinds++
			c.source(v, at+".pick.source", step.Pick.Source, true)
			c.need(at+".pick.title", step.Pick.Title)
			c.text(at+".pick.title", step.Pick.Title)
			c.text(at+".pick.detail", step.Pick.Detail)
		}
		if len(step.Fields) > 0 || step.FieldsFrom != "" {
			kinds++
		}
		if step.Note != "" {
			kinds++
			c.text(at+".note", step.Note)
		}
		if kinds != 1 {
			c.at(at, "a step is a pick, fields or a note: write one of pick, fields, fields_from and note")
		}
		c.when(at+".when", step.When)
		c.source(v, at+".fields_from", step.FieldsFrom, false)
		c.source(v, at+".source", step.Source, false)
		if step.Source != "" && step.Note == "" {
			c.at(at+".source", "a step's source feeds its note: this step has none")
		}
		for j, input := range step.Fields {
			in := fmt.Sprintf("%s.fields[%d]", at, j)
			c.input(in, input)
			if ids[input.ID] {
				c.at(in+".id", "%q is the id of another field of this form", input.ID)
			}
			ids[input.ID] = true
			secrets[input.ID] = input.Type == "secret"
		}
	}
	if form.Submit.Run == "" {
		c.at(key+".submit.run", "a form ends with a command: submit: {title: Add, run: \"add {id}\"}")
	}
	if form.Submit.Title == "" {
		form.Submit.Title = "Save"
		v.Forms[name] = form
	}
	c.action(v, key+".submit", form.Submit, secrets)
}

// ViewPageMax is the most rows a list asks its source for at once.
const ViewPageMax = 500

// paging checks a list that reads a page at a time: the size, and that its
// source's command takes what says which page is wanted.
func (c *viewChecker) paging(v *Views, key string, tab ViewTab) {
	if _, known := v.Sources[tab.Source]; !known {
		return
	}
	run := v.Sources[tab.Source].Run
	pages := strings.Contains(run, "{list.page}") || strings.Contains(run, "{list.cursor}")
	switch {
	case tab.PageSize < 0 || tab.PageSize > ViewPageMax:
		c.at(key+".page_size", "it is a number of rows from 1 to %d", ViewPageMax)
	case tab.PageSize > 0 && !pages:
		c.at(key+".page_size", "the source %q does not ask for a page: its run takes {list.page} and {list.limit}, or {list.cursor}", tab.Source)
	case tab.PageSize == 0 && pages:
		c.at(key+".page_size", "the source %q asks for a page, so the list says how many rows one holds: page_size: 50", tab.Source)
	}
	if tab.PageSize > 0 && v.Sources[tab.Source].Items == "" {
		c.at(key+".page_size", "a source read a page at a time prints an object, so it names the key of its list: items: items")
	}
}

func (c *viewChecker) input(key string, input ViewInput) {
	if !viewField.MatchString(input.ID) || strings.Contains(input.ID, ".") {
		c.at(key+".id", "%q is not the id of a field: letters, digits and _, starting with a letter", input.ID)
	}
	c.need(key+".title", input.Title)
	if !slices.Contains(InputTypes, input.Type) {
		c.at(key+".type", "%q is not a field type: %s", input.Type, strings.Join(InputTypes, ", "))
	}
	choice := input.Type == "select" || input.Type == "multi-select"
	if choice && len(input.Options) == 0 {
		c.at(key+".options", "a %s lists the values to choose from", input.Type)
	}
	if !choice && len(input.Options) > 0 {
		c.at(key+".options", "options are a select's and a multi-select's")
	}
	if input.Type == "secret" && input.Default != "" {
		c.at(key+".default", "a secret has no default: it would be a secret written in a file")
	}
	c.when(key+".when", input.When)
}

func (c *viewChecker) lineList(key string, lines []ViewLine) {
	for i, line := range lines {
		at := fmt.Sprintf("%s[%d]", key, i)
		c.need(at+".title", line.Title)
		c.need(at+".value", line.Value)
		c.text(at+".value", line.Value)
		c.when(at+".when", line.When)
	}
}

func (c *viewChecker) badge(key string, badge ViewBadge) {
	c.need(key+".text", badge.Text)
	c.text(key+".text", badge.Text)
	c.when(key+".when", badge.When)
	for value, tone := range badge.Tones {
		if !slices.Contains(Tones, tone) {
			c.at(key+".tones."+value, "%q is not a tone: %s", tone, strings.Join(Tones, ", "))
		}
	}
}

// action checks one button. secrets are the ids of the secret fields of the
// form it submits, nil elsewhere.
func (c *viewChecker) action(v *Views, key string, a ViewAction, secrets map[string]bool) {
	c.need(key+".title", a.Title)
	c.when(key+".when", a.When)
	if a.Style != "" && !slices.Contains(ActionStyles, a.Style) {
		c.at(key+".style", "%q is not a style: %s", a.Style, strings.Join(ActionStyles, ", "))
	}
	does := 0
	for _, set := range []bool{a.Run != "", a.Open != "", a.URL != "", a.Copy != "", len(a.Refresh) > 0} {
		if set {
			does++
		}
	}
	if does != 1 {
		c.at(key, "an action does one thing: write exactly one of run, open, url, copy and refresh")
	}
	if a.Run != "" {
		c.run(key+".run", a.Run, secrets)
	}
	if a.Open != "" {
		_, form := v.Forms[a.Open]
		_, detail := v.Details[a.Open]
		if !form && !detail {
			c.at(key+".open", "%q is neither a form nor a detail panel", a.Open)
		}
	}
	c.text(key+".url", a.URL)
	c.text(key+".copy", a.Copy)
	for _, name := range a.Refresh {
		if _, ok := v.Sources[name]; !ok && name != "*" {
			c.at(key+".refresh", "%q is not a source: the sources are %s", name, namesOf(v.Sources))
		}
	}
	if a.Await != nil {
		if a.Run == "" {
			c.at(key+".await", "await looks again after a run: this action has none")
		}
		c.run(key+".await.run", a.Await.Run, secrets)
		if a.Await.Until == "" {
			c.at(key+".await.until", "await stops when a condition holds: until: \"status == connected\"")
		}
		c.when(key+".await.until", a.Await.Until)
		if a.Await.Every != "" {
			c.duration(key+".await.every", a.Await.Every, time.Second, 0)
		}
		if a.Await.Timeout != "" {
			c.duration(key+".await.timeout", a.Await.Timeout, time.Second, ViewAwaitTimeoutMax)
		}
	}
}

// run checks a command line. A secret never goes in it: an argument is in
// `ps` for the whole machine, so a secret field's value travels on the
// command's input only.
func (c *viewChecker) run(key, run string, secrets map[string]bool) {
	if len(strings.Fields(run)) == 0 {
		c.at(key, "the command is missing")
		return
	}
	if first := strings.Fields(run)[0]; strings.Contains(first, "{") {
		c.at(key, "the command itself is written out: only its arguments take a {field}")
	}
	c.text(key, run)
	for _, name := range Placeholders(run) {
		if id, isForm := strings.CutPrefix(name, "form."); isForm && secrets[id] {
			c.at(key, "{%s} is a secret field: its value goes to the command on its input, never in an argument", name)
		}
	}
}

func (c *viewChecker) text(key, text string) {
	for _, name := range Placeholders(text) {
		if !viewField.MatchString(name) || IsNamespace(name) {
			c.at(key, "{%s} is not a field: write {name}, or {form.name} for a field of the form", name)
		}
	}
}

func (c *viewChecker) when(key, text string) {
	if text == "" {
		return
	}
	if _, err := ParseWhen(text); err != nil {
		c.at(key, "%q does not read: %v", text, err)
	}
}

func (c *viewChecker) field(key, name string) {
	if !viewField.MatchString(name) {
		c.at(key, "%q is not the name of a field", name)
	}
}

func (c *viewChecker) id(key, id string) {
	if !viewID.MatchString(id) || len(id) > NameMax {
		c.at(key, "%q is not a name: lower case letters, digits and dashes, starting with a letter, at most %d", id, NameMax)
	}
}

func (c *viewChecker) need(key, value string) {
	if strings.TrimSpace(value) == "" {
		c.at(key, "it is missing")
	}
}

func (c *viewChecker) source(v *Views, key, name string, required bool) {
	if name == "" {
		if required {
			c.at(key, "it is missing: name one of the sources")
		}
		return
	}
	if _, ok := v.Sources[name]; !ok {
		c.at(key, "%q is not a source: the sources are %s", name, namesOf(v.Sources))
	}
}

func (c *viewChecker) duration(key, text string, floor, ceiling time.Duration) {
	if !viewDuration.MatchString(text) {
		c.at(key, "%q is not a time: write it like 30s, 5m or 1h", text)
		return
	}
	got, _ := time.ParseDuration(text)
	if got < floor {
		c.at(key, "%s is below the floor of %s", text, floor)
	}
	if ceiling > 0 && got > ceiling {
		c.at(key, "%s is above the limit of %s", text, ceiling)
	}
}

func namesOf[V any](m map[string]V) string {
	if len(m) == 0 {
		return "none"
	}
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// Commands are the first word of every command a views screen runs, sorted:
// what a package has to list under `commands` for the screen to work.
func (v *Views) Commands() []string {
	seen := map[string]bool{}
	add := func(run string) {
		if words := strings.Fields(run); len(words) > 0 {
			seen[words[0]] = true
		}
	}
	action := func(a ViewAction) {
		add(a.Run)
		if a.Await != nil {
			add(a.Await.Run)
		}
	}
	for _, source := range v.Sources {
		add(source.Run)
	}
	for _, tab := range v.Tabs {
		if tab.Actions.Primary != nil {
			action(*tab.Actions.Primary)
		}
		for _, a := range tab.Actions.Row {
			action(a)
		}
	}
	for _, detail := range v.Details {
		for _, a := range detail.Actions {
			action(a)
		}
	}
	for _, form := range v.Forms {
		action(form.Submit)
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
