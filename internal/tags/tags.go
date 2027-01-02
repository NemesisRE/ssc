// Package tags labels hosts. OpenSSH has no place for such labels, so ssc keeps
// them in its own file; nothing else depends on it.
//
// A tag is plain ("important"), grouped ("Service:Web", many per group) or
// scoped ("Environment::Prod", one value per group). Case does not matter.
package tags

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Tag is a parsed tag.
type Tag struct {
	Group  string // empty for a plain tag
	Value  string
	Scoped bool // only one value of the group per host
}

// ErrInvalid is returned for text that is not a tag.
var ErrInvalid = i18n.Error("invalid tag")

// ConflictError reports a scoped tag whose group already has another value.
type ConflictError struct{ New, Old string }

func (e *ConflictError) Error() string { return i18n.Tf("%q excludes %q", e.New, e.Old) }

// Parse splits a tag. With several "::" the last one separates, so
// "Customer::A::Prod" has the group "Customer::A".
func Parse(text string) Tag {
	if i := strings.LastIndex(text, "::"); i > 0 {
		return Tag{Group: text[:i], Value: text[i+2:], Scoped: true}
	}
	if group, value, ok := strings.Cut(text, ":"); ok && group != "" {
		return Tag{Group: group, Value: value}
	}
	return Tag{Value: text}
}

// Colour picks one of n colours for a group. It depends only on the name, so
// everybody sees the same one.
func Colour(group string, n int) int {
	sum := uint32(7)
	for _, r := range strings.ToLower(group) {
		sum = sum*31 + uint32(r) //nolint:gosec // a hash may wrap around
	}
	return int(sum % uint32(n)) //nolint:gosec // n is a small constant
}

// Standard returns the tags that ssc suggests without other settings.
func Standard() []string {
	return []string{
		"ENV::prod", "ENV::staging", "ENV::test", "ENV::dev",
		"SVC:web", "SVC:db", "SVC:dns", "SVC:mail", "SVC:monitoring",
	}
}

// Order compares tags for lists to choose from. The tags of a group stay together. Groups and
// values that are in first come in its order, then all others by name. Tags without a group
// are the last. "ENV:prod" and "ENV::prod" have the same place.
func Order(first []string) func(a, b string) int {
	groups, values := map[string]int{}, map[Tag]int{}
	key := func(t Tag) Tag { return Tag{Group: strings.ToLower(t.Group), Value: strings.ToLower(t.Value)} }
	for i, text := range first {
		k := key(Parse(text))
		if _, ok := groups[k.Group]; !ok {
			groups[k.Group] = i
		}
		if _, ok := values[k]; !ok {
			values[k] = i
		}
	}
	groupAt := func(name string) int {
		if name == "" {
			return len(first) + 1
		}
		if i, ok := groups[name]; ok {
			return i
		}
		return len(first)
	}
	valueAt := func(k Tag) int {
		if i, ok := values[k]; ok {
			return i
		}
		return len(first)
	}
	return func(a, b string) int {
		x, y := key(Parse(a)), key(Parse(b))
		return cmp.Or(
			cmp.Compare(groupAt(x.Group), groupAt(y.Group)), natural.Compare(x.Group, y.Group),
			cmp.Compare(valueAt(x), valueAt(y)), natural.Compare(x.Value, y.Value),
			strings.Compare(a, b),
		)
	}
}

// Spelling returns a function that writes the group of a tag as most of the tags in used do,
// where a tag may come several times. If that is undecided, first decides. A group that
// nobody uses yet stays as it is.
func Spelling(used, first []string) func(text string) string {
	counts := map[string]map[string]int{}
	for _, text := range used {
		group := Parse(text).Group
		low := strings.ToLower(group)
		if counts[low] == nil {
			counts[low] = map[string]int{}
		}
		counts[low][group]++
	}
	best := map[string]string{}
	for low, spelled := range counts {
		preferred := slices.IndexFunc(first, func(t string) bool { return strings.ToLower(Parse(t).Group) == low })
		best[low] = slices.MaxFunc(slices.Sorted(maps.Keys(spelled)), func(a, b string) int {
			c := cmp.Compare(spelled[a], spelled[b])
			if c != 0 || preferred < 0 {
				return c
			}
			switch Parse(first[preferred]).Group {
			case a:
				return 1
			case b:
				return -1
			}
			return 0
		})
	}
	return func(text string) string {
		group := Parse(text).Group
		if as, ok := best[strings.ToLower(group)]; ok && group != "" {
			return as + text[len(group):]
		}
		return text
	}
}

// Valid reports whether text is a tag.
func Valid(text string) bool {
	t := Parse(text)
	return text != "" && !strings.HasPrefix(text, ":") && strings.TrimSpace(t.Value) != "" &&
		!strings.ContainsFunc(text, func(r rune) bool { return r == ',' || r < ' ' || r == 0x7f })
}

// Add returns list with text added. With replace, a scoped tag takes the place
// of the group's current value instead of failing with a ConflictError.
func Add(list []string, text string, replace bool) ([]string, error) {
	text = strings.TrimSpace(text)
	if !Valid(text) {
		return list, ErrInvalid
	}
	if slices.ContainsFunc(list, func(old string) bool { return strings.EqualFold(old, text) }) {
		return list, nil
	}
	tag := Parse(text)
	out := slices.Clone(list)
	if tag.Scoped {
		for i, old := range out {
			if o := Parse(old); o.Scoped && strings.EqualFold(o.Group, tag.Group) {
				if !replace {
					return list, &ConflictError{New: text, Old: old}
				}
				out[i] = text
				return out, nil
			}
		}
	}
	return append(out, text), nil
}

// Change puts text in the place of old. Conflicts are handled as in Add.
func Change(list []string, old, text string, replace bool) ([]string, error) {
	at := slices.IndexFunc(list, func(t string) bool { return strings.EqualFold(t, old) })
	if at < 0 {
		return Add(list, text, replace)
	}
	rest := slices.Delete(slices.Clone(list), at, at+1)
	out, err := Add(rest, text, replace)
	if err != nil {
		return list, err
	}
	if len(out) > len(rest) { // added at the end
		last := len(out) - 1
		out = slices.Insert(out[:last:last], at, out[last])
	}
	return out, nil
}

// Remove returns list without text.
func Remove(list []string, text string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(t string) bool { return strings.EqualFold(t, text) })
}

// Store holds the tags of all hosts and patterns.
type Store struct {
	path    string
	hosts   map[string][]string // lower-case host name or title of a pattern -> tags
	changes int
}

// Changes grows with every change through this store.
func (s *Store) Changes() int { return s.changes }

type file struct {
	Version int                 `json:"version"`
	Hosts   map[string][]string `json:"hosts"`
}

const version = 1

// DefaultPath returns the tag file of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.Data()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tags.json"), nil
}

// Open reads the store. A missing file is an empty store.
func Open(path string) (*Store, error) {
	s := &Store{path: path, hosts: map[string][]string{}}
	data, err := xdg.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Version != version {
		return nil, errors.New(i18n.Tf("%s: version %d is not supported", path, f.Version))
	}
	for name, list := range f.Hosts {
		s.hosts[strings.ToLower(name)] = list
	}
	return s, nil
}

// Get returns the tags of a host that is known under any of names. A pattern has its line
// in the SSH config as its only name, such as "Host *.example.com". No host can have that
// name, because of the space.
func (s *Store) Get(names []string) []string {
	for _, n := range names {
		if list, ok := s.hosts[strings.ToLower(n)]; ok {
			return list
		}
	}
	return nil
}

// Set stores the tags of a host under the last of names, its most complete one,
// so that they survive a new short name. It writes the file at once, and keeps
// what another window has saved there since.
func (s *Store) Set(names, list []string) error {
	return s.SetAll([]Entry{{Names: names, Tags: list}})
}

// Entry is a host with its new tags.
type Entry struct{ Names, Tags []string }

// SetAll does the same for several hosts at once.
func (s *Store) SetAll(entries []Entry) error {
	entries = slices.DeleteFunc(slices.Clone(entries), func(e Entry) bool { return len(e.Names) == 0 })
	if len(entries) == 0 {
		return nil
	}
	saved, err := Open(s.path)
	if err != nil {
		return err
	}
	next := make(map[string][]string, len(saved.hosts)+len(entries))
	maps.Copy(next, saved.hosts)
	for _, e := range entries {
		for _, n := range e.Names {
			delete(next, strings.ToLower(n))
		}
		if len(e.Tags) > 0 {
			next[strings.ToLower(e.Names[len(e.Names)-1])] = e.Tags
		}
	}
	if err := write(s.path, next); err != nil {
		return err
	}
	s.hosts = next
	s.changes++
	return nil
}

// Using returns the names under which the store has a tag.
func (s *Store) Using(text string) []string {
	var out []string
	for name, list := range s.hosts {
		if has(list, text) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Conflicts returns the tags that would give way if text took the place of old, and how many
// names have one of them.
func (s *Store) Conflicts(old, text string) (others []string, count int) {
	for _, name := range s.Using(old) {
		var conflict *ConflictError
		if _, err := Change(s.hosts[name], old, text, false); errors.As(err, &conflict) {
			count++
			if !has(others, conflict.Old) {
				others = append(others, conflict.Old)
			}
		}
	}
	return others, count
}

// Rename puts text in the place of a tag wherever the store has it. Without text, it takes
// the tag away. What the new one excludes gives way.
func (s *Store) Rename(old, text string) error {
	saved, err := Open(s.path)
	if err != nil {
		return err
	}
	for name, list := range saved.hosts {
		if list, err = Renamed(list, old, text); err != nil {
			return err
		}
		if saved.hosts[name] = list; len(list) == 0 {
			delete(saved.hosts, name)
		}
	}
	if err := write(s.path, saved.hosts); err != nil {
		return err
	}
	s.hosts = saved.hosts
	s.changes++
	return nil
}

// Renamed is what Rename does with the tags of one host.
func Renamed(list []string, old, text string) ([]string, error) {
	switch {
	case !has(list, old):
		return list, nil
	case text == "":
		return Remove(list, old), nil
	}
	return Change(list, old, text, true)
}

func has(list []string, text string) bool {
	return slices.ContainsFunc(list, func(t string) bool { return strings.EqualFold(t, text) })
}

func write(path string, hosts map[string][]string) error {
	data, err := json.MarshalIndent(file{Version: version, Hosts: hosts}, "", "  ")
	if err != nil {
		return err
	}
	return xdg.WriteFile(path, append(data, '\n'))
}
