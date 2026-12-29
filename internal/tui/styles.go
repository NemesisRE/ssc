package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/theme"
)

// Only the row with the cursor has a background, in lists as well as in menus. It is
// light, so that the row keeps its colours. The retro theme has a full bar instead.
func onCursor(s lipgloss.Style) lipgloss.Style {
	if style == theme.Retro {
		return selected
	}
	return s.Background(cursorBack)
}

// marker shows the row with the cursor also in terminals without colours.
func marker() string {
	if style == theme.Retro {
		return "› "
	}
	return "▌ "
}

// cursorEnd is the right end of the row with the cursor.
func cursorEnd() string {
	end := base.Foreground(cursorBack)
	switch {
	case !nerdFont:
	case style == theme.P10k:
		return end.Render(arrowRight)
	case style == theme.Pills:
		return end.Render(roundRight)
	}
	return ""
}

// onBack gives all pieces without a background this one.
func onBack(pieces []piece, back color.Color) []piece {
	for i, p := range pieces {
		if p.style.GetBackground() == (lipgloss.NoColor{}) {
			pieces[i].style = p.style.Background(back)
		}
	}
	return pieces
}

// capsule puts pieces on the background of a style, with round ends if the font has
// them. The ends can be clicked like the pieces beside them.
func capsule(pieces []piece, look lipgloss.Style) []piece {
	first, last := pieces[0], pieces[len(pieces)-1]
	first.text, last.text = " ", " "
	first.style, last.style = look, look
	if nerdFont {
		end := base.Foreground(look.GetBackground())
		first.text, last.text = roundLeft, roundRight
		first.style, last.style = end, end
	}
	out := append([]piece{first}, onBack(pieces, look.GetBackground())...)
	return append(out, last)
}

// spaced puts space around pieces, which belongs to them.
func spaced(pieces []piece, width int) []piece {
	first, last := pieces[0], pieces[len(pieces)-1]
	first.text, last.text = strings.Repeat(" ", width), strings.Repeat(" ", width)
	first.style, last.style = first.style.Underline(false), last.style.Underline(false)
	return append(append([]piece{first}, pieces...), last)
}

// titledFrame is a frame with a title in its upper edge.
func titledFrame(lines []string, width int, symbol, title string, look lipgloss.Style) []string {
	border, name := lipgloss.RoundedBorder(), strong
	if style == theme.Retro {
		border, look, name = lipgloss.DoubleBorder(), accent, heading.Bold(true)
	}
	if title != "" {
		title = ansi.Truncate(" "+icon(symbol)+title+" ", width-2, "…")
	}
	left, rest := 1, width-ansi.StringWidth(title)
	if style == theme.Retro {
		left = rest / 2
	}
	out := []string{look.Render(border.TopLeft+strings.Repeat(border.Top, left)) + name.Render(title) +
		look.Render(strings.Repeat(border.Top, rest-left)+border.TopRight)}
	for _, l := range lines {
		out = append(out, look.Render(border.Left)+l+look.Render(border.Right))
	}
	return append(out, look.Render(border.BottomLeft+strings.Repeat(border.Bottom, width)+border.BottomRight))
}

// allTabs joins the name of ssc and the titles of all views, as detailed as they fit.
func (m *model) allTabs(room int, app func(text string) []piece, tab func(tabTitle, tabDetail) []piece) []piece {
	out := fitTabs(room, func(d tabDetail) []piece {
		out := app(when(d >= tabIcons, icon(iconApp)) + "ssc")
		for _, t := range m.tabTitles() {
			if !t.hidden {
				out = append(out, tab(t, d)...)
			}
		}
		return out
	})
	if piecesWidth(out) > room {
		return cutPieces(out, room)
	}
	return out
}

// titledTop is one frame with the tabs, the search and the buttons.
func (m *model) titledTop(l layout, filter []piece) []strip {
	edge := func(text string) piece { return piece{text: text, style: line} }
	tabs := m.allTabs(m.width-2-m.updateRoom(), func(text string) []piece {
		return []piece{edge("╭─"), {text: " " + text + " ", style: accent.Bold(true)}}
	}, func(t tabTitle, d tabDetail) []piece {
		name, count := t.looks()
		return append(append([]piece{edge("─ ")}, t.pieces(d, accent, name, count)...), piece{text: " "})
	})
	room := m.width - 2 - piecesWidth(tabs)
	update := m.updatePieces(room)
	tabs = append(append(tabs, edge(strings.Repeat("─", max(0, room-piecesWidth(update))))), update...)
	tabs = append(tabs, edge("─╮"))

	search := append([]piece{edge("│ ")}, m.searchText(m.width-4)...)
	search = append(search, edge(" │"))

	var buttons []piece
	for _, b := range m.searchButtons() {
		buttons = append(append(append(buttons, edge("─ ")), b...), piece{text: " "})
	}
	bottom := append([]piece{edge("╰" + strings.Repeat("─", max(0, m.width-3-piecesWidth(buttons))))}, buttons...)
	bottom = append(bottom, edge("─╯"))

	out := []strip{{y: l.tabs, pieces: tabs}, {y: l.search, pieces: search}, {y: l.search + 1, pieces: bottom}}
	if l.filter >= 0 {
		out = append(out, strip{y: l.filter, pieces: append([]piece{{text: "  "}}, filter...)})
	}
	return out
}

func (m *model) cardTabs() []piece {
	tabs := m.allTabs(m.width-m.updateRoom(), func(text string) []piece {
		return []piece{{text: "  " + text + "  ", style: accent.Bold(true)}}
	}, func(t tabTitle, d tabDetail) []piece {
		name, count := t.looks()
		if t.active {
			name = strong
		}
		out := spaced(t.pieces(d, accent, name, count), min(2, int(d)))
		if t.active {
			onBack(out, cursorBack)
		}
		return out
	})
	return onBack(m.withUpdate(tabs, m.width), panel)
}

func (m *model) cardSearch() []piece {
	var buttons []piece
	for _, b := range m.searchButtons() {
		buttons = append(append(buttons, piece{text: " "}), onBack(spaced(b, 2), raised)...)
	}
	search := m.searchText(m.width - 4 - piecesWidth(buttons))
	return append(onBack(append(append([]piece{{text: "  "}}, search...), piece{text: "  "}), panel), buttons...)
}

func (m *model) pillTabs() []piece {
	tabs := m.allTabs(m.width-m.updateRoom(), func(text string) []piece {
		look := good.Background(raised).Bold(true)
		return capsule([]piece{{text: text, style: look}}, look)
	}, func(t tabTitle, d tabDetail) []piece {
		name, count := t.looks()
		key, back := accent, chip
		if t.active {
			key, name, count, back = selected, selected.Bold(true), selected, selected
		}
		return append([]piece{{text: when(d > tabTiny, " ")}}, capsule(t.pieces(d, key, name, count), back)...)
	})
	return m.withUpdate(tabs, m.width)
}

func (m *model) pillSearch() []piece {
	var buttons []piece
	for _, b := range m.searchButtons() {
		buttons = append(append(buttons, piece{text: " "}), capsule(b, chip)...)
	}
	return append(capsule(m.searchText(m.width-2-piecesWidth(buttons)), chip), buttons...)
}

// retroTabs is a bar over the whole width, in which the current view is cut out.
func (m *model) retroTabs() []piece {
	tabs := m.allTabs(m.width-m.updateRoom(), func(text string) []piece {
		return []piece{{text: " " + text + " ", style: selected.Bold(true)}}
	}, func(t tabTitle, d tabDetail) []piece {
		look := selected
		if t.active {
			look = accent.Background(background)
		}
		return spaced(t.pieces(d, look, look, look), min(1, int(d)))
	})
	tabs = m.withUpdate(tabs, m.width)
	for i, p := range tabs {
		if p.style.GetBackground() == (lipgloss.NoColor{}) {
			tabs[i].style = selected
		}
	}
	return tabs
}
