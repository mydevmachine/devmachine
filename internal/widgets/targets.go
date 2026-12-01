package widgets

import (
	"fmt"
	"slices"
)

// TargetNames are the machines and workspaces config.yml declares.
type TargetNames struct {
	Machines   []string
	Workspaces []string
}

// UnknownTarget says which machine or workspace s names that names lacks, or
// "" when there is none. A name holding a template is not checked: it is only
// known once a copy of the widget fills it in.
func UnknownTarget(s Source, names TargetNames) string {
	return unknownTarget(s.Target, "source", names)
}

func unknownTarget(t Target, label string, names TargetNames) string {
	switch {
	case t.Machine != "" && !template.MatchString(t.Machine) && !slices.Contains(names.Machines, t.Machine):
		return fmt.Sprintf("%s.target names machine %q, which config.yml does not have", label, t.Machine)
	case t.Workspace != "" && !template.MatchString(t.Workspace) && !slices.Contains(names.Workspaces, t.Workspace):
		return fmt.Sprintf("%s.target names workspace %q, which config.yml does not have", label, t.Workspace)
	}
	return ""
}

// BoardTargetProblems is UnknownTarget for every widget written in board b,
// and for every command a press on its view runs.
// It stays apart from ValidateBoard on purpose: widgets add and remove must
// keep working on a board whose widget names a machine removed since.
func BoardTargetProblems(b Board, path string, names TargetNames) []Problem {
	var problems []Problem
	for _, w := range b.Widgets {
		if !w.Inline || w.Source == nil {
			continue
		}
		if message := UnknownTarget(*w.Source, names); message != "" {
			problems = append(problems, Problem{Path: path, Line: w.lineOf("source.target"), Message: w.ID + ": " + message})
		}
		if w.View == nil {
			continue
		}
		for _, named := range w.View.actions() {
			if message := unknownTarget(named.action.Target, named.label, names); message != "" {
				problems = append(problems, Problem{Path: path, Line: w.lineOf("view"), Message: w.ID + ": " + message})
			}
		}
	}
	return problems
}
