package tui

import (
	"slices"

	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/reach"
)

// The import view can check its hosts, and then selects those that answer. The
// dot in front of a row is the result, the colour of the row is the selection.

func (r importRow) target() reachTarget {
	return reachTarget{name: r.Address, names: []string{r.Address}, settings: r.settings}
}

func (m *model) importState(r importRow) reach.State {
	return m.reach.results[r.target().target()].State
}

// pickReachable selects the hosts that answer, except where the user has decided.
func (m *model) pickReachable() {
	if m.target() != "" {
		return // others would see what goes there, so the user picks it
	}
	for i, r := range m.imports.rows {
		// Patterns for domains do not apply to a bare address.
		if !r.decided {
			m.imports.rows[i].picked = r.Full() && !r.archived && m.importState(r) == reach.Up
		}
	}
}

// pickNext selects the visible hosts that answer, then all, then none.
func (m *model) pickNext() {
	rows := slices.DeleteFunc(m.visible(m.tab), func(i int) bool { return m.imports.rows[i].archived })
	up, picked, same := 0, 0, true
	for _, i := range rows {
		r := m.imports.rows[i]
		answers := m.importState(r) == reach.Up
		if answers {
			up++
		}
		if r.picked {
			picked++
		}
		same = same && r.picked == answers
	}
	for _, i := range rows {
		r := &m.imports.rows[i]
		r.decided = true
		switch {
		case picked == len(rows):
			r.picked = false
		case up == 0 || same:
			r.picked = true
		default:
			r.picked = m.importState(*r) == reach.Up
		}
	}
}

// pickedUnchecked counts selected hosts that are not known to answer.
func (m *model) pickedUnchecked() int {
	n := 0
	for _, r := range m.imports.rows {
		if r.picked && m.importState(r) != reach.Up {
			n++
		}
	}
	return n
}

// hasDots reports whether a dot in front of every row shows if the host answers.
func (m *model) hasDots() bool { return m.tab == tabHosts || m.tab == tabCleanup || m.tab.picks() }

func (m *model) rowTarget(row int) reachTarget {
	if m.tab.picks() {
		return m.imports.rows[row].target()
	}
	if m.tab == tabCleanup {
		row = m.cleanup.rows[row].host
	}
	return m.hostTargets(row)[0]
}

// pickMark is the box in front of everything of which several can be selected. It also works
// without colours and in the current row.
func pickMark(picked bool) string {
	switch {
	case picked && draw.NerdFont:
		return draw.IconPicked + " "
	case draw.NerdFont:
		return draw.IconOpen + " "
	case picked:
		return "■ "
	}
	return "□ "
}

// radioMark is in front of values of which only one can be selected. It also works
// without colours and in the current row.
func radioMark(picked bool) string {
	if picked {
		return "◉ "
	}
	return "○ "
}

// pickLook gives the box its colour.
func pickLook(picked bool) lipgloss.Style {
	if picked {
		return draw.Accent
	}
	return draw.Dim
}
