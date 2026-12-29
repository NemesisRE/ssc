package draw

import (
	"image/color"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Piece is a styled part of a line that can be clicked if Key or Click is set.
type Piece struct {
	Text  string
	Style lipgloss.Style
	Key   tea.KeyPressMsg
	Click func() tea.Cmd // instead of Key
}

// Fill adds spaces to the line up to the width.
func Fill(pieces []Piece, width int) []Piece {
	return append(pieces, Piece{Text: strings.Repeat(" ", max(0, width-Width(pieces)))})
}

// Width is the number of columns that the pieces take.
func Width(pieces []Piece) int {
	w := 0
	for _, p := range pieces {
		w += ansi.StringWidth(p.Text)
	}
	return w
}

// Cut makes pieces exactly as wide as wanted.
func Cut(pieces []Piece, width int) []Piece {
	out := make([]Piece, 0, len(pieces)+1)
	for _, p := range pieces {
		p.Text = ansi.Truncate(p.Text, width, "")
		width -= ansi.StringWidth(p.Text)
		out = append(out, p)
	}
	return append(out, Piece{Text: strings.Repeat(" ", width)})
}

// Segment is a part of a powerline.
type Segment struct {
	Style  lipgloss.Style // with a background
	Pieces []Piece
}

// NewSegment returns a segment with a single text.
func NewSegment(text string, style lipgloss.Style) Segment {
	return Segment{Style: style, Pieces: []Piece{{Text: text, Style: style}}}
}

// padded returns the pieces with a space on both sides.
func (s Segment) padded() []Piece {
	out := slices.Clone(s.Pieces)
	out[0].Text = " " + out[0].Text
	out[len(out)-1].Text += " "
	return out
}

// Powerline joins segments. Without a Nerd Font the colours alone separate them.
func Powerline(segments []Segment, toRight bool) []Piece {
	var out []Piece
	for i, s := range segments {
		mine := s.Style.GetBackground()
		// The arrow points to the next segment, or to the one before.
		neighbour := segments[i+1:]
		if !toRight {
			neighbour = segments[max(0, i-1):i]
		}
		next, same := Background, false
		if len(neighbour) > 0 {
			next = neighbour[0].Style.GetBackground()
			same = next == mine
		}
		between := Piece{Text: map[bool]string{true: arrowRight, false: ArrowLeft}[toRight], Style: lipgloss.NewStyle().Foreground(mine).Background(next)}
		switch {
		case same:
			between = Piece{Text: "│", Style: Dim.Background(mine)}
		case !NerdFont:
			between.Text = ""
		}
		if toRight {
			out = append(append(out, s.padded()...), between)
		} else {
			out = append(append(out, between), s.padded()...)
		}
	}
	return out
}

// Render returns the pieces as text for the terminal, cut at the width.
func Render(pieces []Piece, width int) string {
	var b strings.Builder
	for _, p := range pieces {
		text := ansi.Truncate(p.Text, width, "")
		width -= ansi.StringWidth(text)
		b.WriteString(p.Style.Render(text))
	}
	return b.String()
}

// OnBack gives all pieces without a background this one.
func OnBack(pieces []Piece, back color.Color) []Piece {
	for i, p := range pieces {
		if p.Style.GetBackground() == (lipgloss.NoColor{}) {
			pieces[i].Style = p.Style.Background(back)
		}
	}
	return pieces
}

// Capsule puts pieces on the background of a style, with round ends if the font has
// them. The ends can be clicked like the pieces beside them.
func Capsule(pieces []Piece, look lipgloss.Style) []Piece {
	first, last := pieces[0], pieces[len(pieces)-1]
	first.Text, last.Text = " ", " "
	first.Style, last.Style = look, look
	if NerdFont {
		end := Base.Foreground(look.GetBackground())
		first.Text, last.Text = roundLeft, roundRight
		first.Style, last.Style = end, end
	}
	out := append([]Piece{first}, OnBack(pieces, look.GetBackground())...)
	return append(out, last)
}

// Spaced puts space around pieces, which belongs to them.
func Spaced(pieces []Piece, width int) []Piece {
	first, last := pieces[0], pieces[len(pieces)-1]
	first.Text, last.Text = strings.Repeat(" ", width), strings.Repeat(" ", width)
	first.Style, last.Style = first.Style.Underline(false), last.Style.Underline(false)
	return append(append([]Piece{first}, pieces...), last)
}
