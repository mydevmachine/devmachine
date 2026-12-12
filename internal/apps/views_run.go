package apps

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// ViewContext is what a screen has at hand when it runs a command: the item
// the command is about and, from a form, the values typed into it.
type ViewContext struct {
	Item   map[string]any `json:"item"`
	Values map[string]any `json:"values"`
	// Pick is what a form's pick step chose, when it had one: a plain
	// {field} then reads it, and {item.field} still reads the row the form
	// was opened on.
	Pick map[string]any `json:"pick,omitempty"`
	// List is what a list asks its source for: `search`, the text typed;
	// `page`, counted from 1; `limit`, the rows of one page; `cursor`, the
	// `next` of the answer before. Filter is the value chosen in each filter,
	// by its field.
	List   map[string]any `json:"list,omitempty"`
	Filter map[string]any `json:"filter,omitempty"`
}

// ParseViewContext reads the context the app sends on a command's input.
// Nothing sent is an empty context.
func ParseViewContext(text string) (ViewContext, error) {
	ctx := ViewContext{}
	if strings.TrimSpace(text) != "" {
		if err := json.Unmarshal([]byte(text), &ctx); err != nil {
			return ctx, fmt.Errorf("the input is not the JSON a screen sends, {\"item\": {...}, \"values\": {...}}: %w", err)
		}
	}
	if ctx.Item == nil {
		ctx.Item = map[string]any{}
	}
	if ctx.Values == nil {
		ctx.Values = map[string]any{}
	}
	return ctx, nil
}

// Lookup is the text of a field: of the item, or with `form.` of the values.
// A dot reaches into an object. A name that is not there is empty text.
func (c ViewContext) Lookup(name string) string {
	var at any = c.Item
	if c.Pick != nil {
		at = c.Pick
	}
	parts := strings.Split(name, ".")
	switch {
	case IsNamespace(name):
		// The whole of the form, the row or the pick is never text: it
		// would carry every value at once, a secret among them.
		return ""
	case parts[0] == "form":
		at, parts = c.Values, parts[1:]
	case parts[0] == "item" && len(parts) > 1:
		at, parts = c.Item, parts[1:]
	case parts[0] == "pick" && len(parts) > 1:
		at, parts = c.Pick, parts[1:]
	case parts[0] == "list" && len(parts) > 1:
		at, parts = c.List, parts[1:]
	case parts[0] == "filter" && len(parts) > 1:
		at, parts = c.Filter, parts[1:]
	}
	for _, part := range parts {
		object, ok := at.(map[string]any)
		if !ok {
			return ""
		}
		at = object[part]
	}
	return TextOf(at)
}

// IsNamespace says whether name is one of the prefixes alone, with no field
// after it.
func IsNamespace(name string) bool {
	return name == "form" || name == "item" || name == "pick" || name == "step" || name == "list" || name == "filter"
}

// TextOf is a JSON value as a screen shows and compares it.
func TextOf(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		texts := make([]string, 0, len(v))
		for _, item := range v {
			texts = append(texts, TextOf(item))
		}
		return strings.Join(texts, ", ")
	default:
		body, _ := json.Marshal(v)
		return string(body)
	}
}

// Fill puts the context's fields into text.
func (c ViewContext) Fill(text string) string {
	return placeholder.ReplaceAllStringFunc(text, func(match string) string {
		return c.Lookup(strings.TrimSpace(match[1 : len(match)-1]))
	})
}

// Words are a command line's words with the context's fields put in. The
// line is split before anything is filled, so a value with a space or a
// quote in it stays one argument. A value cannot turn into an option, and
// an empty one is left out only at the end of the line, where nothing can
// move into its place.
// allowed says which form fields may travel in an argument: a secret, or a
// field the screen does not declare, never does.
func (c ViewContext) Words(run string, allowed func(field string) bool) ([]string, error) {
	var words []string
	emptied := ""
	for i, word := range strings.Fields(run) {
		for _, name := range Placeholders(word) {
			if id, isForm := strings.CutPrefix(name, "form."); isForm && !allowed(id) {
				return nil, fmt.Errorf("{%s} cannot go in an argument: only a field the screen declares, and never a secret, does. "+
					"The command reads it from its input", name)
			}
		}
		filled := c.Fill(word)
		if i > 0 && len(Placeholders(word)) > 0 {
			switch {
			case filled == "":
				// Left out when nothing follows it; anything after it
				// would move into its place.
				emptied = word
				continue
			case strings.HasPrefix(filled, "-") && !strings.HasPrefix(word, "-"):
				return nil, fmt.Errorf("%s starts with a dash here, which the command would read as an option", word)
			}
		}
		if emptied != "" {
			return nil, fmt.Errorf("%s is empty here, so what follows it would take its place", emptied)
		}
		words = append(words, filled)
	}
	if len(words) == 0 {
		return nil, fmt.Errorf("the command is missing")
	}
	return words, nil
}

// Holds says whether a condition is true of the context. An empty one is.
func (c ViewContext) Holds(when string) bool {
	if strings.TrimSpace(when) == "" {
		return true
	}
	parsed, err := ParseWhen(when)
	if err != nil {
		return false
	}
	return parsed.Holds(c.Lookup(parsed.Field))
}

// FindAction is the action a path names, and the form it submits when it is
// a form's. The paths are tabs.<id>.primary, tabs.<id>.row.<n>,
// details.<name>.<n> and forms.<name>.submit.
func (v *Views) FindAction(path string) (ViewAction, *ViewForm, error) {
	parts := strings.Split(path, ".")
	unknown := fmt.Errorf("%q is not an action of this screen: write tabs.<id>.primary, tabs.<id>.row.<n>, "+
		"details.<name>.<n> or forms.<name>.submit", path)
	index := func(text string, count int) (int, bool) {
		n, err := strconv.Atoi(text)
		return n, err == nil && n >= 0 && n < count
	}
	switch {
	case len(parts) == 3 && parts[0] == "tabs" && parts[2] == "primary":
		for _, tab := range v.Tabs {
			if tab.ID == parts[1] && tab.Actions.Primary != nil {
				return *tab.Actions.Primary, nil, nil
			}
		}
	case len(parts) == 4 && parts[0] == "tabs" && parts[2] == "row":
		for _, tab := range v.Tabs {
			if n, ok := index(parts[3], len(tab.Actions.Row)); tab.ID == parts[1] && ok {
				return tab.Actions.Row[n], nil, nil
			}
		}
	case len(parts) == 3 && parts[0] == "details":
		if detail, found := v.Details[parts[1]]; found {
			if n, ok := index(parts[2], len(detail.Actions)); ok {
				return detail.Actions[n], nil, nil
			}
		}
	case len(parts) == 3 && parts[0] == "forms" && parts[2] == "submit":
		if form, found := v.Forms[parts[1]]; found {
			return form.Submit, &form, nil
		}
	}
	return ViewAction{}, nil, unknown
}

// ArgumentFields are the fields of a form whose value may go in an
// argument: the ones written in the screen that are not secrets.
func (f *ViewForm) ArgumentFields() map[string]bool {
	allowed := map[string]bool{}
	if f == nil {
		return allowed
	}
	for _, step := range f.Steps {
		for _, input := range step.Fields {
			allowed[input.ID] = input.Type != "secret"
		}
	}
	return allowed
}

// ViewResult is what a command run by an action prints, and what
// `devmachine apps run` prints for the app.
type ViewResult struct {
	OK      bool              `json:"ok"`
	Message string            `json:"message,omitempty"`
	Errors  map[string]string `json:"errors,omitempty"`
	Refresh []string          `json:"refresh,omitempty"`
	Result  *ViewShown        `json:"result,omitempty"`
	URL     string            `json:"url,omitempty"`
	// Item is one row as it is now: the list replaces the row with the same
	// id in place, and reads nothing again unless Refresh names a source.
	Item map[string]any `json:"item,omitempty"`
	// Removed is the id of a row that is gone: the list drops it in place.
	Removed string `json:"removed,omitempty"`
}

// ViewShown is output shown once, in a panel: a new key, an address.
type ViewShown struct {
	Title  string     `json:"title"`
	Note   string     `json:"note,omitempty"`
	Fields []ViewLine `json:"fields"`
}

// ParseViewResult reads what a command printed. Output that is not the
// contract's JSON is a failure whose message is what the command said.
func ParseViewResult(stdout, stderr string, runErr error) ViewResult {
	var result ViewResult
	text := strings.TrimSpace(stdout)
	if text != "" && json.Unmarshal([]byte(text), &result) == nil && (result.OK || result.Message != "" || len(result.Errors) > 0) {
		if result.URL != "" && URLProblem(result.URL) != "" {
			return ViewResult{Message: "the command answered with a url that is not a web address"}
		}
		if result.Result != nil && result.Result.Fields == nil {
			result.Result.Fields = []ViewLine{}
		}
		return result
	}
	said := strings.TrimSpace(stderr)
	if said == "" {
		said = text
	}
	if said == "" && runErr != nil {
		said = runErr.Error()
	}
	if said == "" {
		said = "the command printed nothing: it answers with JSON, {\"ok\": true}"
	}
	return ViewResult{Message: said}
}

// SourceItems is what a source printed, as the screen draws it: the list
// under `items` when one is named, the JSON as it is otherwise.
func SourceItems(source ViewSource, stdout string) (any, error) {
	data, _, err := SourcePage(source, stdout)
	return data, err
}

// ViewPage is what a source read a page at a time says beside its rows:
// how many there are in all, and whether, or from where, there are more.
type ViewPage struct {
	Total *int   `json:"total,omitempty"`
	More  *bool  `json:"more,omitempty"`
	Next  string `json:"next,omitempty"`
}

// SourcePage is SourceItems with what the source's object says about pages:
// `total`, `more` and `next`, each left out when the source does not say.
func SourcePage(source ViewSource, stdout string) (any, ViewPage, error) {
	var page ViewPage
	var data any
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &data); err != nil {
		return nil, page, fmt.Errorf("the source printed something that is not JSON")
	}
	if source.Items == "" {
		return data, page, nil
	}
	object, ok := data.(map[string]any)
	if !ok {
		return nil, page, fmt.Errorf("the source printed no object to read %q from", source.Items)
	}
	list, ok := object[source.Items].([]any)
	if !ok {
		return nil, page, fmt.Errorf("the source printed no list under %q", source.Items)
	}
	if total, ok := object["total"].(float64); ok && total >= 0 {
		n := int(total)
		page.Total = &n
	}
	if more, ok := object["more"].(bool); ok {
		page.More = &more
	}
	if next, ok := object["next"].(string); ok {
		page.Next = next
	}
	return list, page, nil
}
