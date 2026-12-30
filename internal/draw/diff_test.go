package draw

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
)

// marks shows rows as text: "-" and "+" for the background, [] around what stands out.
func marks(rows [][]Piece) []string {
	var out []string
	for _, row := range rows {
		line := map[bool]string{true: " "}[Edge(row, nil) == nil]
		switch Edge(row, nil) {
		case removed.line:
			line = "-"
		case added.line:
			line = "+"
		}
		for _, p := range row {
			if back := p.Style.GetBackground(); back == removed.part || back == added.part {
				p.Text = "[" + p.Text + "]"
			}
			line += p.Text
		}
		out = append(out, line)
	}
	return out
}

func checkMarks(t *testing.T, rows [][]Piece, want ...string) {
	t.Helper()
	if got := marks(rows); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestDiffOfFile(t *testing.T) {
	lines := edit.Compare(
		[]string{"Host web", "  HostName web01.example.com", "  Port 22", "", "# end"},
		[]string{"Host web", "  hostname web02.example.com", "  User me", "# end"})
	lines = append([]edit.DiffLine{{}}, lines...)
	checkMarks(t, Diff(lines),
		" …",
		" 1 ⋮ 1 │Host web",
		"-2 ⋮   │  [HostName] [web01].example.com",
		"-3 ⋮   │  Port 22",
		"-4 ⋮   │",
		"+  ⋮ 2 │  [hostname] [web02].example.com",
		"+  ⋮ 3 │  User me",
		" 5 ⋮ 4 │# end")
	if rows := Diff([]edit.DiffLine{{Op: ' ', Text: "a", Old: 9, New: 10}}); marks(rows)[0] != "  9 ⋮ 10 │a" {
		t.Errorf("%q", marks(rows))
	}
}

func TestDiffOfList(t *testing.T) {
	old := hostlist.List{Hosts: []hostlist.Host{{Name: "a", Port: 22}, {Name: "gone"}}, Snippets: []hostlist.Snippet{{Name: "s", Description: "a → b", Command: "one\ndf -h\nend"}}}
	now := hostlist.List{Hosts: []hostlist.Host{{Name: "a", Port: 2222}, {Name: "new"}}, Snippets: []hostlist.Snippet{{Name: "s", Description: "a → b", Command: "one\ndf -k\u200b\nend"}}}
	rows := Lines(now.Diff(old).All(), Dim, 60)
	checkMarks(t, rows,
		"-- a: Port [22]", "++ a: Port [2222]", "++ new", "-- gone",
		" ~ s: a → b", "     │ one", "-  - │ df -[h]", "+  + │ df -[k][<][U+200B][>]", "     │ end")
	// The title of a snippet with the same command stays one line as well.
	now.Snippets[0] = old.Snippets[0]
	now.Snippets[0].Description = "b → c"
	if got := marks(Lines(now.Diff(old).Snippets, Dim, 60)); got[0] != " ~ s: b → c" {
		t.Errorf("%q", got)
	}
	// All of a new command is new.
	checkMarks(t, Lines(now.Diff(hostlist.List{Hosts: now.Hosts}).Snippets, Dim, 60),
		"++ s: b → c", "+  + │ one", "+  + │ df -h", "+  + │ end")
	// A command that is too long goes on below, on the same background.
	checkMarks(t, Lines([]string{hostlist.OldMark + "abcdef", hostlist.NewMark + "xyz"}, Dim, 10), "-  - │ abcd", "-  - ┆ ef", "+  + │ xyz")
}

func TestRenderRow(t *testing.T) {
	row := []Piece{{Text: "ab"}, edge(added.line)}
	if got := RenderRow(row, 5); ansi.StringWidth(got) != 5 || !strings.Contains(got, "48;2") {
		t.Errorf("%q", got)
	}
	if got := RenderRow(row[:1], 5); got != "ab" {
		t.Errorf("a row without a background: %q", got)
	}
	lines := WrapRow([]Piece{{Text: "ab cdef g"}, edge(added.line)}, 5)
	if len(lines) != 3 || ansi.StringWidth(lines[0]) != 5 || ansi.StringWidth(lines[2]) != 5 {
		t.Errorf("%q", lines)
	}
}
