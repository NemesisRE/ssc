package tui

import (
	"errors"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

// markedHosts returns the rows of the selected hosts in the list of hosts, as markedRows.
func (m *model) markedHosts() (rows []int, hidden int) {
	if m.tab != tabHosts {
		return nil, 0
	}
	return m.markedRows()
}

// markedRows returns the selected rows that are on the screen, and the number of those
// that search or filter hide. Nothing changes a host that is hidden.
func (m *model) markedRows() (rows []int, hidden int) {
	if m.survey == nil || !m.marking() {
		return nil, 0
	}
	for _, i := range m.visible(m.tab) {
		if m.isMarked(i) {
			rows = append(rows, i)
		}
	}
	return rows, len(m.marked()) - len(rows)
}

// marked has the selected rows of the current view, by markKey.
func (m *model) marked() map[string]bool { return m.marks[m.tab] }

// markKey names a row, also after others have come or gone.
func (m *model) markKey(t tab, row int) string {
	switch t {
	case tabCleanup:
		return m.cleanup.rows[row].key()
	case tabArchive:
		return m.archive.hosts[row].ID()
	}
	return m.survey.Hosts[row].Name
}

func (m *model) isMarked(row int) bool { return m.marking() && m.marked()[m.markKey(m.tab, row)] }

// marking reports whether the list has boxes. It has none before the first selection,
// because most of the time only one host matters.
func (m *model) marking() bool { return m.tab.marks() && len(m.marked()) > 0 }

func (m *model) markRow(row int) {
	key := m.markKey(m.tab, row)
	if m.marked()[key] {
		delete(m.marked(), key)
		return
	}
	if m.marks == nil {
		m.marks = map[tab]map[string]bool{}
	}
	if m.marked() == nil {
		m.marks[m.tab] = map[string]bool{}
	}
	m.marked()[key] = true
}

func (m *model) clearMarks() {
	delete(m.marks, m.tab)
	m.span = span{}
}

// markAll selects all rows on the screen, or none of them if they all are.
func (m *model) markAll() {
	rows := m.visible(m.tab)
	marked, _ := m.markedRows()
	for _, i := range rows {
		if len(marked) == len(rows) || !m.isMarked(i) {
			m.markRow(i)
		}
	}
}

// keepMarks forgets the selected rows that are gone. rows are all of the view.
func (m *model) keepMarks(t tab, rows []int) {
	if len(m.marks[t]) == 0 {
		return
	}
	left := map[string]bool{}
	for _, i := range rows {
		if key := m.markKey(t, i); m.marks[t][key] {
			left[key] = true
		}
	}
	m.marks[t] = left
}

// markedText is the number of selected rows, for the line of the search.
func (m *model) markedText() string {
	if !m.marking() {
		return ""
	}
	rows, hidden := m.markedRows()
	text := i18n.Tf("%d selected", len(rows)+hidden)
	if hidden > 0 {
		text += ", " + i18n.Tf("%d of them hidden", hidden)
	}
	return text + "   "
}

// markedMenu is what Enter offers for the selected hosts.
func (m *model) markedMenu(rows []int) *menu {
	d := &menu{title: i18n.Count(len(rows), "%d host selected", "%d hosts selected", len(rows)), enter: i18n.T("run")}
	for _, a := range m.actions() {
		switch {
		case !a.many:
		case a.name == "M": // what Enter does with a single host comes first
			d.items = slices.Insert(d.items, 0, m.actionItem(a))
		default:
			d.items = append(d.items, m.actionItem(a))
		}
	}
	d.items = append(d.items, menuItem{label: i18n.T("clear the selection"), run: func() tea.Cmd { m.clearMarks(); return nil }})
	return d
}

func (m *model) hostsAt(rows []int) (out []sshconfig.Host) {
	for _, i := range rows {
		out = append(out, m.survey.Hosts[i])
	}
	return out
}

// common returns the value that all hosts have, or says that they differ.
func common(rows []int, value func(row int) string) (string, bool) {
	first := value(rows[0])
	for _, i := range rows[1:] {
		if value(i) != first {
			return i18n.T("different"), false
		}
	}
	return first, true
}

func lockField(in *input) {
	in.locked = true
	in.removes = false
	in.hint = i18n.T("different")
	in.note = i18n.T("The selected hosts have different values here, so this option cannot be changed for all of them.")
}

// unchanged is the hint of a field for several hosts.
func unchanged(value string) string {
	if value == "" {
		return i18n.T("unchanged")
	}
	return i18n.Tf("unchanged (%s)", value)
}

// manyForm changes the settings of several hosts that share the same value.
func (m *model) manyForm(rows []int, hidden int) tea.Cmd {
	hosts, e := m.hostsAt(rows), m.editor()
	info := i18n.T("Only the fields that you fill in are changed. Backspace in an empty field removes the value, so that your patterns provide it.")
	if hidden > 0 {
		info += " " + stayText(hidden)
	}
	f := &form{title: i18n.Count(len(rows), "Edit %d host", "Edit %d hosts", len(rows)), info: info}
	add := func(label, value string, same bool) *input {
		in := newInput(label, unchanged(value), "")
		in.removes = true
		if !same {
			lockField(in)
		}
		f.fields = append(f.fields, in)
		return in
	}
	settings := func(i int) sshconfig.Settings { return m.survey.Settings[i] }
	keys := []string{"ProxyJump", "User", "Port", "IdentityFile"}
	jumpVal, jumpSame := common(rows, func(i int) string { return jumpLabel(settings(i)) })
	suggest(add(i18n.T("Jump host"), jumpVal, jumpSame), m.suggestJumps())
	userVal, userSame := common(rows, func(i int) string { return settings(i).User })
	add(i18n.T("User"), userVal, userSame)
	portVal, portSame := common(rows, func(i int) string { return settings(i).Port })
	add(i18n.T("Port"), portVal, portSame)
	keyVal, keySame := common(rows, func(i int) string {
		for _, b := range e.Blocks(m.survey.Hosts[i])[:min(1, len(e.Blocks(m.survey.Hosts[i])))] {
			for _, o := range b.Options {
				if strings.EqualFold(o.Key, "IdentityFile") {
					return o.Value
				}
			}
		}
		return "" // the names that ssh tries by itself say nothing
	})
	suggest(add(i18n.T("Key file"), keyVal, keySame), suggestKeys())
	values := slices.Clone(f.fields)
	moreVal, moreSame := common(rows, func(i int) string {
		blocks := e.Blocks(m.survey.Hosts[i])
		if len(blocks) == 0 {
			return ""
		}
		v, err := e.Read(m.ctx, blocks[0])
		if err != nil {
			return ""
		}
		return newOptions(v.More, nil, nil).opts.text()
	})
	if !moreSame {
		moreVal = ""
	}
	// Unlike in the other fields, the options that all have are there to be changed.
	moreIn := newOptions(moreVal, nil, m.knownOptions())
	moreIn.opts.many = true
	if !moreSame {
		moreIn.opts.differ = &input{}
		lockField(moreIn.opts.differ)
	}
	for _, in := range moreIn.opts.choices {
		val, same := common(rows, func(i int) string { return settings(i).Options[strings.ToLower(in.label)] })
		in.hint = val
		in.choices, in.keeps = append([]string{""}, in.choices...), true
		if !same {
			lockField(in)
		}
		keys, values = append(keys, in.label), append(values, in)
	}
	f.fields = append(f.fields, moreIn)

	var tagsIn, networkIn *input
	var networkValues []string
	if m.tags != nil {
		val, same := common(rows, func(i int) string {
			list := slices.Clone(m.tags.Get(m.survey.Hosts[i].Names()))
			slices.SortFunc(list, m.tagOrder())
			return strings.Join(list, ", ")
		})
		var short strings.Builder
		for _, p := range formTagPieces(splitTags(val), formTags) {
			short.WriteString(p.Text)
		}
		tagsIn = add(i18n.T("Tags"), short.String(), same)
		if same {
			tagsIn.note = i18n.T("Separated by commas, e.g. ENV::prod, SVC:web.")
			tagsIn.suggest = func() []string { return m.suggestTags(nil) }
		}
	}
	if m.networks.store != nil {
		_, same := common(rows, func(i int) string {
			return strings.ToLower(m.networks.store.HostNetwork(m.survey.Hosts[i].Names()))
		})
		current := ""
		if same {
			current = m.networks.store.HostNetwork(m.survey.Hosts[rows[0]].Names())
		}
		labels, values := m.networkChoices(current)
		networkChoices := append([]string{""}, labels...)
		networkValues = append([]string{""}, values...)
		networkIn = &input{label: i18n.T("Network"), choices: networkChoices, keeps: true, dropdown: true, note: i18n.T("The VPN or LAN that is needed to reach this host.")}
		if same {
			networkIn.hint = labels[slices.IndexFunc(values, func(o string) bool { return strings.EqualFold(o, current) })]
		} else {
			lockField(networkIn)
		}
		f.fields = append(f.fields, networkIn)
	}

	readTags := func() ([]string, error) {
		if tagsIn == nil || tagsIn.removed {
			return nil, nil
		}
		var have []string
		for _, i := range rows {
			have = append(have, m.ownTags(i)...)
		}
		return m.parseTags(tagsIn.value(), have)
	}
	read := func() (changes []edit.Setting, tagsChanged, networkChanged bool) {
		for i, key := range keys {
			in := values[i]
			if in.locked {
				continue
			}
			value := strings.TrimSpace(in.value())
			if in.choices != nil {
				value = in.choices[in.chosen]
			}
			if in.removed || value != "" || in.choices != nil && in.chosen > 0 {
				changes = append(changes, edit.Setting{Key: key, Value: value})
			}
		}
		if text := moreIn.opts.text(); text != moreIn.opts.was {
			changes = append(changes, edit.Setting{Key: edit.MoreKey, Value: text})
		}
		tagsChanged = tagsIn != nil && !tagsIn.locked && (tagsIn.removed || strings.TrimSpace(tagsIn.value()) != "")
		networkChanged = networkIn != nil && !networkIn.locked && networkIn.chosen > 0
		return changes, tagsChanged, networkChanged
	}
	f.read = func() func() (*edit.Plan, error) {
		changes, tagsChanged, networkChanged := read()
		var tagErr error
		if tagsChanged {
			_, tagErr = readTags()
		}
		return func() (*edit.Plan, error) {
			if tagErr != nil {
				return nil, tagErr
			}
			if len(changes) == 0 && !tagsChanged && !networkChanged {
				return nil, errNothing
			}
			if len(changes) == 0 {
				return &edit.Plan{}, nil
			}
			p, skipped, err := e.EditHosts(m.ctx, hosts, changes)
			if err == nil && !tagsChanged && !networkChanged {
				err = whyNothing(p, skipped)
			}
			return p, err
		}
	}
	here := &menu{title: f.title, open: func() tea.Cmd { return m.openForm(f) }}
	f.then = func() tea.Cmd {
		changes, tagsChanged, networkChanged := read()
		var (
			p       = &edit.Plan{}
			skipped []edit.Skipped
			err     error
		)
		if len(changes) > 0 {
			p, skipped, err = e.EditHosts(m.ctx, hosts, changes)
		}
		n := len(hosts)
		if !tagsChanged && !networkChanged {
			n = len(hosts) - len(skipped)
		}
		saved := func() string {
			var saveErr string
			if tagsChanged && m.tags != nil {
				if wantTags, parseErr := readTags(); parseErr == nil {
					entries := make([]tags.Entry, len(hosts))
					for i, h := range hosts {
						entries[i] = tags.Entry{Names: h.Names(), Tags: wantTags}
					}
					if err := m.tags.SetAll(entries); err != nil {
						saveErr = i18n.Tf("The tags could not be saved: %v", err)
					}
				}
			}
			if networkChanged && m.networks.store != nil {
				wantNetwork := networkValues[networkIn.chosen]
				entries := make([]network.HostEntry, len(hosts))
				for i, h := range hosts {
					entries[i] = network.HostEntry{Names: h.Names(), Network: wantNetwork}
				}
				if err := m.networks.store.SetAllHostNetworks(entries); err != nil {
					saveErr = i18n.Tf("The networks could not be saved: %v", err)
				}
			}
			if saveErr != "" {
				return saveErr
			}
			return i18n.Count(n, "%d host saved", "%d hosts saved", n)
		}
		title := i18n.Count(n, "Change %d host?", "Change %d hosts?", n)
		var cmd tea.Cmd
		if !tagsChanged && !networkChanged {
			cmd = m.confirmMany(title, i18n.T("Save"), p, skipped, hidden, err, saved)
		} else {
			cmd = m.confirm(title, i18n.T("Save"), p, err, saved)
			if err == nil {
				var notes []string
				if hidden > 0 {
					notes = append(notes, stayText(hidden))
				}
				if tagsChanged {
					wantTags, _ := readTags()
					val := i18n.T("none")
					if len(wantTags) > 0 {
						val = strings.Join(wantTags, ", ")
					}
					notes = append(notes, i18n.T("Tags")+": "+val)
				}
				if networkChanged {
					notes = append(notes, i18n.T("Network")+": "+networkIn.choices[networkIn.chosen])
				}
				if len(changes) > 0 && len(skipped) > 0 {
					notes = append(notes, i18n.T("These stay as they are:"))
					for _, line := range skippedLines(skipped) {
						notes = append(notes, "  "+line)
					}
				}
				m.addNotes(notes)
			}
		}
		if m.menu != nil {
			m.menu.back = here
		}
		return cmd
	}
	return m.openForm(f)
}

var errNothing = i18n.Error("There is nothing to change yet.")

// stayText says what happens to selected hosts that are not on the screen.
func stayText(hidden int) string {
	return i18n.Count(hidden, "%d selected host is hidden by search or filter and stays as it is.", "%d selected hosts are hidden by search or filter and stay as they are.", hidden)
}

// confirmMany is the question before a change of several hosts, with everything that it
// leaves out.
func (m *model) confirmMany(title, yes string, p *edit.Plan, skipped []edit.Skipped, hidden int, err error, saved func() string) tea.Cmd {
	if err == nil {
		err = whyNothing(p, skipped)
	}
	cmd := m.confirm(title, yes, p, err, saved)
	if err != nil {
		return cmd
	}
	var notes []string
	if hidden > 0 {
		notes = append(notes, stayText(hidden))
	}
	if len(skipped) > 0 {
		notes = append(notes, i18n.T("These stay as they are:"))
		for _, line := range skippedLines(skipped) {
			notes = append(notes, "  "+line)
		}
	}
	m.addNotes(notes)
	return cmd
}

// addNotes writes lines between the answers of an open question and what it is about.
func (m *model) addNotes(lines []string) {
	if len(lines) == 0 {
		return
	}
	notes := make([]menuItem, 0, len(lines)+1)
	for _, l := range lines {
		notes = append(notes, menuItem{label: sshconfig.Clean(l), heading: true})
	}
	m.menu.items = slices.Insert(m.menu.items, 3, append(notes, menuItem{heading: true})...)
}

// whyNothing explains a plan without a change.
func whyNothing(p *edit.Plan, skipped []edit.Skipped) error {
	switch {
	case len(p.Changes) > 0:
		return nil
	case len(skipped) > 0:
		return errors.New(skipped[0].Name + ": " + skipped[0].Why)
	}
	return errNothing
}

// skippedLines groups the hosts by the reason, which is often the same for many.
func skippedLines(skipped []edit.Skipped) []string {
	const width = 56 // fits into a question
	var reasons, out []string
	for _, s := range skipped {
		if !slices.Contains(reasons, s.Why) {
			reasons = append(reasons, s.Why)
		}
	}
	for _, why := range reasons {
		out = append(out, oneLine(why))
		line := ""
		for _, s := range skipped {
			switch {
			case s.Why != why:
				continue
			case line != "" && len(line)+len(s.Name) > width:
				out, line = append(out, "  "+line+","), s.Name
			case line != "":
				line += ", " + s.Name
			default:
				line = s.Name
			}
		}
		out = append(out, "  "+line)
	}
	return out
}

func (m *model) askDeleteHosts(rows []int, hidden int) tea.Cmd {
	hosts := m.hostsAt(rows)
	p, skipped, err := m.editor().DeleteHosts(m.ctx, hosts)
	n := len(hosts) - len(skipped)
	return m.confirmMany(i18n.Count(n, "Really delete %d host?", "Really delete %d hosts?", n), i18n.T("Delete"), p, skipped, hidden, err, func() string {
		var gone []tags.Entry
		deleted := slices.DeleteFunc(slices.Clone(hosts), func(h sshconfig.Host) bool {
			return slices.ContainsFunc(skipped, func(s edit.Skipped) bool { return s.Name == h.Name })
		})
		for _, h := range deleted {
			if m.tags != nil && len(m.tags.Get(h.Names())) > 0 {
				gone = append(gone, tags.Entry{Names: h.Names()})
			}
		}
		if len(gone) > 0 {
			if err := m.tags.SetAll(gone); err != nil {
				return i18n.Tf("The tags could not be saved: %v", err)
			}
		}
		if text := m.dropNetworksAndFavorites(deleted); text != "" {
			return text
		}
		return i18n.Count(n, "%d host deleted", "%d hosts deleted", n)
	})
}

// manyTags lists the tags of several hosts, with the number of those that have it. Enter
// gives a tag to all of them.
func (m *model) manyTags(rows []int, hidden int) *menu {
	hosts := m.hostsAt(rows)
	var list []string
	have := map[string]int{}
	for _, i := range rows {
		for _, t := range m.ownTags(i) {
			if !containsFold(list, t) {
				list = append(list, t)
			}
			have[strings.ToLower(t)]++
		}
	}
	slices.SortFunc(list, m.tagOrder())
	d := &menu{title: i18n.Count(len(rows), "Tags of %d host", "Tags of %d hosts", len(rows)), enter: i18n.T("set for all")}
	create := func() {
		var all []string // those that nobody needs any more
		for _, t := range list {
			if have[strings.ToLower(t)] == len(rows) {
				all = append(all, t)
			}
		}
		m.prompt = newPrompt(i18n.Count(len(rows), "Tag for %d host:", "Tag for %d hosts:", len(rows)), "", m.suggestTags(all), func(text string) tea.Cmd {
			m.tagHosts(hosts, m.spellTag(strings.TrimSpace(text), list), false)
			return nil
		})
	}
	d.keys = []menuKey{{key: 'n', text: i18n.T("new tag"), run: func(int) { create() }}}
	if len(list) == 0 {
		d.items = []menuItem{{label: i18n.T("No tags yet"), run: func() tea.Cmd { create(); return nil }}}
		d.same = 'n'
	} else {
		d.keys = append(d.keys, menuKey{key: 'D', text: i18n.T("delete"), can: func(i int) bool { return i < len(list) }, run: func(i int) {
			var entries []tags.Entry
			for _, h := range hosts {
				entries = append(entries, tags.Entry{Names: h.Names(), Tags: tags.Remove(m.tags.Get(h.Names()), list[i])})
			}
			m.saveAllTags(hosts, entries, i18n.Tf("Tag %s removed", list[i]))
		}})
	}
	for _, t := range list {
		label := t + " (" + i18n.Tf("%d of %d", have[strings.ToLower(t)], len(rows)) + ")"
		d.items = append(d.items, menuItem{label: label, run: func() tea.Cmd { m.tagHosts(hosts, t, false); return nil }})
	}
	if hidden > 0 {
		d.items = append(d.items, menuItem{label: stayText(hidden), heading: true})
	}
	return d
}

// tagHosts gives a tag to several hosts. It asks once before it replaces others that
// exclude the new one.
func (m *model) tagHosts(hosts []sshconfig.Host, text string, replace bool) {
	var entries []tags.Entry
	var fixed, others []string
	conflicts := 0
	for _, h := range hosts {
		if m.listConflict(h.Names(), text) != "" {
			fixed = append(fixed, h.Name)
			continue
		}
		list, err := tags.Add(m.tags.Get(h.Names()), text, replace)
		var conflict *tags.ConflictError
		switch {
		case errors.As(err, &conflict):
			conflicts++
			if !containsFold(others, conflict.Old) {
				others = append(others, conflict.Old)
			}
		case err != nil: // the same for every host
			m.prompt.err = i18n.T("A tag is Name, Group:Name or Group::Value, without a comma")
			return
		}
		entries = append(entries, tags.Entry{Names: h.Names(), Tags: list})
	}
	m.prompt = nil
	if conflicts > 0 {
		old := strings.Join(others, ", ")
		m.openMenu(&menu{
			title: i18n.Tf("Conflict: %s and %s exclude each other", text, old), dialog: true,
			items: []menuItem{
				cancelItem(),
				{label: i18n.Count(conflicts, "Replace %[2]s with %[3]s for %[1]d host", "Replace %[2]s with %[3]s for %[1]d hosts", conflicts, old, text), run: func() tea.Cmd {
					m.tagHosts(hosts, text, true)
					return nil
				}},
			},
		})
		return
	}
	done := i18n.Tf("Tag %s set", text)
	if len(fixed) > 0 {
		done += ", " + i18n.Tf("a list decides for %s", strings.Join(fixed, ", "))
	}
	m.saveAllTags(hosts, entries, done)
}

func (m *model) saveAllTags(hosts []sshconfig.Host, entries []tags.Entry, done string) {
	keep, had := m.selectedHost()
	at := 0
	if m.menu != nil {
		at = m.menu.cursor
	}
	var err error
	changes := watching(m.tagFile, func() { err = m.tags.SetAll(entries) })
	if err != nil {
		m.say(i18n.Tf("The tags could not be saved: %v", err), true)
		return
	}
	if had {
		m.selectHost(keep.Name)
	}
	m.clamp()
	// The filter may hide some of them now. A menu for the others would mislead.
	if rows, hidden := m.markedHosts(); len(rows) == len(hosts) {
		m.openMenu(m.manyTags(rows, hidden))
		m.menu.cursor = min(at, len(m.menu.items)-1)
	}
	m.sayDone(done, changes)
}
