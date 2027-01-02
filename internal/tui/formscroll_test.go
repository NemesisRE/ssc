package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
)

// longPattern is a config with a pattern whose preview does not fit into a form.
func longPattern() string {
	var b strings.Builder
	b.WriteString("Host web\n  HostName web.example.com\n\nHost *\n")
	for i := range 30 {
		fmt.Fprintf(&b, "  # note %02d\n", i)
	}
	b.WriteString("  SetEnv LONG=" + strings.Repeat("x", 100) + "END\n")
	return b.String()
}

func openPattern(t *testing.T, width, height int) *model {
	t.Helper()
	m, _ := realConfig(t, longPattern(), "")
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	typed(m, "4", "e")
	if m.form == nil || m.form.preview == nil {
		t.Fatalf("no form with a preview:\n%s", screen(m))
	}
	return m
}

func TestScrollFormPreview(t *testing.T) {
	m := openPattern(t, 140, 34)
	shows := func(when string, wanted, hidden []string) {
		t.Helper()
		s := screen(m)
		for _, w := range wanted {
			if !strings.Contains(s, w) {
				t.Errorf("%s: %q is missing:\n%s", when, w, s)
			}
		}
		for _, h := range hidden {
			if strings.Contains(s, h) {
				t.Errorf("%s: %q must not be visible:\n%s", when, h, s)
			}
		}
	}
	shows("at first", []string{"[ Save ]", "Entry in", "note 00", "↓ ", "Shift+↑ ↓ ← →"}, []string{"note 29", "↑ 1"})
	typed(m, "shift+down")
	shows("one line down", []string{"[ Save ]", "Entry in", "note 00", "↑ 1 more", "↓ "}, nil)
	typed(m, "shift+up", "shift+up")
	shows("back", []string{"note 00"}, []string{"↑ 1 more"})
	typed(m, "pgdown", "pgdown", "pgdown", "pgdown", "pgdown")
	shows("at the end", []string{"[ Save ]", "Entry in", "note 29", "SetEnv"}, []string{"note 00", "more   ↓", "END"})
	typed(m, "shift+right", "shift+right", "shift+right", "shift+right", "shift+right", "shift+right", "shift+right")
	shows("to the right", []string{"[ Save ]", "END"}, []string{"note 29"})
	typed(m, "pgup")
	if m.form.scroll.top == 0 {
		t.Error("the keys at the end must not count further than the end")
	}
	typed(m, "shift+left", "shift+left", "shift+left", "shift+left", "shift+left", "shift+left", "shift+left")
	top := m.form.scroll.top
	typed(m, "tab", "tab", "x")
	if m.form.scroll.top != top || m.form.cursor != 2 {
		t.Error("the preview must stay where it is while somebody types")
	}

	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 70, Y: 20})
	if m.form.scroll.top != top-1 {
		t.Errorf("the wheel must scroll the preview from %d, now at %d", top, m.form.scroll.top)
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, Mod: tea.ModShift, X: 70, Y: 20})
	if m.form.scroll.side != menuSide {
		t.Errorf("Shift and the wheel must move the preview sideways: %+v\n%s", m.form.scroll, screen(m))
	}
}

// Without room for the fields and a preview, the whole form moves.
func TestScrollFormInLowWindow(t *testing.T) {
	m := openPattern(t, 100, 18)
	if s := screen(m); !strings.Contains(s, "Edit Host *") || strings.Contains(s, "note 00") || !strings.Contains(s, "↓ ") {
		t.Fatalf("the form must begin at its top and say that there is more:\n%s", s)
	}
	typed(m, "shift+pgup")
	typed(m, "pgdown", "pgdown", "pgdown", "pgdown", "pgdown")
	if s := screen(m); !strings.Contains(s, "note 29") || strings.Contains(s, "Edit Host *") {
		t.Errorf("the end must be visible:\n%s", s)
	}
	left, _, width, _ := m.formArea()
	fields := 0
	for _, z := range m.formZones() {
		if z.from == left && z.to == left+width {
			fields++
		}
	}
	if fields != 0 {
		t.Errorf("%d hidden fields can be clicked", fields)
	}
	typed(m, "tab")
	if s := screen(m); !strings.Contains(s, draw.Marker()) || m.form.scroll.top != 0 {
		t.Errorf("another field must be visible:\n%s", s)
	}
}

func TestFormWithoutScrolling(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n")
	for m.form == nil {
		typed(m, "enter")
	}
	typed(m, "shift+down", "pgdown", "shift+right")
	if s := m.form.scroll; s.top != 0 || s.side != 0 || strings.Contains(bottomLine(m), "Shift") {
		t.Errorf("everything is visible, but the form has moved: %+v", s)
	}
	for over, want := range map[int]string{0: "↑ ↓", 5: "↑ ↓ ← →"} {
		if s := (formScroll{page: 3, over: over}); s.keys() != want {
			t.Errorf("keys %q, want %q", s.keys(), want)
		}
	}
	if s := (formScroll{over: 5}); s.keys() != "← →" {
		t.Errorf("keys %q for a line that is too wide", s.keys())
	}
}
