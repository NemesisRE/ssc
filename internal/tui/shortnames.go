package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// askShortNames shows what a second pass changes before ssc turns it on.
func (m *model) askShortNames() {
	n := m.survey.ShortNames
	switch {
	case n == nil:
		m.say(i18n.T("Short names already get the settings of their full names"), false)
		return
	case len(n.Loops) > 0:
		m.say(i18n.Tf("First set ProxyJump none for %s, or it would lead to itself", strings.Join(n.Loops, ", ")), true)
		return
	case n.File == "":
		m.say(i18n.T("No Include covers a folder next to your config. Add this line to it yourself: Match final all"), true)
		return
	}
	d := &menu{title: i18n.T("Treat short names like full names"), help: menuHelp()}
	d.items = append(
		d.items,
		menuItem{label: i18n.Tf("Create %s", n.File), run: func() tea.Cmd {
			if err := n.Enable(); err != nil {
				m.say(i18n.Tf("The file could not be created: %v", err), true)
				return nil
			}
			return m.load(true)
		}},
		menuItem{label: i18n.T("Cancel"), run: func() tea.Cmd { return nil }},
		menuItem{label: "", heading: true},
		menuItem{label: i18n.Tf("Hosts that change: %d", len(n.Changes)), heading: true},
	)
	const shown = 10
	for i, c := range n.Changes {
		if i == shown {
			d.items = append(d.items, menuItem{label: "  " + i18n.Tf("and %d more", len(n.Changes)-shown), heading: true})
			break
		}
		d.items = append(d.items, menuItem{label: "  " + c.Name + ": " + strings.Join(c.Options, ", "), heading: true})
	}
	m.openMenu(d)
}

func (m *model) hasShortNameProblem() bool {
	return m.survey != nil && slices.ContainsFunc(m.survey.Problems, func(p sshconfig.Problem) bool {
		return p.Kind == sshconfig.ShortNamesDiffer
	})
}
