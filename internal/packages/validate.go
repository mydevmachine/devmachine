package packages

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mydevmachine/devmachine/internal/apps"
	"github.com/mydevmachine/devmachine/internal/skills"
	"github.com/mydevmachine/devmachine/internal/themes"
	"github.com/mydevmachine/devmachine/internal/widgets"
)

// Problem is one thing wrong with a package, and where it is.
type Problem struct {
	// File is relative to the package directory.
	File string `json:"file"`
	// Line is zero when the problem is not on a line.
	Line int    `json:"line,omitempty"`
	What string `json:"what"`
}

func (p Problem) Error() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.What)
	}
	return fmt.Sprintf("%s: %s", p.File, p.What)
}

// aptModule matches a task that calls apt directly.
//
// The rule that a package works beyond Debian stops being a convention
// somebody has to remember and becomes a validation error.
var aptModule = regexp.MustCompile(`^\s*(-\s*)?(ansible\.builtin\.)?(apt|apt_key|apt_repository)\s*:`)

var lowerName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

var returnField = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// The kinds a package can declare.
//
// A kind classifies always, and demands something only where a command
// consumes it. `dns` is consumed by `devmachine dns`, so it is a contract: a
// package declaring it answers a fixed set of commands, and needs an
// entrypoint to answer them with. `vpn` is a label and nothing reads it yet,
// so requiring an entrypoint would only stop a package saying what it is.
const (
	kindDNS = "dns"
	kindVPN = "vpn"
)

var knownKinds = []string{kindDNS, kindVPN}

// contractKinds are the kinds a command consumes, so they owe an entrypoint.
var contractKinds = []string{kindDNS}

var dnsCommands = []string{"zones", "list", "upsert", "delete", "help"}

// AnyCommand is what a package writes when its entrypoint takes anything.
const AnyCommand = "*"

// Validate returns everything wrong with the package in dir.
//
// It returns every problem rather than the first, because the caller is often
// a model correcting its own work: four problems in one answer is one round
// trip, four answers is four.
func Validate(dir string) ([]Problem, error) {
	m, err := ParseManifest(dir)
	if err != nil {
		return nil, err
	}

	var problems []Problem
	at := func(field, what string) {
		problems = append(problems, Problem{File: FileName, Line: m.Lines[field], What: what})
	}

	// The format is checked before anything else, and nothing else is reported
	// on top of it. Every other message assumes the fields mean what this CLI
	// thinks they mean, and that assumption is exactly what a format mismatch
	// breaks.
	switch {
	case m.Format == 0:
		at("format", fmt.Sprintf("every package needs `format`, and this CLI reads %s",
			joinInts(ReadableFormats)))
		return problems, nil
	case !slices.Contains(ReadableFormats, m.Format):
		at("format", fmt.Sprintf("format %d, and this CLI reads %s. Upgrade with `brew upgrade devmachine`",
			m.Format, joinInts(ReadableFormats)))
		return problems, nil
	}

	switch {
	case m.Name == "":
		at("name", "every package needs a `name`")
	case !lowerName.MatchString(m.Name):
		at("name", fmt.Sprintf("name %q: use lower case letters, digits, dashes and underscores", m.Name))
	case m.Name != filepath.Base(dir):
		at("name", fmt.Sprintf("name is %q but the directory is %q: a package is found by its directory",
			m.Name, filepath.Base(dir)))
	}

	if m.Scope != ScopeMachine && m.Scope != ScopeWorkspace {
		at("scope", fmt.Sprintf("scope must be %q or %q, got %q", ScopeMachine, ScopeWorkspace, m.Scope))
	}
	if strings.TrimSpace(m.Summary) == "" {
		at("summary", "every package needs a one-line `summary`: it is what `packages list` prints")
	}
	if m.Requires.CLI != "" {
		if _, err := ParseConstraint(m.Requires.CLI); err != nil {
			at("requires", fmt.Sprintf("requires.cli %q: %v", m.Requires.CLI, err))
		}
	}

	problems = append(problems, validatePlatforms(m)...)
	problems = append(problems, validateBootstrap(dir, m)...)
	problems = append(problems, validateEntrypoint(dir, m)...)
	problems = append(problems, validateProviders(m)...)
	problems = append(problems, validateCredentials(m)...)
	problems = append(problems, validateVariables(m)...)
	problems = append(problems, validateSkills(dir, m)...)
	problems = append(problems, validateWidgets(dir, m)...)
	problems = append(problems, validateThemes(dir, m)...)
	problems = append(problems, validateApps(dir, m)...)
	problems = append(problems, validateViewCommands(dir, m)...)
	problems = append(problems, validateNetwork(dir, m)...)

	for _, point := range sortedKeys(m.Extends) {
		source := m.Extends[point]
		if !strings.Contains(point, ".") {
			at("extends", fmt.Sprintf(
				"extends %q: an extension point is written <package>.<place>, for example caddy.sites.d", point))
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, source)); err != nil {
			at("extends", fmt.Sprintf("extends %q points at %s, which is not in the package", point, source))
		}
	}

	for _, place := range sortedKeys(m.Provides) {
		if path := m.Provides[place]; !filepath.IsAbs(path) {
			at("provides", fmt.Sprintf("provides %q is %q: an extension point is an absolute path on the machine",
				place, path))
		}
	}

	if _, err := os.Stat(filepath.Join(dir, "tasks", "main.yml")); err != nil {
		problems = append(problems, Problem{
			File: filepath.Join("tasks", "main.yml"),
			What: "a package is an Ansible role, so it needs tasks/main.yml",
		})
	}

	taskProblems, err := scanForApt(dir)
	if err != nil {
		return nil, err
	}
	return append(problems, taskProblems...), nil
}

func validatePlatforms(m Manifest) []Problem {
	var problems []Problem
	at := func(what string) {
		problems = append(problems, Problem{File: FileName, Line: m.Lines["platforms"], What: what})
	}
	seen := map[string]bool{}
	for _, p := range m.Platforms {
		switch {
		case !slices.Contains(KnownPlatforms, p):
			at(fmt.Sprintf("platform %q: the platforms are %q and %q", p, PlatformLinux, PlatformMacOS))
		case seen[p]:
			at(fmt.Sprintf("platform %q is listed twice", p))
		}
		seen[p] = true
	}
	return problems
}

// validateBootstrap checks the script that prepares a machine for Ansible. It
// is POSIX sh, not Python: it runs before anything, Python included, is there.
func validateBootstrap(dir string, m Manifest) []Problem {
	if m.Bootstrap == "" {
		return nil
	}
	var problems []Problem
	at := func(what string) {
		problems = append(problems, Problem{File: FileName, Line: m.Lines["bootstrap"], What: what})
	}
	if m.Scope != ScopeMachine {
		at("`bootstrap` belongs to a machine package: it prepares the machine, not one account on it")
	}
	if !insidePackage(m.Bootstrap) {
		at(fmt.Sprintf("bootstrap %q must stay inside the package", m.Bootstrap))
		return problems
	}
	info, err := os.Stat(filepath.Join(dir, m.Bootstrap))
	switch {
	case err != nil:
		at(fmt.Sprintf("bootstrap %q is not in the package", m.Bootstrap))
	case info.Mode()&0o111 == 0:
		at(fmt.Sprintf("bootstrap %q is not executable: chmod +x it", m.Bootstrap))
	}
	return problems
}

func validateSkills(dir string, m Manifest) []Problem {
	if m.Skills == nil {
		return nil
	}
	at := func(what string) []Problem {
		return []Problem{{File: FileName, Line: m.Lines["skills"], What: what}}
	}
	raw := strings.TrimSpace(m.Skills.Path)
	if raw == "" {
		return at("skills.path must name a directory inside the package")
	}
	root, inside := packageFolder(dir, raw)
	if !inside {
		return at(fmt.Sprintf("skills.path %q must stay inside the package", raw))
	}
	if _, err := skills.Discover(root); err != nil {
		return at(err.Error())
	}
	return nil
}

// lastCLIWithoutWidgets is the newest CLI that reads package.yml without
// knowing `widgets:`. It ignores the field, so a package that relies on it
// must refuse that CLI through requires.cli.
const lastCLIWithoutWidgets = "0.8.1"

func validateWidgets(dir string, m Manifest) []Problem {
	if m.Widgets == "" {
		return nil
	}
	var problems []Problem
	at := func(what string) {
		problems = append(problems, Problem{File: FileName, Line: m.Lines["widgets"], What: what})
	}
	constraint, err := ParseConstraint(m.Requires.CLI)
	if m.Requires.CLI == "" || (err == nil && constraint.Allows(lastCLIWithoutWidgets)) {
		at(fmt.Sprintf("a package with widgets needs requires.cli above %s, the last CLI that ignores them: "+
			"write requires: {cli: \">= %s\"}", lastCLIWithoutWidgets, FirstCLIWithWidgets))
	}
	root, inside := packageFolder(dir, strings.TrimSpace(m.Widgets))
	if !inside {
		at(fmt.Sprintf("widgets %q must stay inside the package", m.Widgets))
		return problems
	}
	owner := WidgetOwner(m)
	owner.Dir = dir
	_, widgetProblems := widgets.LoadAll(owner, root)
	for _, p := range widgetProblems {
		file, err := filepath.Rel(dir, p.Path)
		if err != nil {
			file = p.Path
		}
		problems = append(problems, Problem{File: file, Line: p.Line, What: p.Message})
	}
	return problems
}

// validateThemes checks the folder `themes:` names and every theme in it.
// There is no requires.cli rule: a CLI that ignores the field only fails to
// list the themes, which breaks nothing on a machine.
func validateThemes(dir string, m Manifest) []Problem {
	if m.Themes == "" {
		return nil
	}
	root, inside := packageFolder(dir, strings.TrimSpace(m.Themes))
	if !inside {
		return []Problem{{File: FileName, Line: m.Lines["themes"],
			What: fmt.Sprintf("themes %q must stay inside the package", m.Themes)}}
	}
	var problems []Problem
	_, themeProblems := themes.LoadAll(root)
	for _, p := range themeProblems {
		file, err := filepath.Rel(dir, p.Path)
		if err != nil {
			file = p.Path
		}
		problems = append(problems, Problem{File: file, Line: p.Line, What: p.Message})
	}
	return problems
}

// validateApps checks the folder `apps:` names and every app in it. As with
// themes there is no requires.cli rule: a CLI that ignores the field only
// fails to list the apps, which breaks nothing on a machine.
func validateApps(dir string, m Manifest) []Problem {
	if m.Apps == "" {
		return nil
	}
	root, inside := packageFolder(dir, strings.TrimSpace(m.Apps))
	if !inside {
		return []Problem{{File: FileName, Line: m.Lines["apps"],
			What: fmt.Sprintf("apps %q must stay inside the package", m.Apps)}}
	}
	var problems []Problem
	_, appProblems := apps.LoadAll(m.Name, root)
	for _, p := range appProblems {
		file, err := filepath.Rel(dir, p.Path)
		if err != nil {
			file = p.Path
		}
		problems = append(problems, Problem{File: file, Line: p.Line, What: p.Message})
	}
	return problems
}

// validateViewCommands checks that every command a views screen runs is one
// the package's entrypoint accepts. A screen that names another would list
// fine and then fail on the machine, the first time somebody pressed a button.
func validateViewCommands(dir string, m Manifest) []Problem {
	root, inside := packageFolder(dir, strings.TrimSpace(m.Apps))
	if m.Apps == "" || !inside {
		return nil
	}
	var problems []Problem
	found, _ := apps.LoadAll(m.Name, root)
	for _, app := range found {
		if app.Screen.Views == nil {
			continue
		}
		file, err := filepath.Rel(dir, app.Path)
		if err != nil {
			file = app.Path
		}
		if m.Entrypoint == "" {
			problems = append(problems, Problem{File: file, What: "a views screen runs commands of the package's `entrypoint`, and this package declares none"})
			continue
		}
		if slices.Contains(m.Commands, AnyCommand) {
			continue
		}
		for _, command := range app.Screen.Views.Commands() {
			if !slices.Contains(m.Commands, command) {
				problems = append(problems, Problem{File: file, What: fmt.Sprintf(
					"the screen runs %q, which is not one of the package's commands: add it to `commands` in %s", command, FileName)})
			}
		}
	}
	return problems
}

// packageFolder joins a package-relative folder onto dir, and says whether
// it stays inside the package as written and after following links.
func packageFolder(dir, raw string) (string, bool) {
	if raw == "" || !insidePackage(raw) {
		return "", false
	}
	root := filepath.Join(dir, raw)
	rel, err := filepath.Rel(dir, root)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	resolvedDir, dirErr := filepath.EvalSymlinks(dir)
	resolvedRoot, rootErr := filepath.EvalSymlinks(root)
	if dirErr == nil && rootErr == nil {
		resolvedRel, relErr := filepath.Rel(resolvedDir, resolvedRoot)
		if relErr != nil || resolvedRel == ".." || strings.HasPrefix(resolvedRel, ".."+string(filepath.Separator)) {
			return "", false
		}
	}
	return root, true
}

// validateEntrypoint checks a package that says it can be called.
//
// A package with no entrypoint is an ordinary role and none of this applies.
func validateEntrypoint(dir string, m Manifest) []Problem {
	var problems []Problem
	at := func(field, what string) {
		problems = append(problems, Problem{File: FileName, Line: m.Lines[field], What: what})
	}

	if m.Kind != "" && !slices.Contains(knownKinds, m.Kind) {
		at("kind", fmt.Sprintf("the kinds are %q and %q, got %q", kindDNS, kindVPN, m.Kind))
	}

	if m.Entrypoint == "" {
		if slices.Contains(contractKinds, m.Kind) {
			at("kind", fmt.Sprintf(
				"`kind: %s` is a contract answered by an `entrypoint`, and this package declares none", m.Kind))
		}
		if len(m.Commands) > 0 {
			at("commands", "`commands` say what an `entrypoint` accepts, and this package declares none")
		}
		return problems
	}

	switch {
	case len(m.Commands) == 0:
		at("commands", `a package with an entrypoint says what it accepts: a list, or ["*"] for anything`)
	case len(m.Commands) > 1 && slices.Contains(m.Commands, AnyCommand):
		at("commands", `"*" means anything, so listing it beside other commands says two things at once`)
	}
	if m.Kind == kindDNS && !slices.Contains(m.Commands, AnyCommand) {
		for _, required := range dnsCommands {
			if !slices.Contains(m.Commands, required) {
				at("commands", fmt.Sprintf("a dns package has to accept %q", required))
			}
		}
	}

	for _, what := range scriptProblems(dir, "entrypoint", m.Entrypoint) {
		at("entrypoint", what)
	}
	return problems
}

// validateProviders checks the commands a package lets widgets read. The
// types and the floor are the engine contract's, so a package and the widgets
// reading it are judged by the same rules.
func validateProviders(m Manifest) []Problem {
	if len(m.Providers) == 0 {
		return nil
	}
	rules := widgets.CurrentContract().PackageProvider
	floor, _ := time.ParseDuration(rules.MinEvery)
	var problems []Problem
	at := func(field, format string, args ...any) {
		line := m.Lines[field]
		if line == 0 {
			line = m.Lines["providers"]
		}
		problems = append(problems, Problem{File: FileName, Line: line, What: fmt.Sprintf(format, args...)})
	}
	if m.Entrypoint == "" {
		at("providers", "`providers` are commands of an `entrypoint`, and this package declares none")
		return problems
	}
	anything := slices.Contains(m.Commands, AnyCommand)
	for _, name := range sortedKeys(m.Providers) {
		p, key := m.Providers[name], "providers."+name
		switch {
		case !lowerName.MatchString(name):
			at(key, "provider %q: use lower case letters, digits, dashes and underscores, starting with a letter", name)
		case !anything && !slices.Contains(m.Commands, name):
			at(key, "provider %s is not one of commands: add it to commands, or remove the provider", name)
		}
		if len(p.Returns) == 0 {
			at(key, "provider %s says what it returns: returns: {<field>: <type>}", name)
		}
		for _, field := range sortedKeys(p.Returns) {
			where := key + ".returns." + field
			if !returnField.MatchString(field) {
				at(where, "provider %s returns.%s: a field name is letters, digits, dashes and underscores, starting with a letter", name, field)
			}
			if kind := strings.TrimSuffix(p.Returns[field], rules.Optional); !slices.Contains(rules.Returns, kind) {
				at(where, "provider %s returns.%s is %q: the types are %s, each with %s when optional",
					name, field, p.Returns[field], strings.Join(rules.Returns, ", "), rules.Optional)
			}
		}
		every, err := time.ParseDuration(p.MinEvery)
		switch {
		case p.MinEvery == "":
			at(key, "provider %s needs min_every: how often a widget may run it at most, at least %s", name, rules.MinEvery)
		case err != nil:
			at(key+".min_every", "provider %s min_every %q is not a duration: write it like 10s or 1m", name, p.MinEvery)
		case every < floor:
			at(key+".min_every", "provider %s min_every %s is below the %s floor", name, p.MinEvery, rules.MinEvery)
		}
	}
	return problems
}

// scriptProblems checks one executable a package ships.
//
// Ansible already requires Python on any machine this CLI provisions, so
// python3 is always there and a script with no dependencies cannot break on
// install. Checking the shebang makes that a rule the CLI enforces rather than
// one a contributor remembers.
func scriptProblems(dir, field, rel string) []string {
	path := filepath.Join(dir, rel)
	info, err := os.Stat(path)
	if err != nil {
		return []string{fmt.Sprintf("%s %q is not in the package", field, rel)}
	}
	var out []string
	if info.Mode()&0o111 == 0 {
		out = append(out, fmt.Sprintf("%s %q is not executable: chmod +x it", field, rel))
	}
	if first, err := firstLine(path); err == nil && first != pythonShebang {
		out = append(out, fmt.Sprintf("%s %q starts with %q: it is Python 3 and starts with %s",
			field, rel, first, pythonShebang))
	}
	return out
}

// networkPrefix is what can stand before the colon in a host entry without
// reading as an address or a port.
var networkPrefix = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// validateNetwork checks a package that answers for a private network's host
// entries.
func validateNetwork(dir string, m Manifest) []Problem {
	if m.Network == nil {
		return nil
	}
	var problems []Problem
	at := func(what string) {
		problems = append(problems, Problem{File: FileName, Line: m.Lines["network"], What: what})
	}
	n := m.Network

	if m.Scope != ScopeMachine {
		at("`network` belongs to a machine package: a network joins the machine, not one account on it")
	}
	switch {
	case n.Prefix == "":
		at("network.prefix is required: it is what a host entry is written with, as <prefix>:<name>")
	case !networkPrefix.MatchString(n.Prefix):
		at(fmt.Sprintf("network.prefix %q: use lower case letters, digits and dashes, starting with a letter", n.Prefix))
	}
	if n.Resolve == "" {
		at("network.resolve is required: without it nothing turns a <prefix>:<name> entry into an address")
	}
	if n.Join != "" && n.SelfName == "" {
		at("network.self_name is required beside network.join: it is how the login learns the name to add to hosts")
	}
	if n.SelfName != "" && n.Join == "" {
		at("network.join is required beside network.self_name: a name to add only exists once the machine joined")
	}

	for _, script := range []struct{ field, rel string }{
		{"network.resolve", n.Resolve},
		{"network.join", n.Join},
		{"network.self_name", n.SelfName},
	} {
		if script.rel == "" {
			continue
		}
		if !insidePackage(script.rel) {
			at(fmt.Sprintf("%s %q must stay inside the package", script.field, script.rel))
			continue
		}
		for _, what := range scriptProblems(dir, script.field, script.rel) {
			at(what)
		}
	}
	return problems
}

// insidePackage reports whether a package-relative path stays inside the
// package as written.
func insidePackage(rel string) bool {
	if filepath.IsAbs(rel) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

const pythonShebang = "#!/usr/bin/env python3"

// validateCredentials checks that each declared credential says enough to be
// acted on. Nothing here runs in this version; a later one is what reads it.
func validateCredentials(m Manifest) []Problem {
	var problems []Problem
	at := func(what string) {
		problems = append(problems, Problem{File: FileName, Line: m.Lines["credentials"], What: what})
	}

	for _, c := range m.Credentials {
		if c.Name == "" {
			at("every credential needs a `name`")
			continue
		}
		if c.Scope != ScopeMachine && c.Scope != ScopeWorkspace {
			at(fmt.Sprintf("credential %q: scope must be %q or %q, got %q",
				c.Name, ScopeMachine, ScopeWorkspace, c.Scope))
		}

		switch c.Kind {
		case KindManual:
			// `scope: machine` asks for one login copied into every
			// workspace, so the copy has to work. That only applies where
			// the package reaches a workspace at all: a machine-only
			// package's credential is read by the machine itself and is
			// never copied anywhere.
			if m.Scope == ScopeWorkspace && c.Scope == ScopeMachine && !c.Shareable {
				at(fmt.Sprintf(
					"credential %q recommends `scope: machine`, so it needs `shareable: true`: one login "+
						"copied into every workspace only works where a copy of `stored_at` works", c.Name))
			}
			if c.Command == "" {
				at(fmt.Sprintf("credential %q is a login, so it needs the `command` a person runs", c.Name))
			}
			if c.StoredAt == "" {
				at(fmt.Sprintf(
					"credential %q is a login, so it needs `stored_at`: without it nothing can check whether it worked",
					c.Name))
			}
		case KindSecret:
			if c.Shareable {
				at(fmt.Sprintf(
					"credential %q is a secret, so it cannot be `shareable`: a secret is delivered to each "+
						"place that wants it, never copied out of one of them", c.Name))
			}
			if c.Env == "" && c.Path == "" {
				at(fmt.Sprintf("credential %q is a secret, so it needs `env` or `path`: somewhere to deliver the value",
					c.Name))
			}
		case KindFile:
			if c.Shareable {
				at(fmt.Sprintf(
					"credential %q is a file, so it cannot be `shareable`: a file is delivered to each place "+
						"that wants it, never copied out of one of them", c.Name))
			}
			if c.Path == "" {
				at(fmt.Sprintf("credential %q is a file, so it needs the `path` it lands at", c.Name))
			}
		default:
			at(fmt.Sprintf("credential %q: kind must be %q, %q or %q, got %q",
				c.Name, KindManual, KindSecret, KindFile, c.Kind))
		}
	}
	return problems
}

// scanForApt reports every direct use of apt in the package's YAML.
func scanForApt(dir string) ([]Problem, error) {
	var problems []Problem

	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", dir, err)
	}
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if ext := filepath.Ext(path); ext != ".yml" && ext != ".yaml" {
			return nil
		}
		if filepath.Base(path) == FileName {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()

		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}

		scanner := bufio.NewScanner(file)
		for line := 1; scanner.Scan(); line++ {
			if aptModule.MatchString(scanner.Text()) {
				problems = append(problems, Problem{
					File: relative,
					Line: line,
					What: "the apt module is not allowed; use `package` so this works beyond Debian",
				})
			}
		}
		return scanner.Err()
	})
	return problems, err
}

func firstLine(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return "", scanner.Err()
	}
	return strings.TrimRight(scanner.Text(), "\r"), nil
}

func joinInts(values []int) string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, strconv.Itoa(v))
	}
	return strings.Join(out, ", ")
}

// sortedKeys keeps a message about a map from moving between runs.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
