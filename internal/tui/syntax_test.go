package tui

import (
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
)

// Whatever writes SSH config shows it with the same colours as the details.
func TestPreviewsHaveColours(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	keyword := draw.Base.Foreground(draw.Palette[3]).Render("yes")
	typed(m, "n", "web01.example.com", "tab", "tab", "tab", "tab", "tab", "tab", "tab", "enter", "right", "enter")
	if lines, _, _ := m.formLines(); !strings.Contains(strings.Join(lines, "\n"), keyword) || !m.form.preview.Syntax {
		t.Errorf("the form has no colours:\n%s", strings.Join(lines, "\n"))
	}
	typed(m, "esc")
	m.confirm("Really?", "Save", &edit.Plan{Preview: "Host a\n  Compression yes", Syntax: true}, nil, nil)
	if n := len(m.menu.items); m.menu.items[n-1].pieces == nil || m.menu.items[n-1].pieces[2].Style.GetForeground() != draw.Accent.GetForeground() {
		t.Errorf("the question has no colours: %+v", m.menu.items[n-1])
	}
}
