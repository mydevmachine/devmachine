package apps

import (
	"fmt"
	"strings"
)

// ReferenceTables is the format as text: what `apps schema` prints.
func ReferenceTables() string {
	c := CurrentContract()
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	row := func(f Field) {
		required := "no"
		if f.Required {
			required = "yes"
		}
		fallback := f.Default
		if fallback == "" {
			fallback = "—"
		}
		line("| `%s` | %s | %s | %s | %s |", f.Name, f.Type, required, fallback, f.Summary)
	}
	header := func() {
		line("| Key | Type | Required | Default | What it is |")
		line("| --- | --- | --- | --- | --- |")
	}

	line("App format **%d**. A name is lower case letters, digits and dashes, at most %d; a title is at most %d characters.",
		c.Format, c.NameMax, c.TitleMax)
	line("")
	line("### Keys")
	line("")
	header()
	for _, f := range c.Fields {
		row(f)
	}
	for _, screen := range c.Screens {
		line("")
		line("### `screen.kind: %s`", screen.Kind)
		line("")
		line("%s. Where only a symbol fits it is drawn as `%s`.", strings.ToUpper(screen.Summary[:1])+screen.Summary[1:], screen.Icon)
		line("")
		header()
		for _, f := range screen.Fields {
			row(f)
		}
	}
	v := c.Views
	line("")
	line("## The parts of a views screen")
	for _, part := range v.Parts {
		line("")
		line("### %s", part.Name)
		line("")
		line("%s.", strings.ToUpper(part.Summary[:1])+part.Summary[1:])
		line("")
		header()
		for _, f := range part.Fields {
			row(f)
		}
	}
	line("")
	line("### Text and conditions")
	line("")
	line("%s", v.Substitution)
	line("")
	line("A `when` is one of: %s. There is nothing else: no and, no or, no arithmetic.", "`"+strings.Join(v.When, "`, `")+"`")
	line("")
	line("### What a command reads and prints")
	line("")
	line("%s", v.Source)
	line("")
	line("A command run by an action reads one JSON object on its input:")
	line("")
	header()
	for _, f := range v.Input {
		row(f)
	}
	line("")
	line("and prints one JSON object:")
	line("")
	header()
	for _, f := range v.Result {
		row(f)
	}
	return b.String()
}
