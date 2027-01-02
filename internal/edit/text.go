package edit

import (
	"regexp"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// text is a config file as lines. Everything that is not edited stays as it is.
type text struct {
	lines []string
	crlf  bool
}

func parseText(data []byte) *text {
	s := string(data)
	// With both kinds of line ends in a file, each line keeps its own.
	windows := strings.Count(s, "\r\n")
	t := &text{crlf: windows > 0 && windows == strings.Count(s, "\n")}
	if t.crlf {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	s = strings.TrimSuffix(s, "\n")
	if s != "" {
		t.lines = strings.Split(s, "\n")
	}
	return t
}

func (t *text) bytes() []byte {
	if len(t.lines) == 0 {
		return nil
	}
	end := "\n"
	if t.crlf {
		end = "\r\n"
	}
	return []byte(strings.Join(t.lines, end) + end)
}

// span is a block in a text: the header and its lines up to end, exclusive.
type span struct{ start, end int }

func isHeader(line string) bool {
	key, _ := sshconfig.SplitLine(line)
	return strings.EqualFold(key, "host") || strings.EqualFold(key, "match")
}

// block finds the block whose header is in a line, counted from 1, and checks
// that it still has the expected patterns.
func (t *text) block(line int, patterns []string) (span, error) {
	start := line - 1
	if start < 0 || start >= len(t.lines) || !isHeader(t.lines[start]) {
		return span{}, ErrChanged
	}
	if _, args := sshconfig.SplitLine(t.lines[start]); !slices.Equal(args, patterns) {
		return span{}, ErrChanged
	}
	return span{start, t.end(start)}, nil
}

// end finds the end of a block. Empty lines and comments in front of the next
// block belong to that one, unless the comment is indented.
func (t *text) end(start int) int {
	end := start + 1
	for end < len(t.lines) && !isHeader(t.lines[end]) {
		end++
	}
	last := end == len(t.lines)
	for end > start+1 {
		l := t.lines[end-1]
		if strings.TrimSpace(l) != "" && (last || !strings.HasPrefix(l, "#")) {
			break
		}
		end--
	}
	return end
}

func (t *text) delete(from, to int) { t.lines = slices.Delete(t.lines, from, to) }

// deleteBlock removes a block and one empty line, so that no gap remains.
func (t *text) deleteBlock(s span) {
	if s.end < len(t.lines) && strings.TrimSpace(t.lines[s.end]) == "" {
		s.end++
	} else if s.start > 0 && s.end == len(t.lines) && strings.TrimSpace(t.lines[s.start-1]) == "" {
		s.start--
	}
	t.delete(s.start, s.end)
}

func (t *text) append(block string) {
	if len(t.lines) > 0 && strings.TrimSpace(t.lines[len(t.lines)-1]) != "" {
		t.lines = append(t.lines, "")
	}
	t.lines = append(t.lines, strings.Split(strings.TrimSuffix(block, "\n"), "\n")...)
}

var headerStart = regexp.MustCompile(`^\s*\S+?(\s*=\s*|\s+)`)

// setPatterns replaces the words of a header. A comment behind them stays.
func (t *text) setPatterns(at int, patterns []string) {
	words := make([]string, len(patterns))
	for i, p := range patterns {
		words[i] = quote(p)
	}
	t.lines[at] = headerStart.FindString(t.lines[at]) + strings.Join(words, " ") + sshconfig.Comment(t.lines[at])
}

func (t *text) indent(s span) string {
	for _, l := range t.lines[s.start+1 : s.end] {
		if trimmed := strings.TrimLeft(l, " \t"); trimmed != "" && trimmed[0] != '#' {
			return l[:len(l)-len(trimmed)]
		}
	}
	return "  "
}

// set changes an option, adds it, or removes it if value is empty. It returns
// the block's new extent. ssh uses only the first value of an option, so the others go with
// it. But it tries every IdentityFile, so the further ones stay.
func (t *text) set(s span, key, value string) span {
	written := quote(value)
	if strings.EqualFold(key, "AddKeysToAgent") {
		written = value // it can have two words: confirm 1h
	}
	found := false
	for i := s.start + 1; i < s.end; i++ {
		k, args := sshconfig.SplitLine(t.lines[i])
		if !strings.EqualFold(k, key) {
			continue
		}
		switch {
		case value == "":
			t.delete(i, i+1)
			i--
			s.end--
		case !found && strings.Join(args, " ") != value:
			t.replace(i, k+" "+written)
		}
		found = true
		if strings.EqualFold(key, "IdentityFile") {
			break
		}
	}
	if found || value == "" {
		return s
	}
	return t.add(s, key+" "+written)
}

// drop removes an option, however often it is there.
func (t *text) drop(s span, key string) {
	for i := s.end - 1; i > s.start; i-- {
		if k, _ := sshconfig.SplitLine(t.lines[i]); strings.EqualFold(k, key) {
			t.delete(i, i+1)
		}
	}
}

func (t *text) add(s span, option string) span {
	at := s.end
	if key, _ := sshconfig.SplitLine(option); strings.EqualFold(key, "IgnoreUnknown") {
		at = s.start + 1 // ssh has to know what to ignore before it comes
	}
	t.lines = slices.Insert(t.lines, at, t.indent(s)+option)
	s.end++
	return s
}

func (t *text) remove(s span, option string) span {
	if at := t.find(s, option); at >= 0 {
		t.delete(at, at+1)
		s.end--
	}
	return s
}

// others lists the options of a block that have no field of their own, without comments. An option
// with a semicolon cannot be shown in one line with others and is left alone. The field for
// the key file shows the first one, further ones are listed.
func (t *text) others(s span, fields []string) []string {
	var out []string
	keyFile := false
	for _, l := range t.lines[s.start+1 : s.end] {
		l = withoutComment(l)
		key, _ := sshconfig.SplitLine(l)
		own := containsFold(fields, key)
		if strings.EqualFold(key, "IdentityFile") {
			own, keyFile = !keyFile, true
		}
		if key != "" && !own && !strings.EqualFold(key, "include") && !strings.Contains(l, ";") {
			out = append(out, l)
		}
	}
	return out
}

func quote(value string) string {
	if strings.ContainsAny(value, " \t") {
		return `"` + value + `"`
	}
	return value
}

func (t *text) show(s span) string { return strings.Join(t.lines[s.start:s.end], "\n") }

// replace changes the option in a line. A comment behind it stays.
func (t *text) replace(at int, option string) {
	l := t.lines[at]
	if sshconfig.Comment(option) == "" {
		option += sshconfig.Comment(l)
	}
	t.lines[at] = l[:len(l)-len(strings.TrimLeft(l, " \t"))] + option
}

// find returns the last line with an option of a block, or -1.
func (t *text) find(s span, option string) int {
	for i := s.end - 1; i > s.start; i-- {
		if withoutComment(t.lines[i]) == option {
			return i
		}
	}
	return -1
}

func withoutComment(line string) string {
	line = strings.TrimSpace(line)
	return strings.TrimSuffix(line, sshconfig.Comment(line))
}
