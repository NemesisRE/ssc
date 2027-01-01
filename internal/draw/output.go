package draw

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v3"
	"github.com/alecthomas/chroma/v3/lexers"
)

// What commands write, in colours. Nobody says what kind of text that is, so ssc only takes
// one of the known kinds if it is sure, and otherwise looks for what most outputs have.

// outputWarn is a kind of its own, because no language has one that fits.
const outputWarn = chroma.GenericTraceback

var (
	outputKey    = regexp.MustCompile(`^(\s*(?:- )?)([A-Za-z_][\w .()/-]{0,39}?)(\s*:)(?:\s|$)`)
	outputAssign = regexp.MustCompile(`^([A-Za-z_][\w.-]*)(=)(.*)$`)
	outputNumber = regexp.MustCompile(`^[+-]?\d+(?:[.,]\d+)*(?:%|[kKMGTP]i?[Bb]?|[Bb]|ms|us|s|min|h|d)?$`)
	outputTime   = regexp.MustCompile(`^(?:\d{4}-\d\d-\d\d(?:T\d\d:\d\d\S*)?|\d\d:\d\d(?::\d\d(?:[.,]\d+)?)?)$`)
	outputIP     = regexp.MustCompile(`^(?:\d{1,3}(?:\.\d{1,3}){3}|\[?[0-9a-fA-F]{0,4}(?::[0-9a-fA-F]{0,4}){2,7}\]?)(?:/\d+)?(?::(?:\d+|\*))?$`)
	outputParts  = regexp.MustCompile(`"[^"]*"|\s+|[^\s"]+|"`)
)

// outputWords say how something went, in lower case.
var outputWords = func() map[string]chroma.TokenType {
	out := map[string]chroma.TokenType{}
	for kind, words := range map[chroma.TokenType]string{
		chroma.LiteralString:  "ok okay success successful successfully succeeded active running enabled up online healthy passed",
		chroma.GenericDeleted: "err error errors fail failed failure failures fatal critical crit panic denied refused unreachable down offline unhealthy invalid corrupt dead crashed",
		outputWarn:            "warn warning warnings inactive disabled degraded deprecated stopped masked pending timeout missing",
	} {
		for w := range strings.FieldsSeq(words) {
			out[w] = kind
		}
	}
	return out
}()

// NewOutput finds out what kind of text a command has written.
func NewOutput(text string) Source {
	lines := sourceLines(text)
	if kind := outputKind(text, lines); kind != "" {
		if out, ok := tokens(lexers.Get(kind), lines); ok {
			return Source{Kind: kind, lines: out}
		}
	}
	s := Source{lines: make([][]chroma.Token, len(lines))}
	for i, l := range lines {
		if i == 0 && len(lines) > 1 && isHeader(l, lines[1]) {
			s.lines[i] = []chroma.Token{{Type: chroma.GenericHeading, Value: l}}
			continue
		}
		s.lines[i] = outputTokens(l)
	}
	return s
}

func outputKind(text string, lines []string) string {
	at := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) != "" })
	if at < 0 {
		return ""
	}
	first := strings.TrimSpace(lines[at])
	switch {
	case strings.HasPrefix(first, "{"), strings.HasPrefix(first, "["):
		// Either all of it, or an object in each line, as some logs have it.
		if json.Valid([]byte(text)) || first[0] == '{' && json.Valid([]byte(first)) {
			return "JSON"
		}
	case strings.HasPrefix(first, "<?xml"):
		return "XML"
	case strings.HasPrefix(first, "diff --git "), strings.HasPrefix(first, "--- ") && at+1 < len(lines) && strings.HasPrefix(lines[at+1], "+++ "):
		return "Diff"
	}
	return ""
}

// isHeader reports whether a line names the columns of a table, as in the output of df.
func isHeader(line, next string) bool {
	return len(strings.Fields(line)) > 2 && strings.Contains(strings.TrimSpace(line), "  ") &&
		!strings.ContainsAny(line, "0123456789:=/") && (line == strings.ToUpper(line) || strings.ContainsAny(next, "0123456789"))
}

func outputTokens(line string) []chroma.Token {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[… ") { // what ssc has left out
		return []chroma.Token{{Type: chroma.Comment, Value: line}}
	}
	var out []chroma.Token
	add := func(kind chroma.TokenType, text string) {
		if text != "" {
			out = append(out, chroma.Token{Type: kind, Value: text})
		}
	}
	if m := outputKey.FindStringSubmatch(line); m != nil && !saysTrouble(m[2]) {
		add(chroma.Text, m[1])
		add(chroma.NameTag, m[2])
		add(chroma.Text, m[3])
		line = line[len(m[1])+len(m[2])+len(m[3]):]
	}
	parts := outputParts.FindAllString(line, -1)
	// near returns the word before or after a part, without what stands around it.
	near := func(i, step int) string {
		for i += step; i >= 0 && i < len(parts); i += step {
			if strings.TrimSpace(parts[i]) != "" {
				return strings.ToLower(strings.Trim(parts[i], outputMarks))
			}
		}
		return ""
	}
	for i, p := range parts {
		word := strings.Trim(p, outputMarks)
		if strings.HasPrefix(p, `"`) || word == "" {
			kind := chroma.Text
			if len(p) > 1 && p[0] == '"' {
				kind = chroma.LiteralString
			}
			add(kind, p)
			continue
		}
		start := strings.Index(p, word)
		add(chroma.Text, p[:start])
		if m := outputAssign.FindStringSubmatch(word); m != nil {
			add(chroma.NameTag, m[1])
			add(chroma.Operator, m[2])
			add(wordKind(m[3], "", ""), m[3])
		} else {
			add(wordKind(word, near(i, -1), near(i, 1)), word)
		}
		add(chroma.Text, p[start+len(word):])
	}
	return out
}

// outputMarks can stand around a word without being a part of it.
const outputMarks = "()<>{},;:.!'`|*●○×✓✗"

// saysTrouble reports whether something before a colon matters more than its value.
func saysTrouble(text string) bool {
	return slices.ContainsFunc(strings.Fields(strings.ToLower(text)), func(w string) bool {
		return outputWords[w] == chroma.GenericDeleted || outputWords[w] == outputWarn
	})
}

func wordKind(word, before, after string) chroma.TokenType {
	if kind, known := outputWords[strings.ToLower(word)]; known {
		switch {
		case before == "0", before == "no", before == "without", after == "0": // "0 errors" is no error
			return chroma.Text
		case before == "not" && kind == chroma.LiteralString:
			return outputWarn
		}
		return kind
	}
	switch {
	case outputTime.MatchString(word):
		return chroma.Comment
	case outputIP.MatchString(word), outputNumber.MatchString(word):
		return chroma.LiteralNumber
	case strings.HasPrefix(word, "/"), strings.HasPrefix(word, "~/"):
		return chroma.NameVariable
	case strings.HasPrefix(word, "http://"), strings.HasPrefix(word, "https://"):
		return chroma.LiteralString
	}
	return chroma.Text
}
