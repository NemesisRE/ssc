package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/theme"
)

// Lines of the frame that meet must be joined: a vertical line above or below needs
// a character with an arm in this direction, and the other way round.
func TestFrameIsJoined(t *testing.T) {
	const up, down = "│┴┼├┤╰╯", "│┬┼├┤╭╮"
	for _, size := range [][2]int{{160, 40}, {130, 26}, {100, 30}, {130, 20}, {60, 26}, {80, 24}} {
		for _, open := range []bool{false, true} {
			for _, filter := range []map[string][]string{nil, {"jump": {"gate"}}} {
				m := start(t, size[0], size[1])
				m.filter = filter
				m.clamp()
				if open {
					m.openForm(&form{title: "New host", fields: []*input{{label: "Name"}}, read: func() func() (*edit.Plan, error) { return func() (*edit.Plan, error) { return nil, nil } }})
				}
				var rows [][]rune
				for l := range strings.SplitSeq(screen(m), "\n") {
					rows = append(rows, []rune(l+strings.Repeat(" ", size[0])))
				}
				for y := range len(rows) - 1 {
					for x := range size[0] {
						above, below := strings.ContainsRune(down, rows[y][x]), strings.ContainsRune(up, rows[y+1][x])
						if above != below {
							t.Fatalf("%v, form %v: the frame is open at column %d of line %d:\n%s", size, open, x, y, screen(m))
						}
					}
				}
			}
		}
	}
}

func TestSearchLineHasButtons(t *testing.T) {
	t.Cleanup(func() { useLook("", "", false) })
	for _, s := range theme.Styles() {
		for _, size := range [][2]int{{160, 40}, {80, 24}} {
			m := start(t, size[0], size[1])
			useLook(s, "", true)
			l := strings.Split(screen(m), "\n")[m.layout().search]
			at := []int{strings.Index(l, "Search"), strings.Index(l, " of "), strings.Index(l, "Filter"), strings.Index(l, "New host")}
			if at[0] < 0 || !slices.IsSorted(at) {
				t.Errorf("%s %v: search, number and buttons are not in the line: %q", s, size, l)
			}
			if p10k := strings.Contains(l, arrowLeft); p10k != (s == theme.P10k) {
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
	t.Cleanup(func() { useLook("", "", false) })
	for _, s := range []string{theme.P10k, theme.Plain} {
		for _, height := range []int{40, 26} {
			m := start(t, 130, height)
			useLook(s, "", true)
			between := strings.Split(screen(m), "\n")[1]
			if strings.Trim(between, " │") != "" || strings.HasPrefix(between, "│") != (s == theme.P10k) {
				t.Errorf("%s: no space below the tabs with %d lines:\n%s", s, height, screen(m))
			}
		}
	}
}

func TestSpaceAboveTheLastLine(t *testing.T) {
	t.Cleanup(func() { useLook("", "", false) })
	for _, s := range []string{theme.P10k, theme.Plain} {
		for height, want := range map[int]bool{40: true, 26: true, 25: false} {
			m := start(t, 130, height)
			useLook(s, "", true)
			lines := strings.Split(screen(m), "\n")
			if got := strings.TrimSpace(lines[height-2]) == ""; got != want {
				t.Errorf("%s: blank line above the keys with %d lines is %v:\n%s", s, height, got, screen(m))
			}
		}
	}
}
