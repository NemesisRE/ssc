package tui

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/team"
)

// The view for team lists shows one whole list, also what the user does not use
// yet. Changes are collected in a draft and saved together, as one commit or one
// new file.

// maxDraftLines limits the changes in the details.
const maxDraftLines = 12

// teamRow is an entry of a list: a jump host or a host.
type teamRow struct {
	jump *team.JumpHost
	host *team.Host
}

func (r teamRow) name() string {
	if r.jump != nil {
		return r.jump.Name
	}
	return r.host.Name
}

// known reports whether ssc has seen the list, or knows that there is none yet.
func (l teamList) known() bool { return l.next != nil || !l.since.IsZero() || l.missing }

func (l teamList) draft() team.Draft { return team.Draft{Base: l.latest(), Edits: l.edits} }

// redo applies the draft to the newest state of the list. If that does not work
// any more, the edits stay until the user drops them.
func (l *teamList) redo() {
	l.conflict = ""
	if l.work = l.latest(); len(l.edits) == 0 {
		return
	}
	work, err := l.draft().List()
	if err != nil {
		l.conflict = oneLine(err.Error())
		return
	}
	l.work = work
}

// edited returns the list in the view, or nil if there is none.
func (m *model) edited() *teamList {
	if len(m.team.lists) == 0 {
		return nil
	}
	at := slices.IndexFunc(m.team.lists, func(l teamList) bool { return l.source.Name == m.team.edit })
	return &m.team.lists[max(0, at)]
}

func (m *model) teamRows() []teamRow {
	l := m.edited()
	if l == nil {
		return nil
	}
	var out []teamRow
	for i := range l.work.JumpHosts {
		out = append(out, teamRow{jump: &l.work.JumpHosts[i]})
	}
	for i := range l.work.Hosts {
		out = append(out, teamRow{host: &l.work.Hosts[i]})
	}
	return out
}

func (m *model) teamRow(i int) teamRow {
	l := m.edited()
	if n := len(l.work.JumpHosts); i >= n {
		return teamRow{host: &l.work.Hosts[i-n]}
	}
	return teamRow{jump: &l.work.JumpHosts[i]}
}

func (r teamRow) cells() []string {
	port := func(p int) string {
		if p == 0 {
			return ""
		}
		return strconv.Itoa(p)
	}
	if j := r.jump; j != nil {
		return []string{j.Name, i18n.T("jump host"), j.Address, "", "", "", port(j.Port), strings.Join(j.Domains, ", ")}
	}
	h := r.host
	return []string{h.Name, i18n.T("host"), h.Address, h.Jump, strings.Join(h.Tags, ", "), h.User, port(h.Port), strings.Join(h.Aliases, ", ")}
}

func (r teamRow) style(column int) lipgloss.Style {
	switch {
	case column == 1 && r.jump != nil:
		return accent
	case column == 1:
		return dim
	case column == 3 && r.host != nil && r.host.Jump != "":
		return colourOf(r.host.Jump)
	}
	return base
}

// editTeamList opens the view with a list.
func (m *model) editTeamList(at int) tea.Cmd {
	m.team.edit = m.team.lists[at].source.Name
	m.cursor[tabTeam], m.offset[tabTeam], m.query = 0, 0, ""
	return m.show(tabTeam)
}

// teamCommand runs the keys of the view.
func (m *model) teamCommand(name string) tea.Cmd {
	l := m.edited()
	if l == nil {
		if name == "n" || name == "L" {
			m.askTeamList()
		}
		return nil
	}
	if name == "L" {
		m.openMenu(m.teamListMenu())
		return nil
	}
	if !l.known() {
		m.say(cmp.Or(l.err, i18n.T("The list has not been fetched yet, g shows why.")), true)
		return nil
	}
	i, selected := m.selected()
	switch name {
	case "n":
		m.openMenu(&menu{title: i18n.Tf("New in the team list %s", l.source.Name), help: menuHelp(), items: []menuItem{
			{label: i18n.T("Host"), run: func() tea.Cmd { return m.draftHost(nil, team.Host{}) }},
			{label: i18n.T("Jump host"), run: func() tea.Cmd { return m.draftJump(nil) }},
		}})
	case "e", "enter":
		if !selected {
			return nil
		}
		if j := m.teamRow(i).jump; j != nil {
			return m.draftJump(j)
		}
		h := m.teamRow(i).host
		return m.draftHost(h, *h)
	case "d":
		if !selected {
			return nil
		}
		r := m.teamRow(i)
		var e team.Edit = team.JumpChange{Old: r.jump}
		if r.host != nil {
			e = team.Change{Old: r.host}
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
		m.askPublish(slices.IndexFunc(m.team.lists, func(o teamList) bool { return o.source == l.source }), l.draft())
	case "u":
		m.askDropDraft(l)
	}
	return nil
}

// teamListMenu chooses the list of the view.
func (m *model) teamListMenu() *menu {
	d := &menu{title: i18n.T("Edit which team list?"), help: menuHelp()}
	for i, l := range m.team.lists {
		label := stateMark(l.source.Name == m.edited().source.Name) + l.source.Name
		if n := len(l.edits); n > 0 {
			label += " " + i18n.Tf("(%d not saved)", n)
		}
		d.items = append(d.items, menuItem{label: label, run: func() tea.Cmd { return m.editTeamList(i) }})
	}
	d.items = append(d.items, menuItem{label: noMarker + i18n.T("New or further list"), run: func() tea.Cmd { m.askTeamList(); return nil }})
	return d
}

func (m *model) askDropDraft(l *teamList) {
	if len(l.edits) == 0 {
		return
	}
	last := func() tea.Cmd {
		l.edits = l.edits[:max(0, len(l.edits)-1)] // may be saved by now
		l.redo()
		m.clamp()
		return nil
	}
	all := func() tea.Cmd {
		l.edits = nil
		l.redo()
		m.clamp()
		return nil
	}
	m.openMenu(&menu{title: i18n.T("Undo changes that are not saved?"), help: menuHelp(), items: []menuItem{
		{label: i18n.T("Cancel"), run: func() tea.Cmd { return nil }},
		{label: i18n.Tf("Undo the last one: %s", l.edits[len(l.edits)-1].Title()), run: last},
		{label: i18n.Tf("Undo all %d", len(l.edits)), run: all},
	}})
}

// addEdit puts a change into the draft.
func (m *model) addEdit(e team.Edit) {
	l := m.edited()
	d := l.draft()
	if err := d.Add(e); err != nil {
		m.say(oneLine(err.Error()), true)
		return
	}
	if jumps, hosts := e.Diff(); len(jumps)+len(hosts) == 0 {
		m.say(i18n.T("Nothing has changed."), false)
		return
	}
	l.edits = d.Edits
	l.redo()
	m.clamp()
	m.say(i18n.Tf("%d changes, w saves them.", len(l.edits)), false)
}

// unsaved returns the names of the lists with a draft.
func (m *model) unsaved() []string {
	var out []string
	for _, l := range m.team.lists {
		if len(l.edits) > 0 {
			out = append(out, l.source.Name)
		}
	}
	return out
}

// quit leaves ssc, but not without a word about a draft.
func (m *model) quit() tea.Cmd {
	names := m.unsaved()
	if len(names) == 0 {
		return tea.Quit
	}
	m.openMenu(&menu{title: i18n.Tf("Changes not saved in: %s", strings.Join(names, ", ")), help: menuHelp(), items: []menuItem{
		{label: i18n.T("Back to ssc"), run: func() tea.Cmd { return nil }},
		{label: i18n.T("Quit without saving"), run: func() tea.Cmd { return tea.Quit }},
	}})
	return nil
}

// draftHost asks for a host of the list in the view.
func (m *model) draftHost(old *team.Host, v team.Host) tea.Cmd {
	l := m.edited()
	return m.teamHostForm(*l, l.work, old, v, func(c team.Change) {
		m.addEdit(c)
		m.selectEntry(c.New.Name)
	})
}

// draftJump asks for a jump host.
func (m *model) draftJump(old *team.JumpHost) tea.Cmd {
	l := m.edited()
	f := &form{title: i18n.Tf("New jump host in the team list %s", l.source.Name), info: i18n.T("Logins of everybody who uses the list go through it.")}
	var v team.JumpHost
	port := ""
	if old != nil {
		v = *old
		f.title = i18n.Tf("Edit %s in the team list %s", old.Name, l.source.Name)
		if v.Port != 0 {
			port = strconv.Itoa(v.Port)
		}
	}
	var (
		name    = newInput(i18n.T("Name"), "bastion", v.Name)
		address = newInput(i18n.T("Address"), "bastion.example.com", v.Address)
		portIn  = newInput(i18n.T("Port"), "22", port)
		domains = newInput(i18n.T("Domains behind it"), "example.com", strings.Join(v.Domains, " "))
	)
	domains.note = i18n.T("Everything below these domains goes through the jump host, also hosts that the list does not have.")
	f.fields = []*input{name, address, portIn, domains}
	var change team.JumpChange
	f.read = func() func() (*edit.Plan, error) {
		now := team.JumpHost{Name: strings.TrimSpace(name.value()), Address: strings.TrimSpace(address.value()), Domains: edit.SplitNames(domains.value())}
		for i, d := range now.Domains {
			now.Domains[i] = strings.TrimPrefix(d, "*.")
		}
		var err error
		if now.Name == "" || now.Address == "" {
			err = errors.New(i18n.T("A jump host needs a name and an address."))
		} else if now.Port, err = readPort(portIn.value()); err == nil {
			change = team.JumpChange{Old: old, New: &now}
			d := team.Draft{Base: l.work}
			err = d.Add(change)
		}
		c := change
		return func() (*edit.Plan, error) { return editPreview(c), err }
	}
	f.then = func() {
		m.addEdit(change)
		m.selectEntry(change.New.Name)
	}
	return m.openForm(f)
}

func editPreview(e team.Edit) *edit.Plan {
	return &edit.Plan{Preview: strings.Join(slices.Concat(e.Diff()), "\n")}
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
	rows := m.teamRows()
	for pos, i := range m.visible(tabTeam) {
		if rows[i].name() == name {
			m.cursor[tabTeam] = pos
		}
	}
	m.clamp()
}

// emptyTeamText explains a view without rows.
func (m *model) emptyTeamText() string {
	l := m.edited()
	switch {
	case l == nil:
		return i18n.T("No team list yet, n adds one")
	case l.missing:
		return i18n.T("This list does not exist yet. n adds the first entry, w creates the file.")
	case !l.known():
		return cmp.Or(l.err, i18n.T("The list has not been fetched yet, g shows why."))
	}
	return i18n.T("The list has no hosts.")
}

// draftDetail shows what is not saved yet.
func (m *model) draftDetail(title func(symbol, text string), add func(string)) {
	l := m.edited()
	if len(l.edits) == 0 {
		return
	}
	title(iconFile, i18n.T("Not saved yet"))
	if l.conflict != "" {
		add(bad.Render(sshconfig.Clean(l.conflict)))
		return
	}
	lines := slices.Concat(l.draft().Diff())
	for _, line := range lines[:min(len(lines), maxDraftLines)] {
		add(good.Render(sshconfig.Clean(line)))
	}
	if more := len(lines) - maxDraftLines; more > 0 {
		add(dim.Render(i18n.Tf("%d more", more)))
	}
}
