package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/state"
)

// sortKeys names the columns of the host list in the state file, in their order.
var sortKeys = []string{"name", "address", "jump", "tags", "user", "source", "last"}

// sortKeysOf returns the same for each view that can be sorted.
func sortKeysOf(t tab) []string {
	switch t {
	case tabCleanup:
		return []string{"name", "why", "answer", "last", "source"}
	case tabArchive:
		return []string{"name", "address", "jump", "tags", "user", "source", "archived"}
	}
	return sortKeys
}

// order returns the column that sorts a view, and whether it does so backwards.
func (m *model) order(t tab) (column int, descending bool) {
	by := state.Order{Sort: m.sort, Descending: m.descending}
	if t != tabHosts {
		by = m.orders[t]
	}
	column = slices.Index(sortKeysOf(t), by.Sort)
	switch {
	case column >= 0:
		return column, by.Descending
	case t == tabCleanup: // what is the most likely to be of no use
		return slices.Index(sortKeysOf(t), "why"), false
	case t == tabArchive: // somebody who wants to undo something looks for the newest
		return slices.Index(sortKeysOf(t), "archived"), true
	}
	return 0, by.Descending
}

// sortColumn returns the column that sorts the host list, the first by default.
func (m *model) sortColumn() int { column, _ := m.order(tabHosts); return column }

// sortTime returns what sorts a column with times, because their texts do not.
func (m *model) sortTime(t tab, key string, row int) time.Time {
	switch {
	case t == tabArchive:
		return m.archive.hosts[row].Archived
	case t == tabCleanup && key == "answer":
		return m.cleanup.rows[row].record.Answered
	case t == tabCleanup:
		return m.cleanup.rows[row].last
	}
	return m.lastTime(row)
}

// sortRows orders rows by the chosen column. Empty cells come last in both
// directions, and equal ones stay in the order of their names.
func (m *model) sortRows(t tab, rows []int, cells [][]string) {
	column, descending := m.order(t)
	key := sortKeysOf(t)[column]
	slices.SortStableFunc(rows, func(a, b int) int {
		x, y := cells[a][column], cells[b][column]
		c := 0
		switch {
		case x == "" || y == "":
			return strings.Compare(y, x) // the empty one is last
		case key == "why":
			c = m.cleanup.rows[a].rank() - m.cleanup.rows[b].rank()
		case key == "last", key == "answer", key == "archived":
			c = m.sortTime(t, key, a).Compare(m.sortTime(t, key, b))
		default:
			c = natural.Compare(x, y)
		}
		if descending {
			c = -c
		}
		return c
	})
}

// sortBy sorts the view by a column, or turns the direction if it already does.
func (m *model) sortBy(column int) {
	t := m.tab
	row, had := m.selected()
	now, descending := m.order(t)
	key := sortKeysOf(t)[column]
	// The newest one is the one to look for, so it comes first. Who cleans up looks for
	// the oldest.
	descending = column == now && !descending || column != now && (key == "last" && t == tabHosts || key == "archived")
	if t == tabHosts {
		m.sort, m.descending = key, descending
	} else {
		m.setOrder(t, state.Order{Sort: key, Descending: descending})
	}
	m.toRow(row, had)
	m.saveView()
}

func (m *model) setOrder(t tab, by state.Order) {
	if m.orders == nil {
		m.orders = map[tab]state.Order{}
	}
	m.orders[t] = by
}

// toRow puts the cursor on a row after others have moved or are hidden, or at the top if
// it is hidden itself.
func (m *model) toRow(row int, had bool) {
	m.cursor[m.tab], m.offset[m.tab] = 0, 0
	if pos := slices.Index(m.visible(m.tab), row); had && pos >= 0 {
		m.cursor[m.tab] = pos
	}
	m.clamp()
}

func (m *model) sortMenu() *menu {
	d := &menu{
		title:  i18n.T("Sort by"),
		enter:  i18n.T("sort, again turns the order"),
		stay:   true,
		reopen: m.sortMenu,
	}
	for i, name := range m.header(m.tab) {
		d.items = append(d.items, menuItem{label: name, run: func() tea.Cmd { m.sortBy(i); return nil }})
	}
	return d
}

// saveView remembers filter, sorting and whether the details are open for the next start.
func (m *model) saveView() {
	if m.stateFile == "" {
		return
	}
	v := state.View{Sort: m.sort, Descending: m.descending, NoDetails: m.noDetails, Cleanup: m.orders[tabCleanup], Archive: m.orders[tabArchive]}
	if err := state.Save(m.stateFile, m.path, v); err != nil {
		m.say(i18n.Tf("The view could not be saved: %v", err), true)
	}
}

// loadView restores them.
func (m *model) loadView(file string) {
	m.stateFile = file
	v := state.Load(file, m.path)
	m.sort, m.descending, m.noDetails = v.Sort, v.Descending, v.NoDetails
	m.setOrder(tabCleanup, v.Cleanup)
	m.setOrder(tabArchive, v.Archive)
}

// pruneFilter drops values that no row has any more, for example of a removed list. They
// would hide every row and be missing in the menu.
func (m *model) pruneFilter(t tab) {
	filter := m.filterOf(t)
	if len(filter) == 0 {
		return
	}
	fields := m.fieldsOf(t)
	for key, wanted := range filter {
		var values []string
		if i := slices.IndexFunc(fields, func(f field) bool { return f.key == key }); i >= 0 {
			for _, row := range m.rowsOf(t) {
				values = append(values, fields[i].values(row)...)
			}
		}
		wanted = slices.DeleteFunc(wanted, func(v string) bool { return !containsFold(values, v) })
		if filter[key] = wanted; len(wanted) == 0 {
			delete(filter, key)
		}
	}
}
