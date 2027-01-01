package network

import (
	"cmp"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// None is the user's own statement that a host needs no network, whatever the lists say. No
// network can have this name. In the file, it is a host without a network.
const None = "-"

// Requirement is a network that a host needs directly or through one of its jump hosts.
type Requirement struct {
	Name    string           // network name as configured, empty if Options has something
	Via     string           // jump host requiring the network, empty if direct on the target host
	Network hostlist.Network // definition when Defined is true
	Defined bool             // false if referenced without a matching definition
	// Options are the networks in question if only the user can tell which one it is. An
	// empty one stands for no network.
	Options []string
}

// Label names the network, or all in question.
func (r Requirement) Label() string {
	label := r.Name
	for i, o := range r.Options {
		if o == "" {
			o = i18n.T("none")
		}
		if label = o; i > 0 {
			label = i18n.Tf("%s or %s", Requirement{Options: r.Options[:i]}.Label(), o)
		}
	}
	return label
}

// Catalog holds merged network definitions and host-to-network assignments.
// Local entries in networks.yaml take precedence over shared lists.
type Catalog struct {
	Networks map[string]hostlist.Network // lower-case network name -> definition
	// HostNetworks has the network for the lower-case names of hosts, which is empty for a host
	// that is known to need none itself.
	HostNetworks map[string]string
	// Own are the user's own assignments among them. They count under any name of a
	// host before a list does.
	Own map[string]string
	// Addresses has the networks of everything in the lists with the same IP address. Several
	// customers can use the same private addresses, so there can be more than one.
	Addresses map[netip.Addr][]string
}

// BuildCatalog combines accepted shared lists with the user's own network store.
func BuildCatalog(combined hostlist.Combined, own *Store) Catalog {
	cat := Catalog{
		Networks:     make(map[string]hostlist.Network, len(combined.Networks)),
		HostNetworks: make(map[string]string),
		Addresses:    make(map[netip.Addr][]string),
	}
	for _, v := range combined.Networks {
		cat.Networks[strings.ToLower(v.Name)] = v
	}
	if own != nil {
		for _, v := range own.Networks() {
			cat.Networks[strings.ToLower(v.Name)] = v
		}
		cat.Own = own.AllHostNetworks()
	}
	for _, j := range combined.JumpHosts {
		cat.HostNetworks[strings.ToLower(j.Name)] = j.Network
	}
	for _, h := range combined.Hosts {
		for _, n := range append([]string{h.Name}, h.Aliases...) {
			if _, err := netip.ParseAddr(n); err != nil || n == h.Name {
				cat.HostNetworks[strings.ToLower(n)] = h.Network
			}
		}
	}

	certain := map[netip.Addr]bool{} // has a network itself, not only because of a jump host
	address := func(text, networkName, jump string) {
		ip, err := netip.ParseAddr(text)
		if err != nil {
			// A full name is as good as the name of the host, if that says nothing else.
			if key := strings.ToLower(text); text != "" && cat.HostNetworks[key] == "" {
				cat.HostNetworks[key] = networkName
			}
			return
		}
		ip = ip.Unmap()
		certain[ip] = certain[ip] || networkName != ""
		if networkName == "" {
			networkName, _ = cat.assigned([]string{jump})
		}
		if !slices.ContainsFunc(cat.Addresses[ip], func(o string) bool { return strings.EqualFold(o, networkName) }) {
			cat.Addresses[ip] = append(cat.Addresses[ip], networkName)
		}
	}
	for _, j := range combined.JumpHosts {
		v, _ := cat.assigned([]string{j.Name})
		address(j.Address, v, "")
	}
	for _, h := range combined.Hosts {
		v, _ := cat.assigned(append([]string{h.Name}, h.Aliases...))
		for _, a := range append([]string{cmp.Or(h.Address, h.Name)}, h.Aliases...) {
			address(a, v, combined.JumpOf(h))
		}
	}
	maps.DeleteFunc(cat.Addresses, func(ip netip.Addr, _ []string) bool { return !certain[ip] })

	for name, networkName := range cat.Own {
		cat.HostNetworks[name] = strings.TrimPrefix(networkName, None)
	}
	if len(cat.Addresses) == 0 && !slices.ContainsFunc(slices.Collect(maps.Values(cat.HostNetworks)), func(v string) bool { return v != "" }) {
		clear(cat.HostNetworks) // nobody needs a network, so there is nothing to ask for each host
	}
	return cat
}

// LoadCatalog reads accepted shared lists and networks.yaml from disk without any
// Git or network calls.
func LoadCatalog(cfg config.Config, listDir, networkPath string) Catalog {
	var lists []hostlist.Named
	if listDir != "" {
		for _, t := range cfg.Lists {
			s := t.Source(listDir)
			l, since := s.Accepted()
			if !since.IsZero() {
				lists = append(lists, s.Named(l))
			}
		}
	}
	combined := hostlist.Combine(lists, func(string) bool { return false })
	var own *Store
	if networkPath != "" {
		if store, err := Open(networkPath); err == nil {
			own = store
		}
	}
	return BuildCatalog(combined, own)
}

// HopFunc resolves a jump host name to all its known names and its own ProxyJump.
type HopFunc func(name string) (names []string, proxyJump string, ok bool)

// Require returns all networks needed to reach a host, outermost jump host first. What counts is
// the user's own assignment, then the name, then the network of a jump host, and last an IP address.
// It is cycle-safe across multi-hop ProxyJump chains.
func (c Catalog) Require(names []string, proxyJump string, hop HopFunc) []Requirement {
	if len(c.HostNetworks) == 0 {
		return nil
	}
	var out []Requirement
	added := map[string]bool{}
	add := func(names []string, via string) {
		networkName, known := c.assigned(names)
		if networkName == "" {
			// An address is only a hint. It does not count if a list names the host, or if
			// the way there has a network already.
			if known || len(out) > 0 {
				return
			}
			switch options := c.byAddress(names); len(options) {
			case 0:
				return
			case 1:
				networkName = options[0]
			default:
				out = append(out, Requirement{Via: via, Options: options})
				return
			}
		}
		key := strings.ToLower(networkName)
		if added[key] {
			return
		}
		added[key] = true
		def, ok := c.Networks[key]
		if ok {
			networkName = def.Name
		}
		out = append(out, Requirement{Name: networkName, Via: via, Network: def, Defined: ok})
	}

	seen := map[string]bool{}
	var walk func(pj string)
	walk = func(pj string) {
		for _, raw := range sshconfig.JumpHosts(pj) {
			key := strings.ToLower(raw)
			if seen[key] {
				continue
			}
			seen[key] = true
			hopNames := []string{raw}
			if hop != nil {
				if resolved, nextPJ, ok := hop(raw); ok {
					if nextPJ != "" {
						walk(nextPJ)
					}
					for _, n := range resolved {
						if n != "" && !slices.ContainsFunc(hopNames, func(e string) bool { return strings.EqualFold(e, n) }) {
							hopNames = append(hopNames, n)
						}
					}
				}
			}
			add(hopNames, raw)
		}
	}
	walk(proxyJump)
	add(names, "")
	return out
}

// assigned returns the network that somebody has given to a host under one of its names. known
// reports that the host is named at all, maybe without a network.
func (c Catalog) assigned(names []string) (networkName string, known bool) {
	names = identity(names)
	for _, n := range names {
		if v, ok := c.Own[strings.ToLower(n)]; ok {
			return strings.TrimPrefix(v, None), true
		}
	}
	for _, n := range names {
		v, ok := c.HostNetworks[strings.ToLower(n)]
		if v != "" {
			return v, true
		}
		known = known || ok
	}
	return "", known
}

// byAddress returns all networks that the IP addresses among names can stand for.
func (c Catalog) byAddress(names []string) (out []string) {
	for _, n := range names {
		ip, err := netip.ParseAddr(n)
		if err != nil {
			continue
		}
		for _, v := range c.Addresses[ip.Unmap()] {
			if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, v) }) {
				out = append(out, v)
			}
		}
	}
	return out
}

// identity returns the names that belong to one host alone. An IP address does so only if the
// host has no other name.
func identity(names []string) []string {
	var out []string
	for _, n := range names {
		if _, err := netip.ParseAddr(n); err != nil && n != "" {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return names
	}
	return out
}
