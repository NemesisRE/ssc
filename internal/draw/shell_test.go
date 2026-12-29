package draw

import (
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/hostlist"
)

func TestShellColours(t *testing.T) {
	// Below every character stands what it is.
	names := map[shellKind]rune{shellPlain: ' ', shellCommand: 'c', shellKeyword: 'k', shellOption: 'o', shellString: 's', shellVariable: 'v', shellOperator: '+', shellComment: '#'}
	for _, c := range [][2]string{
		{`df -h /var | sort`, `cc oo      + cccc`},
		{`a && b; c & d`, `c ++ c+ c + c`},
		{`ls 2>&1 >/dev/null x`, `cc  ++  +           `},
		{`if true; then echo "x $Y"; fi`, `kk cccc+ kkkk cccc sssvvs+ kk`},
		{`for f in *; do rm "$f"; done`, `kkk   kk  + kk cc svvs+ kkkk`},
		{`echo done`, `cccc     `},
		{`sudo -n systemctl status x # now`, `cccc oo ccccccccc          #####`},
		{`A=1 B="x y" run --a='b c'`, `vv  vvsssss ccc oooosssss`},
		{`echo $(date +%s) '$x' \$x`, `cccc vvcccc    v ssss    `},
		{"echo `id -u` x#y", "cccc vcc oov    "},
		{`echo "a $(ls "b c") d"`, `cccc sssvvcc sssssvsss`},
		{"cat <<'E' | wc\n$a\nE\nls", "ccc ++sss + cc ss s cc"},
		{`${X:-y}/bin/z -a`, `vvvvvvvcccccc oo`},
	} {
		got := ""
		for _, k := range scanShell([]rune(c[0])) {
			got += string(names[k])
		}
		if got != c[1] {
			t.Errorf("%s\n%s\n%s, want this", c[0], got, c[1])
		}
	}
}

func text(lines [][]Piece) string {
	var out []string
	for _, l := range lines {
		s := ""
		for _, p := range l {
			s += p.Text
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

// FuzzShell checks that the colours never swallow or change anything.
func FuzzShell(f *testing.F) {
	for _, s := range []string{"echo \"$(a `b` ${c", "a <<E\n\nE", "'", "\\", "$", "a\u202eb", "\"`\"`", "((", "a <<", "\"$(", "`$(`)", "x=\"$(y)\"z"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		s = strings.ToValidUTF8(s, "?")
		want := strings.ReplaceAll(hostlist.Visible(s), "\t", ConfigIndent)
		if got := text(Shell(s)); got != want {
			t.Fatalf("%q became %q", want, got)
		}
		for _, width := range []int{8, 40} {
			got := ""
			for _, l := range Code(s, width) {
				got += strings.TrimPrefix(strings.TrimPrefix(text([][]Piece{l}), hostlist.CodeMark), "  ┆ ")
			}
			if want := strings.ReplaceAll(want, "\n", ""); got != want {
				t.Fatalf("width %d: %q became %q", width, want, got)
			}
		}
	})
}

func TestCodeLines(t *testing.T) {
	got := text(Lines([]string{"+ disk: Free space", "  │ df -h /var/lib", "  │ x", "- gone", "  - │ a", "  + │ b"}, Dim, 14))
	if want := "+ disk: Free space\n  │ df -h /var\n  ┆ /lib\n  │ x\n- gone\n  - │ a\n  + │ b"; got != want {
		t.Errorf("%s", got)
	}
}
