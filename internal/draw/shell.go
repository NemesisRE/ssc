package draw

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/hostlist"
)

// Commands for the shell of a host, coloured as in an editor. The colours only help to
// read: whatever they get wrong, every character is still there, also those that nobody
// could see otherwise.

type shellKind int

const (
	shellPlain shellKind = iota
	shellCommand
	shellKeyword
	shellOption
	shellString
	shellVariable
	shellOperator
	shellComment
)

func (k shellKind) look() lipgloss.Style {
	switch k {
	case shellCommand:
		return Strong
	case shellKeyword:
		return keywordStyle().Bold(true)
	case shellOption:
		return Accent
	case shellString:
		return Good
	case shellVariable:
		return wildcardStyle()
	case shellOperator:
		return Base.Foreground(Palette[3])
	case shellComment:
		return Dim
	}
	return Base
}

var (
	// After these, another command follows.
	shellOpeners = []string{"if", "then", "elif", "else", "while", "until", "do", "!", "{", "time"}
	shellClosers = []string{"fi", "done", "esac", "}", "for", "case", "select", "function", "in"}
	// These start the command that follows them.
	shellPrefixes = []string{"sudo", "doas", "env", "exec", "nohup", "nice", "command", "xargs"}
)

// shellScan finds out what every character of a command is.
type shellScan struct {
	text  []rune
	kinds []shellKind
	at    int
	// start is set where the name of a command can stand.
	start bool
	// header is set between for, case or select and what belongs to it.
	header bool
	// ends are the characters that lead out of $( ), ` ` and " ".
	ends    []rune
	heredoc []heredoc
}

type heredoc struct {
	end  string
	tabs bool // <<- ignores tabs before the end
}

func scanShell(text []rune) []shellKind {
	s := shellScan{text: text, kinds: make([]shellKind, len(text)), start: true}
	for s.at < len(s.text) {
		s.next()
	}
	return s.kinds
}

func (s *shellScan) peek(n int) rune {
	if at := s.at + n; at < len(s.text) {
		return s.text[at]
	}
	return 0
}

// take gives the next n characters a kind.
func (s *shellScan) take(n int, k shellKind) {
	for end := min(len(s.text), s.at+n); s.at < end; s.at++ {
		s.kinds[s.at] = k
	}
}

// inside returns what ends the innermost one, or -1.
func (s *shellScan) inside() rune {
	if len(s.ends) == 0 {
		return -1
	}
	return s.ends[len(s.ends)-1]
}

func (s *shellScan) leave() { s.ends = s.ends[:len(s.ends)-1] }

func (s *shellScan) next() {
	r := s.text[s.at]
	if s.inside() == '"' {
		s.quoted(r)
		return
	}
	switch {
	case r == '\n':
		s.take(1, shellPlain)
		s.start, s.header = true, false
		s.documents()
	case unicode.IsSpace(r):
		s.take(1, shellPlain)
	case r == s.inside(): // ) or `
		s.leave()
		s.take(1, shellVariable)
		s.start = false
	case r == '#' && s.wordStart():
		for s.at < len(s.text) && s.text[s.at] != '\n' {
			s.take(1, shellComment)
		}
	case strings.ContainsRune("|&;()<>", r):
		s.operator(r)
	default:
		s.word()
	}
}

func (s *shellScan) wordStart() bool {
	return s.at == 0 || unicode.IsSpace(s.text[s.at-1]) || strings.ContainsRune("|&;()`", s.text[s.at-1])
}

func (s *shellScan) operator(r rune) {
	if r == '<' && s.peek(1) == '<' && s.peek(2) != '<' {
		s.take(2, shellOperator)
		d := heredoc{tabs: s.peek(0) == '-'}
		if d.tabs {
			s.take(1, shellOperator)
		}
		for s.peek(0) == ' ' || s.peek(0) == '\t' {
			s.take(1, shellPlain)
		}
		from := s.at
		for s.at < len(s.text) && !unicode.IsSpace(s.text[s.at]) && !strings.ContainsRune("|&;()<>", s.text[s.at]) {
			s.take(1, shellString)
		}
		if d.end = strings.NewReplacer(`"`, "", "'", "", `\`, "").Replace(string(s.text[from:s.at])); d.end != "" {
			s.heredoc = append(s.heredoc, d)
		}
		return
	}
	s.take(1, shellOperator)
	switch {
	case strings.ContainsRune("|;(", r):
		s.start, s.header = true, false
	case r == '&' && s.peek(0) != '>' && (s.at < 2 || !strings.ContainsRune("<>", s.text[s.at-2])): // not in 2>&1
		s.start = true
	case r == ')': // after a pattern of case, or a subshell
		s.start = true
	}
}

// documents takes the lines of the here-documents that begin here.
func (s *shellScan) documents() {
	for _, d := range s.heredoc {
		for s.at < len(s.text) {
			from := s.at
			for s.at < len(s.text) && s.text[s.at] != '\n' {
				s.take(1, shellString)
			}
			line := string(s.text[from:s.at])
			s.take(1, shellPlain)
			if d.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line == d.end {
				break
			}
		}
	}
	s.heredoc = nil
}

// quoted is one step within double quotes.
func (s *shellScan) quoted(r rune) {
	switch r {
	case '"':
		s.leave()
		s.take(1, shellString)
	case '\\':
		s.take(2, shellString)
	case '$', '`':
		s.variable(shellString)
	default:
		s.take(1, shellString)
	}
}

// variable takes what the shell replaces. plain is for a character that is only itself.
func (s *shellScan) variable(plain shellKind) {
	next := s.peek(1)
	switch {
	case s.text[s.at] == '`' && s.inside() != '`':
		s.take(1, shellVariable)
		s.ends, s.start = append(s.ends, '`'), true
	case s.text[s.at] == '`':
		s.take(1, plain)
	case next == '(':
		s.take(2, shellVariable)
		s.ends, s.start = append(s.ends, ')'), true
	case next == '{':
		for s.at < len(s.text) && s.text[s.at] != '}' && s.text[s.at] != '\n' {
			s.take(1, shellVariable)
		}
		if s.peek(0) == '}' {
			s.take(1, shellVariable)
		}
	case next == '_' || unicode.IsLetter(next):
		s.take(1, shellVariable)
		for r := s.peek(0); r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r); r = s.peek(0) {
			s.take(1, shellVariable)
		}
	case unicode.IsDigit(next) || next != 0 && strings.ContainsRune("?!$#@*-", next):
		s.take(2, shellVariable)
	default:
		s.take(1, plain)
	}
}

// word takes everything up to the next space or operator.
func (s *shellScan) word() {
	end := s.at
	for end < len(s.text) && !unicode.IsSpace(s.text[end]) && !strings.ContainsRune("|&;()<>\"'`$\\", s.text[end]) {
		end++
	}
	// The whole word, if nothing in it has to be replaced or is quoted.
	whole := ""
	if end == len(s.text) || !strings.ContainsRune("\"'`$\\", s.text[end]) {
		whole = string(s.text[s.at:end])
	}
	look, start, assigns := shellPlain, s.start, assignment(s.text[s.at:end])
	switch {
	case start && slices.Contains(shellOpeners, whole):
		look = shellKeyword
	case (start || s.header && whole == "in") && slices.Contains(shellClosers, whole):
		look, s.start = shellKeyword, false
		s.header = whole == "for" || whole == "case" || whole == "select"
	case s.text[s.at] == '-':
		look = shellOption
	case start && assigns > 0:
		s.take(assigns, shellVariable)
	case start:
		look, s.start = shellCommand, slices.Contains(shellPrefixes, whole)
	}
	// Quotes and variables can be in the middle of a word.
	for s.at < len(s.text) {
		switch r := s.text[s.at]; {
		case unicode.IsSpace(r), strings.ContainsRune("|&;()<>", r), r == s.inside():
			return
		case r == '\\':
			s.take(2, look)
		case r == '\'':
			s.take(1, shellString)
			for s.at < len(s.text) && s.text[s.at] != '\'' {
				s.take(1, shellString)
			}
			s.take(1, shellString)
		case r == '"':
			depth := len(s.ends)
			s.ends = append(s.ends, '"')
			s.take(1, shellString)
			for s.at < len(s.text) && len(s.ends) > depth {
				s.next()
			}
			s.start = start && assigns > 0 // still before the command
		case r == '$', r == '`':
			depth := len(s.ends)
			s.variable(look)
			for s.at < len(s.text) && len(s.ends) > depth {
				s.next()
			}
			s.start = start && assigns > 0
		default:
			s.take(1, look)
		}
	}
}

// assignment returns the length of NAME= at the start of a word, or 0.
func assignment(word []rune) int {
	for i, r := range word {
		switch {
		case r == '=' && i > 0:
			return i + 1
		case r == '_' || unicode.IsLetter(r) || i > 0 && unicode.IsDigit(r):
		default:
			return 0
		}
	}
	return 0
}

// ShellRunes returns every character of a command as it can be shown, in one line. So a
// text field knows which piece the cursor is on.
func ShellRunes(command []rune) []Piece {
	out := make([]Piece, len(command))
	for i, k := range scanShell(command) {
		switch r := command[i]; {
		case r == '\n':
			out[i] = Piece{Text: "↵", Style: Bad}
		case r == '\t':
			out[i] = Piece{Text: ConfigIndent, Style: k.look()}
		case hostlist.Hidden(r):
			out[i] = Piece{Text: fmt.Sprintf("<U+%04X>", r), Style: Bad}
		default:
			out[i] = Piece{Text: string(r), Style: k.look()}
		}
	}
	return out
}

// Shell colours a command, line by line.
func Shell(command string) [][]Piece {
	text := []rune(command)
	all, kinds := ShellRunes(text), scanShell(text)
	out := [][]Piece{nil}
	for i, p := range all {
		last := len(out) - 1
		if text[i] == '\n' {
			out = append(out, nil)
			continue
		}
		if n := len(out[last]); n > 0 && kinds[i] == kinds[i-1] && !hostlist.Hidden(text[i]) && !hostlist.Hidden(text[i-1]) {
			out[last][n-1].Text += p.Text
			continue
		}
		out[last] = append(out[last], p)
	}
	return out
}

// Wrap breaks a line wherever it reaches the width. Nothing gets lost.
func Wrap(pieces []Piece, width int) [][]Piece {
	out, used := [][]Piece{nil}, 0
	for _, p := range pieces {
		for rest := p.Text; rest != ""; {
			fits := ansi.Truncate(rest, max(0, width-used), "")
			if fits == "" {
				if used == 0 { // a wide letter in a tiny window
					fits = rest
				} else {
					out, used = append(out, nil), 0
					continue
				}
			}
			p.Text = fits
			out[len(out)-1] = append(out[len(out)-1], p)
			used, rest = used+ansi.StringWidth(fits), rest[len(fits):]
		}
	}
	return out
}

// Code shows a command behind a line at the left, which is open where a long line goes on.
func Code(command string, width int) [][]Piece {
	return code(hostlist.CodeMark, command, width)
}

func code(mark, command string, width int) [][]Piece {
	var out [][]Piece
	for _, l := range Shell(command) {
		out = append(out, codeLine(mark, l, Line, width)...)
	}
	return out
}

func codeLine(mark string, l []Piece, look lipgloss.Style, width int) [][]Piece {
	goesOn := strings.Replace(mark, "│", "┆", 1)
	var out [][]Piece
	for i, part := range Wrap(l, width-ansi.StringWidth(mark)) {
		before := mark
		if i > 0 {
			before = goesOn
		}
		out = append(out, append([]Piece{{Text: before, Style: look}}, part...))
	}
	return out
}

// Lines shows lines of a change in a list. Commands of snippets in there are coloured and
// always complete.
func Lines(lines []string, plain lipgloss.Style, width int) [][]Piece {
	var out [][]Piece
	for i := 0; i < len(lines); i++ {
		mark, command := hostlist.Code(lines[i])
		if mark == "" {
			// The title of a snippet is no change by itself, its command comes below.
			title := false
			if i+1 < len(lines) {
				next, _ := hostlist.Code(lines[i+1])
				title = next != ""
			}
			out = append(out, changeLine(lines[i], plain, title)...)
			continue
		}
		block := func(mark, command string) string {
			for i+1 < len(lines) {
				next, more := hostlist.Code(lines[i+1])
				if next != mark {
					break
				}
				command += "\n" + more
				i++
			}
			return command
		}
		command = block(mark, command)
		if mark == hostlist.OldMark && i+1 < len(lines) {
			if next, now := hostlist.Code(lines[i+1]); next == hostlist.NewMark {
				i++
				out = append(out, codeDiff(command, block(next, now), width)...)
				continue
			}
		}
		if mark == hostlist.NewMark {
			out = append(out, codeDiff("", command, width)...)
			continue
		}
		out = append(out, code(mark, command, width)...)
	}
	return out
}
