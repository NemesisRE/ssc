package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
)

// allTabs joins the name of ssc and the titles of all views, as detailed as they fit.
func (m *model) allTabs(room int, app func(text string) []draw.Piece, tab func(tabTitle, tabDetail) []draw.Piece) []draw.Piece {
	out := fitTabs(room, func(d tabDetail) []draw.Piece {
		out := app(when(d >= tabIcons, draw.Icon(draw.IconApp)) + "ssc")
		for _, t := range m.tabTitles() {
			if !t.hidden {
				out = append(out, tab(t, d)...)
			}
		}
		return out
	})
	if draw.Width(out) > room {
		return draw.Cut(out, room)
	}
	return out
}

// titledTop is one frame with the tabs, the search and the buttons.
func (m *model) titledTop(l layout, filter []draw.Piece) []strip {
	edge := func(text string) draw.Piece { return draw.Piece{Text: text, Style: draw.Line} }
	tabs := m.allTabs(m.width-2, func(text string) []draw.Piece {
		return []draw.Piece{edge("╭─"), {Text: " " + text + " ", Style: draw.Accent.Bold(true)}}
	}, func(t tabTitle, d tabDetail) []draw.Piece {
		name, count := t.looks()
		return append(append([]draw.Piece{edge("─ ")}, t.pieces(d, draw.Accent, name, count)...), draw.Piece{Text: " "})
	})
	tabs = append(tabs, edge(strings.Repeat("─", max(0, m.width-2-draw.Width(tabs)))+"─╮"))

	search := append([]draw.Piece{edge("│ ")}, m.searchText(m.width-4)...)
	search = append(search, edge(" │"))

	var buttons []draw.Piece
	for _, b := range m.searchButtons() {
		buttons = append(append(append(buttons, edge("─ ")), b...), draw.Piece{Text: " "})
	}
	bottom := append([]draw.Piece{edge("╰" + strings.Repeat("─", max(0, m.width-3-draw.Width(buttons))))}, buttons...)
	bottom = append(bottom, edge("─╯"))

	out := []strip{{y: l.tabs, pieces: tabs}, {y: l.search, pieces: search}, {y: l.search + 1, pieces: bottom}}
	if l.filter >= 0 {
		out = append(out, strip{y: l.filter, pieces: append([]draw.Piece{{Text: "  "}}, filter...)})
	}
	return out
}

func (m *model) cardTabs() []draw.Piece {
	tabs := m.allTabs(m.width, func(text string) []draw.Piece {
		return []draw.Piece{{Text: "  " + text + "  ", Style: draw.Accent.Bold(true)}}
	}, func(t tabTitle, d tabDetail) []draw.Piece {
		name, count := t.looks()
		if t.active {
			name = draw.Strong
		}
		out := draw.Spaced(t.pieces(d, draw.Accent, name, count), min(2, int(d)))
		if t.active {
			draw.OnBack(out, draw.CursorBack)
		}
		return out
	})
	return draw.OnBack(draw.Fill(tabs, m.width), draw.Panel)
}

func (m *model) cardSearch() []draw.Piece {
	var buttons []draw.Piece
	for _, b := range m.searchButtons() {
		buttons = append(append(buttons, draw.Piece{Text: " "}), draw.OnBack(draw.Spaced(b, 2), draw.Raised)...)
	}
	search := m.searchText(m.width - 4 - draw.Width(buttons))
	return append(draw.OnBack(append(append([]draw.Piece{{Text: "  "}}, search...), draw.Piece{Text: "  "}), draw.Panel), buttons...)
}

func (m *model) pillTabs() []draw.Piece {
	tabs := m.allTabs(m.width, func(text string) []draw.Piece {
		look := draw.Good.Background(draw.Raised).Bold(true)
		return draw.Capsule([]draw.Piece{{Text: text, Style: look}}, look)
	}, func(t tabTitle, d tabDetail) []draw.Piece {
		name, count := t.looks()
		key, back := draw.Accent, draw.Chip
		if t.active {
			key, name, count, back = draw.Selected, draw.Selected.Bold(true), draw.Selected, draw.Selected
		}
		return append([]draw.Piece{{Text: when(d > tabTiny, " ")}}, draw.Capsule(t.pieces(d, key, name, count), back)...)
	})
	return draw.Fill(tabs, m.width)
}

func (m *model) pillSearch() []draw.Piece {
	var buttons []draw.Piece
	for _, b := range m.searchButtons() {
		buttons = append(append(buttons, draw.Piece{Text: " "}), draw.Capsule(b, draw.Chip)...)
	}
	return append(draw.Capsule(m.searchText(m.width-2-draw.Width(buttons)), draw.Chip), buttons...)
}

// retroTabs is a bar over the whole width, in which the current view is cut out.
func (m *model) retroTabs() []draw.Piece {
	tabs := m.allTabs(m.width, func(text string) []draw.Piece {
		return []draw.Piece{{Text: " " + text + " ", Style: draw.Selected.Bold(true)}}
	}, func(t tabTitle, d tabDetail) []draw.Piece {
		look := draw.Selected
		if t.active {
			look = draw.Accent.Background(draw.Background)
		}
		return draw.Spaced(t.pieces(d, look, look, look), min(1, int(d)))
	})
	tabs = draw.Fill(tabs, m.width)
	for i, p := range tabs {
		if p.Style.GetBackground() == (lipgloss.NoColor{}) {
			tabs[i].Style = draw.Selected
		}
	}
	return tabs
}
