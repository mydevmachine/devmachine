package apps

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mydevmachine/devmachine/internal/widgets"
)

// LoadOwn reads every app in <config>/apps: each .yml file directly inside
// is one app. A missing folder is no apps, not a problem. An app with a
// problem is left out and its problems are returned, so one broken app never
// hides the others.
func LoadOwn(configDir string) ([]App, []Problem) {
	root := Dir(configDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []Problem{{Path: root, Message: fmt.Sprintf("reading the apps folder: %v", err)}}
	}
	var found []App
	var problems []Problem
	for _, entry := range entries {
		name, isApp := strings.CutSuffix(entry.Name(), Extension)
		if entry.IsDir() || !isApp || name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if entry.Type()&os.ModeSymlink != 0 {
			problems = append(problems, Problem{Path: path, Message: "an app must not be a link"})
			continue
		}
		app, appProblems := Load(path, name)
		if len(appProblems) > 0 {
			problems = append(problems, appProblems...)
			continue
		}
		found = append(found, app)
	}
	return found, problems
}

// PackagePage is the page of Home a package's board app opens when it writes
// none: the package's name before the app's, so two packages never land on
// the same page.
func PackagePage(pkg, app string) string {
	return strings.ReplaceAll(pkg, "_", "-") + "-" + app
}

// BoardPage is the page a board app opens: the one it writes, else fallback.
// ok is false when that is not a page `widgets add --page` can reach.
func BoardPage(app App, fallback string) (page string, ok bool) {
	page = app.Screen.Page
	if page == "" {
		page = fallback
	}
	return page, ValidPage(page)
}

// LoadAll reads every app in root, the apps folder of the package pkg: each
// direct child folder holding an app.yml is one app. A package's web screen
// writes no profile, and the board beside a board app has to read as a page
// of Home.
func LoadAll(pkg, root string) ([]App, []Problem) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, []Problem{{Path: root, Message: fmt.Sprintf("the apps folder is not there: %v", err)}}
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, []Problem{{Path: root, Message: "the apps folder must be a real folder, not a link or a file"}}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, []Problem{{Path: root, Message: fmt.Sprintf("reading the apps folder: %v", err)}}
	}

	var found []App
	var problems []Problem
	for _, entry := range entries {
		dir := filepath.Join(root, entry.Name())
		if entry.Type()&os.ModeSymlink != 0 {
			problems = append(problems, Problem{Path: dir, Message: "an app folder must not be a link: it has to stay inside its package"})
			continue
		}
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, FileName)
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if !info.Mode().IsRegular() {
			problems = append(problems, Problem{Path: path, Message: FileName + " must be a real file, not a link or a folder: it has to stay inside its package"})
			continue
		}
		app, appProblems := Load(path, entry.Name())
		if page, ok := BoardPage(app, PackagePage(pkg, app.Name)); app.Screen.Kind == KindBoard && app.Screen.Page == "" && !ok {
			appProblems = append(appProblems, Problem{Path: path, Message: fmt.Sprintf(
				"its page would be %q, which is longer than %d: write a shorter screen.page", page, widgets.MaxPageName)})
		}
		if app.Screen.Profile != "" {
			appProblems = append(appProblems, Problem{Path: path,
				Message: "screen.profile is not written in a package: each person's is made from the app's name"})
		}
		appProblems = append(appProblems, shippedBoardProblems(app)...)
		if len(appProblems) > 0 {
			problems = append(problems, appProblems...)
			continue
		}
		found = append(found, app)
	}
	if len(found) == 0 && len(problems) == 0 {
		problems = append(problems, Problem{Path: root, Message: "the apps folder holds no folder with an " + FileName})
	}
	return found, problems
}

// ShippedBoard is the board a package ships beside app, and false when it
// ships none.
func ShippedBoard(app App) (string, bool) {
	if app.Screen.Kind != KindBoard {
		return "", false
	}
	path := filepath.Join(filepath.Dir(app.Path), BoardFileName)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return path, true
}

// shippedBoardProblems checks the shape of the board beside a board app. The
// widgets it names are resolved when the board is opened: a package is
// checked alone, without the catalog its board draws from.
func shippedBoardProblems(app App) []Problem {
	path := filepath.Join(filepath.Dir(app.Path), BoardFileName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if app.Screen.Kind != KindBoard {
		return []Problem{{Path: path, Message: "only a board app ships a " + BoardFileName + ": this screen is " + app.Screen.Kind}}
	}
	if err != nil || !info.Mode().IsRegular() {
		return []Problem{{Path: path, Message: BoardFileName + " must be a real file, not a link or a folder"}}
	}
	board, _, boardProblems, err := widgets.ReadBoard(path)
	if err != nil {
		return []Problem{{Path: path, Message: err.Error()}}
	}
	problems := make([]Problem, 0, len(boardProblems)+1)
	for _, p := range boardProblems {
		problems = append(problems, Problem{Path: p.Path, Line: p.Line, Message: p.Message})
	}
	if len(boardProblems) == 0 && board.Surface != BoardSurface {
		problems = append(problems, Problem{Path: path,
			Message: fmt.Sprintf("surface %q: a board app is a page of Home, so its board says surface: %s", board.Surface, BoardSurface)})
	}
	return problems
}
