package layer

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ConflictError names the fields two devices changed to different values.
type ConflictError struct{ Fields []string }

func (e ConflictError) Error() string {
	return "this device and another one both changed " + strings.Join(e.Fields, ", ")
}

// Merge joins two sets of files that were both changed from base: a field
// only one side changed takes that side's value. A list of entries with a
// `name` is joined entry by entry. A field both sides changed differently is
// a ConflictError, and nothing is merged.
func Merge(base, ours, theirs map[string]string) (map[string]string, error) {
	out := map[string]string{}
	var conflicts []string
	names := map[string]bool{}
	for _, m := range []map[string]string{base, ours, theirs} {
		for n := range m {
			names[n] = true
		}
	}
	for name := range names {
		b, inBase := base[name]
		o, inOurs := ours[name]
		t, inTheirs := theirs[name]
		switch {
		case inOurs == inTheirs && o == t, inOurs == inBase && o == b:
			if inTheirs {
				out[name] = t
			}
			continue
		case inTheirs == inBase && t == b:
			if inOurs {
				out[name] = o
			}
			continue
		}
		var vb, vo, vt any
		for _, p := range []struct {
			body string
			to   *any
		}{{b, &vb}, {o, &vo}, {t, &vt}} {
			if err := yaml.Unmarshal([]byte(p.body), p.to); err != nil {
				return nil, fmt.Errorf("merging %s: %w", name, err)
			}
		}
		merged := mergeValue(name, vb, vo, vt, &conflicts)
		body, err := yaml.Marshal(merged)
		if err != nil {
			return nil, fmt.Errorf("merging %s: %w", name, err)
		}
		out[name] = string(body)
	}
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return nil, ConflictError{conflicts}
	}
	return out, nil
}

// mergeValue joins one value. nil stands for a value that is not there.
func mergeValue(path string, base, ours, theirs any, conflicts *[]string) any {
	switch {
	case reflect.DeepEqual(ours, theirs), reflect.DeepEqual(ours, base):
		return theirs
	case reflect.DeepEqual(theirs, base):
		return ours
	}
	mo, ok1 := ours.(map[string]any)
	mt, ok2 := theirs.(map[string]any)
	if ok1 && ok2 {
		mb, _ := base.(map[string]any)
		out := map[string]any{}
		for _, k := range keysOf(mb, mo, mt) {
			if v := mergeValue(path+"."+k, mb[k], mo[k], mt[k], conflicts); v != nil {
				out[k] = v
			}
		}
		return out
	}
	if strings.HasSuffix(path, ".private_settings") {
		if out, ok := union(base, ours, theirs); ok {
			return out
		}
	}
	no, order1, ok1 := byName(ours)
	nt, order2, ok2 := byName(theirs)
	nb, order0, ok3 := byName(base)
	if ok1 && ok2 && (ok3 || base == nil) {
		out := []any{}
		// The side that moved entries around keeps its order.
		first, second := order2, order1
		if inOrder(order0, order2) {
			first, second = order1, order2
		}
		for _, name := range slices.Concat(first, second) {
			if holds(out, name) {
				continue
			}
			v := mergeValue(path+"."+name, valueOf(nb, name), valueOf(no, name), valueOf(nt, name), conflicts)
			if v != nil {
				out = append(out, v)
			}
		}
		return out
	}
	*conflicts = append(*conflicts, path)
	return ours
}

// union joins two lists of strings that only grow, such as the package
// settings a private layer holds: whatever either side added stays.
func union(lists ...any) ([]any, bool) {
	var out []any
	for _, l := range lists {
		if l == nil {
			continue
		}
		items, ok := l.([]any)
		if !ok {
			return nil, false
		}
		for _, item := range items {
			if _, ok := item.(string); !ok {
				return nil, false
			}
			if !slices.Contains(out, item) {
				out = append(out, item)
			}
		}
	}
	slices.SortFunc(out, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
	return out, true
}

// inOrder says whether the names a and b share come in the same order.
func inOrder(a, b []string) bool {
	last := -1
	for _, name := range b {
		i := slices.Index(a, name)
		if i < 0 {
			continue
		}
		if i < last {
			return false
		}
		last = i
	}
	return true
}

func holds(list []any, name string) bool {
	return slices.ContainsFunc(list, func(v any) bool {
		m, _ := v.(map[string]any)
		return m["name"] == name
	})
}

func valueOf(m map[string]map[string]any, name string) any {
	if v, ok := m[name]; ok {
		return v
	}
	return nil
}

func keysOf(maps ...map[string]any) []string {
	var out []string
	for _, m := range maps {
		for k := range m {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// byName indexes a list whose entries each have a name of their own.
func byName(v any) (map[string]map[string]any, []string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, nil, false
	}
	out := map[string]map[string]any{}
	var order []string
	for _, e := range list {
		m, _ := e.(map[string]any)
		name, _ := m["name"].(string)
		if _, twice := out[name]; name == "" || twice {
			return nil, nil, false
		}
		out[name] = m
		order = append(order, name)
	}
	return out, order, true
}
