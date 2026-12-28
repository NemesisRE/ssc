package tui

import (
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Options and blocks of the SSH config, coloured as in an editor.

const configIndent = "  "

var (
	constant = regexp.MustCompile(`(?i)^(yes|no|none|any|ask|auto|always|accept-new|off|confirm|(\d+[smhdw]?)+)$`)
	// token finds what ssh replaces or compares: %h, ${HOME}, * and ?.
	token = regexp.MustCompile(`%[A-Za-z%]|\$\{\w+\}|[*?]`)
	// criterion is a word of a Match line that is no value.
	criterion = regexp.MustCompile(`(?i)^!?(all|canonical|final|exec|localnetwork|host|originalhost|tagged|command|user|localuser|version|sessiontype)$`)
	word      = regexp.MustCompile(`(?:"[^"]*"|\S)+`)
)

func wildcardStyle() lipgloss.Style { return base.Foreground(palette[0]) }
func keywordStyle() lipgloss.Style  { return base.Foreground(palette[1]) }

// part is some text that stays in one line, if there is room.
type part struct {
	pieces []piece
	glued  bool // follows the one before without a space
}

// renderBlockTitle colours the line that starts a block.
func renderBlockTitle(b sshconfig.Block, width int) []string {
	return layParts(titleParts(b), width, configIndent+configIndent)
}

// renderOrigin names an option and the block that it comes from.
func renderOrigin(o sshconfig.Origin, width int) []string {
	key := part{pieces: []piece{{text: sshconfig.Clean(o.Key), style: accent}}}
	return layParts(append([]part{key}, titleParts(o.Block)...), width, configIndent)
}

func titleParts(b sshconfig.Block) []part {
	keyword, rest, _ := strings.Cut(b.Title(), " ")
	parts := []part{{pieces: []piece{{text: keyword, style: keywordStyle().Bold(true)}}}}
	for _, w := range word.FindAllString(sshconfig.Clean(rest), -1) {
		if b.Match && criterion.MatchString(w) {
			parts = append(parts, part{pieces: []piece{{text: w, style: accent}}})
			continue
		}
		parts = append(parts, valueParts(w, strong)...)
	}
	return parts
}

// renderOption colours an option. Further lines of a long one are indented more.
func renderOption(o sshconfig.Option, width int) []string {
	parts := []part{{pieces: []piece{{text: configIndent + sshconfig.Clean(o.Key), style: accent}}}}
	for _, w := range word.FindAllString(sshconfig.Clean(o.Value), -1) {
		parts = append(parts, valueParts(w, base)...)
	}
	return layParts(parts, width, configIndent+configIndent)
}

// configLine splits a line of a config: indent, keyword, separator and the rest.
var configLine = regexp.MustCompile(`^(\s*)([^\s=]*)(\s*=\s*|\s*)(.*)$`)

// configPieces colours a line of a config file and keeps its spaces.
func configPieces(line string) []piece {
	line = sshconfig.Clean(strings.ReplaceAll(line, "\t", configIndent))
	f := configLine.FindStringSubmatch(line)
	if f == nil || strings.HasPrefix(f[2], "#") {
		return []piece{{text: line, style: dim}}
	}
	isMatch := strings.EqualFold(f[2], "match")
	key, plain := accent, base
	if isMatch || strings.EqualFold(f[2], "host") {
		key, plain = keywordStyle().Bold(true), strong
	}
	out := []piece{{text: f[1]}, {text: f[2], style: key}, {text: f[3], style: base}}
	at := 0
	for _, w := range word.FindAllStringIndex(f[4], -1) {
		out = append(out, piece{text: f[4][at:w[0]], style: base})
		at = w[1]
		text := f[4][w[0]:w[1]]
		if isMatch && criterion.MatchString(text) {
			out = append(out, piece{text: text, style: accent})
			continue
		}
		for _, p := range valueParts(text, plain) {
			out = append(out, p.pieces...)
		}
	}
	return out
}

// previewPieces shows what a plan writes, line by line.
func previewPieces(p *edit.Plan, plain lipgloss.Style) [][]piece {
	if p.Preview == "" {
		return nil
	}
	var out [][]piece
	for l := range strings.SplitSeq(p.Preview, "\n") {
		if p.Syntax {
			out = append(out, configPieces(l))
		} else {
			out = append(out, []piece{{text: sshconfig.Clean(strings.ReplaceAll(l, "\t", configIndent)), style: plain}})
		}
	}
	return out
}

// valueParts colours one word. A list can go on in the next line after a comma.
func valueParts(w string, plain lipgloss.Style) []part {
	if strings.HasPrefix(w, `"`) || strings.HasPrefix(w, "~") || strings.Contains(w, "/") {
		return []part{{pieces: withTokens(w, good)}}
	}
	var out []part
	for i, item := range strings.SplitAfter(w, ",") {
		item, comma := strings.CutSuffix(item, ",")
		var p []piece
		// "!" excludes a name. "+", "-" and "^" change the defaults of ssh.
		if len(item) > 1 && (item[0] == '!' || i == 0 && strings.ContainsRune("+-^", rune(item[0]))) {
			p = append(p, piece{text: item[:1], style: bad})
			if item[0] != '!' {
				p[0].style = keywordStyle()
			}
			item = item[1:]
		}
		look := plain
		if constant.MatchString(item) {
			look = base.Foreground(palette[3])
		}
		p = append(p, withTokens(item, look)...)
		if comma {
			p = append(p, piece{text: ",", style: dim})
		}
		if len(p) > 0 {
			out = append(out, part{pieces: p, glued: i > 0})
		}
	}
	return out
}

func withTokens(text string, look lipgloss.Style) []piece {
	var out []piece
	at := 0
	for _, m := range token.FindAllStringIndex(text, -1) {
		out = append(out, piece{text: text[at:m[0]], style: look}, piece{text: text[m[0]:m[1]], style: wildcardStyle()})
		at = m[1]
	}
	return append(out, piece{text: text[at:], style: look})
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
		space, need := 1, piecesWidth(p.pieces)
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
			for rest := c.text; rest != ""; {
				fits := ansi.Truncate(rest, max(1, width-used), "")
				if used >= width || fits == "" {
					next()
					fits = ansi.Truncate(rest, max(1, width-used), "")
				}
				if fits == "" { // not even one character has room
					break
				}
				now.WriteString(c.style.Render(fits))
				used, empty = used+ansi.StringWidth(fits), false
				rest = rest[len(fits):]
			}
		}
	}
	return append(out, now.String())
}
