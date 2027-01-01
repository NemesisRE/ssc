package tui

import (
	"cmp"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/inventory"
	"github.com/NemesisRE/ssc/internal/sshconfig"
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
	default:
		return sshconfig.Clean(t)
	}
}

func (m *model) targetList() int {
	return slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == m.exportTarget })
}

// latest is the newest state of a list, even if it is not in use yet.
func (l sharedList) latest() hostlist.List {
	switch {
	case l.missing:
		return hostlist.List{}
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
		d.items = append(d.items, choice(name == m.target(), label, func() tea.Cmd {
			return m.pickFor(true, name)
		}))
	}
	add(fileTarget, i18n.T("a file, for example for a jump host"))
	for _, l := range m.lists.all {
		if l.known() { // otherwise nobody knows what it lacks
			add(l.source.Name, i18n.Tf("list %s", l.source.Name))
		}
	}
	if len(d.items) > 1 {
		m.openMenu(d)
	}
}

// export opens the view for the export and asks what it is for. The same key again takes
// back both, or only the question if the view was open before.
func (m *model) export() tea.Cmd {
	there := m.tab == tabExport
	var cmd tea.Cmd
	if !there {
		cmd = m.show(tabExport)
	}
	m.askTarget()
	switch {
	case m.menu == nil && there: // there is only one target
		return m.visit(tabExport)
	case m.menu != nil && !there:
		m.menu.leave = func() tea.Cmd {
			m.menu = nil
			return m.visit(tabExport)
		}
	}
	return cmd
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
func (m *model) importKnown(target string) (have map[string]bool, own []importRow) {
	have = map[string]bool{}
	add := func(names ...string) {
		for _, n := range names {
			have[strings.ToLower(n)] = true
		}
	}
	if target == "" {
		for i, h := range m.survey.Hosts {
			add(m.survey.Settings[i].HostName)
			add(h.Names()...)
		}
		for _, b := range m.survey.Bastions {
			add(append(b.Names(), b.Settings.HostName)...)
		}
		return have, nil
	}
	list, file := m.targetHosts(target), target == fileTarget
	for _, h := range list.Hosts {
		add(h.Name, h.Address)
		add(h.Aliases...)
	}
	for _, j := range list.JumpHosts {
		add(j.Name, j.Address)
	}
	for _, t := range list.Tunnels {
		add(t.Name)
	}
	for _, b := range m.survey.Bastions { // they come along with their hosts
		add(append(b.Names(), b.Settings.HostName)...)
	}
	for i, h := range m.survey.Hosts {
		if m.survey.Settings[i].Err != nil {
			continue
		}
		if shared := m.listTunnel(i); shared != nil || filepath.Base(h.File) == edit.TunnelFile {
			t, to, fromList, err := m.sharedTunnel(i)
			source := i18n.Tf("your tunnel to %s", t.Host)
			if shared != nil {
				_, of := m.listWith(shared.Name)
				t.LocalPort, source = of.LocalPort, i18n.Tf("list %s", m.lists.combined.TunnelFrom[strings.ToLower(t.Name)])
			}
			if err == nil && !have[strings.ToLower(t.Name)] && (shared == nil || file) {
				add(t.Name)
				own = append(own, importRow{
					Address: t.Name, Sources: []string{source},
					own: &to, tunnel: &t, fromList: fromList, settings: m.survey.Settings[i],
				})
			}
			continue
		}
		var err error
		source := i18n.T("your SSH config")
		t, fromList := m.listHost(i)
		switch fromList = fromList && sshconfig.IsListFile(h.File); {
		case !fromList:
			t, err = m.shared(i)
		case !file:
			continue // from one list into another is not for ssc to decide
		default:
			source = i18n.Tf("list %s", m.lists.combined.From[strings.ToLower(t.Name)])
		}
		if err != nil || have[strings.ToLower(t.Name)] || t.Address != "" && have[strings.ToLower(t.Address)] {
			continue
		}
		s := m.survey.Settings[i]
		add(t.Name, s.HostName)
		own = append(own, importRow{
			Address: t.Name, Sources: []string{source},
			own: &t, fromList: fromList, settings: s,
		})
	}
	return have, own
}

// rank puts hosts with a full name before bare addresses, and own ones first,
// with their tunnels.
func rank(r importRow) int {
	switch {
	case r.archived: // the user has taken it out
		return 4
	case r.tunnel != nil:
		return 1
	case r.own != nil:
		return 0
	case r.IsIP():
		return 3
	}
	return 2
}

// targetHosts is what a target has already.
func (m *model) targetHosts(target string) hostlist.List {
	if target == newTarget {
		return hostlist.List{}.Near(m.wizard.found.Files)
	}
	if at := m.targetList(); at >= 0 {
		return m.lists.all[at].latest()
	}
	return hostlist.List{}
}

// chosen describes the selected hosts with the jump hosts that the target lacks.
// notes are the hosts that had to be left out. others reports whether a host has
// a user that is not the local one. Such a user can be personal, so it only goes
// along if users says so.
func (m *model) chosen(rows []importRow, target string, users bool) (add hostlist.Additions, notes []string, others bool) {
	list := m.targetHosts(target)
	leave := func(err error) { notes = append(notes, "× "+oneLine(err.Error())) }
	tunnels := func(r importRow) int { return map[bool]int{true: 1}[r.tunnel != nil] }
	rows = slices.SortedStableFunc(slices.Values(rows), func(a, b importRow) int { return cmp.Compare(tunnels(a), tunnels(b)) })
	for _, r := range rows { // tunnels last, whose hosts may be there by then
		if !r.picked {
			continue
		}
		if r.tunnel != nil {
			add.Tunnels = append(add.Tunnels, *r.tunnel)
			if list.Reaches(r.tunnel.Host) || hostlist.List(add).Reaches(r.tunnel.Host) {
				continue
			}
		}
		h := hostlist.Host{Name: r.Address, User: otherUser(r.settings)}
		if r.own != nil {
			h = *r.own
		} else if err := setRoute(&h, r.settings); err != nil {
			leave(err)
			continue
		}
		if h.Jump == "" && list.Covers(h) {
			h.Jump = hostlist.NoJump // otherwise the list would send it through a jump host
		}
		if h.User != "" && !r.fromList {
			if others = true; !users {
				h.User = ""
			}
		}
		if wrong := h.Check(); len(wrong) > 0 {
			leave(wrong[0])
			continue
		}
		if h.Jump != "" && !list.HasJump(h.Jump) && !hostlist.List(add).HasJump(h.Jump) {
			j, err := m.jumpFor(h.Jump)
			if err != nil {
				leave(err)
				continue
			}
			add.JumpHosts = append(add.JumpHosts, *j)
		}
		add.Hosts = append(add.Hosts, h)
	}
	add.Tunnels = slices.DeleteFunc(add.Tunnels, func(t hostlist.Tunnel) bool { return !list.Reaches(t.Host) && !hostlist.List(add).Reaches(t.Host) })
	if len(notes) > 0 {
		notes = append([]string{"", i18n.T("Left out:")}, notes...)
	}
	return add, notes, others
}

// publishImport writes the selected hosts to the target, after a yes.
func (m *model) publishImport(users bool) {
	add, notes, others := m.chosen(m.imports.rows, m.target(), users)
	if len(add.Hosts)+len(add.Tunnels) == 0 {
		m.say(strings.TrimPrefix(notes[2], "× "), true)
		return
	}
	if n := m.pickedUnchecked(); n > 0 {
		notes = append(notes, "", i18n.Tf("%d of them did not answer or were not checked.", n))
	}
	if m.target() == fileTarget {
		m.askExport(hostlist.List(add), notes)
	} else {
		m.askPublish(m.targetList(), add, notes...)
	}
	if !others {
		return
	}
	end := slices.IndexFunc(m.menu.items, func(i menuItem) bool { return i.heading })
	m.menu.items = slices.Insert(m.menu.items, end, toggle(users, i18n.T("Write users as well, if they differ from the local one"), func() tea.Cmd {
		m.publishImport(!users)
		m.menu.cursor = end // so that the same key switches back
		return nil
	}))
}

// askExport shows what goes into the file.
func (m *model) askExport(l hostlist.List, notes []string) {
	entries := len(l.Hosts) + len(l.Tunnels)
	d := &menu{title: i18n.Count(entries, "Write %d entry to a file?", "Write %d entries to a file?", entries), dialog: true, items: []menuItem{
		cancelItem(),
		{label: i18n.T("Choose the file"), run: func() tea.Cmd {
			m.askExportPath(l)
			return nil
		}},
		{heading: true},
	}}
	for _, line := range slices.Concat(l.Diff(hostlist.List{}).All(), notes) {
		d.items = append(d.items, menuItem{label: "  " + line, heading: true})
	}
	m.openMenu(d)
}

func (m *model) askExportPath(l hostlist.List) {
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
		entries := len(l.Hosts) + len(l.Tunnels)
		said := i18n.Count(entries, "%d entry written to %s", "%d entries written to %s", entries, typed)
		if len(l.JumpHosts) > 0 {
			said += ". " + i18n.Tf("To copy it: %s", "scp "+typed+" "+l.JumpHosts[0].Name+":")
		}
		m.say(said, false)
		return nil
	})
}
