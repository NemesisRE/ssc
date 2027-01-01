package tui

import (
	"errors"
	"os/exec"
	"path/filepath"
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

// askConnect opens sessions on hosts side by side. It asks before it opens several, and if
// there is something to know first.
func (m *model) askConnect(hosts []string, hidden int) tea.Cmd {
	where := m.panes
	if where == nil {
		where = panes.Find
	}
	place, ok := where()
	if !ok {
		m.say(i18n.T("For sessions beside ssc, start it in tmux, Zellij, kitty or Windows Terminal, or install tmux."), true)
		return nil
	}
	targets, skipped, login := m.readyFor(hosts)
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.Host
	}
	noVPN := m.withoutVPN(names)
	if len(hosts) == 1 && len(names) == 1 && len(noVPN) == 0 && hidden == 0 {
		return m.openPanes(place, names, false)
	}
	room := panes.Room(m.width, m.height)
	d := &menu{title: i18n.Count(len(names), "Connect to %d host?", "Connect to %d hosts?", len(names)), dialog: true, items: []menuItem{cancelItem()}}
	switch {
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
	}
	d.items = append(d.items, m.loginItems(login, func() tea.Cmd { return m.askConnect(hosts, hidden) })...)
	width := m.dialogWidth()
	line, section := d.report(width)
	if len(names) > 0 {
		section(i18n.T("Hosts"), draw.Base, strings.Join(names, ", "))
	}
	if len(noVPN) > 0 {
		section(i18n.T("Without the VPN they need"), draw.Warn, noVPN...)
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

// withoutVPN names the hosts whose VPN is not connected.
func (m *model) withoutVPN(names []string) (out []string) {
	for i, h := range m.survey.Hosts {
		for _, name := range names {
			if h.Name != name {
				continue
			}
			if req, blocked := m.vpnBlocked(h.Names(), m.survey.Settings[i]); blocked {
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
	job := panes.Job{Self: m.control.Self, Config: config, Hosts: hosts, Title: title, TypeOnAll: all, Width: m.width, Height: m.height}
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
