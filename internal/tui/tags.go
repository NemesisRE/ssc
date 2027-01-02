package tui

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

// field is something the filter can select by.
type field struct {
	key    string // the same in every language, for the state file
	name   string
	values func(host int) []string
}

func (m *model) tagsOf(host int) []string {
	list, _ := hostlist.JoinTags(m.listTags(host), m.ownTags(host))
	for _, t := range m.patternTags(host) {
		list, _ = hostlist.JoinTags(list, []string{t.tag}) // the host itself is more exact
	}
	return list
}

type (
	// inheritedTag is a tag that a host has because of a pattern.
	inheritedTag struct{ tag, pattern string }
	// inheritedTags are those of all hosts, as long as nothing changes.
	inheritedTags struct {
		survey  *sshconfig.Survey
		store   *tags.Store
		changes int
		hosts   map[int][]inheritedTag
	}
)

// patternTags are the tags of all patterns that apply to a host, in the order of the
// config. The first of two that exclude each other wins, like an option for ssh.
func (m *model) patternTags(host int) []inheritedTag {
	if m.tags == nil {
		return nil
	}
	if c := &m.inherited; c.survey != m.survey || c.store != m.tags || c.changes != m.tags.Changes() {
		*c = inheritedTags{m.survey, m.tags, m.tags.Changes(), map[int][]inheritedTag{}}
		for p, b := range m.survey.Patterns {
			list := m.tags.Get([]string{b.Title()})
			if len(list) == 0 {
				continue
			}
			hosts, _ := m.appliesTo(p)
			for _, h := range hosts {
				for _, t := range list {
					c.hosts[h] = append(c.hosts[h], inheritedTag{t, b.Title()})
				}
			}
		}
	}
	return m.inherited.hosts[host]
}

// ownTags are those that the user has set.
func (m *model) ownTags(host int) []string {
	if m.tags == nil {
		return nil
	}
	return m.tags.Get(m.survey.Hosts[host].Names())
}

// allTags lists every tag in use once.
func (m *model) allTags() []string {
	var out []string
	for i := range m.survey.Hosts {
		for _, t := range m.tagsOf(i) {
			if !containsFold(out, t) {
				out = append(out, t)
			}
		}
	}
	slices.SortFunc(out, m.tagOrder())
	return out
}

// standardTags are those that ssc suggests, also if nobody uses them yet.
func (m *model) standardTags() []string {
	if m.own.SuggestedTags == nil {
		return tags.Standard()
	}
	return m.own.SuggestedTags
}

// tagOrder is the order of tags wherever they are to choose from.
func (m *model) tagOrder() func(a, b string) int { return tags.Order(m.standardTags()) }

// tagSpelling writes the group of a tag like the other tags in use, apart from those in without.
func (m *model) tagSpelling(without ...string) func(text string) string {
	var used []string
	for i := range m.survey.Hosts {
		used = append(used, m.tagsOf(i)...)
	}
	used = slices.DeleteFunc(used, func(t string) bool { return slices.Contains(without, t) })
	return tags.Spelling(used, m.standardTags())
}

// tagAdvice points out a group that other tags write in another way, such as Env::WAN next
// to ENV::LAN. ssc never changes what the user types.
func (m *model) tagAdvice(text string) string { return adviseSpelling(text, m.tagSpelling()) }

func adviseSpelling(text string, spell func(string) string) string {
	for _, t := range splitTags(text) {
		if other := spell(t); other != t {
			return sshconfig.Clean(i18n.Tf("Other tags have %s, not %s.", tags.Parse(other).Group, tags.Parse(t).Group))
		}
	}
	return ""
}

// suggestTags lists the standard tags and all others in use, without those that
// the host has already.
func (m *model) suggestTags(have []string) []string {
	used, spell := m.allTags(), m.tagSpelling()
	var out []string
	for _, t := range slices.Concat(m.standardTags(), used) {
		// The way it is written already wins, so that there is only one.
		if i := slices.IndexFunc(used, func(u string) bool { return strings.EqualFold(u, t) }); i >= 0 {
			t = used[i]
		} else {
			t = spell(t)
		}
		if !containsFold(out, t) && !containsFold(have, t) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, m.tagOrder())
	return out
}

// tagInput is the field for tags in the form of a host or a pattern.
func (m *model) tagInput(have []string) *input {
	in := newExample(i18n.T("Tags"), "ENV::prod, SVC:web", strings.Join(have, ", "))
	in.note = i18n.T("Separated by commas, e.g. ENV::prod, SVC:web.")
	in.suggest, in.advice = func() []string { return m.suggestTags(nil) }, m.tagAdvice
	return in
}

// parseTags reads the text of such a field.
func parseTags(text string) (out []string, err error) {
	for _, t := range splitTags(text) {
		if out, err = tags.Add(out, t, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// tagNames are the names of the selected host or pattern in the tag file, with its own tags.
func (m *model) tagNames() (names, list []string) {
	row, ok := m.selected()
	switch {
	case !ok || m.tags == nil:
		return nil, nil
	case m.tab == tabHosts:
		names = m.survey.Hosts[row].Names()
	case m.tab == tabPatterns:
		names = []string{m.survey.Patterns[row].Title()}
	}
	return names, m.tags.Get(names)
}

// tagMenu lists the tags of the selected host or pattern, with the same keys for new, edit
// and delete as everywhere else.
func (m *model) tagMenu() {
	host, ok := m.selected()
	if !ok {
		return
	}
	if m.tags == nil {
		m.say(m.tagsErr, true)
		return
	}
	if rows, hidden := m.markedHosts(); len(rows) > 0 {
		m.openMenu(m.manyTags(rows, hidden))
		return
	}
	if m.tab == tabPatterns {
		if _, known := m.appliesTo(host); !known {
			m.say(i18n.T("Only ssh knows to which hosts it applies."), true)
			return
		}
	}
	names, list := m.tagNames()
	list = slices.SortedFunc(slices.Values(list), m.tagOrder())
	create := func() { m.askTagText(names, "") }
	d := &menu{title: i18n.Tf("Tags of %s", names[0])}
	d.keys = []menuKey{{key: 'n', text: i18n.T("new tag"), run: func(int) { create() }}}
	if len(list) == 0 {
		d.items = []menuItem{{label: i18n.T("No tags yet"), run: func() tea.Cmd { create(); return nil }}}
		d.same = 'n'
		m.addFixedTags(d, host)
		m.openMenu(d)
		return
	}
	d.same = 'e'
	change := func(i int) { m.askTagText(names, list[i]) }
	d.keys = append(d.keys, menuKey{key: 'e', text: i18n.T("edit"), run: change}, menuKey{key: 'D', text: i18n.T("delete"), run: func(i int) {
		m.saveTags(names, tags.Remove(m.tags.Get(names), list[i]), i18n.Tf("Tag %s removed", list[i]))
		m.reopenTags(names, i)
	}})
	for i, t := range list {
		d.items = append(d.items, menuItem{label: t, run: func() tea.Cmd { change(i); return nil }})
	}
	m.addFixedTags(d, host)
	m.openMenu(d)
}

// reopenTags shows the menu again after a change, unless the filter now hides the
// host and another one is selected.
func (m *model) reopenTags(names []string, at int) {
	if now, _ := m.tagNames(); len(now) > 0 && now[0] == names[0] {
		m.tagMenu()
		m.menu.cursor = min(at, len(m.menu.items)-1)
	}
}

// askTagText asks for a new tag, or for a new text of the tag old.
func (m *model) askTagText(names []string, old string) {
	label := i18n.Tf("Tag for %s:", names[0])
	if old != "" {
		label = i18n.Tf("Edit tag %s:", old)
	}
	m.prompt = newPrompt(label, old, m.suggestTags(m.tags.Get(names)), func(text string) tea.Cmd {
		m.setTag(names, old, strings.TrimSpace(text), false)
		return nil
	})
	m.prompt.advice = m.tagAdvice
}

// setTag adds a tag, or changes the tag old if there is one.
func (m *model) setTag(names []string, old, text string, replace bool) {
	if fixed := m.listConflict(names, text); fixed != "" {
		m.prompt.err = i18n.Tf("A list already sets %s.", fixed)
		return
	}
	list, err := tags.Change(m.tags.Get(names), old, text, replace)
	var conflict *tags.ConflictError
	switch {
	case errors.As(err, &conflict):
		m.prompt = nil
		m.openMenu(&menu{
			title:  i18n.Tf("Conflict: %s and %s exclude each other", conflict.New, conflict.Old),
			dialog: true,
			items: []menuItem{
				cancelItem(),
				{label: i18n.Tf("Replace %s with %s", conflict.Old, conflict.New), run: func() tea.Cmd {
					m.setTag(names, old, text, true)
					return nil
				}},
			},
		})
		return
	case err != nil:
		m.prompt.err = i18n.T("A tag is Name, Group:Name or Group::Value, without a comma")
		return
	}
	m.prompt = nil
	m.saveTags(names, list, i18n.Tf("Tag %s set", text))
	list = slices.SortedFunc(slices.Values(list), m.tagOrder()) // as in the menu
	m.reopenTags(names, max(0, slices.IndexFunc(list, func(t string) bool { return strings.EqualFold(t, text) })))
}

func (m *model) saveTags(names, list []string, done string) {
	keep, had := m.selectedHost()
	var err error
	changes := watching(m.tagFile, func() { err = m.tags.Set(names, list) })
	if err != nil {
		m.say(i18n.Tf("The tags could not be saved: %v", err), true)
		return
	}
	if had {
		m.selectHost(keep.Name)
	}
	m.clamp()
	m.sayDone(done, changes)
}

// tagText cleans and joins the values of all tags for table cells and sorting.
func tagText(list []string) string {
	if len(list) == 0 {
		return ""
	}
	parts := make([]string, len(list))
	for i, raw := range list {
		parts[i] = sshconfig.Clean(tags.Parse(raw).Value)
	}
	return strings.Join(parts, ", ")
}

// compactTagWidth returns the width of a tag cell collapsed to its first value and count.
func compactTagWidth(cell string) int {
	first, rest, more := strings.Cut(cell, ", ")
	if !more {
		return ansi.StringWidth(cell)
	}
	return ansi.StringWidth(first) + len(" +") + len(strconv.Itoa(strings.Count(rest, ", ")+1))
}

// cellTags returns the raw tags behind a table cell that renders each tag in its group color.
func (m *model) cellTags(row, column int) ([]string, bool) {
	if column != 3 {
		return nil, false
	}
	switch m.tab {
	case tabHosts:
		return m.tagsOf(row), true
	case tabArchive:
		return m.archive.hosts[row].Tags, true
	}
	return nil, false
}

// tagPieces fits as many complete tag values as possible into room, with "+N" for the rest.
func tagPieces(list []string, room int) []draw.Piece {
	return fitTags(list, room, func(raw string) string { return tags.Parse(raw).Value })
}

// formTags is the width of the tags in a form, enough for two of them. Only the
// field with the cursor shows all of them.
const formTags = 24

// formTagPieces shows tags as the form takes them, with their group.
func formTagPieces(list []string, room int) []draw.Piece {
	return fitTags(list, min(room, formTags), func(raw string) string { return raw })
}

func fitTags(list []string, room int, text func(raw string) string) []draw.Piece {
	if len(list) == 0 || room <= 0 {
		return nil
	}
	vals := make([]string, len(list))
	styles := make([]lipgloss.Style, len(list))
	total := 0
	for i, raw := range list {
		t := tags.Parse(raw)
		vals[i] = sshconfig.Clean(text(raw))
		styles[i] = draw.TagStyle(t)
		total += ansi.StringWidth(vals[i])
		if i > 0 {
			total += 2
		}
	}
	build := func(n int, suffix string) []draw.Piece {
		out := make([]draw.Piece, 0, n*2)
		for i := range n {
			if i > 0 {
				out = append(out, draw.Piece{Text: ", ", Style: draw.Dim})
			}
			out = append(out, draw.Piece{Text: vals[i], Style: styles[i]})
		}
		if suffix != "" {
			out = append(out, draw.Piece{Text: suffix, Style: draw.Dim})
		}
		return out
	}
	if total <= room {
		return build(len(list), "")
	}
	if len(list) == 1 {
		return []draw.Piece{{Text: ansi.Truncate(vals[0], room, "…"), Style: styles[0]}}
	}
	prefix := 0
	fit := 0
	for i, v := range vals[:len(vals)-1] {
		if i > 0 {
			prefix += 2
		}
		prefix += ansi.StringWidth(v)
		suffix := " +" + strconv.Itoa(len(list)-(i+1))
		if prefix+len(suffix) <= room {
			fit = i + 1
		} else {
			break
		}
	}
	if fit > 0 {
		return build(fit, " +"+strconv.Itoa(len(list)-fit))
	}
	suffix := " +" + strconv.Itoa(len(list)-1)
	if keep := room - len(suffix); keep >= 2 {
		return []draw.Piece{
			{Text: ansi.Truncate(vals[0], keep, "…"), Style: styles[0]},
			{Text: suffix, Style: draw.Dim},
		}
	}
	return []draw.Piece{{Text: ansi.Truncate(vals[0], room, "…"), Style: styles[0]}}
}

// tagCell renders a host or archive tag column cell padded with the column gap.
func tagCell(list []string, room int, broken, current bool) string {
	pieces := tagPieces(list, room)
	for i := range pieces {
		if broken {
			pieces[i].Style = draw.Bad
		}
		if current {
			pieces[i].Style = draw.OnCursor(pieces[i].Style)
		}
	}
	pad := draw.Base
	if current {
		pad = draw.OnCursor(pad)
	}
	return draw.Render(pieces, room) + pad.Render(strings.Repeat(" ", max(0, room-draw.Width(pieces))+columnGap))
}

// filterTab is the view whose filter shows now. Those without one show that of the hosts.
func (m *model) filterTab() tab {
	t := m.tab
	if t == tabLists {
		t = m.view()
	}
	if t.hasFilter() && (!m.grouped() || len(m.filterOf(t)) > 0) {
		return t
	}
	if view := m.view(); view.isGroup() && len(m.filterOf(view)) > 0 { // one of its two columns
		return view
	}
	return tabHosts
}

// filterOf returns the filter of a view, field key -> wanted values.
func (m *model) filterOf(t tab) map[string][]string {
	switch {
	case t == tabHosts && m.grouped():
		return m.columns.filter
	case t == tabHosts:
		return m.filter
	}
	return m.filters[t]
}

func (m *model) filtered() bool { return m.survey != nil && len(m.filterOf(m.filterTab())) > 0 }

func (m *model) setFilter(t tab, filter map[string][]string) {
	switch {
	case t == tabHosts && m.grouped():
		m.columns.filter = filter
		return
	case t == tabHosts:
		m.filter = filter
		return
	}
	if m.filters == nil {
		m.filters = map[tab]map[string][]string{}
	}
	m.filters[t] = filter
}

func (m *model) clearFilter() {
	m.keepRow(func() { m.setFilter(m.filterTab(), map[string][]string{}) })
}

// rowsOf returns the rows of a view that has a filter, before any search or filter.
func (m *model) rowsOf(t tab) []int {
	n := 0
	switch t {
	case tabHosts:
		return m.hosts()
	case tabBastions:
		n = len(m.survey.Bastions)
	case tabPatterns:
		n = len(m.survey.Patterns)
	case tabNetworks:
		n = len(m.networkRows())
	case tabTags:
		n = len(m.tagRows())
	case tabTunnels:
		n = len(m.tunnels())
	case tabSnippets:
		n = len(m.snippetRows())
	case tabCleanup:
		n = len(m.cleanup.rows)
	case tabArchive:
		n = len(m.archive.hosts)
	}
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// isHidden reports whether a row only shows if the filter asks for it, or never.
func (m *model) isHidden(t tab, row int) bool {
	switch t {
	case tabHosts:
		return m.repeats[row]
	case tabCleanup:
		return m.cleanup.rows[row].kept && !containsFold(m.filterOf(t)[whyField], whyKept)
	}
	return false
}

func (m *model) favoriteFieldFor(t tab) field {
	return field{favoriteField, i18n.T("Favorites"), func(i int) []string {
		if m.isFavorite(t, i) {
			return []string{"yes"}
		}
		return nil
	}}
}

func (m *model) fieldsOf(t tab) []field {
	switch t {
	case tabCleanup:
		return m.cleanupFields()
	case tabArchive:
		return m.archiveFields()
	case tabBastions:
		return []field{m.favoriteFieldFor(t)}
	case tabTunnels:
		return []field{
			m.favoriteFieldFor(t),
			{jumpField, i18n.T("Jump host"), func(i int) []string { return []string{jumpValue(m.survey.Settings[m.tunnels()[i]])} }},
		}
	case tabPatterns:
		of := func(i int) []string {
			if m.tags == nil {
				return nil
			}
			return m.tags.Get([]string{m.survey.Patterns[i].Title()})
		}
		var all []string
		for i := range m.survey.Patterns {
			all = append(all, of(i)...)
		}
		slices.SortFunc(all, m.tagOrder())
		return append([]field{{"source", i18n.T("Source"), func(i int) []string { return []string{baseName(m.survey.Patterns[i].File)} }}}, tagFields(all, of)...)
	case tabSnippets:
		return []field{
			m.favoriteFieldFor(t),
			{"source", i18n.T("Source"), func(i int) []string { return []string{m.snippetRows()[i].source()} }},
		}
	}
	return append([]field{m.favoriteFieldFor(tabHosts)}, m.fields()...)
}

func (m *model) fields() []field {
	out := []field{
		{jumpField, i18n.T("Jump host"), func(i int) []string { return []string{jumpValue(m.survey.Settings[i])} }},
		{"source", i18n.T("Source"), m.sources},
	}
	if len(m.hostNetworks()) > 0 {
		out = append(out, field{"network", i18n.T("Network"), m.networkNames})
	}
	return append(out, tagFields(m.allTags(), m.tagsOf)...)
}

// tagFields are the groups of all tags. of returns the ones of a row.
func tagFields(all []string, of func(row int) []string) (out []field) {
	group := func(name string) func(int) []string {
		return func(i int) []string {
			var values []string
			for _, text := range of(i) {
				if t := tags.Parse(text); strings.EqualFold(t.Group, name) {
					values = append(values, t.Value)
				}
			}
			return values
		}
	}
	var groups []string
	plain := false
	for _, text := range all {
		switch t := tags.Parse(text); {
		case t.Group == "":
			plain = true
		case !containsFold(groups, t.Group):
			groups = append(groups, t.Group)
			out = append(out, field{"tag:" + strings.ToLower(t.Group), "# " + t.Group, group(t.Group)})
		}
	}
	if plain {
		out = append(out, field{"tag:", i18n.T("Tags without a group"), group("")})
	}
	return out
}

// passesFilter combines values of one field with "or", and fields with "and".
func passesFilter(row int, filter map[string][]string, fields []field) bool {
	for key, wanted := range filter {
		i := slices.IndexFunc(fields, func(f field) bool { return f.key == key })
		if i < 0 {
			return false
		}
		if !slices.ContainsFunc(fields[i].values(row), func(v string) bool { return containsFold(wanted, v) }) {
			return false
		}
	}
	return true
}

func (m *model) filterMenu() *menu {
	d := &menu{
		title:  i18n.T("Filter"),
		stay:   true,
		reopen: m.filterMenu,
	}
	if len(m.filterOf(m.tab)) > 0 {
		d.items = append(d.items, menuItem{label: i18n.T("Clear filter"), run: func() tea.Cmd {
			d.stay = false
			m.clearFilter()
			return nil
		}})
	}
	for _, f := range m.fieldsOf(m.tab) {
		counts := map[string]int{}
		var values []string
		for _, i := range m.rowsOf(m.tab) {
			for _, v := range f.values(i) {
				if !containsFold(values, v) {
					values = append(values, v)
				}
				counts[strings.ToLower(v)]++
			}
		}
		if len(values) == 0 {
			continue
		}
		order := natural.Compare
		if group, ok := strings.CutPrefix(f.key, "tag:"); ok && group != "" {
			byTag := m.tagOrder()
			order = func(a, b string) int { return byTag(group+"::"+a, group+"::"+b) }
		} else if ok {
			order = m.tagOrder()
		}
		slices.SortFunc(values, order)
		d.items = append(d.items, menuItem{label: f.name, heading: true})
		for _, v := range values {
			label := valueLabel(f.key, v) + " (" + strconv.Itoa(counts[strings.ToLower(v)]) + ")"
			d.items = append(d.items, toggle(containsFold(m.filterOf(m.tab)[f.key], v), label, func() tea.Cmd {
				m.toggleFilter(f.key, v)
				return nil
			}))
		}
	}
	if len(d.items) == 0 {
		d.items = []menuItem{{label: i18n.T("Nothing found."), heading: true}}
	}
	return d
}

func (m *model) toggleFilter(key, value string) {
	row, had := m.selected()
	filter := m.filterOf(m.tab)
	if filter == nil {
		filter = map[string][]string{}
		m.setFilter(m.tab, filter)
	}
	if old := filter[key]; containsFold(old, value) {
		filter[key] = slices.DeleteFunc(old, func(v string) bool { return strings.EqualFold(v, value) })
	} else {
		filter[key] = append(old, value)
	}
	if len(filter[key]) == 0 {
		delete(filter, key)
	}
	m.toRow(row, had)
}

// filterText describes the active filter in the order of the menu.
func (m *model) filterText() string {
	var parts []string
	t := m.filterTab()
	for _, f := range m.fieldsOf(t) {
		var values []string
		for _, v := range m.filterOf(t)[f.key] {
			values = append(values, valueLabel(f.key, v))
		}
		if len(values) > 0 {
			parts = append(parts, f.name+": "+strings.Join(values, ", "))
		}
	}
	return strings.Join(parts, "   ")
}

// valueLabel translates the values that are texts of ssc.
func valueLabel(key, value string) string {
	switch {
	case key == jumpField && value == noJump:
		return i18n.T("direct")
	case key == whyField:
		return whyLabel(value)
	case key == favoriteField && value == "yes":
		return i18n.T("only favorites")
	}
	return value
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(o string) bool { return strings.EqualFold(o, s) })
}
