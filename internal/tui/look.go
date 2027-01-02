package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/theme"
)

// layout says on which line each part of the screen is.
type layout struct {
	boxed  bool // frames around the tabs and the search
	framed bool // frames around the list, the details and the form
	titled bool // with titles in these frames
	barred bool // no frames, but a line at the left of the list and of the details

	tabs, search, filter int // filter is -1 without a line for it
	head, rows           int // column titles and the first row
	left                 int // first column of the list
	below                int // lines below the last row
}

func (m *model) layout() layout {
	if m.drawing != nil && m.drawing.layout != nil {
		return *m.drawing.layout
	}
	l := layout{below: 1}
	roomy := m.height >= 26 // a low window needs its lines for the list
	filtered := m.filtered()
	switch {
	case draw.Style == theme.Frames && m.height >= 14:
		// A low window has no room for frames everywhere.
		if l.boxed = m.height >= 28; l.boxed {
			l.tabs, l.search, l.filter = 1, 4, 6
		} else {
			l.search, l.filter = 1, 2
		}
		l.framed, l.left, l.below = true, 1, 2
		l.head = l.filter + 1
		if filtered {
			l.head++
		} else {
			l.filter = -1
		}
	case (draw.Style == theme.Titled || draw.Style == theme.Retro) && m.height >= 14:
		if l.titled, l.framed = true, true; draw.Style == theme.Titled { // the edge below the search has the buttons
			l.search, l.filter = 1, 3
		} else {
			l.search, l.filter = 1, 2
		}
		l.left, l.below, l.head = 1, 2, l.filter+1
		if filtered {
			l.head++
		} else {
			l.filter = -1
		}
	case draw.Style == theme.P10k:
		l.search, l.filter, l.head = 1, 2, 3
		if roomy {
			l.search, l.filter, l.head = 2, 3, 4
		}
	default:
		l.search, l.filter, l.head = 2, 3, 4
	}
	if !l.framed && (m.tab == tabFiles || len(m.shownColumns()) > 1) { // without a frame, this line says where the keys move
		l.barred, l.left = true, 1
	}
	if roomy && !l.framed {
		// A blank line does what the frame does otherwise.
		l.below++
		if filtered {
			l.head++
		}
	}
	l.rows = l.head + 1
	return l
}

// strip is a line of pieces, some of them clickable.
type strip struct {
	x, y   int
	pieces []draw.Piece
}

// top returns the lines above the list.
func (m *model) top() []strip {
	l := m.layout()
	filter := m.filterPieces()
	var tabs, search []draw.Piece
	switch {
	case draw.Style == theme.P10k:
		tabs = m.p10kTabs()
		search = append([]draw.Piece{{Text: "╰─", Style: draw.Line}, {Text: when(draw.NerdFont, "❯ ") + when(!draw.NerdFont, "› "), Style: draw.Good.Bold(true)}}, m.searchLine(m.width-6)...)
		search = append(search, draw.Piece{Text: "─╯", Style: draw.Line})
		filter = append([]draw.Piece{{Text: "   "}}, filter...)
	case draw.Style == theme.Titled && l.titled:
		return m.titledTop(l, filter)
	case draw.Style == theme.Cards:
		tabs, search = m.cardTabs(), m.cardSearch()
	case draw.Style == theme.Pills:
		tabs, search = m.pillTabs(), m.pillSearch()
	case draw.Style == theme.Retro:
		tabs, search = m.retroTabs(), m.searchLine(m.width)
	case l.boxed:
		out := m.box(0, [][]draw.Piece{draw.Fill(m.tabPieces(), m.width-4)})
		out = append(out, m.box(3, m.searchBoxes())...)
		if l.filter >= 0 {
			out = append(out, strip{y: l.filter, pieces: append([]draw.Piece{{Text: "  "}}, filter...)})
		}
		return out
	default:
		tabs, search = draw.Fill(m.tabPieces(), m.width), m.searchLine(m.width)
	}
	out := []strip{{y: l.tabs, pieces: tabs}, {y: l.search, pieces: search}}
	if draw.Style == theme.P10k && l.search > l.tabs+1 { // the sides of the prompt go on
		out = append(out, strip{y: l.tabs + 1, pieces: []draw.Piece{{Text: "│" + strings.Repeat(" ", m.width-2) + "│", Style: draw.Line}}})
	}
	if l.filter >= 0 {
		out = append(out, strip{y: l.filter, pieces: filter})
	}
	return out
}

// box draws frames around groups of pieces, side by side, on three lines.
func (m *model) box(y int, groups [][]draw.Piece) []strip {
	edge := func(left, right string) []draw.Piece {
		var out []draw.Piece
		for i, g := range groups {
			if i > 0 {
				out = append(out, draw.Piece{Text: " "})
			}
			out = append(out, draw.Piece{Text: left + strings.Repeat("─", draw.Width(g)+2) + right, Style: draw.Line})
		}
		return out
	}
	var middle []draw.Piece
	for i, g := range groups {
		if i > 0 {
			middle = append(middle, draw.Piece{Text: " "})
		}
		middle = append(middle, draw.Piece{Text: "│ ", Style: draw.Line})
		middle = append(middle, g...)
		middle = append(middle, draw.Piece{Text: " │", Style: draw.Line})
	}
	return []strip{{y: y, pieces: edge("╭", "╮")}, {y: y + 1, pieces: middle}, {y: y + 2, pieces: edge("╰", "╯")}}
}

func (m *model) hasSearchButtons() bool { return m.width >= 80 }

// searchButtons are the buttons beside the search, if there is room.
func (m *model) searchButtons() [][]draw.Piece {
	if !m.hasSearchButtons() {
		if b := m.listButton(); b != nil { // nothing may be missing without a reason
			return [][]draw.Piece{b}
		}
		return nil
	}
	var buttons [][]draw.Piece
	button := func(key rune, symbol, text string) {
		buttons = append(buttons, []draw.Piece{
			{Text: string(key), Style: draw.Accent, Key: char(key)}, {Text: " " + draw.Icon(symbol) + text, Style: draw.Base, Key: char(key)},
		})
	}
	if m.tab.marks() {
		button('f', draw.IconFilter, i18n.T("Filter"))
	}
	if m.editable() || m.tab == tabSnippets || m.tab == tabNetworks || m.tab == tabTags {
		button('n', draw.IconNew, m.newTitle())
	}
	if m.tab == tabExport {
		button('X', draw.IconFile, i18n.Tf("Target: %s", m.targetName()))
	}
	if m.tab.picks() {
		button('P', draw.IconCheck, i18n.T("Check all"))
	}
	if l := m.edited(); m.tab == tabList && l != nil {
		button('n', draw.IconNew, i18n.T("New entry"))
		button('7', draw.IconFile, sshconfig.Clean(l.source.Name))
		if n := len(l.edits); n > 0 {
			button('w', draw.IconCheck, i18n.Tf("Save (%d)", n))
		}
	}
	if m.tab == tabLists {
		button('n', draw.IconNew, i18n.T("New list"))
	}
	if b := m.listButton(); b != nil {
		buttons = append(buttons, b)
	}
	return buttons
}

// searchBoxes are the search and the buttons, each for a frame of its own.
func (m *model) searchBoxes() [][]draw.Piece {
	buttons, room := m.searchButtons(), m.width-4
	for _, b := range buttons {
		room -= draw.Width(b) + 5
	}
	return append([][]draw.Piece{m.searchText(room)}, buttons...)
}

// searchLine is the search with the buttons in one line without frames.
func (m *model) searchLine(width int) []draw.Piece {
	var right []draw.Piece
	if buttons := m.searchButtons(); draw.Style == theme.P10k {
		var segments []draw.Segment
		for _, b := range buttons {
			for i := range b {
				b[i].Style = b[i].Style.Background(draw.Raised)
			}
			segments = append(segments, draw.Segment{Style: draw.Chip, Pieces: b})
		}
		if right = draw.Powerline(segments, false); len(right) > 0 {
			right = append([]draw.Piece{{Text: " "}}, right...)
		}
	} else {
		for _, b := range buttons {
			right = append(append(right, draw.Piece{Text: "   "}), b...)
		}
	}
	return append(m.searchText(width-draw.Width(right)), right...)
}

// searchText is the search, exactly as wide as wanted, with the number of rows at
// the right edge.
func (m *model) searchText(width int) []draw.Piece {
	out := m.searchPieces()
	if last := len(out) - 1; last >= 2 {
		gap := width - draw.Width(out)
		if text := &out[1].Text; gap < 0 {
			keep := max(0, ansi.StringWidth(*text)+gap)
			if m.searching { // the end is where the user types
				*text = ansi.TruncateLeft(*text, ansi.StringWidth(*text)-keep, "")
			} else {
				*text = ansi.Truncate(*text, keep, "…")
			}
			gap = width - draw.Width(out)
		}
		out = append(out[:last:last], draw.Piece{Text: strings.Repeat(" ", max(0, gap))}, out[last])
	}
	return draw.Cut(out, width)
}

// newTitle names what n creates in the current view.
func (m *model) newTitle() string {
	switch m.tab {
	case tabPatterns:
		return i18n.T("New pattern")
	case tabBastions:
		return i18n.T("New jump host")
	case tabTunnels:
		return i18n.T("New tunnel")
	case tabSnippets:
		return i18n.T("New snippet")
	case tabNetworks:
		return i18n.T("New network")
	case tabTags:
		return i18n.T("New tag")
	}
	return i18n.T("New host")
}

func (m *model) p10kTabs() []draw.Piece {
	end := []draw.Piece{{Text: "─╮", Style: draw.Line}}
	width := m.width
	out := fitTabs(width, func(d tabDetail) []draw.Piece {
		left := []draw.Segment{draw.NewSegment(when(d >= tabIcons, draw.Icon(draw.IconApp))+"ssc", draw.Good.Background(draw.Raised).Bold(true))}
		for _, t := range m.tabTitles() {
			if t.hidden {
				continue
			}
			s, key, count := draw.Segment{Style: draw.Chip}, draw.Accent.Background(draw.Raised), draw.Dim.Background(draw.Raised)
			switch {
			case t.active:
				s.Style = draw.Selected.Bold(true)
				key, count = s.Style, draw.Selected
			case t.bad:
				s.Style = draw.Bad.Background(draw.Raised)
				count = s.Style
			case t.good:
				count = draw.Good.Background(draw.Raised)
			}
			s.Pieces = t.pieces(d, key, s.Style, count)
			left = append(left, s)
		}
		return append([]draw.Piece{{Text: "╭─", Style: draw.Line}}, draw.Powerline(left, true)...)
	})
	room := m.width - draw.Width(out) - draw.Width(end)
	if room < 0 {
		return out
	}
	return append(append(out, draw.Piece{Text: strings.Repeat("─", room), Style: draw.Line}), end...)
}

func when(on bool, text string) string {
	if on {
		return text
	}
	return ""
}
