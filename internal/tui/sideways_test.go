package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSideways(t *testing.T) {
	m := start(t, 60, 20)
	title := func() string { return strings.Split(screen(m), "\n")[m.layout().head] }
	first := title()
	if !strings.Contains(first, "›") || strings.Contains(first, "‹") || strings.Contains(first, "LAST") {
		t.Fatalf("the titles must show that there is more on the right: %q", first)
	}
	for range 20 {
		press(m, "right")
	}
	last := title()
	for _, want := range []string{"NAME", "‹", "LAST"} {
		if !strings.Contains(last, want) {
			t.Errorf("%q is missing at the right end: %q", want, last)
		}
	}
	if strings.Contains(last, "›") {
		t.Errorf("there is nothing more on the right: %q", last)
	}
	if !strings.Contains(screen(m), "web01_example") {
		t.Error("the names must stay")
	}
	for i, l := range strings.Split(screen(m), "\n") {
		if ansi.StringWidth(l) > 60 {
			t.Errorf("line %d is too wide: %q", i, l)
		}
	}
	steps := m.side[tabHosts]
	if press(m, "h"); m.side[tabHosts] != steps-1 {
		t.Errorf("h leads to step %d, want %d", m.side[tabHosts], steps-1)
	}
	if press(m, "l"); title() != last {
		t.Errorf("l must lead back: %q", title())
	}

	// The titles sort where they are now, and the arrows work with the mouse.
	before, _, _ := strings.Cut(last, "LAST")
	m.click(ansi.StringWidth(before), m.layout().head)
	if column, _ := m.order(tabHosts); column != len(m.header(tabHosts))-1 {
		t.Errorf("a click on the last title sorts by column %d", column)
	}
	for range 20 {
		if before, _, more := strings.Cut(title(), "‹"); more {
			m.click(ansi.StringWidth(before), m.layout().head)
		}
	}
	if m.side[tabHosts] != 0 {
		t.Errorf("the left arrow leads to step %d", m.side[tabHosts])
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, Mod: tea.ModShift})
	if m.side[tabHosts] != 1 {
		t.Error("the wheel with Shift goes sideways")
	}

	// With enough room there is nowhere to go.
	m.Update(tea.WindowSizeMsg{Width: 300, Height: 20})
	if s := title(); strings.ContainsAny(s, "‹›") || m.side[tabHosts] != 0 {
		t.Errorf("everything fits: %q", s)
	}
}

// Every cell of every column must be visible at some step.
func TestSidewaysStops(t *testing.T) {
	for _, full := range [][]int{{10, 30, 12, 9}, {90, 20}, {10, 200, 5}, {5, 5, 5, 5, 5, 5, 5, 5, 5}} {
		for room := 12; room < 100; room += 7 {
			rows := [][]string{make([]string, len(full))}
			end := 0
			for i, w := range full {
				rows[0][i] = strings.Repeat("x", w)
				end += w + columnGap
			}
			fixed := 0
			if full[0]+columnGap <= room/2 {
				fixed = full[0] + columnGap
			}
			fitted := columnWidths(make([]string, len(full)), rows, room)
			stops := sidewaysStops(fitted, full, fixed, room)
			seen := fixed                       // everything before this has been visible
			if len(stops) > 0 && stops[0] > 0 { // without a step, these columns are complete
				seen = tableWidth(fitted)
			}
			for _, at := range stops {
				if fixed+at > seen {
					t.Errorf("%v in %d: the step to %d skips cells from %d on", full, room, at, seen)
				}
				seen = max(seen, at+room)
			}
			if len(stops) > 0 && seen < end-columnGap {
				t.Errorf("%v in %d: ends at %d of %d", full, room, seen, end)
			}
		}
	}
}

func TestSidewaysInMenu(t *testing.T) {
	m := start(t, 40, 20)
	long := "begin " + strings.Repeat("-", 60) + " end"
	m.openMenu(&menu{title: "Test", items: []menuItem{{label: long}, {label: "short"}}})
	if s := screen(m); !strings.Contains(s, "begin") || strings.Contains(s, " end") {
		t.Fatalf("the beginning comes first:\n%s", s)
	}
	for range 20 {
		press(m, "l")
	}
	if s := screen(m); !strings.Contains(s, " end") {
		t.Errorf("the end is missing:\n%s", s)
	}
	press(m, "left", "left", "left", "left", "left", "left")
	if s := screen(m); !strings.Contains(s, "begin") {
		t.Errorf("no way back:\n%s", s)
	}
}
