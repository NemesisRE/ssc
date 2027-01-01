package hostlist

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// Finding is something wrong with a list.
type Finding struct {
	Line    int  // 0 if it belongs to no line
	Warning bool // the list works, but probably not as intended
	Text    string
}

// problem is a finding at an entry of a list, whose line is not known yet.
type problem struct {
	key     string // jump_hosts, hosts, tunnels or snippets, empty for the list itself
	at      int    // number of the entry
	field   string
	warning bool
	text    string
}

const (
	keyNetworks = "networks"
	keyJumps    = "jump_hosts"
	keyHosts    = "hosts"
	keyTunnels  = "tunnels"
	keySnippets = "snippets"
)

// validate finds what makes a list invalid. It also cleans the domains.
func (l *List) validate() []problem {
	var out []problem
	networks := map[string]bool{} // no names for ssh, so they can be the same as others
	for i, v := range l.Networks {
		out = append(append(out, once(networks, keyNetworks, i, "name", v.Name)...), entry(keyNetworks, i, v.Check())...)
	}
	seen := map[string]bool{}
	for i, j := range l.JumpHosts {
		for n, d := range j.Domains {
			j.Domains[n] = ParseDomain(d).String()
		}
		out = append(append(out, once(seen, keyJumps, i, "name", j.Name)...), entry(keyJumps, i, j.check())...)
	}
	for i, h := range l.Hosts {
		out = append(out, once(seen, keyHosts, i, "name", h.Name)...)
		for _, a := range h.Aliases {
			out = append(out, once(seen, keyHosts, i, "aliases", a)...)
		}
		out = append(out, entry(keyHosts, i, h.Check())...)
	}
	for i, t := range l.Tunnels {
		out = append(append(out, once(seen, keyTunnels, i, "name", t.Name)...), entry(keyTunnels, i, t.Check())...)
	}
	snippets := map[string]bool{} // no names for ssh, so they can be the same as others
	for i, s := range l.Snippets {
		out = append(append(out, once(snippets, keySnippets, i, "name", s.Name)...), entry(keySnippets, i, s.Check())...)
	}
	return out
}

func once(seen map[string]bool, key string, at int, field, name string) []problem {
	low := strings.ToLower(name)
	if seen[low] {
		return []problem{{key: key, at: at, field: field, text: i18n.Tf("%s is listed twice", name)}}
	}
	seen[low] = true
	return nil
}

func entry(key string, at int, wrong []error) []problem {
	out := make([]problem, len(wrong))
	for i, err := range wrong {
		out[i] = problem{key: key, at: at, text: err.Error()}
		if e, ok := errors.AsType[invalid](err); ok {
			out[i].field = e.field
		}
	}
	return out
}

// lint finds what is allowed but hardly intended. together are other lists that are
// used with this one.
func (l *List) lint(together []List) []problem {
	var out []problem
	warn := func(key string, at int, field, text string) {
		out = append(out, problem{key: key, at: at, field: field, warning: true, text: text})
	}
	if l.Empty() {
		warn("", 0, "", i18n.T("The list has no hosts."))
	}
	knownNetwork := func(name string) bool {
		return l.HasNetwork(name) || slices.ContainsFunc(together, func(t List) bool { return t.HasNetwork(name) })
	}
	known, addresses, domains := map[string]bool{}, map[string]string{}, map[string]string{}
	for i, j := range l.JumpHosts {
		known[strings.ToLower(j.Name)] = true
		addresses[strings.ToLower(j.Address)] = j.Name
		if j.Network != "" && !knownNetwork(j.Network) {
			warn(keyJumps, i, "network", i18n.Tf("%s: the list has no network %s", j.Name, j.Network))
		}
		for _, text := range j.Domains {
			d := ParseDomain(text).Name
			low := strings.ToLower(d)
			if other, taken := domains[low]; taken {
				warn(keyJumps, i, "domains", i18n.Tf("%s: the domain %s already belongs to %s", j.Name, d, other))
				continue
			}
			domains[low] = j.Name
		}
	}
	type place struct {
		address, jump string
		port          int
	}
	places := map[place]string{}
	for i, h := range l.Hosts {
		jump := strings.ToLower(h.Jump)
		if jump != "" && !h.direct() && !known[jump] && !slices.ContainsFunc(together, func(t List) bool { return t.HasJump(jump) }) {
			warn(keyHosts, i, "jump", i18n.Tf("%s: the list has no jump host %s, so the host is missing for everybody without one of that name", h.Name, h.Jump))
		}
		if h.Network != "" && !knownNetwork(h.Network) {
			warn(keyHosts, i, "network", i18n.Tf("%s: the list has no network %s", h.Name, h.Network))
		}
		for _, a := range h.Aliases {
			if other, taken := addresses[strings.ToLower(a)]; taken {
				warn(keyHosts, i, "aliases", i18n.Tf("%s: the alias %s belongs to %s and is left out.", h.Name, a, other))
			}
		}
		at := place{strings.ToLower(cmp.Or(h.Address, h.Name)), jump, cmp.Or(h.Port, 22)}
		if other, taken := places[at]; taken {
			warn(keyHosts, i, "address", i18n.Tf("%s has the same address as %s", h.Name, other))
		} else {
			places[at] = h.Name
		}
		if _, lost := JoinTags(nil, slices.DeleteFunc(slices.Clone(h.Tags), func(t string) bool { return !tags.Valid(t) })); len(lost) > 0 {
			warn(keyHosts, i, "tags", i18n.Tf("%s: the tag %s excludes another one of the same host", h.Name, strings.Join(lost, ", ")))
		}
	}
	ports := map[int]string{}
	for i, t := range l.Tunnels {
		if !l.Reaches(t.Host) && !slices.ContainsFunc(together, func(o List) bool { return o.Reaches(t.Host) }) {
			warn(keyTunnels, i, "host", i18n.Tf("%s: the list has no host %s, so the tunnel is missing for everybody without one of that name", t.Name, t.Host))
		}
		if other, taken := ports[t.LocalPort]; taken {
			warn(keyTunnels, i, "local_port", i18n.Tf("%s has the same local port as %s, so only one of them can run at a time", t.Name, other))
		} else {
			ports[t.LocalPort] = t.Name
		}
	}
	return out
}

// Check reports everything that is wrong with the text of a list, by line.
// together are other lists that are used with it.
func Check(data []byte, together ...List) (List, []Finding) {
	var l List
	if _, err := yamlfile.Decode(data, &l); err != nil {
		var out []Finding
		if all, ok := errors.AsType[yamlfile.Problems](err); ok {
			for _, p := range all {
				out = append(out, Finding{Line: p.Line, Text: p.Text})
			}
		}
		return List{}, out
	}
	var found []problem
	if l.Version != version {
		found = []problem{{field: "version", text: i18n.Tf("ssc does not know version %d of the list", l.Version)}}
	} else {
		found = append(l.validate(), l.lint(together)...)
	}
	var doc yaml.Node
	_ = yaml.Unmarshal(data, &doc) // has worked above
	out := make([]Finding, len(found))
	for i, p := range found {
		out[i] = Finding{Line: p.line(&doc), Warning: p.warning, Text: p.text}
	}
	slices.SortStableFunc(out, func(a, b Finding) int { return cmp.Compare(a.Line, b.Line) })
	return l, out
}

// line is that of the field, or else of the entry.
func (p problem) line(doc *yaml.Node) int {
	if len(doc.Content) == 0 {
		return 0
	}
	node := doc.Content[0]
	if p.key != "" {
		_, list := yamlfile.Field(node, p.key)
		if list != nil && list.Kind == yaml.AliasNode {
			list = list.Alias
		}
		if list == nil || p.at >= len(list.Content) {
			return 0
		}
		node = list.Content[p.at]
	}
	if name, _ := yamlfile.Field(node, p.field); name != nil {
		return name.Line
	}
	if p.key == "" {
		return 0
	}
	return node.Line
}
