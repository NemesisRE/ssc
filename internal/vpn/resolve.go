package vpn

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

// None is the user's own statement that a host needs no VPN, whatever the lists say. No
// VPN can have this name. In the file, it is a host without a VPN.
const None = "-"

// Requirement is a VPN that a host needs directly or through one of its jump hosts.
type Requirement struct {
	Name    string       // VPN name as configured, empty if Options has something
	Via     string       // jump host requiring the VPN, empty if direct on the target host
	VPN     hostlist.VPN // definition when Defined is true
	Defined bool         // false if referenced without a matching definition
	// Options are the VPNs in question if only the user can tell which one it is. An
	// empty one stands for no VPN.
	Options []string
}

// Label names the VPN, or all in question.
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

// Catalog holds merged VPN definitions and host-to-VPN assignments.
// Local entries in vpns.yaml take precedence over shared lists.
type Catalog struct {
	VPNs map[string]hostlist.VPN // lower-case VPN name -> definition
	// HostVPNs has the VPN for the lower-case names of hosts, which is empty for a host
	// that is known to need none itself.
	HostVPNs map[string]string
	// Own are the user's own assignments among them. They count under any name of a
	// host before a list does.
	Own map[string]string
	// Addresses has the VPNs of everything in the lists with the same IP address. Several
	// customers can use the same private addresses, so there can be more than one.
	Addresses map[netip.Addr][]string
}

// BuildCatalog combines accepted shared lists with the user's own VPN store.
func BuildCatalog(combined hostlist.Combined, own *Store) Catalog {
	cat := Catalog{
		VPNs:      make(map[string]hostlist.VPN, len(combined.VPNs)),
		HostVPNs:  make(map[string]string),
		Addresses: make(map[netip.Addr][]string),
	}
	for _, v := range combined.VPNs {
		cat.VPNs[strings.ToLower(v.Name)] = v
	}
	if own != nil {
		for _, v := range own.VPNs() {
			cat.VPNs[strings.ToLower(v.Name)] = v
		}
		cat.Own = own.AllHostVPNs()
	}
	for _, j := range combined.JumpHosts {
		cat.HostVPNs[strings.ToLower(j.Name)] = j.VPN
	}
	for _, h := range combined.Hosts {
		for _, n := range append([]string{h.Name}, h.Aliases...) {
			if _, err := netip.ParseAddr(n); err != nil || n == h.Name {
				cat.HostVPNs[strings.ToLower(n)] = h.VPN
			}
		}
	}

	certain := map[netip.Addr]bool{} // has a VPN itself, not only because of a jump host
	address := func(text, vpnName, jump string) {
		ip, err := netip.ParseAddr(text)
		if err != nil {
			// A full name is as good as the name of the host, if that says nothing else.
			if key := strings.ToLower(text); text != "" && cat.HostVPNs[key] == "" {
				cat.HostVPNs[key] = vpnName
			}
			return
		}
		ip = ip.Unmap()
		certain[ip] = certain[ip] || vpnName != ""
		if vpnName == "" {
			vpnName, _ = cat.assigned([]string{jump})
		}
		if !slices.ContainsFunc(cat.Addresses[ip], func(o string) bool { return strings.EqualFold(o, vpnName) }) {
			cat.Addresses[ip] = append(cat.Addresses[ip], vpnName)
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

	for name, vpnName := range cat.Own {
		cat.HostVPNs[name] = strings.TrimPrefix(vpnName, None)
	}
	if len(cat.Addresses) == 0 && !slices.ContainsFunc(slices.Collect(maps.Values(cat.HostVPNs)), func(v string) bool { return v != "" }) {
		clear(cat.HostVPNs) // nobody needs a VPN, so there is nothing to ask for each host
	}
	return cat
}

// LoadCatalog reads accepted shared lists and vpns.yaml from disk without any
// Git or network calls.
func LoadCatalog(cfg config.Config, listDir, vpnPath string) Catalog {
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
	if vpnPath != "" {
		if store, err := Open(vpnPath); err == nil {
			own = store
		}
	}
	return BuildCatalog(combined, own)
}

// HopFunc resolves a jump host name to all its known names and its own ProxyJump.
type HopFunc func(name string) (names []string, proxyJump string, ok bool)

// Require returns all VPNs needed to reach a host, outermost jump host first. What counts is
// the user's own assignment, then the name, then the VPN of a jump host, and last an IP address.
// It is cycle-safe across multi-hop ProxyJump chains.
func (c Catalog) Require(names []string, proxyJump string, hop HopFunc) []Requirement {
	if len(c.HostVPNs) == 0 {
		return nil
	}
	var out []Requirement
	added := map[string]bool{}
	add := func(names []string, via string) {
		vpnName, known := c.assigned(names)
		if vpnName == "" {
			// An address is only a hint. It does not count if a list names the host, or if
			// the way there has a VPN already.
			if known || len(out) > 0 {
				return
			}
			switch options := c.byAddress(names); len(options) {
			case 0:
				return
			case 1:
				vpnName = options[0]
			default:
				out = append(out, Requirement{Via: via, Options: options})
				return
			}
		}
		key := strings.ToLower(vpnName)
		if added[key] {
			return
		}
		added[key] = true
		def, ok := c.VPNs[key]
		if ok {
			vpnName = def.Name
		}
		out = append(out, Requirement{Name: vpnName, Via: via, VPN: def, Defined: ok})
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

// assigned returns the VPN that somebody has given to a host under one of its names. known
// reports that the host is named at all, maybe without a VPN.
func (c Catalog) assigned(names []string) (vpnName string, known bool) {
	names = identity(names)
	for _, n := range names {
		if v, ok := c.Own[strings.ToLower(n)]; ok {
			return strings.TrimPrefix(v, None), true
		}
	}
	for _, n := range names {
		v, ok := c.HostVPNs[strings.ToLower(n)]
		if v != "" {
			return v, true
		}
		known = known || ok
	}
	return "", known
}

// byAddress returns all VPNs that the IP addresses among names can stand for.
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
