package tui

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/inventory"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/team"
)

// The import shows what the user's config lacks. The export fills a list or a file.
// It shows what the list lacks, or everything for a file: hosts of the user's own
// config, and those that the import finds as well.

// fileTarget stands for a file. No list can have this name.
const fileTarget = "\x00file"

// target is where the selected hosts go: "" for the own config, the name of a list,
// or fileTarget.
func (m *model) target() string {
	switch {
	case !m.exporting:
		return ""
	case m.exportTarget == newTarget && m.wizard != nil:
		return newTarget
	case m.targetList() < 0:
		return fileTarget
	}
	return m.exportTarget
}

// pickFor shows the hosts for a target. Each one keeps what was selected for it.
func (m *model) pickFor(exporting bool, target string) tea.Cmd {
	before := m.target()
	if m.imports.done {
		if m.kept == nil {
			m.kept = map[string]imports{}
		}
		m.kept[before] = m.imports
	}
	m.exporting, m.exportTarget = exporting, target
	if now := m.target(); now != before {
		scanning := m.imports.scanning // imported starts the next one
		m.imports = m.kept[now]
		m.imports.scanning = scanning
		m.clamp()
	} else if m.imports.done {
		return nil
	}
	return m.scanImports(m.imports.done)
}

// targetName is the target of the export for people.
func (m *model) targetName() string {
	switch t := m.target(); t {
	case fileTarget:
		return i18n.T("file")
	case newTarget:
		return i18n.T("new list")
	default:
		return sshconfig.Clean(t)
	}
}

func (m *model) targetList() int {
	return slices.IndexFunc(m.team.lists, func(l teamList) bool { return l.source.Name == m.exportTarget })
}

// latest is the newest state of a list, even if it is not in use yet.
func (l teamList) latest() team.List {
	switch {
	case l.missing:
		return team.List{}
	case l.next != nil:
		return *l.next
	}
	return l.used
}

// askTarget asks where the selected hosts go, if there is a choice.
func (m *model) askTarget() {
	d := &menu{title: i18n.T("Export to")}
	add := func(name, label string) {
		if name == m.target() {
			d.cursor = len(d.items)
		}
		d.items = append(d.items, menuItem{label: stateMark(name == m.target()) + label, run: func() tea.Cmd {
			return m.pickFor(true, name)
		}})
	}
	if m.target() == newTarget {
		add(newTarget, i18n.T("the new list"))
	}
	add(fileTarget, i18n.T("a file, for example for a jump host"))
	for _, l := range m.team.lists {
		if l.known() { // otherwise nobody knows what it lacks
			add(l.source.Name, i18n.Tf("list %s", l.source.Name))
		}
	}
	if len(d.items) > 1 {
		m.openMenu(d)
	}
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
	if m.target() == "" {
		for i, h := range m.survey.Hosts {
			add(m.survey.Settings[i].HostName)
			add(h.Names()...)
		}
		for _, b := range m.survey.Bastions {
			add(b.Name, b.Settings.HostName)
		}
		return have, nil
	}
	list, file := m.targetHosts(), m.target() == fileTarget
	for _, h := range list.Hosts {
		add(h.Name, h.Address)
		add(h.Aliases...)
	}
	for _, j := range list.JumpHosts {
		add(j.Name, j.Address)
	}
	for _, b := range m.survey.Bastions { // they come along with their hosts
		add(b.Name, b.Settings.HostName)
	}
	for i, h := range m.survey.Hosts {
		if filepath.Base(h.File) == edit.TunnelFile || m.survey.Settings[i].Err != nil {
			continue
		}
		var err error
		source := i18n.T("your SSH config")
		t, ofTeam := m.teamHost(i)
		switch ofTeam = ofTeam && sshconfig.IsListFile(h.File); {
		case !ofTeam:
			t, err = m.shared(i)
		case !file:
			continue // from one list into another is not for ssc to decide
		default:
			source = i18n.Tf("list %s", m.team.combined.From[strings.ToLower(t.Name)])
		}
		if err != nil || have[strings.ToLower(t.Name)] || t.Address != "" && have[strings.ToLower(t.Address)] {
			continue
		}
		s := m.survey.Settings[i]
		add(t.Name, s.HostName)
		own = append(own, importRow{
			Address: t.Name, Sources: []string{source},
			own: &t, ofTeam: ofTeam, settings: s,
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

// targetHosts is what the target has already.
func (m *model) targetHosts() team.List {
	if m.target() == newTarget {
		return team.List{}.Near(m.wizard.found.Files)
	}
	if at := m.targetList(); at >= 0 {
		return m.team.lists[at].latest()
	}
	return team.List{}
}

// chosen describes the selected hosts with the jump hosts that the target lacks.
// notes are the hosts that had to be left out. others reports whether a host has
// a user that is not the local one. Such a user can be personal, so it only goes
// along if users says so.
func (m *model) chosen(users bool) (add team.Additions, notes []string, others bool) {
	list := m.targetHosts()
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
		if h.User != "" && !r.ofTeam {
			if others = true; !users {
				h.User = ""
			}
		}
		if wrong := h.Check(); len(wrong) > 0 {
			leave(wrong[0])
			continue
		}
		if h.Jump != "" && !list.HasJump(h.Jump) && !team.List(add).HasJump(h.Jump) {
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
	return add, notes, others
}

// publishImport writes the selected hosts to the target, after a yes.
func (m *model) publishImport(users bool) {
	add, notes, others := m.chosen(users)
	if len(add.Hosts) == 0 {
		m.say(strings.TrimPrefix(notes[2], "× "), true)
		return
	}
	if n := m.pickedUnchecked(); n > 0 {
		notes = append(notes, "", i18n.Tf("%d of them did not answer or were not checked.", n))
	}
	if m.target() == fileTarget {
		m.askExport(team.List(add), notes)
	} else {
		m.askPublish(m.targetList(), add, notes...)
	}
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

// askExport shows what goes into the file.
func (m *model) askExport(l team.List, notes []string) {
	d := &menu{title: i18n.Tf("Write %d hosts to a file?", len(l.Hosts)), dialog: true, items: []menuItem{
		cancelItem(),
		{label: i18n.T("Choose the file"), run: func() tea.Cmd {
			m.askExportPath(l)
			return nil
		}},
		{heading: true},
	}}
	jumps, hosts := l.Diff(team.List{})
	for _, line := range slices.Concat(jumps, hosts, notes) {
		d.items = append(d.items, menuItem{label: "  " + line, heading: true})
	}
	m.openMenu(d)
}

func (m *model) askExportPath(l team.List) {
	m.prompt = newPrompt(i18n.T("Write to this file:"), "~/ssc-hosts.yaml", nil, func(typed string) tea.Cmd {
		typed = strings.TrimSpace(typed)
		path, err := filepath.Abs(inventory.Expand(typed))
		switch rel, other := filepath.Rel(filepath.Dir(m.path), path); {
		case typed == "":
			err = errors.New(i18n.T("The name of a file is missing."))
		case err == nil && other == nil && filepath.IsLocal(rel):
			// An Include such as config.d/* would read it on this computer.
			err = errors.New(i18n.T("Please choose a place outside the folder of your SSH config."))
		}
		if err == nil {
			err = l.Export(path)
		}
		if err != nil {
			m.prompt.err = oneLine(err.Error())
			return nil
		}
		m.prompt = nil
		said := i18n.Tf("%d hosts written to %s", len(l.Hosts), typed)
		if len(l.JumpHosts) > 0 {
			said += ". " + i18n.Tf("To copy it: %s", "scp "+typed+" "+l.JumpHosts[0].Name+":")
		}
		m.say(said, false)
		return nil
	})
}
