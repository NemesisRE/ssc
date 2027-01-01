package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// showsDetails reports whether the details are beside the list.
func (m *model) showsDetails() bool {
	switch {
	case !m.wide() || m.tab == tabFiles || m.listsShown():
		return false
	case m.grouped():
		return m.tab == tabHosts && m.columns.deeper
	}
	return !m.noDetails
}

// toggleDetails opens or closes the details. A narrow window has no room for them
// beside the list, so they open above it.
func (m *model) toggleDetails() {
	if m.tab == tabFiles {
		m.togglePreview()
		return
	}
	if m.wide() {
		m.slideDetails()
		return
	}
	i, ok := m.selected()
	if !ok {
		return
	}
	d := &menu{title: sshconfig.Clean(m.cells(m.tab)[i][0]), info: true}
	lines := m.detail()
	if len(lines) > 0 && strings.Contains(lines[0], d.title) { // it is the title already
		lines = lines[1:]
	}
	for _, l := range lines {
		d.items = append(d.items, menuItem{heading: true, pieces: []draw.Piece{{Text: draw.OnPanel(l)}}})
	}
	// The keys do the same as in a wide window: those that move scroll, and all others act
	// on the row.
	actions := m.actions()
	if at := slices.IndexFunc(actions, func(a action) bool { return a.key.Code == tea.KeyEnter }); at >= 0 {
		d.enter = actions[at].text
	}
	d.other = func(name string) (tea.Cmd, bool) {
		switch name {
		case "d", "tab", "shift+tab":
			return m.closeMenu(), true
		case "left", "h": // the way back, as in a wide window
			if d.side == 0 {
				return m.closeMenu(), true
			}
			return nil, false
		case "esc", "q":
			return nil, false
		}
		for _, a := range actions {
			if a.key.String() == name {
				return m.act(a), true
			}
		}
		return nil, name == "enter" || name == "space" // nothing to do here
	}
	m.openMenu(d)
}

// toTheEnd is more than any list or details have.
const toTheEnd = 1 << 20

// scrolled is how far the details are scrolled, and those of which row. Another row
// begins at the top again, however it was selected.
type scrolled struct {
	tab  tab
	row  int
	name string
	top  int
}

// scrolling reports whether the keys that move scroll the details instead of the list.
// All others still act on the selected row.
func (m *model) scrolling() bool {
	_, ok := m.selected()
	return ok && m.inDetails && (m.showsDetails() || m.previewing())
}

// otherPlace says where Tab goes, if there are two columns.
func (m *model) otherPlace() string {
	_, some := m.selected()
	view := m.view()
	switch {
	case m.previewing():
		return when(some, i18n.T("to the preview"))
	case m.tab == tabFiles:
		return ""
	case m.tab == tabLists: // as Enter
		return ""
	case m.listsShown():
		return i18n.T("to the lists")
	case m.tab == view && view.isGroup():
		return i18n.T("to the hosts")
	case m.showsDetails():
		return when(some, i18n.T("to the details"))
	case view.isGroup():
		return i18n.T("back")
	}
	return ""
}

// switchPlace goes to the other column. If there is none, the details open.
func (m *model) switchPlace() {
	if m.previewing() {
		m.searching, m.inDetails = false, !m.scrolling()
		return
	}
	if m.tab == tabFiles {
		m.toSide(1 - m.files.at)
		return
	}
	if m.scrolling() {
		m.inDetails = false
		return
	}
	switch view := m.view(); {
	case m.tab == tabLists:
		m.toColumn(view)
	case m.listsShown():
		m.toColumn(tabLists)
	case m.tab == view && view.isGroup():
		m.toColumn(tabHosts)
	case view.isGroup() && !m.showsDetails():
		m.toColumn(view)
	default:
		m.toDetails()
	}
}

// walk moves where the user is, in the list or in the details.
func (m *model) walk(delta int) {
	if m.scrolling() {
		m.scrollDetails(delta)
		return
	}
	m.move(delta)
}

// shownRow is the selected row, without having scrolled.
func (m *model) shownRow() scrolled {
	i, ok := m.selected()
	if !ok {
		return scrolled{row: -1}
	}
	name := m.cells(m.tab)[i][0]
	switch {
	case m.tab == tabMessages: // the first column is only the kind
		name = m.messages()[i].text
	case m.tab.picks(): // selecting it does not make it another one
		name = m.imports.rows[i].Address
	}
	return scrolled{tab: m.tab, row: i, name: name}
}

// detailTop returns the first visible line of so many lines of details.
func (m *model) detailTop(lines int) int {
	at := m.shownRow()
	if at.top = m.scrolled.top; at != m.scrolled {
		return 0
	}
	return max(0, min(at.top, lines-m.detailRoom(lines)))
}

// detailRoom is how many lines of the details are visible. If some are not, the last
// line says so.
func (m *model) detailRoom(lines int) int {
	if height := m.rowsHeight() + 1; lines <= height {
		return height
	}
	return m.rowsHeight()
}

func (m *model) scrollDetails(delta int) {
	if m.previewing() {
		m.scrollPreview(delta)
		return
	}
	lines := len(m.detail())
	top := m.detailTop(lines) + delta
	m.scrolled = m.shownRow()
	m.scrolled.top = max(0, min(top, lines-m.detailRoom(lines)))
}

// moreDetails says how many lines are above and below the visible ones.
func moreDetails(above, below int) string {
	var parts []string
	if above > 0 {
		parts = append(parts, "↑ "+i18n.Tf("%d more", above))
	}
	if below > 0 {
		parts = append(parts, "↓ "+i18n.Tf("%d more", below))
	}
	return draw.Dim.Render(strings.Join(parts, "   "))
}

// overDetails reports whether a place is in the details beside the list.
func (m *model) overDetails(x, y int) bool {
	head := m.layout().head
	if m.previewing() {
		from, width := m.previewPlace()
		return m.overFiles(y) && x >= from && x < from+width
	}
	return m.showsDetails() && x >= m.listWidth() && y >= head && y <= head+m.rowsHeight()
}
