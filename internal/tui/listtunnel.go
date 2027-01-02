package tui

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// A tunnel of a list has an entry like any other tunnel, and only runs after the
// user has started it. The local port can be another one here than in the list.

// listTunnel returns the tunnel of a list behind an entry of the config, or nil.
func (m *model) listTunnel(host int) *hostlist.Tunnel {
	h := m.survey.Hosts[host]
	if !sshconfig.IsListFile(h.File) {
		return nil
	}
	for i, t := range m.lists.combined.Tunnels {
		if strings.EqualFold(t.Name, h.Name) {
			return &m.lists.combined.Tunnels[i]
		}
	}
	return nil
}

// listWith returns the place of the list that a tunnel comes from, and the tunnel as
// the list has it.
func (m *model) listWith(name string) (at int, t hostlist.Tunnel) {
	from := m.lists.combined.TunnelFrom[strings.ToLower(name)]
	at = slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == from })
	if at < 0 {
		return -1, t
	}
	i := slices.IndexFunc(m.lists.all[at].used.Tunnels, func(t hostlist.Tunnel) bool { return strings.EqualFold(t.Name, name) })
	return at, m.lists.all[at].used.Tunnels[i]
}

// changeListTunnel edits or deletes a tunnel that comes from a list.
func (m *model) changeListTunnel(host int, remove bool) tea.Cmd {
	name := m.survey.Hosts[host].Name
	if m.open.tunnels[name] {
		m.say(i18n.Tf("Tunnel %s is running, stop it with Enter first", name), true)
		return nil
	}
	at, t := m.listWith(name)
	if at < 0 {
		m.say(i18n.T("This comes from a list, please change it there."), true)
		return nil
	}
	if remove {
		m.askPublish(at, hostlist.TunnelChange{Old: &t})
		return nil
	}
	l := m.lists.all[at]
	m.openMenu(&menu{title: i18n.Tf("Tunnel %s from the list %s", name, l.source.Name), items: []menuItem{
		{label: i18n.T("Another local port, only for you"), run: func() tea.Cmd { return m.portForm(at, t) }},
		{label: i18n.T("Change it in the list, for everybody"), run: func() tea.Cmd {
			return m.listTunnelForm(l, l.used, &t, t, func(e hostlist.Edit) { m.askPublish(at, e) })
		}},
	}})
	return nil
}

// portForm gives a tunnel another local port on this computer. The list stays as it is.
func (m *model) portForm(at int, t hostlist.Tunnel) tea.Cmd {
	key, name := strings.ToLower(t.Name), m.lists.all[at].source.Name
	value := ""
	if p := m.lists.all[at].ports[key]; p != 0 {
		value = strconv.Itoa(p)
	}
	port := newExample(i18n.T("Local port"), strconv.Itoa(t.LocalPort), value)
	port.note = i18n.T("Empty takes the port of the list.")
	f := &form{title: i18n.Tf("Local port of the tunnel %s", t.Name), info: i18n.T("This stays in your settings, the list does not change."), fields: []*input{port}}
	ports := map[string]int{}
	f.read = func() func() (*edit.Plan, error) {
		n, err := readPort(port.value())
		if err != nil || n > 65535 {
			return func() (*edit.Plan, error) { return nil, errors.New(i18n.T("Please enter a port from 1 to 65535.")) }
		}
		before := m.lists.all[at].ports
		if ports = maps.Clone(before); n == 0 {
			delete(ports, key)
		} else {
			ports[key] = n
		}
		m.lists.all[at].ports = ports
		p, _, err := m.planLists(-1, nil)
		m.lists.all[at].ports = before
		if err == nil {
			mine := t
			mine.LocalPort = cmp.Or(n, t.LocalPort)
			p.Preview = "Host " + t.Name + "\n  " + mine.Forward()
		}
		return func() (*edit.Plan, error) { return p, err }
	}
	f.saved = func() string {
		if err := config.SetTunnelPorts(m.settings, name, ports); err != nil {
			return oneLine(err.Error())
		}
		m.reloadLists()
		return i18n.Tf("%s saved, Enter starts it", t.Name)
	}
	return m.openForm(f)
}

// draftTunnel asks for a tunnel of the list in the view, starting with v.
func (m *model) draftTunnel(old *hostlist.Tunnel, v hostlist.Tunnel) tea.Cmd {
	l := m.edited()
	return m.listTunnelForm(*l, l.work, old, v, func(e hostlist.Edit) {
		m.addEdit(e)
		switch e := e.(type) {
		case hostlist.TunnelChange:
			m.selectEntry(e.New.Name)
		case hostlist.Additions:
			m.selectEntry(e.Tunnels[0].Name)
		}
	})
}

// listTunnelForm asks for the values of a tunnel in a list, whose state is now. A host
// that the list does not have comes along from the user's config, without its user.
func (m *model) listTunnelForm(l sharedList, now hostlist.List, old *hostlist.Tunnel, v hostlist.Tunnel, then func(hostlist.Edit)) tea.Cmd {
	f := &form{title: i18n.Tf("New tunnel in the list %s", l.source.Name)}
	f.info = i18n.T("Everybody who uses the list can start it. Only their own computer can use its port.")
	if old != nil {
		f.title = i18n.Tf("Edit %s in the list %s", old.Name, l.source.Name)
	}
	port := ""
	if v.LocalPort != 0 {
		port = strconv.Itoa(v.LocalPort)
	}
	var (
		name   = newExample(i18n.T("Name"), "grafana", v.Name)
		host   = newExample(i18n.T("Host"), "mon01.example.com", v.Host)
		portIn = newExample(i18n.T("Local port"), "3000", port)
		target = newExample(i18n.T("Service, seen from the target"), "localhost:3000", v.Target)
	)
	host.help = i18n.T("The target of the tunnel. Enter shows the hosts that ssc knows.")
	suggest(host, m.suggestListHosts(now, old == nil))
	f.fields = []*input{name, host, portIn}
	if v.IsSocks() {
		f.info = i18n.T("Programs that use this proxy reach everything that the host can reach. Only your own computer can use its port.")
		name.hint, portIn.hint = "proxy", "1080"
	} else {
		f.fields = append(f.fields, target)
	}
	var change hostlist.Edit
	f.read = func() func() (*edit.Plan, error) {
		t := hostlist.Tunnel{Name: strings.TrimSpace(name.value()), Host: strings.TrimSpace(host.value()), Target: strings.TrimSpace(target.value())}
		e, err := m.tunnelChange(now, old, t, strings.TrimSpace(portIn.value()))
		if err != nil {
			return func() (*edit.Plan, error) { return nil, err }
		}
		change = e
		return func() (*edit.Plan, error) { return editPreview(e), nil }
	}
	f.then = func() tea.Cmd { then(change); return nil }
	return m.openForm(f)
}

// tunnelChange puts the values of the form together.
func (m *model) tunnelChange(l hostlist.List, old *hostlist.Tunnel, t hostlist.Tunnel, port string) (hostlist.Edit, error) {
	if t.Name == "" || t.Host == "" || t.Target == "" || port == "" {
		return nil, errors.New(i18n.T("A tunnel needs a name, a host, a local port and a service."))
	}
	var err error
	if t.LocalPort, err = readPort(port); err != nil {
		return nil, err
	}
	if wrong := t.Check(); len(wrong) > 0 {
		return nil, wrong[0]
	}
	var e hostlist.Edit = hostlist.TunnelChange{Old: old, New: &t}
	if !l.Reaches(t.Host) {
		h, known, err := m.ownHost(t.Host)
		if !known || old != nil {
			return nil, errors.New(i18n.Tf("The list has no host %s, please add it first.", t.Host))
		}
		if err != nil {
			return nil, err
		}
		h.User, h.Tags, t.Host = "", nil, h.Name
		add := hostlist.Additions{Hosts: []hostlist.Host{h}, Tunnels: []hostlist.Tunnel{t}}
		if h.Jump != "" && !l.HasJump(h.Jump) {
			j, err := m.jumpFor(h.Jump)
			if err != nil {
				return nil, err
			}
			add.JumpHosts = []hostlist.JumpHost{*j}
		}
		e = add
	}
	d := hostlist.Draft{Base: l}
	return e, d.Add(e)
}

// ownHost describes a host of the user's config by its name or address. Tunnels have
// the address of their host, so they count only if nothing else has it.
func (m *model) ownHost(name string) (h hostlist.Host, known bool, err error) {
	at, best := -1, 0
	for i, o := range m.survey.Hosts {
		tunnel, address := len(m.survey.Settings[i].Forwards) > 0, strings.EqualFold(m.survey.Settings[i].HostName, name)
		rank := 0
		switch {
		case containsFold(o.Names(), name):
			rank = 3
		case address && !tunnel:
			rank = 2
		case address:
			rank = 1
		}
		if rank > best {
			at, best = i, rank
		}
	}
	switch best {
	case 0:
		return h, false, nil
	case 1:
		h.Name = name
		return h, true, setRoute(&h, m.survey.Settings[at])
	}
	h, err = m.shared(at)
	return h, true, err
}

// shareTunnel offers to write one of the user's own tunnels to a list.
func (m *model) shareTunnel(i int) tea.Cmd {
	if m.listTunnel(i) != nil {
		return m.changeListTunnel(i, false)
	}
	t, _, _, err := m.sharedTunnel(i)
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	return m.askList(t.Name, func(at int) tea.Cmd {
		l := m.lists.all[at]
		return m.listTunnelForm(l, l.used, nil, t, func(e hostlist.Edit) { m.askPublish(at, e) })
	})
}

// sharedTunnel describes one of the user's own tunnels for a list, with the host that
// it goes to. fromList reports that this host comes from a list.
func (m *model) sharedTunnel(i int) (t hostlist.Tunnel, to hostlist.Host, fromList bool, err error) {
	s := m.survey.Settings[i]
	t = hostlist.Tunnel{Name: m.survey.Hosts[i].Name, Host: s.HostName}
	if len(s.Forwards) == 1 && s.Forwards[0].Kind != sshconfig.RemoteForward {
		f := s.Forwards[0]
		if t.Target = f.Target; f.Kind == sshconfig.DynamicForward {
			t.Target = hostlist.Socks
		}
		t.LocalPort, _ = strconv.Atoi(f.Listen[strings.LastIndexByte(f.Listen, ':')+1:])
	}
	if t.LocalPort == 0 || len(t.Check()) > 0 {
		return t, to, false, errors.New(i18n.T("A list can only have tunnels that open one port on your own computer (-L or -D)."))
	}
	to = hostlist.Host{Name: s.HostName, User: otherUser(s)}
	err = setRoute(&to, s)
	for at, h := range m.survey.Hosts {
		o := m.survey.Settings[at]
		if len(o.Forwards) > 0 || !strings.EqualFold(o.HostName, s.HostName) || cmp.Or(o.Port, "22") != cmp.Or(s.Port, "22") {
			continue
		}
		if known, ok := m.listHost(at); ok && sshconfig.IsListFile(h.File) {
			to, fromList, err = known, true, nil
		} else {
			to, err = m.shared(at)
		}
		break
	}
	t.Host = to.Name
	return t, to, fromList, err
}
