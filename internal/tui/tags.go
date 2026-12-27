package tui

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/team"
)

// field is something the filter can select by.
type field struct {
	key    string // the same in every language, for the state file
	name   string
	values func(host int) []string
}

func (m *model) tagsOf(host int) []string {
	list, _ := team.JoinTags(m.teamTags(host), m.ownTags(host))
	return list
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
	slices.SortFunc(out, compareFold)
	return out
}

// suggestTags lists the standard tags and all others in use, without those that
// the host has already.
func (m *model) suggestTags(have []string) []string {
	used := m.allTags()
	standard := m.own.SuggestedTags
	if standard == nil {
		standard = tags.Standard()
	}
	var out []string
	for _, t := range slices.Concat(standard, used) {
		// The way it is written already wins, so that there is only one.
		if i := slices.IndexFunc(used, func(u string) bool { return strings.EqualFold(u, t) }); i >= 0 {
			t = used[i]
		}
		if !containsFold(out, t) && !containsFold(have, t) {
			out = append(out, t)
		}
	}
	return out
}

// tagMenu lists the tags of the selected host, with the same keys for new, edit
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
	names, list := m.survey.Hosts[host].Names(), m.ownTags(host)
	create := func() { m.askTagText(names, "") }
	d := &menu{title: i18n.Tf("Tags of %s", names[0]), help: i18n.T("n new, e edit, d delete, Esc closes")}
	d.keys = []menuKey{{key: 'n', text: i18n.T("new"), run: func(int) { create() }}}
	if len(list) == 0 {
		d.items = []menuItem{{label: i18n.T("No tags yet, n creates one"), run: func() tea.Cmd { create(); return nil }}}
		m.addTeamTags(d, host)
		m.openMenu(d)
		return
	}
	change := func(i int) { m.askTagText(names, list[i]) }
	d.keys = append(d.keys, menuKey{key: 'e', text: i18n.T("edit"), run: change}, menuKey{key: 'd', text: i18n.T("delete"), run: func(i int) {
		m.saveTags(names, tags.Remove(list, list[i]), i18n.Tf("Tag %s removed", list[i]))
		m.reopenTags(names, i)
	}})
	for i, t := range list {
		d.items = append(d.items, menuItem{label: t, run: func() tea.Cmd { change(i); return nil }})
	}
	m.addTeamTags(d, host)
	m.openMenu(d)
}

// reopenTags shows the menu again after a change, unless the filter now hides the
// host and another one is selected.
func (m *model) reopenTags(names []string, at int) {
	if h, ok := m.selectedHost(); ok && h.Name == names[0] {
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
}

// setTag adds a tag, or changes the tag old if there is one.
func (m *model) setTag(names []string, old, text string, replace bool) {
	if fixed := m.teamConflict(names, text); fixed != "" {
		m.prompt.err = i18n.Tf("A team list already sets %s.", fixed)
		return
	}
	list, err := tags.Change(m.tags.Get(names), old, text, replace)
	var conflict *tags.ConflictError
	switch {
	case errors.As(err, &conflict):
		m.prompt = nil
		m.openMenu(&menu{
			title: i18n.Tf("Conflict: %s and %s exclude each other", conflict.New, conflict.Old),
			help:  menuHelp(),
			items: []menuItem{
				{label: i18n.Tf("Replace %s with %s", conflict.Old, conflict.New), run: func() tea.Cmd {
					m.setTag(names, old, text, true)
					return nil
				}},
				{label: i18n.Tf("Keep %s", conflict.Old), run: func() tea.Cmd { return nil }},
			},
		})
		return
	case err != nil:
		m.prompt.err = i18n.T("A tag is Name, Group:Name or Group::Value, without a comma")
		return
	}
	m.prompt = nil
	m.saveTags(names, list, i18n.Tf("Tag %s set", text))
	m.reopenTags(names, max(0, slices.IndexFunc(list, func(t string) bool { return strings.EqualFold(t, text) })))
}

func (m *model) saveTags(names, list []string, done string) {
	keep, had := m.selectedHost()
	if err := m.tags.Set(names, list); err != nil {
		m.say(i18n.Tf("The tags could not be saved: %v", err), true)
		return
	}
	if had {
		m.selectHost(keep.Name)
	}
	m.clamp()
	m.say(done, false)
}

// tagSummary is the first tag and the number of further ones.
func (m *model) tagSummary(host int) string {
	list := m.tagsOf(host)
	if len(list) == 0 {
		return ""
	}
	text := tags.Parse(list[0]).Value
	if len(list) > 1 {
		text += " +" + strconv.Itoa(len(list)-1)
	}
	return text
}

func (m *model) fields() []field {
	out := []field{
		{"jump", i18n.T("Jump host"), func(i int) []string { return []string{jumpValue(m.survey.Settings[i])} }},
		{"source", i18n.T("Source"), func(i int) []string { return []string{m.sourceName(i)} }},
	}
	group := func(name string) func(int) []string {
		return func(i int) []string {
			var values []string
			for _, text := range m.tagsOf(i) {
				if t := tags.Parse(text); strings.EqualFold(t.Group, name) {
					values = append(values, t.Value)
				}
			}
			return values
		}
	}
	var groups []string
	plain := false
	for _, text := range m.allTags() {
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
func (m *model) passesFilter(host int, fields []field) bool {
	for key, wanted := range m.filter {
		i := slices.IndexFunc(fields, func(f field) bool { return f.key == key })
		if i < 0 {
			return false
		}
		if !slices.ContainsFunc(fields[i].values(host), func(v string) bool { return containsFold(wanted, v) }) {
			return false
		}
	}
	return true
}

func (m *model) filterMenu() *menu {
	d := &menu{
		title:  i18n.T("Filter"),
		help:   i18n.T("Enter turns on or off, Esc closes"),
		stay:   true,
		reopen: m.filterMenu,
	}
	for _, f := range m.fields() {
		counts := map[string]int{}
		var values []string
		for i := range m.survey.Hosts {
			for _, v := range f.values(i) {
				if !containsFold(values, v) {
					values = append(values, v)
				}
				counts[strings.ToLower(v)]++
			}
		}
		slices.SortFunc(values, compareFold)
		d.items = append(d.items, menuItem{label: f.name, heading: true})
		for _, v := range values {
			mark := "○ "
			if containsFold(m.filter[f.key], v) {
				mark = "● "
			}
			d.items = append(d.items, menuItem{
				label: mark + valueLabel(f.key, v) + " (" + strconv.Itoa(counts[strings.ToLower(v)]) + ")",
				run:   func() tea.Cmd { m.toggleFilter(f.key, v); return nil },
			})
		}
	}
	return d
}

func (m *model) toggleFilter(key, value string) {
	keep, had := m.selectedHost()
	if old := m.filter[key]; containsFold(old, value) {
		m.filter[key] = slices.DeleteFunc(old, func(v string) bool { return strings.EqualFold(v, value) })
	} else {
		m.filter[key] = append(old, value)
	}
	if len(m.filter[key]) == 0 {
		delete(m.filter, key)
	}
	m.cursor[tabHosts], m.offset[tabHosts] = 0, 0
	if had {
		m.selectHost(keep.Name)
	}
	m.clamp()
	m.saveView()
}

// filterText describes the active filter in the order of the menu.
func (m *model) filterText() string {
	var parts []string
	for _, f := range m.fields() {
		var values []string
		for _, v := range m.filter[f.key] {
			values = append(values, valueLabel(f.key, v))
		}
		if len(values) > 0 {
			parts = append(parts, f.name+": "+strings.Join(values, ", "))
		}
	}
	return strings.Join(parts, "   ")
}

// valueLabel translates the only value that is a text of ssc.
func valueLabel(key, value string) string {
	if key == "jump" && value == noJump {
		return i18n.T("direct")
	}
	return value
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(o string) bool { return strings.EqualFold(o, s) })
}

func compareFold(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
