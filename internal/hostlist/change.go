package hostlist

import (
	"cmp"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

var slug = regexp.MustCompile(`[^a-z0-9]+`)

// Edit is what can be done to the text of a list.
type Edit interface {
	Title() string // for the commit
	Apply(data []byte) ([]byte, error)
	Diff() Changes
}

// Change is a new, changed or deleted host in a list. If the name changes, its
// tunnels follow.
type Change struct {
	Old     *Host     // nil for a new one
	New     *Host     // nil to delete it
	Jump    *JumpHost // to add as well, if the list does not have it yet
	Network *Network  // to add as well, if the list does not have it yet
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
func (c Change) Diff() Changes {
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
	if c.Network != nil {
		after.Networks = []Network{*c.Network}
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
	want := before.clone()
	if c.Network != nil && !slices.ContainsFunc(before.Networks, func(v Network) bool { return strings.EqualFold(v.Name, c.Network.Name) }) {
		if data, err = yamlfile.AddItem(data, keyNetworks, "", *c.Network); err != nil {
			return nil, err
		}
		want.Networks = append(want.Networks, *c.Network)
	}
	if c.Jump != nil && !slices.ContainsFunc(before.JumpHosts, func(j JumpHost) bool { return strings.EqualFold(j.Name, c.Jump.Name) }) {
		if data, err = yamlfile.AddItem(data, keyJumps, "", *c.Jump); err != nil {
			return nil, err
		}
		want.JumpHosts = append(want.JumpHosts, *c.Jump)
	}
	at := -1
	if c.Old != nil {
		at = slices.IndexFunc(before.Hosts, func(h Host) bool { return h.Name == c.Old.Name })
		if at < 0 || !reflect.DeepEqual(before.Hosts[at], *c.Old) {
			return nil, errors.New(i18n.Tf("Somebody else has changed %s in the meantime.", c.Old.Name))
		}
	}
	if data, err = followTunnels(data, &want, c.Old, c.New); err != nil {
		return nil, err
	}
	switch {
	case c.Old == nil:
		data, err = yamlfile.AddItem(data, keyHosts, "", *c.New)
		want.Hosts = append(want.Hosts, *c.New)
	case c.New == nil:
		data, err = yamlfile.ChangeItem(data, keyHosts, named(c.Old.Name), nil)
		want.Hosts = slices.Delete(want.Hosts, at, at+1)
	default:
		data, err = yamlfile.ChangeItem(data, keyHosts, named(c.Old.Name), func(item *yaml.Node) error { return c.New.set(item, *c.Old) })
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

// JumpChange is a new, changed or deleted jump host in a list. If the name
// changes, its hosts and tunnels follow.
type JumpChange struct {
	Old *JumpHost // nil for a new one
	New *JumpHost // nil to delete it
}

// Title describes the change.
func (c JumpChange) Title() string {
	switch {
	case c.Old == nil:
		return "Add jump host " + c.New.Name
	case c.New == nil:
		return "Remove jump host " + c.Old.Name
	}
	return "Change jump host " + c.Old.Name
}

// Diff describes the change like List.Diff.
func (c JumpChange) Diff() Changes {
	var before, after List
	if c.Old != nil {
		before.JumpHosts = []JumpHost{*c.Old}
	}
	if c.New != nil {
		after.JumpHosts = []JumpHost{*c.New}
	}
	return after.Diff(before)
}

// Apply works like that of Change.
func (c JumpChange) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil {
		return nil, err
	}
	want := before.clone()
	if c.Old == nil {
		if data, err = yamlfile.AddItem(data, keyJumps, "", *c.New); err != nil {
			return nil, err
		}
		want.JumpHosts = append(want.JumpHosts, *c.New)
		return data, says(data, want, c.New.Name)
	}
	at := slices.IndexFunc(before.JumpHosts, func(j JumpHost) bool { return j.Name == c.Old.Name })
	if at < 0 || !reflect.DeepEqual(before.JumpHosts[at], *c.Old) {
		return nil, errors.New(i18n.Tf("Somebody else has changed %s in the meantime.", c.Old.Name))
	}
	var change func(*yaml.Node) error
	if c.New != nil {
		change, want.JumpHosts[at] = func(item *yaml.Node) error { return c.New.set(item, *c.Old) }, *c.New
	} else {
		want.JumpHosts = slices.Delete(want.JumpHosts, at, at+1)
	}
	for i, h := range before.Hosts {
		if !strings.EqualFold(h.Jump, c.Old.Name) {
			continue
		}
		if c.New == nil {
			return nil, errors.New(i18n.Tf("%s still goes through %s.", h.Name, c.Old.Name))
		}
		if h.Jump = c.New.Name; h.Jump == before.Hosts[i].Jump {
			continue
		}
		if data, err = yamlfile.ChangeItem(data, keyHosts, named(h.Name), func(item *yaml.Node) error { return h.set(item, before.Hosts[i]) }); err != nil {
			return nil, err
		}
		want.Hosts[i] = h
	}
	was, is := &Host{Name: c.Old.Name}, (*Host)(nil)
	if c.New != nil {
		is = &Host{Name: c.New.Name}
	}
	if data, err = followTunnels(data, &want, was, is); err != nil {
		return nil, err
	}
	if data, err = yamlfile.ChangeItem(data, keyJumps, named(c.Old.Name), change); err != nil {
		return nil, err
	}
	return data, says(data, want, c.Old.Name)
}

// followTunnels gives the tunnels of a host its new name. A host that a tunnel needs
// cannot be deleted.
func followTunnels(data []byte, want *List, old, now *Host) ([]byte, error) {
	if old == nil || now != nil && now.Name == old.Name {
		return data, nil
	}
	for i := range want.Tunnels {
		t := &want.Tunnels[i]
		if now == nil && old.called(t.Host) {
			return nil, errors.New(i18n.Tf("The tunnel %s still needs %s.", t.Name, old.Name))
		}
		if !strings.EqualFold(t.Host, old.Name) {
			continue
		}
		before := *t
		t.Host = now.Name
		var err error
		if data, err = yamlfile.ChangeItem(data, keyTunnels, named(t.Name), func(item *yaml.Node) error { return t.set(item, before) }); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// TunnelChange is a new, changed or deleted tunnel in a list.
type TunnelChange struct {
	Old *Tunnel // nil for a new one
	New *Tunnel // nil to delete it
}

// Title describes the change.
func (c TunnelChange) Title() string {
	switch {
	case c.Old == nil:
		return "Add tunnel " + c.New.Name
	case c.New == nil:
		return "Remove tunnel " + c.Old.Name
	}
	return "Change tunnel " + c.Old.Name
}

// Diff describes the change like List.Diff.
func (c TunnelChange) Diff() Changes {
	var before, after List
	if c.Old != nil {
		before.Tunnels = []Tunnel{*c.Old}
	}
	if c.New != nil {
		after.Tunnels = []Tunnel{*c.New}
	}
	return after.Diff(before)
}

// Apply works like that of Change.
func (c TunnelChange) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil {
		return nil, err
	}
	want, at := before.clone(), -1
	if c.Old != nil {
		if at = slices.Index(before.Tunnels, *c.Old); at < 0 {
			return nil, errors.New(i18n.Tf("Somebody else has changed %s in the meantime.", c.Old.Name))
		}
	}
	switch {
	case c.Old == nil:
		data, err = yamlfile.AddItem(data, keyTunnels, "", *c.New)
		want.Tunnels = append(want.Tunnels, *c.New)
	case c.New == nil:
		data, err = yamlfile.ChangeItem(data, keyTunnels, named(c.Old.Name), nil)
		want.Tunnels = slices.Delete(want.Tunnels, at, at+1)
	default:
		data, err = yamlfile.ChangeItem(data, keyTunnels, named(c.Old.Name), func(item *yaml.Node) error { return c.New.set(item, *c.Old) })
		want.Tunnels[at] = *c.New
	}
	if err != nil {
		return nil, err
	}
	return data, says(data, want, cmp.Or(c.Old, c.New).Name)
}

func named(name string) func(*yaml.Node) bool {
	return func(item *yaml.Node) bool {
		_, value := yamlfile.Field(item, "name")
		return value != nil && value.Value == name
	}
}

// Draft is a list with several changes that are saved together.
type Draft struct {
	Base  List
	Edits []Edit
}

// Add makes a further change, if it works.
func (d *Draft) Add(e Edit) error {
	next := Draft{Base: d.Base, Edits: append(slices.Clone(d.Edits), e)}
	if _, err := next.List(); err != nil {
		return err
	}
	*d = next
	return nil
}

// List is the list with all changes.
func (d Draft) List() (List, error) {
	data, err := d.Base.Encode()
	if err == nil {
		data, err = d.Apply(data)
	}
	if err != nil {
		return List{}, err
	}
	return Parse(data)
}

// Title is the title of the only change, or a summary with a line for each.
func (d Draft) Title() string {
	var titles []string
	for _, e := range d.Edits {
		if t := e.Title(); !slices.Contains(titles, t) {
			titles = append(titles, t)
		}
	}
	if len(titles) == 1 {
		return titles[0]
	}
	return "Change " + strconv.Itoa(len(titles)) + " entries\n\n- " + strings.Join(titles, "\n- ")
}

// Diff describes the sum of the changes like List.Diff.
func (d Draft) Diff() Changes {
	now, err := d.List()
	if err != nil {
		return Changes{}
	}
	return now.Diff(d.Base)
}

// Apply makes all changes, or none.
func (d Draft) Apply(data []byte) ([]byte, error) {
	var err error
	for _, e := range d.Edits {
		if data, err = e.Apply(data); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// field is a value of an entry, before and after a change.
type field struct {
	key      string
	old, now any
	empty    bool // now, so that the list does not need it
}

// setFields writes the fields that have changed.
func setFields(item *yaml.Node, fields []field) error {
	var errs []error
	for _, f := range fields {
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

func (h Host) set(item *yaml.Node, old Host) error {
	return setFields(item, []field{
		{"name", old.Name, h.Name, false},
		{"address", old.Address, h.Address, h.Address == ""},
		{"aliases", old.Aliases, h.Aliases, len(h.Aliases) == 0},
		{"port", old.Port, h.Port, h.Port == 0},
		{"user", old.User, h.User, h.User == ""},
		{"jump", old.Jump, h.Jump, h.Jump == ""},
		{"network", old.Network, h.Network, h.Network == ""},
		{"tags", old.Tags, h.Tags, len(h.Tags) == 0},
	})
}

func (j JumpHost) set(item *yaml.Node, old JumpHost) error {
	return setFields(item, []field{
		{"name", old.Name, j.Name, false},
		{"address", old.Address, j.Address, false},
		{"port", old.Port, j.Port, j.Port == 0},
		{"network", old.Network, j.Network, j.Network == ""},
		{"domains", old.Domains, j.Domains, len(j.Domains) == 0},
	})
}

func (t Tunnel) set(item *yaml.Node, old Tunnel) error {
	return setFields(item, []field{
		{"name", old.Name, t.Name, false},
		{"host", old.Host, t.Host, false},
		{"local_port", old.LocalPort, t.LocalPort, false},
		{"target", old.Target, t.Target, false},
	})
}

// Empty reports whether nothing is in the list.
func (l List) Empty() bool {
	return len(l.Networks)+len(l.JumpHosts)+len(l.Hosts)+len(l.Tunnels)+len(l.Snippets) == 0
}

// clone copies the entries, but not what is known of other files.
func (l List) clone() List {
	return List{
		Version:   l.Version,
		Networks:  slices.Clone(l.Networks),
		JumpHosts: slices.Clone(l.JumpHosts),
		Hosts:     slices.Clone(l.Hosts),
		Tunnels:   slices.Clone(l.Tunnels),
		Snippets:  slices.Clone(l.Snippets),
	}
}

// Additions are several new hosts and tunnels, with the jump hosts and networks that they need.
type Additions List

// Title describes the additions.
func (a Additions) Title() string {
	switch {
	case len(a.Tunnels) == 1 && len(a.Hosts) < 2:
		return "Add tunnel " + a.Tunnels[0].Name
	case len(a.Tunnels) > 0:
		return "Add " + strconv.Itoa(len(a.Hosts)+len(a.Tunnels)) + " hosts and tunnels"
	case len(a.Hosts) == 1:
		return "Add " + a.Hosts[0].Name
	}
	return "Add " + strconv.Itoa(len(a.Hosts)) + " hosts"
}

// Diff describes the additions like List.Diff.
func (a Additions) Diff() Changes { return List(a).Diff(List{}) }

// Apply adds everything that the list does not have in the meantime. Entries
// that are there already stay as they are.
func (a Additions) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil {
		return nil, err
	}
	haveNetworks := map[string]bool{}
	for _, v := range before.Networks {
		haveNetworks[strings.ToLower(v.Name)] = true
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
	for _, t := range before.Tunnels {
		have[strings.ToLower(t.Name)] = true
	}
	var networks, jumps, hosts, tunnels []any
	want := before.clone()
	for _, v := range a.Networks {
		if !haveNetworks[strings.ToLower(v.Name)] {
			networks, want.Networks = append(networks, v), append(want.Networks, v)
		}
	}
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
	for _, t := range a.Tunnels {
		if !have[strings.ToLower(t.Name)] {
			tunnels, want.Tunnels = append(tunnels, t), append(want.Tunnels, t)
		}
	}
	if len(networks)+len(hosts)+len(tunnels) == 0 {
		return nil, errors.New(i18n.T("The list has these entries already."))
	}
	for _, add := range []struct {
		key   string
		items []any
	}{{keyNetworks, networks}, {keyJumps, jumps}, {keyHosts, hosts}, {keyTunnels, tunnels}} {
		if len(add.items) == 0 {
			continue
		}
		if data, err = yamlfile.AddItem(data, add.key, "", add.items...); err != nil {
			return nil, err
		}
	}
	if err := says(data, want, "hosts"); err != nil {
		return nil, err
	}
	return data, nil
}

// Create makes a new list, which can still be empty.
type Create struct {
	Name     string
	List     List
	Pipeline *Pipeline // to add as well, for a repository
}

// Title describes the new list.
func (c Create) Title() string { return "Create the list " + c.Name }

// Diff describes the list like List.Diff.
func (c Create) Diff() Changes { return c.List.Diff(List{}) }

// Apply only works as long as nobody else has created the list.
func (c Create) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil || !before.Empty() {
		return nil, errors.New(i18n.T("The file exists already."))
	}
	if data, err = c.List.Encode(); err != nil {
		return nil, err
	}
	return data, says(data, c.List, c.Name)
}

// says checks that a changed text means what it should. ssc never writes a list
// that says something else than what was asked for.
func says(data []byte, want List, what string) error {
	after, err := Parse(data)
	if err != nil {
		return err
	}
	want.Borrowed, want.BorrowedNetworks = nil, nil // never in the text
	if !after.Diff(want).None() || len(after.Networks) != len(want.Networks) || len(after.Hosts) != len(want.Hosts) || len(after.JumpHosts) != len(want.JumpHosts) || len(after.Tunnels) != len(want.Tunnels) || len(after.Snippets) != len(want.Snippets) {
		return errors.New(i18n.Tf("Please change %s in the file by hand.", what))
	}
	return nil
}

// Slug turns the title of a change into a part of a branch name.
func Slug(title string) string {
	title, _, _ = strings.Cut(title, "\n")
	return strings.Trim(slug.ReplaceAllString(strings.ToLower(title), "-"), "-")
}
