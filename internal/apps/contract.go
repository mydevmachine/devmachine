// Package apps reads, checks and lists the apps the Devmachine app can show:
// a named place that may sit in the app's sidebar and opens one full-page screen. An
// app is data only; nothing in it runs.
package apps

import "strings"

// Format is the app file format this CLI reads and writes.
const Format = 1

// FileName is what makes a folder in a package's apps folder an app.
const FileName = "app.yml"

// BoardFileName is the board a package ships beside a board app: what its
// page starts as.
const BoardFileName = "board.yml"

// Extension is what makes a file in <config>/apps an app.
const Extension = ".yml"

// The kinds of screen an app opens.
const (
	KindWeb   = "web"
	KindBoard = "board"
)

// NamePattern is what an app's name, and so its file or folder name, must
// match.
const NamePattern = `^[a-z][a-z0-9-]*$`

// IconPattern is how an SF Symbol is named.
const IconPattern = `^[a-z0-9]+(\.[a-z0-9]+)*$`

// The limits of an app's text and of its place among the others.
const (
	NameMax  = 32
	TitleMax = 40
	OrderMax = 9999
)

// BoardSurface is the surface a board app's page belongs to: a board app is
// a page of Home with a place of its own.
const BoardSurface = "home"

// Field is one key of an app file or of its screen.
type Field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Default  string `json:"default,omitempty"`
	Summary  string `json:"summary"`
}

// ScreenKind is one kind of screen and the keys it takes beside `kind`. Icon
// is the symbol that stands for it where only a symbol fits, such as a row of
// the command palette.
type ScreenKind struct {
	Kind    string  `json:"kind"`
	Summary string  `json:"summary"`
	Icon    string  `json:"icon"`
	Fields  []Field `json:"fields"`
}

// Contract is the app format as data: what `apps schema --json` prints.
type Contract struct {
	Format      int          `json:"format"`
	NamePattern string       `json:"name_pattern"`
	NameMax     int          `json:"name_max"`
	TitleMax    int          `json:"title_max"`
	IconPattern string       `json:"icon_pattern"`
	OrderMax    int          `json:"order_max"`
	Fields      []Field      `json:"fields"`
	Screens     []ScreenKind `json:"screens"`
	// Views is everything a views screen is made of.
	Views ViewsContract `json:"views"`
}

// CurrentContract returns a fresh copy of the format, so a caller cannot
// change what the next one reads.
func CurrentContract() Contract {
	return Contract{
		Format:      Format,
		NamePattern: NamePattern,
		NameMax:     NameMax,
		TitleMax:    TitleMax,
		IconPattern: IconPattern,
		OrderMax:    OrderMax,
		Fields: []Field{
			{"format", "number", true, "", "the shape of this file; this CLI reads format 1"},
			{"name", "string", true, "", "the app's name, which is its file or folder name"},
			{"title", "string", true, "", "what the sidebar and the command palette call it"},
			{"summary", "string", false, "", "one line saying what it is for"},
			{"icon", "string", false, "", "an SF Symbol name; left out, the app finds its own: a web page's favicon, else a tile with its initials"},
			{"sidebar", "boolean", false, "true", "whether it sits in the sidebar, the column of icons at the window's left edge; off, it opens from the command palette"},
			{"order", "number", false, "0", "its place among the apps in the sidebar, lowest first; a tie goes by title"},
			{"screen", "mapping", true, "", "the one screen it opens"},
		},
		Screens: []ScreenKind{
			{KindWeb, "a web page, with a login kept apart from every other app's", defaultIcons[KindWeb], []Field{
				{"url", "string", true, "", "the http or https address it opens on"},
				{"profile", "string", false, "", "the UUID its cookies and storage are kept under; `apps add` writes it, and a package leaves it out"},
				{"chrome", "boolean", false, "true for your own, false for a package's", "whether the page is drawn under a bar with back, forward, reload and the address"},
			}},
			{KindBoard, "a page of Home: a board of widgets", defaultIcons[KindBoard], []Field{
				{"page", "string", false, "the app's name, after the package's for a package app", "the page of Home it opens: <config>/boards/home/<page>.yml"},
			}},
			{KindViews, "a screen the app draws itself: tabs, lists, detail panels and forms, fed by commands that print JSON", defaultIcons[KindViews], viewsContract().Parts[0].Fields[1:]},
		},
		Views: viewsContract(),
	}
}

var defaultIcons = map[string]string{
	KindWeb:   "globe",
	KindBoard: "square.grid.2x2",
	KindViews: "rectangle.3.group",
}

// kindList is the kinds as a sentence names them.
func kindList() string {
	kinds := Kinds()
	return strings.Join(kinds[:len(kinds)-1], ", ") + " or " + kinds[len(kinds)-1]
}

// Kinds is every screen kind, in the order the contract lists them.
func Kinds() []string { return []string{KindWeb, KindBoard, KindViews} }
