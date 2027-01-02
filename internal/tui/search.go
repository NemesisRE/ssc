package tui

import (
	"maps"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/search"
)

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
	case tabList:
		return map[string]int{"host": 0, "address": 2, jumpField: 3, "tag": 4, "user": 5, "port": 6}
	case tabKeys:
		return map[string]int{"host": 0, "source": 4}
	case tabCleanup:
		return map[string]int{"host": 0, "source": 4}
	case tabArchive:
		return map[string]int{"host": 0, "address": 1, jumpField: 2, "tag": 3, "user": 4, "source": 5}
	case tabPatterns, tabSnippets:
		return map[string]int{"host": 0, "source": 3}
	case tabNetworks:
		return map[string]int{"host": 0, "state": 1, "source": 4}
	case tabTags:
		return map[string]int{"tag": 0, "source": 3}
	case tabLists:
		return map[string]int{"state": 2}
	case tabFiles: // = is a part of some names
		return nil
	case tabResults:
		return map[string]int{"host": 1, "state": 0}
	}
	return map[string]int{"source": 1}
}

// plainColumns are those that a search without a name looks at: what a host is called and
// where it is. The jump host would find everything behind it instead of itself. Views
// that do not list hosts search all columns.
func plainColumns(t tab) []int {
	switch t {
	case tabHosts, tabArchive:
		return []int{0, 1}
	case tabCleanup, tabTags:
		return []int{0}
	case tabBastions, tabList:
		return []int{0, 2}
	case tabTunnels: // the ports and services are their addresses
		return []int{0, 3, 4}
	case tabImport, tabExport:
		return []int{0}
	case tabShared:
		return []int{0, 3}
	case tabLists:
		return []int{0, 2}
	case tabFiles:
		return []int{0}
	case tabMessages, tabSnippets, tabResults:
		return []int{0, 1, 2}
	case tabNetworks:
		return []int{0, 1, 2, 4}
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
		names = append(names, "port", "network") // they have no column
	}
	if t.hasFavorites() {
		names = append(names, favoriteField)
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

func (m *model) searchFor(t tab) search.Query { return search.New(m.queryOf(t), fieldNames(t)) }

// searched is what a search looks at in a row of a view.
func (m *model) searched(t tab, i int, cells []string) search.Row {
	names := []string{cells[0]} // all of the row
	fields := map[string]string{}
	for name, at := range searchFields(t) {
		fields[name] = cells[at]
	}
	if t.hasFavorites() {
		if m.isFavorite(t, i) {
			fields[favoriteField] = "yes"
		} else {
			fields[favoriteField] = "no"
		}
	}
	switch {
	case t == tabHosts:
		names = append(names, m.survey.Hosts[i].Aliases...)
		fields["tag"] = strings.Join(m.tagsOf(i), "\n") // the column is only a summary
		fields["port"] = m.survey.Settings[i].Port
		fields[jumpField] += "\n" + jumpValue(m.survey.Settings[i]) // "none" in every language
		fields["network"] = strings.Join(m.networkNames(i), "\n")
	case t == tabCleanup:
		names = append(names, m.survey.Hosts[m.cleanup.rows[i].host].Aliases...)
	case t == tabArchive:
		h := m.archive.hosts[i]
		names = append(names, h.Aliases...)
		fields["tag"] = strings.Join(h.Tags, "\n")
	case t == tabList:
		names = append(names, cells[len(cells)-1])
	case t == tabResults: // the column may not have room for all of them
		names = m.runs.groups[i].hosts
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
	return search.Row{Text: strings.Join(texts, "\n"), Fields: fields}
}
