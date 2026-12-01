package themes

import (
	"fmt"
	"strconv"
	"strings"
)

// ReferenceTables is the format as text: what `themes schema` prints.
func ReferenceTables() string {
	c := CurrentContract()
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

	line("Theme format **%d**. A colour is written %s; appearance is %s.",
		c.Format, c.ColorSyntax, "`"+strings.Join(c.Appearances, "` or `")+"`")
	line("")
	line("### Colours")
	line("")
	line("Every one is required.")
	line("")
	line("| Token | What it colours | Alpha |")
	line("| --- | --- | --- |")
	for _, token := range c.Colors {
		alpha := "allowed"
		if token.Opaque {
			alpha = "none: it must be opaque"
		}
		line("| `%s` | %s | %s |", token.Name, token.Summary, alpha)
	}
	line("")
	line("### Radii")
	line("")
	line("Optional, each from %s to %s points.", number(c.RadiusRange[0]), number(c.RadiusRange[1]))
	line("")
	line("| Radius | Default |")
	line("| --- | --- |")
	for _, token := range c.Radii {
		line("| `%s` | %s |", token.Name, number(token.Default))
	}
	line("")
	line("### Terminal")
	line("")
	line("Optional; given whole or not at all: %s, and `ansi`, a list of %d colours.",
		"`"+strings.Join(c.Terminal.Colors, "`, `")+"`", c.Terminal.ANSI)
	line("")
	line("### Syntax")
	line("")
	line("Optional; given whole or not at all: %s.", "`"+strings.Join(c.Syntax, "`, `")+"`")
	line("")
	line("### Contrast")
	line("")
	line("| Foreground | Background | At least |")
	line("| --- | --- | --- |")
	for _, rule := range c.Contrast {
		line("| `%s` | `%s` | %s |", rule.Foreground, rule.Background, number(rule.Minimum))
	}
	return b.String()
}
