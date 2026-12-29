package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/theme"
)

func TestSearchLineHasButtons(t *testing.T) {
	t.Cleanup(func() { draw.Use("", "", false) })
	for _, s := range theme.Styles() {
		for _, size := range [][2]int{{160, 40}, {80, 24}} {
			m := start(t, size[0], size[1])
			draw.Use(s, "", true)
			lines := strings.Split(screen(m), "\n")[m.layout().search:]
			l := lines[0]
			if s == theme.Titled { // the buttons are in the edge below
				l += lines[1]
			}
			at := []int{strings.Index(l, "Search"), strings.Index(l, " of "), strings.Index(l, "Filter"), strings.Index(l, "New host")}
			if at[0] < 0 || !slices.IsSorted(at) {
				t.Errorf("%s %v: search, number and buttons are not in the line: %q", s, size, l)
			}
			if p10k := strings.Contains(l, draw.ArrowLeft); p10k != (s == theme.P10k) {
				t.Errorf("%s: arrow to the left is %v: %q", s, p10k, l)
			}
			// The end of a long search stays visible.
			press(m, "s")
			typed(m, strings.Repeat("a", 200)+"end")
			if l := strings.Split(screen(m), "\n")[m.layout().search]; !strings.Contains(l, "end█") || !strings.Contains(l, "0 of ") {
				t.Errorf("%s %v: the end of the search is missing: %q", s, size, l)
			}
		}
	}
}

func TestSpaceBetweenTabsAndSearch(t *testing.T) {
	t.Cleanup(func() { draw.Use("", "", false) })
	for _, s := range []string{theme.P10k, theme.Plain} {
		for _, height := range []int{40, 26} {
			m := start(t, 130, height)
			draw.Use(s, "", true)
			between := strings.Split(screen(m), "\n")[1]
			if strings.Trim(between, " │") != "" || strings.HasPrefix(between, "│") != (s == theme.P10k) {
				t.Errorf("%s: no space below the tabs with %d lines:\n%s", s, height, screen(m))
			}
		}
	}
}

func TestSpaceAboveTheLastLine(t *testing.T) {
	t.Cleanup(func() { draw.Use("", "", false) })
	for _, s := range []string{theme.P10k, theme.Plain} {
		for height, want := range map[int]bool{40: true, 26: true, 25: false} {
			m := start(t, 130, height)
			draw.Use(s, "", true)
			lines := strings.Split(screen(m), "\n")
			if got := strings.TrimSpace(lines[height-2]) == ""; got != want {
				t.Errorf("%s: blank line above the keys with %d lines is %v:\n%s", s, height, got, screen(m))
			}
		}
	}
}
