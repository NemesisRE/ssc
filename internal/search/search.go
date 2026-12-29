// Package search finds rows by what somebody types.
package search

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Query is what somebody types to find rows. All words have to be in a row:
//
//	web prod        as they are, in the name or the address
//	k8s*worker      * stands for any text within a column and ? for one character
//	/web[12]\.      a regular expression, also with spaces
//	tag=prod        only in this column, also with the others: host=web*, host=/^web
type Query struct {
	terms []term
	Wrong bool // an expression that is not valid, maybe because it is not complete yet
}

type term struct {
	field string // empty for any column
	text  string // in lower case, for plain words
	expr  *regexp.Regexp
}

// Row is what a search looks at in a row, with one line for each column or name.
type Row struct {
	Text   string
	Fields map[string]string
	// Hash is random and contains any short word at some point. So only a longer word
	// finds it.
	Hash string
}

const minHash = 6

// New reads a query. fields are the names that may stand before a "=". Anything else
// with a "=" is a plain word.
func New(query string, fields []string) Query {
	var s Query
	add := func(field, word string, expression bool) {
		t := term{field: field, text: strings.ToLower(word)}
		var err error
		if text, ok := strings.CutPrefix(word, "/"); ok && expression {
			t.expr, err = regexp.Compile("(?i)" + text)
		} else if strings.ContainsAny(word, "*?") {
			t.expr = regexp.MustCompile("(?i)" + strings.NewReplacer(`\*`, `[^\n]*`, `\?`, `[^\n]`).Replace(regexp.QuoteMeta(word)))
		}
		s.terms, s.Wrong = append(s.terms, t), s.Wrong || err != nil
	}
	if strings.HasPrefix(query, "/") {
		add("", query, true)
		return s
	}
	for w := range strings.FieldsSeq(query) {
		field, value, ok := strings.Cut(w, "=")
		if field = strings.ToLower(field); ok && slices.Contains(fields, field) {
			if value != "" { // somebody is still typing
				add(field, value, true)
			}
			continue
		}
		add("", w, false)
	}
	return s
}

// Finds reports whether a row fits.
func (s Query) Finds(row Row) bool {
	hash := strings.ToLower(row.Hash)
	return s.each(row, func(t term, lower string) bool {
		return strings.Contains(lower, t.text) || t.field == "" && len(t.text) >= minHash && strings.Contains(hash, t.text)
	})
}

// Guesses is less strict: k8swor finds k8s-app-worker-1, see startsOf. It is only for a search
// that finds nothing otherwise, or a few letters would show half of all hosts.
func (s Query) Guesses(row Row) bool {
	return s.each(row, func(t term, lower string) bool {
		return strings.Contains(lower, t.text) || slices.ContainsFunc(strings.Split(lower, "\n"), func(column string) bool {
			return !strings.ContainsAny(column, `/\`) && startsOf(t.text, column) // the path of a file has too many words
		})
	})
}

// each asks fits about all plain words and looks for the patterns itself.
func (s Query) each(row Row, fits func(t term, lower string) bool) bool {
	return !s.Wrong && !slices.ContainsFunc(s.terms, func(t term) bool {
		text := row.Text
		if t.field != "" {
			text = row.Fields[t.field]
		}
		if t.expr != nil {
			return !slices.ContainsFunc(strings.Split(text, "\n"), t.expr.MatchString)
		}
		return !fits(t, strings.ToLower(text))
	})
}

// CanGuess reports whether there is a word that is long enough to say something.
func (s Query) CanGuess() bool {
	return slices.ContainsFunc(s.terms, func(t term) bool { return t.expr == nil && len(t.text) >= 3 })
}

// startsOf reports whether typed consists of the beginnings of words in text, in their
// order. A number is a word of its own, so wp10 finds web-prod10.
func startsOf(typed, text string) bool {
	want, have := []rune(typed), []rune(text)
	kind := func(r rune) int {
		switch {
		case unicode.IsDigit(r):
			return 1
		case unicode.IsLetter(r):
			return 2
		}
		return 0
	}
	dead := map[[2]int]bool{} // where it is known not to go on
	var from func(w, at int) bool
	from = func(w, at int) bool {
		if w == len(want) {
			return true
		}
		if dead[[2]int{w, at}] {
			return false
		}
		for i := at; i < len(have); i++ {
			if kind(have[i]) == 0 || i > 0 && kind(have[i-1]) == kind(have[i]) {
				continue // not the start of a word
			}
			for n := 0; w+n < len(want) && i+n < len(have) && want[w+n] == have[i+n]; n++ {
				if from(w+n+1, i+n+1) {
					return true
				}
			}
		}
		dead[[2]int{w, at}] = true
		return false
	}
	return from(0, 0)
}
