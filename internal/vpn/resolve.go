package vpn

import (
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Requirement is a VPN that a host needs directly or through one of its jump hosts.
type Requirement struct {
	Name    string       // VPN name as configured
	Via     string       // jump host requiring the VPN, empty if direct on the target host
	VPN     hostlist.VPN // definition when Defined is true
	Defined bool         // false if referenced without a matching definition
}

// Catalog holds merged VPN definitions and host-to-VPN assignments.
// Local entries in vpns.yaml take precedence over shared lists.
type Catalog struct {
	VPNs     map[string]hostlist.VPN // lower-case VPN name -> definition
	HostVPNs map[string]string       // lower-case host name/address/alias -> VPN name
	// Own are the user's own assignments among them. They count under any name of a
	// host before a list does, because ssc only saves the last name.
	Own map[string]string
}

// BuildCatalog combines accepted shared lists with the user's own VPN store.
func BuildCatalog(combined hostlist.Combined, own *Store) Catalog {
	cat := Catalog{
		VPNs:     make(map[string]hostlist.VPN, len(combined.VPNs)),
		HostVPNs: make(map[string]string),
	}
	for _, v := range combined.VPNs {
		cat.VPNs[strings.ToLower(v.Name)] = v
	}
	setHost := func(name, vpnName string) {
		if name != "" && vpnName != "" {
			cat.HostVPNs[strings.ToLower(name)] = vpnName
		}
	}
	for _, j := range combined.JumpHosts {
		if j.VPN != "" {
			setHost(j.Name, j.VPN)
			setHost(j.Address, j.VPN)
		}
	}
	for _, h := range combined.Hosts {
		if h.VPN != "" {
			setHost(h.Name, h.VPN)
			setHost(h.Address, h.VPN)
			for _, a := range h.Aliases {
				setHost(a, h.VPN)
			}
		}
	}
	if own != nil {
		for _, v := range own.VPNs() {
			cat.VPNs[strings.ToLower(v.Name)] = v
		}
		cat.Own = own.AllHostVPNs()
		for name, vpnName := range cat.Own {
			setHost(name, vpnName)
		}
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

// Require returns all VPNs needed to reach a host, outermost jump host first.
// It is cycle-safe across multi-hop ProxyJump chains.
func (c Catalog) Require(names []string, proxyJump string, hop HopFunc) []Requirement {
	if len(c.HostVPNs) == 0 {
		return nil
	}
	var out []Requirement
	added := map[string]bool{}
	add := func(vpnName, via string) {
		if vpnName == "" {
			return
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
			add(c.hostVPN(hopNames), raw)
		}
	}
	walk(proxyJump)
	add(c.hostVPN(names), "")
	return out
}

func (c Catalog) hostVPN(names []string) string {
	for _, from := range []map[string]string{c.Own, c.HostVPNs} {
		for _, n := range names {
			if v, ok := from[strings.ToLower(n)]; ok {
				return v
			}
		}
	}
	return ""
}
