package team

import (
	"cmp"
	"errors"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// Change is a new, changed or deleted host in a list.
type Change struct {
	Old  *Host     // nil for a new one
	New  *Host     // nil to delete it
	Jump *JumpHost // to add as well, if the list does not have it yet
}

// Title describes the change, also for the commit.
func (c Change) Title() string {
	switch {
	case c.Old == nil:
		return "Add " + c.New.Name
	case c.New == nil:
		return "Remove " + c.Old.Name
	}
	return "Change " + c.Old.Name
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
	after, err := Parse(data)
	if err != nil {
		return nil, err
	}
	// Never write a list that says something else than what was asked for.
	if a, b := after.Diff(want); len(a)+len(b) > 0 || len(after.Hosts) != len(want.Hosts) {
		return nil, errors.New(i18n.Tf("Please change %s in the file by hand.", cmp.Or(c.Old, c.New).Name))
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
