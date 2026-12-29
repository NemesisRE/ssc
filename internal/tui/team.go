package tui

import (
	"cmp"
	"context"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/team"
)

// maxTeamHosts limits the hosts in the preview. Jump hosts are always shown.
const maxTeamHosts = 200

// teamState is what the interface knows of the lists.
type teamState struct {
	edit     string // name of the list in the view for lists
	dir      string // where ssc keeps them, empty if there is no place
	lists    []teamList
	fetching bool
	combined team.Combined
	hosts    map[string]team.Host // by name in lower case
	in       map[string][]string  // the lists that have a host or jump host, by name in lower case
	outdated bool                 // the files for ssh do not fit the lists
}

// teamList is one source.
type teamList struct {
	source team.Source
	ports  map[string]int // the user's own local ports for tunnels
	used   team.List      // what the user has taken over
	since  time.Time      // when, zero for never
	next   *team.List
	err    string
	tried  bool // for a list on a jump host: fetched since that is connected

	missing  bool        // the file does not exist yet
	edits    []team.Edit // the draft, not saved yet
	work     team.List   // the newest state with the draft
	conflict string      // why the draft does not work any more
}

// teamMsg brings what was fetched, by the name of the source.
type teamMsg struct {
	found map[string]fetched
	loud  bool // the user asked for it
}

type fetched struct {
	list team.List
	err  error
}

// openTeam follows the settings and keeps what is known already.
func (m *model) openTeam() {
	old := m.team.lists
	m.team.lists = nil
	for _, t := range m.own.TeamLists {
		l := teamList{source: t.Source(m.team.dir)}
		if l.source.SSH != "" {
			l.source.Resolver = m.resolver
		}
		if i := slices.IndexFunc(old, func(o teamList) bool { return o.source == l.source }); i >= 0 {
			l = old[i]
		}
		l.ports = map[string]int{}
		for tunnel, port := range t.TunnelPorts {
			l.ports[strings.ToLower(tunnel)] = port
		}
		l.used, l.since = l.source.Accepted()
		l.redo()
		m.team.lists = append(m.team.lists, l)
	}
	m.combineTeam()
}

// named is a state of the list for this user.
func (l teamList) named(list team.List) team.Named {
	out := l.source.Named(list)
	out.Ports = l.ports
	return out
}

// tidyTeam removes what lists that are gone have left behind.
func (m *model) tidyTeam() {
	var used []team.Source
	for _, l := range m.team.lists {
		used = append(used, l.source)
	}
	team.Tidy(m.team.dir, used)
}

// combineTeam works out the tags and sources of the hosts.
func (m *model) combineTeam() {
	if m.survey == nil {
		return
	}
	m.team.combined = m.combineWith(-1, nil)
	m.team.hosts = map[string]team.Host{}
	for _, h := range m.team.combined.Hosts {
		m.team.hosts[strings.ToLower(h.Name)] = h
	}
	m.team.in = map[string][]string{}
	for _, l := range m.team.lists {
		add := func(name string) {
			name = strings.ToLower(name)
			m.team.in[name] = append(m.team.in[name], l.source.Name)
		}
		for _, h := range l.used.Hosts {
			add(h.Name)
		}
		for _, j := range l.used.JumpHosts {
			add(j.Name)
		}
		for _, t := range l.used.Tunnels {
			add(t.Name)
		}
	}
	m.pruneFilter()
	p, _, err := m.planLists(-1, nil)
	m.team.outdated = err == nil && len(p.Changes) > 0
}

// ownMachine returns how the user's own config gets to a host.
func (m *model) ownMachine(name string) (team.Host, bool) {
	for i, h := range m.survey.Hosts {
		s := m.survey.Settings[i]
		if sshconfig.IsListFile(h.File) || !containsFold(h.Names(), name) || s.Err != nil {
			continue
		}
		if s.ProxyJump == "" && s.ProxyCommand != "" && s.ProxyCommand != "none" {
			break // the tunnel would try to go there directly
		}
		port, _ := strconv.Atoi(s.Port)
		return team.Host{Name: h.Name, Address: s.HostName, Port: port, User: otherUser(s), Jump: cmp.Or(s.ProxyJump, team.NoJump)}, true
	}
	return team.Host{}, false
}

// planLists plans the files for ssh of the lists in use, with another list in the place
// of at. A nil list leaves it out.
func (m *model) planLists(at int, list *team.List) (*edit.Plan, team.Combined, error) {
	own, all := m.editor().Own(), m.combineWith(at, list)
	files, place := map[string]string{}, 0
	for i, l := range m.team.lists {
		if i == at && list == nil {
			continue
		}
		place++
		if text := all.Render(l.source.Name, own); text != "" {
			files[sshconfig.ListFile(place, l.source.Kind(), l.source.Name)] = text
		}
		if text := all.RenderTunnels(l.source.Name, own, m.ownMachine); text != "" {
			files[sshconfig.ListTunnelFile(place, l.source.Kind(), l.source.Name)] = text
		}
	}
	p, err := m.editor().Lists(files)
	return p, all, err
}

// updateListFiles brings the files for ssh in line with the lists, for example
// after a change of the settings by hand.
func (m *model) updateListFiles() tea.Cmd {
	p, _, err := m.planLists(-1, nil)
	return m.confirm(i18n.T("Update the SSH files of the shared lists?"), i18n.T("Update"), p, err, func() string {
		return i18n.T("The SSH files fit the lists again")
	})
}

func (m *model) newLists() bool {
	return slices.ContainsFunc(m.team.lists, func(l teamList) bool { return l.next != nil })
}

// news says what waits for the user in the menu of the lists.
func (m *model) news() string {
	switch {
	case m.newLists():
		return i18n.T("New version of a shared list")
	case m.team.outdated:
		return i18n.T("SSH files of shared lists are outdated")
	}
	return ""
}

// combineWith merges the lists in use, with another one in the place of at. A
// nil list leaves it out.
func (m *model) combineWith(at int, list *team.List) team.Combined {
	var all []team.Named
	for i, l := range m.team.lists {
		switch {
		case i != at:
			all = append(all, l.named(l.used))
		case list != nil:
			all = append(all, l.named(*list))
		}
	}
	out := team.Combine(all, m.editor().Own())
	for _, jump := range out.Lacks {
		for i, l := range m.team.lists {
			if i != at && l.next != nil && slices.ContainsFunc(l.next.JumpHosts, func(j team.JumpHost) bool { return strings.EqualFold(j.Name, jump) }) {
				out.Notes = append(out.Notes, i18n.Tf("The new version of the list %s has the jump host %s, so take that over as well.", l.source.Name, jump))
			}
		}
	}
	return out
}

func (m *model) teamHost(host int) (team.Host, bool) {
	for _, n := range m.survey.Hosts[host].Names() {
		if h, ok := m.team.hosts[strings.ToLower(n)]; ok {
			return h, true
		}
	}
	return team.Host{}, false
}

func (m *model) teamTags(host int) []string {
	h, _ := m.teamHost(host)
	return h.Tags
}

// sourceName is the file of a host, or the list that it comes from.
func (m *model) sourceName(host int) string {
	file := m.survey.Hosts[host].File
	if sshconfig.IsListFile(file) {
		if h, ok := m.teamHost(host); ok {
			return i18n.Tf("list %s", m.team.combined.From[strings.ToLower(h.Name)])
		}
		for _, n := range m.survey.Hosts[host].Names() { // a jump host
			if in := m.team.in[strings.ToLower(n)]; len(in) > 0 {
				return i18n.Tf("list %s", in[0])
			}
		}
	}
	return baseName(file)
}

// sources are the file or list of a host, and every other list that has it too. An
// own entry or an earlier list wins, but a filter for a list shows all its hosts.
func (m *model) sources(host int) []string {
	out := []string{m.sourceName(host)}
	for _, n := range m.survey.Hosts[host].Names() {
		for _, list := range m.team.in[strings.ToLower(n)] {
			if name := i18n.Tf("list %s", list); !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// showList shows the hosts of a list and nothing else. A list that is not in
// use yet has no hosts, so its content comes first.
func (m *model) showList(i int) tea.Cmd {
	l := m.team.lists[i]
	if l.since.IsZero() {
		return m.takeOver(i)
	}
	name, some := i18n.Tf("list %s", l.source.Name), false
	for host := range m.survey.Hosts {
		some = some || containsFold(m.sources(host), name)
	}
	if !some {
		m.say(i18n.Tf("The list %s has no hosts to show, g and e open it.", l.source.Name), false)
		return nil
	}
	m.filter = map[string][]string{"source": {name}}
	m.searching = false
	m.setQuery("")
	m.cursor[tabHosts], m.offset[tabHosts] = 0, 0
	return m.show(tabHosts)
}

func (m *model) addTeamTags(d *menu, host int) {
	list := m.teamTags(host)
	if len(list) == 0 {
		return
	}
	d.items = append(d.items, menuItem{label: i18n.T("From a list"), heading: true})
	for _, t := range list {
		d.items = append(d.items, menuItem{label: "  " + t, heading: true})
	}
}

// teamConflict returns the tag of a list that excludes text.
func (m *model) teamConflict(names []string, text string) string {
	for _, n := range names {
		var conflict *tags.ConflictError
		if _, err := tags.Add(m.team.hosts[strings.ToLower(n)].Tags, text, false); errors.As(err, &conflict) {
			return conflict.Old
		}
	}
	return ""
}

// fetchTeam looks for new versions of all lists in the background, without
// asking for a login.
func (m *model) fetchTeam(loud bool) tea.Cmd {
	return m.fetchLists(loud, func(l *teamList) bool { return l.source.SSH == "" || loud })
}

// fetchRemote does the same for lists on jump hosts, once as soon as there is a
// connection.
func (m *model) fetchRemote() tea.Cmd {
	if m.team.fetching {
		return nil // the next look at the connections comes soon
	}
	return m.fetchLists(false, func(l *teamList) bool {
		if l.source.SSH == "" {
			return false
		}
		before := l.tried
		l.tried = m.remoteReady(l.source) == nil
		return l.tried && !before
	})
}

// remoteReady reports why ssh cannot read a list now without a question.
func (m *model) remoteReady(s team.Source) error {
	if err := m.remoteBlocked(); err != nil {
		return err
	}
	b, known := m.bastion(s.SSH)
	if known && m.control.CanShare(b.Settings) && (m.control.Children || !m.open.bastions[b.Dest]) {
		// It may need a code. A held login on Windows only leads to hosts behind it.
		return errors.New(i18n.Tf("Not connected to %s, l logs in.", s.SSH))
	}
	return nil
}

// remoteBlocked reports why ssh must not run at all.
func (m *model) remoteBlocked() error {
	if m.survey == nil {
		return errors.New(i18n.T("reading settings …"))
	}
	if slices.ContainsFunc(m.survey.Problems, func(p sshconfig.Problem) bool { return p.Kind == sshconfig.JumpLoop }) {
		return errors.New(i18n.T("A jump host leads back to itself, see 0.")) // ssh would start itself without end
	}
	return nil
}

func (m *model) fetchLists(loud bool, wanted func(*teamList) bool) tea.Cmd {
	if m.team.fetching {
		return nil
	}
	var sources []team.Source
	msg := teamMsg{found: map[string]fetched{}, loud: loud}
	for i := range m.team.lists {
		l := &m.team.lists[i]
		if !wanted(l) {
			continue
		}
		if l.source.SSH != "" {
			if err := m.remoteReady(l.source); err != nil {
				msg.found[l.source.Name] = fetched{err: err}
				continue
			}
		}
		sources = append(sources, l.source)
	}
	if len(sources)+len(msg.found) == 0 {
		return nil
	}
	m.team.fetching = true
	return func() tea.Msg {
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, group := range byRepository(sources) {
			wg.Go(func() {
				err := group[0].Fetch(m.ctx)
				for _, s := range group {
					f := fetched{err: err}
					if err == nil {
						f.list, f.err = s.Read(m.ctx)
					}
					mu.Lock()
					msg.found[s.Name] = f
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		return msg
	}
}

// byRepository puts lists of the same repository together, which one fetch updates.
func byRepository(sources []team.Source) [][]team.Source {
	var out [][]team.Source
	at := map[string]int{}
	for _, s := range sources {
		if i, ok := at[s.Git]; ok && s.Git != "" {
			out[i] = append(out[i], s)
			continue
		}
		at[s.Git] = len(out)
		out = append(out, []team.Source{s})
	}
	return out
}

// sameRepository returns the lists that a fetch of s updates, with s first.
func (m *model) sameRepository(s team.Source) []team.Source {
	out := []team.Source{s}
	for _, l := range m.team.lists {
		if s.Git != "" && l.source.Git == s.Git && l.source.Name != s.Name {
			out = append(out, l.source)
		}
	}
	return out
}

// fetchedTeam remembers what is new. Nothing is taken over yet.
func (m *model) fetchedTeam(msg teamMsg) {
	m.team.fetching = false
	var fresh, failed []string
	created := -1
	for i := range m.team.lists {
		l := &m.team.lists[i]
		f, ok := msg.found[l.source.Name]
		if !ok {
			continue
		}
		gone, missing := errors.AsType[*team.MissingError](f.err)
		if l.missing = missing; missing {
			l.next, l.err = nil, oneLine(gone.Error())
			l.redo()
			if created = i; !msg.loud {
				failed = append(failed, l.source.Name)
			}
			continue
		}
		if l.err = ""; f.err != nil {
			l.err = oneLine(f.err.Error())
			failed = append(failed, l.source.Name)
			continue
		}
		l.next = nil
		if l.since.IsZero() || !f.list.Diff(l.used).None() {
			l.next = &f.list
			fresh = append(fresh, l.source.Name)
		}
		l.redo()
	}
	switch {
	case len(fresh) > 0:
		m.say(i18n.Tf("New version of the lists: %s. g and V show what changes.", strings.Join(fresh, ", ")), false)
	case len(failed) > 0:
		m.say(i18n.Tf("Not up to date, details with g: %s", strings.Join(failed, ", ")), msg.loud)
	case created >= 0:
		m.say(i18n.Tf("%s n adds the first entry, w creates it.", m.team.lists[created].err), false)
		if msg.loud && len(msg.found) == 1 { // the user has just added it
			_ = m.editTeamList(created)
		}
	case msg.loud:
		m.say(i18n.T("The lists are up to date."), false)
	}
	if m.menu != nil && m.menu.title == teamTitle() { // shows the old state
		cursor := m.menu.cursor
		m.openMenu(m.teamMenu())
		m.menu.cursor = min(cursor, max(0, len(m.team.lists)-1))
	}
}

func teamTitle() string { return i18n.T("Shared lists") }

func (m *model) teamMenu() *menu {
	d := &menu{title: teamTitle()}
	// g opens this menu, so gg leads to the first row, as in Vim.
	d.other = func(name string) (tea.Cmd, bool) {
		if name != "g" {
			return nil, false
		}
		m.menu = nil
		m.move(-m.rowCount())
		return nil, true
	}
	defer func() {
		if m.team.outdated && !m.newLists() { // taking over a list updates all files
			d.items = append(d.items, menuItem{label: i18n.T("The SSH files do not fit the lists"), enter: i18n.T("update"), run: m.updateListFiles})
		}
	}()
	add := menuKey{key: 'n', text: i18n.T("new list"), run: func(int) { m.startWizard() }}
	if len(m.team.lists) == 0 {
		d.keys, d.same = []menuKey{add}, 'n'
		d.items = []menuItem{{label: i18n.T("No list yet"), run: func() tea.Cmd { m.startWizard(); return nil }}}
		return d
	}
	for i, l := range m.team.lists {
		state, enter := i18n.T("up to date"), i18n.T("show its hosts")
		if l.since.IsZero() {
			if enter = noEnter; l.next != nil {
				enter = i18n.T("show changes")
			}
		}
		switch {
		case m.team.fetching:
			state = i18n.T("is being fetched")
		case l.next != nil:
			state = i18n.T("new version")
		case l.missing:
			state = i18n.T("does not exist yet")
		case l.err != "":
			state = i18n.T("not up to date")
		}
		if !l.since.IsZero() {
			state += ", " + i18n.Tf("in use since %s", l.since.Format("2006-01-02 15:04"))
		}
		if n := len(l.edits); n > 0 {
			state += " " + i18n.Tf("(%d not saved)", n)
		}
		d.items = append(d.items, menuItem{label: l.source.Name + ": " + state, enter: enter, run: func() tea.Cmd { return m.showList(i) }})
	}
	onList := func(i int) bool { return i < len(m.team.lists) } // not on the row about the files
	d.keys = []menuKey{
		add,
		{key: 'e', text: i18n.T("edit"), start: m.editTeamList, can: onList},
		{key: 'V', text: i18n.T("show changes"), start: m.takeOver, can: func(i int) bool { return onList(i) && m.team.lists[i].next != nil }},
		{key: 'r', text: i18n.T("refresh"), start: func(int) tea.Cmd { return m.fetchTeam(true) }},
		{key: 'A', text: i18n.T("log in"), start: m.loginTeam, can: func(i int) bool { return onList(i) && m.team.lists[i].source.File == "" }},
		{key: 'D', text: i18n.T("stop using"), start: m.removeTeamList, can: onList},
	}
	for _, l := range m.team.lists {
		if l.err != "" {
			d.items = append(d.items, menuItem{label: l.source.Name + ": " + l.err, heading: true})
		}
	}
	for _, n := range m.team.combined.Notes {
		d.items = append(d.items, menuItem{label: n, heading: true})
	}
	return d
}

// takeOver shows what a list would change, and uses it after a yes.
func (m *model) takeOver(i int) tea.Cmd {
	l := m.team.lists[i]
	if l.next == nil {
		if l.err != "" {
			m.say(l.err, true)
		} else {
			m.say(i18n.Tf("The list %s is up to date.", l.source.Name), false)
		}
		return nil
	}
	next := *l.next
	p, all, err := m.planLists(i, &next)
	switch {
	case errors.Is(err, edit.ErrNoInclude):
		return m.askSetup()
	case err == nil:
		p.Preview = teamPreview(next, l.used, all.Notes)
	}
	return m.confirm(i18n.Tf("Use the new version of %s?", l.source.Name), i18n.T("Take over"), p, err, func() string {
		if err := l.source.Accept(next); err != nil {
			return oneLine(err.Error())
		}
		m.team.lists[i].next = nil
		m.openTeam()
		m.clamp()
		return i18n.Tf("List %s taken over", l.source.Name)
	})
}

func teamPreview(next, old team.List, notes []string) string {
	change := next.Diff(old)
	hosts := change.Hosts
	var out []string
	if len(change.Jumps) > 0 {
		out = append(out, i18n.T("Jump hosts. Your logins go through them, so only accept what you expect:"))
		out = append(out, change.Jumps...)
		if slices.ContainsFunc(change.Jumps, func(l string) bool { return strings.Contains(l, "*.") }) {
			out = append(out, i18n.T("Everything below the domains in brackets goes through them, also hosts that no list has."))
		}
		out = append(out, "")
	}
	if len(notes) > 0 {
		out = append(append(append(out, i18n.T("Conflicts:")), notes...), "")
	}
	if len(change.Tunnels) > 0 {
		out = append(out, i18n.T("Tunnels. Only this computer can use them, and only after you have started them:"))
		out = append(append(out, change.Tunnels...), "")
	}
	out = append(out, i18n.Tf("Changed hosts: %d", len(hosts)))
	more := len(hosts) - maxTeamHosts
	if out = append(out, hosts[:min(len(hosts), maxTeamHosts)]...); more > 0 {
		out = append(out, i18n.Tf("%d more", more))
	}
	return strings.Join(out, "\n")
}

// removeTeamList stops using a list. Its hosts go away with it.
func (m *model) removeTeamList(i int) tea.Cmd {
	l := m.team.lists[i]
	forget := func() string {
		err := config.RemoveTeamList(m.settings, l.source.Name)
		if err == nil {
			err = l.source.Forget(slices.ContainsFunc(m.team.lists, func(o teamList) bool { return o.source.Name != l.source.Name && o.source.Git == l.source.Git }))
		}
		m.reloadTeam()
		if err != nil {
			return oneLine(err.Error())
		}
		return i18n.Tf("List %s is no longer used", l.source.Name)
	}
	if l.since.IsZero() {
		m.say(forget(), false)
		return nil
	}
	p, _, err := m.planLists(i, nil)
	if err == nil {
		p.Preview = i18n.Count(len(l.used.Hosts), "Its %d host goes away. The list itself stays as it is.", "Its %d hosts go away. The list itself stays as it is.", len(l.used.Hosts))
	}
	return m.confirm(i18n.Tf("Stop using the list %s?", l.source.Name), i18n.T("Stop using it"), p, err, forget)
}

// reloadTeam reads the settings again after a change.
func (m *model) reloadTeam() {
	own, err := config.Load(m.settings)
	if m.own.TeamLists = own.TeamLists; err != nil {
		m.settingsErr = oneLine(err.Error())
	}
	m.openTeam()
	m.clamp()
}

// loginTeam fetches a list in the foreground, where Git can ask for a login.
func (m *model) loginTeam(i int) tea.Cmd {
	s := m.team.lists[i].source
	if s.SSH != "" {
		return m.loginRemote(s)
	}
	if s.Git == "" {
		return m.fetchTeam(true)
	}
	cmd, err := s.FetchCommand(m.ctx)
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	m.status = ""
	all := m.sameRepository(s)
	return tea.Exec(&session{cmd: cmd, strict: true}, func(err error) tea.Msg {
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			if err = nil; !s.Empty(m.ctx, nil, nil) {
				err = errors.New(i18n.T("Git could not fetch the list."))
			}
		}
		msg := teamMsg{found: map[string]fetched{}, loud: true}
		for _, s := range all {
			f := fetched{err: err}
			if err == nil {
				f.list, f.err = s.Read(context.WithoutCancel(m.ctx))
			}
			msg.found[s.Name] = f
		}
		return msg
	})
}

// loginRemote connects to the host of a list. If the connection can stay open,
// the list follows by itself, see fetchRemote.
func (m *model) loginRemote(s team.Source) tea.Cmd {
	if err := m.remoteBlocked(); err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	if b, known := m.bastion(s.SSH); known && m.control.CanShare(b.Settings) && !m.control.Children {
		if m.open.bastions[b.Dest] {
			return m.fetchLists(true, func(l *teamList) bool { return l.source == s })
		}
		return m.toggleBastion(b)
	}
	cmd, out, err := s.RemoteCommand(m.ctx)
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	m.status = ""
	return tea.Exec(&session{cmd: cmd, strict: true, output: true, quiet: team.ExitMissing}, func(err error) tea.Msg {
		f := fetched{err: s.Failed(err)}
		if err == nil {
			f.err = out.Save()
		}
		if f.err == nil {
			f.list, f.err = s.Read(context.WithoutCancel(m.ctx))
		}
		return teamMsg{found: map[string]fetched{s.Name: f}, loud: true}
	})
}
