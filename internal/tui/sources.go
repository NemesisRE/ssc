package tui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// scope is the shared list whose entries all views show. Nothing means all of them.
type scope struct {
	own  bool   // the entries that come from no list
	name string // of a list
}

func (c scope) any() bool { return c != scope{} }

func (c scope) label() string {
	switch {
	case c.own:
		return i18n.T("your own")
	case c.name != "":
		return sshconfig.Clean(c.name)
	}
	return i18n.T("All lists")
}

// scopes are the rows of the column with the lists.
func (m *model) scopes() []scope {
	if len(m.lists.all) == 0 {
		return []scope{{}}
	}
	out := []scope{{}, {own: true}}
	for _, l := range m.lists.all {
		out = append(out, scope{name: l.source.Name})
	}
	return out
}

// selectedList is the list under the cursor in its column.
func (m *model) selectedList() (at int, ok bool) {
	row, ok := m.selected()
	if !ok || m.tab != tabLists || row < 2 {
		return 0, false
	}
	return row - 2, true
}

// toChosen puts the cursor of the lists on the one that is selected.
func (m *model) toChosen() {
	m.cursor[tabLists] = max(0, slices.Index(m.scopes(), m.lists.only))
}

// followLists selects the list that the cursor has come to. A list that is gone is not
// selected any more.
func (m *model) followLists() {
	all := m.scopes()
	if m.lists.only.any() && !slices.Contains(all, m.lists.only) {
		m.chooseList(scope{})
		m.toChosen()
	}
	if row, ok := m.selected(); ok && m.tab == tabLists {
		m.chooseList(all[row])
	}
}

// chooseList shows only the entries of one list. The selected rows stay selected if they belong
// to it.
func (m *model) chooseList(c scope) {
	if c == m.lists.only {
		return
	}
	change := func() { m.lists.only = c }
	if m.survey == nil {
		change()
		return
	}
	m.as(m.view(), func() {
		row, had := m.selected()
		change()
		m.cursor, m.offset = [tabCount]int{tabLists: m.cursor[tabLists]}, [tabCount]int{tabLists: m.offset[tabLists]}
		m.columns.hosts = [3]int{}
		m.toRow(row, had)
	})
	m.clamp()
}

// hostListed reports whether a host belongs to the selected list. An own entry for a host
// of a list wins, but the list has the host nevertheless.
func (m *model) hostListed(host int) bool {
	c := m.lists.only
	switch {
	case !c.any():
		return true
	case c.own:
		return !sshconfig.IsListFile(m.survey.Hosts[host].File)
	}
	return slices.ContainsFunc(m.survey.Hosts[host].Names(), func(n string) bool {
		return slices.Contains(m.lists.in[strings.ToLower(n)], c.name)
	})
}

// listed returns what tells the rows of a view apart that belong to the selected list. Its
// hosts would not be reachable without their jump hosts and networks, so these belong to it
// as well, whoever brings them along.
func (m *model) listed(t tab) func(row int) bool {
	all := func(int) bool { return true }
	c := m.lists.only
	if !c.any() {
		return all
	}
	switch t {
	case tabHosts:
		return m.hostListed
	case tabTunnels:
		rows := m.tunnels()
		return func(i int) bool { return m.hostListed(rows[i]) }
	case tabSnippets:
		rows := m.snippetRows()
		return func(i int) bool { return rows[i].list == c.name }
	case tabNetworks:
		rows, needed := m.networkRows(), map[string]bool{}
		for i := range m.survey.Hosts {
			if m.hostListed(i) {
				for _, name := range m.networkNames(i) {
					needed[strings.ToLower(name)] = true
				}
			}
		}
		return func(i int) bool { return rows[i].list == c.name || needed[strings.ToLower(rows[i].Name)] }
	case tabTags:
		rows := m.tagRows()
		return func(i int) bool { return slices.ContainsFunc(rows[i].hosts, m.hostListed) }
	case tabBastions:
		return m.listedBastions()
	}
	return all
}

func (m *model) listedBastions() func(row int) bool {
	wanted := map[string]bool{}
	want := func(proxyJump string) {
		for _, hop := range append(sshconfig.JumpHosts(proxyJump), sshconfig.FirstHop(proxyJump)) {
			wanted[strings.ToLower(hop)] = true
		}
	}
	for i, h := range m.survey.Hosts {
		if m.hostListed(i) {
			want(m.survey.Settings[i].ProxyJump)
			for _, n := range h.Names() {
				wanted[strings.ToLower(n)] = true
			}
		}
	}
	found := make([]bool, len(m.survey.Bastions))
	for more := true; more; { // a jump host can be behind another one
		more = false
		for i, b := range m.survey.Bastions {
			if !found[i] && slices.ContainsFunc(b.Names(), func(n string) bool { return wanted[strings.ToLower(n)] }) {
				found[i], more = true, true
				want(b.Settings.ProxyJump)
			}
		}
	}
	return func(i int) bool { return found[i] }
}

// countListed is the number of rows of a view for a list, whichever is selected.
func (m *model) countListed(c scope, t tab) int {
	now := m.lists.only
	defer func() { m.lists.only = now }()
	m.lists.only = c
	n, listed := 0, m.listed(t)
	for _, i := range m.rowsOf(t) {
		if listed(i) {
			n++
		}
	}
	return n
}

// listState says how new a list is.
func (m *model) listState(l sharedList) (string, lipgloss.Style) {
	switch {
	case m.lists.fetching:
		return i18n.T("is being fetched"), draw.Dim
	case l.next != nil:
		return i18n.T("new version"), draw.Warn
	case l.missing:
		return i18n.T("does not exist yet"), draw.Warn
	case l.err != "":
		return i18n.T("not up to date"), draw.Bad
	}
	return i18n.T("up to date"), draw.Good
}

func (m *model) scopeCells() [][]string {
	if len(m.lists.all) == 0 {
		return [][]string{{i18n.T("No list yet"), "", ""}}
	}
	var out [][]string
	for i, c := range m.scopes() {
		name, state := i18n.T("All"), ""
		switch {
		case c.own:
			name = i18n.T("Your own")
		case i >= 2:
			l := m.lists.all[i-2]
			name = l.source.Name
			if state, _ = m.listState(l); len(l.edits) > 0 {
				state = i18n.Tf("%d not saved", len(l.edits))
			}
		}
		out = append(out, []string{name, strconv.Itoa(m.countListed(c, tabHosts)), state})
	}
	return out
}

func (m *model) scopeStyle(row, column int) lipgloss.Style {
	if column != 2 || row < 2 {
		return draw.Base
	}
	l := m.lists.all[row-2]
	if len(l.edits) > 0 {
		return draw.Warn
	}
	_, look := m.listState(l)
	return look
}

// describeScope is the text about a row of the lists.
func (m *model) describeScope(row int, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) (name string) {
	if len(m.lists.all) == 0 {
		add(draw.Dim.Render(i18n.T("A shared list brings along hosts, jump hosts, tunnels, snippets and networks, for example from a Git repository or a jump host.")))
		return ""
	}
	c := m.scopes()[row]
	name = i18n.T("All")
	switch {
	case c.own:
		name = i18n.T("Your own")
		add(draw.Dim.Render(i18n.T("What comes from no list.")))
	case c.name == "":
		add(draw.Dim.Render(i18n.T("Your own entries and those of all lists.")))
	default:
		l := m.lists.all[row-2]
		name = sshconfig.Clean(l.source.Name)
		field(i18n.T("Place"), l.source.Place(), draw.Base)
		since := ""
		if !l.since.IsZero() {
			since = i18n.DateTime(l.since)
		}
		field(i18n.T("In use since"), since, draw.Base)
		state, look := m.listState(l)
		field(i18n.T("State"), state, look)
		if l.err != "" {
			add(draw.Bad.Render(sshconfig.Clean(l.err)))
		}
	}
	title(draw.IconFile, i18n.T("Content"))
	titles := m.tabTitles()
	for _, t := range []tab{tabHosts, tabBastions, tabTunnels, tabSnippets, tabNetworks} {
		field(titles[t].name, strconv.Itoa(m.countListed(c, t)), draw.Base)
	}
	if c.any() {
		return name
	}
	if m.lists.outdated && !m.newLists() {
		add("")
		add(draw.Warn.Render(i18n.T("The SSH files do not fit the lists")))
	}
	if len(m.lists.combined.Notes) > 0 {
		title(draw.IconMessage, i18n.T("Conflicts"))
		for _, n := range m.lists.combined.Notes {
			add(draw.Base.Render(sshconfig.Clean(n)))
		}
	}
	return name
}

// sourceActions are the keys in the column with the lists.
func (m *model) sourceActions(letter func(on bool, key rune, row bool, text string)) {
	at, onList := m.selectedList()
	letter(true, 'n', false, i18n.T("new list"))
	letter(onList, 'e', true, i18n.T("edit"))
	letter(onList && m.lists.all[at].next != nil || !onList && m.newLists(), 'V', true, i18n.T("show changes"))
	letter(onList && m.lists.all[at].source.File == "", 'A', true, i18n.T("log in"))
	letter(onList, 'D', true, i18n.T("stop using"))
}

// sourceEnter says what Enter does there.
func (m *model) sourceEnter() string {
	switch at, onList := m.selectedList(); {
	case len(m.lists.all) == 0:
		return i18n.T("new list")
	case onList && m.lists.all[at].since.IsZero() && m.lists.all[at].next != nil:
		return i18n.T("show changes")
	}
	return i18n.T("to the entries")
}

func (m *model) sourceCommand(name string) tea.Cmd {
	at, onList := m.selectedList()
	switch {
	case name == "n" || name == "enter" && len(m.lists.all) == 0:
		m.startWizard()
	case name == "r":
		return m.fetchAllLists(true)
	case name == "enter":
		return m.toEntries()
	case name == "V" && !onList && m.newLists():
		return m.takeOver(slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.next != nil }))
	case !onList:
	case name == "e":
		return m.editList(at)
	case name == "V":
		return m.takeOver(at)
	case name == "A" && m.lists.all[at].source.File == "":
		return m.loginList(at)
	case name == "D":
		return m.removeList(at)
	}
	return nil
}

// toEntries goes to what the selected list has. A list that is not in use yet has nothing, so
// its content comes first.
func (m *model) toEntries() tea.Cmd {
	if at, ok := m.selectedList(); ok {
		if l := m.lists.all[at]; l.since.IsZero() {
			if l.next == nil {
				m.say(cmp.Or(l.err, i18n.T("The list has not been fetched yet.")), true)
				return nil
			}
			return m.takeOver(at)
		}
	}
	view := m.view()
	if m.total(view) == 0 { // another view has something
		for _, t := range []tab{tabHosts, tabSnippets, tabNetworks, tabTunnels, tabBastions} {
			if m.total(t) > 0 {
				return m.show(t)
			}
		}
		if at, ok := m.selectedList(); ok {
			m.say(i18n.Tf("The list %s has nothing to show yet, e opens it.", m.lists.all[at].source.Name), false)
			return nil
		}
	}
	m.toColumn(view)
	return nil
}

// listButton is at the right of the search and says which list is selected.
func (m *model) listButton() []draw.Piece {
	c := m.lists.only
	if !m.view().hasLists() || !c.any() && (len(m.lists.all) == 0 || !m.hasSearchButtons()) {
		return nil
	}
	key := char('7')
	out := []draw.Piece{{Text: "7", Style: draw.Accent, Key: key}}
	if !c.any() {
		return append(out, draw.Piece{Text: " " + draw.Icon(draw.IconFile) + i18n.T("All lists"), Style: draw.Base, Key: key})
	}
	text := c.label()
	if !c.own {
		text = i18n.Tf("List: %s", text)
	}
	if !m.hasSearchButtons() {
		text = ansi.Truncate(text, max(8, m.width/3), "…")
	}
	return append(out,
		draw.Piece{Text: " " + draw.Icon(draw.IconFile) + text + " ", Style: draw.Warn, Key: key},
		draw.Piece{Text: "×", Style: draw.Bad, Click: func() tea.Cmd { m.chooseAll(); return nil }},
	)
}

// chooseAll shows the entries of all lists again.
func (m *model) chooseAll() {
	m.chooseList(scope{})
	m.toChosen()
}
