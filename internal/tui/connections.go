package tui

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/terminal"
)

const refreshEvery = 5 * time.Second

type (
	// openMsg lists the connections that are up, by destination or host.
	openMsg struct {
		bastions map[string]bool
		tunnels  map[string]bool
		shared   []control.Connection // all of them, also those that ssc has not started
		turn     int                  // counts the lookups, which can overtake each other
		done     string               // what to say with the result
	}
	tickMsg struct{}
	// actionMsg ends an attempt to open or close something in the background.
	actionMsg struct {
		done  string
		err   error
		final string // why Ctrl+Z cannot take it back, if it is a change
	}
)

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return tickMsg{} })
}

// refresh looks up which connections are open, also those from other windows. It
// says done together with the result: the next key on a tunnel that has just
// started must stop it, not start it again.
func (m *model) refresh(done string) tea.Cmd {
	if m.survey == nil {
		return nil
	}
	m.lookups++
	turn := m.lookups
	bastions, tunnels, shared := m.survey.Bastions, m.tunnelHosts(), m.lookUpShared()
	return func() tea.Msg {
		msg := openMsg{turn: turn, done: done, bastions: map[string]bool{}, tunnels: map[string]bool{}}
		for _, b := range bastions {
			msg.bastions[b.Dest] = m.control.BastionOpen(m.ctx, b)
		}
		for _, h := range tunnels {
			msg.tunnels[h] = m.control.TunnelOpen(m.ctx, h)
		}
		msg.shared = shared(msg)
		return msg
	}
}

// tunnels returns the indexes of all hosts with port forwards.
func (m *model) tunnels() []int {
	var out []int
	for i, s := range m.survey.Settings {
		if len(s.Forwards) > 0 {
			out = append(out, i)
		}
	}
	return out
}

func (m *model) openTunnels() (open int) {
	for _, i := range m.tunnels() {
		if m.open.tunnels[m.survey.Hosts[i].Name] {
			open++
		}
	}
	return open
}

// findRepeats works out which hosts are not in the host view, because they only repeat
// another one to have a tunnel. The tunnel view has them all.
func (m *model) findRepeats() {
	same := func(a, b sshconfig.Settings) bool {
		return strings.EqualFold(a.HostName, b.HostName) && a.Port == b.Port && strings.EqualFold(a.ProxyJump, b.ProxyJump) && a.ProxyCommand == b.ProxyCommand
	}
	m.repeats = make([]bool, len(m.survey.Hosts))
	for _, i := range m.tunnels() {
		// Whoever wrote an entry with another user wants to log in with it. The tunnels of
		// ssc are nothing but tunnels.
		file, s := m.survey.Hosts[i].File, m.survey.Settings[i]
		made := filepath.Base(file) == edit.TunnelFile || sshconfig.IsListFile(file)
		m.repeats[i] = slices.ContainsFunc(m.survey.Settings, func(o sshconfig.Settings) bool {
			return o.Err == nil && len(o.Forwards) == 0 && same(s, o) && (made || s.User == o.User)
		})
	}
}

// hosts returns the indexes of the hosts in the host view, before any search or filter.
func (m *model) hosts() []int {
	var out []int
	for i := range m.survey.Hosts {
		if !m.repeats[i] {
			out = append(out, i)
		}
	}
	return out
}

func (m *model) tunnelHosts() []string {
	var out []string
	for _, i := range m.tunnels() {
		out = append(out, m.survey.Hosts[i].Name)
	}
	return out
}

// quietly runs a quick command without giving up the screen.
func quietly(done string, f func() error) tea.Cmd {
	return func() tea.Msg {
		if err := f(); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{done: done}
	}
}

func (m *model) toggleBastion(b sshconfig.Bastion) tea.Cmd {
	if m.open.bastions[b.Dest] {
		return m.askCloseBastion(b)
	}
	if m.refuseLoop(b.Settings) {
		return nil
	}
	if !m.control.CanShare(b.Settings) {
		m.say(m.whyNotShared(), true)
		return nil
	}
	if req, blocked := m.networkBlocked(b.Names(), b.Settings); blocked {
		return m.confirmNetwork(b.Name, req, i18n.T("Connect anyway"), func() tea.Cmd {
			return m.openBastionNow(b)
		})
	}
	return m.openBastionNow(b)
}

func (m *model) openBastionNow(b sshconfig.Bastion) tea.Cmd {
	login := &terminal.Program{Cmd: m.control.OpenBastion(m.ctx, b), Detach: true}
	if m.control.Children {
		login.Ready = func() bool { return m.control.BastionOpen(m.ctx, b) }
	}
	return m.foreground(login, i18n.Tf("%s connected, further connections need no new login", b.Name), b.Name)
}

func (m *model) whyNotShared() string {
	if m.control.Children {
		return i18n.T("ssc cannot keep this connection open, because it leads through another jump host or a ProxyCommand.")
	}
	return i18n.T("Your SSH config has no ControlPath for this jump host, so ssh cannot keep the connection open.")
}

// toggleHostBastion acts on the jump host of the selected host.
func (m *model) toggleHostBastion() tea.Cmd {
	i, ok := m.selected()
	if !ok {
		return nil
	}
	return m.toggleBastionOf(m.hostTargets(i)[0])
}

func (m *model) toggleBastionOf(t reachTarget) tea.Cmd {
	dest := sshconfig.FirstHop(t.settings.ProxyJump)
	for _, b := range m.survey.Bastions {
		if b.Is(dest) {
			return m.toggleBastion(b)
		}
	}
	m.say(i18n.Tf("%s uses no jump host", t.name), false)
	return nil
}

func (m *model) toggleTunnel(host string) tea.Cmd {
	if m.open.tunnels[host] {
		return quietly(i18n.Tf("Tunnel %s stopped", host), func() error { return m.control.CloseTunnel(m.ctx, host) })
	}
	var settings sshconfig.Settings
	var names []string
	for _, i := range m.tunnels() {
		if m.survey.Hosts[i].Name != host {
			continue
		}
		names = m.survey.Hosts[i].Names()
		settings = m.survey.Settings[i]
		if m.refuseLoop(settings) {
			return nil
		}
		if port := control.BusyPort(settings.Forwards); port != "" {
			text := i18n.Tf("Port %s is already in use on this computer", strings.TrimPrefix(port, "localhost:"))
			if m.listTunnel(i) != nil {
				text += ". " + i18n.T("e sets another one.")
			}
			m.say(text, true)
			return nil
		}
	}
	if req, blocked := m.networkBlocked(names, settings); blocked {
		return m.confirmNetwork(host, req, i18n.T("Start anyway"), func() tea.Cmd {
			return m.openTunnelNow(host, settings)
		})
	}
	return m.openTunnelNow(host, settings)
}

func (m *model) openTunnelNow(host string, settings sshconfig.Settings) tea.Cmd {
	return m.ifAnswered([]string{host}, true, func() tea.Cmd { return m.startTunnel(host, settings) })
}

func (m *model) startTunnel(host string, settings sshconfig.Settings) tea.Cmd {
	started := i18n.Tf("Tunnel %s is running", host)
	if m.control.Children {
		m.say(i18n.Tf("Starting tunnel %s …", host), false)
		return quietly(started, func() error { return m.control.SpawnTunnel(host, settings) })
	}
	cmd, err := m.control.OpenTunnel(m.ctx, host)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	return m.foreground(&terminal.Program{Cmd: cmd, Detach: true}, started, host)
}

func forwardKind(f sshconfig.Forward) string {
	switch {
	case f.Target == "":
		return "SOCKS"
	case f.Kind == sshconfig.RemoteForward:
		return "remote"
	}
	return i18n.T("local")
}

// exposed reports a local port that other computers can reach.
func exposed(f sshconfig.Forward) bool {
	return f.Kind != sshconfig.RemoteForward &&
		(strings.HasPrefix(f.Listen, "*:") || strings.HasPrefix(f.Listen, "0.0.0.0:") || strings.HasPrefix(f.Listen, "[::]:"))
}

func joinForwards(list []sshconfig.Forward, text func(sshconfig.Forward) string) string {
	var out []string
	for _, f := range list {
		if t := text(f); t != "" && (len(out) == 0 || out[len(out)-1] != t) {
			out = append(out, t)
		}
	}
	return strings.Join(out, ", ")
}
