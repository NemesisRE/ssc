package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/archive"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/theme"
)

func TestSideways(t *testing.T) {
	m := start(t, 60, 20)
	title := func() string { return strings.Split(screen(m), "\n")[m.layout().head] }
	first := title()
	if !strings.Contains(first, "›") || strings.Contains(first, "‹") || strings.Contains(first, "LAST") {
		t.Fatalf("the titles must show that there is more on the right: %q", first)
	}
	for range 20 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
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
	if m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}); m.side[tabHosts] != steps-1 {
		t.Errorf("Shift and ← lead to step %d, want %d", m.side[tabHosts], steps-1)
	}
	if m.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}); title() != last {
		t.Errorf("Shift and → must lead back: %q", title())
	}

	// The titles sort where they are now, and the arrows work with the mouse.
	before, _, _ := strings.Cut(last, "LAST")
	m.click(ansi.StringWidth(before), m.layout().head, false)
	if column, _ := m.order(tabHosts); column != len(m.header(tabHosts))-1 {
		t.Errorf("a click on the last title sorts by column %d", column)
	}
	for range 20 {
		if before, _, more := strings.Cut(title(), "‹"); more {
			m.click(ansi.StringWidth(before), m.layout().head, false)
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

func TestFitColumnWidthsAndTags(t *testing.T) {
	t.Cleanup(func() { draw.Use("", "", false) })

	// Columns expand beyond maxCellWidth into spare space.
	full := []int{10, 60, 8}
	got := fitColumnWidths(full, nil, 82) // 10+60+8+4 gaps = 82
	if got[0] != 10 || got[1] != 60 || got[2] != 8 {
		t.Errorf("spare room not used: got %v, want %v", got, full)
	}

	// Caps keep trailing columns visible on medium widths, while spare room expands capped columns.
	hostFull := []int{10, 15, 6, 30, 5, 10, 4}
	caps := []int{0, 0, 0, 7, 0, 0, 0}
	medium := fitColumnWidths(hostFull, caps, 63) // 10+15+6+7+5+10+4+12=69 -> drops LAST(4+2=6) -> 63
	if medium[5] == 0 || medium[3] != 7 {
		t.Errorf("tag cap failed to keep SOURCE visible at width 63: %v", medium)
	}
	wide := fitColumnWidths(hostFull, caps, 100)
	if wide[3] != 30 || wide[6] != 4 {
		t.Errorf("spare room did not expand tags while keeping LAST: %v", wide)
	}

	// tagPieces and tagCell handle empty, single, fit, partial +N, tiny room, wide runes, broken, current, and retro.
	if got := tagPieces(nil, 20); got != nil {
		t.Errorf("empty tags = %v", got)
	}
	for _, list := range [][]string{
		{"ENV::prod"},
		{"ENV::prod", "SVC:web", "Role:db"},
		{"ENV::日本語", "SVC:ウェブ"},
	} {
		for _, room := range []int{0, 1, 2, 4, 6, 8, 12, 20, 40} {
			pieces := tagPieces(list, room)
			if w := draw.Width(pieces); w > room {
				t.Errorf("tags %v room %d: width %d > %d", list, room, w, room)
			}
		}
	}
	if s := ansi.Strip(tagCell([]string{"ENV::prod", "SVC:web", "Role:db"}, 11, false, false)); !strings.HasPrefix(s, "prod +2") {
		t.Errorf("expected compact +2, got %q", s)
	}
	if s := ansi.Strip(tagCell([]string{"ENV::prod", "SVC:web", "Role:db"}, 12, false, false)); !strings.HasPrefix(s, "prod, web +1") {
		t.Errorf("expected partial +1, got %q", s)
	}
	if s := ansi.Strip(tagCell([]string{"ENV::prod", "SVC:web", "Role:db"}, 20, false, false)); !strings.HasPrefix(s, "prod, web, db") {
		t.Errorf("expected all tags, got %q", s)
	}
	if s := ansi.Strip(tagCell([]string{"ENV::prod", "SVC:web"}, 6, false, false)); !strings.HasPrefix(s, "pr… +1") {
		t.Errorf("expected truncated first +1, got %q", s)
	}
	if s := ansi.Strip(tagCell([]string{"ENV::prod", "SVC:web"}, 1, false, false)); !strings.HasPrefix(s, "…") {
		t.Errorf("expected ellipsis in room 1, got %q", s)
	}
	if got := tagCell([]string{"ENV::prod", "SVC:web"}, 12, true, false); !strings.Contains(ansi.Strip(got), "prod, web") {
		t.Errorf("broken tag cell = %q", ansi.Strip(got))
	}
	draw.Use(theme.Retro, "", false)
	if got := tagCell([]string{"ENV::prod", "SVC:web"}, 12, false, true); !strings.Contains(ansi.Strip(got), "prod, web") {
		t.Errorf("retro current tag cell = %q", ansi.Strip(got))
	}
	draw.Use("", "", false)

	// Archive tab renders multiple tags when room allows.
	m := start(t, 160, 30)
	m.archive.hosts = []archive.Host{{Name: "old01", Address: "old01.example.com", Tags: []string{"ENV::prod", "SVC:web"}, Archived: time.Date(2026, 12, 29, 10, 0, 0, 0, time.Local)}}
	m.show(tabArchive)
	if s := screen(m); !strings.Contains(s, "prod, web") {
		t.Errorf("archive tab should show multiple tags:\n%s", s)
	}
}
