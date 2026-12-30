package hostlist

import (
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// VPN describes how ssc checks whether a VPN is connected, using only portable
// checks that work on Linux, macOS and Windows. At least one check is required;
// any matching check counts as connected.
type VPN struct {
	Name    string   `yaml:"name"`
	Subnets []string `yaml:"subnets,omitempty,flow"` // local interface CIDRs, e.g. 192.0.2.0/24
	DNS     string   `yaml:"dns,omitempty"`          // internal host name that resolves only on the VPN
	Probe   string   `yaml:"probe,omitempty"`        // internal host:port reachable over TCP
}

// Check reports values that a VPN cannot have.
func (v VPN) Check() []error {
	c := checker{name: v.Name}
	c.want(validName.MatchString(v.Name), "name", v.Name)
	for _, s := range v.Subnets {
		p, err := netip.ParsePrefix(s)
		c.want(err == nil && !strings.Contains(s, "%") && p.IsValid(), "subnets", s)
	}
	if v.DNS != "" {
		_, isIP := netip.ParseAddr(v.DNS)
		c.want(validName.MatchString(v.DNS) && isIP != nil, "dns", v.DNS)
	}
	if v.Probe != "" {
		ok := splitService(v.Probe)
		c.want(ok, "probe", v.Probe)
	}
	if len(v.Subnets) == 0 && v.DNS == "" && v.Probe == "" {
		c.wrong = append(c.wrong, invalid{"", i18n.Tf("%s: at least one of subnets, dns or probe is needed", v.Name)})
	}
	return c.wrong
}

// Summary returns a short description of the configured checks.
func (v VPN) Summary() string {
	var parts []string
	if len(v.Subnets) > 0 {
		parts = append(parts, i18n.Tf("subnets %s", strings.Join(v.Subnets, ", ")))
	}
	if v.DNS != "" {
		parts = append(parts, "DNS "+v.DNS)
	}
	if v.Probe != "" {
		parts = append(parts, i18n.Tf("probe %s", v.Probe))
	}
	return strings.Join(parts, ", ")
}

func (v VPN) describe() string { return v.Summary() }

func (v VPN) sameChecks(o VPN) bool {
	if !strings.EqualFold(v.DNS, o.DNS) || !strings.EqualFold(v.Probe, o.Probe) || len(v.Subnets) != len(o.Subnets) {
		return false
	}
	norm := func(list []string) []string {
		out := make([]string, 0, len(list))
		for _, s := range list {
			if p, err := netip.ParsePrefix(s); err == nil {
				out = append(out, p.Masked().String())
			} else {
				out = append(out, strings.ToLower(s))
			}
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(v.Subnets), norm(o.Subnets))
}

func (v VPN) set(item *yaml.Node, old VPN) error {
	return setFields(item, []field{
		{"name", old.Name, v.Name, false},
		{"subnets", old.Subnets, v.Subnets, len(v.Subnets) == 0},
		{"dns", old.DNS, v.DNS, v.DNS == ""},
		{"probe", old.Probe, v.Probe, v.Probe == ""},
	})
}

// VPNChange is a new, changed or deleted VPN in a list. If the name changes, jump
// hosts and hosts that use it follow; one that is still in use cannot be deleted.
type VPNChange struct {
	Old *VPN // nil for a new one
	New *VPN // nil to delete it
}

// Title describes the change.
func (c VPNChange) Title() string {
	switch {
	case c.Old == nil:
		return "Add VPN " + c.New.Name
	case c.New == nil:
		return "Remove VPN " + c.Old.Name
	}
	return "Change VPN " + c.Old.Name
}

// Diff describes the change like List.Diff.
func (c VPNChange) Diff() Changes {
	var before, after List
	if c.Old != nil {
		before.VPNs = []VPN{*c.Old}
	}
	if c.New != nil {
		after.VPNs = []VPN{*c.New}
	}
	return after.Diff(before)
}

// Apply works like that of Change.
func (c VPNChange) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil {
		return nil, err
	}
	want := before.clone()
	if c.Old == nil {
		if data, err = yamlfile.AddItem(data, keyVPNs, "", *c.New); err != nil {
			return nil, err
		}
		want.VPNs = append(want.VPNs, *c.New)
		return data, says(data, want, c.New.Name)
	}
	at := slices.IndexFunc(before.VPNs, func(v VPN) bool { return v.Name == c.Old.Name })
	if at < 0 || !reflect.DeepEqual(before.VPNs[at], *c.Old) {
		return nil, errors.New(i18n.Tf("Somebody else has changed %s in the meantime.", c.Old.Name))
	}
	var change func(*yaml.Node) error
	if c.New != nil {
		change, want.VPNs[at] = func(item *yaml.Node) error { return c.New.set(item, *c.Old) }, *c.New
	} else {
		want.VPNs = slices.Delete(want.VPNs, at, at+1)
	}
	for i, j := range before.JumpHosts {
		if !strings.EqualFold(j.VPN, c.Old.Name) {
			continue
		}
		if c.New == nil {
			return nil, errors.New(i18n.Tf("%s still needs the VPN %s.", j.Name, c.Old.Name))
		}
		if j.VPN = c.New.Name; j.VPN == before.JumpHosts[i].VPN {
			continue
		}
		if data, err = yamlfile.ChangeItem(data, keyJumps, named(j.Name), func(item *yaml.Node) error { return j.set(item, before.JumpHosts[i]) }); err != nil {
			return nil, err
		}
		want.JumpHosts[i] = j
	}
	for i, h := range before.Hosts {
		if !strings.EqualFold(h.VPN, c.Old.Name) {
			continue
		}
		if c.New == nil {
			return nil, errors.New(i18n.Tf("%s still needs the VPN %s.", h.Name, c.Old.Name))
		}
		if h.VPN = c.New.Name; h.VPN == before.Hosts[i].VPN {
			continue
		}
		if data, err = yamlfile.ChangeItem(data, keyHosts, named(h.Name), func(item *yaml.Node) error { return h.set(item, before.Hosts[i]) }); err != nil {
			return nil, err
		}
		want.Hosts[i] = h
	}
	if data, err = yamlfile.ChangeItem(data, keyVPNs, named(c.Old.Name), change); err != nil {
		return nil, err
	}
	return data, says(data, want, c.Old.Name)
}
