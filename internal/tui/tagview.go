package tui

import (
	"cmp"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/search"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

// The view for tags has all that are in use, with their hosts in the next column. A tag only
// exists as long as something has it, so a new one goes to some hosts at once.

// tagRow is a tag and where it comes from.
type tagRow struct {
	text     string
	hosts    []int // all that have it in the end, in their order
	own      int   // how many of the hosts have it from the user
	patterns []int
	lists    []string
}

// tagRows are the tags of all hosts and patterns.
func (m *model) tagRows() []tagRow {
	if m.survey == nil {
		return nil
	}
	if m.drawing == nil {
		return m.readTags()
	}
	if m.drawing.tags == nil {
		m.drawing.tags = m.readTags()
	}
	return m.drawing.tags
}

func (m *model) readTags() []tagRow {
	var out []tagRow
	places := map[string]int{}
	row := func(text string) *tagRow {
		key := strings.ToLower(text)
		at, known := places[key]
		if !known {
			at = len(out)
			places[key], out = at, append(out, tagRow{text: text})
		}
		return &out[at]
	}
	for i := range m.survey.Hosts {
		for _, t := range m.tagsOf(i) {
			r := row(t)
			r.hosts = append(r.hosts, i)
		}
		for _, t := range m.ownTags(i) { // also one that a list overrides
			if r := row(t); !m.repeats[i] {
				r.own++
			}
		}
	}
	if m.tags != nil {
		for p, b := range m.survey.Patterns {
			for _, t := range m.tags.Get([]string{b.Title()}) {
				r := row(t)
				r.patterns = append(r.patterns, p)
			}
		}
	}
	for _, l := range m.lists.all {
		for _, h := range l.used.Hosts {
			for _, t := range h.Tags {
				if at, known := places[strings.ToLower(t)]; known && !slices.Contains(out[at].lists, l.source.Name) {
					out[at].lists = append(out[at].lists, l.source.Name)
				}
			}
		}
	}
	order := m.tagOrder()
	slices.SortFunc(out, func(a, b tagRow) int { return order(a.text, b.text) })
	return out
}

// mine reports whether the user has set the tag somewhere, and not only a list.
func (r tagRow) mine() bool { return r.own > 0 || len(r.patterns) > 0 }

func (r tagRow) source() string {
	var out []string
	if r.mine() {
		out = append(out, i18n.T("your own"))
	}
	return strings.Join(append(out, r.lists...), ", ")
}

// countHosts is how many of some hosts the host list shows.
func (m *model) countHosts(hosts []int) int {
	n := 0
	for _, i := range hosts {
		if !m.repeats[i] && m.hostListed(i) {
			n++
		}
	}
	return n
}

func (m *model) describeTag(r tagRow, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) {
	t := tags.Parse(r.text)
	field(i18n.T("Group"), t.Group, draw.TagStyle(t))
	many := i18n.T("several for each host")
	if t.Scoped {
		many = i18n.T("one for each host")
	}
	field(i18n.T("Values"), when(t.Group != "", many), draw.Base)
	title(draw.IconTag, i18n.T("Set by"))
	field(i18n.T("You"), when(r.own > 0, i18n.Count(r.own, "%d host", "%d hosts", r.own)), draw.Base)
	patterns := make([]string, len(r.patterns))
	for i, p := range r.patterns {
		patterns[i] = m.survey.Patterns[p].Title()
	}
	field(i18n.T("Patterns"), strings.Join(patterns, ", "), draw.Base)
	field(i18n.T("Lists"), strings.Join(r.lists, ", "), draw.Base)
	if m.isProduction(r.text) {
		add("")
		add(draw.Warn.Render(i18n.T("It marks production systems.")))
	}
}

func (m *model) selectedTag() (tagRow, bool) {
	i, ok := m.selected()
	if !ok || m.tab != tabTags {
		return tagRow{}, false
	}
	return m.tagRows()[i], true
}

func (m *model) tagCommand(name string) tea.Cmd {
	r, ok := m.selectedTag()
	switch {
	case name == "enter" && ok:
		m.toColumn(tabHosts)
		return nil
	case !slices.Contains([]string{"n", "e", "D", "t"}, name), !ok && name != "n":
		return nil
	case m.tags == nil:
		m.say(m.tagsErr, true)
		return nil
	case (name == "e" || name == "D") && !r.mine():
		m.say(i18n.Tf("%s comes from the list %s, please change it there: 7, then e.", r.text, strings.Join(r.lists, ", ")), true)
		return nil
	}
	switch name {
	case "n":
		m.prompt = newPrompt(i18n.T("New tag:"), "", m.suggestTags(m.allTags()), func(text string) tea.Cmd {
			if text = strings.TrimSpace(text); !tags.Valid(text) {
				m.prompt.err = i18n.T("A tag is Name, Group:Name or Group::Value, without a comma")
				return nil
			}
			m.prompt = nil
			m.giveTag(text)
			return nil
		})
		m.prompt.enter, m.prompt.advice = i18n.T("choose the hosts"), m.tagAdvice
	case "e":
		m.prompt = newPrompt(i18n.Tf("Edit tag %s:", r.text), r.text, m.suggestTags([]string{r.text}), func(text string) tea.Cmd {
			m.renameTag(r, strings.TrimSpace(text))
			return nil
		})
		spell := m.tagSpelling()
		if len(r.lists) == 0 { // The tag changes everywhere, so only the spelling of the others counts.
			spell = m.tagSpelling(r.text)
		}
		m.prompt.advice = func(text string) string { return adviseSpelling(text, spell) }
	case "D":
		m.askDeleteTag(r)
	case "t":
		m.giveTag(r.text)
	}
	return nil
}

// elsewhere counts what has a tag without being in this SSH config. The file is the same for
// every config, so a change is for these as well.
func (m *model) elsewhere(text string) int {
	return len(slices.DeleteFunc(m.tags.Using(text), func(name string) bool {
		return slices.ContainsFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return containsFold(h.Names(), name) }) ||
			slices.ContainsFunc(m.survey.Patterns, func(b sshconfig.Block) bool { return strings.EqualFold(b.Title(), name) })
	}))
}

// renameTag gives a tag another text wherever the user has set it. It asks first if that
// cannot be told apart afterwards from what was there before.
func (m *model) renameTag(r tagRow, text string) {
	if !tags.Valid(text) {
		m.prompt.err = i18n.T("A tag is Name, Group:Name or Group::Value, without a comma")
		return
	}
	m.prompt = nil
	if text == r.text {
		return
	}
	var notes []string
	if !strings.EqualFold(text, r.text) && slices.ContainsFunc(m.tagRows(), func(o tagRow) bool { return strings.EqualFold(o.text, text) }) {
		notes = append(notes, i18n.Tf("%s exists already, so both become one tag.", text))
	}
	if others, n := m.tags.Conflicts(r.text, text); n > 0 {
		notes = append(notes, i18n.Count(n, "%[2]s excludes %[3]s, which %[1]d host loses.", "%[2]s excludes %[3]s, which %[1]d hosts lose.", n, text, strings.Join(others, ", ")))
	}
	if len(notes) == 0 {
		m.changeTag(r, text)
		return
	}
	if m.marksProduction(r.text, text) {
		notes = append(notes, i18n.Tf("%s then marks production systems, too.", text))
	}
	yes := i18n.T("Rename")
	m.openMenu(&menu{title: i18n.Tf("Rename %s to %s?", r.text, text), dialog: true, items: []menuItem{
		cancelItem(),
		{label: yes, enter: yes, run: func() tea.Cmd { m.changeTag(r, text); return nil }},
		{heading: true},
	}})
	m.addTagNotes(notes)
}

// marksProduction reports whether a new text has to join the tags for production systems.
// Otherwise the hosts would silently lose the extra question.
func (m *model) marksProduction(old, text string) bool {
	return text != "" && m.isProduction(old) && !m.isProduction(text)
}

func (m *model) addTagNotes(notes []string) {
	var lines []string
	for _, n := range notes {
		lines = append(lines, draw.WrapWords(sshconfig.Clean(n), menuWidth)...)
	}
	m.addNotes(lines)
}

func (m *model) askDeleteTag(r tagRow) {
	yes := i18n.T("Delete")
	m.openMenu(&menu{title: i18n.Tf("Really delete %s?", r.text), dialog: true, items: []menuItem{
		cancelItem(),
		{label: yes, enter: yes, run: func() tea.Cmd { m.changeTag(r, ""); return nil }},
		{heading: true},
	}})
	var notes []string
	if r.own > 0 {
		notes = append(notes, i18n.Count(r.own, "%d host loses it. The host itself stays.", "%d hosts lose it. The hosts themselves stay.", r.own))
	}
	if n := len(r.patterns); n > 0 {
		notes = append(notes, i18n.Count(n, "%d pattern loses it, and with it all its hosts.", "%d patterns lose it, and with them all their hosts.", n))
	}
	if n := m.elsewhere(r.text); n > 0 {
		notes = append(notes, i18n.Count(n, "So does %d entry that is not in this SSH config.", "So do %d entries that are not in this SSH config.", n))
	}
	if len(r.lists) > 0 {
		notes = append(notes, i18n.Tf("It stays where the list %s sets it.", strings.Join(r.lists, ", ")))
	}
	m.addTagNotes(notes)
}

// changeTag renames a tag, or deletes it without a text: for hosts, patterns, the archive and
// in the settings. What marks production systems goes on doing so.
func (m *model) changeTag(r tagRow, text string) {
	var changes []edit.FileChange
	change := func(path string, do func() error) bool {
		var err error
		changes = append(changes, watching(path, func() { err = m.writing.do(do) })...)
		if err != nil {
			m.say(i18n.Tf("The tags could not be saved: %v", err), true)
		}
		return err == nil
	}
	// The settings come first: the user may have written them in a way that ssc cannot change.
	production := m.marksProduction(r.text, text)
	if text != "" && m.settings != "" && (production || containsFold(m.own.SuggestedTags, r.text)) {
		ok := change(m.settings, func() error {
			if production {
				if err := config.AddProductionTag(m.settings, text); err != nil {
					return err
				}
			}
			return config.RenameSuggestedTag(m.settings, r.text, text)
		})
		own, err := config.Load(m.settings)
		if m.own.SuggestedTags, m.own.ProductionTags = own.SuggestedTags, own.ProductionTags; err != nil {
			m.settingsErr = oneLine(err.Error())
		}
		if !ok {
			return
		}
	}
	ok := change(m.tagFile, func() error { return m.tags.Rename(r.text, text) })
	if s := m.archive.store; ok && s != nil && s.Uses(r.text) {
		change(m.archive.path, func() error {
			return s.ChangeTags(func(list []string) ([]string, error) { return tags.Renamed(list, r.text, text) })
		})
		m.openArchive()
	}
	if !ok {
		return
	}
	m.toTag(cmp.Or(text, r.text))
	done := i18n.Tf("%s deleted", r.text)
	if text != "" {
		done = i18n.Tf("%s is now %s", r.text, text)
	}
	if production {
		done += " " + i18n.T("and marks production systems as well")
	}
	if len(r.lists) > 0 {
		done += ", " + i18n.Tf("but not in the list %s", strings.Join(r.lists, ", "))
	}
	m.sayDone(done, changes)
}

// toTag puts the cursor on a tag, or leaves it at its place if that is not shown.
func (m *model) toTag(text string) {
	m.as(tabTags, func() {
		rows := m.tagRows()
		if at := slices.IndexFunc(m.visible(tabTags), func(i int) bool { return strings.EqualFold(rows[i].text, text) }); at >= 0 {
			m.cursor[tabTags] = at
		}
		m.clamp()
	})
	m.followGroup()
}

// tagTarget is a host or a pattern that can get a tag.
type tagTarget struct {
	names []string
	note  string // the value of the same group that it has now
	fixed string // why it has the tag, or cannot have it, without the user
	had   bool
	on    bool
}

// giftNames is the room for the names in front of what ssc says about them.
const giftNames = 24

// tagGift is the menu that gives a tag to hosts and patterns.
type tagGift struct {
	tag      string
	hosts    []tagTarget
	patterns []tagTarget
	query    string
	search   bool // the letters are text for the search
}

func (m *model) giveTag(text string) {
	g := &tagGift{tag: text}
	t := tags.Parse(text)
	sibling := func(list []string) string {
		at := slices.IndexFunc(list, func(o string) bool {
			p := tags.Parse(o)
			return t.Scoped && p.Scoped && strings.EqualFold(p.Group, t.Group) && !strings.EqualFold(o, text)
		})
		if at < 0 {
			return ""
		}
		return list[at]
	}
	for _, i := range m.hosts() {
		names := m.survey.Hosts[i].Names()
		own := m.tags.Get(names)
		target := tagTarget{names: names, had: containsFold(own, text), note: sibling(m.tagsOf(i))}
		fromLists, _ := hostlist.JoinTags(m.listTags(i), nil)
		switch conflict := m.listConflict(names, text); {
		case target.had:
		case containsFold(fromLists, text):
			target.fixed = i18n.T("from a list")
		case conflict != "":
			target.fixed = i18n.Tf("a list sets %s", conflict)
		case containsFold(m.tagsOf(i), text):
			target.fixed = i18n.T("from a pattern")
		}
		target.on = target.had
		g.hosts = append(g.hosts, target)
	}
	slices.SortStableFunc(g.hosts, func(a, b tagTarget) int { return natural.Compare(a.names[0], b.names[0]) })
	for p, b := range m.survey.Patterns {
		if _, known := m.appliesTo(p); !known {
			continue
		}
		own := m.tags.Get([]string{b.Title()})
		had := containsFold(own, text)
		g.patterns = append(g.patterns, tagTarget{names: []string{b.Title()}, had: had, on: had, note: sibling(own)})
	}
	m.showGift(g, 0)
}

func (m *model) showGift(g *tagGift, cursor int) {
	d := &menu{title: i18n.Tf("Give %s to", g.tag), enter: i18n.T("save"), cursor: cursor}
	again := func() { m.showGift(g, m.menu.cursor) }
	find := search.New(g.query, nil)
	var shown []*tagTarget
	width := 0
	for _, t := range g.hosts {
		width = max(width, min(giftNames, lipgloss.Width(sshconfig.Clean(t.names[0]))))
	}
	add := func(title string, list []tagTarget) {
		first := len(d.items)
		for i := range list {
			t := &list[i]
			if !find.Finds(search.Row{Text: strings.Join(t.names, "\n")}) {
				continue
			}
			label := sshconfig.Clean(t.names[0])
			if t.fixed+t.note != "" {
				label += strings.Repeat(" ", max(0, width-lipgloss.Width(label))) + "  "
			}
			if t.fixed != "" {
				d.items = append(d.items, menuItem{label: noMarker + strings.Repeat(" ", lipgloss.Width(pickMark(false))) + label + sshconfig.Clean(t.fixed), heading: true})
				continue
			}
			if t.note != "" {
				label += sshconfig.Clean(when(t.on, i18n.Tf("instead of %s", t.note)) + when(!t.on, t.note))
			}
			shown = append(shown, t)
			d.items = append(d.items, toggle(t.on, label, func() tea.Cmd {
				t.on = !t.on
				again()
				return nil
			}))
		}
		if len(d.items) > first {
			d.items = slices.Insert(d.items, first, menuItem{label: title, heading: true})
		}
	}
	add(i18n.T("Hosts"), g.hosts)
	add(i18n.T("Patterns"), g.patterns)
	picked, all := 0, 0
	for _, t := range slices.Concat(g.hosts, g.patterns) {
		if t.fixed == "" {
			if all++; t.on {
				picked++
			}
		}
	}
	line := i18n.Tf("%d of %d selected", picked, all)
	if g.search || g.query != "" {
		line += "   " + i18n.Tf("Search: %s", g.query+when(g.search, "█"))
	}
	if len(d.items) == 0 {
		d.items = []menuItem{{label: noMarker + i18n.T("no host fits"), heading: true}}
	}
	d.items = slices.Insert(d.items, 0, menuItem{label: line, heading: true})
	d.next = func() tea.Cmd { m.saveGift(g); return nil }
	d.keys = []menuKey{
		{key: 'a', text: i18n.T("select all or none"), run: func(int) {
			on := slices.ContainsFunc(shown, func(t *tagTarget) bool { return !t.on })
			for _, t := range shown {
				t.on = on
			}
			m.span = span{}
			m.showGift(g, d.cursor)
		}},
		{key: 's', text: i18n.T("search"), run: func(int) {
			g.search = true
			m.showGift(g, 0)
		}},
	}
	if g.search || g.query != "" {
		d.esc = i18n.T("clear")
	}
	if g.search {
		d.enter, d.keys, d.typing = i18n.T("to the list"), nil, true
	}
	d.other = func(key string) (tea.Cmd, bool) {
		switch {
		case key == "esc" && (g.search || g.query != ""):
			g.search, g.query = false, ""
		case key == "/" && !g.search:
			g.search = true
		case !g.search || slices.Contains([]string{"up", "down", "pgup", "pgdown", "shift+up", "shift+down"}, key):
			return nil, false
		case key == "enter":
			g.search = false
			again()
			return nil, true
		default:
			g.query = editText(g.query, typedKey(key), key)
		}
		m.showGift(g, 0)
		return nil, true
	}
	m.openMenu(d)
}

// saveGift saves all changes at once, so that one Ctrl+Z takes them back.
func (m *model) saveGift(g *tagGift) {
	var entries []tags.Entry
	given, taken, had := 0, 0, 0
	for _, t := range slices.Concat(g.hosts, g.patterns) {
		if t.had {
			had++
		}
		if t.on == t.had {
			continue
		}
		list := m.tags.Get(t.names)
		if t.on {
			list, _ = tags.Add(list, g.tag, true) // it is valid, see the question for it
			given++
		} else {
			list = tags.Remove(list, g.tag)
			taken++
		}
		entries = append(entries, tags.Entry{Names: t.names, Tags: list})
	}
	if len(entries) == 0 {
		if had == 0 {
			m.say(i18n.T("Nothing is selected, the space key does that"), false)
			return
		}
		m.menu = nil
		return
	}
	var err error
	changes := watching(m.tagFile, func() { err = m.writing.do(func() error { return m.tags.SetAll(entries) }) })
	if err != nil {
		m.say(i18n.Tf("The tags could not be saved: %v", err), true)
		return
	}
	m.menu = nil
	m.toTag(g.tag)
	var done []string
	if given > 0 {
		done = append(done, i18n.Tf("given to %d", given))
	}
	if taken > 0 {
		done = append(done, i18n.Tf("taken from %d", taken))
	}
	m.sayDone(g.tag+": "+strings.Join(done, ", "), changes)
}
