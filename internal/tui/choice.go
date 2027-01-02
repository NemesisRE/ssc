package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// dropLabel is what a field with a dropdown shows while that is closed.
func (f *input) dropLabel() string {
	if f.opts != nil {
		return f.opts.summary()
	}
	return f.choiceLabel(f.chosen)
}

// choose handles a key for a field with fixed values.
func (f *input) choose(msg tea.KeyPressMsg, name string) bool {
	n := len(f.choices)
	switch {
	case name == "left":
		f.chosen = (f.chosen + n - 1) % n
	case name == "right", msg.Code == tea.KeySpace:
		f.chosen = (f.chosen + 1) % n
	case msg.Code == tea.KeyBackspace, msg.Code == tea.KeyDelete:
		changed := f.chosen != 0
		f.chosen = 0
		return changed
	default:
		return false
	}
	return true
}

// choiceLabel returns the display text of a choice without its selection box.
func (f *input) choiceLabel(c int) string {
	text := f.choices[c]
	switch {
	case f.keeps && c == 0:
		text = unchanged(f.hint)
	case f.keeps && text == "":
		text = i18n.T("not set")
	case text == "":
		if text = i18n.T("not set"); f.hint != "" {
			text += " (" + f.hint + ")"
		}
	}
	return sshconfig.Clean(text)
}

// choiceText names a value, with a mark that also works without colours.
func (f *input) choiceText(c int) string {
	return pickMark(c == f.chosen) + f.choiceLabel(c)
}

// choiceWidths returns the widths of the columns that the values of all fields share.
func (f *form) choiceWidths() []int {
	var out []int
	for _, in := range f.fields {
		if in.locked || in.dropdown {
			continue
		}
		for c := range in.choices {
			if c == len(out) {
				out = append(out, 0)
			}
			out[c] = max(out[c], ansi.StringWidth(in.choiceText(c)))
		}
	}
	return out
}

// choicePieces shows all values of a field, below those of the others.
func (m *model) choicePieces(i int) []draw.Piece {
	in, widths := m.form.fields[i], m.form.choiceWidths()
	out := make([]draw.Piece, 0, 3*len(in.choices))
	for c := range in.choices {
		text := in.choiceText(c)
		look := draw.Dim
		if c == in.chosen {
			if look = draw.Accent; i == m.form.cursor {
				look = draw.OnCursor(draw.Accent.Bold(true))
			}
		}
		click := func() tea.Cmd {
			m.closeDrop(false)
			m.form.cursor, in.chosen = i, c
			if in.onChange != nil {
				in.onChange(in.chosen)
			}
			return m.replan()
		}
		box := pickMark(c == in.chosen)
		out = append(out, draw.Piece{Text: box, Style: look, Click: click}, draw.Piece{Text: strings.TrimPrefix(text, box), Style: look, Click: click}, draw.Piece{Text: strings.Repeat(" ", widths[c]-ansi.StringWidth(text)+2)})
	}
	return out
}
