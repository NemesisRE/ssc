package tui

import (
	"fmt"
	"slices"
	"strings"
)

// span is the selection from one row to another. It knows what the rows were before, so
// that it can also become shorter.
type span struct {
	place  string          // the list that it is in
	anchor string          // the row it starts at, the last one that was selected by itself
	end    string          // the row it goes to
	on     bool            // whether it selects, or takes the selection back as the anchor did
	before map[string]bool // whether the rows in it were selected
}

// hasBoxes reports whether rows of this view can be selected.
func (m *model) hasBoxes() bool { return m.tab.marks() || m.tab.picks() || m.tab == tabFiles }

func (m *model) spanPlace() string {
	place := fmt.Sprint(m.tab)
	if m.tab == tabFiles {
		place += fmt.Sprint(" ", m.files.at, " ", m.files.active().dir)
	}
	return place
}

// boxKey names a row that can be selected, also after others have come or gone.
func (m *model) boxKey(row int) string {
	switch {
	case m.tab.picks():
		r := m.imports.rows[row] // a tunnel can have the address of a host
		return strings.ToLower(fmt.Sprintf("%s %s %s %t", r.Address, r.Port, r.Name, r.tunnel != nil))
	case m.tab == tabFiles:
		return m.files.row(row).Name
	}
	return m.markKey(m.tab, row)
}

func (m *model) hasPicked(row int) bool {
	switch {
	case m.tab.picks():
		return m.imports.rows[row].picked
	case m.tab == tabFiles:
		r := m.files.row(row)
		return !r.up && m.files.active().marks[r.Name]
	}
	return m.isMarked(row)
}

// togglePicked selects a row, or takes that back.
func (m *model) togglePicked(row int) {
	switch {
	case m.tab.picks():
		r := &m.imports.rows[row]
		r.picked, r.decided = !r.picked, true
	case m.tab == tabFiles:
		m.markFile(m.files.row(row))
	default:
		m.markRow(row)
	}
}

// toggleSelected is what Space does. A span can begin at this row.
func (m *model) toggleSelected() {
	if i, ok := m.selected(); ok {
		m.togglePicked(i)
		m.beginSpan(i, m.hasPicked(i))
	}
}

func (m *model) beginSpan(row int, on bool) {
	key := m.boxKey(row)
	m.span = span{place: m.spanPlace(), anchor: key, end: key, on: on, before: map[string]bool{}}
}

// spanStart returns the place of the anchor in rows, or -1 if there is none any more:
// hidden by a search, gone, or the selection was cleared.
func (m *model) spanStart(rows []int) int {
	if m.span.place != m.spanPlace() {
		return -1
	}
	at := slices.IndexFunc(rows, func(i int) bool { return m.boxKey(i) == m.span.anchor })
	switch {
	case at < 0 || m.hasPicked(rows[at]) != m.span.on:
		return -1
	case !m.span.on && len(m.span.before) == 0 && !slices.ContainsFunc(rows, m.hasPicked):
		return -1 // nothing is left to take back
	}
	return at
}

// spanTo selects all rows on the screen from the anchor to the place to, and gives back
// those that an earlier end had included. Without an anchor, it begins at the place from.
func (m *model) spanTo(from, to int) {
	rows := m.visible(m.tab)
	if min(from, to) < 0 || max(from, to) >= len(rows) {
		return
	}
	start := m.spanStart(rows)
	if start < 0 {
		m.beginSpan(rows[from], true)
		start = from
	}
	s := &m.span
	for at, i := range rows {
		key := m.boxKey(i)
		was, inside := s.before[key]
		want := m.hasPicked(i)
		switch {
		case at >= min(start, to) && at <= max(start, to):
			if !inside {
				s.before[key] = want
			}
			want = s.on
		case inside:
			want = was
			delete(s.before, key)
		}
		if m.hasPicked(i) != want {
			m.togglePicked(i)
		}
	}
	s.end = m.boxKey(rows[to])
}

// spanWaits reports whether a selection can go from another row to this one. Only then it is
// in the menu of the row, which is long enough.
func (m *model) spanWaits() bool {
	start := m.spanStart(m.visible(m.tab))
	return start >= 0 && start != m.cursor[m.tab]
}

// spanHere is for the key that selects up to the cursor.
func (m *model) spanHere() { m.spanTo(m.cursor[m.tab], m.cursor[m.tab]) }

// walkSpan moves the cursor and selects what it passes. It goes on with a span only from
// its end, otherwise a new one begins at the cursor.
func (m *model) walkSpan(delta int) {
	i, ok := m.selected()
	if !ok {
		return
	}
	if m.span.end != m.boxKey(i) {
		m.span = span{}
	}
	from := m.cursor[m.tab]
	m.move(delta)
	m.spanTo(from, m.cursor[m.tab])
}

// shiftWalk is what Shift does with a key that moves. A column without boxes has nothing
// to select, so there it scrolls the text below the left column.
func (m *model) shiftWalk(delta int) {
	if m.survey != nil && m.hasBoxes() && !m.scrolling() {
		m.walkSpan(delta)
		return
	}
	m.scrollInfo(delta)
}
