package draw

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v3"
	"github.com/alecthomas/chroma/v3/lexers"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Files of all kinds, coloured as in an editor. As with commands, the colours only help to
// read: whatever they get wrong, every character is still there.

// Source is a text with the kind of each word. Only Line gives them a colour, so that it
// survives another color scheme.
type Source struct {
	Kind  string // the name of its language, or empty
	lines [][]chroma.Token
	ssh   bool
}

// tabStop is how wide a tab is at most.
const tabStop = 4

// sourceLines are the lines of a text as they can be shown.
func sourceLines(text string) []string {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	if text = strings.TrimSuffix(text, "\n"); text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.Contains(l, "\t") {
			l = expandTabs(l)
		}
		lines[i] = sshconfig.Clean(strings.ToValidUTF8(l, "\ufffd"))
	}
	return lines
}

func expandTabs(line string) string {
	var b strings.Builder
	at := 0
	for _, r := range line {
		if r == '\t' {
			n := tabStop - at%tabStop
			b.WriteString(strings.Repeat(" ", n))
			at += n
			continue
		}
		b.WriteRune(r)
		at++
	}
	return b.String()
}

// NewSource finds out what kind of file a text is, from its path and its first line.
func NewSource(file, text string) Source {
	lines := sourceLines(text)
	if isSSHConfig(file) {
		s := Source{Kind: "SSH", ssh: true}
		for _, l := range lines {
			s.lines = append(s.lines, []chroma.Token{{Value: l}})
		}
		return s
	}
	first := ""
	if len(lines) > 0 {
		first = lines[0]
	}
	if lexer := lexerFor(file, first); lexer != nil {
		if out, ok := tokens(lexer, lines); ok {
			return Source{Kind: strings.TrimSuffix(lexer.Config().Name, " configuration file"), lines: out}
		}
	}
	out := make([][]chroma.Token, len(lines))
	prose := slices.Contains([]string{".txt", ".log", ".csv", ".pem", ".crt", ".key", ".pub"}, strings.ToLower(path.Ext(plainName(file))))
	for i, l := range lines {
		if prose {
			out[i] = []chroma.Token{{Type: chroma.Text, Value: l}}
		} else {
			out[i] = settingTokens(l)
		}
	}
	return Source{lines: out}
}

// tokens returns nothing if the lexer fails or loses a part of the text.
func tokens(lexer chroma.Lexer, lines []string) (out [][]chroma.Token, ok bool) {
	defer func() {
		if recover() != nil { // that is how a lexer fails
			out, ok = nil, false
		}
	}()
	seq, err := lexer.Tokenise(strings.Join(lines, "\n")+"\n", chroma.WithEnsureLF(false))
	if err != nil {
		return nil, false
	}
	for line := range chroma.SplitTokensIntoLines(seq) {
		if len(out) == len(lines) { // some lexers add one
			break
		}
		var text strings.Builder
		for i := range line {
			line[i].Value = strings.TrimSuffix(line[i].Value, "\n")
			text.WriteString(line[i].Value)
		}
		if text.String() != lines[len(out)] {
			return nil, false
		}
		out = append(out, slices.Clone(line))
	}
	return out, len(out) == len(lines)
}

// plainName is the name without what packages and people add to old versions and templates.
func plainName(file string) string {
	name := strings.TrimRight(path.Base(file), "~")
	for _, end := range []string{".j2", ".bak", ".old", ".orig", ".save", ".dist", ".sample", ".example", ".rpmnew", ".rpmsave", ".dpkg-dist", ".dpkg-old", ".dpkg-new", ".ucf-dist"} {
		if cut := strings.TrimSuffix(name, end); cut != "" {
			name = cut
		}
	}
	return name
}

func isSSHConfig(file string) bool {
	dir, name := path.Base(path.Dir(file)), plainName(file)
	return name == "ssh_config" || name == "sshd_config" || dir == "ssh_config.d" || dir == "sshd_config.d" || dir == ".ssh" && name == "config"
}

var (
	interpreter = regexp.MustCompile(`^#!\s*(?:\S*/env\s+(?:-\S+\s+)*)?(?:\S*/)?([A-Za-z]+)`)
	section     = regexp.MustCompile(`^\s*\[[^\[\]]+\]\s*$`)
	setting     = regexp.MustCompile(`^(\s*(?:export\s+)?)([\w.\-/]+)(\s*=\s*)(.*)$`)
)

// lexerFor returns nil if nobody knows the kind of the file.
func lexerFor(file, first string) chroma.Lexer {
	name := plainName(file)
	if m := interpreter.FindStringSubmatch(first); m != nil {
		program := m[1]
		switch program {
		case "dash", "ash":
			program = "sh"
		case "node", "nodejs":
			program = "javascript"
		}
		if l := lexers.Get(program); l != nil {
			return l
		}
	}
	// The same name means something else in the folder of a program.
	for dir, kind := range map[string]string{"/nginx/": "nginx", "/apache2/": "apacheconf", "/httpd/": "apacheconf", "/systemd/": "systemd"} {
		if ext := path.Ext(name); strings.Contains(file, dir) && (ext == ".conf" || dir != "/systemd/" && (ext == "" || strings.Contains(file, "/sites-"))) {
			return lexers.Get(kind)
		}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".conf", ".cnf", ".cf", ".list", ".rules", ".log", ".txt", ".key", ".pub", ".pem", ".crt":
		if l := lexers.Match(name); l != nil && slices.Contains(l.Config().Filenames, name) { // such as nginx.conf
			return l
		}
		return nil
	case ".cfg":
		if strings.Contains(file, "haproxy") {
			return nil
		}
	case ".service", ".socket", ".timer", ".mount", ".target", ".path", ".network":
		return lexers.Get("systemd")
	}
	if name == ".profile" || name == "profile" || name == ".bash_aliases" {
		return lexers.Get("bash")
	}
	if l := lexers.Match(name); l != nil && l.Config().Priority >= 0 {
		return l
	}
	return nil
}

// settingTokens is for everything else: most files in /etc have comments with #, and many
// have names with values.
func settingTokens(line string) []chroma.Token {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return []chroma.Token{{Type: chroma.Comment, Value: line}}
	}
	if section.MatchString(line) {
		return []chroma.Token{{Type: chroma.Keyword, Value: line}}
	}
	if m := setting.FindStringSubmatch(line); m != nil {
		value := chroma.Text
		if constant.MatchString(m[4]) {
			value = chroma.LiteralNumber
		} else if strings.HasPrefix(m[4], `"`) || strings.HasPrefix(m[4], "'") {
			value = chroma.LiteralString
		}
		return []chroma.Token{{Type: chroma.Text, Value: m[1]}, {Type: chroma.NameTag, Value: m[2]}, {Type: chroma.Operator, Value: m[3]}, {Type: value, Value: m[4]}}
	}
	return []chroma.Token{{Type: chroma.Text, Value: line}}
}

func tokenLook(t chroma.TokenType) lipgloss.Style {
	switch {
	case t == chroma.KeywordConstant, t.InSubCategory(chroma.LiteralNumber), t == chroma.LiteralDate, t == chroma.CommentPreproc:
		return Base.Foreground(Palette[3])
	case t.InCategory(chroma.Comment):
		return Dim
	case t.InCategory(chroma.Keyword), t == chroma.OperatorWord:
		return keywordStyle()
	case t == chroma.NameTag, t == chroma.NameAttribute, t == chroma.NameProperty, t.InSubCategory(chroma.NameBuiltin):
		return Accent
	case t.InSubCategory(chroma.NameVariable), t == chroma.LiteralStringInterpol, t == chroma.LiteralStringEscape:
		return wildcardStyle()
	case t.InSubCategory(chroma.NameFunction), t == chroma.NameClass, t == chroma.NameDecorator, t == chroma.NameNamespace:
		return Strong
	case t.InSubCategory(chroma.LiteralString), t == chroma.GenericInserted:
		return Good
	case t == outputWarn:
		return Warn
	case t == chroma.GenericDeleted:
		return Bad
	case t == chroma.GenericHeading, t == chroma.GenericSubheading:
		return Heading
	}
	return Base
}

// Len is the number of lines.
func (s Source) Len() int { return len(s.lines) }

// Line returns a line with its colours, counted from 0.
func (s Source) Line(i int) []Piece {
	if i < 0 || i >= len(s.lines) {
		return nil
	}
	if s.ssh {
		return Config(s.lines[i][0].Value)
	}
	out := make([]Piece, 0, len(s.lines[i]))
	for _, t := range s.lines[i] {
		out = append(out, Piece{Text: t.Value, Style: tokenLook(t.Type)})
	}
	return out
}

// SourceDiff shows a change of a file, with the numbers of the lines before and after. It is
// empty if only the ends of lines differ.
func SourceDiff(file string, before, after []byte) [][]Piece {
	lines := edit.DataChange(file, before, true, after).Diff()
	if !slices.ContainsFunc(lines, func(l edit.DiffLine) bool { return l.Op == '+' || l.Op == '-' }) {
		return nil
	}
	old, now := NewSource(file, string(before)), NewSource(file, string(after))
	return diffRows(lines, func(l edit.DiffLine) []Piece {
		if l.Op == '-' {
			return old.Line(l.Old - 1)
		}
		return now.Line(l.New - 1)
	})
}

// IsText reports whether somebody can read a file.
func IsText(data []byte) bool {
	odd := 0
	for rest := data; len(rest) > 0; {
		r, n := utf8.DecodeRune(rest)
		if r == 0 {
			return false
		}
		if r == utf8.RuneError && n == 1 || r < ' ' && !strings.ContainsRune("\t\n\r\f\x1b", r) {
			odd++
		}
		rest = rest[n:]
	}
	return odd*10 <= len(data)
}
