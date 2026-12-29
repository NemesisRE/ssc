package tui

import (
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/state"
)

// A date in German does not sort by its text.
func TestSortByLast(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })
	m := start(t, 130, 30)
	i18n.SetLanguage("de")
	first, second := m.survey.Hosts[0].Name, m.survey.Hosts[1].Name
	m.last = state.Log{
		first:  {time.Date(2026, 11, 30, 8, 0, 0, 0, time.Local)},
		second: {time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)},
	}
	if got := m.lastConnected(1); got != "01.12.2026 08:00" {
		t.Errorf("%q", got)
	}
	column := len(sortKeys) - 1
	for _, want := range [][]string{{second, first}, {first, second}} { // the newest first, then the oldest
		m.sortBy(column)
		rows := m.visible(tabHosts)
		if a, b := m.survey.Hosts[rows[0]].Name, m.survey.Hosts[rows[1]].Name; a != want[0] || b != want[1] {
			t.Errorf("%s, %s instead of %v", a, b, want)
		}
	}
}
