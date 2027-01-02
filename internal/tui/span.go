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
	m.span.apply(len(rows), start, to, boxes{
		key:    func(at int) string { return m.boxKey(rows[at]) },
		picked: func(at int) bool { return m.hasPicked(rows[at]) },
		toggle: func(at int) { m.togglePicked(rows[at]) },
	})
}

// boxes are the rows of a list or a menu that can be selected, by their place.
type boxes struct {
	key    func(at int) string
	picked func(at int) bool
	toggle func(at int)
}

// apply selects what is between two of count places, as the span does.
func (s *span) apply(count, start, to int, rows boxes) {
	for at := range count {
		key := rows.key(at)
		was, inside := s.before[key]
		want := rows.picked(at)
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
		if rows.picked(at) != want {
			rows.toggle(at)
		}
	}
	s.end = rows.key(to)
}

// boxes returns the places of the items that Space turns on and off, and a name for each
// that stays the same when the menu is built again.
func (d *menu) boxes() (keys []string, at []int) {
	seen := map[string]int{}
	for i, it := range d.items {
		if !it.toggle {
			continue
		}
		label := strings.TrimPrefix(it.label, pickMark(it.picked))
		seen[label]++
		keys, at = append(keys, fmt.Sprint(seen[label], " ", label)), append(at, i)
	}
	return keys, at
}

// spanMenu does in a menu with boxes what walkSpan does in a list, and with 0 what
// spanHere does.
func (m *model) spanMenu(delta int) {
	d := m.menu
	keys, at := d.boxes()
	from := slices.Index(at, d.cursor)
	if from < 0 {
		if delta != 0 {
			d.step(delta)
		}
		return
	}
	item := func(i int) int { // every change builds the menu again
		_, at := m.menu.boxes()
		return at[i]
	}
	rows := boxes{
		key:    func(i int) string { return keys[i] },
		picked: func(i int) bool { return m.menu.items[item(i)].picked },
		toggle: func(i int) {
			m.menu.cursor = item(i)
			m.runItem()
		},
	}
	start := slices.Index(keys, m.span.anchor)
	nothing := !slices.ContainsFunc(d.items, func(it menuItem) bool { return it.picked })
	if nothing && len(m.span.before) == 0 { // nothing is left to take back
		start = -1
	}
	if m.span.place != d.title || delta != 0 && m.span.end != keys[from] || start < 0 || rows.picked(start) != m.span.on {
		start = from
		m.span = span{place: d.title, anchor: keys[from], on: true, before: map[string]bool{}}
	}
	to := max(0, min(from+delta, len(keys)-1))
	m.span.apply(len(keys), start, to, rows)
	m.menu.cursor = item(to)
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
