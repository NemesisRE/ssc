package tui

import (
	"image/color"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
)

// The import view can check its hosts, and then selects those that answer. The
// whole row shows the result, because the mark in front of it is the selection.

func (r importRow) target() reachTarget { return reachTarget{r.Address, r.settings} }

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
			m.imports.rows[i].picked = r.Full() && m.importState(r) == reach.Up
		}
	}
}

// pickNext selects the visible hosts that answer, then all, then none.
func (m *model) pickNext() {
	rows := m.visible(tabImport)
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

// reachWord says in a column what the colour of the row means.
func (m *model) reachWord(r importRow) string {
	if m.reach.waiting[r.Address] {
		return "…"
	}
	result, checked := m.reach.results[r.target().target()]
	switch {
	case !checked:
		return ""
	case result.State == reach.Up:
		return i18n.T("yes")
	case result.State == reach.Down:
		return i18n.T("no")
	}
	return i18n.T("unknown")
}

// rowLook is the colour behind a row, nil for the usual one.
type rowLook struct {
	back, cursor color.Color
	quiet        bool // no colours for the columns
}

func (m *model) importLook(r importRow) rowLook {
	if m.reach.waiting[r.Address] {
		return rowLook{}
	}
	switch m.importState(r) {
	case reach.Up:
		return rowLook{back: upBack, cursor: good.GetForeground()}
	case reach.Down:
		return rowLook{back: downBack, cursor: bad.GetForeground(), quiet: true}
	}
	return rowLook{}
}
