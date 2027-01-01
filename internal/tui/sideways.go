package tui

import (
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
)

// table is where the columns of the list are on the screen.
//
// It first tries to show everything at once: columns shrink, and the last ones are
// left out. If that hides something, the user can go sideways. Then all columns have
// their full width, and the names stay where they are.
type table struct {
	widths []int
	room   int // for all columns
	fixed  int // room for the first column, 0 if it moves as well
	from   int // first visible cell of the columns that move, -1 before going sideways
	steps  int // how far the user can go
}

// table fits the columns of the current view into the list.
func (m *model) table() table {
	head, rows := m.header(m.tab), m.cells(m.tab)
	t := table{room: m.listInner() - ansi.StringWidth(m.beforeRow()), from: -1}
	t.room -= ansi.StringWidth(draw.CursorEnd())
	full := fullColumnWidths(head, rows)
	m.sideColumns(full)
	t.widths = fitColumnWidths(full, m.columnCaps(head, rows), t.room)
	fixed := 0
	if first := full[0] + columnGap; first <= t.room/2 {
		fixed = first
	}
	stops := sidewaysStops(t.widths, full, fixed, t.room)
	t.steps = len(stops)
	m.side[m.tab] = max(0, min(m.side[m.tab], t.steps))
	if at := m.side[m.tab]; at > 0 {
		t.widths, t.fixed, t.from = full, fixed, stops[at-1]
	}
	return t
}

// columnCaps keeps tag columns compact before spare room is distributed, so many
// tags do not push later columns out of view.
func (m *model) columnCaps(head []string, rows [][]string) []int {
	if m.tab != tabHosts && m.tab != tabArchive {
		return nil
	}
	capWidth := ansi.StringWidth(head[3])
	for _, row := range rows {
		capWidth = max(capWidth, compactTagWidth(row[3]))
	}
	caps := make([]int, len(head))
	caps[3] = capWidth
	return caps
}

// sidewaysStops returns the first visible cell for every step to the right.
func sidewaysStops(fitted, full []int, fixed, room int) []int {
	hidden, cut := false, false
	for i, w := range fitted {
		hidden = hidden || w == 0 && full[i] > 0
		cut = cut || w > 0 && w < full[i]
	}
	if !hidden && !cut {
		return nil
	}
	var starts []int
	end := 0
	for i, w := range full {
		if i > 0 || fixed == 0 {
			starts = append(starts, end)
			end += w + columnGap
		}
	}
	room = max(1, room-fixed)
	last := max(0, end-columnGap-room)
	var stops []int
	if cut || last == 0 { // the first cells were not readable either
		stops = append(stops, 0)
	}
	for at := 0; at < last; {
		next := at + max(1, room/2) // a column wider than the list needs several steps
		for _, s := range starts {
			if s > at {
				next = min(next, s)
				break
			}
		}
		at = min(next, last)
		stops = append(stops, at)
	}
	return stops
}

// line cuts a row whose columns have been joined with all their gaps.
func (t table) line(s string) string {
	if t.from < 0 {
		return ansi.Truncate(s, t.room, "")
	}
	return ansi.Cut(s, 0, t.fixed) + ansi.Cut(s, t.fixed+t.from, t.from+t.room)
}

// column returns where a column is, relative to the first one, and whether it is visible.
func (t table) column(i int) (from, to int, ok bool) {
	for at, w := range t.widths[:i] {
		if w > 0 || t.from >= 0 {
			from += t.widths[at] + columnGap
		}
	}
	to = from + t.widths[i]
	if t.from >= 0 && (i > 0 || t.fixed == 0) {
		from, to = max(t.fixed, from-t.from), min(t.room, to-t.from)
	}
	return from, to, from < to
}

// arrows shows in the line of the titles on which sides there is more. If the first
// column moves as well, the left arrow is before it, see renderList.
func (t table) arrows(at int, title string) string {
	if gap := t.fixed - 1; t.from >= 0 && gap > 0 { // between the names and the rest
		title = ansi.Cut(title, 0, gap) + "‹" + ansi.Cut(title, gap+1, t.room)
	}
	if at < t.steps {
		title = draw.Pad(title, t.room-1) + "›"
	}
	return title
}

// goSideways goes to another column of the window, or moves what has no columns.
func (m *model) goSideways(delta int) {
	if m.menu == nil && m.tab != tabFiles {
		m.toColumns(delta)
		return
	}
	m.sideways(delta)
}

// sideways moves the columns of a table, or the text of a menu.
func (m *model) sideways(delta int) {
	if m.menu != nil {
		m.menu.side += delta * menuSide
		m.menuBox(m.menu) // limits it
		return
	}
	if m.previewing() {
		m.previewSideways(delta)
		return
	}
	if m.tab == tabFiles {
		if m.files.at == there && delta > 0 { // the next column is the file
			_, _, file := m.fileHere()
			m.togglePreview()
			m.searching, m.inDetails = false, file
			return
		}
		m.toSide(max(here, min(there, m.files.at+delta)))
		return
	}
	if m.survey != nil {
		m.side[m.tab] += delta
		m.table() // limits it
	}
}

// menuSide is how far one step moves the text of a menu.
const menuSide = 10

// window shows a line from a cell on, as wide as the menu.
func (m *model) window(s string, from, width int) string {
	if from == 0 {
		return m.fit(s, width)
	}
	return draw.Pad(ansi.Cut(s, from, from+width), width)
}

// joinAll joins cells with all their gaps, also the last one.
func joinAll(cells []string, widths []int) string {
	return draw.Pad(joinCells(cells, widths), tableWidth(widths))
}

func tableWidth(widths []int) int {
	width := 0
	for _, w := range widths {
		if w > 0 {
			width += w + columnGap
		}
	}
	return width
}
