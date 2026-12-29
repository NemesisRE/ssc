package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// showsDetails reports whether the details are beside the list.
func (m *model) showsDetails() bool { return m.width >= detailFrom && !m.noDetails }

// toggleDetails opens or closes the details. A narrow window has no room for them
// beside the list, so they open above it.
func (m *model) toggleDetails() {
	if m.width >= detailFrom {
		m.noDetails = !m.noDetails
		m.clamp()
		m.saveView()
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
	d.other = func(name string) (tea.Cmd, bool) {
		if name != "d" {
			return nil, false
		}
		return m.closeMenu(), true
	}
	m.openMenu(d)
}
