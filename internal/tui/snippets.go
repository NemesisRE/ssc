package tui

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/snippets"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// The view for snippets shows the user's own ones and those of the shared lists, but only
// from the versions of the lists that the user has taken over.

// snippetState is what the interface knows of the snippets.
type snippetState struct {
	path  string // empty without a place for the file
	store *snippets.Store
	err   string
	last  string // name of the one that was run or chosen last
}

// snippetRow is a snippet with its origin.
type snippetRow struct {
	hostlist.Snippet
	list string // name of the shared list, empty for an own one
}

func (r snippetRow) source() string {
	if r.list == "" {
		return i18n.T("local")
	}
	return i18n.Tf("list %s", r.list)
}

// openSnippets reads the user's own snippets. ssc never writes a file that it could not read.
func (m *model) openSnippets() {
	if m.snippets.path == "" {
		return
	}
	store, err := snippets.Open(m.snippets.path)
	if m.snippets.store, m.snippets.err = store, ""; err != nil {
		m.snippets.store, m.snippets.err = nil, i18n.Tf("The snippets cannot be read: %v", oneLine(err.Error()))
	}
}

func (m *model) hasSnippets() bool {
	if m.snippets.store == nil {
		m.say(cmp.Or(m.snippets.err, i18n.T("There is no folder for the snippets")), true)
	}
	return m.snippets.store != nil
}

func (m *model) snippetRows() []snippetRow {
	var out []snippetRow
	if m.snippets.store != nil {
		for _, s := range m.snippets.store.All() {
			out = append(out, snippetRow{Snippet: s})
		}
	}
	for _, l := range m.lists.all {
		for _, s := range l.used.Snippets {
			out = append(out, snippetRow{s, l.source.Name})
		}
	}
	slices.SortStableFunc(out, func(a, b snippetRow) int { return natural.Compare(a.Name, b.Name) })
	return out
}

func (m *model) selectedSnippet() (snippetRow, bool) {
	i, ok := m.selected()
	if !ok || m.tab != tabSnippets {
		return snippetRow{}, false
	}
	return m.snippetRows()[i], true
}

// commandText is a command in one line, for a column.
func commandText(command string) string {
	var text strings.Builder
	for _, p := range commandPieces(command) {
		text.WriteString(p.Text)
	}
	return text.String()
}

// commandPieces are the same text in colours.
func commandPieces(command string) []draw.Piece {
	return draw.ShellRunes([]rune(strings.TrimSpace(command)))
}

func (r snippetRow) cells() []string {
	return []string{r.Name, r.Description, commandText(r.Command), r.source()}
}

// cellCommand returns the command behind a cell, which has colours of its own.
func (m *model) cellCommand(row, column int) (command string, ok bool) {
	switch {
	case m.tab == tabSnippets && column == 2:
		return m.snippetRows()[row].Command, true
	case m.tab == tabList && column == 2 && m.listRow(row).snippet != nil:
		return m.listRow(row).snippet.Command, true
	}
	return "", false
}

// commandCell shows a command in a row of the list.
func (m *model) commandCell(command string, room int, row lipgloss.Style) string {
	pieces := commandPieces(command)
	for i := range pieces {
		if row.GetBackground() != (lipgloss.NoColor{}) { // the row with the cursor
			pieces[i].Style = draw.OnCursor(pieces[i].Style)
		}
	}
	if draw.Width(pieces) > room {
		pieces = append(draw.Cut(pieces, max(0, room-1)), draw.Piece{Text: "…", Style: row})
	}
	return draw.Render(pieces, room) + row.Render(strings.Repeat(" ", max(0, room-draw.Width(pieces))+columnGap))
}

func (m *model) namesOf(rows []int) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = m.survey.Hosts[row].Name
	}
	return out
}

func (m *model) describeSnippet(r snippetRow, title func(symbol, s string), add func(string)) {
	add(draw.Base.Render(sshconfig.Clean(cmp.Or(r.Description, noValue))))
	title(draw.IconCommand, i18n.T("Command"))
	m.addCommand(r.Command, add)
	title(draw.IconCommand, i18n.T("Shell"))
	add(draw.Base.Render(shellText(r.Interactive)))
	title(draw.IconFile, i18n.T("Source"))
	if r.list == "" {
		add(draw.Dim.Render(sshconfig.Clean(m.snippets.path)))
	} else {
		add(draw.Dim.Render(i18n.Tf("from the list %s", sshconfig.Clean(r.list))))
	}
}

func shellText(interactive bool) string {
	if interactive {
		return i18n.T("interactive, reads .bashrc")
	}
	return i18n.T("as with ssh")
}

func (m *model) addCommand(command string, add func(string)) {
	for _, l := range draw.Code(strings.TrimRight(command, "\n"), m.detailInner()) {
		add(draw.Render(l, draw.Width(l)))
	}
}

// changeItems are the lines of a change for a question, commands in colours and complete.
func (m *model) changeItems(lines []string) []menuItem {
	var out []menuItem
	for _, l := range draw.Lines(lines, draw.Dim, m.dialogWidth()) {
		out = append(out, menuItem{pieces: append([]draw.Piece{{Text: draw.ConfigIndent}}, l...), heading: true})
	}
	return out
}

// dialogWidth is the room for a long line in a question, after its indent.
func (m *model) dialogWidth() int { return max(12, min(formWidth, m.width-6)-len(draw.ConfigIndent)) }

// snippetCommand runs the keys of the view.
func (m *model) snippetCommand(name string) tea.Cmd {
	if name == "n" {
		return m.newSnippet()
	}
	r, ok := m.selectedSnippet()
	if !ok {
		return nil
	}
	at := slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == r.list })
	switch old := r.Snippet; name {
	case "e":
		if at >= 0 {
			l := m.lists.all[at]
			return m.listSnippetForm(l, l.used, &old, old, func(c hostlist.SnippetChange) { m.askPublish(at, c) })
		}
		return m.ownSnippetForm(&old)
	case "D":
		if at >= 0 {
			m.askPublish(at, hostlist.SnippetChange{Old: &old})
			return nil
		}
		m.askDeleteSnippet(old)
	case "L":
		if at >= 0 {
			return m.snippetCommand("e")
		}
		return m.askList(old.Name, func(at int) tea.Cmd {
			l := m.lists.all[at]
			return m.listSnippetForm(l, l.used, nil, old, func(c hostlist.SnippetChange) { m.askPublish(at, c) })
		})
	}
	return nil
}

func (m *model) newSnippet() tea.Cmd {
	if !m.hasSnippets() {
		return nil
	}
	return m.ownSnippetForm(nil)
}

func (m *model) ownSnippetForm(old *hostlist.Snippet) tea.Cmd {
	var v hostlist.Snippet
	f := &form{title: i18n.T("New snippet"), info: i18n.T("Only you have this snippet. L writes it to a shared list.")}
	if old != nil {
		v, f.title = *old, i18n.Tf("Edit %s", old.Name)
	}
	return m.snippetForm(f, m.snippets.store.List(), old, v, func(c hostlist.SnippetChange) {
		if changes, ok := m.saveSnippet(c); ok {
			m.selectSnippet(c.New.Name)
			m.sayDone(i18n.Tf("Snippet %s saved", c.New.Name), changes)
		}
	})
}

// listSnippetForm asks for the values of a snippet in a list, whose state is now.
func (m *model) listSnippetForm(l sharedList, now hostlist.List, old *hostlist.Snippet, v hostlist.Snippet, then func(hostlist.SnippetChange)) tea.Cmd {
	f := &form{title: i18n.Tf("New snippet in the list %s", l.source.Name), info: i18n.T("Everybody who uses the list can run it on their hosts, after they have seen all of it.")}
	if old != nil {
		f.title = i18n.Tf("Edit %s in the list %s", old.Name, l.source.Name)
	}
	return m.snippetForm(f, now, old, v, then)
}

func (m *model) snippetForm(f *form, now hostlist.List, old *hostlist.Snippet, v hostlist.Snippet, then func(hostlist.SnippetChange)) tea.Cmd {
	var (
		name    = newExample(i18n.T("Name"), "disk-free", v.Name)
		text    = newExample(i18n.T("Description"), i18n.T("Free space on all disks"), v.Description)
		command = newExample(i18n.T("Command"), "df -h", strings.TrimRight(v.Command, "\n"))
	)
	command.code = true
	text.free = true
	command.note = i18n.T("The shell of the host runs it, with your login. Nothing can ask a question there: sudo works only where it needs no password. Ctrl+J starts a new line.")
	shell := &input{label: i18n.T("Shell"), choices: []string{shellText(false), shellText(true)}}
	shell.note = i18n.T("An interactive shell knows aliases and programs such as those of nvm, which only your .bashrc or .zshrc adds. It is slower, and the file must not start another program such as tmux.")
	if v.Interactive {
		shell.chosen = 1
	}
	f.fields = []*input{name, text, command, shell}
	read := func() (hostlist.SnippetChange, error) {
		s := hostlist.Snippet{Name: strings.TrimSpace(name.value()), Description: strings.TrimSpace(text.value()), Command: strings.TrimSpace(command.value()), Interactive: shell.chosen == 1}
		if strings.Contains(s.Command, "\n") {
			s.Command += "\n" // easier to read in the file
		}
		c := hostlist.SnippetChange{Old: old, New: &s}
		if s.Name == "" || s.Command == "" {
			return c, errors.New(i18n.T("A snippet needs a name and a command."))
		}
		if wrong := s.Check(); len(wrong) > 0 {
			return c, wrong[0]
		}
		d := hostlist.Draft{Base: now}
		return c, d.Add(c)
	}
	f.read = func() func() (*edit.Plan, error) {
		c, err := read()
		return func() (*edit.Plan, error) { return editPreview(c), err }
	}
	f.then = func() tea.Cmd {
		c, _ := read() // without an error, or the form would still be open
		then(c)
		return nil
	}
	return m.openForm(f)
}

func (m *model) saveSnippet(c hostlist.SnippetChange) (changes []edit.FileChange, ok bool) {
	var err error
	changes = watching(m.snippets.path, func() {
		err = m.writing.do(func() error { return m.snippets.store.Change(c) })
	})
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil, false
	}
	if c.Old != nil && m.favs != nil && m.favs.HasSnippet("", c.Old.Name) && (c.New == nil || c.New.Name != c.Old.Name) {
		changes = append(changes, watching(m.favFile, func() {
			_ = m.writing.do(func() error { // at worst, the star of a name that is gone remains
				if err := m.favs.SetSnippet("", c.Old.Name, false); err != nil || c.New == nil {
					return err
				}
				return m.favs.SetSnippet("", c.New.Name, true)
			})
		})...)
	}
	m.clamp()
	return changes, true
}

func (m *model) selectSnippet(name string) {
	m.snippets.last = name
	rows := m.snippetRows()
	for pos, i := range m.visible(tabSnippets) {
		if rows[i].Name == name && rows[i].list == "" {
			m.cursor[tabSnippets] = pos
		}
	}
	m.clamp()
}

func (m *model) askDeleteSnippet(s hostlist.Snippet) {
	yes := i18n.T("Delete")
	d := &menu{title: i18n.Tf("Really delete %s?", s.Name), dialog: true, items: []menuItem{
		cancelItem(),
		{label: yes, enter: yes, run: func() tea.Cmd {
			if changes, ok := m.saveSnippet(hostlist.SnippetChange{Old: &s}); ok {
				m.sayDone(i18n.Tf("%s deleted", s.Name), changes)
			}
			return nil
		}},
		{heading: true},
	}}
	for _, l := range draw.Code(strings.TrimRight(s.Command, "\n"), m.dialogWidth()) {
		d.items = append(d.items, menuItem{pieces: l, heading: true})
	}
	m.openMenu(d)
}

// draftSnippet asks for a snippet of the list in the view for lists.
func (m *model) draftSnippet(old *hostlist.Snippet, v hostlist.Snippet) tea.Cmd {
	l := m.edited()
	return m.listSnippetForm(*l, l.work, old, v, func(c hostlist.SnippetChange) {
		m.addEdit(c)
		m.selectEntry(c.New.Name)
	})
}

// askSnippet lets the user choose what to run on hosts.
func (m *model) askSnippet(hosts []string, hidden int) {
	d := &menu{title: i18n.Count(len(hosts), "Run on %d host", "Run on %d hosts", len(hosts)), enter: i18n.T("continue")}
	if len(hosts) == 1 {
		d.title = i18n.Tf("Run on %s", hosts[0])
	}
	d.keys = []menuKey{{key: 'n', text: i18n.T("new snippet"), start: func(int) tea.Cmd { return m.newSnippet() }}}
	rows := m.snippetRows()
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	m.pinFavorites(tabSnippets, order)
	for pos, idx := range order {
		r := rows[idx]
		label := r.Name
		if m.isFavorite(tabSnippets, idx) {
			label = draw.FavMark + label
		}
		if r.Description != "" {
			label += ": " + r.Description
		}
		if r.Name == m.snippets.last {
			d.cursor = pos
		}
		d.items = append(d.items, menuItem{label: label, code: r.Command, run: func() tea.Cmd { return m.askRun(r, hosts, hidden) }})
	}
	if len(rows) == 0 {
		d.items, d.same = []menuItem{{label: i18n.T("No snippet yet"), run: m.newSnippet}}, 'n'
	}
	m.openMenu(d)
}

// runSelectedSnippet starts from the view for snippets. The hosts are those that are
// selected in the list of hosts.
func (m *model) runSelectedSnippet() tea.Cmd {
	r, ok := m.selectedSnippet()
	if !ok {
		return nil
	}
	m.snippets.last = r.Name
	var hosts []string
	wanted, fields := m.filterOf(tabHosts), m.fieldsOf(tabHosts)
	for _, i := range m.hosts() {
		if name := m.survey.Hosts[i].Name; m.marks[tabHosts][name] && m.hostListed(i) && passesFilter(i, wanted, fields) {
			hosts = append(hosts, name)
		}
	}
	if len(hosts) > 0 {
		slices.SortFunc(hosts, natural.Compare)
		return m.askRun(r, hosts, len(m.marks[tabHosts])-len(hosts))
	}
	m.setQuery("")
	m.searching = false
	cmd := m.show(tabHosts)
	m.say(i18n.Tf("Select hosts with Space, then J runs %s.", r.Name), false)
	return cmd
}
