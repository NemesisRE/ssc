package tui

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// search is what somebody types to find rows. All words have to be in a row:
//
//	web prod     as they are
//	ct*worker    * stands for any text within a column and ? for one character
//	/web[12]\.   a regular expression, also with spaces
type search struct {
	words   []string
	pattern map[string]*regexp.Regexp // of the words with * or ?
	expr    *regexp.Regexp
	wrong   bool // an expression that is not valid, maybe because it is not complete yet
}

func newSearch(query string) search {
	if text, ok := strings.CutPrefix(query, "/"); ok {
		expr, err := regexp.Compile("(?i)" + text)
		return search{expr: expr, wrong: err != nil}
	}
	s := search{words: strings.Fields(strings.ToLower(query)), pattern: map[string]*regexp.Regexp{}}
	for _, w := range s.words {
		if strings.ContainsAny(w, "*?") {
			s.pattern[w] = regexp.MustCompile(strings.NewReplacer(`\*`, `[^\n]*`, `\?`, `[^\n]`).Replace(regexp.QuoteMeta(w)))
		}
	}
	return s
}

// finds reports whether a row fits. text has its columns in lines.
func (s search) finds(text string) bool {
	return s.each(text, func(w, lower string) bool { return strings.Contains(lower, w) })
}

// guesses is less strict: ctwor finds ct-app-worker-1, see startsOf. It is only for a search
// that finds nothing otherwise, or a few letters would show half of all hosts.
func (s search) guesses(text string) bool {
	return s.each(text, func(w, lower string) bool {
		return strings.Contains(lower, w) || slices.ContainsFunc(strings.Split(lower, "\n"), func(column string) bool {
			return !strings.ContainsAny(column, `/\`) && startsOf(w, column) // the path of a file has too many words
		})
	})
}

// each asks fits about all plain words and looks for the patterns itself.
func (s search) each(text string, fits func(word, lower string) bool) bool {
	if s.wrong || s.expr != nil {
		return !s.wrong && slices.ContainsFunc(strings.Split(text, "\n"), s.expr.MatchString)
	}
	lower := strings.ToLower(text)
	return !slices.ContainsFunc(s.words, func(w string) bool {
		if p := s.pattern[w]; p != nil {
			return !p.MatchString(lower)
		}
		return !fits(w, lower)
	})
}

// canGuess reports whether there is a word that is long enough to say something.
func (s search) canGuess() bool {
	return slices.ContainsFunc(s.words, func(w string) bool { return s.pattern[w] == nil && len(w) >= 3 })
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
