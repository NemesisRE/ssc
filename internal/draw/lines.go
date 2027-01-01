package draw

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/theme"
)

// Overlay puts lines in a frame above the screen.
func Overlay(screen string, lines []string, x, y, width, height int) string {
	border := lipgloss.RoundedBorder()
	if Style == theme.Retro {
		border = lipgloss.DoubleBorder()
	}
	box := lipgloss.NewStyle().Border(border).BorderForeground(Accent.GetForeground()).
		Background(Panel).BorderBackground(Panel).Padding(0, 1).Render(strings.Join(lines, "\n"))
	canvas := lipgloss.NewCanvas(width, height)
	canvas.Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(box).X(x).Y(y).Z(1),
	))
	return canvas.Render()
}

// OnPanel gives a line with colours the background of windows, wherever it has none.
func OnPanel(text string) string {
	back, _, _ := strings.Cut(lipgloss.NewStyle().Background(Panel).Render("x"), "x")
	return back + strings.NewReplacer("\x1b[m", "\x1b[m"+back, "\x1b[0m", "\x1b[m"+back).Replace(text) + "\x1b[m"
}

// Flow puts short parts into as few lines as possible.
func Flow(parts []string, width int) []string {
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

// Pad makes a rendered line exactly as wide as wanted.
func Pad(s string, width int) string {
	s = ansi.Truncate(s, width, "")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

// EdgeLook is the colour of the edge around a part of the screen. The one that the keys
// move in stands out.
func EdgeLook(active bool) lipgloss.Style {
	if active {
		return Accent
	}
	return Line
}

// TitledFrame is a frame with a title in its upper edge.
func TitledFrame(lines []string, width int, symbol, title string, active bool) []string {
	border, look, name := lipgloss.RoundedBorder(), EdgeLook(active), Strong
	if Style == theme.Retro {
		border, name = lipgloss.DoubleBorder(), Heading.Bold(true)
	}
	if title != "" {
		title = ansi.Truncate(" "+Icon(symbol)+title+" ", width-2, "…")
	}
	left, rest := 1, width-ansi.StringWidth(title)
	if Style == theme.Retro {
		left = rest / 2
	}
	out := []string{look.Render(border.TopLeft+strings.Repeat(border.Top, left)) + name.Render(title) +
		look.Render(strings.Repeat(border.Top, rest-left)+border.TopRight)}
	for _, l := range lines {
		out = append(out, look.Render(border.Left)+l+look.Render(border.Right))
	}
	return append(out, look.Render(border.BottomLeft+strings.Repeat(border.Bottom, width)+border.BottomRight))
}

// Frame puts a frame around lines of the same width.
func Frame(lines []string, width int, active bool) []string {
	look := EdgeLook(active)
	out := []string{look.Render("╭" + strings.Repeat("─", width) + "╮")}
	for _, l := range lines {
		out = append(out, look.Render("│")+l+look.Render("│"))
	}
	return append(out, look.Render("╰"+strings.Repeat("─", width)+"╯"))
}

// WrapWords breaks a text between its words.
func WrapWords(text string, width int) []string {
	if text == "" {
		return nil
	}
	return strings.Split(lipgloss.Wrap(text, width, ""), "\n")
}
