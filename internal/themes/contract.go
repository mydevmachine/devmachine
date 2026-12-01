package themes

// Format is the theme file format this CLI reads.
const Format = 1

// The appearances a theme can declare. It decides how the app draws what a
// theme has no token for: native controls and frosted materials.
const (
	AppearanceDark  = "dark"
	AppearanceLight = "light"
)

// NamePattern is what a theme's name, and so its file name, must match.
const NamePattern = `^[a-z][a-z0-9-]*$`

// TitleMax is how long a title may be, in characters.
const TitleMax = 40

// The range a corner radius may take, in points.
const (
	RadiusMin = 0
	RadiusMax = 40
)

// ANSIColors is how many colours a terminal palette lists.
const ANSIColors = 16

// ColorToken is one colour every theme gives.
type ColorToken struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	// Opaque tokens are surfaces something else is drawn on, so they take no
	// alpha.
	Opaque bool `json:"opaque"`
}

// RadiusToken is one corner radius, and what it is when a theme leaves it out.
type RadiusToken struct {
	Name    string  `json:"name"`
	Default float64 `json:"default"`
}

// TerminalContract is what a `terminal` block holds.
type TerminalContract struct {
	Colors []string `json:"colors"`
	ANSI   int      `json:"ansi"`
}

// ContrastRule is a pair of tokens that must stay readable.
type ContrastRule struct {
	Foreground string  `json:"foreground"`
	Background string  `json:"background"`
	Minimum    float64 `json:"minimum"`
}

// Contract is the theme format as data: what `themes schema --json` prints
// and what the app vendors to stay in step.
type Contract struct {
	Format      int              `json:"format"`
	Appearances []string         `json:"appearances"`
	NamePattern string           `json:"name_pattern"`
	ColorSyntax string           `json:"color_syntax"`
	Colors      []ColorToken     `json:"colors"`
	Radii       []RadiusToken    `json:"radii"`
	RadiusRange []float64        `json:"radius_range"`
	Terminal    TerminalContract `json:"terminal"`
	Syntax      []string         `json:"syntax"`
	Contrast    []ContrastRule   `json:"contrast"`
}

// The prefix a contrast rule uses for a colour of the terminal block.
const terminalPrefix = "terminal."

// CurrentContract returns a fresh copy of the format, so a caller cannot
// change what the next one reads.
func CurrentContract() Contract {
	c := Contract{
		Format:      Format,
		Appearances: []string{AppearanceDark, AppearanceLight},
		NamePattern: NamePattern,
		ColorSyntax: ColorSyntax,
		Colors: []ColorToken{
			{"content", "the center of the window", true},
			{"sidebar", "the sidebars", true},
			{"surface", "a raised card or composer", true},
			{"inset", "a recessed area such as a code block", true},
			{"glass", "the tint over a frosted card", false},
			{"ink", "the strongest text and the base of translucent overlays", false},
			{"text", "body text", false},
			{"muted", "secondary text", false},
			{"hover", "the tint under the pointer", false},
			{"selection", "the tint of a selected row", false},
			{"active", "the tint of a pressed or current control", false},
			{"stripe", "the tint of every other table row", false},
			{"band", "the tint that sets one area apart from the next", false},
			{"skeleton", "the tint of a placeholder while content loads", false},
			{"divider", "a hairline between areas", false},
			{"stroke", "the edge of a card or field", false},
			{"shade", "shadows and scrims", false},
			{"accent", "the primary action and selected controls", true},
			{"on_accent", "text on the accent", false},
			{"link", "links and file accents", false},
			{"success", "status: it worked", false},
			{"warning", "status: it needs attention", false},
			{"danger", "status: it failed, or it removes something", false},
			{"caution", "status: pending or changed", false},
			{"info", "status: running or informative", false},
			{"special", "status: merged, and other marks that are none of the above", false},
			{"code", "inline code", false},
			{"danger_fill", "a destructive button", true},
			{"on_danger", "text on a destructive button", false},
			{"wallpaper_dim", "laid over Home's wallpaper", false},
			{"on_wallpaper", "text drawn straight on the wallpaper", false},
			{"wallpaper_top", "the top of the gradient shown when there is no photo", true},
			{"wallpaper_bottom", "the bottom of the gradient shown when there is no photo", true},
		},
		Radii: []RadiusToken{
			{"terminal", 4}, {"key_cap", 5}, {"row", 6}, {"control", 7}, {"tile", 8},
			{"pill", 10}, {"toast", 12}, {"panel", 14}, {"card", 16}, {"bubble", 20},
		},
		RadiusRange: []float64{RadiusMin, RadiusMax},
		Terminal: TerminalContract{
			Colors: []string{"foreground", "background", "cursor", "selection"},
			ANSI:   ANSIColors,
		},
		Syntax: []string{"text", "comment", "keyword", "string", "number", "type", "function", "variable", "constant"},
	}
	text := func(foreground string, backgrounds ...string) {
		for _, background := range backgrounds {
			c.Contrast = append(c.Contrast, ContrastRule{foreground, background, 4.5})
		}
	}
	text("text", "content", "sidebar", "surface", "inset")
	text("ink", "content", "sidebar", "surface")
	text("muted", "content", "sidebar", "surface")
	text("link", "content")
	text("on_accent", "accent")
	text("on_danger", "danger_fill")
	text(terminalPrefix+"foreground", terminalPrefix+"background")
	for _, status := range []string{"success", "warning", "danger", "caution", "info", "special", "code"} {
		c.Contrast = append(c.Contrast, ContrastRule{status, "content", 3.0})
	}
	return c
}

// terminalOpaque are the terminal colours that take no alpha.
var terminalOpaque = map[string]bool{"background": true}
