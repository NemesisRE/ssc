package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// languageMenu offers all languages, each under its own name.
func (m *model) languageMenu() *menu {
	d := &menu{title: i18n.T("Language"), help: menuHelp()}
	add := func(label, lang string) {
		d.items = append(d.items, menuItem{label: label, run: func() tea.Cmd {
			m.setLanguage(lang)
			return nil
		}})
	}
	add(i18n.T("Same as the system"), "")
	for _, lang := range i18n.Languages() {
		add(i18n.Name(lang), lang)
	}
	return d
}

func (m *model) setLanguage(lang string) {
	if m.settings == "" {
		m.say(i18n.T("There is no folder for the settings"), true)
		return
	}
	if err := config.SetLanguage(m.settings, lang); err != nil {
		m.say(oneLine(err.Error()), true)
		return
	}
	m.settingsErr = ""
	i18n.Use(lang)
	if i18n.Overridden() {
		m.say(i18n.Tf("Saved in %s, but SSC_LANG is set and wins", m.settings), true)
		return
	}
	m.say(i18n.Tf("Language saved in %s", m.settings), false)
}
