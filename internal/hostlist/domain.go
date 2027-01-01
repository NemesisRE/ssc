package hostlist

import (
	"cmp"
	"net"
	"slices"
	"strconv"
	"strings"
)

// NoJump as the jump host of a host means that it is reached directly, even if a
// jump host has its domain. ssh uses the same word.
const NoJump = "none"

func (h Host) direct() bool { return strings.EqualFold(h.Jump, NoJump) }

// Domain is a domain of a jump host, with values for everything below it. A list
// writes it like the target of ssh: example.com, root@example.com or
// root@example.com:2222.
type Domain struct {
	Name string
	User string
	Port int
}

// ParseDomain reads the text of a domain. What is wrong with it stays in the name,
// which is not valid then.
func ParseDomain(text string) Domain {
	d := Domain{Name: text}
	if at := strings.LastIndexByte(d.Name, '@'); at > 0 {
		d.User, d.Name = d.Name[:at], d.Name[at+1:]
	}
	if name, port, found := strings.Cut(d.Name, ":"); found {
		if n, err := strconv.Atoi(port); err == nil && n > 0 && strconv.Itoa(n) == port {
			d.Name, d.Port = name, n
		}
	}
	d.Name = strings.TrimPrefix(d.Name, "*.")
	return d
}

// String is the text for a list.
func (d Domain) String() string { return d.around(d.Name) }

// pattern is the text for people.
func (d Domain) pattern() string { return d.around("*." + d.Name) }

func (d Domain) around(name string) string {
	if d.User != "" {
		name = d.User + "@" + name
	}
	if d.Port != 0 {
		name += ":" + strconv.Itoa(d.Port)
	}
	return name
}

func (d Domain) valid() bool {
	return validName.MatchString(d.Name) && validPort(d.Port) && (d.User == "" || validUser.MatchString(d.User))
}

// route is a domain and the way to it.
type route struct {
	Domain
	jump string
	list string // whose file for ssh has it
}

// below reports whether a name is in a domain, but not the domain itself.
func below(name, domain string) bool {
	return len(name) > len(domain)+1 && strings.EqualFold(name[len(name)-len(domain)-1:], "."+domain)
}

// routeOf returns the most exact domain that a name is in.
func (l Combined) routeOf(name string) (route, bool) {
	var out route
	for _, r := range l.domains {
		if below(name, r.Name) && len(r.Name) > len(out.Name) {
			out = r
		}
	}
	return out, out.Name != ""
}

// Covers reports whether a domain of the list has values for a host.
func (l List) Covers(h Host) bool {
	return slices.ContainsFunc(l.JumpHosts, func(j JumpHost) bool {
		return slices.ContainsFunc(j.Domains, func(d string) bool {
			name := ParseDomain(d).Name
			return below(cmp.Or(h.Address, h.Name), name) || below(h.Name, name)
		})
	})
}

// withDomain fills what a host leaves open with the values of its domain. apart
// reports that ssh would not do so by itself: it knows a domain by the address of a
// host, and takes that of an earlier file before the values of the host.
func (l Combined) withDomain(h Host) (filled Host, apart bool) {
	address := cmp.Or(h.Address, h.Name)
	r, found := l.routeOf(address)
	if !found {
		if r, apart = l.routeOf(h.Name); !apart {
			return h, false
		}
	} else {
		later := slices.Index(l.order, l.From[strings.ToLower(h.Name)]) > slices.Index(l.order, r.list)
		differs := h.Jump != "" && !strings.EqualFold(h.Jump, r.jump) ||
			h.User != "" && r.User != "" && h.User != r.User || h.Port != 0 && r.Port != 0 && h.Port != r.Port
		apart = later && differs
	}
	h.Jump, h.User, h.Port = cmp.Or(h.Jump, r.jump), cmp.Or(h.User, r.User), cmp.Or(h.Port, r.Port)
	return h, apart
}

// JumpOf returns the jump host that the way to a host leads through, also because of its
// domain, or "".
func (l Combined) JumpOf(h Host) string {
	if h, _ = l.withDomain(h); h.direct() {
		return ""
	}
	return h.Jump
}

// group is a set of domains with the same values, for one block of ssh.
type group struct {
	route
	names  []string
	except []string // more exact domains with other values
}

// groups returns the domains in the file of a list. Together they do not overlap,
// so that their order does not matter, not even across the files of all lists.
func (l Combined) groups(source string) []group {
	inside := func(names, domains []string) bool {
		return slices.ContainsFunc(names, func(n string) bool {
			return slices.ContainsFunc(domains, func(d string) bool { return strings.EqualFold(n, d) || below(n, d) })
		})
	}
	var out []group
	for _, r := range l.domains {
		if r.list != source {
			continue
		}
		one := group{route: r, names: []string{r.Name}}
		same := func(o route) bool { return o.jump == r.jump && o.User == r.User && o.Port == r.Port }
		for _, o := range l.domains {
			if below(o.Name, r.Name) && !same(o) {
				one.except = append(one.except, o.Name)
			}
		}
		at := slices.IndexFunc(out, func(g group) bool {
			return same(g.route) && !inside(one.names, g.except) && !inside(g.names, one.except)
		})
		if at < 0 {
			out = append(out, one)
			continue
		}
		out[at].names = append(out[at].names, r.Name)
		for _, d := range one.except {
			if !slices.Contains(out[at].except, d) {
				out[at].except = append(out[at].except, d)
			}
		}
	}
	return out
}

// exceptions returns the addresses in the domains of a group that have other values,
// as a list further down says. ssh reads the file of that list later, and would take
// the domain first.
func (l Combined) exceptions(g route, own func(string) bool) []string {
	var out []string
	for _, h := range l.Hosts {
		address := strings.ToLower(cmp.Or(h.Address, h.Name))
		r, found := l.routeOf(address)
		if !found || r.jump != g.jump || r.User != g.User || r.Port != g.Port || own(h.Name) || slices.Contains(out, address) {
			continue
		}
		if _, apart := l.withDomain(h); apart {
			out = append(out, address)
		}
	}
	return out
}

// splitService reports whether text is a service such as localhost:3000 or [2001:db8::1]:443.
func splitService(text string) bool {
	host, digits, err := net.SplitHostPort(text)
	if err != nil {
		return false
	}
	port, err := strconv.Atoi(digits)
	return err == nil && strconv.Itoa(port) == digits && port > 0 && validPort(port) && isAddress(host)
}
