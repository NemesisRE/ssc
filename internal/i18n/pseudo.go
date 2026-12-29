package i18n

import (
	"regexp"
	"strings"
)

var pseudo bool

// Pseudo switches to a language only for tests. It writes every text in wide letters, as
// Chinese has them. What is still in normal letters is no text of ssc, or somebody has
// forgotten to translate it.
func Pseudo(on bool) { pseudo = on }

var placeholder = regexp.MustCompile(`%[+# 0]*[0-9.]*[a-z%]`)

func widen(text string) string {
	var b strings.Builder
	at := 0
	wide := func(s string) {
		for _, r := range s {
			if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
				r += 'Ａ' - 'A'
			}
			b.WriteRune(r)
		}
	}
	for _, m := range placeholder.FindAllStringIndex(text, -1) {
		wide(text[at:m[0]])
		b.WriteString(text[m[0]:m[1]])
		at = m[1]
	}
	wide(text[at:])
	return b.String()
}
