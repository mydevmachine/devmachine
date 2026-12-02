package themes

import (
	"encoding/json"
	"math"
	"testing"
)

func TestParseColorReadsBothShapesInEitherCase(t *testing.T) {
	for text, want := range map[string]Color{
		"#0e0F11":   {0x0E, 0x0F, 0x11, 0xFF},
		"#FFFFFF14": {0xFF, 0xFF, 0xFF, 0x14},
	} {
		if got, ok := ParseColor(text); !ok || got != want {
			t.Errorf("%s read as %v %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "0E0F11", "#FFF", "#0E0F1", "#0E0F11F", "#GGGGGG", "red", " #0E0F11"} {
		if _, ok := ParseColor(text); ok {
			t.Errorf("%q must not read", text)
		}
	}
}

func TestAColorPrintsNormalized(t *testing.T) {
	for text, want := range map[string]string{"#0e0f11": "#0E0F11", "#0e0f11ff": "#0E0F11", "#ffffff14": "#FFFFFF14"} {
		c, _ := ParseColor(text)
		body, err := json.Marshal(c)
		if err != nil || string(body) != `"`+want+`"` {
			t.Errorf("%s printed as %s (%v)", text, body, err)
		}
		var back Color
		if err := json.Unmarshal(body, &back); err != nil || back != c {
			t.Errorf("%s read back as %v (%v)", body, back, err)
		}
	}
	var c Color
	if err := json.Unmarshal([]byte(`"blue"`), &c); err == nil {
		t.Fatal("a colour name must not read")
	}
}

func TestContrastFollowsWCAG(t *testing.T) {
	black, white := Color{0, 0, 0, 255}, Color{255, 255, 255, 255}
	if got := Contrast(white, black); math.Abs(got-21) > 0.001 {
		t.Fatalf("got %v", got)
	}
	if got := Contrast(black, white); math.Abs(got-21) > 0.001 {
		t.Fatalf("got %v", got)
	}
	grey := Color{0x76, 0x76, 0x76, 255}
	if got := Contrast(grey, white); math.Abs(got-4.54) > 0.01 {
		t.Fatalf("got %v", got)
	}
	// White at half strength over black is mid grey, not white.
	if got, want := Contrast(Color{255, 255, 255, 128}, black), Contrast(Color{128, 128, 128, 255}, black); math.Abs(got-want) > 0.01 {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := Contrast(Color{255, 255, 255, 0}, black); math.Abs(got-1) > 0.001 {
		t.Fatalf("got %v", got)
	}
}
