package themes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// writeGolden rewrites a golden file when UPDATE_GOLDEN is set, as the app
// vendors a copy of each: two spaces, a trailing newline.
func writeGolden(t *testing.T, name string, value any) {
	t.Helper()
	if os.Getenv("UPDATE_GOLDEN") == "" {
		return
	}
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("testdata", name), append(body, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sameAsGolden(t *testing.T, name string, value any) {
	t.Helper()
	writeGolden(t, name, value)
	golden, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	ours, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(golden, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(ours, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("testdata/%s, which the app vendors, drifted: run the tests with UPDATE_GOLDEN=1 and copy it to the app\nwant %v\ngot  %v", name, want, got)
	}
}

func TestContractMatchesTheGoldenFile(t *testing.T) {
	sameAsGolden(t, "contract.json", CurrentContract())
}

func TestContractIsAFreshCopyEachTime(t *testing.T) {
	first := CurrentContract()
	first.Colors[0].Name = "changed"
	first.Syntax[0] = "changed"
	if c := CurrentContract(); c.Colors[0].Name != "content" || c.Syntax[0] != "text" {
		t.Fatalf("got %+v", c)
	}
}

func TestEveryContrastRuleNamesATokenTheFormatHas(t *testing.T) {
	c := CurrentContract()
	known := []string{}
	for _, token := range c.Colors {
		known = append(known, token.Name)
	}
	for _, name := range c.Terminal.Colors {
		known = append(known, terminalPrefix+name)
	}
	opaque := map[string]bool{terminalPrefix + "background": true}
	for _, token := range c.Colors {
		opaque[token.Name] = token.Opaque
	}
	for _, rule := range c.Contrast {
		if !slices.Contains(known, rule.Foreground) || !slices.Contains(known, rule.Background) {
			t.Errorf("rule %+v names a token the format lacks", rule)
		}
		if !opaque[rule.Background] {
			t.Errorf("rule %+v measures against %s, which may be translucent", rule, rule.Background)
		}
	}
}

func TestTheReferenceListsEveryToken(t *testing.T) {
	text := ReferenceTables()
	c := CurrentContract()
	for _, token := range c.Colors {
		if !strings.Contains(text, "| `"+token.Name+"` | "+token.Summary) {
			t.Errorf("colour %s is missing", token.Name)
		}
	}
	for _, token := range c.Radii {
		if !strings.Contains(text, "| `"+token.Name+"` | ") {
			t.Errorf("radius %s is missing", token.Name)
		}
	}
	for _, want := range []string{"Theme format **1**", "| `key_cap` | 5 |", "| `text` | `content` | 4.5 |", "| `code` | `content` | 3 |", "a list of 16 colours"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from\n%s", want, text)
		}
	}
}

func TestTheManualHoldsWhatTheSchemaPrints(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "theme-format.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), strings.TrimSpace(ReferenceTables())) {
		t.Fatal("docs/reference/theme-format.md no longer holds what `devmachine themes schema` prints: paste it between the markers")
	}
}

func TestTheManualShowsTheExampleTheme(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "theme-format.md"))
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile(filepath.Join("testdata", "packages", "acme-look", "themes", "harbor.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), strings.TrimSpace(string(example))) {
		t.Fatal("docs/reference/theme-format.md no longer shows testdata/packages/acme-look/themes/harbor.yml")
	}
}
