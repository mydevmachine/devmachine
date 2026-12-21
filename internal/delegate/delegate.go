// Package delegate is the list of workspaces that may work in other
// workspaces, each with the ones it reaches and what it may do there. It is
// one file of the private layer, so a principal signs every change to it.
//
// A delegate is never written in auth.yml: hubs up to v0.26 take any role
// there that is not a sentinel's for a principal's.
package delegate

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"

	"github.com/mydevmachine/devmachine/internal/auth"
)

// FileName is the list's name in the private layer.
const FileName = "delegates.yml"

// Format is the version of the list this CLI reads and writes.
const Format = 1

// Role names a delegate where a device's role is shown. It is never a role
// in auth.yml or in the registry.
const Role auth.Role = "delegate"

// Level is what a delegate may do in the workspaces it reaches. Each one
// allows what the one before it does.
type Level string

const (
	// Read lists sessions and reads and follows a screen.
	Read Level = "read"
	// Sessions also starts, types into and ends sessions.
	Sessions Level = "sessions"
	// Run also runs commands and sends files.
	Run Level = "run"
)

// Levels are every level, the least first.
var Levels = []Level{Read, Sessions, Run}

// Allows says whether l covers want. A level this release does not know
// covers nothing.
func (l Level) Allows(want Level) bool {
	have, need := slices.Index(Levels, l), slices.Index(Levels, want)
	return have >= 0 && need >= 0 && have >= need
}

// Delegate is one workspace that works in others.
type Delegate struct {
	// Name is the workspace the delegate runs in.
	Name string `yaml:"name" json:"name"`
	Key  string `yaml:"key" json:"key"`
	// To are the workspaces it reaches, one by one.
	To    []string  `yaml:"to" json:"to"`
	Can   Level     `yaml:"can" json:"can"`
	Since time.Time `yaml:"since" json:"since"`
}

// Reaches says whether the delegate may do what level asks in workspace.
func (d Delegate) Reaches(workspace string, level Level) bool {
	return workspace != "" && slices.Contains(d.To, workspace) && d.Can.Allows(level)
}

// File is the whole list.
type File struct {
	Format    int        `yaml:"format"`
	Delegates []Delegate `yaml:"delegates"`
}

// Parse reads the list from the private layer's files.
func Parse(files map[string]string) (File, error) {
	f := File{Format: Format}
	if err := yaml.Unmarshal([]byte(files[FileName]), &f); err != nil {
		return File{}, fmt.Errorf("parsing %s: %w", FileName, err)
	}
	if f.Format > Format {
		return File{}, fmt.Errorf("%s is format %d, newer than this CLI reads: update the CLI", FileName, f.Format)
	}
	return f, nil
}

// Put writes the list into the private layer's files.
func (f File) Put(files map[string]string) error {
	if len(f.Delegates) == 0 {
		delete(files, FileName)
		return nil
	}
	f.Format = Format
	body, err := yaml.Marshal(f)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", FileName, err)
	}
	files[FileName] = string(body)
	return nil
}

// Named returns the delegate that runs in workspace.
func (f File) Named(workspace string) (Delegate, bool) {
	i := slices.IndexFunc(f.Delegates, func(d Delegate) bool { return d.Name == workspace })
	if i < 0 {
		return Delegate{}, false
	}
	return f.Delegates[i], true
}

// Find returns the delegate whose key has this fingerprint.
func (f File) Find(fingerprint string) (Delegate, bool) {
	for _, d := range f.Delegates {
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(d.Key))
		if err == nil && ssh.FingerprintSHA256(pub) == fingerprint {
			return d, true
		}
	}
	return Delegate{}, false
}

// Set adds a delegate, or replaces the one that runs in the same workspace.
func (f *File) Set(d Delegate, devices auth.File) error {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(d.Key))
	if err != nil {
		return fmt.Errorf("the key of %s is not a public key: %w", d.Name, err)
	}
	fp := ssh.FingerprintSHA256(pub)
	if other, ok := devices.Find(fp); ok {
		return fmt.Errorf("the key of %s is already trusted as the %s %s, which reaches more than a delegate: "+
			"`devmachine auth rm %s` first", d.Name, other.Role, other.Name, other.Name)
	}
	if other, ok := f.Find(fp); ok && other.Name != d.Name {
		return fmt.Errorf("%s and %s hold the same key", d.Name, other.Name)
	}
	switch {
	case len(d.To) == 0:
		return errors.New("name the workspaces it may work in")
	case slices.Contains(d.To, d.Name):
		return fmt.Errorf("%s already reaches itself", d.Name)
	case !slices.Contains(Levels, d.Can):
		return fmt.Errorf("%q is not a level: use read, sessions or run", d.Can)
	}
	d.Key = strings.TrimSpace(d.Key)
	slices.Sort(d.To)
	d.To = slices.Compact(d.To)
	for i := range f.Delegates {
		if f.Delegates[i].Name == d.Name {
			f.Delegates[i] = d
			return nil
		}
	}
	f.Delegates = append(f.Delegates, d)
	return nil
}

// Forget takes a workspace out, as a delegate and as a workspace others
// reach. It says whether anything named it.
func (f *File) Forget(workspace string) bool {
	changed := f.Remove(workspace)
	for i := range f.Delegates {
		d := &f.Delegates[i]
		n := len(d.To)
		d.To = slices.DeleteFunc(d.To, func(t string) bool { return t == workspace })
		changed = changed || len(d.To) != n
	}
	f.Delegates = slices.DeleteFunc(f.Delegates, func(d Delegate) bool { return len(d.To) == 0 })
	return changed
}

// Remove takes the delegate that runs in workspace out.
func (f *File) Remove(workspace string) bool {
	n := len(f.Delegates)
	f.Delegates = slices.DeleteFunc(f.Delegates, func(d Delegate) bool { return d.Name == workspace })
	return len(f.Delegates) != n
}

// Meet joins two lists made apart. Which side changed what is not known, so
// only what both allow stays: a delegate one side removed or narrowed never
// comes back, and one that only one side added has to be added again.
func Meet(a, b File) File {
	out := File{Format: Format}
	for _, d := range a.Delegates {
		other, ok := b.Named(d.Name)
		if !ok || other.Key != d.Key {
			continue
		}
		d.To = slices.DeleteFunc(slices.Clone(d.To), func(t string) bool { return !slices.Contains(other.To, t) })
		if d.Can.Allows(other.Can) {
			d.Can = other.Can
		}
		if len(d.To) > 0 && other.Can.Allows(d.Can) {
			out.Delegates = append(out.Delegates, d)
		}
	}
	return out
}

// Chains says, for a person, what d reaches beyond its own list, because a
// workspace it runs commands in is a delegate too, and who reaches d's list
// through d.
func (f File) Chains(d Delegate) []string {
	var out []string
	for _, other := range f.Delegates {
		if other.Name == d.Name {
			continue
		}
		if d.Reaches(other.Name, Sessions) {
			out = append(out, fmt.Sprintf("%s also works in %s, so %s reaches them through it",
				other.Name, strings.Join(other.To, ", "), d.Name))
		}
		if other.Reaches(d.Name, Sessions) {
			out = append(out, fmt.Sprintf("%s works in %s, so it reaches %s through it",
				other.Name, d.Name, strings.Join(d.To, ", ")))
		}
	}
	return out
}

// Devices are the delegates as the keys a request may be signed with.
func (f File) Devices() auth.File {
	out := auth.File{Format: 1}
	for _, d := range f.Delegates {
		out.Devices = append(out.Devices, auth.Device{Name: d.Name, Role: Role, Key: d.Key, Added: d.Since})
	}
	return out
}
