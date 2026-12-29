package tui

import (
	"cmp"
	"context"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/inventory"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
)

// maxGuesses limits how many names ssc asks ssh about.
const maxGuesses = 300

// guesses are hosts that are not in the config, such as those that only match a
// pattern. A socket is often named by a hash, so the name has to be tried.
type guesses struct {
	mu     sync.Mutex
	survey *sshconfig.Survey // that the answers belong to
	tried  map[string]bool
	known  []control.Known
}

// find asks ssh for the sockets of names that it was not asked about before.
func (g *guesses) find(ctx context.Context, survey *sshconfig.Survey, r sshconfig.Resolver, names []string) []control.Known {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.survey != survey {
		g.survey, g.tried, g.known = survey, map[string]bool{}, nil
	}
	var hosts []sshconfig.Host
	for _, n := range names {
		if key := strings.ToLower(n); !g.tried[key] && len(g.tried) < maxGuesses {
			g.tried[key] = true
			hosts = append(hosts, sshconfig.Host{Name: n})
		}
	}
	for i, s := range r.ResolveAll(ctx, hosts) {
		if s.Err == nil && s.ControlPath != "" {
			g.known = append(g.known, control.Known{Name: hosts[i].Name, Socket: s.ControlPath, Settings: s})
		}
	}
	return slices.Clone(g.known)
}

// guessNames returns names from earlier connections and from known_hosts.
func guessNames(last state.Log, knownHosts string) []string {
	names := make([]string, 0, len(last))
	for n := range last {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b string) int { return last.Last(b).Compare(last.Last(a)) }) // the latest first
	if data, err := os.ReadFile(knownHosts); err == nil {                                       //nolint:gosec // the user's own file
		for _, h := range inventory.KnownHosts(data, "").Hosts {
			names = append(names, h.Address)
		}
	}
	return slices.DeleteFunc(names, func(n string) bool { return !sshconfig.IsName(n) })
}

// lookUpShared returns a function that finds all shared connections. It runs in
// the background, so it gets everything it needs now.
func (m *model) lookUpShared() func(open openMsg) []control.Connection {
	survey, last, file := m.survey, m.last, m.knownHosts
	return func(open openMsg) []control.Connection {
		if m.control.Children {
			return held(survey, open)
		}
		list := m.control.Connections(m.ctx, m.control.Known(survey), func() []control.Known {
			return m.guesses.find(m.ctx, survey, m.resolver, guessNames(last, file))
		})
		slices.SortStableFunc(list, func(a, b control.Connection) int {
			return cmp.Or(natural.Compare(connectionName(a), connectionName(b)), cmp.Compare(a.Socket, b.Socket))
		})
		return list
	}
}

// held lists the connections that ssc keeps itself.
func held(survey *sshconfig.Survey, open openMsg) []control.Connection {
	var out []control.Connection
	for _, b := range survey.Bastions {
		if open.bastions[b.Dest] {
			out = append(out, control.Connection{Names: b.Names(), Known: control.Known{Name: b.Dest, Settings: b.Settings}})
		}
	}
	for i, h := range survey.Hosts {
		if open.tunnels[h.Name] {
			out = append(out, control.Connection{Names: []string{h.Name}, Tunnel: true, Known: control.Known{Name: h.Name, Settings: survey.Settings[i], Tunnel: true}})
		}
	}
	return out
}

// opened takes over what is open now and keeps the selected connection selected:
// the list changes by itself, and nobody should end the wrong one.
func (m *model) opened(msg openMsg) {
	if msg.done != "" {
		m.say(msg.done, false)
	}
	if msg.turn < m.open.turn {
		return
	}
	keep := ""
	if rows := m.visible(tabShared); m.cursor[tabShared] < len(rows) {
		keep = connectionKey(m.open.shared[rows[m.cursor[tabShared]]])
	}
	m.open = msg
	for pos, i := range m.visible(tabShared) {
		if connectionKey(msg.shared[i]) == keep {
			m.cursor[tabShared] = pos
		}
	}
	m.clamp()
}

func connectionKey(c control.Connection) string {
	return c.Socket + "\x00" + c.Known.Name + strconv.FormatBool(c.Tunnel)
}

func connectionName(c control.Connection) string {
	switch {
	case len(c.Names) > 0:
		return c.Names[0]
	case c.Destination() != "":
		return c.Destination()
	case c.Details.Peer != "":
		return c.Details.Peer
	}
	return i18n.T("unknown host")
}

func connectionState(c control.Connection) string {
	switch c.State {
	case control.Silent:
		return i18n.T("does not answer")
	case control.Dead:
		return i18n.T("left over")
	}
	return i18n.T("connected")
}

func connectionKind(c control.Connection) string {
	if c.Tunnel {
		return i18n.T("tunnel")
	}
	return i18n.T("shared")
}

// connectionTarget is where a connection leads to.
func connectionTarget(c control.Connection) string {
	s := c.Known.Settings
	if s.HostName == "" {
		return c.Details.Peer
	}
	out := s.HostName
	if s.User != "" {
		out = s.User + "@" + out
	}
	if s.Port != "" && s.Port != "22" {
		out = net.JoinHostPort(s.HostName, s.Port)
		if s.User != "" {
			out = s.User + "@" + out
		}
	}
	return out
}

func (m *model) connectionAge(c control.Connection) string {
	if c.Since.IsZero() || c.State == control.Dead {
		return ""
	}
	return age(m.now().Sub(c.Since))
}

func age(d time.Duration) string {
	minutes := max(0, int(d.Minutes()))
	switch hours := minutes / 60; {
	case hours >= 24:
		return i18n.Tf("%d d %d h", hours/24, hours%24)
	case hours > 0:
		return i18n.Tf("%d h %d min", hours, minutes%60)
	}
	return i18n.Tf("%d min", minutes)
}

func processID(c control.Connection) string {
	if c.PID == 0 {
		return ""
	}
	return strconv.Itoa(c.PID)
}

// passengers are the hosts whose connections run through this one.
func (m *model) passengers(c control.Connection) []string {
	var out []string
	if c.Tunnel {
		return nil
	}
	for i, s := range m.survey.Settings {
		if hop := sshconfig.FirstHop(s.ProxyJump); hop != "" && containsFold(c.Names, hop) {
			out = append(out, m.survey.Hosts[i].Name)
		}
	}
	return out
}

func (m *model) selectedConnection() (control.Connection, bool) {
	i, ok := m.selected()
	if !ok || m.tab != tabShared {
		return control.Connection{}, false
	}
	return m.open.shared[i], true
}

// endConnection asks how a connection should end.
func (m *model) endConnection() tea.Cmd {
	c, ok := m.selectedConnection()
	if !ok {
		return nil
	}
	name := connectionName(c)
	d := &menu{title: i18n.Tf("End the connection to %s?", name), dialog: true, items: []menuItem{
		cancelItem(),
	}}
	note := func(text string) { d.items = append(d.items, menuItem{label: text, heading: true}) }
	switch {
	case c.State == control.Dead:
		d.title = i18n.Tf("Remove what is left of the connection to %s?", name)
		d.items = append(d.items, menuItem{label: i18n.T("Remove the file"), run: func() tea.Cmd {
			return quietly(i18n.Tf("%s removed", c.Socket), func() error { return m.control.Remove(m.ctx, c) })
		}})
		note("")
		note(c.Socket)
		m.openMenu(d)
		return nil
	case c.Socket != "":
		d.items = append(d.items, menuItem{label: i18n.T("After the last session, nothing new can use it"), run: func() tea.Cmd {
			return quietly(i18n.Tf("The connection to %s takes no new sessions and ends with the last one", name), func() error { return m.control.Finish(m.ctx, c) })
		}})
	}
	d.items = append(d.items, menuItem{label: i18n.T("At once, with everything that runs through it"), run: func() tea.Cmd { return m.askDisconnect(c) }})
	m.openMenu(d)
	return nil
}

func (m *model) askDisconnectOrRemove(c control.Connection) tea.Cmd {
	if c.State == control.Dead {
		return m.endConnection()
	}
	return m.askDisconnect(c)
}

// askDisconnect says what would be lost before it ends a connection.
func (m *model) askDisconnect(c control.Connection) tea.Cmd {
	return m.askEnd(c, func() error { return m.control.Disconnect(m.ctx, c) })
}

// askCloseBastion asks the same in the view of the jump hosts.
func (m *model) askCloseBastion(b sshconfig.Bastion) tea.Cmd {
	c := control.Connection{Names: b.Names(), Known: control.Known{Name: b.Dest, Settings: b.Settings}}
	if i := slices.IndexFunc(m.open.shared, func(o control.Connection) bool {
		return !o.Tunnel && o.State == control.Open && b.Is(o.Known.Name)
	}); i >= 0 {
		c.Details = m.open.shared[i].Details
	}
	return m.askEnd(c, func() error { return m.control.CloseBastion(m.ctx, b) })
}

func (m *model) askEnd(c control.Connection, end func() error) tea.Cmd {
	name := connectionName(c)
	d := &menu{title: i18n.Tf("Really disconnect %s at once?", name), dialog: true, items: []menuItem{
		cancelItem(),
		{label: i18n.T("Disconnect"), run: func() tea.Cmd {
			return quietly(i18n.Tf("%s disconnected", name), end)
		}},
		{label: "", heading: true},
	}}
	note := func(text string) { d.items = append(d.items, menuItem{label: text, heading: true}) }
	switch {
	case !c.Details.Known:
		note(i18n.T("All sessions, copies and tunnels in it end, also in other windows."))
	case len(c.Details.Sessions) == 0:
		note(i18n.T("Nothing uses the connection right now."))
	default:
		note(i18n.Tf("In use now: %d", len(c.Details.Sessions)))
		for _, s := range c.Details.Sessions {
			note("  " + sshconfig.Clean(s))
		}
	}
	if list := m.passengers(c); len(list) > 0 {
		note(i18n.T("These hosts are reached through it:"))
		for _, h := range list[:min(len(list), maxApplies)] {
			note("  " + h)
		}
		if more := len(list) - maxApplies; more > 0 {
			note("  " + i18n.Tf("and %d more", more))
		}
	}
	m.openMenu(d)
	return nil
}

// sharedDetail describes a connection. title and field add to the lines.
func (m *model) sharedDetail(c control.Connection, title func(icon, text string), field func(name, value string, look lipgloss.Style), text func(string)) {
	title(draw.IconPath, i18n.T("Connection"))
	field(i18n.T("Kind"), connectionKind(c), draw.Base)
	field(i18n.T("Target"), connectionTarget(c), draw.Base)
	field(i18n.T("Since"), m.connectionAge(c), draw.Base)
	field(i18n.T("Process"), processID(c), draw.Base)
	field(i18n.T("Traffic"), c.Details.Traffic, draw.Base)
	if c.Details.Known {
		title(draw.IconHost, i18n.T("In use now"))
		if len(c.Details.Sessions) == 0 {
			text(draw.Dim.Render(i18n.T("nothing")))
		}
		for _, s := range c.Details.Sessions {
			text(draw.Base.Render(sshconfig.Clean(s)))
		}
	}
	if len(c.Names) > 1 {
		title(draw.IconHost, i18n.T("Also used for"))
		for _, n := range c.Names[1:min(len(c.Names), maxApplies+1)] {
			text(draw.Base.Render(sshconfig.Clean(n)))
		}
		if more := len(c.Names) - 1 - maxApplies; more > 0 {
			text(draw.Dim.Render(i18n.Tf("and %d more", more)))
		}
	}
	if list := m.passengers(c); len(list) > 0 {
		title(draw.IconHost, i18n.T("Hosts through it"))
		for _, h := range list[:min(len(list), maxApplies)] {
			text(draw.Base.Render(sshconfig.Clean(h)))
		}
		if more := len(list) - maxApplies; more > 0 {
			text(draw.Dim.Render(i18n.Tf("and %d more", more)))
		}
	}
	if len(c.Names) == 0 {
		switch {
		case c.Command != "":
			title(draw.IconApp, i18n.T("Started with"))
			text(draw.Dim.Render(sshconfig.Clean(c.Command)))
		case c.State != control.Dead:
			text("")
			text(draw.Dim.Render(i18n.T("The name of the socket is a hash, and no host that ssc knows fits to it.")))
		}
	}
	switch {
	case c.Socket == "":
		text("")
		text(draw.Dim.Render(i18n.T("ssc itself keeps this connection open.")))
		return
	case c.State == control.Dead:
		text("")
		text(draw.Dim.Render(i18n.T("The process is gone, only the file is left. Enter removes it.")))
	}
	title(draw.IconFile, i18n.T("Socket"))
	text(draw.Dim.Render(sshconfig.Clean(c.Socket)))
}
