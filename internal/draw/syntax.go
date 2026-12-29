package draw

import (
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Options and blocks of the SSH config, coloured as in an editor.

// ConfigIndent is what the options of a block begin with.
const ConfigIndent = "  "

var (
	constant = regexp.MustCompile(`(?i)^(yes|no|none|any|ask|auto|always|accept-new|off|confirm|(\d+[smhdw]?)+)$`)
	// token finds what ssh replaces or compares: %h, ${HOME}, * and ?.
	token = regexp.MustCompile(`%[A-Za-z%]|\$\{\w+\}|[*?]`)
	// criterion is a word of a Match line that is no value.
	criterion = regexp.MustCompile(`(?i)^!?(all|canonical|final|exec|localnetwork|host|originalhost|tagged|command|user|localuser|version|sessiontype)$`)
	word      = regexp.MustCompile(`(?:"[^"]*"|\S)+`)
)

func wildcardStyle() lipgloss.Style { return Base.Foreground(Palette[0]) }

func keywordStyle() lipgloss.Style { return Base.Foreground(Palette[1]) }

// part is some text that stays in one line, if there is room.
type part struct {
	pieces []Piece
	glued  bool // follows the one before without a space
}

// BlockTitle colours the line that starts a block.
func BlockTitle(b sshconfig.Block, width int) []string {
	return layParts(titleParts(b), width, ConfigIndent+ConfigIndent)
}

// Origin names an option and the block that it comes from.
func Origin(o sshconfig.Origin, width int) []string {
	key := part{pieces: []Piece{{Text: sshconfig.Clean(o.Key), Style: Accent}}}
	return layParts(append([]part{key}, titleParts(o.Block)...), width, ConfigIndent)
}

func titleParts(b sshconfig.Block) []part {
	keyword, rest, _ := strings.Cut(b.Title(), " ")
	parts := []part{{pieces: []Piece{{Text: keyword, Style: keywordStyle().Bold(true)}}}}
	for _, w := range word.FindAllString(sshconfig.Clean(rest), -1) {
		if b.Match && criterion.MatchString(w) {
			parts = append(parts, part{pieces: []Piece{{Text: w, Style: Accent}}})
			continue
		}
		parts = append(parts, valueParts(w, Strong)...)
	}
	return parts
}

// Option colours an option. Further lines of a long one are indented more.
func Option(o sshconfig.Option, width int) []string {
	parts := []part{{pieces: []Piece{{Text: ConfigIndent + sshconfig.Clean(o.Key), Style: Accent}}}}
	for _, w := range word.FindAllString(sshconfig.Clean(o.Value), -1) {
		parts = append(parts, valueParts(w, Base)...)
	}
	return layParts(parts, width, ConfigIndent+ConfigIndent)
}

// configLine splits a line of a config: indent, keyword, separator and the rest.
var configLine = regexp.MustCompile(`^(\s*)([^\s=]*)(\s*=\s*|\s*)(.*)$`)

// Config colours a line of a config file and keeps its spaces.
func Config(line string) []Piece {
	line = sshconfig.Clean(strings.ReplaceAll(line, "\t", ConfigIndent))
	f := configLine.FindStringSubmatch(line)
	if f == nil || strings.HasPrefix(f[2], "#") {
		return []Piece{{Text: line, Style: Dim}}
	}
	isMatch := strings.EqualFold(f[2], "match")
	key, plain := Accent, Base
	if isMatch || strings.EqualFold(f[2], "host") {
		key, plain = keywordStyle().Bold(true), Strong
	}
	out := []Piece{{Text: f[1]}, {Text: f[2], Style: key}, {Text: f[3], Style: Base}}
	at := 0
	for _, w := range word.FindAllStringIndex(f[4], -1) {
		out = append(out, Piece{Text: f[4][at:w[0]], Style: Base})
		at = w[1]
		text := f[4][w[0]:w[1]]
		if isMatch && criterion.MatchString(text) {
			out = append(out, Piece{Text: text, Style: Accent})
			continue
		}
		for _, p := range valueParts(text, plain) {
			out = append(out, p.pieces...)
		}
	}
	return out
}

// Preview shows what a plan writes, line by line. Only commands are wrapped at the width.
func Preview(p *edit.Plan, plain lipgloss.Style, width int) [][]Piece {
	if p.Preview == "" {
		return nil
	}
	lines := strings.Split(p.Preview, "\n")
	if !p.Syntax {
		return Lines(lines, plain, width)
	}
	out := make([][]Piece, 0, len(lines))
	for _, l := range lines {
		out = append(out, Config(l))
	}
	return out
}

func plainLine(text string, look lipgloss.Style) []Piece {
	return []Piece{{Text: sshconfig.Clean(strings.ReplaceAll(text, "\t", ConfigIndent)), Style: look}}
}

// valueParts colours one word. A list can go on in the next line after a comma.
func valueParts(w string, plain lipgloss.Style) []part {
	if strings.HasPrefix(w, `"`) || strings.HasPrefix(w, "~") || strings.Contains(w, "/") {
		return []part{{pieces: withTokens(w, Good)}}
	}
	var out []part
	for i, item := range strings.SplitAfter(w, ",") {
		item, comma := strings.CutSuffix(item, ",")
		var p []Piece
		// "!" excludes a name. "+", "-" and "^" change the defaults of ssh.
		if len(item) > 1 && (item[0] == '!' || i == 0 && strings.ContainsRune("+-^", rune(item[0]))) {
			p = append(p, Piece{Text: item[:1], Style: Bad})
			if item[0] != '!' {
				p[0].Style = keywordStyle()
			}
			item = item[1:]
		}
		look := plain
		if constant.MatchString(item) {
			look = Base.Foreground(Palette[3])
		}
		p = append(p, withTokens(item, look)...)
		if comma {
			p = append(p, Piece{Text: ",", Style: Dim})
		}
		if len(p) > 0 {
			out = append(out, part{pieces: p, glued: i > 0})
		}
	}
	return out
}

func withTokens(text string, look lipgloss.Style) []Piece {
	var out []Piece
	at := 0
	for _, m := range token.FindAllStringIndex(text, -1) {
		out = append(out, Piece{Text: text[at:m[0]], Style: look}, Piece{Text: text[m[0]:m[1]], Style: wildcardStyle()})
		at = m[1]
	}
	return append(out, Piece{Text: text[at:], Style: look})
}

// layParts breaks lines between the parts, and within one that is too long for a
// line of its own.
func layParts(parts []part, width int, indent string) []string {
	var out []string
	var now strings.Builder
	used, empty := 0, true
	next := func() {
		out = append(out, now.String())
		now.Reset()
		now.WriteString(indent)
		used, empty = len(indent), true
	}
	for _, p := range parts {
		space, need := 1, Width(p.pieces)
		if p.glued || empty {
			space = 0
		}
		if !empty && used+space+need > width {
			next()
			space = 0
		}
		now.WriteString(strings.Repeat(" ", space))
		used, empty = used+space, false
		for _, c := range p.pieces {
			for rest := c.Text; rest != ""; {
				fits := ansi.Truncate(rest, max(1, width-used), "")
				if used >= width || fits == "" {
					next()
					fits = ansi.Truncate(rest, max(1, width-used), "")
				}
				if fits == "" { // not even one character has room
					break
				}
				now.WriteString(c.Style.Render(fits))
				used, empty = used+ansi.StringWidth(fits), false
				rest = rest[len(fits):]
			}
		}
	}
	return append(out, now.String())
}
