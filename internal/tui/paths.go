package tui

import (
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/paths"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// pathsMenu shows all files and folders that ssc uses, and copies their paths.
func (m *model) pathsMenu() *menu {
	d := &menu{title: i18n.T("Where ssc keeps its files"), info: true, enter: i18n.T("copy")}
	home, _ := os.UserHomeDir()
	short := func(path string) string { return sshconfig.Clean(fromHome(path, home)) }
	groups, width := paths.All(m.path), 0
	for _, g := range groups {
		for _, e := range g.Entries {
			width = max(width, ansi.StringWidth(short(e.Path)))
		}
	}
	for i, g := range groups {
		if i > 0 {
			d.items = append(d.items, menuItem{heading: true})
		}
		d.items = append(d.items, menuItem{heading: true, pieces: []draw.Piece{{Text: g.Title, Style: draw.Heading}}})
		for _, e := range g.Entries {
			what := e.What
			if e.Missing {
				what = i18n.Tf("%s (not there yet)", what)
			}
			d.items = append(d.items, menuItem{label: draw.Pad(short(e.Path), width+2) + what, run: func() tea.Cmd {
				m.menu = nil
				return m.copyText(sshconfig.Clean(e.Path))
			}})
		}
	}
	d.cursor = 1 // below the first title
	return d
}
