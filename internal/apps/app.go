package apps

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/mydevmachine/devmachine/internal/widgets"
	"gopkg.in/yaml.v3"
)

// Problem is one thing wrong with an app, and where it is.
type Problem struct {
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

func (p Problem) Error() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", p.Path, p.Line, p.Message)
	}
	return fmt.Sprintf("%s: %s", p.Path, p.Message)
}

// Screen is the one screen an app opens. URL and Profile belong to a web
// screen, Page to a board.
type Screen struct {
	Kind    string
	URL     string
	Profile string
	Page    string
	// Chrome is a web screen's `chrome` key: whether the page is drawn
	// under an address bar. Nil is not written.
	Chrome *bool
	// Views is what a views screen holds, nil for any other kind.
	Views *Views

	// node is the screen as it was written, which a views screen is written
	// back as: it is too much to rebuild key by key.
	node *yaml.Node
}

// App is what an app file holds, with every default resolved except the
// board page, which depends on who owns the app.
type App struct {
	Name    string
	Title   string
	Summary string
	// Icon is an SF Symbol somebody picked, and "" when the app is left to
	// find its own: a web page's favicon, else a tile with its initials.
	Icon string
	// Rail is the `sidebar` key: whether the app sits in the app's sidebar,
	// the column of icons at the window's left edge.
	Rail   bool
	Order  int
	Screen Screen

	// Path is the file the app was read from.
	Path string
}

var (
	namePattern = regexp.MustCompile(NamePattern)
	iconPattern = regexp.MustCompile(IconPattern)
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

	topLevel     = []string{"format", "name", "title", "summary", "icon", "sidebar", "order", "screen"}
	screenFields = map[string][]string{
		KindWeb:   {"kind", "url", "profile", "chrome"},
		KindBoard: {"kind", "page"},
	}
)

// oldSidebarKey is what `sidebar` was called before anybody had to read it:
// a file written with it still reads, and is written back as `sidebar`.
const oldSidebarKey = "rail"

// ValidName says whether name can be an app's.
func ValidName(name string) bool { return namePattern.MatchString(name) && len(name) <= NameMax }

// ValidPage says whether page can be the page of Home a board app opens: a
// page's own rules, so `widgets add --page` reaches the same file.
func ValidPage(page string) bool { return widgets.ValidPageName(BoardSurface, page) }

// Load reads and checks the app file at path; name is what the file or
// folder it lives in says the app is called. The app is only usable when no
// problem comes back.
func Load(path, name string) (App, []Problem) {
	body, err := os.ReadFile(path)
	if err != nil {
		return App{Path: path}, []Problem{{Path: path, Message: fmt.Sprintf("reading the app: %v", err)}}
	}
	return Parse(body, path, name)
}

// Parse checks an app's text; path names it in each problem.
func Parse(body []byte, path, name string) (App, []Problem) {
	app := App{Path: path, Rail: true}
	var root yaml.Node
	if err := yaml.Unmarshal(body, &root); err != nil {
		return app, []Problem{{Path: path, Message: fmt.Sprintf("parsing the app: %v", err)}}
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return app, []Problem{{Path: path, Message: "an app is a mapping: it starts with format: 1"}}
	}
	c := &checker{path: path}
	fields := c.mapping(root.Content[0], append([]string{oldSidebarKey}, topLevel...), "an app takes "+strings.Join(topLevel, ", "))

	c.format(fields["format"])
	app.Name = c.name(fields["name"], name)
	app.Title = c.title(fields["title"])
	if f := fields["summary"]; f.set {
		app.Summary, _ = c.text(f, "summary")
	}
	app.Screen = c.screen(fields["screen"])
	app.Icon = c.icon(fields["icon"])
	for _, key := range []string{oldSidebarKey, "sidebar"} {
		f := fields[key]
		switch {
		case !f.set:
		case key == "sidebar" && fields[oldSidebarKey].set:
			c.at(f.line, "sidebar is written twice: %s is its old name, so keep only sidebar", oldSidebarKey)
		default:
			if err := f.value.Decode(&app.Rail); err != nil || f.value.Tag != "!!bool" {
				c.at(f.line, "%s is true or false", key)
			}
		}
	}
	app.Order = c.order(fields["order"])

	sort.SliceStable(c.problems, func(i, j int) bool { return c.problems[i].Line < c.problems[j].Line })
	return app, c.problems
}

type field struct {
	line  int
	value *yaml.Node
	set   bool
}

type checker struct {
	path     string
	problems []Problem
}

func (c *checker) at(line int, format string, args ...any) {
	c.problems = append(c.problems, Problem{Path: c.path, Line: line, Message: fmt.Sprintf(format, args...)})
}

func (c *checker) mapping(node *yaml.Node, known []string, takes string) map[string]field {
	fields := map[string]field{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch {
		case !slices.Contains(known, key.Value):
			c.at(key.Line, "unknown key %q: %s", key.Value, takes)
		case fields[key.Value].set:
			c.at(key.Line, "%s is written twice", key.Value)
		default:
			fields[key.Value] = field{line: key.Line, value: value, set: true}
		}
	}
	return fields
}

func (c *checker) text(f field, what string) (string, bool) {
	if f.value.Kind != yaml.ScalarNode || f.value.Tag != "!!str" {
		c.at(f.line, "%s is text", what)
		return "", false
	}
	return strings.TrimSpace(f.value.Value), true
}

func (c *checker) format(f field) {
	if !f.set {
		c.at(0, "format is missing: write format: %d", Format)
		return
	}
	var got int
	if err := f.value.Decode(&got); err != nil || got != Format {
		c.at(f.line, "format %s is not one this CLI reads: it reads format %d", f.value.Value, Format)
	}
}

func (c *checker) name(f field, want string) string {
	if !f.set {
		c.at(0, "name is missing: write name: %s", want)
		return want
	}
	got, ok := c.text(f, "name")
	switch {
	case !ok:
	case !ValidName(got):
		c.at(f.line, "name %q: use lower case letters, digits and dashes, starting with a letter, at most %d", got, NameMax)
	case got != want:
		c.at(f.line, "name %q does not match where the app lives: it is %q there", got, want)
	}
	return got
}

func (c *checker) title(f field) string {
	if !f.set {
		c.at(0, "title is missing: it is what the sidebar calls the app")
		return ""
	}
	got, ok := c.text(f, "title")
	switch {
	case !ok:
	case got == "":
		c.at(f.line, "title is empty: it is what the sidebar calls the app")
	case utf8.RuneCountInString(got) > TitleMax:
		c.at(f.line, "title is %d characters long: at most %d", utf8.RuneCountInString(got), TitleMax)
	}
	return got
}

func (c *checker) icon(f field) string {
	if !f.set {
		return ""
	}
	got, ok := c.text(f, "icon")
	if ok && got != "" && !iconPattern.MatchString(got) {
		c.at(f.line, "icon %q is not an SF Symbol name, such as globe or bubble.left.and.bubble.right", got)
	}
	return got
}

func (c *checker) order(f field) int {
	if !f.set {
		return 0
	}
	var got int
	if err := f.value.Decode(&got); err != nil || f.value.Tag != "!!int" || got < 0 || got > OrderMax {
		c.at(f.line, "order is a whole number from 0 to %d", OrderMax)
		return 0
	}
	return got
}

func (c *checker) screen(f field) Screen {
	if !f.set {
		c.at(0, "screen is missing: write screen: {kind: web, url: https://example.com}")
		return Screen{}
	}
	if f.value.Kind != yaml.MappingNode {
		c.at(f.line, "screen is a mapping with a kind: %s", kindList())
		return Screen{}
	}
	var kind string
	for i := 0; i+1 < len(f.value.Content); i += 2 {
		if f.value.Content[i].Value == "kind" {
			kind = strings.TrimSpace(f.value.Content[i+1].Value)
		}
	}
	if kind == KindViews {
		views, problems := parseViews(c.path, f.value)
		c.problems = append(c.problems, problems...)
		return Screen{Kind: kind, Views: views, node: f.value}
	}
	known, ok := screenFields[kind]
	if !ok {
		if kind == "" {
			c.at(f.line, "screen.kind is missing: %s", kindList())
		} else {
			c.at(f.line, "screen.kind %q is not one this CLI knows: %s", kind, kindList())
		}
		return Screen{}
	}
	fields := c.mapping(f.value, known, "a "+kind+" screen takes "+strings.Join(known, ", "))
	screen := Screen{Kind: kind}
	switch kind {
	case KindWeb:
		screen.URL = c.url(fields["url"], f.line)
		if p := fields["profile"]; p.set {
			got, ok := c.text(p, "screen.profile")
			if ok && !uuidPattern.MatchString(got) {
				c.at(p.line, "screen.profile %q is not a lower case UUID: `devmachine apps add` writes one", got)
			}
			screen.Profile = got
		}
		if p := fields["chrome"]; p.set {
			var chrome bool
			if err := p.value.Decode(&chrome); err != nil || p.value.Tag != "!!bool" {
				c.at(p.line, "screen.chrome is true or false")
			} else {
				screen.Chrome = &chrome
			}
		}
	case KindBoard:
		if p := fields["page"]; p.set {
			got, ok := c.text(p, "screen.page")
			if ok && !ValidPage(got) {
				c.at(p.line, "screen.page %q: use lower case letters, digits and dashes, at most %d, and not %q",
					got, widgets.MaxPageName, BoardSurface)
			}
			screen.Page = got
		}
	}
	return screen
}

func (c *checker) url(f field, screenLine int) string {
	if !f.set {
		c.at(screenLine, "screen.url is missing: the address a web screen opens on")
		return ""
	}
	got, ok := c.text(f, "screen.url")
	if !ok {
		return ""
	}
	if problem := URLProblem(got); problem != "" {
		c.at(f.line, "screen.url %q %s", got, problem)
	}
	return got
}

// URLProblem says what keeps raw from being the address of a web screen, or
// "" when nothing does.
func URLProblem(raw string) string {
	parsed, err := url.Parse(raw)
	switch {
	case err != nil:
		return "does not read as an address"
	case parsed.Scheme != "http" && parsed.Scheme != "https":
		return "must start with https:// or http://"
	case parsed.Hostname() == "":
		return "names no host"
	case parsed.User != nil:
		return "must not carry a user or a password"
	}
	return ""
}

// NewProfile is a random UUID for a web screen's cookies and storage.
func NewProfile() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("making a profile: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	return formatUUID(b), nil
}

// profileNamespace is the fixed namespace DerivedProfile hashes under.
var profileNamespace = [16]byte{0x8b, 0x2f, 0x7c, 0x0e, 0x51, 0x9a, 0x4d, 0x36, 0xa1, 0x64, 0x2d, 0x0f, 0x93, 0x5e, 0x7b, 0x18}

// DerivedProfile is the profile of a web screen that wrote none: the same
// UUID for the same id every time, so a package's app keeps its login without
// the package having to invent an identity for each person who installs it.
func DerivedProfile(id string) string {
	h := sha1.New()
	h.Write(profileNamespace[:])
	h.Write([]byte(id))
	var b [16]byte
	copy(b[:], h.Sum(nil))
	b[6] = b[6]&0x0f | 0x50
	return formatUUID(b)
}

func formatUUID(b [16]byte) string {
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Encode writes app in the key order the reference documents.
func Encode(app App) ([]byte, error) {
	text := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	number := func(v int) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(v)}
	}
	boolean := func(v bool) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(v)}
	}
	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	add := func(to *yaml.Node, key string, value *yaml.Node) {
		to.Content = append(to.Content, text(key), value)
	}
	add(root, "format", number(Format))
	add(root, "name", text(app.Name))
	add(root, "title", text(app.Title))
	if app.Summary != "" {
		add(root, "summary", text(app.Summary))
	}
	if app.Icon != "" {
		add(root, "icon", text(app.Icon))
	}
	add(root, "sidebar", boolean(app.Rail))
	add(root, "order", number(app.Order))
	screen := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if app.Screen.Kind == KindViews && app.Screen.node != nil {
		screen = app.Screen.node
	} else {
		add(screen, "kind", text(app.Screen.Kind))
	}
	switch app.Screen.Kind {
	case KindWeb:
		add(screen, "url", text(app.Screen.URL))
		if app.Screen.Profile != "" {
			add(screen, "profile", text(app.Screen.Profile))
		}
		if app.Screen.Chrome != nil {
			add(screen, "chrome", boolean(*app.Screen.Chrome))
		}
	case KindBoard:
		if app.Screen.Page != "" {
			add(screen, "page", text(app.Screen.Page))
		}
	}
	add(root, "screen", screen)

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, fmt.Errorf("writing the app: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("writing the app: %w", err)
	}
	return out.Bytes(), nil
}

// Dir is where your own apps live.
func Dir(configDir string) string { return filepath.Join(configDir, "apps") }

// Path is the file of one of your own apps.
func Path(configDir, name string) string { return filepath.Join(Dir(configDir), name+Extension) }

// Write puts app at its place in <config>/apps, atomically. It refuses an
// app that would not read back.
func Write(configDir string, app App) error {
	path := Path(configDir, app.Name)
	body, err := Encode(app)
	if err != nil {
		return err
	}
	if _, problems := Parse(body, path, app.Name); len(problems) > 0 {
		return fmt.Errorf("%s", problems[0].Message)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
