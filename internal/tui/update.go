package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/release"
)

// updates knows the releases that are newer than the running program.
type updates struct {
	build  release.Build
	source release.Source
	newer  []release.Release
}

type releasesMsg struct {
	list  []release.Release
	err   error
	asked bool // by the user
}

// checkUpdates looks for a new version once a day, in the background.
func (m *model) checkUpdates() tea.Cmd {
	u := &m.updates
	if !u.build.Known() || !m.own.ChecksUpdates() {
		return nil
	}
	list, old := u.source.Kept(m.now())
	if u.newer = u.build.Newer(list); !old {
		return nil
	}
	return m.askReleases(false)
}

func (m *model) askReleases(asked bool) tea.Cmd {
	source, now := m.updates.source, m.now()
	return func() tea.Msg {
		list, err := source.Ask(m.ctx, now)
		return releasesMsg{list: list, err: err, asked: asked}
	}
}

// gotReleases stays silent without a network, unless the user has asked.
func (m *model) gotReleases(msg releasesMsg) {
	if msg.err != nil {
		if msg.asked {
			m.say(i18n.Tf("Cannot look for a new version: %s", oneLine(msg.err.Error())), true)
		}
		return
	}
	m.updates.newer = m.updates.build.Newer(msg.list)
	switch newer := len(m.updates.newer) > 0; {
	case msg.asked && newer && m.menu == nil && m.form == nil && m.prompt == nil:
		m.status = ""
		m.openMenu(m.updateMenu())
	case msg.asked && !newer:
		m.say(i18n.Tf("ssc %s is the newest version", m.updates.build.Version), false)
	case newer && m.status == "":
		m.say(i18n.Tf("New: %s, details with U", m.updateTitle()), false)
	}
}

// showUpdates tells what is new, and asks first if nothing is known.
func (m *model) showUpdates() tea.Cmd {
	switch {
	case !m.updates.build.Known():
		m.say(i18n.T("This ssc was built from the source, there is no version to compare"), false)
	case len(m.updates.newer) > 0:
		m.openMenu(m.updateMenu())
	default:
		m.say(i18n.T("Looking for a new version …"), false)
		return m.askReleases(true)
	}
	return nil
}

func releaseName(r release.Release) string {
	if r.Preview() {
		return i18n.T("preview")
	}
	return r.Tag
}

// updateTitle names the newest one. A release counts more than a preview.
func (m *model) updateTitle() string { return releaseName(m.updates.newer[0]) }

func (m *model) updateMenu() *menu {
	d := &menu{title: i18n.T("New version of ssc"), dialog: true, items: []menuItem{cancelItem()}}
	d.items[0].label = i18n.T("Close")
	if m.own.ChecksUpdates() {
		d.items = append(d.items, menuItem{label: i18n.T("Do not look for new versions anymore"), run: func() tea.Cmd {
			m.set("check_updates", false)
			return nil
		}})
	}
	note := func(text string) { d.items = append(d.items, menuItem{label: text, heading: true}) }
	note("")
	note(i18n.Tf("Here: %s", m.updates.build.Version))
	for _, r := range m.updates.newer {
		note(i18n.Tf("New: %s", releaseName(r)+", "+r.Date.In(time.Local).Format(time.DateOnly)))
		note("  " + r.URL())
	}
	return d
}

// updatePieces is the notice at the right end of the line with the views, a short
// one if there is not enough room.
func (m *model) updatePieces(room int) []piece {
	if len(m.updates.newer) == 0 {
		return nil
	}
	out := []piece{{text: " U ", style: accent, key: char('U')}, {text: i18n.Tf("New: %s", m.updateTitle()) + " ", style: good, key: char('U')}}
	if piecesWidth(out) > room {
		out[1].text = "↑ "
	}
	return out
}

// updateRoom is what the views leave free for the notice.
func (m *model) updateRoom() int { return piecesWidth(m.updatePieces(0)) }

// withUpdate fills a line up to the width, with the notice at its end.
func (m *model) withUpdate(line []piece, width int) []piece {
	update := m.updatePieces(width - piecesWidth(line))
	return append(padPieces(line, width-piecesWidth(update)), update...)
}
