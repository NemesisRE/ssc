package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/keyboard"
	"github.com/NemesisRE/ssc/internal/theme"
)

func styleName(id string) string {
	switch id {
	case theme.Frames:
		return i18n.T("Frames")
	case theme.P10k:
		return i18n.T("Segments like p10k")
	case theme.Titled:
		return i18n.T("Titles in the frames")
	case theme.Cards:
		return i18n.T("Areas without lines")
	case theme.Pills:
		return i18n.T("Round capsules")
	case theme.Retro:
		return i18n.T("Like in DOS times")
	}
	return i18n.T("Plain")
}

// settingsMenu changes ssc's own settings. A change shows at once.
func (m *model) settingsMenu() *menu {
	d := &menu{title: i18n.T("Settings"), stay: true, reopen: m.settingsMenu}
	group := func(title string) { d.items = append(d.items, menuItem{label: title, heading: true}) }
	add := func(on bool, label, key string, value any) {
		d.items = append(d.items, choice(on, label, func() tea.Cmd {
			m.set(key, value)
			return nil
		}))
	}
	group(i18n.T("Theme"))
	for _, id := range theme.Styles() {
		add(id == draw.Style, styleName(id), "theme", id)
	}
	group(i18n.T("Icons and arrows, need a Nerd Font"))
	add(!draw.NerdFont, i18n.T("off"), "nerd_font", false)
	add(draw.NerdFont, i18n.T("on"), "nerd_font", true)
	group(i18n.T("Check by itself which hosts can be reached"))
	add(!m.own.ChecksReachability(), i18n.T("off"), "check_reachability", false)
	add(m.own.ChecksReachability(), i18n.T("on"), "check_reachability", true)
	group(i18n.T("Ask GitHub once a day for a new version"))
	add(!m.own.ChecksUpdates(), i18n.T("off"), "check_updates", false)
	add(m.own.ChecksUpdates(), i18n.T("on"), "check_updates", true)
	group(i18n.T("Suggest hosts to clean up without an answer or a connection for"))
	days := []int{30, 90, 180, 365}
	if now := m.own.UnusedAfter(); !slices.Contains(days, now) {
		days = append(days, now)
	}
	for _, n := range days {
		add(n == m.own.UnusedAfter(), i18n.Count(n, "%d day", "%d days", n), "unused_after_days", n)
	}
	group(i18n.T("Time that a snippet may take on a host"))
	seconds, limit := []int{30, 60, 300, 900}, int(m.own.SnippetTimeout().Seconds())
	if !slices.Contains(seconds, limit) {
		seconds = append(seconds, limit)
	}
	for _, n := range seconds {
		add(n == limit, limitText(n), "snippet_timeout", n)
	}
	for _, light := range []bool{false, true} {
		group(map[bool]string{false: i18n.T("Dark colors"), true: i18n.T("Light colors")}[light])
		for _, s := range theme.Schemes() {
			if s.Light == light {
				add(s.ID == theme.Find(m.own.ColorTheme).ID, s.Name, "color_theme", s.ID)
			}
		}
	}
	group(i18n.T("Language"))
	add(m.own.Language == "", i18n.T("Same as the system"), "language", "")
	for _, lang := range i18n.Languages() {
		add(m.own.Language == lang, i18n.Name(lang), "language", lang)
	}
	return d
}

// set changes a setting now and in the file.
func (m *model) set(key string, value any) {
	if m.settings == "" {
		m.say(i18n.T("There is no folder for the settings"), true)
		return
	}
	if err := config.Set(m.settings, key, value); err != nil {
		m.say(oneLine(err.Error()), true)
		return
	}
	own, err := config.Load(m.settings)
	m.settingsErr = ""
	m.use(own)
	m.findSuspects()
	m.clamp()
	switch {
	case err != nil: // something else in the file
		m.settingsErr = oneLine(err.Error())
		m.say(m.settingsErr, true)
	case key == "language" && i18n.Overridden():
		m.say(i18n.Tf("Saved in %s, but SSC_LANG is set and wins", m.settings), true)
	default:
		m.say(i18n.Tf("Saved in %s", m.settings), false)
	}
}

// use follows settings that are new in the file.
func (m *model) use(own config.Config) {
	m.own = own
	if !own.ChecksUpdates() {
		m.updates.newer = nil
	}
	draw.Use(own.Theme, own.ColorTheme, own.NerdFont)
	i18n.Use(own.Language)
	i18n.UseFormats(own.DateFormat, own.TimeFormat)
	m.keyboard = keyboard.New(own.Keyboard)
}
