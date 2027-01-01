package tui

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// The view for lists shows one whole list, also what the user does not use
// yet. Changes are collected in a draft and saved together, as one commit or one
// new file.

// maxDraftLines limits the changes in the details.
const maxDraftLines = 12

// listRow is an entry of a list: a network, a jump host, a host, a tunnel or a snippet.
type listRow struct {
	network *hostlist.Network
	jump    *hostlist.JumpHost
	host    *hostlist.Host
	tunnel  *hostlist.Tunnel

	snippet *hostlist.Snippet
}

func (r listRow) name() string {
	switch {
	case r.network != nil:
		return r.network.Name
	case r.jump != nil:
		return r.jump.Name
	case r.tunnel != nil:
		return r.tunnel.Name
	case r.snippet != nil:
		return r.snippet.Name
	}
	return r.host.Name
}

// known reports whether ssc has seen the list, or knows that there is none yet.
func (l sharedList) known() bool { return l.next != nil || !l.since.IsZero() || l.missing }

func (l sharedList) draft() hostlist.Draft { return hostlist.Draft{Base: l.latest(), Edits: l.edits} }

// redo applies the draft to the newest state of the list. If that does not work
// any more, the edits stay until the user drops them.
func (l *sharedList) redo() {
	l.conflict = ""
	if l.work = l.latest(); len(l.edits) == 0 {
		return
	}
	work, err := l.draft().List()
	if err != nil {
		l.conflict = oneLine(err.Error())
		return
	}
	l.work = work.Follow(l.work)
}

// edited returns the list in the view, or nil if there is none.
func (m *model) edited() *sharedList {
	if len(m.lists.all) == 0 {
		return nil
	}
	at := slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == m.lists.edit })
	return &m.lists.all[max(0, at)]
}

func (m *model) listRows() []listRow {
	l := m.edited()
	if l == nil {
		return nil
	}
	var out []listRow
	for i := range l.work.Networks {
		out = append(out, listRow{network: &l.work.Networks[i]})
	}
	for i := range l.work.JumpHosts {
		out = append(out, listRow{jump: &l.work.JumpHosts[i]})
	}
	for i := range l.work.Hosts {
		out = append(out, listRow{host: &l.work.Hosts[i]})
	}
	for i := range l.work.Tunnels {
		out = append(out, listRow{tunnel: &l.work.Tunnels[i]})
	}
	for i := range l.work.Snippets {
		out = append(out, listRow{snippet: &l.work.Snippets[i]})
	}
	return out
}

func (m *model) listRow(i int) listRow {
	l := m.edited()
	networks, jumps, hosts, tunnels := len(l.work.Networks), len(l.work.JumpHosts), len(l.work.Hosts), len(l.work.Tunnels)
	switch {
	case i < networks:
		return listRow{network: &l.work.Networks[i]}
	case i < networks+jumps:
		return listRow{jump: &l.work.JumpHosts[i-networks]}
	case i < networks+jumps+hosts:
		return listRow{host: &l.work.Hosts[i-networks-jumps]}
	case i < networks+jumps+hosts+tunnels:
		return listRow{tunnel: &l.work.Tunnels[i-networks-jumps-hosts]}
	}
	return listRow{snippet: &l.work.Snippets[i-networks-jumps-hosts-tunnels]}
}

func (r listRow) cells() []string {
	port := func(p int) string {
		if p == 0 {
			return ""
		}
		return strconv.Itoa(p)
	}
	if v := r.network; v != nil {
		return []string{v.Name, i18n.T("Network"), v.Summary(), "", "", "", "", ""}
	}
	if j := r.jump; j != nil {
		return []string{j.Name, i18n.T("jump host"), j.Address, "", "", "", port(j.Port), strings.Join(j.Domains, ", ")}
	}
	if t := r.tunnel; t != nil {
		target := t.Target
		if t.IsSocks() {
			target = "SOCKS"
		}
		return []string{t.Name, i18n.T("tunnel"), target, t.Host, "", "", port(t.LocalPort), ""}
	}
	if s := r.snippet; s != nil {
		return []string{s.Name, i18n.T("snippet"), commandText(s.Command), "", "", "", "", ""}
	}
	h := r.host
	return []string{h.Name, i18n.T("host"), h.Address, h.Jump, strings.Join(h.Tags, ", "), h.User, port(h.Port), strings.Join(h.Aliases, ", ")}
}

func (r listRow) style(column int) lipgloss.Style {
	switch {
	case column == 1 && r.network != nil:
		return draw.Warn
	case column == 1 && r.jump != nil:
		return draw.Accent
	case column == 1:
		return draw.Dim
	case column == 3 && r.host != nil && r.host.Jump != "" && r.host.Jump != hostlist.NoJump:
		return draw.ColourOf(r.host.Jump)
	}
	return draw.Base
}

// editList opens the view with a list.
func (m *model) editList(at int) tea.Cmd {
	m.lists.edit = m.lists.all[at].source.Name
	m.setColumn(m.view())
	m.cursor[tabList], m.offset[tabList], m.query = 0, 0, ""
	return m.show(tabList)
}

// listCommand runs the keys of the view.
func (m *model) listCommand(name string) tea.Cmd {
	l := m.edited()
	if l == nil {
		if name == "n" {
			m.startWizard()
		}
		return nil
	}
	if !l.known() {
		m.say(cmp.Or(l.err, i18n.T("The list has not been fetched yet, 7 shows why.")), true)
		return nil
	}
	i, selected := m.selected()
	switch name {
	case "n":
		m.openMenu(&menu{title: i18n.Tf("New in the list %s", l.source.Name), items: []menuItem{
			{label: i18n.T("Host"), run: func() tea.Cmd { return m.draftHost(nil, hostlist.Host{}) }},
			{label: i18n.T("Jump host"), run: func() tea.Cmd { return m.draftJump(nil) }},
			{label: i18n.T("Tunnel"), run: func() tea.Cmd { return m.draftTunnel(nil, hostlist.Tunnel{}) }},
			{label: i18n.T("SOCKS proxy"), run: func() tea.Cmd { return m.draftTunnel(nil, hostlist.Tunnel{Target: hostlist.Socks}) }},
			{label: i18n.T("Snippet"), run: func() tea.Cmd { return m.draftSnippet(nil, hostlist.Snippet{}) }},
			{label: i18n.T("Network"), run: func() tea.Cmd { return m.draftNetwork(nil, hostlist.Network{}) }},
		}})
	case "e", "enter":
		if !selected {
			return nil
		}
		if v := m.listRow(i).network; v != nil {
			return m.draftNetwork(v, *v)
		}
		if j := m.listRow(i).jump; j != nil {
			return m.draftJump(j)
		}
		if t := m.listRow(i).tunnel; t != nil {
			return m.draftTunnel(t, *t)
		}
		if s := m.listRow(i).snippet; s != nil {
			return m.draftSnippet(s, *s)
		}
		h := m.listRow(i).host
		return m.draftHost(h, *h)
	case "D":
		if !selected {
			return nil
		}
		r := m.listRow(i)
		var e hostlist.Edit = hostlist.JumpChange{Old: r.jump}
		switch {
		case r.network != nil:
			e = hostlist.NetworkChange{Old: r.network}
		case r.host != nil:
			e = hostlist.Change{Old: r.host}
		case r.tunnel != nil:
			e = hostlist.TunnelChange{Old: r.tunnel}
		case r.snippet != nil:
			e = hostlist.SnippetChange{Old: r.snippet}
		}
		m.addEdit(e)
	case "w":
		if len(l.edits) == 0 {
			m.say(i18n.T("Nothing has changed."), false)
			return nil
		}
		if l.conflict != "" {
			m.say(l.conflict+" "+i18n.T("u drops your changes."), true)
			return nil
		}
		m.askPublish(slices.IndexFunc(m.lists.all, func(o sharedList) bool { return o.source == l.source }), l.draft())
	case "u":
		m.askDropDraft(l)
	}
	return nil
}

func (m *model) askDropDraft(l *sharedList) {
	if len(l.edits) == 0 {
		return
	}
	last := func() tea.Cmd {
		m.undoDraft()
		return nil
	}
	all := func() tea.Cmd {
		l.edits, l.undone = nil, nil
		l.redo()
		m.clamp()
		return nil
	}
	m.openMenu(&menu{title: i18n.T("Undo changes that are not saved?"), dialog: true, items: []menuItem{
		cancelItem(),
		{label: i18n.Tf("Undo the last one: %s", l.edits[len(l.edits)-1].Title()), run: last},
		{label: i18n.Tf("Undo all %d", len(l.edits)), run: all},
	}})
}

// addEdit puts a change into the draft.
func (m *model) addEdit(e hostlist.Edit) {
	l := m.edited()
	d := l.draft()
	if err := d.Add(e); err != nil {
		m.say(oneLine(err.Error()), true)
		return
	}
	if e.Diff().None() {
		m.say(i18n.T("Nothing has changed."), false)
		return
	}
	l.edits, l.undone = d.Edits, nil
	l.redo()
	m.clamp()
	m.say(i18n.Count(len(l.edits), "%d change, w saves it.", "%d changes, w saves them.", len(l.edits)), false)
}

// unsaved returns the names of the lists with a draft.
func (m *model) unsaved() []string {
	var out []string
	for _, l := range m.lists.all {
		if len(l.edits) > 0 {
			out = append(out, l.source.Name)
		}
	}
	return out
}

// quit leaves ssc, but not without a word about a draft.
//
// One q too many, for example after closing a menu, must not end ssc. So it takes a second
// one while the message about that is there. Questions are enough of a hurdle.
func (m *model) quit() tea.Cmd {
	names := m.unsaved()
	if m.runs.going() {
		m.openMenu(&menu{title: i18n.Tf("%s is still running. Quit and stop it?", m.runs.snippet.Name), dialog: true, items: []menuItem{
			cancelItem(),
			{label: i18n.T("Stop it"), run: func() tea.Cmd {
				m.endRun()
				m.runs.ended = true
				return m.quit()
			}},
		}})
		return nil
	}
	if len(names) == 0 {
		if m.leaving() {
			return tea.Quit
		}
		m.say(i18n.T("q again quits ssc."), false)
		m.quitSaid = m.said
		return nil
	}
	m.openMenu(&menu{title: i18n.Tf("Changes not saved in: %s", strings.Join(names, ", ")), dialog: true, items: []menuItem{
		cancelItem(),
		{label: i18n.T("Quit without saving"), run: func() tea.Cmd { return tea.Quit }},
	}})
	return nil
}

// leaving reports whether the last key was the first q of two.
func (m *model) leaving() bool {
	return m.quitSaid > 0 && m.quitSaid == m.said && m.status != ""
}

// stay takes the message of the first q back, because something else was pressed.
func (m *model) stay() {
	if m.leaving() {
		m.status = ""
	}
	m.quitSaid = 0
}

// draftHost asks for a host of the list in the view.
func (m *model) draftHost(old *hostlist.Host, v hostlist.Host) tea.Cmd {
	l := m.edited()
	return m.listHostForm(*l, l.work, old, v, func(c hostlist.Change) {
		m.addEdit(c)
		m.selectEntry(c.New.Name)
	})
}

// draftJump asks for a jump host.
func (m *model) draftJump(old *hostlist.JumpHost) tea.Cmd {
	l := m.edited()
	f := &form{title: i18n.Tf("New jump host in the list %s", l.source.Name), info: i18n.T("Logins of everybody who uses the list go through it.")}
	var v hostlist.JumpHost
	port := ""
	if old != nil {
		v = *old
		f.title = i18n.Tf("Edit %s in the list %s", old.Name, l.source.Name)
		if v.Port != 0 {
			port = strconv.Itoa(v.Port)
		}
	}
	var (
		name      = newExample(i18n.T("Name"), "bastion", v.Name)
		address   = newExample(i18n.T("Address"), "bastion.example.com", v.Address)
		portIn    = newExample(i18n.T("Port"), "22", port)
		domains   = newExample(i18n.T("Domains behind it"), "example.com root@example.net:2222", strings.Join(v.Domains, " "))
		networkIn = newExample(i18n.T("Network"), "corp", v.Network)
	)
	domains.note = i18n.T("Everything below these domains goes through the jump host, also hosts that the list does not have. A user before the @ and a port behind the colon count for the whole domain.")
	networkIn.note = i18n.T("The VPN or LAN that is needed to reach this jump host.")
	suggest(networkIn, m.suggestNetworks(l.work))
	f.fields = []*input{name, address, portIn, domains, networkIn}
	var change hostlist.JumpChange
	f.read = func() func() (*edit.Plan, error) {
		now := hostlist.JumpHost{Name: strings.TrimSpace(name.value()), Address: strings.TrimSpace(address.value()), Domains: edit.SplitNames(domains.value()), Network: strings.TrimSpace(networkIn.value())}
		for i, d := range now.Domains {
			now.Domains[i] = hostlist.ParseDomain(d).String()
		}
		var err error
		if now.Name == "" || now.Address == "" {
			err = errors.New(i18n.T("A jump host needs a name and an address."))
		} else if now.Port, err = readPort(portIn.value()); err == nil {
			change = hostlist.JumpChange{Old: old, New: &now}
			d := hostlist.Draft{Base: l.work}
			err = d.Add(change)
		}
		c := change
		return func() (*edit.Plan, error) { return editPreview(c), err }
	}
	f.then = func() tea.Cmd {
		m.addEdit(change)
		m.selectEntry(change.New.Name)
		return nil
	}
	return m.openForm(f)
}

func editPreview(e hostlist.Edit) *edit.Plan {
	return &edit.Plan{Preview: strings.Join(e.Diff().All(), "\n")}
}

func readPort(text string) (int, error) {
	if text = strings.TrimSpace(text); text == "" {
		return 0, nil
	}
	port, err := strconv.Atoi(text)
	if err != nil || port < 1 {
		return 0, errors.New(i18n.T("The port must be a number."))
	}
	return port, nil
}

func (m *model) selectEntry(name string) {
	rows := m.listRows()
	for pos, i := range m.visible(tabList) {
		if rows[i].name() == name {
			m.cursor[tabList] = pos
		}
	}
	m.clamp()
}

// emptyListText explains a view without rows.
func (m *model) emptyListText() string {
	l := m.edited()
	switch {
	case l == nil:
		return i18n.T("No list yet, n adds one")
	case l.missing:
		return i18n.T("This list does not exist yet. n adds the first entry, w creates the file.")
	case !l.known():
		return cmp.Or(l.err, i18n.T("The list has not been fetched yet, 7 shows why."))
	}
	return i18n.T("The list has no hosts.")
}

// draftDetail shows what is not saved yet.
func (m *model) draftDetail(title func(symbol, text string), add func(string)) {
	l := m.edited()
	if len(l.edits) == 0 {
		return
	}
	title(draw.IconFile, i18n.T("Not saved yet"))
	if l.conflict != "" {
		add(draw.Bad.Render(sshconfig.Clean(l.conflict)))
		return
	}
	lines := l.draft().Diff().All()
	for _, line := range draw.Lines(lines[:min(len(lines), maxDraftLines)], draw.Good, m.detailInner()) {
		for _, part := range draw.WrapRow(line, m.detailInner()) {
			add(part)
		}
	}
	if more := len(lines) - maxDraftLines; more > 0 {
		add(draw.Dim.Render(i18n.Tf("%d more", more)))
	}
}
