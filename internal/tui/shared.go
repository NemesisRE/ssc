package tui

import (
	"bytes"
	"cmp"
	"context"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/hostkeys"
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

// guessNames returns the servers for git, then names from earlier connections and from
// known_hosts. git takes part in shared connections, and nobody has these in the config.
func guessNames(gitHosts []string, last state.Log, knownHosts string) []string {
	git := slices.Concat(gitHosts, control.ServiceNames())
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
	return slices.DeleteFunc(append(git, names...), func(n string) bool { return !sshconfig.IsName(n) })
}

// gitLogin returns what git passes to ssh for the address of a repository, or "".
func gitLogin(address string) string {
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		if u.Scheme != "ssh" && u.Scheme != "git+ssh" {
			return ""
		}
		if user := u.User.Username(); user != "" {
			return user + "@" + u.Hostname()
		}
		return u.Hostname()
	}
	login, _, ok := strings.Cut(address, ":")
	if !ok || strings.Contains(login, "/") || len(login) < 2 { // a path, also on Windows
		return ""
	}
	return login
}

// gitLogins returns the servers from which ssc itself fetches shared lists.
func (m *model) gitLogins() []string {
	var out []string
	for _, l := range m.own.Lists {
		if login := gitLogin(l.Git); login != "" {
			out = append(out, login)
		}
	}
	return out
}

// sameKey returns the names in known_hosts that belong to the same server as an address
// with its port.
func sameKey(file, peer string) []string {
	address := knownhosts.Normalize(peer)
	lines, _ := hostkeys.Read(file)
	var out []string
	for _, at := range lines {
		if at.Marker != "" || at.Pattern() || !at.Matches(address) {
			continue
		}
		for _, l := range lines {
			if l.Marker != "" || l.Hashed() || l.Pattern() || !bytes.Equal(l.Key.Marshal(), at.Key.Marshal()) {
				continue
			}
			for n := range strings.SplitSeq(l.Names, ",") {
				if !strings.EqualFold(n, address) && !slices.Contains(out, n) {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

// lookUpShared returns a function that finds all shared connections. It runs in
// the background, so it gets everything it needs now.
func (m *model) lookUpShared() func(open openMsg) []control.Connection {
	survey, last, file, git := m.survey, m.last, m.knownHosts, m.gitLogins()
	return func(open openMsg) []control.Connection {
		if m.control.Children {
			return held(survey, open)
		}
		list := m.control.Connections(m.ctx, m.control.Known(survey), func() []control.Known {
			return m.guesses.find(m.ctx, survey, m.resolver, guessNames(git, last, file))
		})
		for i, c := range list {
			if len(c.Names) == 0 && c.Address().IsValid() {
				list[i].SameKey = sameKey(file, c.Details.Peer)
			}
		}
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
	case c.Origin.Host != "":
		return c.Origin.Host
	case c.Origin.Confirmed:
		return c.Origin.Names[0]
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

// shortTime writes a span that somebody has set, also one below a minute.
func shortTime(d time.Duration) string {
	if d < time.Minute {
		return i18n.Tf("%d s", int(d.Seconds()))
	}
	if d%time.Hour == 0 && d < 24*time.Hour {
		return i18n.Tf("%d h", int(d.Hours()))
	}
	return age(d)
}

// fetchesFrom reports whether a shared list comes from the server of a connection.
func (m *model) fetchesFrom(c control.Connection) bool {
	return slices.ContainsFunc(m.gitLogins(), func(login string) bool {
		host := login[strings.LastIndex(login, "@")+1:]
		return strings.EqualFold(host, c.Known.Settings.HostName) || strings.EqualFold(host, c.Origin.Host)
	})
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
	field(i18n.T("Service"), c.Origin.Service, draw.Base)
	target := connectionTarget(c)
	field(i18n.T("Target"), target, draw.Base)
	if s := c.Known.Settings; c.Details.Peer != target && c.Details.Peer != net.JoinHostPort(s.HostName, s.Port) {
		field(i18n.T("Address"), c.Details.Peer, draw.Base)
	}
	if len(c.Origin.Names) > 0 {
		names := strings.Join(c.Origin.Names, ", ")
		if !c.Origin.Confirmed {
			names = i18n.Tf("%s (not confirmed)", names)
		}
		field("DNS", names, draw.Base)
	} else if c.Origin.Nameless {
		field("DNS", i18n.T("no name"), draw.Base)
	}
	field(i18n.T("Same host key"), strings.Join(c.SameKey, ", "), draw.Base)
	field(i18n.T("Own address"), c.Details.Local, draw.Base)
	field(i18n.T("Since"), m.connectionAge(c), draw.Base)
	if after, forever, ok := c.Persist(); forever {
		field(i18n.T("Stays open"), i18n.T("until somebody ends it"), draw.Base)
	} else if ok {
		field(i18n.T("Stays open"), i18n.Tf("%s after the last use", shortTime(after)), draw.Base)
	}
	field(i18n.T("Traffic"), c.Details.Traffic, draw.Base)
	if c.PID != 0 {
		title(draw.IconApp, i18n.T("Process"))
		field(i18n.T("Number"), processID(c), draw.Base)
		field(i18n.T("User"), c.Process.User, draw.Base)
		field(i18n.T("Started by"), c.Process.Parent, draw.Base)
		field(i18n.T("Started in"), c.Process.Folder, draw.Base)
	}
	if c.Origin.Service != "" && !c.Tunnel {
		text("")
		if m.fetchesFrom(c) {
			text(draw.Dim.Render(i18n.T("Probably opened by git, for example by a fetch in a terminal or an editor, or by ssc for a shared list.")))
		} else {
			text(draw.Dim.Render(i18n.T("Probably opened by git, for example by a fetch in a terminal or an editor.")))
		}
	}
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
		case c.State != control.Dead && c.Hashed():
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
