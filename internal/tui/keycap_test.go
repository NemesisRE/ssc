package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/theme"
)

// Every key of a menu is on the screen once, however narrow it is, and a click
// presses it.
func TestMenuKeysAreShownOnce(t *testing.T) {
	for _, size := range [][2]int{{160, 40}, {80, 24}, {60, 20}, {45, 16}} {
		ran := ""
		m := start(t, size[0], size[1])
		open := func() {
			d := &menu{title: "Lists", items: []menuItem{{label: "one"}, {label: "two"}}}
			for key, text := range map[rune]string{'n': "newer", 'e': "change it", 'x': "stop using"} {
				d.keys = append(d.keys, menuKey{key: key, text: text, run: func(int) { ran = text }})
			}
			d.keys = append(d.keys, menuKey{key: 'z', text: "impossible", run: func(int) {}, can: func(int) bool { return false }})
			m.openMenu(d)
		}
		open()
		m.say("a long message that must not take the room of the keys", true)
		s := screen(m)
		if last := strings.Split(s, "\n")[size[1]-1]; strings.Contains(last, "Esc  close") != (size[0] >= 80) {
			t.Errorf("%v: the last line has the keys if there is room:\n%s", size, s)
		}
		for _, want := range []string{"Enter  select", "n  newer", "e  change it", "x  stop using", "Esc  close"} {
			if strings.Count(s, want) != 1 {
				t.Errorf("%v: %q is there %d times:\n%s", size, want, strings.Count(s, want), s)
			}
		}
		if strings.Contains(s, "impossible") {
			t.Errorf("%v: shows a key that does nothing", size)
		}
		for _, want := range []string{"newer", "change it", "stop using"} {
			open()
			lines := strings.Split(screen(m), "\n")
			for y, l := range lines {
				if before, _, ok := strings.Cut(l, want); ok {
					m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft})
					break
				}
			}
			if ran != want {
				t.Errorf("%v: a click on %q ran %q", size, want, ran)
			}
		}
	}
}

func TestEmptyTagsOfferOnlyNew(t *testing.T) {
	m := start(t, 130, 30)
	m.selectHost("gate")
	press(m, "t")
	s := screen(m)
	if !strings.Contains(s, "No tags yet") || !strings.Contains(s, " Enter/n  new tag") || strings.Contains(s, " D  delete") || !strings.Contains(s, "Esc  close") {
		t.Errorf("wrong keys:\n%s", s)
	}
	typed(m, "enter", "first", "enter")
	if s := screen(m); !strings.Contains(s, " Enter/e  edit") || !strings.Contains(s, " D  delete") {
		t.Errorf("wrong keys with a tag:\n%s", s)
	}
}

// The dot of the row with the cursor has the same colour as in every other row.
func TestCurrentRowKeepsItsDot(t *testing.T) {
	defer draw.Use("", "", false)
	for _, look := range theme.Styles() {
		for _, scheme := range theme.SchemeIDs() {
			m := start(t, 130, 30)
			draw.Use(look, scheme, true)
			for _, s := range []struct {
				state reach.State
				look  lipgloss.Style
				mark  string
			}{{reach.Up, draw.Good, "● "}, {reach.Down, draw.Bad, "○ "}} {
				want := draw.OnCursor(draw.Accent).Render("▌") + draw.OnCursor(draw.Base).Render("  ") + draw.OnCursor(s.look).Render(s.mark)
				if draw.Style == theme.Retro { // its bar begins behind the dot
					want = draw.Accent.Render("›") + draw.Base.Render("  ") + s.look.Render(s.mark)
				}
				at, _ := m.selected()
				target := m.rowTarget(at)
				m.reach.results = map[string]reachResult{target.target(): {Result: reach.Result{State: s.state}}}
				if !strings.Contains(strings.Join(m.renderList(), "\n"), want) {
					t.Errorf("%s, %s: the dot has lost its colour", look, scheme)
				}
			}
		}
	}
}
