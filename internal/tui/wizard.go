package tui

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/inventory"
	"github.com/NemesisRE/ssc/internal/search"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/terminal"
)

// The wizard creates a shared list or includes existing ones, in five steps: what,
// where, access, content and an overview. Nothing is written before the last one. Esc
// leads one step back, and everything that was entered stays.

// newTarget stands for the list of the wizard, next to the targets of the export. No
// list can have this name.
const newTarget = "\x00new"

type place int

const (
	inGit place = iota
	onHost
	inFile
)

// listWizard is what the user has entered so far.
type listWizard struct {
	create bool
	place  place
	git    string // address of the repository
	host   string
	path   string // on the host
	file   string // on this computer
	inRepo string // the file of a new list in the repository

	found    hostlist.Found
	files    map[string]bool // the lists of the repository that are selected
	places   *menu           // the second step
	known    *menu           // places that other lists have already, nil if there are none
	access   *menu           // stands for the form of the third step
	from     *menu           // where the check was started, Esc leads there
	waiting  *menu           // shown during the check
	content  *menu           // the question for the hosts of a new list
	choice   *menu           // the hosts to choose from
	hosts    imports
	query    string // what the hosts are searched for
	search   bool   // the keys go into query
	picked   bool   // hosts were chosen, so that Esc leads back to them
	add      hostlist.Additions
	notes    []string
	users    bool // write them as well
	others   bool // there are some
	pipeline string
}

// wizardFoundMsg brings the answer of the check.
type wizardFoundMsg struct {
	w     *listWizard
	found hostlist.Found
}

// wizardHostsMsg brings the hosts to choose from.
type wizardHostsMsg struct {
	w     *listWizard
	hosts imports
}

// wizardSavedMsg tells whether the new list could be saved.
type wizardSavedMsg struct {
	list   config.List
	ask    *menu // the overview, to try again
	branch string
	empty  bool
	err    error
}

func wizardTitle(step int, text string) string {
	return i18n.Tf("Shared list, step %d of 5: %s", step, text)
}

// startWizard asks what to do.
func (m *model) startWizard() {
	if m.settings == "" || m.lists.dir == "" {
		m.say(i18n.T("There is no folder for the settings"), true)
		return
	}
	m.endWizard()
	w := &listWizard{files: map[string]bool{}}
	m.wizard = w
	next := func(create bool) func() tea.Cmd {
		return func() tea.Cmd {
			w.create = create
			m.askPlace(w)
			return nil
		}
	}
	m.wizardStep(&menu{title: wizardTitle(1, i18n.T("What do you want to do?")), items: []menuItem{
		{label: i18n.T("Use a list that exists already"), run: next(false)},
		{label: "    " + i18n.T("A colleague has given you its address."), heading: true},
		{label: i18n.T("Create a new list"), run: next(true)},
		{label: "    " + i18n.T("For your team, or for all your own computers."), heading: true},
	}}, nil)
}

// endWizard forgets what was entered.
func (m *model) endWizard() { m.wizard = nil }

// askPlace is the second step.
func (m *model) askPlace(w *listWizard) {
	next := func(p place) func() tea.Cmd {
		return func() tea.Cmd {
			w.place = p
			return m.askKnown(w)
		}
	}
	w.places = &menu{title: wizardTitle(2, i18n.T("Where is the list?")), items: []menuItem{
		{label: i18n.T("Git repository"), run: next(inGit)},
		{label: "    " + i18n.T("Best for a team: with history, reviews and checks."), heading: true},
		{label: i18n.T("On a jump host or another computer"), run: next(onHost)},
		{label: "    " + i18n.T("One file that ssc reads and writes with your ssh."), heading: true},
		{label: i18n.T("File on this computer"), run: next(inFile)},
		{label: "    " + i18n.T("For yourself, or in a folder that others see too."), heading: true},
	}}
	m.wizardStep(w.places, nil)
}

// folderOf returns the folder of a list, with a separator at its end. A file without
// one has none.
func folderOf(t config.List) string {
	file, separators := t.Path, "/"
	if t.File != "" {
		file, separators = t.File, "/"+string(filepath.Separator)
	}
	return file[:strings.LastIndexAny(file, separators)+1]
}

// askKnown belongs to the second step as well. It offers the places of the lists in use.
// A repository needs no address then, and the others only the name of the file.
func (m *model) askKnown(w *listWizard) tea.Cmd {
	type known struct{ git, host, folder string }
	var places []known
	lists := map[known][]string{}
	for _, t := range m.own.Lists {
		k := known{git: t.Git, host: t.SSH}
		switch {
		case w.place == inGit && t.Git == "", w.place == onHost && t.SSH == "", w.place == inFile && t.File == "":
			continue
		case w.place != inGit:
			k.folder = folderOf(t)
		}
		if lists[k] == nil {
			places = append(places, k)
		}
		lists[k] = append(lists[k], t.Name)
	}
	if w.known = nil; len(places) == 0 {
		return m.askAccess(w)
	}
	title, other := i18n.T("Which folder?"), i18n.T("Another folder")
	switch w.place {
	case inGit:
		title, other = i18n.T("Which repository?"), i18n.T("Another repository")
	case onHost:
		title, other = i18n.T("Which computer and folder?"), i18n.T("Another computer or folder")
	}
	d := &menu{title: wizardTitle(2, title)}
	for _, k := range places {
		label := cmp.Or(k.git, k.folder, "./")
		if w.place == onHost {
			label = k.host + ":" + k.folder
		}
		d.items = append(d.items, menuItem{label: sshconfig.Clean(label), run: func() tea.Cmd {
			switch w.place {
			case inGit:
				w.git, w.access, w.from = k.git, d, d
				return m.checkAccess(w)
			case onHost:
				if w.host != k.host || folderOf(config.List{Path: w.path}) != k.folder {
					w.host, w.path = k.host, k.folder
				}
			default:
				if folderOf(config.List{File: w.file}) != k.folder {
					w.file = k.folder
				}
			}
			return m.askAccess(w)
		}}, menuItem{label: "    " + i18n.Tf("In use: %s", strings.Join(lists[k], ", ")), heading: true})
	}
	d.items = append(d.items, menuItem{label: other, run: func() tea.Cmd {
		for _, k := range places { // what a known place has filled in
			switch {
			case w.place == inGit && w.git == k.git:
				w.git = ""
			case w.place == onHost && w.host == k.host && w.path == k.folder:
				w.host, w.path = "", ""
			case w.place == inFile && w.file == k.folder:
				w.file = ""
			}
		}
		return m.askAccess(w)
	}})
	w.known = d
	m.wizardStep(d, w.places)
	return nil
}

// wizardSource is the place that the wizard looks at. It has no name of its own yet.
func (m *model) wizardSource(w *listWizard) hostlist.Source {
	s := m.wizardList(w, cmp.Or(w.inRepo, hostlist.DefaultPath)).Source(m.lists.dir)
	s.Resolver = m.resolver
	return s
}

// wizardList describes a list for the settings. inRepo is its file in a repository.
func (m *model) wizardList(w *listWizard, inRepo string, taken ...config.List) config.List {
	name := func(address string) string {
		return hostlist.NameFor(address, func(name string) bool {
			same := func(t config.List) bool { return strings.EqualFold(t.Name, name) }
			return slices.ContainsFunc(m.own.Lists, same) || slices.ContainsFunc(taken, same)
		})
	}
	switch w.place {
	case onHost:
		return config.List{Name: name(w.path), SSH: w.host, Path: w.path}
	case inFile:
		file := w.file
		if abs, err := filepath.Abs(inventory.Expand(file)); err == nil && !strings.HasPrefix(file, "~") {
			file = abs
		}
		return config.List{Name: name(file), File: file}
	}
	if inRepo == hostlist.DefaultPath {
		return config.List{Name: name(w.git), Git: w.git}
	}
	return config.List{Name: name(inRepo), Git: w.git, Path: inRepo}
}

// inUse returns the name under which the settings have a list already.
func (m *model) inUse(t config.List) string {
	for _, o := range m.own.Lists {
		if o.Git == t.Git && o.SSH == t.SSH && o.File == t.File && (o.Path == t.Path || t.Git != "" && cmp.Or(o.Path, hostlist.DefaultPath) == cmp.Or(t.Path, hostlist.DefaultPath)) {
			return o.Name
		}
	}
	return ""
}

// askAccess is the third step: the address, which ssc checks at once.
func (m *model) askAccess(w *listWizard) tea.Cmd {
	f := &form{step: true, info: i18n.T("ssc only looks whether it can read and write there. It changes nothing yet.")}
	var fields []*input
	var keep []*string
	field := func(label, example, note string, value *string) {
		in := newExample(label, example, *value)
		in.note = note
		fields, keep = append(fields, in), append(keep, value)
	}
	switch w.place {
	case inGit:
		field(i18n.T("Repository"), "git@gitlab.example.com:ops/ssh-lists.git", i18n.T("Its address, as for git clone. It can have several lists, one file for each topic or customer. Everybody who may read the repository can read all of them."), &w.git)
	case onHost:
		if w.host == "" && len(m.survey.Bastions) == 1 {
			w.host = m.survey.Bastions[0].Name
		}
		field(i18n.T("Host"), "bastion", i18n.T("A name that your ssh knows."), &w.host)
		field(i18n.T("File"), "/srv/ssc/hosts.yaml", i18n.T("Its path there. Everybody who shares the list needs access to it."), &w.path)
	default:
		field(i18n.T("File"), "~/ssh-lists/hosts.yaml", i18n.T("Its path on this computer. It must not be in the folder of your SSH config."), &w.file)
	}
	f.title = wizardTitle(3, i18n.T("Address and access"))
	f.fields = fields
	f.read = func() func() (*edit.Plan, error) {
		for i, in := range fields {
			*keep[i] = strings.TrimSpace(in.value())
		}
		err := m.checkAddress(w)
		return func() (*edit.Plan, error) { return &edit.Plan{}, err }
	}
	f.then = func() tea.Cmd { return m.checkAccess(w) }
	back := w.places
	if w.known != nil {
		back = w.known
	}
	w.access = &menu{title: f.title, back: back, open: func() tea.Cmd { return m.askAccess(w) }}
	w.from = w.access
	cmd := m.openForm(f)
	f.back = back
	if w.place == onHost && w.host != "" && strings.HasSuffix(w.path, "/") { // only the name of the file is missing
		f.cursor = 1
	}
	return cmd
}

func (m *model) checkAddress(w *listWizard) error {
	switch {
	case w.place == inGit && w.git == "":
		return errors.New(i18n.T("The address of the repository is missing."))
	case w.place == onHost && (w.host == "" || w.path == "" || strings.HasSuffix(w.path, "/")), w.place == inFile && (w.file == "" || folderOf(config.List{File: w.file}) == w.file):
		return errors.New(i18n.T("The name of a file is missing."))
	}
	s := m.wizardSource(w)
	if rel, err := filepath.Rel(filepath.Dir(m.path), s.File); w.place == inFile && err == nil && filepath.IsLocal(rel) {
		return errors.New(i18n.T("Please choose a place outside the folder of your SSH config."))
	}
	if name := m.inUse(m.wizardList(w, "")); w.place != inGit && name != "" {
		return errors.New(i18n.Tf("You use this list already, as %s.", name))
	}
	return s.Check()
}

// checkAccess looks at the place without asking for a login.
func (m *model) checkAccess(w *listWizard) tea.Cmd {
	s := m.wizardSource(w)
	w.waiting = &menu{title: wizardTitle(3, i18n.T("Checking the access …")), dialog: true, items: []menuItem{
		backItem(), {heading: true}, {label: wherever(s), heading: true},
	}}
	m.wizardStep(w.waiting, w.from)
	if w.place == onHost {
		if err := m.remoteReady(s); err != nil {
			return func() tea.Msg { return wizardFoundMsg{w, hostlist.Found{Read: err}} }
		}
	}
	write := w.create
	return func() tea.Msg { return wizardFoundMsg{w, s.Probe(m.ctx, nil, write)} }
}

// loginAccess does the same in the terminal, where git and ssh can ask.
func (m *model) loginAccess(w *listWizard) tea.Cmd {
	s, write := m.wizardSource(w), w.create
	m.status = ""
	m.openMenu(w.waiting)
	if w.place == onHost {
		if err := m.remoteBlocked(); err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
		if b, known := m.bastion(s.SSH); known && m.control.CanShare(b.Settings) && !m.control.Children && !m.open.bastions[b.Dest] {
			// The connection stays open, so that saving needs no further login.
			return tea.Exec(&terminal.Program{Cmd: m.control.OpenBastion(m.ctx, b), Detach: true}, func(err error) tea.Msg {
				if err != nil {
					return wizardFoundMsg{w, hostlist.Found{Read: err}}
				}
				return wizardFoundMsg{w, s.Probe(m.ctx, nil, write)}
			})
		}
	}
	var found hostlist.Found
	p := &terminal.Task{In: os.Stdin, Out: os.Stdout, ErrOut: os.Stderr}
	p.Do = func(in io.Reader, out, errOut io.Writer) error {
		found = s.Probe(m.ctx, &hostlist.Terminal{In: in, Out: out, ErrOut: errOut}, write)
		if _, missing := errors.AsType[*hostlist.MissingError](found.Read); found.Read != nil && !missing {
			return found.Read
		}
		return found.Write
	}
	return tea.Exec(p, func(error) tea.Msg { return wizardFoundMsg{w, found} })
}

func backItem() menuItem {
	back := cancelItem()
	back.label = i18n.T("Back")
	return back
}

// wherever is the place of a list for people.
func wherever(s hostlist.Source) string {
	return sshconfig.Clean(cmp.Or(s.Git, s.File, s.SSH+":"+s.Path))
}

// wizardStep opens the next window. All of them have the place and the size of the
// forms in between. Esc leads to such a form or to another window.
func (m *model) wizardStep(d, back *menu) {
	d.wizard = true
	m.openMenu(d)
	d.back = back
}

// accessChecked goes on with what the check has found.
func (m *model) accessChecked(msg wizardFoundMsg) tea.Cmd {
	w := msg.w
	if m.menu == nil || m.menu != w.waiting {
		return nil // the user has gone back in the meantime
	}
	w.found = msg.found
	s := m.wizardSource(w)
	ask := func(title string, err error, more ...menuItem) tea.Cmd {
		d := &menu{title: wizardTitle(3, title), dialog: true, items: append([]menuItem{backItem()}, more...)}
		d.items = append(d.items, menuItem{heading: true}, menuItem{label: wherever(s), heading: true})
		if err != nil {
			for line := range strings.SplitSeq(strings.TrimSpace(err.Error()), "\n") {
				d.items = append(d.items, menuItem{label: "  " + sshconfig.Clean(line), heading: true})
			}
		}
		m.wizardStep(d, w.from)
		return nil
	}
	login := menuItem{label: i18n.T("Log in and check again"), run: func() tea.Cmd { return m.loginAccess(w) }}
	change := func(label string, create bool) menuItem {
		return menuItem{label: label, run: func() tea.Cmd {
			w.create = create
			return m.checkAccess(w)
		}}
	}
	_, missing := errors.AsType[*hostlist.MissingError](w.found.Read)
	switch {
	case w.found.Read != nil && !missing && w.place == inFile:
		return ask(i18n.T("This is no valid list"), w.found.Read)
	case w.found.Read != nil && !missing:
		return ask(i18n.T("ssc cannot read the list"), w.found.Read, login)
	case w.create && w.found.Write != nil && w.place == inFile:
		return ask(i18n.T("ssc cannot write there"), w.found.Write)
	case w.create && w.found.Write != nil:
		return ask(i18n.T("ssc cannot write there"), w.found.Write, login)
	case w.place == inGit && w.create:
		return m.askNewFile(w, w.from)
	case w.place == inGit && len(w.found.Files) == 0:
		return ask(i18n.T("The repository has no lists yet"), nil, change(i18n.T("Create a list in it"), true))
	case w.place == inGit:
		m.askLists(w)
	case w.create && missing:
		m.askContent(w, w.access)
	case w.create:
		return ask(i18n.T("There is a list already"), nil, change(i18n.T("Use it"), false))
	case missing:
		return ask(i18n.T("There is no list yet"), w.found.Read, change(i18n.T("Create it"), true))
	default:
		return m.useLists(w.access, []config.List{m.wizardList(w, "")}, []hostlist.List{w.found.List})
	}
	return nil
}

// askLists offers the lists of a repository. As in the import, Space selects and Enter
// goes on.
func (m *model) askLists(w *listWizard) {
	d := &menu{title: wizardTitle(4, i18n.T("Which lists?")), enter: i18n.T("continue")}
	d.reopen = func() *menu { m.askLists(w); return m.menu }
	var free []string
	for _, f := range w.found.Files {
		if f.Err == nil && m.inUse(m.wizardList(w, f.Path)) == "" {
			free = append(free, f.Path)
		}
	}
	if len(free) == 1 && len(w.files) == 0 {
		w.files[free[0]] = true
	}
	for _, f := range w.found.Files {
		name := sshconfig.Clean(f.Path)
		switch used := m.inUse(m.wizardList(w, f.Path)); {
		case used != "":
			d.items = append(d.items, menuItem{label: noMarker + i18n.Tf("%s: in use already, as %s", name, used), heading: true})
		case f.Err != nil:
			d.items = append(d.items, menuItem{label: noMarker + name + ": " + oneLine(f.Err.Error()), heading: true})
		default:
			at := len(d.items)
			d.items = append(d.items, toggle(w.files[f.Path], name+"  "+i18n.Tf("(jump hosts: %d, hosts: %d, tunnels: %d, snippets: %d)", len(f.List.JumpHosts), len(f.List.Hosts), len(f.List.Tunnels), len(f.List.Snippets)), func() tea.Cmd {
				w.files[f.Path] = !w.files[f.Path]
				m.askLists(w)
				m.menu.cursor = at
				return nil
			}))
		}
	}
	d.next = func() tea.Cmd {
		var lists []config.List
		var states []hostlist.List
		for _, path := range free {
			if !w.files[path] {
				continue
			}
			t := m.wizardList(w, path, lists...)
			l, err := t.Source(m.lists.dir).Read(m.ctx)
			if err != nil {
				m.say(oneLine(err.Error()), true)
				return nil
			}
			lists, states = append(lists, t), append(states, l)
		}
		if len(lists) == 0 {
			m.say(i18n.T("Nothing is selected, the space key does that"), false)
			return nil
		}
		return m.useLists(d, lists, states)
	}
	d.keys = []menuKey{{key: 'n', text: i18n.T("new list"), start: func(int) tea.Cmd {
		w.create, w.from = true, d
		return m.checkAccess(w)
	}}, {key: 'a', text: i18n.T("select all or none"), can: func(int) bool { return len(free) > 1 }, run: func(int) {
		on := slices.ContainsFunc(free, func(path string) bool { return !w.files[path] })
		for _, path := range free {
			w.files[path] = on
		}
		m.span = span{}
		m.askLists(w)
		m.menu.cursor = d.cursor
	}}}
	w.create, w.from = false, w.access
	m.wizardStep(d, w.access)
}

// useLists shows what the lists bring, and takes them over after a yes.
func (m *model) useLists(back *menu, lists []config.List, states []hostlist.List) tea.Cmd {
	before, names := m.lists.all, make([]string, len(lists))
	m.lists.all = slices.Clone(before) // as if they were in use already
	for i, t := range lists {
		names[i] = t.Name
		m.lists.all = append(m.lists.all, sharedList{source: t.Source(m.lists.dir), used: states[i], since: m.now()})
	}
	p, all, err := m.planLists(-1, nil)
	m.lists.all = before
	add := func(accept bool) error {
		for i, t := range lists {
			if err := config.AddList(m.settings, t); err != nil {
				return err
			}
			if s := t.Source(m.lists.dir); accept {
				if err := s.Accept(states[i]); err != nil {
					return err
				}
			}
		}
		m.endWizard()
		m.reloadLists()
		return nil
	}
	if errors.Is(err, edit.ErrNoInclude) { // they wait until ssh can read them
		if err := add(false); err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
		for i, t := range lists {
			at := slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == t.Name })
			m.lists.all[at].next = &states[i]
		}
		return m.askSetup()
	}
	if err == nil {
		var out []string
		for i, l := range states {
			var notes []string
			if i == 0 {
				notes = all.Notes
			}
			out = append(out, i18n.Tf("List %s:", lists[i].Name), listPreview(l, hostlist.List{}, notes), "")
		}
		p.Preview = strings.Join(out, "\n")
	}
	title := i18n.Tf("Use the list %s?", names[0])
	if len(names) > 1 {
		title = i18n.Tf("Use these lists? %s", strings.Join(names, ", "))
	}
	cmd := m.confirm(wizardTitle(5, title), i18n.T("Use"), p, err, func() string {
		if err := add(true); err != nil {
			return oneLine(err.Error())
		}
		return i18n.Tf("In use now: %s", strings.Join(names, ", "))
	})
	if err != nil {
		m.goBack(back)
		return cmd
	}
	m.menu.items[0] = backItem()
	m.menu.wizard, m.menu.back = true, back
	return cmd
}

// askNewFile asks for the file of a new list in a repository.
func (m *model) askNewFile(w *listWizard, back *menu) tea.Cmd {
	have := make([]string, len(w.found.Files))
	for i, f := range w.found.Files {
		have[i] = f.Path
	}
	if w.inRepo == "" && len(have) == 0 {
		w.inRepo = hostlist.DefaultPath
	}
	file := newExample(i18n.T("File"), "infra.yaml", w.inRepo)
	file.note = i18n.T("One file for each topic or customer, such as infra.yaml or customer1.yaml. Its name is also that of the list.")
	if len(have) > 0 {
		file.note += " " + i18n.Tf("There are already: %s", strings.Join(have, ", "))
	}
	f := &form{step: true, title: wizardTitle(4, i18n.T("Name of the list")), fields: []*input{file}}
	f.read = func() func() (*edit.Plan, error) {
		w.inRepo = strings.TrimSpace(file.value())
		var err error
		if wrong := hostlist.ValidPath(w.inRepo); wrong != "" {
			err = errors.New(wrong)
		} else if slices.Contains(w.found.Paths, w.inRepo) {
			err = errors.New(i18n.T("The file exists already."))
		}
		return func() (*edit.Plan, error) { return &edit.Plan{}, err }
	}
	here := &menu{title: f.title, back: back, open: func() tea.Cmd { return m.askNewFile(w, back) }}
	f.then = func() tea.Cmd { m.askContent(w, here); return nil }
	cmd := m.openForm(f)
	f.back = back
	return cmd
}

// askContent asks for the first hosts of a new list.
func (m *model) askContent(w *listWizard, back *menu) {
	d := &menu{title: wizardTitle(4, i18n.T("Which hosts?")), items: []menuItem{
		{label: i18n.T("Choose from your hosts"), run: func() tea.Cmd {
			w.query, w.search = "", false
			m.askHosts(w, 0)
			scan := m.collect(newTarget, w.hosts)
			return func() tea.Msg { return wizardHostsMsg{w, scan()} }
		}},
		{label: "    " + i18n.T("Their jump hosts come along."), heading: true},
		{label: i18n.T("None yet"), run: func() tea.Cmd {
			w.add, w.notes, w.others, w.picked = hostlist.Additions{}, nil, false, false
			m.askCreate(w)
			return nil
		}},
		{label: "    " + i18n.T("You can add hosts at any time."), heading: true},
	}}
	w.content = d
	m.wizardStep(d, back)
}

// askHosts offers the user's own hosts and those that the import finds as well.
func (m *model) askHosts(w *listWizard, cursor int) {
	d := &menu{title: wizardTitle(4, i18n.T("Select the hosts")), enter: i18n.T("continue"), cursor: cursor}
	d.reopen = func() *menu { m.askHosts(w, d.cursor); return m.menu }
	again := func() { m.askHosts(w, m.menu.cursor) }
	name, jump, picked := 0, 0, 0
	for _, r := range w.hosts.rows {
		name, jump = max(name, ansi.StringWidth(r.Address)), max(jump, ansi.StringWidth(r.settings.ProxyJump))
		if r.picked {
			picked++
		}
	}
	var shown []int
	find := search.New(w.query, []string{"host", jumpField, "source"})
	for i, r := range w.hosts.rows {
		text := draw.Pad(r.Address, name) + "  " + draw.Pad(r.settings.ProxyJump, jump) + "  " + strings.Join(r.Sources, ", ")
		sources := strings.Join(r.Sources, ", ")
		if !find.Finds(search.Row{Text: r.Address, Fields: map[string]string{"host": r.Address, jumpField: r.settings.ProxyJump, "source": sources}}) {
			continue
		}
		shown = append(shown, i)
		d.items = append(d.items, toggle(r.picked, text, func() tea.Cmd {
			w.hosts.rows[i].picked = !r.picked
			again()
			return nil
		}))
	}
	// The line for the search is the first one, as in the views.
	line := i18n.Tf("%d of %d selected", picked, len(w.hosts.rows))
	switch {
	case !w.hosts.done:
		line = i18n.T("Reading your hosts …")
	case w.search:
		line += "   " + i18n.Tf("Search: %s", w.query+"█")
	case w.query != "":
		line += "   " + i18n.Tf("Search: %s", w.query)
	}
	d.items = slices.Insert(d.items, 0, menuItem{label: line, heading: true}, menuItem{heading: true})
	if w.hosts.done && len(shown) == 0 {
		d.items = append(d.items, menuItem{label: noMarker + i18n.T("no host fits"), heading: true})
	}
	d.next = func() tea.Cmd {
		if picked == 0 {
			m.say(i18n.T("Nothing is selected, the space key does that"), false)
			return nil
		}
		add, notes, others := m.chosen(w.hosts.rows, newTarget, w.users)
		if len(add.Hosts)+len(add.Tunnels) == 0 {
			m.say(strings.TrimPrefix(notes[2], "× "), true)
			return nil
		}
		w.add, w.notes, w.others, w.picked = add, notes, others, true
		m.askCreate(w)
		return nil
	}
	d.keys = []menuKey{
		{key: 'a', text: i18n.T("select all or none"), run: func(int) {
			on := slices.ContainsFunc(shown, func(i int) bool { return !w.hosts.rows[i].picked })
			for _, i := range shown {
				w.hosts.rows[i].picked = on
			}
			m.span = span{}
			m.askHosts(w, d.cursor)
		}},
		{key: 's', text: i18n.T("search"), run: func(int) {
			w.search = true
			m.askHosts(w, 0)
		}},
	}
	if w.search || w.query != "" {
		d.esc = i18n.T("clear")
	}
	if w.search {
		d.enter, d.keys, d.typing = i18n.T("to the list"), nil, true
	}
	d.other = func(key string) (tea.Cmd, bool) {
		switch {
		case key == "esc" && (w.search || w.query != ""):
			w.search, w.query = false, ""
		case key == "/" && !w.search:
			w.search = true
		case !w.search || slices.Contains([]string{"up", "down", "pgup", "pgdown", "shift+up", "shift+down"}, key):
			return nil, false
		case key == "enter":
			w.search = false
			again()
			return nil, true
		default:
			w.query = editText(w.query, typedKey(key), key)
		}
		m.askHosts(w, 0)
		return nil, true
	}
	w.choice = d
	m.wizardStep(d, w.content)
}

// typedKey is the key press that a menu only knows by its name.
func typedKey(name string) tea.KeyPressMsg {
	if name == "space" {
		name = " "
	}
	if utf8.RuneCountInString(name) != 1 {
		return tea.KeyPressMsg{}
	}
	return tea.KeyPressMsg{Text: name}
}

// hostsFound shows the hosts, unless the user has gone on in the meantime.
func (m *model) hostsFound(msg wizardHostsMsg) {
	w := msg.w
	for i, r := range msg.hosts.rows { // selected while ssc was reading
		if at := slices.IndexFunc(w.hosts.rows, func(o importRow) bool { return strings.EqualFold(o.Address, r.Address) }); at >= 0 {
			msg.hosts.rows[i].picked = w.hosts.rows[at].picked
		}
	}
	if w.hosts = msg.hosts; m.menu != nil && m.menu == w.choice {
		m.askHosts(w, m.menu.cursor)
	}
	if len(w.hosts.errs) > 0 {
		m.say(strings.Join(w.hosts.errs, "; "), true)
	}
}

// askCreate is the last step for a new list. It shows everything that ssc will do.
func (m *model) askCreate(w *listWizard) {
	t := m.wizardList(w, w.inRepo)
	s := t.Source(m.lists.dir)
	s.Resolver = m.resolver
	c := hostlist.Create{Name: t.Name, List: hostlist.List(w.add)}
	d := &menu{title: wizardTitle(5, i18n.Tf("Create the list %s?", t.Name)), dialog: true, items: []menuItem{backItem()}}
	save := func(label, branch string) {
		d.items = append(d.items, menuItem{label: label, run: func() tea.Cmd { return m.createList(d, t, s, c, branch) }})
	}
	again := func(change func()) func() tea.Cmd {
		return func() tea.Cmd {
			at := d.cursor
			change()
			m.askCreate(w)
			m.menu.cursor = at // so that the same key switches back
			return nil
		}
	}
	var lines []string
	switch w.place {
	case onHost:
		save(i18n.Tf("Save on %s", s.SSH), "")
	case inFile:
		save(i18n.T("Save in the file"), "")
	default:
		save(i18n.T("Save for everybody at once"), "")
		if len(w.found.Paths) > 0 { // an empty repository has nothing to compare with
			save(i18n.T("Save on a branch of its own, for a review"), "ssc/"+hostlist.Slug(c.Title())+"-"+m.now().Format("20060102-150405"))
		}
		for _, p := range s.Pipelines(m.ctx, w.found, w.inRepo, m.updates.build.Version) {
			if p.Exists {
				lines = append(lines, "", i18n.Tf("%s exists already, so ssc does not change it. To check the lists there, add this:", p.Path))
				for line := range strings.Lines(p.Text) {
					lines = append(lines, "  "+strings.TrimRight(line, "\n"))
				}
				continue
			}
			on := w.pipeline == p.Kind
			if on {
				c.Pipeline = &p
				lines = append(lines, "", i18n.Tf("The pipeline in %s checks all lists of the repository after every change.", p.Path))
				if p.Kind == "GitHub" {
					lines = append(lines, i18n.T("GitHub only takes it if your login may change workflows."))
				}
			}
			d.items = append(d.items, toggle(on, i18n.Tf("Also add a pipeline for %s that checks the lists", p.Kind), again(func() {
				if w.pipeline = p.Kind; on {
					w.pipeline = ""
				}
			})))
		}
	}
	if w.others {
		d.items = append(d.items, toggle(w.users, i18n.T("Write users as well, if they differ from the local one"), again(func() {
			w.users = !w.users
			w.add, w.notes, w.others = m.chosen(w.hosts.rows, newTarget, w.users)
		})))
	}
	where := wherever(s)
	if s.Git != "" {
		where += ", " + w.inRepo
	}
	entries := c.Diff().All()
	if len(entries) == 0 {
		entries = []string{i18n.T("The list has no hosts yet.")}
	}
	d.items = append(d.items, menuItem{heading: true}, menuItem{label: where, heading: true})
	for _, line := range slices.Concat(entries, w.notes, lines) {
		d.items = append(d.items, menuItem{label: "  " + line, heading: true})
	}
	back := w.content
	if w.picked {
		back = w.choice
	}
	m.wizardStep(d, back)
}

// createList saves the new list, and adds it to the settings once that has worked.
func (m *model) createList(ask *menu, t config.List, s hostlist.Source, c hostlist.Create, branch string) tea.Cmd {
	if s.SSH != "" {
		if err := m.remoteBlocked(); err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
	}
	m.status = ""
	p := &terminal.Task{In: os.Stdin, Out: os.Stdout, ErrOut: os.Stderr, Wait: branch != ""}
	p.Do = func(in io.Reader, out, errOut io.Writer) error { return s.Publish(m.ctx, c, branch, in, out, errOut) }
	done := func(err error) tea.Msg {
		return wizardSavedMsg{list: t, ask: ask, branch: branch, empty: len(c.List.Hosts)+len(c.List.Tunnels) == 0, err: err}
	}
	if s.File != "" { // needs no terminal
		return func() tea.Msg { return done(p.Do(nil, io.Discard, io.Discard)) }
	}
	return tea.Exec(p, done)
}

// created takes the new list over.
func (m *model) created(msg wizardSavedMsg) tea.Cmd {
	if msg.err != nil {
		if m.menu == nil && m.form == nil && m.prompt == nil {
			m.menu = msg.ask
		}
		m.say(oneLine(msg.err.Error()), true)
		return nil
	}
	m.endWizard()
	if err := config.AddList(m.settings, msg.list); err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	m.reloadLists()
	at := slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == msg.list.Name })
	if at < 0 {
		return nil
	}
	if msg.empty && msg.branch == "" { // nothing to agree to
		s := m.lists.all[at].source
		l, err := s.Read(m.ctx)
		if err == nil {
			err = s.Accept(l)
		}
		if err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
		m.openLists()
		cmd := m.editList(at)
		m.say(i18n.Tf("List %s created. n adds the first entry.", msg.list.Name), false)
		return cmd
	}
	return m.published(publishedMsg{name: msg.list.Name, branch: msg.branch})
}
