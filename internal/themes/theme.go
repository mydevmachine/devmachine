// Package themes reads, checks and lists the themes a package carries for the
// app: named colours, corner radii and, optionally, a terminal palette and
// syntax colours. A theme is data only; nothing in it runs.
package themes

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Extension is what makes a file in a themes folder a theme.
const Extension = ".yml"

// Problem is one thing wrong with a theme, and where it is.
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

// Terminal is the optional terminal palette of a theme.
type Terminal struct {
	Foreground Color   `json:"foreground"`
	Background Color   `json:"background"`
	Cursor     Color   `json:"cursor"`
	Selection  Color   `json:"selection"`
	ANSI       []Color `json:"ansi"`
}

// Theme is what a theme file holds, with every radius resolved.
type Theme struct {
	Name       string
	Title      string
	Summary    string
	Appearance string
	Colors     map[string]Color
	Radii      map[string]float64
	Terminal   *Terminal
	Syntax     map[string]Color

	// Path is the file the theme was read from.
	Path string
}

var (
	namePattern = regexp.MustCompile(NamePattern)
	topLevel    = []string{"format", "name", "title", "summary", "appearance", "colors", "radii", "terminal", "syntax"}
)

// Load reads and checks the theme file at path. The theme is only usable when
// no problem comes back.
func Load(path string) (Theme, []Problem) {
	body, err := os.ReadFile(path)
	if err != nil {
		return Theme{Path: path}, []Problem{{Path: path, Message: fmt.Sprintf("reading the theme: %v", err)}}
	}
	return Parse(body, path)
}

// Parse checks a theme's text; path names it in each problem and gives the
// file name the theme's own name must match.
func Parse(body []byte, path string) (Theme, []Problem) {
	theme := Theme{Path: path}
	var root yaml.Node
	if err := yaml.Unmarshal(body, &root); err != nil {
		return theme, []Problem{{Path: path, Message: fmt.Sprintf("parsing the theme: %v", err)}}
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return theme, []Problem{{Path: path, Message: "a theme is a mapping: it starts with format: 1"}}
	}
	c := &checker{path: path, contract: CurrentContract()}
	fields := c.mapping(root.Content[0], topLevel, "a theme takes "+strings.Join(topLevel, ", "))

	c.format(fields["format"])
	theme.Name = c.name(fields["name"])
	theme.Title = c.title(fields["title"])
	if node, ok := fields["summary"]; ok {
		theme.Summary, _ = c.text(node.value, "summary")
	}
	theme.Appearance = c.appearance(fields["appearance"])
	theme.Colors = c.colors(fields["colors"])
	theme.Radii = c.radii(fields["radii"])
	theme.Terminal = c.terminal(fields["terminal"])
	theme.Syntax = c.syntax(fields["syntax"])
	c.contrast(theme)

	sort.SliceStable(c.problems, func(i, j int) bool { return c.problems[i].Line < c.problems[j].Line })
	return theme, c.problems
}

// field is one key of a mapping: where it was written, and its value.
type field struct {
	line  int
	value *yaml.Node
	set   bool
}

type checker struct {
	path     string
	contract Contract
	problems []Problem
	// lines is where each colour that read was written, by token; a terminal
	// colour is under "terminal.<name>".
	lines map[string]int
}

func (c *checker) at(line int, format string, args ...any) {
	c.problems = append(c.problems, Problem{Path: c.path, Line: line, Message: fmt.Sprintf(format, args...)})
}

// mapping reads the keys of node, reporting each one that is unknown or
// written twice.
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

func (c *checker) text(node *yaml.Node, what string) (string, bool) {
	if node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
		c.at(node.Line, "%s must be text", what)
		return "", false
	}
	return strings.TrimSpace(node.Value), true
}

func (c *checker) format(f field) {
	if !f.set {
		c.at(0, "format is missing: write format: %d", Format)
		return
	}
	if f.value.Kind != yaml.ScalarNode || f.value.Tag != "!!int" || f.value.Value != strconv.Itoa(Format) {
		c.at(f.line, "format is %s: this CLI reads %d", shown(f.value), Format)
	}
}

func (c *checker) name(f field) string {
	stem := strings.TrimSuffix(filepath.Base(c.path), Extension)
	if !f.set {
		c.at(0, "name is missing: write name: %s", stem)
		return ""
	}
	name, ok := c.text(f.value, "name")
	if !ok {
		return ""
	}
	if !namePattern.MatchString(name) {
		c.at(f.line, "name %q must be lower-case letters, digits and dashes, starting with a letter", name)
		return name
	}
	if name != stem {
		c.at(f.line, "name is %q but the file is %s: they must match", name, filepath.Base(c.path))
	}
	return name
}

func (c *checker) title(f field) string {
	if !f.set {
		c.at(0, "title is missing: it is the name the app shows")
		return ""
	}
	title, ok := c.text(f.value, "title")
	switch {
	case !ok:
	case title == "":
		c.at(f.line, "title is empty: it is the name the app shows")
	case utf8.RuneCountInString(title) > TitleMax:
		c.at(f.line, "title is %d characters long: keep it to %d", utf8.RuneCountInString(title), TitleMax)
	}
	return title
}

func (c *checker) appearance(f field) string {
	if !f.set {
		c.at(0, "appearance is missing: write %s or %s", AppearanceDark, AppearanceLight)
		return ""
	}
	if f.value.Kind != yaml.ScalarNode || !slices.Contains(c.contract.Appearances, f.value.Value) {
		c.at(f.line, "appearance is %s: write %s or %s", shown(f.value), AppearanceDark, AppearanceLight)
		return ""
	}
	return f.value.Value
}

// color reads one colour, remembering its line under key for the contrast
// rules.
func (c *checker) color(node *yaml.Node, key, what string, opaque bool) (Color, bool) {
	var parsed Color
	ok := node.Kind == yaml.ScalarNode
	if ok {
		parsed, ok = ParseColor(strings.TrimSpace(node.Value))
	}
	if !ok {
		c.at(node.Line, "%s is %s: write it as \"#RRGGBB\" or \"#RRGGBBAA\"", what, shown(node))
		return Color{}, false
	}
	if opaque && !parsed.Opaque() {
		c.at(node.Line, "%s must be opaque, since other things are drawn on it: write it as \"#RRGGBB\"", what)
		return Color{}, false
	}
	if c.lines == nil {
		c.lines = map[string]int{}
	}
	if key != "" {
		c.lines[key] = node.Line
	}
	return parsed, true
}

func (c *checker) colors(f field) map[string]Color {
	if !f.set {
		c.at(0, "colors is missing: a theme gives every colour token")
		return nil
	}
	if f.value.Kind != yaml.MappingNode {
		c.at(f.line, "colors must be a mapping of token to colour")
		return nil
	}
	names := make([]string, 0, len(c.contract.Colors))
	opaque := map[string]bool{}
	for _, token := range c.contract.Colors {
		names = append(names, token.Name)
		opaque[token.Name] = token.Opaque
	}
	fields := c.mapping(f.value, names, "`devmachine themes schema` lists every colour token")
	out := map[string]Color{}
	var missing []string
	for _, name := range names {
		entry, ok := fields[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		if parsed, ok := c.color(entry.value, name, name, opaque[name]); ok {
			out[name] = parsed
		}
	}
	if len(missing) > 0 {
		c.at(f.line, "colors lacks %s: a theme gives every colour token", strings.Join(missing, ", "))
	}
	return out
}

// radii resolves every radius: the theme's own where it gives one, the
// format's default otherwise.
func (c *checker) radii(f field) map[string]float64 {
	out := map[string]float64{}
	names := make([]string, 0, len(c.contract.Radii))
	for _, token := range c.contract.Radii {
		names = append(names, token.Name)
		out[token.Name] = token.Default
	}
	if !f.set {
		return out
	}
	if f.value.Kind != yaml.MappingNode {
		c.at(f.line, "radii must be a mapping of name to points")
		return out
	}
	for name, entry := range c.mapping(f.value, names, "the radii are "+strings.Join(names, ", ")) {
		var points float64
		isNumber := entry.value.Kind == yaml.ScalarNode && (entry.value.Tag == "!!int" || entry.value.Tag == "!!float")
		if isNumber {
			isNumber = entry.value.Decode(&points) == nil
		}
		switch {
		case !isNumber:
			c.at(entry.value.Line, "radius %s is %s: write a number of points", name, shown(entry.value))
		case points < RadiusMin || points > RadiusMax:
			c.at(entry.value.Line, "radius %s is %s: keep it from %d to %d", name, shown(entry.value), RadiusMin, RadiusMax)
		default:
			out[name] = points
		}
	}
	return out
}

func (c *checker) terminal(f field) *Terminal {
	if !f.set {
		return nil
	}
	if f.value.Kind != yaml.MappingNode {
		c.at(f.line, "terminal must be a mapping")
		return nil
	}
	names := append(slices.Clone(c.contract.Terminal.Colors), "ansi")
	fields := c.mapping(f.value, names, "terminal takes "+strings.Join(names, ", "))
	before := len(c.problems)
	var missing []string
	read := map[string]Color{}
	for _, name := range c.contract.Terminal.Colors {
		entry, ok := fields[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		if parsed, ok := c.color(entry.value, terminalPrefix+name, terminalPrefix+name, terminalOpaque[name]); ok {
			read[name] = parsed
		}
	}
	var ansi []Color
	if entry, ok := fields["ansi"]; !ok {
		missing = append(missing, "ansi")
	} else if entry.value.Kind != yaml.SequenceNode || len(entry.value.Content) != c.contract.Terminal.ANSI {
		count := "not a list"
		if entry.value.Kind == yaml.SequenceNode {
			count = fmt.Sprintf("%d long", len(entry.value.Content))
		}
		c.at(entry.line, "terminal.ansi is %s: list exactly %d colours, the 8 normal ones then the 8 bright ones",
			count, c.contract.Terminal.ANSI)
	} else {
		for i, item := range entry.value.Content {
			if parsed, ok := c.color(item, "", fmt.Sprintf("terminal.ansi[%d]", i), false); ok {
				ansi = append(ansi, parsed)
			}
		}
	}
	if len(missing) > 0 {
		c.at(f.line, "terminal lacks %s: give the whole block or leave it out", strings.Join(missing, ", "))
	}
	if len(c.problems) > before {
		return nil
	}
	return &Terminal{Foreground: read["foreground"], Background: read["background"],
		Cursor: read["cursor"], Selection: read["selection"], ANSI: ansi}
}

func (c *checker) syntax(f field) map[string]Color {
	if !f.set {
		return nil
	}
	if f.value.Kind != yaml.MappingNode {
		c.at(f.line, "syntax must be a mapping")
		return nil
	}
	names := c.contract.Syntax
	fields := c.mapping(f.value, names, "syntax takes "+strings.Join(names, ", "))
	before := len(c.problems)
	out := map[string]Color{}
	var missing []string
	for _, name := range names {
		entry, ok := fields[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		if parsed, ok := c.color(entry.value, "", "syntax."+name, false); ok {
			out[name] = parsed
		}
	}
	if len(missing) > 0 {
		c.at(f.line, "syntax lacks %s: give the whole block or leave it out", strings.Join(missing, ", "))
	}
	if len(c.problems) > before {
		return nil
	}
	return out
}

// contrast applies each rule whose two colours read.
func (c *checker) contrast(theme Theme) {
	lookup := func(name string) (Color, bool) {
		if _, ok := c.lines[name]; !ok {
			return Color{}, false
		}
		if short, isTerminal := strings.CutPrefix(name, terminalPrefix); isTerminal {
			if theme.Terminal == nil {
				return Color{}, false
			}
			if short == "foreground" {
				return theme.Terminal.Foreground, true
			}
			return theme.Terminal.Background, true
		}
		color, ok := theme.Colors[name]
		return color, ok
	}
	for _, rule := range c.contract.Contrast {
		foreground, hasFront := lookup(rule.Foreground)
		background, hasBack := lookup(rule.Background)
		if !hasFront || !hasBack {
			continue
		}
		ratio := Contrast(foreground, background)
		if ratio < rule.Minimum {
			c.at(c.lines[rule.Foreground], "%s on %s has a contrast of %.1f: keep it at %.1f or more so it stays readable",
				rule.Foreground, rule.Background, math.Floor(ratio*10)/10, rule.Minimum)
		}
	}
}

// shown is a value as a message quotes it.
func shown(node *yaml.Node) string {
	switch node.Kind {
	case yaml.MappingNode:
		return "a mapping"
	case yaml.SequenceNode:
		return "a list"
	}
	if node.Tag == "!!null" || node.Value == "" {
		return "empty"
	}
	if node.Tag == "!!str" {
		return strconv.Quote(node.Value)
	}
	return node.Value
}
