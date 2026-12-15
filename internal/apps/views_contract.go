package apps

// ViewPart is one part of a views screen and the keys it takes.
type ViewPart struct {
	Name    string  `json:"name"`
	Summary string  `json:"summary"`
	Fields  []Field `json:"fields"`
}

// ViewsContract is the views screen as data: every part, what an action can
// do, the only conditions there are, and what a command reads and prints.
type ViewsContract struct {
	Parts        []ViewPart `json:"parts"`
	InputTypes   []string   `json:"input_types"`
	Tones        []string   `json:"tones"`
	ActionStyles []string   `json:"action_styles"`
	// Substitution and When are the whole language of a screen.
	Substitution string   `json:"substitution"`
	When         []string `json:"when"`
	// Input is what a command run by an action is given on its input, and
	// Result is what it prints. Source is what a source prints.
	Input  []Field `json:"input"`
	Result []Field `json:"result"`
	Source string  `json:"source"`
}

func viewsContract() ViewsContract {
	action := []Field{
		{"title", "string", true, "", "what the button says"},
		{"icon", "string", false, "", "an SF Symbol name"},
		{"style", "string", false, "plain", "plain, primary or destructive; on a row, the first primary action whose `when` holds is drawn as a button on the row, and the rest go in the row's menu"},
		{"when", "string", false, "", "the action is offered only while this holds"},
		{"confirm", "boolean or mapping", false, "", "ask first: true, or {title, detail, destructive}"},
		{"run", "string", false, "", "a command and its arguments; a form's values go to it on its input"},
		{"await", "mapping", false, "", "after run, look again with {run, until, every, timeout} until `until` holds: a sign-in finished in the browser"},
		{"open", "string", false, "", "a form or a detail panel, opened on the row the action is on"},
		{"url", "string", false, "", "an address opened in the browser"},
		{"copy", "string", false, "", "text put on the clipboard"},
		{"refresh", "boolean or list", false, "", "sources read again: true for every one"},
	}
	return ViewsContract{
		Parts: []ViewPart{
			{"screen", "the whole screen", []Field{
				{"kind", "string", true, "", "views"},
				{"sources", "mapping", true, "", "the commands the screen reads, by name"},
				{"tabs", "list", true, "", "one or more tabs; a single tab draws no tab bar"},
				{"details", "mapping", false, "", "detail panels, by name"},
				{"forms", "mapping", false, "", "forms, by name: a sheet of one or more steps"},
			}},
			{"source", "a command that prints JSON: a list of items, or one item", []Field{
				{"run", "string", true, "", "the command and its arguments, as words; no shell reads it. In a package, a command of the package's entrypoint, run where the package is. In one of your own apps, a program on this computer"},
				{"items", "string", false, "", "the key that holds the list when the JSON is an object"},
				{"every", "string", false, "", "read again on this interval while on screen, such as 60s; at least 5s"},
			}},
			{"tab", "a list of a source's items, or the fields of one item", []Field{
				{"id", "string", true, "", "its name"},
				{"title", "string", true, "", "what the tab says"},
				{"badge", "mapping", false, "", "a count on the tab: {source, when}; the items of the source, or those `when` holds for"},
				{"view", "string", true, "", "list or detail"},
				{"source", "string", true, "", "the source it draws"},
				{"search", "boolean", false, "false", "list: a field that narrows the rows by their text"},
				{"filters", "list", false, "", "list: {field, title, style, options, default}; a row shows when its field is the chosen value, or when the chosen option's own `when` holds. style is menu or segmented"},
				{"page_size", "number", false, "", "list: the rows of one page, up to 500; the list then asks its source for a page at a time, and for the next when the last row comes on screen. The source's run takes {list.page} and {list.limit}, or {list.cursor}, and names its `items`"},
				{"group", "string", false, "", "list: the field whose value puts a row under a heading"},
				{"row", "mapping", false, "", "list: {title, detail, icon, badges}"},
				{"open", "string", false, "", "list: the detail panel a press on a row opens"},
				{"empty", "mapping", false, "", "{title, detail}: what it says with no item"},
				{"fields", "list", false, "", "detail: {title, value, copy, secret, when}"},
				{"actions", "mapping", false, "", "{primary, row}: the button at the top right, and each row's"},
			}},
			{"badge", "a small label on a row; written as text alone it is neutral", []Field{
				{"text", "string", true, "", "what it says"},
				{"tones", "mapping", false, "", "a tone by what the text is: {open: warn, closed: ok}"},
				{"when", "string", false, "", "drawn only while this holds"},
			}},
			{"detail", "a panel for one item: the row it was opened on, or what its own source prints for that row", []Field{
				{"title", "string", true, "", "the panel's heading"},
				{"source", "string", false, "", "a source read for this row; left out, the row itself"},
				{"fields", "list", false, "", "{title, value, copy, secret, when}"},
				{"lists", "list", false, "", "{title, source, row, empty}: a short list a source prints for this item, such as the replies to a ticket"},
				{"actions", "list", false, "", "the panel's buttons"},
			}},
			{"form", "a sheet of steps that ends with a command", []Field{
				{"title", "string", true, "", "the sheet's heading"},
				{"steps", "list", false, "", "pages, in order; with none, the sheet only confirms and submits"},
				{"submit", "mapping", true, "", "the action it ends with; it has a run"},
			}},
			{"step", "one page of a form: exactly one of pick, fields, fields_from and note", []Field{
				{"title", "string", false, "", "the page's heading"},
				{"when", "string", false, "", "the page is skipped unless this holds"},
				{"pick", "mapping", false, "", "{source, title, detail, search}: choose one item of a source"},
				{"fields", "list", false, "", "the fields, written here"},
				{"fields_from", "string", false, "", "a source that prints {\"fields\": [...]} with the same keys"},
				{"note", "string", false, "", "text to read before going on"},
				{"source", "string", false, "", "with a note: a source read when the step opens; the note's {step.field} are filled from the one object it prints"},
			}},
			{"field", "one field of a form", []Field{
				{"id", "string", true, "", "its name in the values the command reads"},
				{"title", "string", true, "", "its label"},
				{"type", "string", true, "", "text, secret, select, multi-select, toggle, url or textarea"},
				{"required", "boolean", false, "false", "the only rule the app checks; every other rule is the command's"},
				{"default", "string or list", false, "", "what it starts as; a multi-select takes a list of the values checked; a secret has none"},
				{"placeholder", "string", false, "", "shown while it is empty"},
				{"help", "string", false, "", "a line under it"},
				{"options", "list", false, "", "select and multi-select: values, or {value, title}"},
				{"when", "string", false, "", "shown only while this holds"},
			}},
			{"action", "a button; it does exactly one of run, open, url, copy and refresh", action},
		},
		InputTypes:   InputTypes,
		Tones:        Tones,
		ActionStyles: ActionStyles,
		Substitution: "{field} is a field of the item at hand: the row, the detail's item, or in a form the item picked, else the row it was opened on. {item.field} is always the row the form was opened on, and {pick.field} what a pick step chose. {form.id} is a field of the form; a source may use it, so a later step can depend on an earlier field. {step.field} is, in a note, a field of what the step's source printed. A dot reaches into an object: {owner.name}. A name that is not there is empty text.",
		When:         []string{"field == value", "field != value", "field in [a, b]"},
		Input: []Field{
			{"values", "object", true, "", "the form's values by field id: text for most, true or false for a toggle, a list for a multi-select; {} outside a form"},
			{"item", "object", true, "", "the row the action or the form was opened on, as its source printed it; {} when there is none"},
			{"pick", "object", false, "", "what a form's pick step chose, when it had one"},
		},
		Result: []Field{
			{"ok", "boolean", true, "", "whether it worked"},
			{"message", "string", false, "", "one line said to the person"},
			{"errors", "object", false, "", "with ok false: a message by field id, drawn under that field"},
			{"refresh", "list", false, "", "sources to read again; left out, the ones on screen"},
			{"result", "object", false, "", "shown once in a panel: {title, note, fields: [{title, value, copy, secret}]}"},
			{"url", "string", false, "", "an address the app opens in the browser"},
			{"item", "object", false, "", "one row as it is now: the list replaces the row with the same id in place, and reads nothing again unless `refresh` names a source"},
			{"removed", "string", false, "", "the id of a row that is gone: the list drops it in place"},
		},
		Source: "A source prints JSON: a list of objects, or an object holding the list under `items`. Every item has an `id`. A detail's source prints one object. A list's source may take what the list is asking for: {list.search} is the text typed, {filter.<field>} the value chosen in that filter (empty for all), {list.page} the page counted from 1, {list.limit} the rows of one page and {list.cursor} the `next` of the answer before. A source that takes {list.search} or a {filter.<field>} does that narrowing itself, and the app does not do it again. Beside its list such a source may print `total`, how many rows there are in all, and `more` (true or false) or `next` (a cursor, empty at the end) to say whether another page follows; with neither, a page shorter than the limit is the last. Write an option and its value as one word, --search={list.search}, so an empty value does not move the next argument into its place.",
	}
}
