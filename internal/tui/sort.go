package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/state"
)

// sortKeys names the columns of the host list in the state file, in their order.
var sortKeys = []string{"name", "address", "jump", "tags", "user", "source", "last"}

// sortColumn returns the column that sorts the host list, the first by default.
func (m *model) sortColumn() int { return max(0, slices.Index(sortKeys, m.sort)) }

// sortHosts orders rows by the chosen column. Empty cells come last in both
// directions, and equal ones stay in the order of their names.
func (m *model) sortHosts(rows []int, cells [][]string) {
	column := m.sortColumn()
	slices.SortStableFunc(rows, func(a, b int) int {
		x, y := cells[a][column], cells[b][column]
		switch {
		case x == "" || y == "":
			return strings.Compare(y, x) // the empty one is last
		case sortKeys[column] == "last": // its text does not sort by itself
			c := m.lastTime(a).Compare(m.lastTime(b))
			if m.descending {
				c = -c
			}
			return c
		case m.descending:
			return natural.Compare(y, x)
		}
		return natural.Compare(x, y)
	})
}

// sortBy sorts by a column, or turns the direction if it already does.
func (m *model) sortBy(column int) {
	keep, had := m.selectedHost()
	// The newest connection is the one to look for, so it comes first.
	m.descending = (column == m.sortColumn() && !m.descending) || (column != m.sortColumn() && sortKeys[column] == "last")
	m.sort = sortKeys[column]
	m.cursor[tabHosts], m.offset[tabHosts] = 0, 0
	if had {
		m.selectHost(keep.Name)
	}
	m.clamp()
	m.saveView()
}

func (m *model) sortMenu() *menu {
	d := &menu{
		title:  i18n.T("Sort by"),
		enter:  i18n.T("sort, again turns the order"),
		stay:   true,
		reopen: m.sortMenu,
	}
	for i, name := range m.header(tabHosts) {
		d.items = append(d.items, menuItem{label: name, run: func() tea.Cmd { m.sortBy(i); return nil }})
	}
	return d
}

// saveView remembers filter, sorting and whether the details are open for the next start.
func (m *model) saveView() {
	if m.stateFile == "" {
		return
	}
	v := state.View{Sort: m.sort, Descending: m.descending, NoDetails: m.noDetails}
	if err := state.Save(m.stateFile, m.path, v); err != nil {
		m.say(i18n.Tf("The view could not be saved: %v", err), true)
	}
}

// loadView restores them.
func (m *model) loadView(file string) {
	m.stateFile = file
	v := state.Load(file, m.path)
	m.sort, m.descending, m.noDetails = v.Sort, v.Descending, v.NoDetails
}

// pruneFilter drops values that no host has any more, for example of a removed list. They would hide
// every host and be missing in the menu.
func (m *model) pruneFilter() {
	fields := m.fields()
	for key, wanted := range m.filter {
		var values []string
		if i := slices.IndexFunc(fields, func(f field) bool { return f.key == key }); i >= 0 {
			for _, host := range m.hosts() {
				values = append(values, fields[i].values(host)...)
			}
		}
		wanted = slices.DeleteFunc(wanted, func(v string) bool { return !containsFold(values, v) })
		if m.filter[key] = wanted; len(wanted) == 0 {
			delete(m.filter, key)
		}
	}
}
