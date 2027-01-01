package draw

import (
	"image/color"
	"regexp"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Comparisons: what goes away is on red, what is new on green, and what differs within a
// line stands out.

// tint has the backgrounds of a line and of what differs within it.
type tint struct{ line, part color.Color }

func newTint(line, part string) tint { return tint{lipgloss.Color(line), lipgloss.Color(part)} }

// tintOf returns the look of the sign or the number of a line, and its backgrounds.
func tintOf(op byte) (lipgloss.Style, tint) {
	if op == '-' {
		return Bad, removed
	}
	return Good, added
}

// edge is a last piece without text. Its background goes on to the end of the row.
func edge(back color.Color) Piece { return Piece{Style: lipgloss.NewStyle().Background(back)} }

// Edge is the background for the rest of a row, usually the one of what the row is on.
func Edge(row []Piece, usual color.Color) color.Color {
	if len(row) > 0 {
		last := row[len(row)-1]
		if back := last.Style.GetBackground(); last.Text == "" && back != (lipgloss.NoColor{}) {
			return back
		}
	}
	return usual
}

// RenderRow renders a complete row. Its background goes on to the width, if it has one.
func RenderRow(row []Piece, width int) string {
	text := Render(row, Width(row))
	if back := Edge(row, nil); back != nil {
		text += lipgloss.NewStyle().Background(back).Render(strings.Repeat(" ", max(0, width-Width(row))))
	}
	return text
}

// WrapRow is RenderRow with as many lines as it takes.
func WrapRow(row []Piece, width int) []string {
	back := Edge(row, nil)
	if back == nil || Width(row) <= width {
		return []string{RenderRow(row, width)}
	}
	lines := strings.Split(lipgloss.Wrap(Render(row, Width(row)), width, ""), "\n")
	for i, l := range lines {
		lines[i] = l + lipgloss.NewStyle().Background(back).Render(strings.Repeat(" ", max(0, width-ansi.StringWidth(l))))
	}
	return lines
}

// Diff shows a change of a config file, with the numbers of the lines before and after.
func Diff(lines []edit.DiffLine) [][]Piece {
	return diffRows(lines, func(l edit.DiffLine) []Piece { return Config(l.Text) })
}

func diffRows(lines []edit.DiffLine, look func(edit.DiffLine) []Piece) [][]Piece {
	last := 0
	rows := make([][]Piece, len(lines))
	for i, l := range lines {
		last = max(last, l.Old, l.New)
		if l.Op != 0 {
			rows[i] = look(l)
		}
	}
	tintLines(lines, rows)
	digits := len(strconv.Itoa(last))
	number := func(n int) string {
		text := ""
		if n > 0 {
			text = strconv.Itoa(n)
		}
		return strings.Repeat(" ", digits-len(text)) + text
	}
	for i, l := range lines {
		look := Dim
		switch l.Op {
		case 0:
			rows[i] = []Piece{{Text: strings.Repeat(" ", digits-1) + "…", Style: Dim}}
			continue
		case '+', '-':
			look, _ = tintOf(l.Op)
		}
		gutter := []Piece{
			{Text: number(l.Old), Style: look},
			{Text: " ⋮ ", Style: Accent},
			{Text: number(l.New), Style: look},
			{Text: " │", Style: Accent},
		}
		rows[i] = append(gutter, rows[i]...)
	}
	return rows
}

// tintLines gives the rows of changed lines their background. What goes away has no other
// colours, so that the eye stays with what is there afterwards.
func tintLines(lines []edit.DiffLine, rows [][]Piece) {
	for i := 0; i < len(lines); {
		if lines[i].Op != '+' && lines[i].Op != '-' {
			i++
			continue
		}
		from := i
		for i < len(lines) && lines[i].Op == '-' {
			i++
		}
		middle := i
		for i < len(lines) && lines[i].Op == '+' {
			i++
		}
		// A line belongs to the next one that starts with the same word.
		partner := make(map[int][]bool)
		next := middle
		for a := from; a < middle; a++ {
			for b := next; b < i; b++ {
				if key := firstWord(rows[a]); key != "" && strings.EqualFold(key, firstWord(rows[b])) {
					partner[a], partner[b] = differences(textOf(rows[a]), textOf(rows[b]))
					next = b + 1
					break
				}
			}
		}
		for n := from; n < i; n++ {
			rows[n] = tinted(rows[n], lines[n].Op, partner[n])
		}
	}
}

func textOf(row []Piece) string {
	var out strings.Builder
	for _, p := range row {
		out.WriteString(p.Text)
	}
	return out.String()
}

func firstWord(row []Piece) string {
	if words := strings.Fields(textOf(row)); len(words) > 0 {
		return words[0]
	}
	return ""
}

// unit is a word or a single other character, so that a name such as web01.example.com
// has several.
var unit = regexp.MustCompile(`[\p{L}\p{N}_]+|\s+|.`)

// differences tells for each byte of two lines whether the other line lacks it.
func differences(old, now string) (inOld, inNow []bool) {
	for _, u := range edit.Compare(unit.FindAllString(old, -1), unit.FindAllString(now, -1)) {
		for range len(u.Text) {
			if u.Op != '+' {
				inOld = append(inOld, u.Op == '-')
			}
			if u.Op != '-' {
				inNow = append(inNow, u.Op == '+')
			}
		}
	}
	return inOld, inNow
}

// tinted puts a row on the background for op, up to its end. differs has the bytes that
// stand out, or nothing.
func tinted(row []Piece, op byte, differs []bool) []Piece {
	_, back := tintOf(op)
	var out []Piece
	at := 0
	for _, p := range row {
		if op == '-' {
			p.Style = Base
		}
		for p.Text != "" {
			strong := at < len(differs) && differs[at]
			n := 1
			for n < len(p.Text) && strong == (at+n < len(differs) && differs[at+n]) {
				n++
			}
			part := Piece{Text: p.Text[:n], Style: p.Style.Background(back.line)}
			if strong {
				part.Style = Strong.Background(back.part)
			}
			out = append(out, part)
			p.Text, at = p.Text[n:], at+n
		}
	}
	return append(out, edge(back.line))
}

// changeLine shows a line that says what a change does to an entry of a list. An entry with
// other values gets two rows, before and after.
func changeLine(line string, plain lipgloss.Style, title bool) [][]Piece {
	line = sshconfig.Clean(strings.ReplaceAll(line, "\t", ConfigIndent))
	row := func(op byte, text string, differs []bool) []Piece {
		look, back := tintOf(op)
		sign := Piece{Text: string(op) + " ", Style: look.Background(back.line)}
		return append([]Piece{sign}, tinted([]Piece{{Text: text, Style: Base}}, op, differs)...)
	}
	op, text, _ := strings.Cut(line, " ")
	switch op {
	case "+", "-":
		return [][]Piece{row(op[0], text, nil)}
	case "~":
		if old, now, ok := hostlist.Values(text); ok && !title {
			inOld, inNow := differences(old, now)
			return [][]Piece{row('-', old, inOld), row('+', now, inNow)}
		}
	}
	return [][]Piece{{{Text: line, Style: plain}}}
}

// codeDiff shows how a command changes. All lines of both are there. Without an old one,
// everything is new.
func codeDiff(old, now string, width int) [][]Piece {
	var was []string
	if old != "" {
		was = strings.Split(old, "\n")
	}
	lines := edit.Compare(was, strings.Split(now, "\n"))
	before, after := Shell(old), Shell(now)
	rows := make([][]Piece, len(lines))
	for i, l := range lines {
		if l.Op == '-' {
			rows[i] = before[l.Old-1]
		} else {
			rows[i] = after[l.New-1]
		}
	}
	tintLines(lines, rows)
	var out [][]Piece
	for i, l := range lines {
		if l.Op == ' ' {
			out = append(out, codeLine(strings.Replace(hostlist.OldMark, "-", " ", 1), rows[i], Line, width)...)
			continue
		}
		look, back := tintOf(l.Op)
		mark := map[byte]string{'-': hostlist.OldMark, '+': hostlist.NewMark}[l.Op]
		for _, part := range codeLine(mark, rows[i], look.Background(back.line), width) {
			if Edge(part, nil) == nil {
				part = append(part, edge(back.line))
			}
			out = append(out, part)
		}
	}
	return out
}
