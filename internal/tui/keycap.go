package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/theme"
)

// A key looks the same wherever it is named: in the last line, in menus and in the
// overview. The last line has the keys of an open menu, or its foot if there is not
// enough room.

func keycap() lipgloss.Style { return draw.Accent.Background(draw.Raised).Bold(true) }

// hint is a key that works now.
type hint struct {
	key  tea.KeyPressMsg
	name string
	text string
}

const hintGap = 2

// shortAnswer is how long an answer to a question can be to stand beside Enter as well.
const shortAnswer = 24

func (h hint) width() int { return ansi.StringWidth(h.name+h.text) + 3 }

func (h hint) pieces() []draw.Piece {
	switch draw.Style {
	case theme.Titled, theme.Cards:
		return []draw.Piece{{Text: " " + h.name + " ", Style: draw.Accent.Bold(true), Key: h.key}, {Text: " " + h.text, Style: draw.Base, Key: h.key}}
	case theme.Pills:
		return append(draw.Capsule([]draw.Piece{{Text: h.name, Style: keycap(), Key: h.key}}, keycap()), draw.Piece{Text: " " + h.text, Style: draw.Base, Key: h.key})
	case theme.Retro:
		return []draw.Piece{{Text: " " + h.name, Style: draw.Strong, Key: h.key}, {Text: " " + h.text + " ", Style: draw.Selected, Key: h.key}}
	}
	return []draw.Piece{{Text: " " + h.name + " ", Style: keycap(), Key: h.key}, {Text: " " + h.text, Style: draw.Base, Key: h.key}}
}

func hintsWidth(list []hint) int {
	w := 0
	for _, h := range list {
		w += h.width() + hintGap
	}
	return max(0, w-hintGap)
}

func renderHints(list []hint) []draw.Piece {
	var out []draw.Piece
	for _, h := range list {
		out = append(append(out, h.pieces()...), draw.Piece{Text: strings.Repeat(" ", hintGap)})
	}
	return out
}

// menuHints are the keys of the open menu that do something now.
func (d *menu) hints() []hint {
	var out []hint
	enter, same := d.enter, d.same
	if enter == "" {
		enter = i18n.T("select")
	}
	choices, toggle := 0, false
	for i, it := range d.items {
		if it.heading {
			continue
		}
		choices++
		if i != d.cursor {
			continue
		}
		toggle = it.toggle
		switch {
		case it.enter != "":
			enter, same = it.enter, 0
		case it.cancel && it.label == i18n.T("Cancel"):
			enter, same = i18n.T("cancel"), 0
		case d.dialog && enter == i18n.T("select") && !it.choice && ansi.StringWidth(it.label) <= shortAnswer:
			enter = it.label
		}
	}
	for _, k := range d.keys { // one hint for two keys that do the same
		if k.text == enter && k.works(d.cursor) {
			same = k.key
		}
	}
	space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	switch {
	case d.info && d.enter == "" || same != 0 || enter == noEnter:
	case toggle && d.next == nil:
		out = append(out, hint{space, i18n.T("Enter") + "/" + i18n.T("Space"), i18n.T("on or off")})
	default:
		out = append(out, hint{tea.KeyPressMsg{Code: tea.KeyEnter}, i18n.T("Enter"), enter})
		if toggle {
			out = append(out, hint{space, i18n.T("Space"), i18n.T("select")})
		}
	}
	for _, k := range d.keys {
		if k.works(d.cursor) {
			name := string(k.key)
			if k.key == same {
				name = i18n.T("Enter") + "/" + name
			}
			out = append(out, hint{char(k.key), name, k.text})
		}
	}
	esc := d.esc
	if esc == "" {
		esc = map[bool]string{false: i18n.T("close"), true: i18n.T("back")}[d.back != nil]
	}
	out = append(out, hint{tea.KeyPressMsg{Code: tea.KeyEscape}, i18n.T("Esc"), esc})
	if choices > 1 || d.move != nil {
		out = append(out, hint{name: "↑ ↓", text: i18n.T("move")})
	}
	return out
}

// splitHints puts all keys into the last line, or none of them if one had no room.
// They are then in the menu above, so that nobody has to look at two places. The
// arrows come last, and nobody misses them.
func splitHints(list []hint, room int) (line, rest []hint) {
	if hintsWidth(list) <= room {
		return list, nil
	}
	if last := len(list) - 1; last >= 0 && list[last].key.Code == 0 {
		list = list[:last]
	}
	if hintsWidth(list) <= room {
		return list, nil
	}
	return nil, list
}

// foot returns the keys if the last line has no room for them, in lines of the width.
func (m *model) foot(width int) [][]draw.Piece {
	if m.menu == nil && m.prompt == nil {
		return nil
	}
	_, rest := m.lastLine()
	var out [][]draw.Piece
	for len(rest) > 0 {
		n := 1
		for n < len(rest) && hintsWidth(rest[:n+1]) <= width {
			n++
		}
		pieces := renderHints(rest[:n])
		out = append(out, pieces[:len(pieces)-1]) // without the gap at the end
		rest = rest[n:]
	}
	return out
}

// fitHints leaves out what does not fit, instead of showing half of it.
func fitHints(list []hint, room int) []hint {
	for len(list) > 0 && hintsWidth(list) > room {
		list = list[:len(list)-1]
	}
	return list
}
