package tui

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/terminal"
)

// panesMsg says that the sessions are open, or why not.
type panesMsg struct {
	show *exec.Cmd // has to run in the terminal of ssc to show them
	done func()
	name string // of the program
	said string
	err  error
}

// findPlaces looks for the programs that can show several sessions here. Somebody can install
// one while ssc runs.
func (m *model) findPlaces() []panes.Place {
	where := m.panes
	if where == nil {
		where = panes.Find
	}
	m.places.list, m.places.known = where(), true
	return m.places.list
}

// canConnectBeside reports whether there was such a program when ssc looked last.
func (m *model) canConnectBeside() bool {
	if !m.places.known {
		m.findPlaces()
	}
	return len(m.places.list) > 0
}

// askConnect opens sessions on hosts side by side, where the settings say or where it fits
// best.
func (m *model) askConnect(hosts []string, hidden int) tea.Cmd {
	places := m.findPlaces()
	if len(places) == 0 {
		m.say(i18n.T("For sessions beside ssc, start it in tmux, Zellij, kitty or Windows Terminal, or install tmux."), true)
		return nil
	}
	at := slices.IndexFunc(places, func(p panes.Place) bool { return p.Kind.ID() == m.own.SessionsIn })
	return m.ifAnswered(hosts, false, func() tea.Cmd { return m.askConnectIn(places[max(0, at)], hosts, hidden, false) })
}

// askConnectIn asks before it opens several sessions, and if there is something to know
// first. included says whether the user has included production systems.
func (m *model) askConnectIn(place panes.Place, hosts []string, hidden int, included bool) tea.Cmd {
	targets, skipped, login := m.readyFor(hosts)
	names := hostsOf(targets)
	risky := m.productionAmong(names, len(hosts), included)
	names = slices.DeleteFunc(names, risky.leavesOut)
	noNetwork := m.withoutNetwork(names)
	if len(hosts) == 1 && len(names) == 1 && len(noNetwork) == 0 && hidden == 0 {
		return m.openPanes(place, names, false)
	}
	room := panes.Room(m.own.SessionsLayout, m.width, m.height)
	d := &menu{title: i18n.Count(len(names), "Connect to %d host?", "Connect to %d hosts?", len(names)), dialog: true, items: []menuItem{cancelItem()}}
	switch {
	case len(names) == 0 && risky.asks:
		d.title = i18n.T("Connect to production systems?")
	case len(names) == 0 && len(login) > 0:
		d.title = i18n.T("A jump host is not connected yet")
	case len(names) == 0:
		d.title = i18n.T("These hosts cannot be connected")
	case len(names) > room:
		d.title = i18n.T("Too many hosts for this window")
	default:
		yes := i18n.T("Connect")
		d.items = append(d.items, menuItem{label: yes, enter: yes, run: func() tea.Cmd { return m.openPanes(place, names, false) }})
		if len(names) > 1 && place.CanTypeOnAll() {
			all := i18n.T("Connect and type on all hosts at once")
			d.items = append(d.items, menuItem{label: all, enter: all, run: func() tea.Cmd { return m.openPanes(place, names, true) }})
		}
		if len(m.places.list) > 1 {
			other := i18n.T("Choose where to open")
			d.items = append(d.items, menuItem{label: other, enter: other, run: func() tea.Cmd {
				m.openMenu(m.placeMenu(place, hosts, hidden, included))
				return nil
			}})
		}
	}
	if risky.asks {
		d.items = append(d.items, risky.box(m, func(on bool) tea.Cmd { return m.askConnectIn(place, hosts, hidden, on) }))
	}
	// After a login there can be more production systems, so the user decides again.
	d.items = append(d.items, m.loginItems(login, func() tea.Cmd { return m.askConnectIn(place, hosts, hidden, false) })...)
	width := m.dialogWidth()
	line, section := d.report(width)
	risky.show(section)
	if len(names) > 0 {
		section(i18n.T("Hosts"), draw.Base, strings.Join(names, ", "))
	}
	if len(noNetwork) > 0 {
		section(i18n.T("Without the network they need"), draw.Warn, noNetwork...)
	}
	if hidden > 0 {
		skipped = append(skipped, i18n.Count(hidden, "%d selected host is hidden by search or filter.", "%d selected hosts are hidden by search or filter.", hidden))
	}
	if len(skipped) > 0 {
		section(i18n.T("Not on these hosts"), draw.Dim, skipped...)
	}
	var note string
	switch {
	case len(names) > room:
		note = i18n.Count(room, "There is room for %d host. Select fewer, or make the window larger.", "There is room for %d hosts. Select fewer, or make the window larger.", room)
	case len(names) > 0:
		note = placeText(place)
		if len(names) > 1 {
			note += " " + typingText(place)
		}
		if want := m.own.SessionsIn; want != "" && !slices.ContainsFunc(m.places.list, func(p panes.Place) bool { return p.Kind.ID() == want }) {
			note += " " + i18n.Tf("%s from your settings is not available here.", kindName(want))
		}
	}
	if note != "" {
		line(draw.Piece{Text: " "})
		for _, l := range draw.WrapWords(note, width) {
			line(draw.Piece{Text: l, Style: draw.Dim})
		}
	}
	m.openMenu(d)
	return nil
}

// placeMenu offers all programs that can show the sessions here.
func (m *model) placeMenu(now panes.Place, hosts []string, hidden int, included bool) *menu {
	d := &menu{title: i18n.T("Open the sessions in")}
	for i, p := range m.places.list {
		if p.Kind == now.Kind {
			d.cursor = i
		}
		d.items = append(d.items, choice(p.Kind == now.Kind, p.Kind.Name(), func() tea.Cmd { return m.askConnectIn(p, hosts, hidden, included) }))
	}
	return d
}

// kindName is the name of a program from the settings.
func kindName(id string) string { return panes.Kind(slices.Index(panes.IDs(), id)).Name() }

// withoutNetwork names the hosts whose network is not connected.
func (m *model) withoutNetwork(names []string) (out []string) {
	for i, h := range m.survey.Hosts {
		for _, name := range names {
			if h.Name != name {
				continue
			}
			if req, blocked := m.networkBlocked(h.Names(), m.survey.Settings[i]); blocked {
				out = append(out, name+": "+req.Name)
			}
		}
	}
	return out
}

func placeText(p panes.Place) string {
	switch {
	case p.Kind == panes.Kitty, p.Kind == panes.WindowsTerminal && !p.Inside:
		return i18n.Tf("This opens a new window of %s.", p.Kind.Name())
	case p.Inside:
		return i18n.Tf("This opens a new tab in %s.", p.Kind.Name())
	}
	return i18n.Tf("This opens %s here. ssc comes back when it ends.", p.Kind.Name())
}

// typingText says how the user turns typing on all hosts on and off.
func typingText(p panes.Place) string {
	switch p.Kind {
	case panes.Tmux:
		return i18n.T("Each session has its own input. The command “setw synchronize-panes” of tmux changes that at any time.")
	case panes.Zellij:
		return i18n.T("Each session has its own input. Ctrl+T, then S, changes that at any time.")
	case panes.WindowsTerminal:
		return i18n.T("Each session has its own input. “Toggle broadcast input to all panes” in the command palette (Ctrl+Shift+P) changes that.")
	}
	return i18n.T("To type on all hosts, there is one more field, and Ctrl+Esc closes it. The sessions themselves keep their own input.")
}

func (m *model) openPanes(place panes.Place, hosts []string, all bool) tea.Cmd {
	title := hosts[0]
	if len(hosts) > 1 {
		title = i18n.Count(len(hosts), "%d host", "%d hosts", len(hosts))
	}
	config := m.resolver.Config
	if config != "" { // the panes start in another folder
		if full, err := filepath.Abs(config); err == nil {
			config = full
		}
	}
	job := panes.Job{Self: m.control.Self, Config: config, Hosts: hosts, Title: title, Layout: m.own.SessionsLayout, TypeOnAll: all, Width: m.width, Height: m.height}
	said := i18n.Tf("%s: opened in %s", sshconfig.Clean(title), place.Kind.Name())
	m.status = ""
	return func() tea.Msg {
		show, done, err := place.Open(m.ctx, job)
		return panesMsg{show: show, done: done, name: place.Kind.Name(), said: said, err: err}
	}
}

func (m *model) openedPanes(msg panesMsg) tea.Cmd {
	if msg.err != nil {
		m.say(msg.err.Error(), true)
		return nil
	}
	if msg.show == nil {
		m.say(msg.said, false)
		return nil
	}
	p := &terminal.Program{Cmd: msg.show, Strict: true}
	return tea.Exec(p, func(err error) tea.Msg {
		msg.done()
		if err != nil {
			return actionMsg{err: errors.New(i18n.Tf("%s: %v", msg.name, err))}
		}
		return sessionMsg{}
	})
}
