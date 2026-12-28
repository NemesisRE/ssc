package team

import (
	"cmp"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

var slug = regexp.MustCompile(`[^a-z0-9]+`)

// Edit is what can be done to the text of a list.
type Edit interface {
	Title() string // for the commit
	Apply(data []byte) ([]byte, error)
	Diff() (jumps, hosts []string)
}

// Change is a new, changed or deleted host in a list.
type Change struct {
	Old  *Host     // nil for a new one
	New  *Host     // nil to delete it
	Jump *JumpHost // to add as well, if the list does not have it yet
}

// Title describes the change.
func (c Change) Title() string {
	switch {
	case c.Old == nil:
		return "Add " + c.New.Name
	case c.New == nil:
		return "Remove " + c.Old.Name
	}
	return "Change " + c.Old.Name
}

// Diff describes the change like List.Diff.
func (c Change) Diff() (jumps, hosts []string) {
	var before, after List
	if c.Old != nil {
		before.Hosts = []Host{*c.Old}
	}
	if c.New != nil {
		after.Hosts = []Host{*c.New}
	}
	if c.Jump != nil {
		after.JumpHosts = []JumpHost{*c.Jump}
	}
	return after.Diff(before)
}

// Apply makes the change in the text of a list. All other lines stay as they
// are, with their comments. It fails if somebody else has changed the same host.
func (c Change) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil {
		return nil, err
	}
	want := List{Version: before.Version, JumpHosts: before.JumpHosts, Hosts: slices.Clone(before.Hosts)}
	if c.Jump != nil && !slices.ContainsFunc(before.JumpHosts, func(j JumpHost) bool { return strings.EqualFold(j.Name, c.Jump.Name) }) {
		if data, err = yamlfile.AddItem(data, "jump_hosts", "", *c.Jump); err != nil {
			return nil, err
		}
		want.JumpHosts = append(slices.Clone(before.JumpHosts), *c.Jump)
	}
	at := -1
	if c.Old != nil {
		at = slices.IndexFunc(before.Hosts, func(h Host) bool { return h.Name == c.Old.Name })
		if at < 0 || !reflect.DeepEqual(before.Hosts[at], *c.Old) {
			return nil, errors.New(i18n.Tf("Somebody else has changed %s in the meantime.", c.Old.Name))
		}
	}
	match := func(item *yaml.Node) bool {
		_, name := yamlfile.Field(item, "name")
		return name != nil && name.Value == c.Old.Name
	}
	switch {
	case c.Old == nil:
		data, err = yamlfile.AddItem(data, "hosts", "", *c.New)
		want.Hosts = append(want.Hosts, *c.New)
	case c.New == nil:
		data, err = yamlfile.ChangeItem(data, "hosts", match, nil)
		want.Hosts = slices.Delete(want.Hosts, at, at+1)
	default:
		data, err = yamlfile.ChangeItem(data, "hosts", match, func(item *yaml.Node) error { return c.New.set(item, *c.Old) })
		want.Hosts[at] = *c.New
	}
	if err != nil {
		return nil, err
	}
	if err := says(data, want, cmp.Or(c.Old, c.New).Name); err != nil {
		return nil, err
	}
	return data, nil
}

// set writes the fields that differ from old.
func (h Host) set(item *yaml.Node, old Host) error {
	var errs []error
	for _, f := range []struct {
		key      string
		old, now any
		empty    bool
	}{
		{"name", old.Name, h.Name, false},
		{"address", old.Address, h.Address, h.Address == ""},
		{"aliases", old.Aliases, h.Aliases, len(h.Aliases) == 0},
		{"port", old.Port, h.Port, h.Port == 0},
		{"user", old.User, h.User, h.User == ""},
		{"jump", old.Jump, h.Jump, h.Jump == ""},
		{"tags", old.Tags, h.Tags, len(h.Tags) == 0},
	} {
		switch {
		case reflect.DeepEqual(f.old, f.now):
		case f.empty:
			errs = append(errs, yamlfile.SetField(item, f.key, nil))
		default:
			errs = append(errs, yamlfile.SetField(item, f.key, f.now))
		}
	}
	return errors.Join(errs...)
}

// Additions are several new hosts, with the jump hosts that they need.
type Additions List

// Title describes the additions.
func (a Additions) Title() string {
	if len(a.Hosts) == 1 {
		return "Add " + a.Hosts[0].Name
	}
	return "Add " + strconv.Itoa(len(a.Hosts)) + " hosts"
}

// Diff describes the additions like List.Diff.
func (a Additions) Diff() (jumps, hosts []string) { return List(a).Diff(List{}) }

// Apply adds everything that the list does not have in the meantime. Entries
// that are there already stay as they are.
func (a Additions) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, j := range before.JumpHosts {
		have[strings.ToLower(j.Name)] = true
	}
	for _, h := range before.Hosts {
		have[strings.ToLower(h.Name)] = true
		for _, a := range h.Aliases {
			have[strings.ToLower(a)] = true
		}
	}
	var jumps, hosts []any
	want := List{JumpHosts: slices.Clone(before.JumpHosts), Hosts: slices.Clone(before.Hosts)}
	for _, j := range a.JumpHosts {
		if !have[strings.ToLower(j.Name)] {
			jumps, want.JumpHosts = append(jumps, j), append(want.JumpHosts, j)
		}
	}
	for _, h := range a.Hosts {
		if !have[strings.ToLower(h.Name)] {
			hosts, want.Hosts = append(hosts, h), append(want.Hosts, h)
		}
	}
	if len(hosts) == 0 {
		return nil, errors.New(i18n.T("The list has these hosts already."))
	}
	if len(jumps) > 0 {
		if data, err = yamlfile.AddItem(data, "jump_hosts", "", jumps...); err != nil {
			return nil, err
		}
	}
	if data, err = yamlfile.AddItem(data, "hosts", "", hosts...); err != nil {
		return nil, err
	}
	if err := says(data, want, "hosts"); err != nil {
		return nil, err
	}
	return data, nil
}

// says checks that a changed text means what it should. ssc never writes a list
// that says something else than what was asked for.
func says(data []byte, want List, what string) error {
	after, err := Parse(data)
	if err != nil {
		return err
	}
	if a, b := after.Diff(want); len(a)+len(b) > 0 || len(after.Hosts) != len(want.Hosts) {
		return errors.New(i18n.Tf("Please change %s in the file by hand.", what))
	}
	return nil
}

// Slug turns the title of a change into a part of a branch name.
func Slug(title string) string {
	return strings.Trim(slug.ReplaceAllString(strings.ToLower(title), "-"), "-")
}
