package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/tags"
)

// production are the hosts of a question that have one of the tags for production systems.
// If the question is about several hosts, they are left out until the user includes them,
// because one among many is easily overlooked. Who chooses a single host knows which one.
type production struct {
	tags     []string            // in the order of the hosts
	hosts    map[string][]string // by tag
	count    int
	asks     bool // there is a box to include them
	included bool
}

// productionAmong looks at hosts that could be used now. chosen is how many the user has
// selected.
func (m *model) productionAmong(names []string, chosen int, included bool) production {
	p := production{hosts: map[string][]string{}, included: included}
	for _, name := range names {
		tag := m.productionTag(name)
		if tag == "" {
			continue
		}
		if p.hosts[tag] == nil {
			p.tags = append(p.tags, tag)
		}
		p.hosts[tag] = append(p.hosts[tag], name)
		p.count++
	}
	p.asks = p.count > 0 && chosen > 1
	return p
}

// productionTag is the tag that makes a host a production system, also one from a pattern or
// a shared list. ENV:prod and ENV::prod look the same in the details, so both count.
func (m *model) productionTag(name string) string {
	for i, h := range m.survey.Hosts {
		if h.Name != name {
			continue
		}
		for _, text := range m.tagsOf(i) {
			if m.isProduction(text) {
				return text
			}
		}
	}
	return ""
}

// isProduction reports whether a tag marks production systems.
func (m *model) isProduction(text string) bool {
	t := tags.Parse(text)
	return slices.ContainsFunc(m.own.Production(), func(want string) bool {
		w := tags.Parse(want)
		return strings.EqualFold(w.Group, t.Group) && strings.EqualFold(w.Value, t.Value)
	})
}

// leavesOut reports whether the user has not included the host.
func (p production) leavesOut(name string) bool {
	if !p.asks || p.included {
		return false
	}
	for _, hosts := range p.hosts {
		if slices.Contains(hosts, name) {
			return true
		}
	}
	return false
}

func (p production) label() string {
	return i18n.Count(p.count, "Include %d production system", "Include %d production systems", p.count)
}

// box lets the user include them. ask opens the question again.
func (p production) box(m *model, ask func(included bool) tea.Cmd) menuItem {
	return toggle(p.included, p.label(), func() tea.Cmd {
		cmd := ask(!p.included)
		m.menu.redone = true
		m.menu.cursor = max(0, slices.IndexFunc(m.menu.items, func(it menuItem) bool { return it.toggle }))
		return cmd
	})
}

// show names them, before everything else in the question.
func (p production) show(section func(title string, look lipgloss.Style, texts ...string)) {
	if p.count == 0 {
		return
	}
	title := i18n.T("Production systems")
	if p.asks && !p.included {
		title = i18n.T("Left out, because they are production systems")
	}
	var lines []string
	for _, tag := range p.tags {
		lines = append(lines, tag+":", "  "+strings.Join(p.hosts[tag], ", "))
	}
	section(title, draw.Warn, lines...)
}
