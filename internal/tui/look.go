package tui

import (
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/theme"
)

// The current look, set by useLook.
var (
	style    string // one of theme.Styles
	nerdFont bool

	background, panel, raised, foreground, frameColour color.Color
	cursorBack                                         color.Color // of the row with the cursor
	palette                                            []color.Color

	base, strong, dim, faint, heading, accent, good, bad, jump, active, selected, line, chip lipgloss.Style
)

func init() { useLook("", "", false) }

// useLook changes the look from the next drawing on. Empty means the default.
func useLook(newStyle, scheme string, icons bool) {
	if style = newStyle; style == "" {
		style = theme.Styles()[0]
	}
	nerdFont = icons
	s := theme.Find(scheme)
	background, panel, raised = lipgloss.Color(s.Background), lipgloss.Color(s.Panel), lipgloss.Color(s.Raised)
	foreground, frameColour = lipgloss.Color(s.Foreground), lipgloss.Color(s.Line)
	cursorBack = lipgloss.Color(s.CursorRow())
	palette = nil
	for _, c := range s.Palette {
		palette = append(palette, lipgloss.Color(c))
	}
	base = lipgloss.NewStyle().Foreground(foreground)
	strong = base.Foreground(lipgloss.Color(s.Bright)).Bold(true)
	dim = base.Foreground(lipgloss.Color(s.Muted))
	faint = base.Foreground(lipgloss.Color(s.Faint())).Italic(true)
	heading = base.Foreground(lipgloss.Color(s.Heading))
	accent = base.Foreground(lipgloss.Color(s.Accent))
	good = base.Foreground(lipgloss.Color(s.Good))
	bad = base.Foreground(lipgloss.Color(s.Bad))
	jump = base.Foreground(palette[0])
	active = accent.Bold(true).Underline(true)
	selected = lipgloss.NewStyle().Foreground(background).Background(accent.GetForeground())
	line = base.Foreground(frameColour)
	chip = base.Background(raised)
}

// Icons from Nerd Fonts, all from the sets "md" and "ple".
const (
	iconApp     = "\U000f018d"
	iconHost    = "\U000f048b"
	iconPattern = "\U000f06c4"
	iconBastion = "\U000f099d"
	iconTunnel  = "\U000f183d"
	iconCheck   = "\U000f05e0"
	iconProblem = "\U000f0026"
	iconSearch  = "\U000f0349"
	iconFilter  = "\U000f0232"
	iconNew     = "\U000f0415"
	iconPath    = "\U000f0d20"
	iconTag     = "\U000f04f9"
	iconName    = "\U000f0004"
	iconImport  = "\U000f02fa"
	iconExport  = "\U000f0207"
	iconShared  = "\U000f0318"
	iconKey     = "\U000f0306"
	iconFile    = "\U000f0219"
	iconPicked  = "\U000f0132"
	iconOpen    = "\U000f0131"

	arrowRight = "\ue0b0"
	arrowLeft  = "\ue0b2"
	roundLeft  = "\ue0b6"
	roundRight = "\ue0b4"
)

// icon returns a symbol with a space behind it, or nothing without a Nerd Font.
func icon(symbol string) string {
	if !nerdFont {
		return ""
	}
	return symbol + " "
}

// colourOf gives the same text always the same colour.
func colourOf(text string) lipgloss.Style {
	return base.Foreground(palette[tags.Colour(text, len(palette))])
}

// layout says on which line each part of the screen is.
type layout struct {
	boxed  bool // frames around the tabs and the search
	framed bool // frames around the list, the details and the form
	titled bool // with titles in these frames

	tabs, search, filter int // filter is -1 without a line for it
	head, rows           int // column titles and the first row
	left                 int // first column of the list
	below                int // lines below the last row
}

func (m *model) layout() layout {
	l := layout{below: 1}
	roomy := m.height >= 26 // a low window needs its lines for the list
	filtered := len(m.filter) > 0 && m.survey != nil
	switch {
	case style == theme.Frames && m.height >= 14:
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
	case (style == theme.Titled || style == theme.Retro) && m.height >= 14:
		if l.titled, l.framed = true, true; style == theme.Titled { // the edge below the search has the buttons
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
	case style == theme.P10k:
		l.search, l.filter, l.head = 1, 2, 3
		if roomy {
			l.search, l.filter, l.head = 2, 3, 4
		}
	default:
		l.search, l.filter, l.head = 2, 3, 4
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
	pieces []piece
}

// top returns the lines above the list.
func (m *model) top() []strip {
	l := m.layout()
	filter := m.filterPieces()
	var tabs, search []piece
	switch {
	case style == theme.P10k:
		tabs = m.p10kTabs()
		search = append([]piece{{text: "╰─", style: line}, {text: when(nerdFont, "❯ ") + when(!nerdFont, "› "), style: good.Bold(true)}}, m.searchLine(m.width-6)...)
		search = append(search, piece{text: "─╯", style: line})
		filter = append([]piece{{text: "   "}}, filter...)
	case style == theme.Titled && l.titled:
		return m.titledTop(l, filter)
	case style == theme.Cards:
		tabs, search = m.cardTabs(), m.cardSearch()
	case style == theme.Pills:
		tabs, search = m.pillTabs(), m.pillSearch()
	case style == theme.Retro:
		tabs, search = m.retroTabs(), m.searchLine(m.width)
	case l.boxed:
		out := m.box(0, [][]piece{m.withUpdate(m.tabPieces(), m.width-4)})
		out = append(out, m.box(3, m.searchBoxes())...)
		if l.filter >= 0 {
			out = append(out, strip{y: l.filter, pieces: append([]piece{{text: "  "}}, filter...)})
		}
		return out
	default:
		tabs, search = m.withUpdate(m.tabPieces(), m.width), m.searchLine(m.width)
	}
	out := []strip{{y: l.tabs, pieces: tabs}, {y: l.search, pieces: search}}
	if style == theme.P10k && l.search > l.tabs+1 { // the sides of the prompt go on
		out = append(out, strip{y: l.tabs + 1, pieces: []piece{{text: "│" + strings.Repeat(" ", m.width-2) + "│", style: line}}})
	}
	if l.filter >= 0 {
		out = append(out, strip{y: l.filter, pieces: filter})
	}
	return out
}

// box draws frames around groups of pieces, side by side, on three lines.
func (m *model) box(y int, groups [][]piece) []strip {
	edge := func(left, right string) []piece {
		var out []piece
		for i, g := range groups {
			if i > 0 {
				out = append(out, piece{text: " "})
			}
			out = append(out, piece{text: left + strings.Repeat("─", piecesWidth(g)+2) + right, style: line})
		}
		return out
	}
	var middle []piece
	for i, g := range groups {
		if i > 0 {
			middle = append(middle, piece{text: " "})
		}
		middle = append(middle, piece{text: "│ ", style: line})
		middle = append(middle, g...)
		middle = append(middle, piece{text: " │", style: line})
	}
	return []strip{{y: y, pieces: edge("╭", "╮")}, {y: y + 1, pieces: middle}, {y: y + 2, pieces: edge("╰", "╯")}}
}

func (m *model) hasSearchButtons() bool { return m.width >= 80 }

// searchButtons are the buttons beside the search, if there is room.
func (m *model) searchButtons() [][]piece {
	if !m.hasSearchButtons() {
		return nil
	}
	var buttons [][]piece
	button := func(key rune, symbol, text string) {
		buttons = append(buttons, []piece{
			{text: string(key), style: accent, key: char(key)}, {text: " " + icon(symbol) + text, style: base, key: char(key)},
		})
	}
	if m.tab == tabHosts {
		button('f', iconFilter, i18n.T("Filter"))
	}
	if m.editable() {
		button('n', iconNew, m.newTitle())
	}
	if m.tab == tabExport {
		button('X', iconFile, i18n.Tf("Target: %s", m.targetName()))
	}
	if m.tab.picks() {
		button('P', iconCheck, i18n.T("Check all"))
	}
	if l := m.edited(); m.tab == tabTeam && l != nil {
		button('n', iconNew, i18n.T("New entry"))
		button('g', iconFile, sshconfig.Clean(l.source.Name))
		if n := len(l.edits); n > 0 {
			button('w', iconCheck, i18n.Tf("Save (%d)", n))
		}
	}
	return buttons
}

// searchBoxes are the search and the buttons, each for a frame of its own.
func (m *model) searchBoxes() [][]piece {
	buttons, room := m.searchButtons(), m.width-4
	for _, b := range buttons {
		room -= piecesWidth(b) + 5
	}
	return append([][]piece{m.searchText(room)}, buttons...)
}

// searchLine is the search with the buttons in one line without frames.
func (m *model) searchLine(width int) []piece {
	var right []piece
	if buttons := m.searchButtons(); style == theme.P10k {
		var segments []segment
		for _, b := range buttons {
			for i := range b {
				b[i].style = b[i].style.Background(raised)
			}
			segments = append(segments, segment{style: chip, pieces: b})
		}
		if right = powerline(segments, false); len(right) > 0 {
			right = append([]piece{{text: " "}}, right...)
		}
	} else {
		for _, b := range buttons {
			right = append(append(right, piece{text: "   "}), b...)
		}
	}
	return append(m.searchText(width-piecesWidth(right)), right...)
}

// searchText is the search, exactly as wide as wanted, with the number of rows at
// the right edge.
func (m *model) searchText(width int) []piece {
	out := m.searchPieces()
	if last := len(out) - 1; last >= 2 {
		gap := width - piecesWidth(out)
		if text := &out[1].text; gap < 0 {
			keep := max(0, ansi.StringWidth(*text)+gap)
			if m.searching { // the end is where the user types
				*text = ansi.TruncateLeft(*text, ansi.StringWidth(*text)-keep, "")
			} else {
				*text = ansi.Truncate(*text, keep, "…")
			}
			gap = width - piecesWidth(out)
		}
		out = append(out[:last:last], piece{text: strings.Repeat(" ", max(0, gap))}, out[last])
	}
	return cutPieces(out, width)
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
	}
	return i18n.T("New host")
}

// cutPieces makes pieces exactly as wide as wanted.
func cutPieces(pieces []piece, width int) []piece {
	out := make([]piece, 0, len(pieces)+1)
	for _, p := range pieces {
		p.text = ansi.Truncate(p.text, width, "")
		width -= ansi.StringWidth(p.text)
		out = append(out, p)
	}
	return append(out, piece{text: strings.Repeat(" ", width)})
}

// segment is a part of a powerline.
type segment struct {
	style  lipgloss.Style // with a background
	pieces []piece
}

func newSegment(text string, style lipgloss.Style) segment {
	return segment{style: style, pieces: []piece{{text: text, style: style}}}
}

// padded returns the pieces with a space on both sides.
func (s segment) padded() []piece {
	out := slices.Clone(s.pieces)
	out[0].text = " " + out[0].text
	out[len(out)-1].text += " "
	return out
}

// powerline joins segments. Without a Nerd Font the colours alone separate them.
func powerline(segments []segment, toRight bool) []piece {
	var out []piece
	for i, s := range segments {
		mine := s.style.GetBackground()
		// The arrow points to the next segment, or to the one before.
		neighbour := segments[i+1:]
		if !toRight {
			neighbour = segments[max(0, i-1):i]
		}
		next, same := background, false
		if len(neighbour) > 0 {
			next = neighbour[0].style.GetBackground()
			same = next == mine
		}
		between := piece{text: map[bool]string{true: arrowRight, false: arrowLeft}[toRight], style: lipgloss.NewStyle().Foreground(mine).Background(next)}
		switch {
		case same:
			between = piece{text: "│", style: dim.Background(mine)}
		case !nerdFont:
			between.text = ""
		}
		if toRight {
			out = append(append(out, s.padded()...), between)
		} else {
			out = append(append(out, between), s.padded()...)
		}
	}
	return out
}

func (m *model) p10kTabs() []piece {
	end := []piece{{text: "─╮", style: line}}
	width := m.width
	if notice := m.updateRoom(); notice > 0 {
		width -= notice + piecesWidth(end)
	}
	out := fitTabs(width, func(d tabDetail) []piece {
		left := []segment{newSegment(when(d >= tabIcons, icon(iconApp))+"ssc", good.Background(raised).Bold(true))}
		for _, t := range m.tabTitles() {
			if t.hidden {
				continue
			}
			s, key, count := segment{style: chip}, accent.Background(raised), dim.Background(raised)
			switch {
			case t.active:
				s.style = selected.Bold(true)
				key, count = s.style, selected
			case t.bad:
				s.style = bad.Background(raised)
				count = s.style
			case t.good:
				count = good.Background(raised)
			}
			s.pieces = t.pieces(d, key, s.style, count)
			left = append(left, s)
		}
		return append([]piece{{text: "╭─", style: line}}, powerline(left, true)...)
	})
	room := m.width - piecesWidth(out) - piecesWidth(end)
	if room < m.updateRoom() {
		return out
	}
	update := m.updatePieces(room)
	end = append(update, end...)
	room -= piecesWidth(update)
	return append(append(out, piece{text: strings.Repeat("─", room), style: line}), end...)
}

func when(on bool, text string) string {
	if on {
		return text
	}
	return ""
}

// stateMark shows without colours whether something is open.
func stateMark(open bool) string {
	if open {
		return "● "
	}
	return "○ "
}

// renderTitle shows the title of a group in the details.
func renderTitle(symbol, text string) string {
	text = icon(symbol) + text
	switch style {
	case theme.P10k:
	case theme.Pills:
		return pill(text, heading.Background(raised))
	default:
		return heading.Render(text)
	}
	return renderPieces(powerline([]segment{newSegment(text, heading.Background(raised))}, true), detailMin-detailFrame)
}

// pill renders a short text on a background, with round ends if the font has them.
func pill(text string, s lipgloss.Style) string {
	if !nerdFont {
		return s.Render(" " + text + " ")
	}
	end := lipgloss.NewStyle().Foreground(s.GetBackground())
	return end.Render(roundLeft) + s.Render(text) + end.Render(roundRight)
}

// flow puts short parts into as few lines as possible.
func flow(parts []string, width int) []string {
	var out []string
	for _, p := range parts {
		if last := len(out) - 1; last >= 0 && ansi.StringWidth(out[last])+1+ansi.StringWidth(p) <= width {
			out[last] += " " + p
			continue
		}
		out = append(out, ansi.Truncate(p, width, "…"))
	}
	return out
}

// pad makes a rendered line exactly as wide as wanted.
func pad(s string, width int) string {
	s = ansi.Truncate(s, width, "")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func renderPieces(pieces []piece, width int) string {
	var b strings.Builder
	for _, p := range pieces {
		text := ansi.Truncate(p.text, width, "")
		width -= ansi.StringWidth(text)
		b.WriteString(p.style.Render(text))
	}
	return b.String()
}
