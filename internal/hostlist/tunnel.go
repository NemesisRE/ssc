package hostlist

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// Socks is the target of a tunnel that is a SOCKS proxy.
const Socks = "socks"

// Tunnel opens a service that a host can reach on the computer of whoever starts
// it, or with a SOCKS proxy everything that the host can reach. A list
// can only describe tunnels in this direction, no other computer can use them, and ssc
// never starts one by itself.
type Tunnel struct {
	Name      string `yaml:"name"` // for ssh -N
	Host      string `yaml:"host"` // a host or jump host, or one in a domain
	LocalPort int    `yaml:"local_port"`
	Target    string `yaml:"target"` // the service, seen from the host, or Socks
}

// IsSocks reports whether the tunnel is a SOCKS proxy.
func (t Tunnel) IsSocks() bool { return strings.EqualFold(t.Target, Socks) }

// Forward returns the option for ssh. Only this computer can use the port, even with
// GatewayPorts.
func (t Tunnel) Forward() string {
	if t.IsSocks() {
		return fmt.Sprintf("DynamicForward localhost:%d", t.LocalPort)
	}
	return fmt.Sprintf("LocalForward localhost:%d %s", t.LocalPort, t.Target)
}

// Check reports values that a list cannot have. The target goes into the file for
// ssh, so it is a name and a port and nothing else.
func (t Tunnel) Check() []error {
	c := checker{name: t.Name}
	c.want(validName.MatchString(t.Name), "name", t.Name)
	c.want(isAddress(t.Host) && !strings.EqualFold(t.Host, NoJump), "host", t.Host)
	c.want(t.LocalPort > 0 && validPort(t.LocalPort), "local_port", strconv.Itoa(t.LocalPort))
	_, _, ok := splitService(t.Target)
	c.want(ok || t.IsSocks(), "target", t.Target)
	return c.wrong
}

func (t Tunnel) describe() string {
	if t.IsSocks() {
		return i18n.Tf("SOCKS proxy on local port %d through %s", t.LocalPort, t.Host)
	}
	return i18n.Tf("local port %d to %s through %s", t.LocalPort, t.Target, t.Host)
}

// Reaches reports whether the list knows how to get to the host of a tunnel.
func (l List) Reaches(host string) bool {
	return l.HasJump(host) || l.Covers(Host{Name: host}) ||
		slices.ContainsFunc(l.JumpHosts, func(j JumpHost) bool { return strings.EqualFold(j.Address, host) }) ||
		slices.ContainsFunc(l.Hosts, func(h Host) bool { return h.called(host) })
}

func (h Host) called(name string) bool {
	return strings.EqualFold(h.Name, name) || slices.ContainsFunc(h.Aliases, func(a string) bool { return strings.EqualFold(a, name) })
}

// machine returns how to get to the host of a tunnel, with the values of its domain.
func (l Combined) machine(name string) (Host, bool) {
	for _, j := range l.JumpHosts {
		if strings.EqualFold(j.Name, name) || strings.EqualFold(j.Address, name) {
			return Host{Name: j.Name, Address: j.Address, Port: j.Port, Jump: NoJump}, true
		}
	}
	for _, h := range l.Hosts {
		if h.called(name) {
			h, _ = l.withDomain(h)
			return h, true
		}
	}
	h, _ := l.withDomain(Host{Name: name})
	return h, h.Jump != ""
}

// addTunnels takes the tunnels of a list over and returns what does not fit.
func (l *Combined) addTunnels(src Named, own func(name string) bool) []string {
	var notes []string
	for _, t := range src.List.Tunnels {
		key := strings.ToLower(t.Name)
		if at := slices.IndexFunc(l.Tunnels, func(o Tunnel) bool { return strings.EqualFold(o.Name, t.Name) }); at >= 0 {
			if o := l.Tunnels[at]; o.Host != t.Host || o.Target != t.Target {
				notes = append(notes, i18n.Tf("The tunnel %s is another one in %s than in %s, which wins.", t.Name, src.Name, l.TunnelFrom[key]))
			}
			continue
		}
		_, known := l.machine(t.Host)
		switch {
		case l.hasOwnJump(t.Name) || slices.ContainsFunc(l.Hosts, func(h Host) bool { return h.called(t.Name) }):
			notes = append(notes, i18n.Tf("The tunnel %s is missing: a host has the same name.", t.Name))
			continue
		case !known && !own(t.Host):
			notes = append(notes, i18n.Tf("The tunnel %s is missing: no list has its host %s.", t.Name, t.Host))
			continue
		}
		t.LocalPort = cmp.Or(src.Ports[key], t.LocalPort)
		l.Tunnels, l.TunnelFrom[key] = append(l.Tunnels, t), src.Name
	}
	return notes
}

// RenderTunnels writes the file for ssh with the tunnels of a list. ssh reads it
// before the user's patterns, because a tunnel needs a connection of its own: a
// shared one would keep the port open. mine returns the settings of a host in the
// user's own config, which win. Those of other hosts are in the file of Render.
func (l Combined) RenderTunnels(source string, own func(name string) bool, mine func(name string) (Host, bool)) string {
	var b strings.Builder
	for _, t := range l.Tunnels {
		if l.TunnelFrom[strings.ToLower(t.Name)] != source || own(t.Name) {
			continue
		}
		h, known := l.machine(t.Host)
		if own(t.Host) {
			h, known = mine(t.Host)
		}
		if !known {
			continue
		}
		fmt.Fprintf(&b, "\nHost %s\n  HostName %s\n", t.Name, cmp.Or(h.Address, h.Name))
		if own(t.Host) {
			writeValues(&b, h)
		}
		fmt.Fprintf(&b, "  %s\n  ControlMaster no\n  ControlPath none\n  ExitOnForwardFailure yes\n", t.Forward())
	}
	if b.Len() == 0 {
		return ""
	}
	return header(source) + b.String()
}
