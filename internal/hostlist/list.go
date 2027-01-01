// Package hostlist reads the lists of hosts that people share, from Git repositories or
// files, and turns them into one file for ssh.
//
// Whoever may change a list could lead others to a foreign jump host. So only
// checked fields count, never raw options of ssh, and ssc shows every change
// before it takes it over. The commands of snippets are the only free text, see Snippet.
package hostlist

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

const version = 1

// List is what a file contains.
type List struct {
	Version   int        `yaml:"version"`
	Networks  []Network  `yaml:"networks,omitempty"`
	JumpHosts []JumpHost `yaml:"jump_hosts,omitempty"`
	Hosts     []Host     `yaml:"hosts,omitempty"`
	Tunnels   []Tunnel   `yaml:"tunnels,omitempty"`
	Snippets  []Snippet  `yaml:"snippets,omitempty"`

	// Borrowed are jump hosts that its hosts need from other files of the same
	// repository. They are never written into the list.
	Borrowed []Borrowed `yaml:"-"`
	near     []Borrowed // all that these files have

	// BorrowedNetworks are networks that its entries need from other files of the same
	// repository. They are never written into the list.
	BorrowedNetworks []BorrowedNetwork `yaml:"-"`
	nearNetworks     []BorrowedNetwork // all that these files have
}

// JumpHost is a way to other hosts.
type JumpHost struct {
	Name    string `yaml:"name"`
	Address string `yaml:"address"`
	Port    int    `yaml:"port,omitempty"`
	Network string `yaml:"network,omitempty"`

	// Domains are domains with everything below, also hosts that are not listed. Each
	// can have a user and a port, see Domain.
	Domains []string `yaml:"domains,omitempty,flow"`
}

// Host is a machine, by its full name.
type Host struct {
	Name    string   `yaml:"name"`
	Address string   `yaml:"address,omitempty"`      // if it differs from the name
	Aliases []string `yaml:"aliases,omitempty,flow"` // further names or IP addresses
	Port    int      `yaml:"port,omitempty"`
	User    string   `yaml:"user,omitempty"` // only for one that everybody shares
	Jump    string   `yaml:"jump,omitempty"`
	Network string   `yaml:"network,omitempty"`
	Tags    []string `yaml:"tags,omitempty,flow"`
}

var (
	validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	validUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@\\-]*$`)
)

func isAddress(s string) bool {
	if _, err := netip.ParseAddr(s); err == nil {
		return !strings.Contains(s, "%")
	}
	return validName.MatchString(s)
}

func validPort(p int) bool { return p >= 0 && p < 65536 }

// Parse reads a list. One error refuses the whole list: a host that is left out
// because of a typo would look like one that was removed.
func Parse(data []byte) (List, error) {
	var l List
	if _, err := yamlfile.Decode(data, &l); err != nil {
		return List{}, err
	}
	if err := l.valid(); err != nil {
		return List{}, err
	}
	return l, nil
}

func (l *List) valid() error {
	if l.Version != version {
		return errors.New(i18n.Tf("ssc does not know version %d of the list", l.Version))
	}
	var wrong []error
	for _, p := range l.validate() {
		wrong = append(wrong, errors.New(p.text))
	}
	return errors.Join(wrong...)
}

// invalid is a value that a list cannot have.
type invalid struct{ field, text string }

func (e invalid) Error() string { return e.text }

// checker collects the values of an entry that are not valid.
type checker struct {
	name  string
	wrong []error
}

func (c *checker) want(ok bool, field, value string) {
	if !ok {
		c.wrong = append(c.wrong, invalid{field, i18n.Tf("%s: %s %q is not valid", c.name, field, value)})
	}
}

func (j JumpHost) check() []error {
	c := checker{name: j.Name}
	c.want(validName.MatchString(j.Name) && !strings.EqualFold(j.Name, NoJump), "name", j.Name)
	c.want(isAddress(j.Address), "address", j.Address)
	c.want(validPort(j.Port), "port", fmt.Sprint(j.Port))
	c.want(j.Network == "" || validName.MatchString(j.Network), "network", j.Network)
	for _, d := range j.Domains {
		c.want(ParseDomain(d).valid(), "domains", d)
	}
	return c.wrong
}

// Check reports values that a list cannot have.
func (h Host) Check() []error {
	c := checker{name: h.Name}
	c.want(isAddress(h.Name), "name", h.Name)
	c.want(h.Address == "" || isAddress(h.Address), "address", h.Address)
	for _, a := range h.Aliases {
		c.want(isAddress(a), "aliases", a)
	}
	c.want(validPort(h.Port), "port", fmt.Sprint(h.Port))
	c.want(h.User == "" || validUser.MatchString(h.User), "user", h.User)
	c.want(h.Jump == "" || validName.MatchString(h.Jump), "jump", h.Jump)
	c.want(h.Network == "" || validName.MatchString(h.Network), "network", h.Network)
	for _, t := range h.Tags {
		c.want(tags.Valid(t), "tags", t)
	}
	return c.wrong
}

// Encode writes a list in the form that Parse reads.
func (l List) Encode() ([]byte, error) {
	l.Version = version
	return yamlfile.Encode(l)
}

// Named is a list and the name of its source.
type Named struct {
	Name string
	List List

	Git, Path string         // where it comes from, if that is a repository
	Ports     map[string]int // other local ports of tunnels for this user, by name in lower case
}

// borrowed returns the jump hosts from other files that src needs, and why some
// cannot be used. If such a file is in use as well, its state there counts, so that a
// jump host never is two machines at once.
func (src Named) borrowed(lists []Named) (jumps []JumpHost, unclear []Borrowed) {
	for _, b := range src.List.Borrowed {
		if b.Other != "" {
			unclear = append(unclear, b)
			continue
		}
		j := b.JumpHost
		for _, l := range lists {
			if l.Git != src.Git || l.Path != b.File {
				continue
			}
			for _, o := range l.List.JumpHosts {
				if strings.EqualFold(o.Name, j.Name) {
					j = o
				}
			}
		}
		jumps = append(jumps, j)
	}
	return jumps, unclear
}

// Combined is the sum of all lists.
type Combined struct {
	List
	From          map[string]string // host in lower case -> source that named it first
	TunnelFrom    map[string]string // the same for tunnels
	NetworkFrom   map[string]string // the same for networks
	jumps         map[string]string // the same for jump hosts
	domains       []route           // of all jump hosts
	order         []string          // names of the sources
	Notes         []string          // what the lists disagree about
	Lacks         []string          // jump hosts that hosts need, but no list has
	LacksNetworks []string          // networks that jump hosts or hosts need, but no list has
}

// Combine merges lists. The first one that sets a value wins. own tells whether
// the user's config has a name.
func Combine(lists []Named, own func(name string) bool) Combined {
	out := Combined{Version: version, From: map[string]string{}, TunnelFrom: map[string]string{}, NetworkFrom: map[string]string{}, jumps: map[string]string{}}
	note := func(text string) { out.Notes = append(out.Notes, text) }
	networks, jumps, hosts, domains := map[string]int{}, map[string]int{}, map[string]int{}, map[string]route{}
	for _, src := range lists {
		out.order = append(out.order, src.Name)
		foreign := map[string]bool{} // names that mean another machine here
		borrowedNetworks, unclearNetworks := src.borrowedNetworks(lists)
		for _, b := range unclearNetworks {
			note(i18n.Tf("The network %s is another one in %s than in %s, so ssc uses neither.", b.Name, b.File, b.Other))
		}
		for _, v := range slices.Concat(src.List.Networks, borrowedNetworks) {
			key := strings.ToLower(v.Name)
			if at, ok := networks[key]; !ok {
				networks[key], out.NetworkFrom[key] = len(out.Networks), src.Name
				v.Subnets = slices.Clone(v.Subnets)
				out.Networks = append(out.Networks, v)
			} else if !out.Networks[at].sameChecks(v) {
				note(i18n.Tf("The network %s is another one in %s than in %s, which wins.", v.Name, src.Name, out.NetworkFrom[key]))
			}
		}
		borrowed, unclear := src.borrowed(lists)
		for _, b := range unclear {
			if !own(b.Name) {
				foreign[strings.ToLower(b.Name)] = true
				note(i18n.Tf("The jump host %s is another one in %s than in %s. Hosts behind it are missing from %s.", b.Name, b.File, b.Other, src.Name))
			}
		}
		for _, j := range slices.Concat(src.List.JumpHosts, borrowed) {
			key := strings.ToLower(j.Name)
			at, ok := jumps[key]
			switch {
			case !ok:
				at = len(out.JumpHosts)
				jumps[key], out.jumps[key] = at, src.Name
				out.JumpHosts = append(out.JumpHosts, JumpHost{Name: j.Name, Address: j.Address, Port: j.Port, Network: j.Network})
			case !out.JumpHosts[at].sameMachine(j):
				foreign[key] = true
				note(i18n.Tf("The jump host %s is another one in %s than in %s. Hosts behind it are missing from %s.", j.Name, src.Name, out.jumps[key], src.Name))
				continue
			case j.Network != "":
				if out.JumpHosts[at].Network == "" {
					out.JumpHosts[at].Network = j.Network
				} else if !strings.EqualFold(out.JumpHosts[at].Network, j.Network) {
					note(i18n.Tf("%s: %s is %q in %s, %q from another list wins.", j.Name, "Network", j.Network, src.Name, out.JumpHosts[at].Network))
				}
			}
			for _, text := range j.Domains {
				d := ParseDomain(text)
				key := strings.ToLower(d.Name)
				switch before, taken := domains[key]; {
				case !taken:
					domains[key] = route{Domain: d, jump: j.Name, list: out.jumps[strings.ToLower(j.Name)]}
					out.domains = append(out.domains, domains[key])
					out.JumpHosts[at].Domains = append(out.JumpHosts[at].Domains, text)
				case !strings.EqualFold(before.jump, j.Name):
					note(i18n.Tf("%s: %s is %q in %s, %q from another list wins.", d.Name, "ProxyJump", j.Name, src.Name, before.jump))
				case !strings.EqualFold(before.String(), d.String()):
					note(i18n.Tf("%s: %s is %q in %s, %q from another list wins.", d.Name, i18n.T("Domains"), d.String(), src.Name, before.String()))
				}
			}
		}
		for _, h := range src.List.Hosts {
			key := strings.ToLower(h.Name)
			if foreign[strings.ToLower(h.Jump)] {
				continue
			}
			at, ok := hosts[key]
			if !ok {
				hosts[key], out.From[key] = len(out.Hosts), src.Name
				h.Tags, h.Aliases = slices.Clone(h.Tags), slices.Clone(h.Aliases)
				out.Hosts = append(out.Hosts, h)
				continue
			}
			o := &out.Hosts[at]
			keep := func(field, first, second string) string {
				if first != "" && second != "" && !strings.EqualFold(first, second) {
					note(i18n.Tf("%s: %s is %q in %s, %q from another list wins.", h.Name, field, second, src.Name, first))
				}
				return cmp.Or(first, second)
			}
			o.Address, o.User, o.Jump, o.Network = keep("HostName", o.Address, h.Address), keep("User", o.User, h.User), keep("ProxyJump", o.Jump, h.Jump), keep("Network", o.Network, h.Network)
			if o.Port != 0 && h.Port != 0 {
				keep("Port", fmt.Sprint(o.Port), fmt.Sprint(h.Port))
			}
			o.Port = cmp.Or(o.Port, h.Port)
			o.Aliases = append(o.Aliases, h.Aliases...)
			var lost []string
			o.Tags, lost = JoinTags(o.Tags, h.Tags)
			for _, t := range lost {
				note(i18n.Tf("%s: the tag %s from %s conflicts with another list and is left out.", h.Name, t, src.Name))
			}
		}
	}
	lackNetwork := func(name string) {
		if name == "" {
			return
		}
		low := strings.ToLower(name)
		if _, ok := networks[low]; !ok && !slices.Contains(out.LacksNetworks, low) {
			out.LacksNetworks = append(out.LacksNetworks, low)
		}
	}
	for _, j := range out.JumpHosts {
		lackNetwork(j.Network)
	}
	out.Hosts = slices.DeleteFunc(out.Hosts, func(h Host) bool {
		_, known := jumps[strings.ToLower(h.Jump)]
		_, isJump := jumps[strings.ToLower(h.Name)]
		if h.Jump != "" && !h.direct() && !known && !own(h.Jump) {
			note(i18n.Tf("%s is missing: no list has its jump host %s.", h.Name, h.Jump))
			if !slices.Contains(out.Lacks, strings.ToLower(h.Jump)) {
				out.Lacks = append(out.Lacks, strings.ToLower(h.Jump))
			}
			return true
		}
		if !isJump {
			lackNetwork(h.Network)
		}
		return isJump
	})
	for _, text := range out.dropAliases() {
		note(text)
	}
	slices.SortFunc(out.Hosts, func(a, b Host) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	for _, src := range lists {
		for _, text := range out.addTunnels(src, own) {
			note(text)
		}
	}
	return out
}

// dropAliases leaves every name with one host: the one that is called so, or else
// the first one that has it as an alias. It returns what it had to take away.
func (l List) dropAliases() []string {
	owner := map[string]string{}
	for _, j := range l.JumpHosts {
		owner[strings.ToLower(j.Name)], owner[strings.ToLower(j.Address)] = j.Name, j.Name
	}
	for _, h := range l.Hosts {
		owner[strings.ToLower(h.Name)] = h.Name
	}
	var notes []string
	for i := range l.Hosts {
		h := &l.Hosts[i]
		h.Aliases = slices.DeleteFunc(h.Aliases, func(a string) bool {
			other, taken := owner[strings.ToLower(a)]
			if !taken {
				owner[strings.ToLower(a)] = h.Name
			} else if other != h.Name {
				notes = append(notes, i18n.Tf("%s: the alias %s belongs to %s and is left out.", h.Name, a, other))
			}
			return taken
		})
	}
	return notes
}

// JoinTags adds the tags of more to list. Of a scoped group, the value in list
// stays, and the other one is returned as lost.
func JoinTags(list, more []string) (joined, lost []string) {
	for _, t := range more {
		next, err := tags.Add(list, t, false)
		if err != nil {
			lost = append(lost, t)
			continue
		}
		list = next
	}
	return list, lost
}

// Render writes the file for ssh with what comes from one of the lists. It is
// empty if the others or the user have everything already. ssh reads these files
// after the user's own ones, so what they say wins. own reports names that the
// user's config has; these hosts are left out. The most exact domain counts for a
// host, no matter which list has it, and the values of the host itself come first.
func (l Combined) Render(source string, own func(name string) bool) string {
	var b strings.Builder
	short := l.shortNames(own)
	for _, j := range l.JumpHosts {
		if own(j.Name) || l.jumps[strings.ToLower(j.Name)] != source {
			continue
		}
		names := []string{j.Name}
		if !strings.EqualFold(j.Name, j.Address) && !own(j.Address) {
			names = append(names, j.Address)
		}
		fmt.Fprintf(&b, "\nHost %s\n  HostName %s\n", strings.Join(names, " "), j.Address)
		if j.Port != 0 {
			fmt.Fprintf(&b, "  Port %d\n", j.Port)
		}
		b.WriteString("  ProxyJump none\n")
	}
	for _, h := range l.Hosts {
		if own(h.Name) || l.From[strings.ToLower(h.Name)] != source {
			continue
		}
		names := []string{h.Name}
		if s := short[h.Name]; s != "" {
			names = []string{s, h.Name}
		}
		for _, a := range h.Aliases {
			if !own(a) && !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, a) }) {
				names = append(names, a)
			}
		}
		fmt.Fprintf(&b, "\nHost %s\n  HostName %s\n", strings.Join(names, " "), cmp.Or(h.Address, h.Name))
		if filled, apart := l.withDomain(h); apart {
			h = filled
		}
		writeFinal(&b, names, h)
	}
	for _, t := range l.Tunnels {
		h, ok := l.machine(t.Host)
		if !ok || own(t.Name) || own(t.Host) {
			continue
		}
		file := l.TunnelFrom[strings.ToLower(t.Name)]
		// Before the domain, which would otherwise win against the values of the host.
		if r, found := l.routeOf(cmp.Or(h.Address, h.Name)); found && slices.Index(l.order, r.list) < slices.Index(l.order, file) {
			file = r.list
		}
		if file == source {
			writeFinal(&b, []string{t.Name}, h)
		}
	}
	for _, g := range l.groups(source) {
		var words []string
		for _, d := range g.names {
			words = append(words, "*."+d)
		}
		for _, d := range g.except {
			words = append(words, "!*."+d)
		}
		for _, other := range l.JumpHosts { // a jump host never goes through another one
			words = append(words, "!"+other.Address)
		}
		for _, address := range l.exceptions(g.route, own) {
			words = append(words, "!"+address)
		}
		fmt.Fprintf(&b, "\nMatch final host %s\n", strings.Join(words, ","))
		writeValues(&b, Host{Port: g.Port, User: g.User, Jump: g.jump})
	}
	if b.Len() == 0 {
		return ""
	}
	return header(source) + b.String()
}

func header(source string) string {
	return fmt.Sprintf("# Created by ssc from the shared list %s. ssc replaces this file, so do not edit it.\n", source)
}

// writeFinal writes the values of a host for the final reading, so that the user's
// patterns for the domain have their say before, also for the short name.
func writeFinal(b *strings.Builder, names []string, h Host) {
	if h.Port != 0 || h.User != "" || h.Jump != "" {
		fmt.Fprintf(b, "Match final originalhost %s\n", strings.Join(names, ","))
		writeValues(b, h)
	}
}

func writeValues(b *strings.Builder, h Host) {
	if h.Port != 0 {
		fmt.Fprintf(b, "  Port %d\n", h.Port)
	}
	if h.User != "" {
		fmt.Fprintf(b, "  User %s\n", h.User)
	}
	if h.Jump != "" {
		fmt.Fprintf(b, "  ProxyJump %s\n", h.Jump)
	}
}

// shortNames gives hosts their first label as a name. If it is not clear which
// host is meant, all of them get the next label as well, such as web01_example.
func (l List) shortNames(own func(string) bool) map[string]string {
	count := map[string]int{}
	name := func(h Host, labels int) string {
		parts := strings.Split(h.Name, ".")
		if _, err := netip.ParseAddr(h.Name); err == nil || len(parts) < 2 || labels > len(parts) {
			return ""
		}
		if labels == 1 {
			return parts[0]
		}
		return parts[0] + "_" + strings.Join(parts[1:labels], ".")
	}
	most := 0
	for _, h := range l.Hosts {
		parts := strings.Count(h.Name, ".") + 1
		most = max(most, parts)
		count[strings.ToLower(h.Name)]++
		for _, a := range h.Aliases {
			if !strings.EqualFold(a, name(h, 1)) {
				count[strings.ToLower(a)]++
			}
		}
		for n := 1; n <= parts; n++ {
			if s := name(h, n); s != "" {
				count[strings.ToLower(s)]++
			}
		}
	}
	for _, j := range l.JumpHosts {
		count[strings.ToLower(j.Name)]++
	}
	for _, t := range l.Tunnels {
		count[strings.ToLower(t.Name)]++
	}
	out := map[string]string{}
	for _, h := range l.Hosts {
		for n := 1; n <= most; n++ {
			if s := name(h, n); s != "" && count[strings.ToLower(s)] == 1 && !own(s) {
				out[h.Name] = s
				break
			}
		}
	}
	return out
}

// Changes describes in lines what is new, different or gone.
type Changes struct{ Networks, Jumps, Hosts, Tunnels, Snippets []string }

// All returns all lines. Networks and jump hosts come first: a wrong one can do the most harm.
func (c Changes) All() []string {
	return slices.Concat(c.Networks, c.Jumps, c.Hosts, c.Tunnels, c.Snippets)
}

// None reports that everything stays as it is.
func (c Changes) None() bool { return len(c.All()) == 0 }

// Diff describes what changes from old to l.
func (l List) Diff(old List) Changes {
	var out Changes
	describeNetwork := func(v BorrowedNetwork) string {
		if v.Other != "" {
			return i18n.Tf("another one in %s than in %s, so ssc uses neither", v.File, v.Other)
		}
		text := v.describe()
		if v.File != "" {
			text += ", " + i18n.Tf("from %s", v.File)
		}
		return text
	}
	out.Networks = diff(old.allNetworks(), l.allNetworks(), func(v BorrowedNetwork) string { return v.Name }, describeNetwork)
	describe := func(j Borrowed) string {
		if j.Other != "" {
			return i18n.Tf("another one in %s than in %s, so ssc uses neither", j.File, j.Other)
		}
		text := j.Address
		if j.Port != 0 {
			text += fmt.Sprintf(":%d", j.Port)
		}
		if j.Network != "" {
			text += ", network " + j.Network
		}
		if len(j.Domains) > 0 {
			var domains []string
			for _, d := range j.Domains {
				domains = append(domains, ParseDomain(d).pattern())
			}
			text += " (" + strings.Join(domains, " ") + ")"
		}
		if j.File != "" {
			text += ", " + i18n.Tf("from %s", j.File)
		}
		return text
	}
	out.Jumps = diff(old.ways(), l.ways(), func(j Borrowed) string { return j.Name }, describe)
	out.Hosts = diff(old.Hosts, l.Hosts, func(h Host) string { return h.Name }, func(h Host) string {
		var parts []string
		add := func(name, value string) {
			if value != "" {
				parts = append(parts, name+" "+value)
			}
		}
		add("HostName", h.Address)
		add(i18n.T("Aliases"), strings.Join(h.Aliases, " "))
		if h.Port != 0 {
			add("Port", fmt.Sprint(h.Port))
		}
		add("User", h.User)
		add("ProxyJump", h.Jump)
		add("Network", h.Network)
		return strings.Join(append(parts, h.Tags...), ", ")
	})
	out.Tunnels = diff(old.Tunnels, l.Tunnels, func(t Tunnel) string { return t.Name }, Tunnel.describe)
	out.Snippets = diffSnippets(old.Snippets, l.Snippets)
	return out
}

// allNetworks returns all networks of the list, those of other files last.
func (l List) allNetworks() []BorrowedNetwork {
	var out []BorrowedNetwork
	for _, v := range l.Networks {
		out = append(out, BorrowedNetwork{Network: v})
	}
	return append(out, l.BorrowedNetworks...)
}

// ways returns all jump hosts of the list, those of other files last.
func (l List) ways() []Borrowed {
	var out []Borrowed
	for _, j := range l.JumpHosts {
		out = append(out, Borrowed{JumpHost: j})
	}
	return append(out, l.Borrowed...)
}

const changesTo = " → "

// Values splits what Diff says about a changed entry, without its sign, into the entry
// before and after.
func Values(change string) (old, now string, ok bool) {
	name, values, named := strings.Cut(change, ": ")
	parts := strings.Split(values, changesTo)
	if !named || len(parts) != 2 {
		return "", "", false
	}
	return name + ": " + parts[0], name + ": " + parts[1], true
}

func diff[T any](old, now []T, name, describe func(T) string) []string {
	var out []string
	line := func(sign string, x T) {
		text := sign + " " + name(x)
		if d := describe(x); d != "" {
			text += ": " + d
		}
		out = append(out, text)
	}
	index := func(list []T) func(T) int {
		at := make(map[string]int, len(list))
		for i, x := range list {
			at[name(x)] = i
		}
		return func(x T) int {
			if i, ok := at[name(x)]; ok {
				return i
			}
			return -1
		}
	}
	inOld, inNow := index(old), index(now)
	for _, x := range now {
		switch i := inOld(x); {
		case i < 0:
			line("+", x)
		case describe(old[i]) != describe(x):
			out = append(out, fmt.Sprintf("~ %s: %s"+changesTo+"%s", name(x), cmp.Or(describe(old[i]), "-"), cmp.Or(describe(x), "-")))
		}
	}
	for _, x := range old {
		if inNow(x) < 0 {
			line("-", x)
		}
	}
	return out
}
