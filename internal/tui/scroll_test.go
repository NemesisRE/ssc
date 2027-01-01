package tui

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/theme"
)

func bottomLine(m *model) string {
	lines := strings.Split(screen(m), "\n")
	return lines[len(lines)-1]
}

// besideList is what the screen shows right of the list, without the last line.
func besideList(m *model) string {
	var out []string
	lines := strings.Split(m.render(), "\n")
	for _, l := range lines[m.layout().head : len(lines)-1] {
		out = append(out, ansi.Strip(ansi.Cut(l, m.listWidth(), m.width)))
	}
	return strings.Join(out, "\n")
}

func TestScrollDetails(t *testing.T) {
	m := start(t, 130, 16)
	all := m.detail()
	hidden := len(all) - m.rowsHeight()
	if hidden < 3 {
		t.Fatalf("only %d lines are cut off, the test needs more", hidden)
	}
	end := strings.TrimSpace(ansi.Strip(all[len(all)-1]))
	if s := besideList(m); !strings.Contains(s, "↓ "+strconv.Itoa(hidden)+" more") || !strings.Contains(bottomLine(m), "Tab  to the details") || strings.Contains(s, "Tab") || strings.Contains(s, end) {
		t.Fatalf("the details must say that %d lines are missing:\n%s", hidden, s)
	}

	press(m, "tab")
	if s := bottomLine(m); !m.scrolling() || !strings.Contains(s, "scroll") || !strings.Contains(s, "to the list") || !strings.Contains(s, "connect") {
		t.Errorf("the last line has no keys for the details: %s", s)
	}
	for _, step := range []struct {
		keys string
		top  int
	}{
		{"down", 1},
		{"j", 2},
		{"k", 1},
		{"up", 0},
		{"up", 0},
		{"end", hidden},
		{"down", hidden},
		{"home", 0},
		{"G", hidden},
		{"g g", 0},
		{"ctrl+f", min(hidden, m.rowsHeight())},
		{"ctrl+b", 0},
		{"ctrl+d", min(hidden, max(1, m.rowsHeight()/2))},
		{"ctrl+u", 0},
	} {
		press(m, strings.Fields(step.keys)...)
		if got := m.detailTop(len(all)); got != step.top || current(m) != "db01" {
			t.Errorf("%s: first line %d of %s, want %d of db01", step.keys, got, current(m), step.top)
		}
	}
	press(m, "end")
	if s := besideList(m); !strings.Contains(s, end) || !strings.Contains(s, "↑ "+strconv.Itoa(hidden)+" more") || strings.Contains(s, "↓") {
		t.Errorf("the end must be visible:\n%s", s)
	}
	press(m, "up")
	if s := besideList(m); !strings.Contains(s, "↑ "+strconv.Itoa(hidden-1)+" more   ↓ 1 more") {
		t.Errorf("there is more on both sides:\n%s", s)
	}

	if cmd := press(m, "enter"); cmd == nil {
		t.Error("Enter must connect from the details too")
	}
	if press(m, "esc"); m.scrolling() || m.detailTop(len(all)) != hidden-1 {
		t.Error("Esc leads to the list and leaves the details as they are")
	}
	if press(m, "down"); current(m) != "gate" || m.detailTop(len(m.detail())) != 0 {
		t.Errorf("another host begins at the top, not %s at %d", current(m), m.detailTop(len(m.detail())))
	}
}

// Going somewhere else ends scrolling, and nothing else changes unnoticed.
func TestLeaveDetails(t *testing.T) {
	m := start(t, 130, 16)
	for _, keys := range [][]string{{"tab"}, {"esc"}, {"s"}, {"2"}, {"d"}} {
		press(m, "1")
		if press(m, "tab"); !m.scrolling() {
			t.Fatalf("before %v: Tab does not lead to the details", keys)
		}
		if press(m, keys...); m.scrolling() {
			t.Errorf("%v must lead out of the details", keys)
		}
		press(m, "esc")
	}

	// d has closed them and ssc remembers it, Tab opens them again.
	file := filepath.Join(t.TempDir(), "state.json")
	m.stateFile = file
	if press(m, "tab"); !m.scrolling() || m.noDetails {
		t.Error("Tab must open closed details")
	}

	if press(m, "R", "tab"); m.tab != tabArchive || m.scrolling() {
		t.Error("nothing is selected in an empty list, so there are no details")
	}
	press(m, "1", "0", "tab", "down")
	if !m.scrolling() {
		t.Error("messages have details too")
	}

	// In a view that Esc leaves, the list comes first.
	m.imports = imports{done: true, rows: []importRow{{Address: "new01.example.com"}}}
	m.back, m.tab, m.inDetails = tabHosts, tabImport, false
	if press(m, "tab", "esc"); m.tab != tabImport || m.scrolling() {
		t.Errorf("Esc must go only one step, view %d", m.tab)
	}
	if press(m, "esc"); m.tab != tabHosts {
		t.Errorf("the second Esc must leave the view, not stay in %d", m.tab)
	}

	press(m, "1", "s", "web")
	if s := bottomLine(m); !strings.Contains(s, "details") {
		t.Errorf("the search does not name Tab: %s", s)
	}
	if press(m, "tab"); !m.scrolling() || m.searching || m.query != "web" || current(m) != "web01_example" {
		t.Error("Tab must lead from the search to the details of what was found")
	}
}

func TestScrollDetailsWithMouse(t *testing.T) {
	m := start(t, 130, 16)
	lines, x, y := len(m.detail()), m.listWidth()+5, m.layout().rows+1
	wheel := func(x int) { m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: x, Y: y}) }
	if wheel(x); m.detailTop(lines) != 1 || current(m) != "db01" || m.scrolling() {
		t.Errorf("the wheel must scroll what is below the mouse, line %d of %s", m.detailTop(lines), current(m))
	}
	if wheel(3); current(m) != "gate" {
		t.Errorf("over the list, the wheel moves the cursor, now at %s", current(m))
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
	if !m.scrolling() {
		t.Error("a click must lead to the details")
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 3, Y: m.layout().rows})
	if m.scrolling() || current(m) != "db01" {
		t.Error("a click on a row must lead to the list")
	}
}

// Selecting a row with Space writes into its first column, but it is still the same row.
func TestSelectWhileScrolling(t *testing.T) {
	m := start(t, 130, 14)
	m.imports = imports{done: true, rows: []importRow{{Address: "new01.example.com", Sources: []string{"known_hosts"}}}}
	m.tab = tabImport
	press(m, "tab", "down")
	lines := len(m.detail())
	if m.detailTop(lines) != 1 {
		t.Fatalf("%d lines do not scroll", lines)
	}
	if press(m, " "); !m.imports.rows[0].picked || m.detailTop(lines) != 1 {
		t.Errorf("selected %v, first line %d", m.imports.rows[0].picked, m.detailTop(lines))
	}
}

// The last line names Tab wherever there are details, also where Enter does nothing.
func TestTabIsNamed(t *testing.T) {
	m := start(t, 130, 40)
	for _, c := range [][2]string{{"1", "to the details"}, {"2", "to the hosts"}, {"4", "to the hosts"}, {"0", "to the details"}} {
		if press(m, c[0]); !strings.Contains(bottomLine(m), "Tab  "+c[1]) {
			t.Errorf("view %s: %s", c[0], bottomLine(m))
		}
	}
	if press(m, "R"); strings.Contains(bottomLine(m), "Tab") {
		t.Errorf("there are no details in an empty list: %s", bottomLine(m))
	}
	if press(m, "1", "d"); strings.Contains(bottomLine(m), "Tab") {
		t.Errorf("the details are closed: %s", bottomLine(m))
	}
}

// Every theme shows where the keys move: one edge is blue and the other one is not, and
// Tab swaps them without moving anything.
func TestActivePlaceStandsOut(t *testing.T) {
	defer draw.Use("", "", false)
	for _, style := range theme.Styles() {
		for _, height := range []int{13, 30} { // without and with room for frames
			m := start(t, 130, height)
			draw.Use(style, "", false)
			edges := func() (list, details string) {
				l := strings.Split(m.render(), "\n")[m.layout().rows+1]
				at := m.listWidth()
				return ansi.Cut(l, 0, 1), ansi.Cut(l, at, at+2)
			}
			bar := "│"
			if style == theme.Retro && m.layout().framed {
				bar = "║"
			}
			active, other := draw.EdgeLook(true).Render(bar), draw.EdgeLook(false).Render(bar)
			check := func(where, wantList, wantDetails string) {
				list, details := edges()
				if !strings.Contains(list, wantList) {
					t.Errorf("%s, height %d, in the %s: edge of the list %q, want %q", style, height, where, list, wantList)
				}
				if !strings.Contains(details, strings.TrimSuffix(strings.TrimSuffix(wantDetails, "\x1b[m"), bar)) || !strings.Contains(details, bar) {
					t.Errorf("%s, height %d, in the %s: edge of the details %q, want %q", style, height, where, details, wantDetails)
				}
			}
			check("list", active, other)
			before := ansi.Strip(strings.Join(m.renderList(), "\n"))
			press(m, "tab")
			check("details", other, active)
			if ansi.Strip(strings.Join(m.renderList(), "\n")) != before {
				t.Errorf("%s: Tab must not move the list", style)
			}
			for l := range strings.SplitSeq(m.render(), "\n") {
				if w := lineWidth(l); w > m.width {
					t.Errorf("%s: a line of %d cells", style, w)
				}
			}
			if press(m, "d"); m.layout().barred {
				t.Errorf("%s: without details, there is nothing to tell apart", style)
			}
		}
	}
}

func TestTabInNarrowWindow(t *testing.T) {
	m := start(t, 80, 24)
	if press(m, "tab"); m.menu == nil || m.scrolling() {
		t.Fatal("a narrow window shows the details in the middle")
	}
	if press(m, "tab"); m.menu != nil {
		t.Error("Tab must close them")
	}
}

// Making the window smaller must not change what a key does.
func TestKeysInNarrowDetails(t *testing.T) {
	m := start(t, 80, 24)
	press(m, "d")
	if s := bottomLine(m); !strings.Contains(s, "connect") || !strings.Contains(s, "close") {
		t.Errorf("the last line does not say what Enter does: %s", s)
	}
	if cmd := press(m, "enter"); cmd == nil || m.menu != nil {
		t.Error("Enter must connect")
	}
	if press(m, "d", "j"); m.menu == nil || current(m) != "db01" {
		t.Error("the keys that move must stay in the details")
	}
	if press(m, "t"); m.menu == nil || m.menu.title == "db01" {
		t.Error("t must open the tags of the host")
	}
	if press(m, "esc", "d", "2"); m.tab != tabBastions || m.menu != nil {
		t.Errorf("2 must lead to the jump hosts, not to view %d", m.tab)
	}
	if press(m, "4", "d", "enter"); m.menu == nil {
		t.Error("Enter does nothing with a pattern, also in its details")
	}
	if press(m, "q"); m.menu != nil {
		t.Error("q must close them")
	}
}
