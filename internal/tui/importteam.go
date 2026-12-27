package tui

import (
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/team"
)

// The import tab can also fill a team list. It then shows what the list lacks,
// including hosts of the user's own config.

// target is the team list that the import tab fills, or "" for the own config.
func (m *model) target() string {
	if m.targetList() < 0 {
		return ""
	}
	return m.importTarget
}

func (m *model) targetList() int {
	return slices.IndexFunc(m.team.lists, func(l teamList) bool { return l.source.Name == m.importTarget })
}

// latest is the newest state of a list, even if it is not in use yet.
func (l teamList) latest() team.List {
	if l.next != nil {
		return *l.next
	}
	return l.used
}

// askTarget asks where the hosts of the import tab go.
func (m *model) askTarget() {
	if len(m.team.lists) == 0 {
		m.say(i18n.T("There is no team list yet, g adds one."), false)
		return
	}
	d := &menu{title: i18n.T("Import into"), help: menuHelp()}
	add := func(name, label string) {
		d.items = append(d.items, menuItem{label: stateMark(name == m.target()) + label, run: func() tea.Cmd {
			if name == m.target() {
				return nil
			}
			m.importTarget = name
			m.imports.rows = nil
			return m.scanImports(false)
		}})
	}
	add("", i18n.T("your SSH config"))
	for _, l := range m.team.lists {
		if l.next == nil && l.since.IsZero() {
			continue // never fetched, so nobody knows what it lacks
		}
		add(l.source.Name, i18n.Tf("team list %s", l.source.Name))
	}
	m.openMenu(d)
}

// rescanImports brings the tab up to date after a change of a list.
func (m *model) rescanImports() tea.Cmd {
	if !m.imports.done || m.target() == "" {
		return nil
	}
	return m.scanImports(true)
}

// importKnown returns the names that the target has already, in lower case, and
// the hosts of the user's config that it lacks.
func (m *model) importKnown() (have map[string]bool, own []importRow) {
	have = map[string]bool{}
	add := func(names ...string) {
		for _, n := range names {
			have[strings.ToLower(n)] = true
		}
	}
	at := m.targetList()
	if at < 0 {
		for i, h := range m.survey.Hosts {
			add(m.survey.Settings[i].HostName)
			add(h.Names()...)
		}
		for _, b := range m.survey.Bastions {
			add(b.Name, b.Settings.HostName)
		}
		return have, nil
	}
	list := m.team.lists[at].latest()
	for _, h := range list.Hosts {
		add(h.Name, h.Address)
	}
	for _, j := range list.JumpHosts {
		add(j.Name, j.Address)
	}
	for _, b := range m.survey.Bastions { // they come along with their hosts
		add(b.Name, b.Settings.HostName)
	}
	for i, h := range m.survey.Hosts {
		file := filepath.Base(h.File)
		if file == sshconfig.TeamFile || file == edit.TunnelFile || m.survey.Settings[i].Err != nil {
			continue
		}
		t, err := m.shared(i)
		if err != nil || have[strings.ToLower(t.Name)] || t.Address != "" && have[strings.ToLower(t.Address)] {
			continue
		}
		s := m.survey.Settings[i]
		add(t.Name, s.HostName)
		own = append(own, importRow{
			Address: t.Name, Sources: []string{i18n.T("your SSH config")},
			own: &t, settings: s,
		})
	}
	return have, own
}

// rank puts hosts with a full name before bare addresses, and own ones first.
func rank(r importRow) int {
	switch {
	case r.own != nil:
		return 0
	case r.IsIP():
		return 2
	}
	return 1
}

// publishImport writes the selected hosts to the team list, after a yes. Users
// can be personal, so they only go along if the person switches that on.
func (m *model) publishImport(users bool) {
	at := m.targetList()
	list := m.team.lists[at].latest()
	var add team.Additions
	var notes []string
	others := false // a host has a user that could go along
	leave := func(err error) { notes = append(notes, "× "+oneLine(err.Error())) }
	for _, r := range m.imports.rows {
		if !r.picked {
			continue
		}
		h := team.Host{Name: r.Address, User: otherUser(r.settings)}
		if r.own != nil {
			h = *r.own
		} else if err := setRoute(&h, r.settings); err != nil {
			leave(err)
			continue
		}
		others = others || h.User != ""
		if !users {
			h.User = ""
		}
		if wrong := h.Check(); len(wrong) > 0 {
			leave(wrong[0])
			continue
		}
		if h.Jump != "" && !hasJump(list, h.Jump) && !hasJump(team.List(add), h.Jump) {
			j, err := m.jumpFor(h.Jump)
			if err != nil {
				leave(err)
				continue
			}
			add.JumpHosts = append(add.JumpHosts, *j)
		}
		add.Hosts = append(add.Hosts, h)
	}
	if len(notes) > 0 {
		notes = append([]string{"", i18n.T("Left out:")}, notes...)
	}
	if len(add.Hosts) == 0 {
		m.say(strings.TrimPrefix(notes[2], "× "), true)
		return
	}
	m.askPublish(at, add, notes...)
	if !others {
		return
	}
	end := slices.IndexFunc(m.menu.items, func(i menuItem) bool { return i.heading })
	m.menu.items = slices.Insert(m.menu.items, end, menuItem{
		label: stateMark(users) + i18n.T("Write users as well, if they differ from the local one"),
		run: func() tea.Cmd {
			m.publishImport(!users)
			m.menu.cursor = end // so that the same key switches back
			return nil
		},
	})
}
