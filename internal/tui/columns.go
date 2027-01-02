package tui

import (
	"math"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// The views for connections are a row of columns, and the window shows two that are next to
// each other:
//
//	shared lists | entries | details
//	shared lists | jump hosts, patterns, networks or tags | their hosts | details
//
// A narrow window shows the one with the keys. tab is always the column with the keys, which
// makes the hosts of a jump host a host list like any other. view says what it belongs to.

const (
	// tabDetails stands for the details among the columns. It is no view.
	tabDetails tab = -1

	sideWidth  = 45 // of a column beside the main one
	columnsGap = 1
	leastInfo  = 6 // a side column has nothing below its rows if there is less room
	leastRows  = 4
)

// columns is which of them are open.
type columns struct {
	under   tab    // the view of a column that is not its first one, see view
	lists   bool   // the shared lists are open
	deeper  bool   // the hosts of a group have their details beside them, instead of the group
	query   string // the search in the first column, while the keys are in another one
	filter  map[string][]string
	group   string // the group whose hosts are shown, to notice another one
	hosts   [3]int // cursor, offset and side of the host list, while tabHosts shows a group
	info    int    // how far the text below the side column is scrolled
	infoRow string // and for which row

	before []column // what slides away
}

// column is a part of the window. side says that there is a text about the row below it.
type column struct {
	tab      tab
	x, width int
	side     bool
}

// isGroup reports whether the rows of a view have hosts, which are in the next column.
func (t tab) isGroup() bool {
	return t == tabBastions || t == tabPatterns || t == tabNetworks || t == tabTags
}

// hasLists reports whether the selected shared list matters for a view.
func (t tab) hasLists() bool { return t <= tabTags }

// view is what the title of the window says. Its columns can have the keys as well.
func (m *model) view() tab {
	if m.tab == tabHosts || m.tab == tabLists {
		return m.columns.under
	}
	return m.tab
}

// grouped reports whether the hosts are those of a jump host, a pattern or a network.
func (m *model) grouped() bool { return m.view().isGroup() }

func (m *model) wide() bool { return m.width >= detailFrom }

// listsShown reports whether the shared lists are on the screen.
func (m *model) listsShown() bool {
	return m.tab == tabLists || m.columns.lists && m.wide() && m.view().hasLists()
}

func (m *model) shownColumns() []column {
	view, all := m.view(), m.width
	beside := func(first, second tab) []column {
		return []column{{tab: first, width: sideWidth, side: true}, {tab: second, x: sideWidth + columnsGap, width: all - sideWidth - columnsGap}}
	}
	switch {
	case !m.wide():
		return []column{{tab: m.tab, width: all, side: m.tab == tabLists}}
	case m.listsShown():
		return beside(tabLists, view)
	case view.isGroup() && !m.columns.deeper:
		return beside(view, tabHosts)
	case m.showsDetails():
		list := all - m.detailWidth()
		return []column{{tab: m.tab, width: list}, {tab: tabDetails, x: list, width: all - list}}
	}
	return []column{{tab: m.tab, width: all}}
}

// column is where the column with the keys is, or the one that is being drawn.
func (m *model) column() column {
	if m.drawing != nil && m.drawing.column != nil {
		return *m.drawing.column
	}
	list := m.shownColumns()
	return list[max(0, slices.IndexFunc(list, func(c column) bool { return c.tab == m.tab }))]
}

// columnAt is the list at a place on the screen.
func (m *model) columnAt(x, y int) (tab, bool) {
	l := m.layout()
	if m.tab == tabFiles || y < l.head || y > l.head+m.bodyHeight() {
		return 0, false
	}
	for _, c := range m.shownColumns() {
		if x >= c.x && x < c.x+c.width && c.tab != tabDetails {
			return c.tab, true
		}
	}
	return 0, false
}

// bodyHeight is how many rows a list without anything below it has.
func (m *model) bodyHeight() int {
	l := m.layout()
	return max(1, m.height-l.rows-l.below)
}

// infoHeight is the room for the text below a side column, without the line above it. It
// depends on all rows and not on the search, so that it stays in its place.
func (m *model) infoHeight() int {
	if !m.column().side {
		return 0
	}
	body := m.bodyHeight()
	info := body - 1 - max(leastRows, min(m.total(m.tab)+1, body/2))
	if info < leastInfo {
		return 0
	}
	return info
}

// queryOf is the search in a column. The hosts of a group only have one as long as the keys
// are there: nothing on the screen would explain the missing ones.
func (m *model) queryOf(t tab) string {
	view := m.view()
	switch {
	case t == m.tab:
		return m.query
	case t == tabLists, t == tabHosts && view.isGroup():
		return ""
	case m.tab != view:
		return m.columns.query
	}
	return m.query
}

// setColumn moves the keys and nothing else.
func (m *model) setColumn(t tab) {
	view := m.view()
	first, query := m.queryOf(view), m.queryOf(t)
	m.tab, m.columns.under, m.columns.query, m.query = t, view, first, query
}

// as calls do with the keys in another column.
func (m *model) as(t tab, do func()) {
	now, under, query, first, searching, details := m.tab, m.columns.under, m.query, m.columns.query, m.searching, m.inDetails
	defer func() {
		m.tab, m.columns.under, m.query, m.columns.query, m.searching, m.inDetails = now, under, query, first, searching, details
	}()
	if t != now {
		m.setColumn(t)
		m.searching, m.inDetails = false, false
	}
	do()
}

// toColumn moves the keys to another column of the view, and the window with them.
func (m *model) toColumn(t tab) {
	if t == m.tab {
		return
	}
	m.setColumn(t)
	m.searching, m.inDetails, m.lastClickRow = false, false, -1
	c := &m.columns
	switch {
	case t == tabLists:
		c.lists, c.deeper = true, false
		m.toChosen()
	case t != m.view():
		c.lists = false
	default:
		c.lists, c.deeper = c.lists && m.wide(), false
	}
	m.clamp()
}

// toLists opens the shared lists, and toggleLists closes them again.
func (m *model) toLists() tea.Cmd {
	var cmd tea.Cmd
	if !m.view().hasLists() {
		cmd = m.show(tabHosts)
	}
	m.toColumn(tabLists)
	return cmd
}

func (m *model) toggleLists() tea.Cmd {
	if !m.listsShown() {
		return m.toLists()
	}
	m.closeLists()
	return nil
}

func (m *model) closeLists() {
	m.toColumn(m.view())
	m.columns.lists = false
	m.clamp()
}

// toColumns follows the keys that go left and right. They open what is not there yet.
func (m *model) toColumns(delta int) {
	view := m.view()
	switch {
	case delta < 0 && m.scrolling():
		m.inDetails = false
	case delta < 0 && m.tab != view && m.tab != tabLists:
		m.toColumn(view)
	case delta < 0 && m.tab == view && view.hasLists():
		m.toColumn(tabLists)
	case delta < 0 || m.scrolling():
	case m.tab == tabLists:
		m.toColumn(view)
	case m.tab == view && view.isGroup():
		m.toColumn(tabHosts)
	default:
		m.toDetails()
	}
}

// toDetails opens the details of the row, if they are not there, and goes there.
func (m *model) toDetails() {
	if _, ok := m.selected(); !ok {
		return
	}
	m.searching = false
	if !m.showsDetails() {
		m.toggleDetails()
	}
	m.inDetails = m.showsDetails()
}

// slideDetails opens or closes the details at the right end of the columns.
func (m *model) slideDetails() {
	view, c := m.view(), &m.columns
	m.searching, m.inDetails = false, false
	switch {
	case !view.isGroup():
		m.noDetails = m.showsDetails()
		m.saveView()
	case m.showsDetails():
		c.deeper = false
		m.clamp()
		return
	case len(m.visible(tabHosts)) == 0:
		m.say(i18n.T("There is no host whose details could open."), false)
		return
	}
	if m.toColumn(view); view.isGroup() {
		m.toColumn(tabHosts)
		c.deeper = true
	}
	c.lists = false
	m.clamp()
}

// leaveColumn is what Esc does in a column that is not the first one of a view.
func (m *model) leaveColumn() bool {
	switch {
	case m.listsShown():
		m.closeLists()
	case m.tab == m.view():
		return false
	case m.showsDetails():
		m.columns.deeper = false
		m.clamp()
	default:
		m.toColumn(m.view())
	}
	return true
}

// showColumns follows a change of the view.
func (m *model) showColumns(from, to tab) {
	c := &m.columns
	at := func() [3]int { return [3]int{m.cursor[tabHosts], m.offset[tabHosts], m.side[tabHosts]} }
	set := func(p [3]int) { m.cursor[tabHosts], m.offset[tabHosts], m.side[tabHosts] = p[0], p[1], p[2] }
	switch {
	case to.isGroup() && !from.isGroup():
		c.hosts = at()
		set([3]int{})
	case from.isGroup() && !to.isGroup():
		set(c.hosts)
	case to.isGroup() && from != to:
		set([3]int{})
	}
	c.under, c.deeper, c.filter, c.group = to, false, nil, ""
	c.lists = c.lists && m.wide()
}

// followGroup begins with the first host after another group has been selected.
func (m *model) followGroup() {
	if m.survey == nil || !m.grouped() {
		return
	}
	name := ""
	m.as(m.view(), func() {
		if i, ok := m.selected(); ok {
			name = m.rowName(m.tab, i)
		}
	})
	if name != m.columns.group {
		m.columns.group = name
		m.cursor[tabHosts], m.offset[tabHosts] = 0, 0
	}
}

// groupRow is the selected jump host, pattern, network or tag.
func (m *model) groupRow() (row int, ok bool) {
	rows := m.visible(m.view())
	if c := m.cursor[m.view()]; c < len(rows) {
		return rows[c], true
	}
	return 0, false
}

// groupName is what is above its hosts.
func (m *model) groupName() string {
	row, ok := m.groupRow()
	if !ok {
		return ""
	}
	return m.cells(m.view())[row][0]
}

// inGroup returns what tells the hosts of the selected group from all others.
func (m *model) inGroup() func(host int) bool {
	row, ok := m.groupRow()
	if !ok {
		return func(int) bool { return false }
	}
	return m.memberOf(m.view(), row)
}

func (m *model) memberOf(t tab, row int) func(host int) bool {
	switch t {
	case tabBastions:
		b := m.survey.Bastions[row]
		return func(i int) bool { return b.Is(sshconfig.FirstHop(m.survey.Settings[i].ProxyJump)) }
	case tabPatterns:
		hosts, _ := m.appliesTo(row)
		return func(i int) bool { _, found := slices.BinarySearch(hosts, i); return found }
	case tabTags:
		hosts := m.tagRows()[row].hosts
		return func(i int) bool { _, found := slices.BinarySearch(hosts, i); return found }
	}
	name := m.networkRows()[row].Name
	return func(i int) bool { return containsFold(m.networkNames(i), name) }
}

// memberCount is how many hosts the next column shows for a group.
func (m *model) memberCount(t tab, row int) int {
	n, all := 0, m.hosts()
	if t == tabPatterns {
		all, _ = m.appliesTo(row)
	}
	member := m.memberOf(t, row)
	for _, i := range all {
		if !m.repeats[i] && m.hostListed(i) && member(i) {
			n++
		}
	}
	return n
}

// sideColumns leaves only those columns of a table that matter beside its hosts. The rest is
// in the text below it.
func (m *model) sideColumns(full []int) {
	if !m.column().side {
		return
	}
	keep := map[tab][]int{tabBastions: {0, 1, 4}, tabPatterns: {0, 2}, tabNetworks: {0, 1, 3}, tabTags: {0, 1, 3}}[m.tab]
	for i := range full {
		if keep != nil && !slices.Contains(keep, i) {
			full[i] = 0
		}
	}
}

// infoLines is the text about the selected row below a side column, as high as its room.
func (m *model) infoLines(height int) []string {
	name, lines := m.describe(noActivity)
	if len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	if name != "" {
		lines = append([]string{draw.Strong.Render(name)}, lines...)
	}
	if len(lines) > 0 {
		lines = strings.Split(ansi.Wrap(strings.Join(lines, "\n"), m.detailInner(), "/"), "\n")
	}
	c := &m.columns
	if row := m.infoOf(); row != c.infoRow {
		c.info, c.infoRow = 0, row
	}
	if all := len(lines); all > height {
		c.info = max(0, min(c.info, all-height+1))
		lines = append(lines[c.info:c.info+height-1:c.info+height-1], moreDetails(c.info, all-c.info-height+1))
	} else {
		c.info = 0
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines
}

func (m *model) infoOf() string {
	i, ok := m.selected()
	if !ok {
		return ""
	}
	return m.rowName(m.tab, i)
}

// scrollInfo moves the text below the side column. Drawing it limits how far.
func (m *model) scrollInfo(delta int) {
	list := m.shownColumns()
	if m.tab == tabFiles || !list[0].side {
		return
	}
	m.as(list[0].tab, func() {
		if row := m.infoOf(); row != m.columns.infoRow {
			m.columns.info, m.columns.infoRow = 0, row
		}
		m.columns.info = max(0, m.columns.info+delta)
	})
}

// overInfo reports whether a place is in the text below the side column.
func (m *model) overInfo(x, y int) (over bool) {
	first := m.shownColumns()[0]
	if t, ok := m.columnAt(x, y); !ok || !first.side || t != first.tab {
		return false
	}
	m.as(first.tab, func() { over = m.infoHeight() > 0 && y > m.layout().head+m.rowsHeight() })
	return over
}

// renderColumns draws some columns side by side.
func (m *model) renderColumns(list []column) []string {
	keys, details := m.tab, m.scrolling()
	// The search of the hosts is gone while another column is drawn, see queryOf.
	m.visible(m.tab)
	m.drawing.layout = new(m.layout())
	defer func() { m.drawing.column = nil }()
	quiet := false // beside the keys, only what led there has a cursor
	parts := make([][]string, len(list))
	for i, c := range list {
		m.drawing.column = nil
		if c.tab == tabDetails {
			t := m.view()
			if t.isGroup() {
				t = tabHosts
			}
			m.drawing.active = details
			m.as(t, func() { parts[i] = m.renderDetail() })
			continue
		}
		m.drawing.active, m.drawing.quiet = c.tab == keys && !details, quiet
		quiet = quiet || c.tab == keys
		m.drawing.column = &c
		m.as(c.tab, func() {
			m.clamp()
			parts[i] = m.renderList()
		})
	}
	out := make([]string, len(parts[0]))
	for row := range out {
		var b strings.Builder
		at := 0
		for i, c := range list {
			line := parts[i][row]
			if c.x < at {
				line, c.width = ansi.Cut(line, at-c.x, c.width), max(0, c.width-(at-c.x))
				c.x = at
			}
			if c.width = min(c.width, m.width-c.x); c.width <= 0 {
				continue
			}
			b.WriteString(strings.Repeat(" ", c.x-at) + draw.Pad(line, c.width))
			at = c.x + c.width
		}
		out[row] = b.String()
	}
	return out
}

// slideColumns begins to move the columns from the ones before.
func (m *model) slideColumns(before []column) tea.Cmd {
	now, c := m.shownColumns(), &m.columns
	if m.after == nil || slices.Equal(now, before) {
		return nil
	}
	moving := m.sliding > 0
	left := slideSteps
	if moving && slices.Equal(now, c.before) { // turned around on the way
		left -= m.sliding
	}
	if m.sliding, c.before = left, before; moving {
		return nil
	}
	return m.after(slidePause, slideMsg{})
}

// onTheWay is where the columns are while they slide. Those that come or go are beside the
// window at the other end.
func (m *model) onTheWay() []column {
	from, to := m.columns.before, m.shownColumns()
	way := 1 - float64(m.sliding)/slideSteps
	way = way * way * (3 - 2*way) // slow at both ends
	order := []tab{tabLists, m.view(), tabHosts, tabDetails}
	if !m.grouped() {
		order = []tab{tabLists, m.view(), tabDetails}
	}
	find := func(list []column, t tab) (column, bool) {
		if at := slices.IndexFunc(list, func(c column) bool { return c.tab == t }); at >= 0 {
			return list[at], true
		}
		return column{}, false
	}
	outside := func(list []column, c column) column {
		if slices.Index(order, c.tab) < slices.Index(order, list[0].tab) {
			c.x = -c.width - columnsGap
		} else {
			c.x = m.width + columnsGap
		}
		return c
	}
	part := func(a, b int) int { return a + int(math.Round(float64(b-a)*way)) }
	var out []column
	for _, t := range order {
		a, was := find(from, t)
		b, is := find(to, t)
		switch {
		case !was && !is:
			continue
		case !was:
			a = outside(from, b)
		case !is:
			b = outside(to, a)
		}
		out = append(out, column{tab: t, x: part(a.x, b.x), width: part(a.width, b.width), side: b.side})
	}
	return out
}

// inGroupNamed reports whether a host is among those of the selected group.
func (m *model) inGroupNamed(name string) bool {
	member := m.inGroup()
	for i, h := range m.survey.Hosts {
		if containsFold(h.Names(), name) && member(i) {
			return true
		}
	}
	return false
}

// noMembers is what a group without hosts shows beside it.
func (m *model) noMembers() string {
	row, ok := m.groupRow()
	if !ok {
		return ""
	}
	if m.view() == tabPatterns {
		if _, known := m.appliesTo(row); !known {
			return i18n.T("Only ssh knows to which hosts it applies.")
		}
	}
	return i18n.T("No host belongs to it.")
}

// beingDrawn says how the current column looks. Without others it has the keys.
func (m *model) beingDrawn() drawing {
	if m.drawing == nil {
		return drawing{active: !m.scrolling()}
	}
	return *m.drawing
}

// atHosts calls do in the host list itself, also while its rows are the hosts of a group. Its
// cursor has to stay on its host until somebody comes back.
func (m *model) atHosts(do func()) {
	if !m.grouped() {
		do()
		return
	}
	c, now := m.columns, [3]int{m.cursor[tabHosts], m.offset[tabHosts], m.side[tabHosts]}
	tab, query := m.tab, m.query
	m.query = m.queryOf(m.view())
	m.tab, m.columns.under = tabHosts, tabHosts
	m.cursor[tabHosts], m.offset[tabHosts] = c.hosts[0], c.hosts[1]
	do()
	c.hosts = [3]int{m.cursor[tabHosts], m.offset[tabHosts], c.hosts[2]}
	m.cursor[tabHosts], m.offset[tabHosts], m.side[tabHosts] = now[0], now[1], now[2]
	m.tab, m.query, m.columns = tab, query, c
}
