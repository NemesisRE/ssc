package tui

import (
	"cmp"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/favorites"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

const favoriteField = "favorite"

// openFavorites reads the favorites file. If that fails, favorites are off:
// saving would otherwise overwrite a file that ssc does not understand.
func (m *model) openFavorites(file string) {
	m.favFile = file
	store, err := favorites.Open(file)
	if err != nil {
		m.favs, m.favErr = nil, i18n.Tf("The favorites cannot be read: %v", oneLine(err.Error()))
		return
	}
	m.favs, m.favErr = store, ""
}

func (m *model) hasFavoritesStore() bool {
	if m.favs == nil {
		m.say(cmp.Or(m.favErr, i18n.T("There is no folder for the favorites")), true)
	}
	return m.favs != nil
}

func (m *model) isFavorite(t tab, row int) bool {
	if m.favs == nil || m.survey == nil {
		return false
	}
	switch t {
	case tabHosts:
		if row < len(m.survey.Hosts) {
			return m.favs.Has(favorites.Host, m.survey.Hosts[row].Names())
		}
	case tabBastions:
		if row < len(m.survey.Bastions) {
			return m.favs.Has(favorites.Bastion, m.survey.Bastions[row].Names())
		}
	case tabTunnels:
		tunnels := m.tunnels()
		if row < len(tunnels) {
			return m.favs.Has(favorites.Tunnel, m.survey.Hosts[tunnels[row]].Names())
		}
	case tabSnippets:
		rows := m.snippetRows()
		if row < len(rows) {
			return m.favs.HasSnippet(rows[row].list, rows[row].Name)
		}
	}
	return false
}

// savedNames are the names of a jump host with the one at the end that ssc saves it under.
// The others depend on which hosts use it, and how.
func savedNames(b sshconfig.Bastion) []string { return append(b.Names()[1:], b.Name) }

// pinFavorites moves favorited rows to the front while preserving order within
// each group.
func (m *model) pinFavorites(t tab, rows []int) {
	if m.favs == nil || !t.hasFavorites() || len(rows) < 2 {
		return
	}
	var others []int
	n := 0
	for _, row := range rows {
		if m.isFavorite(t, row) {
			rows[n] = row
			n++
		} else {
			others = append(others, row)
		}
	}
	copy(rows[n:], others)
}

func (m *model) toggleFavorite() tea.Cmd {
	if !m.hasFavoritesStore() {
		return nil
	}
	switch m.tab {
	case tabHosts:
		if rows, _ := m.markedHosts(); len(rows) > 0 {
			return m.toggleMarkedHostFavorites(rows)
		}
		i, ok := m.selected()
		if !ok {
			return nil
		}
		h := m.survey.Hosts[i]
		on := !m.favs.Has(favorites.Host, h.Names())
		return m.saveFavorite(i, func() error { return m.favs.Set(favorites.Host, h.Names(), on) }, h.Name, on)
	case tabBastions:
		i, ok := m.selected()
		if !ok {
			return nil
		}
		b := m.survey.Bastions[i]
		on := !m.favs.Has(favorites.Bastion, b.Names())
		return m.saveFavorite(i, func() error { return m.favs.Set(favorites.Bastion, savedNames(b), on) }, b.Name, on)
	case tabTunnels:
		i, ok := m.selected()
		if !ok {
			return nil
		}
		h := m.survey.Hosts[m.tunnels()[i]]
		on := !m.favs.Has(favorites.Tunnel, h.Names())
		return m.saveFavorite(i, func() error { return m.favs.Set(favorites.Tunnel, h.Names(), on) }, h.Name, on)
	case tabSnippets:
		i, ok := m.selected()
		if !ok {
			return nil
		}
		r := m.snippetRows()[i]
		on := !m.favs.HasSnippet(r.list, r.Name)
		return m.saveFavorite(i, func() error { return m.favs.SetSnippet(r.list, r.Name, on) }, r.Name, on)
	}
	return nil
}

func (m *model) toggleMarkedHostFavorites(rows []int) tea.Cmd {
	allFav := true
	entries := make([][]string, len(rows))
	for n, i := range rows {
		names := m.survey.Hosts[i].Names()
		entries[n] = names
		if !m.favs.Has(favorites.Host, names) {
			allFav = false
		}
	}
	on := !allFav
	var err error
	changes := watching(m.favFile, func() {
		err = m.writing.do(func() error { return m.favs.SetAll(favorites.Host, entries, on) })
	})
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	if row, had := m.selected(); had {
		m.toRow(row, true)
	}
	if on {
		m.sayDone(i18n.Count(len(rows), "%d host added to favorites", "%d hosts added to favorites", len(rows)), changes)
	} else {
		m.sayDone(i18n.Count(len(rows), "%d host removed from favorites", "%d hosts removed from favorites", len(rows)), changes)
	}
	return nil
}

func (m *model) saveFavorite(row int, fn func() error, name string, on bool) tea.Cmd {
	var err error
	changes := watching(m.favFile, func() {
		err = m.writing.do(fn)
	})
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	m.toRow(row, true)
	if on {
		m.sayDone(i18n.Tf("%s added to favorites", name), changes)
	} else {
		m.sayDone(i18n.Tf("%s removed from favorites", name), changes)
	}
	return nil
}

// moveFavorite keeps the favorite status of a host, bastion, or tunnel whose names changed.
func (m *model) moveFavorite(old []string, name string) {
	if m.favs == nil {
		return
	}
	for _, kind := range []favorites.Kind{favorites.Host, favorites.Bastion, favorites.Tunnel} {
		if !m.favs.Has(kind, old) {
			continue
		}
		for _, h := range m.survey.Hosts {
			if !containsFold(h.Names(), name) || slices.Equal(h.Names(), old) {
				continue
			}
			_ = m.favs.Set(kind, h.Names(), true)
			if !slices.ContainsFunc(old, func(o string) bool { return containsFold(h.Names(), o) }) {
				_ = m.favs.Set(kind, old, false)
			}
		}
	}
}
