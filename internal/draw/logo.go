package draw

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// logoBanner is the A2 (Proxy) logo on a 22 x 13 pixel grid (22 x 7 terminal cells):
// centered "ssc" above the route ■ ── ❯ ── ■. Every cell uses at most one color role.
var logoBanner = []string{
	".FFFFF...FFFFF...FFFFF",
	"FF......FF......FF....",
	"FF......FF......FF....",
	".FFFF....FFFF...FF....",
	"....FF......FF..FF....",
	"....FF......FF..FF....",
	"FFFFF...FFFFF....FFFFF",
	"......................",
	".........JJ...........",
	"AAA.......JJ.......HHH",
	"AAALLLLLL..JJ.LLLLLHHH",
	"AAA.......JJ.......HHH",
	".........JJ...........",
}

// logoIcon is the compact 16 x 5 pixel icon (16 x 3 terminal cells): ■ ── ❯ ── ■.
var logoIcon = []string{
	"......JJ........",
	".AAA...JJ...HHH.",
	".AAAL...JJ.LHHH.",
	".AAA...JJ...HHH.",
	"......JJ........",
}

// LogoLines returns the ssc banner as styled Piece rows using the active theme.
func LogoLines() [][]Piece { return logoPieces(logoBanner) }

// LogoIconLines returns the compact proxy icon as styled Piece rows using the active theme.
func LogoIconLines() [][]Piece { return logoPieces(logoIcon) }

// LogoText returns the ssc banner as plain Unicode half blocks without colors.
func LogoText() string { return renderLogoText(logoBanner, nil) }

// LogoANSI returns the ssc banner colored with standard 16 ANSI colors so it adapts
// to the user's terminal theme.
func LogoANSI() string { return renderLogoText(logoBanner, logoANSI) }

func logoStyle(role byte) lipgloss.Style {
	switch role {
	case 'F':
		return Strong
	case 'A':
		return Accent
	case 'L':
		return Line
	case 'J':
		return Heading
	case 'H':
		return Good
	default:
		return Base
	}
}

func logoANSI(role byte) string {
	switch role {
	case 'F':
		return "1"
	case 'A':
		return "34"
	case 'L':
		return "90"
	case 'J':
		return "33"
	case 'H':
		return "32"
	default:
		return ""
	}
}

func logoCell(top, bot byte) (rune, byte) {
	switch {
	case top == '.' && bot == '.':
		return ' ', 0
	case top == bot:
		return '█', top
	case bot == '.':
		return '▀', top
	default: // top == '.'; grids never put two colors in one cell
		return '▄', bot
	}
}

func logoPieces(grid []string) [][]Piece {
	rows := make([][]Piece, 0, (len(grid)+1)/2)
	for y := 0; y < len(grid); y += 2 {
		top := grid[y]
		bot := strings.Repeat(".", len(top))
		if y+1 < len(grid) {
			bot = grid[y+1]
		}
		var pieces []Piece
		var run strings.Builder
		var cur byte
		flush := func() {
			if run.Len() == 0 {
				return
			}
			text := run.String()
			run.Reset()
			p := Piece{Text: text}
			if cur != 0 {
				p.Style = logoStyle(cur)
			}
			pieces = append(pieces, p)
		}
		for x := range len(top) {
			ch, role := logoCell(top[x], bot[x])
			if role != cur {
				flush()
				cur = role
			}
			run.WriteRune(ch)
		}
		flush()
		// Trim trailing spaces so dialogs do not pad unnecessarily.
		if n := len(pieces); n > 0 && pieces[n-1].Style.GetForeground() == (lipgloss.NoColor{}) {
			trimmed := strings.TrimRight(pieces[n-1].Text, " ")
			if trimmed == "" {
				pieces = pieces[:n-1]
			} else {
				pieces[n-1].Text = trimmed
			}
		}
		rows = append(rows, pieces)
	}
	return rows
}

func renderLogoText(grid []string, sgr func(byte) string) string {
	var b strings.Builder
	for y := 0; y < len(grid); y += 2 {
		top := grid[y]
		bot := strings.Repeat(".", len(top))
		if y+1 < len(grid) {
			bot = grid[y+1]
		}
		var line, run strings.Builder
		var cur byte
		flush := func() {
			if run.Len() == 0 {
				return
			}
			text := run.String()
			run.Reset()
			if sgr != nil && cur != 0 {
				line.WriteString("\x1b[" + sgr(cur) + "m" + text + "\x1b[0m")
			} else {
				line.WriteString(text)
			}
		}
		for x := range len(top) {
			ch, role := logoCell(top[x], bot[x])
			if sgr != nil && role != cur {
				flush()
				cur = role
			}
			run.WriteRune(ch)
		}
		flush()
		b.WriteString(strings.TrimRight(line.String(), " "))
		if y+2 < len(grid) {
			b.WriteByte('\n')
		}
	}
	return b.String()
}
