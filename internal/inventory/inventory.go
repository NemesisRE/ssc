// Package inventory finds hosts that the user already works with: in known_hosts,
// in the hosts file of the system and in Ansible inventories. It only reads files
// and never runs anything, not even inventory scripts.
package inventory

import (
	"bufio"
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Host is a host that a source knows.
type Host struct {
	Name    string // short name, empty if the source has none
	Address string // full name, or else an IP address
	Port    string // empty for 22
	Sources []string
}

// IsIP reports whether the source knows no name.
func (h Host) IsIP() bool { return isIP(h.Address) }

// Full reports whether the address is a full name, which patterns can match.
func (h Host) Full() bool { return !h.IsIP() && strings.Contains(h.Address, ".") }

// List is what a source contains.
type List struct {
	Hosts   []Host
	Skipped int // entries that cannot be read, such as hashed names
}

func isIP(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}

// usable leaves out what is not a single host.
func usable(name string) bool {
	return sshconfig.IsName(name) && !strings.ContainsFunc(name, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("_.:-", r)
	})
}

// pick chooses the address among the names of one host, and a short name.
func pick(names []string) (short, address string) {
	for _, n := range names {
		switch {
		case isIP(n):
		case strings.Contains(n, "."):
			if address == "" {
				address = n
			}
		case short == "":
			short = n
		}
	}
	if address == "" {
		if i := slices.IndexFunc(names, isIP); i >= 0 {
			address = names[i]
		} else {
			address = short
		}
	}
	if short == address {
		short = ""
	}
	return short, address
}

// KnownHosts reads the format of known_hosts, see sshd(8).
func KnownHosts(data []byte, source string) List {
	var out List
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		// Lines with a marker are certificate authorities and revoked keys.
		if len(fields) < 3 || strings.HasPrefix(fields[0], "#") || strings.HasPrefix(fields[0], "@") {
			continue
		}
		if strings.HasPrefix(fields[0], "|") {
			out.Skipped++
			continue
		}
		var names []string
		port := ""
		for word := range strings.SplitSeq(fields[0], ",") {
			if rest, ok := strings.CutPrefix(word, "["); ok {
				name, p, _ := strings.Cut(rest, "]")
				word, port = name, strings.TrimPrefix(p, ":")
			}
			if usable(word) {
				names = append(names, word)
			}
		}
		if len(names) == 0 {
			continue
		}
		short, address := pick(names)
		out.Hosts = append(out.Hosts, Host{Name: short, Address: address, Port: normal(port), Sources: []string{source}})
	}
	out.Hosts = Merge(out.Hosts)
	return out
}

func normal(port string) string {
	if port == "22" {
		return ""
	}
	return port
}

// HostsFile reads the hosts file of the system. It leaves out entries for the
// computer itself.
func HostsFile(data []byte, source string) List {
	var out List
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		ip, err := netip.ParseAddr(fields[0])
		if err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || fields[0] == "255.255.255.255" {
			continue
		}
		names := slices.DeleteFunc(fields[1:], func(n string) bool {
			return !usable(n) || strings.HasPrefix(n, "ip6-") || strings.HasPrefix(n, "localhost")
		})
		if len(names) == 0 {
			continue
		}
		short, address := pick(names)
		if !strings.Contains(address, ".") {
			// Only this computer knows a short name, a jump host does not.
			short, address = address, fields[0]
		}
		out.Hosts = append(out.Hosts, Host{Name: short, Address: address, Sources: []string{source}})
	}
	out.Hosts = Merge(out.Hosts)
	return out
}

// HostsPath returns the hosts file of the system.
func HostsPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers", "etc", "hosts")
	}
	return "/etc/hosts"
}

// Merge puts entries for the same address together and keeps the order. The first
// name and port count, but port 22 wins over others.
func Merge(hosts []Host) []Host {
	at := map[string]int{}
	var out []Host
	for _, h := range hosts {
		key := strings.ToLower(h.Address)
		i, ok := at[key]
		if !ok {
			at[key] = len(out)
			h.Sources = slices.Clone(h.Sources)
			out = append(out, h)
			continue
		}
		o := &out[i]
		if o.Name == "" {
			o.Name = h.Name
		}
		if h.Port == "" {
			o.Port = ""
		}
		for _, s := range h.Sources {
			if !slices.Contains(o.Sources, s) {
				o.Sources = append(o.Sources, s)
			}
		}
	}
	return out
}
