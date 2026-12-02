package themes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFixture(t *testing.T, parts ...string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(append([]string{"testdata"}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// harbor is the example theme, the starting point of every broken one.
func harbor(t *testing.T) string {
	t.Helper()
	return readFixture(t, "packages", "acme-look", "themes", "harbor.yml")
}

func parseHarbor(t *testing.T, body string) (Theme, []Problem) {
	t.Helper()
	return Parse([]byte(body), filepath.Join("themes", "harbor.yml"))
}

// lineOf is the 1-based line of the first line of body holding text.
func lineOf(t *testing.T, body, text string) int {
	t.Helper()
	for i, line := range strings.Split(body, "\n") {
		if strings.Contains(line, text) {
			return i + 1
		}
	}
	t.Fatalf("%q is not in the theme", text)
	return 0
}

// only expects exactly one problem, about want, on the line holding at.
func only(t *testing.T, body string, problems []Problem, want, at string) {
	t.Helper()
	if len(problems) != 1 || !strings.Contains(problems[0].Message, want) {
		t.Fatalf("want one problem about %q, got %#v", want, problems)
	}
	line := 0
	if at != "" {
		line = lineOf(t, body, at)
	}
	if problems[0].Line != line {
		t.Fatalf("want line %d, got %#v", line, problems[0])
	}
}

func TestTheBuiltInThemesHaveNoProblem(t *testing.T) {
	for _, name := range []string{"obsidian", "daylight", "campfire"} {
		theme, problems := Load(filepath.Join("testdata", "builtin", name+".yml"))
		if len(problems) != 0 {
			t.Errorf("%s: %v", name, problems)
		}
		if theme.Name != name || len(theme.Colors) != len(CurrentContract().Colors) || theme.Terminal == nil || len(theme.Syntax) != 9 {
			t.Errorf("%s read as %+v", name, theme)
		}
	}
}

func TestTheExampleThemeReadsWholeWithDefaults(t *testing.T) {
	theme, problems := parseHarbor(t, harbor(t))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if theme.Title != "Harbor" || theme.Appearance != AppearanceDark || theme.Syntax != nil {
		t.Fatalf("got %+v", theme)
	}
	if theme.Colors["glass"].String() != "#111A2480" || theme.Colors["content"].String() != "#111A24" {
		t.Fatalf("got %v", theme.Colors)
	}
	if theme.Radii["control"] != 6 || theme.Radii["card"] != 14 || theme.Radii["panel"] != 14 || theme.Radii["key_cap"] != 5 || len(theme.Radii) != 10 {
		t.Fatalf("got %v", theme.Radii)
	}
	if len(theme.Terminal.ANSI) != 16 || theme.Terminal.Cursor.String() != "#4FD1B5" {
		t.Fatalf("got %+v", theme.Terminal)
	}
}

func TestEachRuleNamesItsLine(t *testing.T) {
	base := harbor(t)
	for name, c := range map[string]struct {
		from, to, want, at string
	}{
		"unknown key":        {"appearance: dark", "appearance: dark\nfont: Example", `unknown key "font"`, "font: Example"},
		"written twice":      {"appearance: dark", "appearance: dark\ntitle: Again", "title is written twice", "title: Again"},
		"unsupported format": {"format: 1", "format: 2", "format is 2: this CLI reads 1", "format: 2"},
		"format as text":     {"format: 1", `format: "1"`, `format is "1": this CLI reads 1`, "format:"},
		"missing format":     {"format: 1\n", "", "format is missing", ""},
		"name and file":      {"name: harbor", "name: dock", `name is "dock" but the file is harbor.yml`, "name: dock"},
		"name shape":         {"name: harbor", "name: Harbor_1", `name "Harbor_1" must be lower-case`, "name: Harbor_1"},
		"missing title":      {"title: Harbor\n", "", "title is missing", ""},
		"long title":         {"title: Harbor", "title: " + strings.Repeat("a", 41), "title is 41 characters long: keep it to 40", "title: aaa"},
		"appearance":         {"appearance: dark", "appearance: dim", `appearance is "dim": write dark or light`, "appearance: dim"},
		"missing token":      {"  muted: \"#8B9BAD\"\n", "", "colors lacks muted", "colors:"},
		"unknown token":      {"  shade: \"#000000\"", "  shade: \"#000000\"\n  shadow: \"#000000\"", `unknown key "shadow"`, "shadow:"},
		"bad hex":            {`link: "#7CC4FF"`, `link: "#7CC4F"`, `link is "#7CC4F": write it as "#RRGGBB" or "#RRGGBBAA"`, "link:"},
		"a colour name":      {`link: "#7CC4FF"`, `link: blue`, `link is "blue"`, "link:"},
		"not opaque":         {`content: "#111A24"`, `content: "#111A24CC"`, "content must be opaque", "content:"},
		"radius range":       {"control: 6", "control: 41", "radius control is 41: keep it from 0 to 40", "control: 41"},
		"radius not number":  {"control: 6", "control: round", `radius control is "round": write a number of points`, "control: round"},
		"unknown radius":     {"control: 6", "button: 6", `unknown key "button"`, "button: 6"},
		"ansi length":        {"    - \"#F2F6FA\"\n", "", "terminal.ansi is 15 long: list exactly 16 colours", "ansi:"},
		"ansi colour":        {`    - "#F2F6FA"`, `    - white`, `terminal.ansi[15] is "white"`, "- white"},
		"terminal partial":   {"  cursor: \"#4FD1B5\"\n", "", "terminal lacks cursor", "terminal:"},
		"terminal opaque":    {"  background: \"#111A24\"\n  cursor", "  background: \"#111A2480\"\n  cursor", "terminal.background must be opaque", "background: \"#111A2480\""},
		"text contrast":      {`muted: "#8B9BAD"`, `muted: "#44505C"`, "muted on content has a contrast of 2.1: keep it at 4.5 or more", "muted:"},
		"status contrast":    {`danger: "#FF7A85"`, `danger: "#3A1F26"`, "danger on content has a contrast of 1.1: keep it at 3.0 or more", "danger:"},
		"terminal contrast":  {`foreground: "#CAD5E0"`, `foreground: "#44505C"`, "terminal.foreground on terminal.background has a contrast of 2.1", "foreground:"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(base, c.from) {
				t.Fatalf("%q is not in the example", c.from)
			}
			body := strings.Replace(base, c.from, c.to, 1)
			_, problems := parseHarbor(t, body)
			if name == "text contrast" {
				// muted is checked on three surfaces, each its own problem.
				if len(problems) != 3 {
					t.Fatalf("got %#v", problems)
				}
				problems = problems[:1]
			}
			only(t, body, problems, c.want, c.at)
		})
	}
}

func TestATranslucentForegroundIsLaidOverItsBackgroundFirst(t *testing.T) {
	base := harbor(t)
	body := strings.Replace(base, `link: "#7CC4FF"`, `link: "#7CC4FF40"`, 1)
	_, problems := parseHarbor(t, body)
	only(t, body, problems, "link on content has a contrast of", "link:")
}

func TestSyntaxIsWholeOrLeftOut(t *testing.T) {
	body := harbor(t) + "syntax:\n  text: \"#CAD5E0\"\n  colour: \"#CAD5E0\"\n"
	_, problems := parseHarbor(t, body)
	if len(problems) != 2 || !strings.Contains(problems[0].Message, "syntax lacks comment, keyword") ||
		!strings.Contains(problems[1].Message, `unknown key "colour"`) {
		t.Fatalf("got %#v", problems)
	}
	if problems[0].Line != lineOf(t, body, "syntax:") || problems[1].Line != lineOf(t, body, "colour:") {
		t.Fatalf("got %#v", problems)
	}
}

func TestEveryProblemIsReportedAtOnce(t *testing.T) {
	body := strings.NewReplacer("format: 1", "format: 3", "appearance: dark", "appearance: dusk", `link: "#7CC4FF"`, "link: sky").Replace(harbor(t))
	_, problems := parseHarbor(t, body)
	if len(problems) != 3 {
		t.Fatalf("got %#v", problems)
	}
}

func TestAFileThatIsNotAThemeSaysSo(t *testing.T) {
	for body, want := range map[string]string{
		"- a\n- b\n":   "a theme is a mapping",
		"":             "a theme is a mapping",
		"format: [1\n": "parsing the theme",
	} {
		_, problems := parseHarbor(t, body)
		if len(problems) != 1 || !strings.Contains(problems[0].Message, want) {
			t.Errorf("%q: got %#v", body, problems)
		}
	}
	if _, problems := Load(filepath.Join(t.TempDir(), "gone.yml")); len(problems) != 1 || !strings.Contains(problems[0].Message, "reading the theme") {
		t.Fatalf("got %#v", problems)
	}
}

func TestAProblemPrintsItsPathAndLine(t *testing.T) {
	if got := (Problem{Path: "themes/harbor.yml", Line: 12, Message: "wrong"}).Error(); got != "themes/harbor.yml:12: wrong" {
		t.Fatal(got)
	}
	if got := (Problem{Path: "themes", Message: "wrong"}).Error(); got != "themes: wrong" {
		t.Fatal(got)
	}
}
