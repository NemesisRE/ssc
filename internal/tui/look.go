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
	pickedBack                                         color.Color // of rows that the user has selected
	palette                                            []color.Color

	base, strong, dim, heading, accent, good, bad, jump, active, selected, line, chip lipgloss.Style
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
	pickedBack = lipgloss.Color(s.PickedRow())
	palette = nil
	for _, c := range s.Palette {
		palette = append(palette, lipgloss.Color(c))
	}
	base = lipgloss.NewStyle().Foreground(foreground)
	strong = base.Foreground(lipgloss.Color(s.Bright)).Bold(true)
	dim = base.Foreground(lipgloss.Color(s.Muted))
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
	iconShared  = "\U000f0318"
	iconFile    = "\U000f0219"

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
	boxed  bool // the frame also has the tabs and the search
	framed bool // a frame around the list, the details and the form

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
		if l.boxed = roomy; l.boxed {
			l.tabs, l.search, l.filter = 1, 3, 5
		} else {
			l.search, l.filter = 1, 2
		}
		l.framed, l.left, l.below = true, 1, 2
		if !filtered {
			l.filter = -1
		}
		// The last line above the column titles is a line of the frame.
		l.head = max(l.search, l.filter) + 2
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

// area is the part of the screen between the search and the status, inside of
// its frame.
func (m *model) area() (x, y, width, height int) {
	l := m.layout()
	x = l.left * 2
	return x, l.head, m.width - 2*x, m.height - l.below - l.head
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
		search = append([]piece{{text: "╰─", style: line}, {text: "❯ ", style: good.Bold(true)}}, m.searchLine(m.width-6)...)
		search = append(search, piece{text: "─╯", style: line})
		filter = append([]piece{{text: "   "}}, filter...)
	case l.framed:
		return m.framedTop(l, filter)
	default:
		tabs, search = padPieces(m.tabPieces(), m.width), m.searchLine(m.width)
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

// framedTop returns the lines above the list and all horizontal lines of the frame.
// The parts share their lines, because a line of its own for each would need a gap
// of a whole row between them.
func (m *model) framedTop(l layout, filter []piece) []strip {
	var out []strip
	rule := func(y int, up, down []int) {
		out = append(out, strip{y: y, pieces: []piece{{text: ruler(m.width, up, down, y == 0 || !l.boxed && y == l.head-1, y == m.height-l.below), style: line}}})
	}
	var body []int
	if m.form == nil && m.width >= detailFrom {
		body = []int{m.listWidth() - 1}
	}
	rule(m.height-l.below, body, nil)
	if !l.boxed {
		out = append(out, strip{y: l.tabs, pieces: padPieces(m.tabPieces(), m.width)}, strip{y: l.search, pieces: m.searchLine(m.width)})
		if l.filter >= 0 {
			out = append(out, strip{y: l.filter, pieces: filter})
		}
		rule(l.head-1, nil, body)
		return out
	}
	side := piece{text: "│", style: line}
	row := func(y int, groups ...[]piece) (cuts []int) {
		pieces, x := []piece{side}, 0
		for _, g := range groups {
			pieces = append(append(append(pieces, piece{text: " "}), g...), piece{text: " "}, side)
			x += piecesWidth(g) + 3
			cuts = append(cuts, x)
		}
		out = append(out, strip{y: y, pieces: pieces})
		return cuts[:len(cuts)-1]
	}
	buttons, room := m.searchButtons(), m.width-4
	for _, b := range buttons {
		room -= piecesWidth(b) + 3
	}
	row(l.tabs, padPieces(m.tabPieces(), m.width-4))
	cuts := row(l.search, append([][]piece{m.searchText(room)}, buttons...)...)
	rule(0, nil, nil)
	rule(l.search-1, nil, cuts)
	if l.filter >= 0 {
		row(l.filter, cutPieces(filter, m.width-4))
		rule(l.filter-1, cuts, nil)
		cuts = nil
	}
	rule(l.head-1, cuts, body)
	return out
}

// ruler is a horizontal line of the frame. It joins the vertical lines that end or
// begin at the columns up and down.
func ruler(width int, up, down []int, top, bottom bool) string {
	out := []rune(strings.Repeat("─", width))
	for _, x := range up {
		out[x] = '┴'
	}
	for _, x := range down {
		if out[x] = '┬'; slices.Contains(up, x) {
			out[x] = '┼'
		}
	}
	out[0], out[width-1] = '├', '┤'
	switch {
	case top:
		out[0], out[width-1] = '╭', '╮'
	case bottom:
		out[0], out[width-1] = '╰', '╯'
	}
	return string(out)
}

func (m *model) hasSearchButtons() bool { return m.width >= 80 && m.form == nil }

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
	if m.tab == tabImport {
		button('L', iconFile, i18n.Tf("Target: %s", m.targetName()))
		button('P', iconCheck, i18n.T("Check all"))
	}
	if l := m.edited(); m.tab == tabTeam && l != nil {
		button('n', iconNew, i18n.T("New entry"))
		button('L', iconFile, sshconfig.Clean(l.source.Name))
		if n := len(l.edits); n > 0 {
			button('w', iconCheck, i18n.Tf("Save (%d)", n))
		}
	}
	return buttons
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
	out := fitTabs(m.width, func(d tabDetail) []piece {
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
	end := []piece{{text: "─╮", style: line}}
	room := m.width - piecesWidth(out) - piecesWidth(end)
	if room < 0 {
		return out
	}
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
	if style != theme.P10k {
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
