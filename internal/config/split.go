package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// PrivateFileName holds the private layer of a split configuration: where
// the machines are and how they are reached, which workspace is on which
// machine, and what is published. It never goes in the repository.
const PrivateFileName = "private.yml"

// GuardMachine is the first machine of a split config.yml. A release that
// predates the split stops at it, because it has no address, with a message
// that says what to do; this release never shows it.
const GuardMachine = "update-the-devmachine-cli"

const guardComment = "This configuration is split: addresses, logins, placement and domains are in\n" +
	PrivateFileName + ", which stays out of git. A devmachine CLI from before the split\n" +
	"stops at the machine below and asks for an address: update it instead."

// The fields of the private layer. Everything else is shareable.
var (
	privateTop       = []string{"domain", "dns_provider", "ssh_aliases_path"}
	privateMachine   = []string{"hosts", "user", "port", "key", "agent_key", "self", "password_login_keep"}
	privateWorkspace = []string{"machine", "user", "routes"}
)

// PrivateSettingsKey lists, in private.yml, the package settings the private
// layer holds: those whose package says they are private (an address, a
// login), each written as <package>.<name>. It only grows.
const PrivateSettingsKey = "private_settings"

// privateSettingsFormat is private.yml's format once it holds package
// settings. A CLI that reads format 1 stops at it and asks to be updated,
// instead of reading a configuration with those settings missing.
const privateSettingsFormat = 2

// ErrNoPrivateLayer means config.yml is split and its private layer is not
// on this computer.
var ErrNoPrivateLayer = errors.New("this configuration is split and its private layer (" + PrivateFileName + ") is not on this computer: " +
	"`devmachine config sync` takes it from the hubs")

// IsSplit says whether dir holds a split configuration.
func IsSplit(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, PrivateFileName))
	return err == nil
}

// readDocument reads config.yml as one document: in a split configuration,
// with the private layer put back where each field belongs, so every editor
// sees the whole configuration and writeDocument can take it apart again.
func readDocument(dir string) (*yaml.Node, error) {
	path := filepath.Join(dir, FileName)
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return &document, nil
	}
	root := document.Content[0]
	guarded := dropGuard(root)
	if !IsSplit(dir) {
		if guarded {
			return nil, ErrNoPrivateLayer
		}
		return &document, nil
	}
	if both, _ := PrivateFields(body); len(both) > 0 {
		return nil, fmt.Errorf("%s holds %s, which the split configuration keeps in %s: move %s there, "+
			"or finish an interrupted `devmachine config join` by running it again",
			FileName, strings.Join(both, ", "), PrivateFileName, plural(len(both), "it", "them"))
	}
	private, err := readPrivate(dir)
	if err != nil {
		return nil, err
	}
	if leaked := settingsIn(root, settingsList(private)); len(leaked) > 0 {
		return nil, fmt.Errorf("%s sets %s, which the split configuration keeps in %s: move %s there",
			FileName, strings.Join(leaked, ", "), PrivateFileName, plural(len(leaked), "it", "them"))
	}
	if err := merge(root, private); err != nil {
		return nil, err
	}
	return &document, nil
}

// settingsList is the package settings a private layer holds.
func settingsList(private *yaml.Node) []string {
	list := field(private, PrivateSettingsKey)
	if list == nil || list.Kind != yaml.SequenceNode {
		return nil
	}
	var out []string
	for _, item := range list.Content {
		if item.Kind == yaml.ScalarNode && item.Value != "" {
			out = append(out, item.Value)
		}
	}
	return out
}

// settingsIn lists, as section.name.setting, the settings of keys that the
// entries of root set.
func settingsIn(root *yaml.Node, keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	var out []string
	for _, section := range []string{"machines", "workspaces"} {
		entries := field(root, section)
		if entries == nil || entries.Kind != yaml.SequenceNode {
			continue
		}
		for _, entry := range entries.Content {
			settings := field(entry, "settings")
			for _, key := range keys {
				if field(settings, key) != nil {
					out = append(out, section+"."+scalar(field(entry, "name"))+".settings."+key)
				}
			}
		}
	}
	return out
}

func readPrivate(dir string) (*yaml.Node, error) {
	path := filepath.Join(dir, PrivateFileName)
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var document yaml.Node
	if err := yaml.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if len(document.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}, nil
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a configuration", path)
	}
	if f := scalar(field(root, "format")); f != "" && f != "1" && f != strconv.Itoa(privateSettingsFormat) {
		return nil, fmt.Errorf("%s has format %s, newer than this CLI reads: update the CLI", path, f)
	}
	return root, nil
}

// writeDocument writes a document readDocument gave, splitting it again when
// the configuration is split.
func writeDocument(dir string, document *yaml.Node, mode os.FileMode) error {
	path := filepath.Join(dir, FileName)
	if !IsSplit(dir) || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return writeYAML(path, document, mode)
	}
	old, err := readPrivate(dir)
	if err != nil {
		return err
	}
	return writeSplit(dir, document, mode, old, settingsList(old))
}

// writeSplit writes a whole document as config.yml and private.yml, with the
// package settings of keys in the private one.
func writeSplit(dir string, document *yaml.Node, mode os.FileMode, old *yaml.Node, keys []string) error {
	path := filepath.Join(dir, FileName)
	shared, private := partition(document.Content[0], keys)
	addGuard(shared)
	carryOver(private, old)
	privatePath := filepath.Join(dir, PrivateFileName)
	// Every entry the old private layer had stays in it until config.yml no
	// longer names it: a crash between the two writes then loses nothing.
	if union := withLeftovers(private, old); union != nil {
		if err := writeYAML(privatePath, privateDocument(union), 0o600); err != nil {
			return err
		}
	}
	if err := writeYAML(path, &yaml.Node{Kind: yaml.DocumentNode, HeadComment: document.HeadComment, Content: []*yaml.Node{shared}}, mode); err != nil {
		return err
	}
	return writeYAML(privatePath, privateDocument(private), 0o600)
}

// partitioned are the top-level keys of private.yml that partition writes.
// Every other key, such as hubs or one a later release added, is carried
// from the old private layer as it was.
var partitioned = append([]string{"format", "machines", "workspaces", PrivateSettingsKey}, privateTop...)

// carryOver copies into private the top-level keys of old that partition
// does not write, and raises the format when one of them needs it.
func carryOver(private, old *yaml.Node) {
	if old == nil || old.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(old.Content); i += 2 {
		key := old.Content[i].Value
		if slices.Contains(partitioned, key) {
			continue
		}
		setField(private, key, nil)
		private.Content = append(private.Content, old.Content[i], old.Content[i+1])
	}
	if f := scalar(field(old, "format")); f != "" && f != "1" && scalar(field(private, "format")) != f {
		setField(private, "format", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: f})
	}
}

// withoutPartitioned is the top-level keys of a private layer that partition
// does not write.
func withoutPartitioned(private *yaml.Node) *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(private.Content); i += 2 {
		if !slices.Contains(partitioned, private.Content[i].Value) {
			out.Content = append(out.Content, private.Content[i], private.Content[i+1])
		}
	}
	return out
}

// PrivateHubs is the address of each hub, by name, that the private layer
// here holds: in a split configuration whose hub.yml leaves them out.
func PrivateHubs(dir string) (map[string]string, error) {
	private, err := readPrivate(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	list := field(private, "hubs")
	if list == nil || list.Kind != yaml.SequenceNode {
		return out, nil
	}
	for _, h := range list.Content {
		if name := scalar(field(h, "name")); name != "" {
			out[name] = scalar(field(h, "address"))
		}
	}
	return out, nil
}

// SetPrivateHubs writes the address of each hub into the private layer of a
// split configuration, and leaves everything else in it as it was. It never
// drops an address: hub.yml says which hubs there are, and a push that is
// refused and tried again must still find every hub it names.
func SetPrivateHubs(dir string, addresses map[string]string) error {
	return locked(dir, func() error {
		if !IsSplit(dir) {
			return errors.New("the configuration is not split")
		}
		private, err := readPrivate(dir)
		if err != nil {
			return err
		}
		all := map[string]string{}
		if held := field(private, "hubs"); held != nil && held.Kind == yaml.SequenceNode {
			for _, h := range held.Content {
				if name := scalar(field(h, "name")); name != "" {
					all[name] = scalar(field(h, "address"))
				}
			}
		}
		maps.Copy(all, addresses)
		addresses = all
		list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, name := range slices.Sorted(maps.Keys(addresses)) {
			list.Content = append(list.Content, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"}, {Kind: yaml.ScalarNode, Tag: "!!str", Value: name},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "address"}, {Kind: yaml.ScalarNode, Tag: "!!str", Value: addresses[name]},
			}})
		}
		if len(list.Content) == 0 {
			setField(private, "hubs", nil)
		} else {
			setField(private, "hubs", list)
			setField(private, "format", intNode(privateSettingsFormat))
		}
		return writeYAML(filepath.Join(dir, PrivateFileName), privateDocument(private), 0o600)
	})
}

// DropPrivateHubs takes the hubs' addresses out of the private layer, once
// hub.yml holds them again.
func DropPrivateHubs(dir string) error {
	return locked(dir, func() error {
		if !IsSplit(dir) {
			return nil
		}
		private, err := readPrivate(dir)
		if err != nil {
			return err
		}
		if field(private, "hubs") == nil {
			return nil
		}
		setField(private, "hubs", nil)
		return writeYAML(filepath.Join(dir, PrivateFileName), privateDocument(private), 0o600)
	})
}

func privateDocument(root *yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}
}

// withLeftovers is the new private layer plus the old entries it no longer
// has, or nil when it has them all.
func withLeftovers(private, old *yaml.Node) *yaml.Node {
	union := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: slices.Clone(private.Content)}
	added := false
	for _, section := range []string{"machines", "workspaces"} {
		before := field(old, section)
		if before == nil || before.Kind != yaml.SequenceNode {
			continue
		}
		now := field(private, section)
		list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		if now != nil {
			list.Content = slices.Clone(now.Content)
		}
		for _, entry := range before.Content {
			if entryNamed(now, scalar(field(entry, "name"))) == nil {
				list.Content = append(list.Content, entry)
				added = true
			}
		}
		setField(union, section, list)
	}
	if !added {
		return nil
	}
	return union
}

// merge puts each private field back on its entry, by name. A private entry
// with no entry of its name is refused, so a rename by hand never drops an
// address in silence.
func merge(root, private *yaml.Node) error {
	for _, key := range privateTop {
		moveField(private, root, key)
	}
	if err := mergeEntries(root, private, "machines", privateMachine); err != nil {
		return err
	}
	return mergeEntries(root, private, "workspaces", privateWorkspace)
}

func mergeEntries(root, private *yaml.Node, section string, keys []string) error {
	theirs := field(private, section)
	if theirs == nil || theirs.Kind != yaml.SequenceNode {
		return nil
	}
	ours := field(root, section)
	for _, p := range theirs.Content {
		name := scalar(field(p, "name"))
		entry := entryNamed(ours, name)
		if entry == nil {
			return fmt.Errorf("%s has %s %q, which %s does not: rename it in both files, or take it out of %s",
				PrivateFileName, strings.TrimSuffix(section, "s"), name, FileName, PrivateFileName)
		}
		for _, key := range keys {
			moveField(p, entry, key)
		}
		if err := mergeSettings(p, entry, section, name); err != nil {
			return err
		}
	}
	return nil
}

// mergeSettings puts the package settings a private entry holds back in the
// entry's settings. A setting both files hold is refused rather than one of
// them winning in silence.
func mergeSettings(p, entry *yaml.Node, section, name string) error {
	theirs := field(p, "settings")
	if theirs == nil || theirs.Kind != yaml.MappingNode || len(theirs.Content) == 0 {
		return nil
	}
	ours := field(entry, "settings")
	if ours == nil || ours.Kind != yaml.MappingNode {
		ours = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setField(entry, "settings", ours)
	}
	for i := 0; i+1 < len(theirs.Content); i += 2 {
		key := theirs.Content[i].Value
		if field(ours, key) != nil {
			return fmt.Errorf("%s and %s both set %s on %s %q: keep it in %s only",
				FileName, PrivateFileName, key, strings.TrimSuffix(section, "s"), name, PrivateFileName)
		}
		ours.Content = append(ours.Content, theirs.Content[i], theirs.Content[i+1])
	}
	setField(p, "settings", nil)
	return nil
}

// moveField moves one field, key node and comments included, from one
// mapping to the end of another.
func moveField(from, to *yaml.Node, key string) {
	for i := 0; i+1 < len(from.Content); i += 2 {
		if from.Content[i].Value != key {
			continue
		}
		k, v := from.Content[i], from.Content[i+1]
		from.Content = slices.Delete(from.Content, i, i+2)
		setField(to, key, nil)
		to.Content = append(to.Content, k, v)
		return
	}
}

// partition takes a whole configuration apart: the shareable document keeps
// the person's own layout, and the private one gets every private field, by
// name. An entry the shareable side no longer has is not kept.
func partition(root *yaml.Node, keys []string) (shared, private *yaml.Node) {
	shared = root
	private = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setField(private, "format", intNode(1))
	// A comment at the top of the file sits on its first key: it stays at the
	// top even when that key is private.
	var top string
	if len(shared.Content) > 0 && slices.Contains(privateTop, shared.Content[0].Value) {
		top, shared.Content[0].HeadComment = shared.Content[0].HeadComment, ""
	}
	for _, key := range privateTop {
		moveField(shared, private, key)
	}
	if top != "" && len(shared.Content) > 0 {
		shared.Content[0].HeadComment = joinComments(top, shared.Content[0].HeadComment)
	}
	partitionEntries(shared, private, "machines", privateMachine, keys)
	partitionEntries(shared, private, "workspaces", privateWorkspace, keys)
	if len(keys) > 0 {
		keys = slices.Clone(keys)
		slices.Sort(keys)
		setField(private, "format", intNode(privateSettingsFormat))
		list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, k := range slices.Compact(keys) {
			list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k})
		}
		setField(private, PrivateSettingsKey, list)
	}
	return shared, private
}

func partitionEntries(shared, private *yaml.Node, section string, keys, settings []string) {
	entries := field(shared, section)
	if entries == nil || entries.Kind != yaml.SequenceNode {
		return
	}
	out := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, entry := range entries.Content {
		p := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, key := range keys {
			moveField(entry, p, key)
		}
		moveSettings(entry, p, settings)
		if len(p.Content) > 0 {
			p.Content = append([]*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: scalar(field(entry, "name"))},
			}, p.Content...)
			out.Content = append(out.Content, p)
		}
	}
	if len(out.Content) > 0 {
		setField(private, section, out)
	}
}

// moveSettings moves the package settings of keys from an entry to its
// private side, and drops the entry's settings when nothing is left there.
func moveSettings(entry, p *yaml.Node, keys []string) {
	settings := field(entry, "settings")
	if settings == nil || settings.Kind != yaml.MappingNode {
		return
	}
	moved := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, key := range keys {
		moveField(settings, moved, key)
	}
	if len(moved.Content) == 0 {
		return
	}
	setField(p, "settings", moved)
	if len(settings.Content) == 0 {
		setField(entry, "settings", nil)
	}
}

func entryNamed(list *yaml.Node, name string) *yaml.Node {
	if list == nil || list.Kind != yaml.SequenceNode {
		return nil
	}
	for _, entry := range list.Content {
		if scalar(field(entry, "name")) == name {
			return entry
		}
	}
	return nil
}

// dropGuard takes the guard machine out, and says whether it was there.
func dropGuard(root *yaml.Node) bool {
	machines := field(root, "machines")
	if machines == nil || machines.Kind != yaml.SequenceNode {
		return false
	}
	for i, entry := range machines.Content {
		if scalar(field(entry, "name")) == GuardMachine {
			machines.Content = slices.Delete(machines.Content, i, i+1)
			return true
		}
	}
	return false
}

func addGuard(root *yaml.Node) {
	machines := field(root, "machines")
	if machines == nil || machines.Kind != yaml.SequenceNode {
		machines = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		setField(root, "machines", machines)
	}
	guard := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: guardComment, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: GuardMachine},
	}}
	machines.Content = append([]*yaml.Node{guard}, machines.Content...)
}

// PrivateFields lists the private fields a config.yml body holds, as
// section.name.field: what a split configuration must never commit.
func PrivateFields(body []byte) ([]string, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(body, &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return nil, nil
	}
	root := document.Content[0]
	var out []string
	for _, key := range privateTop {
		if field(root, key) != nil {
			out = append(out, key)
		}
	}
	for _, s := range []struct {
		section string
		keys    []string
	}{{"machines", privateMachine}, {"workspaces", privateWorkspace}} {
		entries := field(root, s.section)
		if entries == nil || entries.Kind != yaml.SequenceNode {
			continue
		}
		for _, entry := range entries.Content {
			for _, key := range s.keys {
				if field(entry, key) != nil {
					out = append(out, s.section+"."+scalar(field(entry, "name"))+"."+key)
				}
			}
		}
	}
	return out, nil
}

// Split moves the private layer out of config.yml into private.yml. Joined
// does the reverse. Both keep everything the person wrote.
func Split(dir string, settings ...string) error {
	return locked(dir, func() error {
		if IsSplit(dir) {
			return errors.New("the configuration is already split")
		}
		document, err := readDocument(dir)
		if err != nil {
			return err
		}
		if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
			return fmt.Errorf("%s is not a configuration", FileName)
		}
		path := filepath.Join(dir, FileName)
		mode := modeOf(path)
		if err := ignorePrivate(dir); err != nil {
			return err
		}
		shared, private := partition(document.Content[0], settings)
		addGuard(shared)
		privatePath := filepath.Join(dir, PrivateFileName)
		if err := writeYAML(privatePath, privateDocument(private), 0o600); err != nil {
			return err
		}
		if err := writeYAML(path, document, mode); err != nil {
			// config.yml is still whole: without private.yml it is not split.
			_ = os.Remove(privatePath)
			return err
		}
		return nil
	})
}

// AddPrivateSettings moves the package settings of keys into the private
// layer of a split configuration, and keeps them there from then on.
func AddPrivateSettings(dir string, keys ...string) error {
	return locked(dir, func() error {
		if !IsSplit(dir) {
			return errors.New("the configuration is not split")
		}
		document, err := readDocument(dir)
		if err != nil {
			return err
		}
		old, err := readPrivate(dir)
		if err != nil {
			return err
		}
		return writeSplit(dir, document, modeOf(filepath.Join(dir, FileName)), old, append(settingsList(old), keys...))
	})
}

// PrivateSettings is the package settings the private layer here holds.
func PrivateSettings(dir string) ([]string, error) {
	if !IsSplit(dir) {
		return nil, nil
	}
	private, err := readPrivate(dir)
	if err != nil {
		return nil, err
	}
	return settingsList(private), nil
}

// LeakedSettings lists the settings a config.yml body sets that the private
// layer here keeps: what a split configuration must never commit.
func LeakedSettings(dir string, body []byte) ([]string, error) {
	keys, err := PrivateSettings(dir)
	if err != nil || len(keys) == 0 {
		return nil, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(body, &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 {
		return nil, nil
	}
	return settingsIn(document.Content[0], keys), nil
}

// ignorePrivate makes sure git never picks private.yml up, in a repository
// whose .gitignore predates it.
func ignorePrivate(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return nil
	}
	path := filepath.Join(dir, ".gitignore")
	body, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(body), "\n") {
		if strings.TrimSpace(line) == PrivateFileName {
			return nil
		}
	}
	if len(body) > 0 && !strings.HasSuffix(string(body), "\n") {
		body = append(body, '\n')
	}
	return replaceFile(path, append(body, []byte(PrivateFileName+"\n")...), modeOf(path))
}

// Join puts the private layer back in config.yml and removes private.yml.
func Join(dir string) error {
	return locked(dir, func() error {
		if !IsSplit(dir) {
			return errors.New("the configuration is not split")
		}
		privatePath := filepath.Join(dir, PrivateFileName)
		if whole, err := joinedAlready(dir); err != nil {
			return err
		} else if whole {
			// An earlier join wrote config.yml whole and stopped before
			// removing private.yml, or git brought a whole config.yml. A
			// change that is only in private.yml is not thrown away.
			same, err := samePrivate(dir)
			if err != nil {
				return err
			}
			if !same {
				return fmt.Errorf("%s holds the whole configuration, and %s here says something else: "+
					"put what you want to keep in %s, then remove %s", FileName, PrivateFileName, FileName, PrivateFileName)
			}
			return os.Remove(privatePath)
		}
		document, err := readDocument(dir)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, FileName)
		if err := writeYAML(path, document, modeOf(path)); err != nil {
			return err
		}
		if err := os.Remove(privatePath); err != nil {
			return fmt.Errorf("%s holds everything again, but %s is still there: remove it by hand: %w",
				FileName, PrivateFileName, err)
		}
		return nil
	})
}

func joinComments(a, b string) string {
	if b == "" {
		return a
	}
	return a + "\n\n" + b
}

// samePrivate says whether private.yml holds what a whole config.yml does.
func samePrivate(dir string) (bool, error) {
	body, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return false, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(body, &document); err != nil {
		return false, err
	}
	ours, err := readPrivate(dir)
	if err != nil {
		return false, err
	}
	_, theirs := partition(document.Content[0], settingsList(ours))
	// What a whole config.yml cannot hold, such as the hubs' addresses, is
	// not part of the comparison: Join keeps private.yml when it differs.
	if carried := withoutPartitioned(ours); len(carried.Content) > 0 {
		return false, nil
	}
	var a, b any
	if err := theirs.Decode(&a); err != nil {
		return false, err
	}
	if err := ours.Decode(&b); err != nil {
		return false, err
	}
	return reflect.DeepEqual(a, b), nil
}

// joinedAlready says config.yml is whole again: no guard, and private
// fields of its own.
func joinedAlready(dir string) (bool, error) {
	body, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return false, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(body, &document); err != nil {
		return false, err
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode || dropGuard(document.Content[0]) {
		return false, nil
	}
	fields, err := PrivateFields(body)
	if err != nil || len(fields) > 0 {
		return len(fields) > 0, err
	}
	// Settings are private fields too, once the private layer lists them.
	private, err := readPrivate(dir)
	if err != nil {
		return false, err
	}
	return len(settingsIn(document.Content[0], settingsList(private))) > 0, nil
}

// CheckPair says whether a config.yml and a private.yml that arrived apart,
// one through git and one from a hub, make one whole configuration.
func CheckPair(dir string, private []byte) error {
	shared, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "devmachine-pair-")
	if err != nil {
		return fmt.Errorf("checking the private layer: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for name, body := range map[string][]byte{FileName: shared, PrivateFileName: private} {
		if err := os.WriteFile(filepath.Join(tmp, name), body, 0o600); err != nil {
			return fmt.Errorf("checking the private layer: %w", err)
		}
	}
	c, err := Load(tmp)
	if err != nil {
		return err
	}
	return c.Validate()
}

// ReadPrivate is private.yml as it is on disk, and whether it is there.
func ReadPrivate(dir string) ([]byte, bool, error) {
	body, err := os.ReadFile(filepath.Join(dir, PrivateFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", PrivateFileName, err)
	}
	return body, true, nil
}

// ReplacePrivate writes a whole private.yml, when it still holds before (nil
// for a file that is not there). It says whether it did: another command may
// have changed the file in between.
func ReplacePrivate(dir string, before, body []byte) (bool, error) {
	wrote := false
	err := locked(dir, func() error {
		now, there, err := ReadPrivate(dir)
		if err != nil {
			return err
		}
		if there != (before != nil) || string(now) != string(before) {
			return nil
		}
		if err := ignorePrivate(dir); err != nil {
			return err
		}
		wrote = true
		return replaceFile(filepath.Join(dir, PrivateFileName), body, 0o600)
	})
	return wrote, err
}

// DropPrivate removes a private.yml that still holds was, once config.yml is
// whole again. It says whether it did.
func DropPrivate(dir string, was []byte) (bool, error) {
	dropped := false
	err := locked(dir, func() error {
		split, err := Guarded(dir)
		if err != nil || split {
			return err
		}
		body, there, err := ReadPrivate(dir)
		if err != nil || !there || string(body) != string(was) {
			return err
		}
		dropped = true
		return os.Remove(filepath.Join(dir, PrivateFileName))
	})
	return dropped, err
}

// Guarded says whether config.yml is the shareable half of a split
// configuration, private.yml here or not.
func Guarded(dir string) (bool, error) {
	body, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return false, err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(body, &document); err != nil {
		return false, fmt.Errorf("parsing %s: %w", FileName, err)
	}
	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return false, nil
	}
	return dropGuard(document.Content[0]), nil
}
