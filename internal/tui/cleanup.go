package tui

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/archive"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostkeys"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
	"github.com/NemesisRE/ssc/internal/tags"
)

// The view for cleaning up suggests hosts that may be of no use any more. It only knows
// what ssc has seen, so it says why and never does anything by itself.

type (
	cleanup struct {
		rows    []suspect
		records map[string]state.Record // by reachTarget.target
		since   time.Time               // when ssc has begun to note connections
		keys    map[string][]string     // the saved host keys of each host
		turn    int
	}
	// suspect is a host that may be of no use any more, or the same as its twin.
	suspect struct {
		name, twinName string
		host, twin     int // in the survey, twin is -1 without one
		sameKey        bool
		silent, idle   bool
		record         state.Record
		last           time.Time // connection
		kept           bool      // the user wants it to stay
	}
	sameKeysMsg struct {
		turn int
		keys map[string][]string
	}
)

// The values of the filter for the reason.
const (
	whyField   = "why"
	whySilent  = "silent"
	whyIdle    = "idle"
	whyAddress = "address"
	whyKey     = "key"
	whyKept    = "kept"
)

func whyLabel(value string) string {
	switch value {
	case whySilent:
		return i18n.T("no answer")
	case whyIdle:
		return i18n.T("no connection")
	case whyAddress:
		return i18n.T("same address")
	case whyKey:
		return i18n.T("same host key")
	}
	return i18n.T("stays")
}

func (r suspect) isTwin() bool { return r.twin >= 0 }

func (r suspect) key() string { return r.name + "\n" + r.twinName }

// why lists the reasons, as values of the filter.
func (r suspect) why() []string {
	switch {
	case r.isTwin() && r.sameKey:
		return []string{whyKey}
	case r.isTwin():
		return []string{whyAddress}
	}
	var out []string
	if r.silent {
		out = append(out, whySilent)
	}
	if r.idle {
		out = append(out, whyIdle)
	}
	return out
}

// rank puts first what is the most likely to be of no use.
func (r suspect) rank() int {
	switch {
	case r.silent && r.idle:
		return 0
	case r.silent:
		return 1
	case r.isTwin() && !r.sameKey:
		return 2
	case r.idle:
		return 3
	}
	return 4 // cloned machines often share a host key
}

func (r suspect) pair(m *model) archive.Pair {
	p := archive.Pair{A: m.survey.Hosts[r.host].Names()}
	if r.isTwin() {
		p.B = m.survey.Hosts[r.twin].Names()
	}
	return p
}

// readRecords looks up what ssc has noted about the hosts, and compares them again.
func (m *model) readRecords() {
	if m.reach.history != "" {
		// Something has answered, even if it was no SSH server that wants to talk to us.
		m.cleanup.records = state.Records(m.reach.history, func(reason string) bool { return reason == reach.ErrHungUp.Error() })
	}
	m.cleanup.since = m.last.Since()
	m.findSuspects()
}

// readSameKeys finds out in the background which hosts have the same saved host key. That
// can take a moment, because a file may hide the names.
func (m *model) readSameKeys() tea.Cmd {
	if m.survey == nil {
		return nil
	}
	m.cleanup.turn++
	turn, survey := m.cleanup.turn, m.survey
	return func() tea.Msg {
		rows, _ := allKeys(survey) // the view of the host keys tells what is wrong with a file
		keys := map[string][]string{}
		for _, r := range rows {
			if r.Marker != "" || r.Pattern() {
				continue // it is meant for several machines
			}
			for _, h := range r.hosts {
				keys[h] = append(keys[h], hostkeys.Fingerprint(r.Key))
			}
		}
		return sameKeysMsg{turn: turn, keys: keys}
	}
}

func (m *model) gotSameKeys(msg sameKeysMsg) {
	if msg.turn == m.cleanup.turn {
		m.cleanup.keys = msg.keys
		m.findSuspects()
	}
}

// whereabouts is where a host is, whatever it is called and whoever logs in.
func (m *model) whereabouts(s sshconfig.Settings) string {
	jump := s.ProxyJump
	if b, known := m.bastion(jump); known { // it can have several names
		jump = b.Dest
	}
	if jump == noJump {
		jump = ""
	}
	proxy := s.ProxyCommand
	if proxy == noJump {
		proxy = ""
	}
	return strings.ToLower(s.HostName + " " + s.Port + " " + jump + " " + proxy)
}

// findSuspects works out the rows of the view.
func (m *model) findSuspects() {
	if m.survey == nil {
		return
	}
	key := m.suspectKey()
	m.cleanup.rows = append(m.unused(), m.twins()...)
	m.keepMarks(tabCleanup, m.rowsOf(tabCleanup))
	m.pruneFilter(tabCleanup)
	m.keepOn(tabCleanup, key)
	m.clamp()
}

// suspectKey names the row with the cursor, or "" in another view.
func (m *model) suspectKey() string {
	if i, ok := m.selected(); ok && m.tab == tabCleanup {
		return m.cleanup.rows[i].key()
	}
	return ""
}

// keepOn puts the cursor on a row again after others have come or gone.
func (m *model) keepOn(t tab, key string) {
	for pos, i := range m.visible(t) {
		if m.markKey(t, i) == key {
			m.cursor[t] = pos
		}
	}
}

// unused returns the hosts without an answer or a connection for a long time.
func (m *model) unused() []suspect {
	var out []suspect
	long := time.Duration(m.own.UnusedAfter()) * 24 * time.Hour
	now := m.now()
	for i, h := range m.survey.Hosts {
		s := m.survey.Settings[i]
		if m.repeats[i] || s.Err != nil {
			continue
		}
		r := suspect{name: h.Name, host: i, twin: -1, last: m.lastTime(i), record: m.cleanup.records[m.hostTargets(i)[0].target()]}
		r.silent = !r.record.Since.IsZero() && r.record.Until.Sub(r.record.Since) >= long && !r.last.After(r.record.Since)
		// ssc does not notice the connections through a jump host or the start of a tunnel,
		// and cannot blame a host for the time before it knew it.
		from := r.last
		if from.IsZero() && !m.cleanup.since.IsZero() {
			from = m.cleanup.since
			if first := r.record.First; first.After(from) {
				from = first
			}
		}
		r.idle = !from.IsZero() && now.Sub(from) >= long && len(s.Forwards) == 0 &&
			!slices.ContainsFunc(m.survey.Bastions, func(b sshconfig.Bastion) bool { return slices.ContainsFunc(h.Names(), b.Is) })
		if r.silent || r.idle {
			r.kept = m.archive.store != nil && m.archive.store.Kept(h.Names())
			out = append(out, r)
		}
	}
	return out
}

// twins returns the hosts that look like another one. Each host is there once, next to the
// first one that it looks like.
func (m *model) twins() []suspect {
	var out []suspect
	places, keys := map[string][]int{}, map[string][]int{}
	for i, h := range m.survey.Hosts {
		s := m.survey.Settings[i]
		if m.repeats[i] || s.Err != nil || s.HostName == "" || len(s.Forwards) > 0 { // a tunnel has to go to the same place
			continue
		}
		r := suspect{name: h.Name, host: i, twin: -1}
		look := func(others []int, sameKey bool) {
			for _, o := range others {
				if r.isTwin() && !r.kept {
					return
				}
				next := suspect{host: i, twin: o, sameKey: sameKey}
				if own := m.survey.Hosts[o]; sshconfig.IsListFile(h.File) && !sshconfig.IsListFile(own.File) {
					next.host, next.twin = o, i // only the user's own entry can go
				}
				next.name, next.twinName = m.survey.Hosts[next.host].Name, m.survey.Hosts[next.twin].Name
				next.last, next.record = m.lastTime(next.host), m.cleanup.records[m.hostTargets(next.host)[0].target()]
				p := next.pair(m)
				next.kept = m.archive.store != nil && m.archive.store.KeptPair(p.A, p.B)
				if !r.isTwin() || !next.kept {
					r = next
				}
			}
		}
		place := m.whereabouts(s)
		look(places[place], false)
		if !r.isTwin() {
			for _, k := range m.cleanup.keys[h.Name] {
				look(keys[k], true)
			}
		}
		if r.isTwin() {
			out = append(out, r)
		}
		places[place] = append(places[place], i)
		for _, k := range m.cleanup.keys[h.Name] {
			keys[k] = append(keys[k], i)
		}
	}
	return out
}

// toCleanUp counts the hosts of the user for the messages. That somebody has not used a
// host for a while is no news to them.
func (m *model) toCleanUp() int {
	n := 0
	for _, r := range m.cleanup.rows {
		if !r.kept && !r.sameKey && (r.silent || r.isTwin()) && !sshconfig.IsListFile(m.survey.Hosts[r.host].File) {
			n++
		}
	}
	return n
}

func (m *model) suspectCells(r suspect) []string {
	day := func(t time.Time) string {
		if t.IsZero() {
			return i18n.T("none known")
		}
		return i18n.Date(t)
	}
	parts := r.why()
	for i, w := range parts {
		parts[i] = whyLabel(w)
	}
	text := strings.Join(parts, ", ")
	switch {
	case r.isTwin() && r.sameKey:
		text = i18n.Tf("same host key as %s", r.twinName)
	case r.isTwin():
		text = i18n.Tf("same address as %s", r.twinName)
	}
	if r.kept {
		text = whyLabel(whyKept) + ": " + text
	}
	answer := i18n.T("never checked")
	if !r.record.First.IsZero() {
		answer = day(r.record.Answered)
	}
	return []string{r.name, text, answer, day(r.last), m.sourceName(r.host)}
}

func (m *model) cleanupFields() []field {
	host := func(values func(int) []string) func(int) []string {
		return func(row int) []string { return values(m.cleanup.rows[row].host) }
	}
	out := []field{{whyField, i18n.T("Why"), func(row int) []string {
		if r := m.cleanup.rows[row]; !r.kept {
			return r.why()
		}
		return []string{whyKept}
	}}}
	for _, f := range m.fields() {
		out = append(out, field{f.key, f.name, host(f.values)})
	}
	return out
}

// reasons explains a row in whole sentences.
func (m *model) reasons(r suspect) []string {
	var out []string
	add := func(text string) { out = append(out, text) }
	switch {
	case r.sameKey:
		add(i18n.Tf("It has the same host key as %s. That can be the same machine, or one is a copy of the other.", r.twinName))
	case r.isTwin():
		add(i18n.Tf("It leads to the same address as %s. That can be intended, for example for another user.", r.twinName))
	}
	if r.silent {
		add(i18n.Tf("It has not answered any check from %s to %s.", i18n.Date(r.record.Since), i18n.Date(r.record.Until)))
	}
	switch {
	case !r.idle:
	case r.last.IsZero():
		add(i18n.Tf("ssc knows of no connection since %s, when it began to take note.", i18n.Date(m.cleanup.since)))
	default:
		add(i18n.Tf("The last connection that ssc knows of was on %s.", i18n.Date(r.last)))
	}
	if r.idle {
		add(i18n.T("It only knows the connections that were started with ssc."))
	}
	if sshconfig.IsListFile(m.survey.Hosts[r.host].File) {
		add(i18n.T("It comes from a shared list, so it can only be changed there, for everybody."))
	}
	return out
}

func (m *model) describeSuspect(r suspect, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) {
	title(draw.IconCleanup, i18n.T("Why"))
	for _, l := range m.reasons(r) {
		add(draw.Base.Render(sshconfig.Clean(l)))
	}
	if r.kept {
		add(draw.Dim.Render(i18n.T("You have decided that it stays.")))
	}
	if r.isTwin() {
		title(draw.IconHost, i18n.Tf("Compared with %s", sshconfig.Clean(r.twinName)))
		for _, c := range m.compare(r.host, r.twin) {
			if look := draw.Base; c.same() {
				field(c.label, c.a, draw.Dim)
			} else {
				field(c.label, c.a, look)
				field("", c.b, draw.Accent)
			}
		}
		return
	}
	s := m.survey.Settings[r.host]
	title(draw.IconPath, i18n.T("Connection"))
	field(i18n.T("Address"), s.HostName, draw.Base)
	field(i18n.T("Path"), jumpLabel(s), draw.Jump)
	field(i18n.T("User"), s.User, draw.Base)
	field(i18n.T("Port"), s.Port, draw.Base)
	title(draw.IconTag, i18n.T("Tags"))
	if list := m.tagsOf(r.host); len(list) == 0 {
		add(draw.Dim.Render(i18n.T("None")))
	} else {
		parts := make([]string, len(list))
		for i, t := range list {
			parts[i] = draw.Tag(t)
		}
		for _, l := range draw.Flow(parts, m.detailInner()) {
			add(l)
		}
	}
	title(draw.IconFile, i18n.T("Source"))
	h := m.survey.Hosts[r.host]
	add(draw.Dim.Render(sshconfig.Clean(h.File) + ":" + strconv.Itoa(h.Line)))
}

// compared is what two hosts say about the same thing.
type compared struct{ label, a, b string }

func (c compared) same() bool { return strings.EqualFold(c.a, c.b) }

// compare puts two hosts side by side, with everything that differs and where they lead.
func (m *model) compare(a, b int) []compared {
	x, y := m.survey.Settings[a], m.survey.Settings[b]
	h, o := m.survey.Hosts[a], m.survey.Hosts[b]
	none := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	out := []compared{
		{i18n.T("Address"), x.HostName, y.HostName},
		{i18n.T("Port"), x.Port, y.Port},
		{i18n.T("Jump host"), jumpLabel(x), jumpLabel(y)},
		{i18n.T("User"), x.User, y.User},
		{i18n.T("Aliases"), none(strings.Join(h.Aliases, " ")), none(strings.Join(o.Aliases, " "))},
		{i18n.T("Tags"), none(strings.Join(m.tagsOf(a), ", ")), none(strings.Join(m.tagsOf(b), ", "))},
		{i18n.T("Source"), m.sourceName(a), m.sourceName(b)},
		{i18n.T("Last"), none(m.lastConnected(a)), none(m.lastConnected(b))},
	}
	choices, _ := m.editor().MergeChoices(h, o) // only wrong without the settings, which the rows above show
	for _, c := range choices {
		if !slices.Contains([]string{"HostName", "Port", "ProxyJump", "User"}, c.Key) {
			out = append(out, compared{c.Key, none(strings.Join(c.A, ", ")), none(strings.Join(c.B, ", "))})
		}
	}
	return out
}

// sideBySide are the lines for a question about two hosts.
func (m *model) sideBySide(r suspect) []menuItem {
	const most = 30
	rows := append([]compared{{"", r.name, r.twinName}}, m.compare(r.host, r.twin)...)
	var label, left int
	for _, c := range rows {
		label, left = max(label, ansi.StringWidth(c.label)), max(left, min(most, ansi.StringWidth(sshconfig.Clean(c.a))))
	}
	out := make([]menuItem, 0, len(rows))
	for i, c := range rows {
		look := draw.Accent
		switch {
		case i == 0:
			look = draw.Heading
		case c.same():
			look = draw.Dim
		}
		out = append(out, menuItem{heading: true, pieces: []draw.Piece{
			{Text: m.fit(c.label, label+columnGap), Style: draw.Dim},
			{Text: m.fit(sshconfig.Clean(c.a), left) + strings.Repeat(" ", columnGap), Style: look},
			{Text: ansi.Truncate(sshconfig.Clean(c.b), most, "…"), Style: look},
		}})
	}
	return out
}

// cleanupCommand runs the keys of the views for cleaning up and for the archive.
func (m *model) cleanupCommand(name string) tea.Cmd {
	switch name {
	case "space":
		m.toggleSelected()
		return nil
	case "o":
		m.openMenu(m.sortMenu())
		return nil
	}
	rows, hidden := m.markedRows()
	if len(rows) == 0 {
		i, ok := m.selected()
		if !ok {
			return nil
		}
		rows, hidden = []int{i}, 0
	}
	if m.tab == tabArchive {
		return m.archiveCommand(name, rows, hidden)
	}
	list := make([]suspect, 0, len(rows))
	for _, i := range rows {
		list = append(list, m.cleanup.rows[i])
	}
	switch name {
	case "enter":
		m.openMenu(m.decideMenu(list, hidden))
	case "x":
		return m.askArchive(hostsIn(list), hidden)
	case "D":
		return m.removeSuspects(list, hidden)
	case "p":
		return m.checkReach(m.hostTargets(hostsIn(list)...))
	case "P":
		var all []suspect
		for _, i := range m.visible(m.tab) {
			all = append(all, m.cleanup.rows[i])
		}
		return m.checkReach(m.hostTargets(hostsIn(all)...))
	}
	return nil
}

// hostsIn returns each host once, although it can have several rows.
func hostsIn(list []suspect) []int {
	var out []int
	for _, r := range list {
		if !slices.Contains(out, r.host) {
			out = append(out, r.host)
		}
	}
	return out
}

func (m *model) removeSuspects(list []suspect, hidden int) tea.Cmd {
	hosts := hostsIn(list)
	if len(hosts) > 1 || hidden > 0 {
		return m.askDeleteHosts(hosts, hidden)
	}
	if sshconfig.IsListFile(m.survey.Hosts[hosts[0]].File) {
		return m.changeListHost(hosts[0], true)
	}
	return m.askDeleteHost(m.survey.Hosts[hosts[0]])
}

// decideMenu asks what should happen to one row or several.
func (m *model) decideMenu(list []suspect, hidden int) *menu {
	d := &menu{dialog: true, items: []menuItem{cancelItem()}}
	add := func(label string, run func() tea.Cmd) { d.items = append(d.items, menuItem{label: label, run: run}) }
	keep := func(on bool) func() tea.Cmd {
		return func() tea.Cmd { m.keepSuspects(list, on); return nil }
	}
	r := list[0]
	fromList := func(host int) bool { return sshconfig.IsListFile(m.survey.Hosts[host].File) }
	if len(list) > 1 || hidden > 0 {
		hosts := hostsIn(list)
		d.title = i18n.Count(len(hosts), "What should happen to %d host?", "What should happen to %d hosts?", len(hosts))
		add(i18n.T("Archive this"), func() tea.Cmd { return m.askArchive(hosts, hidden) })
		add(i18n.T("Keep and do not suggest again"), keep(true))
		add(i18n.T("Delete"), func() tea.Cmd { return m.askDeleteHosts(hosts, hidden) })
		d.items = append(d.items, menuItem{heading: true})
		if hidden > 0 {
			d.items = append(d.items, menuItem{label: stayText(hidden), heading: true})
		}
		return d
	}
	sides := []int{r.host}
	d.title = i18n.Tf("What should happen to %s?", r.name)
	if r.isTwin() {
		sides = append(sides, r.twin)
		d.title = i18n.Tf("What should happen to %s and %s?", r.name, r.twinName)
		if !fromList(r.host) && !fromList(r.twin) {
			add(i18n.Tf("Merge them, %s stays", r.twinName), func() tea.Cmd { return m.askMerge(r.twin, r.host) })
			add(i18n.Tf("Merge them, %s stays", r.name), func() tea.Cmd { return m.askMerge(r.host, r.twin) })
		}
	}
	for _, i := range sides {
		if !fromList(i) {
			add(i18n.Tf("Archive %s", m.survey.Hosts[i].Name), func() tea.Cmd { return m.askArchive([]int{i}, 0) })
		}
	}
	switch {
	case r.kept:
		add(i18n.T("Suggest it again"), keep(false))
	case r.isTwin():
		add(i18n.T("Keep both and do not suggest again"), keep(true))
	default:
		add(i18n.T("Keep and do not suggest again"), keep(true))
	}
	for _, i := range sides {
		if h := m.survey.Hosts[i]; fromList(i) {
			add(i18n.Tf("Delete %s for everybody, in its list", h.Name), func() tea.Cmd { return m.changeListHost(i, true) })
		} else {
			add(i18n.Tf("Delete %s", h.Name), func() tea.Cmd { return m.askDeleteHost(h) })
		}
	}
	add(i18n.T("Show in the list of hosts"), func() tea.Cmd { m.reveal(r.name); return nil })
	d.items = append(d.items, menuItem{heading: true})
	if r.isTwin() {
		d.items = append(d.items, m.sideBySide(r)...)
		d.items = append(d.items, menuItem{heading: true})
	}
	for _, text := range m.reasons(r) {
		for _, l := range draw.WrapWords(sshconfig.Clean(text), menuWidth) {
			d.items = append(d.items, menuItem{label: l, heading: true})
		}
	}
	return d
}

func (m *model) keepSuspects(list []suspect, keep bool) {
	if !m.hasArchive() {
		return
	}
	pairs := make([]archive.Pair, len(list))
	for i, r := range list {
		pairs[i] = r.pair(m)
	}
	var err error
	changes := watching(m.archive.path, func() {
		err = m.writing.do(func() error { return m.archive.store.SetKept(pairs, keep) })
	})
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return
	}
	m.clearMarks()
	m.findSuspects()
	title := i18n.T("suggestion on again")
	if keep {
		title = i18n.T("suggestion off")
	}
	m.remember(step{title: title, changes: changes})
	if keep {
		m.say(i18n.T("ssc does not suggest this again. The filter shows it under \"stays\"."), false)
		return
	}
	m.say(i18n.T("ssc suggests it again."), false)
}

// askMerge makes one entry of two hosts. a stays and also gets the names of b.
func (m *model) askMerge(a, b int) tea.Cmd {
	x, y, e := m.survey.Hosts[a], m.survey.Hosts[b], m.editor()
	choices, err := e.MergeChoices(x, y)
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	list := m.ownTags(a)
	replaced := map[string]string{} // tags that exclude each other, the one of a to that of b
	var conflicts []string
	for _, t := range m.ownTags(b) {
		next, err := tags.Add(list, t, false)
		if conflict, ok := errors.AsType[*tags.ConflictError](err); ok {
			conflicts = append(conflicts, conflict.Old)
			replaced[conflict.Old] = t
			continue
		}
		list = next
	}
	names := append(x.Names(), y.Names()...)
	saved := func() string {
		if m.tags != nil && len(list) > 0 {
			if err := m.tags.SetAll([]tags.Entry{{Names: y.Names()}, {Names: names, Tags: list}}); err != nil {
				return i18n.Tf("The tags could not be saved: %v", err)
			}
		}
		m.findSuspects()
		return i18n.Tf("%s and %s are one host now", x.Name, y.Name)
	}
	if len(choices)+len(conflicts) == 0 {
		p, err := e.Merge(m.ctx, x, y, nil)
		return m.confirm(i18n.Tf("Merge %s into %s?", y.Name, x.Name), i18n.T("Merge"), p, err, saved)
	}
	f := &form{
		title: i18n.Tf("Merge %s into %s", y.Name, x.Name),
		info:  i18n.Tf("The entry gets the names of both. Choose what counts where they differ: the first value is from %s, the second one from %s.", x.Name, y.Name),
		saved: saved,
	}
	none := i18n.T("not set")
	text := func(values []string) string {
		if len(values) == 0 {
			return none
		}
		return strings.Join(values, ", ")
	}
	for _, c := range choices {
		in := &input{label: c.Key, choices: []string{text(c.A), text(c.B)}, chosen: int(c.Pick)}
		if c.Collect && len(c.A) > 0 {
			in.choices = append(in.choices, i18n.T("both"))
		}
		for _, c := range in.choices {
			in.dropdown = in.dropdown || ansi.StringWidth(c) > 24 // no room for all of them in one line
		}
		f.fields = append(f.fields, in)
	}
	for _, old := range conflicts {
		f.fields = append(f.fields, &input{label: i18n.T("Tag"), choices: []string{old, replaced[old]}})
	}
	before := slices.Clone(list)
	f.read = func() func() (*edit.Plan, error) {
		picked := slices.Clone(choices)
		for i := range picked {
			picked[i].Pick = edit.Pick(f.fields[i].chosen)
		}
		list = slices.Clone(before)
		for i, old := range conflicts {
			if f.fields[len(choices)+i].chosen == 1 {
				list, _ = tags.Add(list, replaced[old], true) // it was valid before
			}
		}
		return func() (*edit.Plan, error) { return e.Merge(m.ctx, x, y, picked) }
	}
	return m.openForm(f)
}
