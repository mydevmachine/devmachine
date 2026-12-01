package themes

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadAll reads every theme in root, the themes folder of a package: each
// .yml file directly inside is one theme. A theme with a problem is left out
// of the list and its problems are returned, so one broken theme never hides
// the others.
func LoadAll(root string) ([]Theme, []Problem) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, []Problem{{Path: root, Message: fmt.Sprintf("the themes folder is not there: %v", err)}}
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, []Problem{{Path: root, Message: "the themes folder must be a real folder, not a link or a file"}}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, []Problem{{Path: root, Message: fmt.Sprintf("reading the themes folder: %v", err)}}
	}

	var found []Theme
	var problems []Problem
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if !strings.HasSuffix(entry.Name(), Extension) {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			problems = append(problems, Problem{Path: path, Message: "a theme must not be a link: it has to stay inside its package"})
			continue
		}
		if entry.IsDir() {
			continue
		}
		theme, themeProblems := Load(path)
		if len(themeProblems) > 0 {
			problems = append(problems, themeProblems...)
			continue
		}
		found = append(found, theme)
	}
	if len(found) == 0 && len(problems) == 0 {
		problems = append(problems, Problem{Path: root, Message: "the themes folder holds no " + Extension + " theme"})
	}
	return found, problems
}
