package tui

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/archive"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

// archived is what the view of the archive knows.
type archived struct {
	path  string // empty without a place for the file
	store *archive.Store
	hosts []archive.Host // of this SSH config
	err   string
}

// openArchive reads the archive. ssc never writes one that it could not read.
func (m *model) openArchive() {
	if m.archive.path == "" {
		return
	}
	key := ""
	if m.tab == tabArchive {
		if i, ok := m.selected(); ok {
			key = m.markKey(tabArchive, i)
		}
	}
	store, err := archive.Open(m.archive.path)
	if err != nil {
		m.archive = archived{path: m.archive.path, err: i18n.Tf("The archive cannot be read: %v", err)}
		return
	}
	m.archive = archived{path: m.archive.path, store: store, hosts: store.Hosts(m.path)}
	m.keepMarks(tabArchive, m.rowsOf(tabArchive))
	m.pruneFilter(tabArchive)
	m.keepOn(tabArchive, key)
}

func (m *model) hasArchive() bool {
	if m.archive.store == nil {
		m.say(cmp.Or(m.archive.err, i18n.T("There is no folder for the archive")), true)
	}
	return m.archive.store != nil
}

// archivedNames are what the import must not suggest.
func (m *model) archivedNames() map[string]bool {
	out := map[string]bool{}
	for _, h := range m.archive.hosts {
		for _, n := range append(h.Names(), h.Address) {
			out[strings.ToLower(n)] = true
		}
	}
	return out
}

// sourceOf names the file that a host comes from. Somebody may have changed the archive by hand.
func sourceOf(h archive.Host) string {
	if len(h.Entries) == 0 {
		return ""
	}
	return baseName(h.Entries[0].File)
}

func archivedCells(h archive.Host) []string {
	return []string{h.Name, h.Address, valueLabel(jumpField, cmp.Or(h.Jump, noJump)), tagText(h.Tags), h.User, sourceOf(h), i18n.DateTime(h.Archived)}
}

func archivedStyle(h archive.Host, column int) lipgloss.Style {
	switch column {
	case 2:
		if h.Jump != "" {
			return draw.ColourOf(sshconfig.FirstHop(h.Jump))
		}
		return draw.Dim
	case 5, 6:
		return draw.Dim
	}
	return draw.Base
}

func (m *model) archiveFields() []field {
	host := func(i int) archive.Host { return m.archive.hosts[i] }
	var all []string
	for _, h := range m.archive.hosts {
		for _, t := range h.Tags {
			if !containsFold(all, t) {
				all = append(all, t)
			}
		}
	}
	slices.SortFunc(all, m.tagOrder())
	return append([]field{
		{jumpField, i18n.T("Jump host"), func(i int) []string { return []string{cmp.Or(host(i).Jump, noJump)} }},
		{"source", i18n.T("Source"), func(i int) []string { return []string{sourceOf(host(i))} }},
	}, tagFields(all, func(i int) []string { return host(i).Tags })...)
}

func (m *model) describeArchived(h archive.Host, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) {
	add(draw.Dim.Render(i18n.Tf("archived %s", i18n.DateTime(h.Archived))))
	title(draw.IconPath, i18n.T("Connection"))
	field(i18n.T("Address"), h.Address, draw.Base)
	field(i18n.T("Path"), valueLabel(jumpField, cmp.Or(h.Jump, noJump)), draw.Jump)
	field(i18n.T("User"), h.User, draw.Base)
	field(i18n.T("Port"), h.Port, draw.Base)
	title(draw.IconTag, i18n.T("Tags"))
	if len(h.Tags) == 0 {
		add(draw.Dim.Render(i18n.T("None")))
	} else {
		parts := make([]string, len(h.Tags))
		for i, t := range h.Tags {
			parts[i] = draw.Tag(t)
		}
		for _, l := range draw.Flow(parts, m.detailInner()) {
			add(l)
		}
	}
	for _, e := range h.Entries {
		title(draw.IconFile, i18n.T("Entry"))
		add(draw.Dim.Render(sshconfig.Clean(e.File)))
		for l := range strings.SplitSeq(e.Text, "\n") {
			p := draw.Config(l)
			add(draw.Render(p, draw.Width(p)))
		}
	}
	if m.editor().NamedByPattern([]string{h.Name}) != nil {
		add("")
		add(draw.Dim.Render(i18n.Tf("A pattern still fits %s, so ssh can connect without its entry.", sshconfig.Clean(h.Name))))
	}
}

// askArchive takes hosts out of the SSH config and into the archive, in one step.
func (m *model) askArchive(rows []int, hidden int) tea.Cmd {
	if !m.hasArchive() {
		return nil
	}
	hosts := m.hostsAt(rows)
	p, taken, skipped, err := m.editor().TakeHosts(m.ctx, hosts)
	var list []archive.Host
	if err == nil {
		for _, t := range taken {
			list = append(list, m.toArchive(t))
		}
	}
	if len(list) > 0 {
		var c edit.FileChange
		if c, err = m.archiveChange(func(s *archive.Store) ([]byte, error) { return s.With(list) }); err == nil {
			p.Changes = slices.Insert(p.Changes, 0, c) // first, so that nothing can get lost
		}
	}
	title := i18n.Count(len(list), "Archive %d host?", "Archive %d hosts?", len(list))
	if len(list) == 1 {
		title = i18n.Tf("Archive %s?", list[0].Name)
	}
	cmd := m.confirmMany(title, i18n.T("Archive this"), p, skipped, hidden, err, func() string {
		if err := m.dropTags(list); err != nil {
			return i18n.Tf("The tags could not be saved: %v", err)
		}
		m.steps.title = i18n.Count(len(list), "%d host archived", "%d hosts archived", len(list))
		return i18n.Count(len(list), "%d host archived, R shows it", "%d hosts archived, R shows them", len(list))
	})
	if m.menu != nil && err == nil && len(list) > 0 {
		m.addNotes(m.archiveNotes(taken))
	}
	return cmd
}

// archiveChange plans a change of the archive on top of what another window may have saved.
func (m *model) archiveChange(change func(*archive.Store) ([]byte, error)) (edit.FileChange, error) {
	now, err := archive.Open(m.archive.path)
	if err != nil {
		return edit.FileChange{}, err
	}
	after, err := change(now)
	if err != nil {
		return edit.FileChange{}, err
	}
	before, exists := now.Content()
	return edit.DataChange(now.Path(), before, exists, after), nil
}

func (m *model) toArchive(t edit.Taken) archive.Host {
	h, s := t.Host, t.Settings
	out := archive.Host{
		Name: h.Name, Aliases: h.Aliases, Archived: m.now().UTC().Truncate(time.Second), Config: archive.Key(m.path),
		Address: s.HostName, User: s.User, Port: s.Port,
	}
	if s.ProxyJump != noJump {
		out.Jump = s.ProxyJump
	}
	if m.tags != nil {
		out.Tags = m.tags.Get(h.Names())
	}
	for _, p := range t.Parts {
		out.Entries = append(out.Entries, archive.Entry{File: p.File, Text: p.Text, Before: p.Before, After: p.After})
	}
	return out
}

func (m *model) dropTags(list []archive.Host) error {
	var gone []tags.Entry
	for _, h := range list {
		if len(h.Tags) > 0 {
			gone = append(gone, tags.Entry{Names: h.Names()})
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return m.tags.SetAll(gone)
}

// archiveNotes says what still knows the hosts after they are gone.
func (m *model) archiveNotes(taken []edit.Taken) []string {
	var tunnels, names, out []string
	for _, t := range taken {
		names = append(names, m.editor().NamedByPattern([]string{t.Host.Name})...)
		for i, h := range m.survey.Hosts {
			if s := m.survey.Settings[i]; h.Name != t.Host.Name && len(s.Forwards) > 0 && s.Err == nil && m.whereabouts(s) == m.whereabouts(t.Settings) {
				tunnels = append(tunnels, h.Name)
			}
		}
	}
	add := func(text string) { out = append(out, draw.WrapWords(sshconfig.Clean(text), menuWidth)...) }
	if len(tunnels) > 0 {
		add(i18n.Tf("Tunnels to the same machine stay: %s", strings.Join(tunnels, ", ")))
	}
	if len(names) > 0 {
		add(i18n.Tf("A pattern still fits, so ssh can connect without an entry: %s", strings.Join(names, ", ")))
	}
	return out
}

// archiveCommand runs the keys that change the archive.
func (m *model) archiveCommand(name string, rows []int, hidden int) tea.Cmd {
	list := make([]archive.Host, 0, len(rows))
	for _, i := range rows {
		list = append(list, m.archive.hosts[i])
	}
	switch name {
	case "enter":
		return m.askReturn(list, hidden, "")
	case "D":
		m.askForget(list, hidden)
	}
	return nil
}

// askReturn brings hosts back to the SSH config. rename is for a single one whose name is
// taken now.
func (m *model) askReturn(list []archive.Host, hidden int, rename string) tea.Cmd {
	back := make([]edit.Return, len(list))
	for i, h := range list {
		back[i] = edit.Return{Names: h.Names(), Settings: sshconfig.Settings{HostName: h.Address, User: h.User, Port: h.Port, ProxyJump: h.Jump}}
		for _, e := range h.Entries {
			back[i].Parts = append(back[i].Parts, edit.Part{File: e.File, Text: e.Text, Before: e.Before, After: e.After})
		}
	}
	back[0].Rename = rename
	p, notes, skipped, err := m.editor().ReturnHosts(m.ctx, back)
	if errors.Is(err, edit.ErrNoInclude) {
		m.prompt = nil // the question for a new name
		return m.askSetup()
	}
	if len(list) == 1 && (rename != "" && err != nil || err == nil && len(skipped) > 0) {
		m.askNewName(list, hidden, rename, err)
		return nil
	}
	list = slices.DeleteFunc(slices.Clone(list), func(h archive.Host) bool {
		return slices.ContainsFunc(skipped, func(s edit.Skipped) bool { return s.Name == h.Name })
	})
	if err == nil && len(list) > 0 {
		var c edit.FileChange
		if c, err = m.archiveChange(func(s *archive.Store) ([]byte, error) { return s.Without(list) }); err == nil {
			p.Changes = append(p.Changes, c) // last, so that nothing can get lost
		}
	}
	m.prompt = nil
	title := i18n.Count(len(list), "Bring %d host back?", "Bring %d hosts back?", len(list))
	if len(list) == 1 {
		title = i18n.Tf("Bring %s back?", cmp.Or(rename, list[0].Name))
	}
	cmd := m.confirmMany(title, i18n.T("Bring back"), p, skipped, hidden, err, func() string {
		var set []tags.Entry
		for _, h := range list {
			if len(h.Tags) > 0 {
				set = append(set, tags.Entry{Names: m.namesNow(append([]string{cmp.Or(rename, h.Name)}, h.Aliases...)), Tags: h.Tags})
			}
		}
		if m.tags != nil && len(set) > 0 {
			if err := m.tags.SetAll(set); err != nil {
				return i18n.Tf("The tags could not be saved: %v", err)
			}
		}
		if rename != "" {
			m.moveConnections(list[0].Names(), rename)
		}
		if len(list) == 1 {
			m.reveal(cmp.Or(rename, list[0].Name))
		}
		return i18n.Count(len(list), "%d host is back in the SSH config", "%d hosts are back in the SSH config", len(list))
	})
	if m.menu != nil && err == nil {
		var lines []string
		for _, n := range notes {
			lines = append(lines, draw.WrapWords(sshconfig.Clean(oneLine(n)), menuWidth)...)
		}
		m.addNotes(lines)
	}
	return cmd
}

// namesNow returns the names of a host that has come back. An alias can be taken by now.
func (m *model) namesNow(names []string) []string {
	for _, h := range m.survey.Hosts {
		if containsFold(h.Names(), names[0]) {
			return h.Names()
		}
	}
	return names[:1]
}

func (m *model) askNewName(list []archive.Host, hidden int, tried string, err error) {
	back := m.menu
	if m.prompt != nil {
		back = m.prompt.back
	}
	m.prompt = newPrompt(i18n.Tf("Another host is called %s now. New name:", list[0].Name), tried, nil, func(name string) tea.Cmd {
		if name = strings.TrimSpace(name); name == "" {
			m.prompt.err = i18n.T("The name is missing.")
			return nil
		}
		return m.askReturn(list, hidden, name)
	})
	m.prompt.enter, m.prompt.back = i18n.T("continue"), back
	switch {
	case err != nil:
		m.prompt.err = oneLine(err.Error())
	case tried != "":
		m.prompt.err = edit.ErrTaken.Error()
	}
}

// askForget deletes hosts from the archive for good.
func (m *model) askForget(list []archive.Host, hidden int) {
	title := i18n.Count(len(list), "Delete %d host for good?", "Delete %d hosts for good?", len(list))
	if len(list) == 1 {
		title = i18n.Tf("Delete %s for good?", list[0].Name)
	}
	yes := i18n.T("Delete")
	d := &menu{title: title, dialog: true, items: []menuItem{
		cancelItem(),
		{label: yes, enter: yes, run: func() tea.Cmd {
			var err error
			changes := watching(m.archive.path, func() {
				err = m.writing.do(func() error { return m.archive.store.Remove(list) })
			})
			if err != nil {
				m.say(oneLine(err.Error()), true)
				return nil
			}
			m.openArchive()
			m.clamp()
			m.sayDone(i18n.Count(len(list), "%d host deleted", "%d hosts deleted", len(list)), changes)
			return nil
		}},
		{heading: true},
		{label: i18n.T("The archive is the only place that still has the entry."), heading: true},
	}}
	if hidden > 0 {
		d.items = append(d.items, menuItem{label: stayText(hidden), heading: true})
	}
	d.items = append(d.items, menuItem{heading: true})
	for _, h := range list {
		for _, e := range h.Entries {
			for l := range strings.SplitSeq(e.Text, "\n") {
				d.items = append(d.items, menuItem{pieces: append([]draw.Piece{{Text: draw.ConfigIndent}}, draw.Config(l)...), heading: true})
			}
		}
	}
	m.openMenu(d)
}
