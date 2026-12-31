package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/state"
)

func TestCountActivity(t *testing.T) {
	now := time.Date(2026, 12, 29, 0, 30, 0, 0, time.Local)
	ago := func(days ...int) (out []time.Time) {
		for _, d := range days {
			out = append(out, now.AddDate(0, 0, -d))
		}
		return out
	}
	for _, c := range []struct {
		times         []time.Time
		since, width  int
		days, unknown int
		bars          []int
	}{
		{ago(0, 0), 0, 5, 1, 4, []int{2}},
		{append(ago(1), now.Add(-time.Hour)), 1, 5, 1, 3, []int{2, 0}}, // an hour ago was yesterday
		{ago(4, 0), 4, 5, 1, 0, []int{1, 0, 0, 0, 1}},
		{ago(5, 1, 0), 5, 5, 2, 2, []int{1, 0, 2}},
		{ago(-3), 0, 2, 1, 1, []int{1}}, // from a wrong clock
		{ago(500, 364, 7, 6), 900, 53, 7, 0, append(append([]int{1}, make([]int, 50)...), 1, 1)},
	} {
		a := countActivity(c.times, now.AddDate(0, 0, -c.since), now, c.width)
		if a.days != c.days || a.unknown != c.unknown || !slices.Equal(a.bars, c.bars) {
			t.Errorf("%+v: got %+v", c, a)
		}
	}
}

// All names count together, the bars leave room for the rest, and a host without connections still shows the section and its empty chart.
func TestActivity(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })
	m := start(t, 140, 50)
	now := time.Date(2026, 12, 29, 13, 37, 0, 0, time.Local)
	m.now = func() time.Time { return now }
	host := &m.survey.Hosts[m.visible(tabHosts)[0]]
	host.Aliases = []string{"another-name"}
	see := func(want ...string) {
		t.Helper()
		s := screen(m)
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Errorf("no %q:\n%s", w, s)
			}
		}
	}
	see("Activity", "never", "Connections   0", "····", "6 weeks", "today")
	i18n.SetLanguage("de")
	see("Aktivität", "nie", "Verbindungen  0")
	i18n.SetLanguage("en")

	m.last = state.Log{"other": {now.AddDate(0, 0, -20)}}
	see("never", "0 since 2026-12-09", "····", "6 weeks", "today")

	m.last = state.Log{
		strings.ToLower(host.Name):       {now.AddDate(0, 0, -20), now.AddDate(0, 0, -1)},
		strings.ToLower(host.Aliases[0]): {now},
		"other":                          {now.AddDate(0, 0, -30)},
	}
	see("Activity", "today, 13:37", "3 since 2026-11-29", "··········          █", "6 weeks", "3 weeks")
	i18n.SetLanguage("de")
	see("Aktivität", "heute, 13:37", "3 seit 29.11.2026", "6 Wochen")
	i18n.SetLanguage("en")

	for height := 50; height > 12; height-- {
		m.height = height
		if fits := len(m.detailWith(noActivity)) < m.rowsHeight(); fits != (m.buttons().y >= 0) {
			t.Errorf("height %d: the activity pushes something out:\n%s", height, screen(m))
		} else if fits {
			see("today, 13:37")
		}
	}
	m.height = 50

	m.last = state.Log{strings.ToLower(host.Name): {now.AddDate(-2, 0, 0)}}
	see("2024-12-29 13:37", "0 in the last year", "1 year", "6 months", "today")
}

func TestPeriod(t *testing.T) {
	for days, want := range map[int]string{1: "1 day", 13: "13 days", 20: "3 weeks", 41: "6 weeks", 60: "2 months", 184: "6 months", 369: "1 year"} {
		if got := period(days); got != want {
			t.Errorf("%d: %q", days, got)
		}
	}
	for _, width := range []int{1, 10, 20, 41} {
		if s := scale(width, "6 weeks", "3 weeks", "today"); width > 20 && ansi.StringWidth(s) != width {
			t.Errorf("%d: %q", width, s)
		}
	}
}
