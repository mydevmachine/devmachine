package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mydevmachine/devmachine/internal/widgets"
)

func TestTheLibraryAnswersEveryBoardAndPage(t *testing.T) {
	dir := writeConfigDir(t, twoMacsConfig)
	writeFile(t, widgets.BoardPath(dir, "home"), "format: 1\nsurface: home\nwidgets:\n  - id: clock\n    type: core/clock\n    frame: {x: 0, y: 0, w: 160, h: 160}\n")
	writeFile(t, widgets.PagePath(dir, "home", "monitor"), "format: 1\nsurface: home\nwidgets: []\n")
	b := serveBackend{opts: &options{configDir: dir}}
	v, err := b.Boards(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(v)
	var got []struct {
		Surface string `json:"surface"`
		Page    string `json:"page"`
		Board   struct {
			Widgets []struct {
				ID string `json:"id"`
			} `json:"widgets"`
		} `json:"board"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Surface != "home" || got[0].Page != "" || got[0].Board.Widgets[0].ID != "clock" ||
		got[1].Page != "monitor" {
		t.Fatalf("boards = %s", body)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
