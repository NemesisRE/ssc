package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/theme"
)

// On Windows, the console reports Ctrl alone as Ctrl+Space, before the S of Ctrl+S.
func TestCtrlAloneChangesNothing(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	ctrl := tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl}
	m.form = &form{fields: []*input{{label: "User", choices: []string{"me", "root"}, chosen: 1}}}
	settle(m, m.key(ctrl))
	if m.form.fields[0].chosen != 1 {
		t.Error("the choice has changed")
	}
	m.form.fields[0].dropdown = true
	settle(m, m.key(ctrl))
	if m.form.drop != nil {
		t.Error("the dropdown has opened")
	}
}

// The preview can be ready while the question is open, and would then be lost.
func TestPreviewAfterDiscardQuestion(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n")
	pending := press(m, "web99.example.com")
	press(m, "esc")
	settle(m, pending)
	typed(m, "esc")
	if s := screen(m); m.form == nil || !strings.Contains(s, "Host web99 web99.example.com") {
		t.Errorf("the preview is missing:\n%s", s)
	}
}

// Zellij keeps Ctrl+S for itself, so the mouse has to save as well.
func TestSaveWithTheMouse(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n", "web99.example.com")
	lines := strings.Split(screen(m), "\n")
	before, _, found := strings.Cut(lines[len(lines)-1], "Ctrl+S")
	if !found {
		t.Fatalf("no button:\n%s", screen(m))
	}
	_, cmd := m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before) + 1, Y: len(lines) - 1, Button: tea.MouseLeft})
	settle(m, cmd)
	if m.form != nil || current(m) != "web99" {
		t.Errorf("not saved:\n%s", screen(m))
	}
}

func TestEditManyExplainsItself(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "a", "e", "tab") // the first field differs and says so
	if s := screen(m); m.form == nil || !strings.Contains(s, "Only the fields that you fill in are changed") || strings.Contains(s, "nothing to change") {
		t.Errorf("the explanation is missing:\n%s", s)
	}
}

// A look that could not be saved must not stay.
func TestLookThatCannotBeSaved(t *testing.T) {
	m := start(t, 160, 40)
	t.Cleanup(func() { draw.Use("", "", false) })
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.settings = filepath.Join(blocker, "config.yaml")
	m.own.Theme = theme.Frames
	draw.Use(theme.Frames, "", false)
	press(m, ",", "enter", "down")
	if draw.Style == theme.Frames {
		t.Fatal("no preview")
	}
	press(m, "enter")
	if !m.statusBad || draw.Style != theme.Frames {
		t.Errorf("style %q, status %q", draw.Style, m.status)
	}
}
