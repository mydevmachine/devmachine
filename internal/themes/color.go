package themes

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// ColorSyntax is how a theme writes a colour, as every message says it.
const ColorSyntax = "#RRGGBB or #RRGGBBAA"

var colorPattern = regexp.MustCompile(`^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// Color is one colour of a theme, in sRGB. A is 255 when the colour was
// written without an alpha.
type Color struct {
	R, G, B, A uint8
}

// ParseColor reads "#RRGGBB" or "#RRGGBBAA", alpha last, in either case.
func ParseColor(text string) (Color, bool) {
	if !colorPattern.MatchString(text) {
		return Color{}, false
	}
	part := func(at int) uint8 {
		value, _ := strconv.ParseUint(text[at:at+2], 16, 8)
		return uint8(value)
	}
	c := Color{R: part(1), G: part(3), B: part(5), A: 255}
	if len(text) == 9 {
		c.A = part(7)
	}
	return c, true
}

// Opaque says whether nothing shows through the colour.
func (c Color) Opaque() bool { return c.A == 255 }

// String is the colour as the catalog prints it: upper case, six digits when
// opaque and eight otherwise.
func (c Color) String() string {
	if c.Opaque() {
		return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02X%02X%02X%02X", c.R, c.G, c.B, c.A)
}

// MarshalJSON prints the normalized text.
func (c Color) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

// UnmarshalJSON reads what MarshalJSON prints.
func (c *Color) UnmarshalJSON(body []byte) error {
	var text string
	if err := json.Unmarshal(body, &text); err != nil {
		return fmt.Errorf("reading a colour: %w", err)
	}
	parsed, ok := ParseColor(strings.TrimSpace(text))
	if !ok {
		return fmt.Errorf("%q is not a colour: write it as %s", text, ColorSyntax)
	}
	*c = parsed
	return nil
}

// Contrast is the WCAG 2 contrast ratio of foreground drawn on background. A
// translucent foreground is laid over the background first; the background's
// own alpha is ignored.
func Contrast(foreground, background Color) float64 {
	alpha := float64(foreground.A) / 255
	mix := func(f, b uint8) float64 {
		return (float64(f)*alpha + float64(b)*(1-alpha)) / 255
	}
	front := luminance(mix(foreground.R, background.R), mix(foreground.G, background.G), mix(foreground.B, background.B))
	back := luminance(float64(background.R)/255, float64(background.G)/255, float64(background.B)/255)
	if front < back {
		front, back = back, front
	}
	return (front + 0.05) / (back + 0.05)
}

func luminance(r, g, b float64) float64 {
	linear := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}
