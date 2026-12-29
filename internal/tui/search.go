package tui

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// search is what somebody types to find rows. All words have to be in a row:
//
//	web prod        as they are, in the name or the address
//	k8s*worker      * stands for any text within a column and ? for one character
//	/web[12]\.      a regular expression, also with spaces
//	tag=prod        only in this column, also with the others: host=web*, host=/^web
type search struct {
	terms []searchTerm
	wrong bool // an expression that is not valid, maybe because it is not complete yet
}

type searchTerm struct {
	field string // empty for any column
	text  string // in lower case, for plain words
	expr  *regexp.Regexp
}

// found is what a search looks at in a row, with one line for each column or name.
type found struct {
	text   string
	fields map[string]string
}

// newSearch reads a query. fields are the names that may stand before a "=". Anything else
// with a "=" is a plain word.
func newSearch(query string, fields []string) search {
	var s search
	add := func(field, word string, expression bool) {
		t := searchTerm{field: field, text: strings.ToLower(word)}
		var err error
		if text, ok := strings.CutPrefix(word, "/"); ok && expression {
			t.expr, err = regexp.Compile("(?i)" + text)
		} else if strings.ContainsAny(word, "*?") {
			t.expr = regexp.MustCompile("(?i)" + strings.NewReplacer(`\*`, `[^\n]*`, `\?`, `[^\n]`).Replace(regexp.QuoteMeta(word)))
		}
		s.terms, s.wrong = append(s.terms, t), s.wrong || err != nil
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

// finds reports whether a row fits.
func (s search) finds(row found) bool {
	return s.each(row, func(t searchTerm, lower string) bool { return strings.Contains(lower, t.text) })
}

// guesses is less strict: k8swor finds k8s-app-worker-1, see startsOf. It is only for a search
// that finds nothing otherwise, or a few letters would show half of all hosts.
func (s search) guesses(row found) bool {
	return s.each(row, func(t searchTerm, lower string) bool {
		return strings.Contains(lower, t.text) || slices.ContainsFunc(strings.Split(lower, "\n"), func(column string) bool {
			return !strings.ContainsAny(column, `/\`) && startsOf(t.text, column) // the path of a file has too many words
		})
	})
}

// each asks fits about all plain words and looks for the patterns itself.
func (s search) each(row found, fits func(t searchTerm, lower string) bool) bool {
	return !s.wrong && !slices.ContainsFunc(s.terms, func(t searchTerm) bool {
		text := row.text
		if t.field != "" {
			text = row.fields[t.field]
		}
		if t.expr != nil {
			return !slices.ContainsFunc(strings.Split(text, "\n"), t.expr.MatchString)
		}
		return !fits(t, strings.ToLower(text))
	})
}

// canGuess reports whether there is a word that is long enough to say something.
func (s search) canGuess() bool {
	return slices.ContainsFunc(s.terms, func(t searchTerm) bool { return t.expr == nil && len(t.text) >= 3 })
}

const jumpField = "jump"

// searchFields are the names that a search can use in a view, with their columns.
func searchFields(t tab) map[string]int {
	switch t {
	case tabHosts:
		return map[string]int{"host": 0, "address": 1, jumpField: 2, "tag": 3, "user": 4, "source": 5}
	case tabBastions:
		return map[string]int{"host": 0, "state": 1, "address": 2, "user": 3}
	case tabTunnels:
		return map[string]int{"host": 0, "state": 1, "port": 3, "target": 4, jumpField: 5}
	case tabImport, tabExport:
		return map[string]int{"host": 0, "address": 0, jumpField: 1, "user": 2, "port": 3, "source": 4}
	case tabShared:
		return map[string]int{"host": 0, "state": 1, "target": 3}
	case tabTeam:
		return map[string]int{"host": 0, "address": 2, jumpField: 3, "tag": 4, "user": 5, "port": 6}
	case tabKeys:
		return map[string]int{"host": 0, "source": 4}
	case tabPatterns:
		return map[string]int{"host": 0, "source": 3}
	}
	return map[string]int{"source": 1}
}

// plainColumns are those that a search without a name looks at: what a host is called and
// where it is. The jump host would find everything behind it instead of itself. Views
// that do not list hosts search all columns.
func plainColumns(t tab) []int {
	switch t {
	case tabHosts:
		return []int{0, 1}
	case tabBastions, tabTeam:
		return []int{0, 2}
	case tabTunnels: // the ports and services are their addresses
		return []int{0, 3, 4}
	case tabImport, tabExport:
		return []int{0}
	case tabShared:
		return []int{0, 3}
	case tabMessages:
		return []int{0, 1, 2}
	case tabKeys: // without the fingerprint, see findVisible
		return []int{0, 1, 2, 4}
	case tabPatterns:
		return []int{0, 1, 2, 3}
	}
	return []int{0, 1}
}

// fieldNames are all names that a search can use in a view.
func fieldNames(t tab) []string {
	names := slices.Sorted(maps.Keys(searchFields(t)))
	if t == tabHosts {
		names = append(names, "port") // it has no column
	}
	return names
}

// otherColumns names those that a search looks at only when asked.
func otherColumns(t tab) string {
	var out []string
	for _, name := range fieldNames(t) {
		if at, ok := searchFields(t)[name]; !ok || !slices.Contains(plainColumns(t), at) {
			out = append(out, name+"=")
		}
	}
	return strings.Join(out, " ")
}

func (m *model) searchFor(t tab) search { return newSearch(m.query, fieldNames(t)) }

// searched is what a search looks at in a row of a view.
func (m *model) searched(t tab, i int, cells []string) found {
	names := []string{cells[0]} // all of the row
	fields := map[string]string{}
	for name, at := range searchFields(t) {
		fields[name] = cells[at]
	}
	switch {
	case t == tabHosts:
		names = append(names, m.survey.Hosts[i].Aliases...)
		fields["tag"] = strings.Join(m.tagsOf(i), "\n") // the column is only a summary
		fields["port"] = m.survey.Settings[i].Port
		fields[jumpField] += "\n" + jumpValue(m.survey.Settings[i]) // "none" in every language
	case t == tabTeam:
		names = append(names, cells[len(cells)-1])
	case t == tabKeys && !m.keys.rows[i].Hashed(): // further names of the same line
		names = append(names, m.keys.rows[i].Names)
	case t.picks():
		names[0] = strings.TrimPrefix(strings.TrimPrefix(cells[0], pickMark(true)), pickMark(false))
		fields["address"] = names[0]
	}
	texts := slices.Clone(names)
	for _, at := range plainColumns(t)[1:] {
		texts = append(texts, cells[at])
	}
	if _, ok := fields["host"]; ok {
		fields["host"] = strings.Join(names, "\n")
	}
	return found{text: strings.Join(texts, "\n"), fields: fields}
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
