package tui

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
)

const (
	// activityDays is how far back the activity goes. state.Connections keeps that much.
	activityDays = 365
	// activityBars is the most bars there are, so that a bar is a week in a full year.
	activityBars = 53
	// noActivity instead of a number of rows leaves only the last connection.
	noActivity = -1
)

// activity is how often a host was used in the last time.
type activity struct {
	days    int   // that each bar stands for, today is in the last one
	unknown int   // bars from before ssc has counted
	bars    []int // connections, oldest first
	total   int   // in all bars
}

// countActivity spreads connections over at most width bars. The bars are whole days, as
// few as possible: after some weeks, a year would be almost empty.
func countActivity(times []time.Time, since, now time.Time, width int) activity {
	known := min(max(daysBefore(since, now)+1, 1), activityDays) // with today
	a := activity{days: (known + width - 1) / width}
	a.unknown = width - (known+a.days-1)/a.days
	a.bars = make([]int, width-a.unknown)
	for _, t := range times {
		// A time in the future comes from a clock that was wrong.
		if bar := len(a.bars) - 1 - max(0, daysBefore(t, now))/a.days; bar >= 0 {
			a.bars[bar]++
			a.total++
		}
	}
	return a
}

// daysBefore counts the midnights between two times. Not every day has 24 hours.
func daysBefore(t, now time.Time) int {
	day := func(t time.Time) time.Time {
		y, m, d := t.Local().Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return int(day(now).Sub(day(t)).Hours() / 24)
}

// period says about how long some days are.
func period(days int) string {
	in := func(unit float64) int { return int(math.Round(float64(days) / unit)) }
	switch {
	case days >= 350:
		return i18n.T("1 year")
	case days >= 60:
		return i18n.Count(in(30.4), "%d month", "%d months", in(30.4))
	case days >= 14:
		return i18n.Count(in(7), "%d week", "%d weeks", in(7))
	}
	return i18n.Count(days, "%d day", "%d days", days)
}

// recently is DateTime with a word for the last two days.
func recently(t, now time.Time) string {
	switch daysBefore(t, now) {
	case 0:
		return i18n.Tf("today, %s", i18n.Clock(t))
	case 1:
		return i18n.Tf("yesterday, %s", i18n.Clock(t))
	}
	return i18n.DateTime(t)
}

// activityOf returns the connections to a host in words, their total in the chart, and
// bars with so many rows plus an empty line above. All names of the host count together.
func (m *model) activityOf(host, width, rows int) (count string, total int, chart []string) {
	since, now := m.last.Since(), m.now()
	recorded := !since.IsZero()
	if !recorded {
		since = now
	}
	a := countActivity(m.last.Times(m.survey.Hosts[host].Names()...), since, now, min(width, activityBars))
	switch {
	case !recorded:
		count = "0"
	case daysBefore(since, now) < activityDays:
		count = strconv.Itoa(a.total) + " " + i18n.Tf("since %s", i18n.Date(since))
	default:
		count = strconv.Itoa(a.total) + " " + i18n.T("in the last year")
	}
	// An empty chart too, so that the details of a host without connections have the
	// same height as the others.
	if rows <= 0 {
		return count, a.total, nil
	}
	chart = append([]string{""}, draw.Bars(a.unknown, a.bars, rows, draw.Accent)...)
	bars := a.unknown + len(a.bars)
	return count, a.total, append(chart, draw.Dim.Render(scale(bars, period(bars*a.days), period(bars*a.days/2), i18n.T("today"))))
}

// scale writes one text at the start, one in the middle and one at the end.
func scale(width int, left, middle, right string) string {
	l, m, r := ansi.StringWidth(left), ansi.StringWidth(middle), ansi.StringWidth(right)
	before := (width-m)/2 - l
	after := width - l - before - m - r
	if before < 1 || after < 1 {
		return left + strings.Repeat(" ", max(1, width-l-r)) + right
	}
	return left + strings.Repeat(" ", before) + middle + strings.Repeat(" ", after) + right
}
