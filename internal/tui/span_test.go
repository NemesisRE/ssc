package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// pickedRows are the numbers of the selected rows on the screen, from 1.
func pickedRows(m *model) string {
	var out []string
	for at, i := range m.visible(m.tab) {
		if m.hasPicked(i) {
			out = append(out, fmt.Sprint(at+1))
		}
	}
	return strings.Join(out, " ")
}

func shift(m *model, codes ...rune) {
	for _, c := range codes {
		_, cmd := m.Update(tea.KeyPressMsg{Code: c, Mod: tea.ModShift})
		settle(m, cmd)
	}
}

func eightHosts(t *testing.T) *model {
	t.Helper()
	var config strings.Builder
	for i := range 8 {
		fmt.Fprintf(&config, "Host web%d\n  HostName web%d.example.com\n", i+1, i+1)
	}
	m, _ := realConfig(t, "Include @DIR@/config.d/*\n", config.String())
	return m
}

func wantPicked(t *testing.T, m *model, when, want string) {
	t.Helper()
	if got := pickedRows(m); got != want {
		t.Errorf("%s: %q selected, want %q", when, got, want)
	}
}

func TestSelectUpToHere(t *testing.T) {
	m := eightHosts(t)
	typed(m, "down", " ", "down", "down", "down", "-")
	wantPicked(t, m, "down", "2 3 4 5")
	typed(m, "up", "up", "-")
	wantPicked(t, m, "shorter", "2 3")
	typed(m, "home", "-")
	wantPicked(t, m, "to the other side", "1 2")
	typed(m, "end", " ", "up", "up", "-")
	wantPicked(t, m, "a second one keeps the first", "1 2 6 7 8")
	typed(m, "down", " ", "home", "-")
	wantPicked(t, m, "taken back", "8")
	typed(m, "esc", "down", "-")
	wantPicked(t, m, "without a start it is only this row", "2")
	typed(m, "down", "down", "-")
	wantPicked(t, m, "which is the start of the next one", "2 3 4")

	// Single rows come and go beside it.
	typed(m, "esc", "home", " ", "down", "down", "down", "-", "down", "down", " ", "home", "down", " ")
	wantPicked(t, m, "single rows", "1 3 4 6")

	// A row that was selected before stays so when the selection becomes shorter.
	typed(m, "esc", "home", "down", "down", " ", "home", " ", "end", "-", "home", "down", "-")
	wantPicked(t, m, "selected before", "1 2 3")
	typed(m, "a", "a", "down", "down", "-")
	wantPicked(t, m, "after all or none", "4")
}

func TestSelectOnlyWhatIsVisible(t *testing.T) {
	m := eightHosts(t)
	typed(m, " ", "s", "/web[138]", "enter", "end", "-")
	wantPicked(t, m, "with a search", "1 2 3")
	typed(m, "esc")
	wantPicked(t, m, "without it", "1 3 8")
	typed(m, "s", "web8", "enter", " ", "esc", "s", "/web[1-3]", "enter", "end", "-")
	typed(m, "esc")
	wantPicked(t, m, "the start is hidden", "1 3")
}

func TestSelectWithShift(t *testing.T) {
	m := eightHosts(t)
	shift(m, tea.KeyDown, tea.KeyDown)
	wantPicked(t, m, "down", "1 2 3")
	shift(m, tea.KeyUp)
	wantPicked(t, m, "and back", "1 2")
	typed(m, "down", "down", "down")
	shift(m, tea.KeyDown)
	wantPicked(t, m, "another one", "1 2 5 6")
	shift(m, tea.KeyEnd)
	wantPicked(t, m, "to the end", "1 2 5 6 7 8")
	shift(m, tea.KeyHome)
	wantPicked(t, m, "to the start", "1 2 3 4 5")
	shift(m, tea.KeyPgDown)
	wantPicked(t, m, "a page down", "1 2 5 6 7 8")
	shift(m, tea.KeyPgUp)
	wantPicked(t, m, "a page up", "1 2 3 4 5")
	typed(m, "esc", "home", " ")
	shift(m, tea.KeyDown)
	wantPicked(t, m, "after Space", "1 2")

	typed(m, "s", "nothing like this", "enter")
	shift(m, tea.KeyDown)
	typed(m, "-")
	if len(m.marked()) != 2 {
		t.Errorf("%d selected in an empty list", len(m.marked()))
	}
}

func TestSelectUpToHereAsInK9s(t *testing.T) {
	m := eightHosts(t)
	key := tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl}
	typed(m, " ", "down", "down")
	m.control.Children = true // on Windows, this can be Ctrl alone
	m.Update(key)
	wantPicked(t, m, "Ctrl alone", "1")
	m.control.Children = false
	typed(m, "s")
	m.Update(key)
	if wantPicked(t, m, "while typing", "1"); m.query != "" {
		t.Errorf("the search is %q", m.query)
	}
	typed(m, "enter")
	m.Update(key)
	wantPicked(t, m, "Ctrl+Space", "1 2 3")
}

func TestSelectUpToHereInMenu(t *testing.T) {
	m := eightHosts(t)
	typed(m, " ", "m")
	if strings.Contains(screen(m), "select up to here") {
		t.Error("the menu offers to select up to the row where it begins")
	}
	typed(m, "esc", "down", "down", "m")
	if !strings.Contains(screen(m), "select up to here") {
		t.Fatalf("the menu does not offer it:\n%s", screen(m))
	}
	typed(m, "-")
	wantPicked(t, m, "from the menu", "1 2 3")
	typed(m, " ", " ", " ") // taken back, and nothing of it is left below
	typed(m, "esc", " ", " ", "end", "-")
	wantPicked(t, m, "nothing to take back", "8")
}

func TestSelectUpToClick(t *testing.T) {
	for _, mod := range []tea.KeyMod{tea.ModShift, tea.ModAlt} {
		m := eightHosts(t)
		row := m.layout().rows
		m.Update(tea.MouseClickMsg{X: 8, Y: row + 1, Button: tea.MouseLeft})
		m.Update(tea.MouseClickMsg{X: 8, Y: row + 4, Button: tea.MouseLeft, Mod: mod})
		wantPicked(t, m, "a click", "2 3 4 5")
		m.Update(tea.MouseClickMsg{X: 8, Y: row + 2, Button: tea.MouseLeft, Mod: mod})
		wantPicked(t, m, "a shorter one", "2 3")
		if m.cursor[tabHosts] != 2 {
			t.Errorf("the cursor is at %d", m.cursor[tabHosts])
		}
	}
}

func TestSelectSpanInImport(t *testing.T) {
	m := eightHosts(t)
	m.imports = imports{done: true}
	for i := range 5 {
		m.imports.rows = append(m.imports.rows, importRow{Address: fmt.Sprintf("192.0.2.%d", i+1), picked: true})
	}
	m.tab = tabImport
	typed(m, "down", " ", "down", "down", "-")
	wantPicked(t, m, "taken back", "1 5")
	if r := m.imports.rows; !r[2].decided || r[4].decided {
		t.Error("a later check must not change what the user has decided, and only that")
	}
	shift(m, tea.KeyUp)
	wantPicked(t, m, "shorter", "1 4 5")
}

func TestSelectSpanOfFiles(t *testing.T) {
	m, dir := filesLab(t)
	open(t, m, dir, "web01")
	typed(m, "home")
	shift(m, tea.KeyDown, tea.KeyDown)
	marks := m.files.active().marks
	if len(marks) != 2 || marks[".."] {
		t.Errorf("%v selected, the folder above is none of the files", marks)
	}
	typed(m, "esc", "end", "-")
	if marks = m.files.active().marks; len(marks) != 1 || !marks[fileAt(m)] {
		t.Errorf("%v selected after Esc, cursor on %q", marks, fileAt(m))
	}
	typed(m, "tab", "-") // the other side begins anew
	if marks = m.files.active().marks; len(marks) > 1 {
		t.Errorf("%v selected at the other side", marks)
	}
}
