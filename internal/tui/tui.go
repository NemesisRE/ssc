// Package tui is ssc's interactive interface.
package tui

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/archive"
	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/favorites"
	"github.com/NemesisRE/ssc/internal/hostkeys"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/inventory"
	"github.com/NemesisRE/ssc/internal/keyboard"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/release"
	"github.com/NemesisRE/ssc/internal/results"
	"github.com/NemesisRE/ssc/internal/search"
	"github.com/NemesisRE/ssc/internal/snippets"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/terminal"
	"github.com/NemesisRE/ssc/internal/transfer"
)

const doubleClick = 500 * time.Millisecond

type tab int

const (
	// What people connect with comes first, then what is behind it.
	tabHosts tab = iota
	tabBastions
	tabTunnels
	tabPatterns
	tabSnippets
	// Hidden by default, opened via 6 or the command prompt.
	tabNetworks
	// The tags with their hosts, hidden as well, opened via 8.
	tabTags
	// These are needed rarely, see shown.
	tabShared
	tabImport
	tabExport
	tabList
	tabKeys
	tabCleanup
	tabArchive
	tabFiles
	tabResults
	tabMessages
	// The column with the shared lists, which opens beside the views before.
	tabLists
	tabCount
)

// drawing keeps the rows while one picture is drawn. Several parts of it need them,
// and with many hosts they take most of the time.
type drawing struct {
	cells   map[tab][][]string
	visible map[tab][]int
	tags    []tagRow

	// These are set while the columns are drawn one after the other, see renderColumns.
	layout *layout
	column *column
	active bool // has the keys
	quiet  bool // shows no cursor
}

type model struct {
	ctx         context.Context
	path        string
	resolver    sshconfig.Resolver
	hasKeychain *bool // see keychain, nil until somebody needs it
	control     *control.Manager
	writing     writeLock
	keyboard    keyboard.Keyboard
	foreign     bool // the keyboard has typed something that is not Latin
	firstG      bool // the last key was a g, which does nothing until the second one

	survey  *sshconfig.Survey
	loadErr error
	open    openMsg
	lookups int
	guesses guesses
	panes   func() []panes.Place // where several sessions fit, nil to find out
	places  struct {
		list  []panes.Place
		known bool
	}
	tags    *tags.Store // nil if the file cannot be read
	tagsErr string
	tagFile string
	favs    *favorites.Store // nil if the file cannot be read
	favErr  string
	favFile string
	watch   watch
	steps   steps
	// settings is ssc's own config file, empty if there is no place for it.
	settings    string
	settingsErr string
	own         config.Config
	filter      map[string][]string // field key -> wanted values
	// sort is the key of the column that sorts the hosts, empty for the name.
	sort       string
	descending bool
	// filters, orders and marks are the same for the other views that have them.
	filters   map[tab]map[string][]string
	orders    map[tab]state.Order
	marks     map[tab]map[string]bool
	span      span    // the last selection from one row to another
	applies   [][]int // hosts of each pattern
	inherited inheritedTags
	repeats   []bool // which hosts only repeat another one, for a tunnel
	imports   imports
	// exporting and exportTarget say what the selected hosts are for, see target.
	exporting    bool
	exportTarget string
	kept         map[string]imports // the views of other targets, with what was selected
	reach        reachState
	keys         keyState
	lists        listState
	columns      columns
	cleanup      cleanup
	archive      archived
	snippets     snippetState
	networks     networkState
	runs         runState
	saved        savedResults
	coloured     struct { // the last output, see outputOf
		text string
		draw.Source
	}
	files   filesState
	preview bool // the files of a host have a preview beside them, instead of this computer
	sliding int  // steps that the columns of the files still have to move
	backups transfer.Backups
	why     func() tea.Cmd // goes on with a diagnosis after the login to a jump host
	asking  *asking        // open connections that have to answer first
	wizard  *listWizard    // the shared list that is being set up
	// knownHosts and hostsFile are what the import reads.
	knownHosts, hostsFile string

	// connections is the file with the last connections, last is what it says.
	connections string
	last        state.Log

	stateFile string // remembers sorting and details, empty if there is no place

	width, height int
	tab           tab
	back          tab           // where Esc leads from a view without a permanent title
	cursor        [tabCount]int // position within the filtered rows
	offset        [tabCount]int // first visible row
	side          [tabCount]int // steps to the right, see table
	query         string
	searching     bool
	status        string
	statusBad     bool
	said          int                                 // counts the messages
	quitSaid      int                                 // the message of the first q, see quit
	showURL       func(context.Context, string) error // for tests, nil starts the browser
	drawing       *drawing                            // only while render runs
	menu          *menu
	prompt        *prompt
	form          *form
	opener        string // the last key outside of a window, which closes what it has opened

	lastClick    time.Time
	lastClickRow int
	now          func() time.Time
	looked       time.Time // when ssc last looked for new versions, see lookAgain
	updates      updates
	noDetails    bool // the user has closed them
	inDetails    bool // the keys scroll the details, see scrolling
	scrolled     scrolled
	after        func(time.Duration, tea.Msg) tea.Cmd // nil keeps all messages
}

type (
	surveyMsg struct {
		survey *sshconfig.Survey
		err    error
		reload bool // the user asked for it
		quiet  bool // somebody else has changed the config, see look
	}
	sessionMsg struct {
		program string // ssh if empty
		host    string
		done    string // what to say if it worked
		err     error
	}
)

// Settings is ssc's own config file and what is wrong with it, if anything.
type Settings struct {
	config.Config
	Path string
	Err  error
}

// Run opens the interface and returns when the user leaves it.
func Run(ctx context.Context, path, version string, r sshconfig.Resolver, own Settings) error {
	m := newModel(ctx, path, r)
	m.settings, m.own, m.after = own.Path, own.Config, later
	draw.Use(own.Theme, own.ColorTheme, own.NerdFont)
	m.keyboard = keyboard.New(own.Keyboard)
	if own.Err != nil {
		m.settingsErr = oneLine(own.Err.Error())
	}
	defer m.control.Close()
	defer m.endFiles()
	defer m.endRun()
	if file, err := tags.DefaultPath(); err == nil {
		m.openTags(file)
	}
	if file, err := favorites.DefaultPath(); err == nil {
		m.openFavorites(file)
	}
	if file, err := archive.DefaultPath(); err == nil {
		m.archive.path = file
	}
	if file, err := snippets.DefaultPath(); err == nil {
		m.snippets.path = file
	}
	if file, err := network.DefaultPath(); err == nil {
		m.networks.path = file
		m.openNetworks()
	}
	if old, err := transfer.DefaultBackups(); err == nil {
		m.backups = old
	}
	if file, err := state.DefaultPath(); err == nil {
		m.loadView(file)
	}
	if file, err := state.ConnectionsPath(); err == nil {
		m.connections = file
	}
	if dir, err := results.DefaultDir(); err == nil {
		m.saved.dir = dir
		m.tidyResults()
		m.readResults()
	}
	if file, err := state.ChecksPath(); err == nil {
		m.reach.file = file
	}
	if file, err := state.HistoryPath(); err == nil {
		m.reach.history = file
		m.reach.answered, _ = state.AddHistory(file, nil)
	}
	m.updates.build = release.Current(version)
	if file, err := release.DefaultPath(); err == nil {
		m.updates.source.File = file
	}
	if dir, err := hostlist.DefaultDir(); err == nil {
		m.lists.dir = dir
		m.openLists()
		if own.Err == nil {
			m.tidyLists()
		}
	}
	m.hostsFile = inventory.HostsPath()
	if home, err := sshconfig.HomeDir(); err == nil {
		m.knownHosts = filepath.Join(home, ".ssh", "known_hosts")
	}
	// Closing the terminal must not end ssc within a change either.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	final, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	if err := errors.Join(err, m.writing.finish(os.Stderr)); err != nil {
		return err
	}
	if m, ok := final.(*model); ok {
		return m.loadErr
	}
	return nil
}

func newModel(ctx context.Context, path string, r sshconfig.Resolver) *model {
	return &model{
		ctx: ctx, path: path, resolver: r, control: control.New(r), keyboard: keyboard.New(""),
		filter: map[string][]string{}, now: time.Now, lastClickRow: -1,
	}
}

// openTags reads the tag file. If that fails, tags are off: saving would
// otherwise overwrite a file that ssc does not understand.
func (m *model) openTags(file string) {
	m.tagFile = file
	store, err := tags.Open(file)
	if err != nil {
		m.tags, m.tagsErr = nil, i18n.Tf("The tags cannot be read: %v", err)
		return
	}
	m.tags, m.tagsErr = store, ""
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.load(false), tick(), m.lookSoon(), m.fetchAllLists(false), m.checkUpdates())
}

func (m *model) load(reload bool) tea.Cmd {
	return func() tea.Msg {
		s, err := sshconfig.Take(m.ctx, m.path, m.resolver)
		return surveyMsg{survey: s, err: err, reload: reload}
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	said, leaving := m.said, m.leaving()
	tab, view, preview, before := m.tab, m.view(), m.preview, m.shownColumns()
	next, cmd := m.update(msg)
	m.followLists()
	m.followGroup()
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseClickMsg:
		if leaving {
			m.stay()
		}
	}
	_, resized := msg.(tea.WindowSizeMsg)
	switch {
	case m.view() != view || resized:
		m.sliding = 0
	case tab != tabFiles:
		cmd = tea.Batch(cmd, m.slideColumns(before))
	case m.preview != preview:
		cmd = tea.Batch(cmd, m.slide())
	}
	if look := m.lookIntoFile(); look != nil {
		cmd = tea.Batch(cmd, look)
	}
	if m.said != said {
		if forget := m.forget(); forget != nil {
			cmd = tea.Batch(cmd, forget)
		}
	}
	return next, cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.tooSmall() {
		switch key := msg.(type) {
		case tea.KeyPressMsg:
			if key.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m, nil // nobody sees what it would do
		case tea.MouseMsg, tea.PasteMsg:
			return m, nil
		}
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.menu != nil && m.menu.resize != nil {
			next := m.menu.resize()
			next.back, next.at, next.scroll = m.menu.back, m.menu.at, m.menu.scroll
			m.menu = next
		}
		m.clamp()
	case surveyMsg:
		return m, m.loaded(msg)
	case sessionMsg:
		m.readConnections()
		if msg.err != nil {
			text := i18n.Tf("%s to %s ended with an error: %v", cmp.Or(msg.program, "ssh"), msg.host, msg.err)
			if _, _, ok := m.keyTarget(); ok && msg.program == "ssh" {
				text += ". " + i18n.T("W finds out why.")
			}
			m.say(text, true)
		}
		cmd := tea.Batch(m.refresh(msg.done), m.look(false)) // nothing was read during the session
		goOn := m.why
		if m.why = nil; msg.err != nil {
			return m, tea.Batch(cmd, m.afterFailure(msg.host))
		}
		if goOn != nil {
			return m, tea.Batch(cmd, goOn())
		}
		return m, cmd
	case commandMsg:
		m.commandEnded(msg)
		return m, m.refresh("")
	case panesMsg:
		return m, m.openedPanes(msg)
	case lookMsg:
		return m, m.look(true)
	case lookedMsg:
		return m, m.lookedAt(msg)
	case keysMsg:
		m.gotKeys(msg)
	case sameKeysMsg:
		m.gotSameKeys(msg)
	case identitiesMsg:
		m.gotIdentities(msg)
	case whyMsg:
		return m, m.gotWhy(msg)
	case hostKeyMsg:
		m.gotHostKey(msg)
	case copiedMsg:
		m.copied(msg)
	case actionMsg:
		if msg.err != nil {
			m.say(oneLine(msg.err.Error()), true)
		} else if msg.final != "" {
			m.noUndo(msg.final)
		}
		if m.tab == tabKeys {
			return m, tea.Batch(m.refresh(msg.done), m.readAllKeys())
		}
		return m, m.refresh(msg.done)
	case answeredMsg:
		return m, m.answered(msg)
	case stillAskingMsg:
		m.stillAsking(msg)
	case droppedMsg:
		return m, m.dropped(msg)
	case fleetMsg:
		return m, m.gotResults(msg)
	case filesReadMsg:
		return m, m.gotFolder(msg)
	case filesHasMsg:
		return m, m.gotFolders(msg)
	case filesCheckedMsg:
		m.askCopyFiles(msg)
	case filesTriedMsg:
		m.askTried(msg)
	case slideMsg:
		return m, m.slideOn()
	case previewSoonMsg:
		return m, m.readPreview(msg)
	case previewMsg:
		m.gotPreview(msg)
	case fileReadMsg:
		return m, m.gotFile(msg)
	case fileEditedMsg:
		return m, m.fileEdited(msg)
	case fileSavedMsg:
		return m, m.fileSaved(msg)
	case sudoMsg:
		return m, m.gotSudo(msg)
	case reachMsg:
		return m, m.reached(msg)
	case networksCheckedMsg:
		return m, m.gotNetworks(msg)
	case listsMsg:
		m.fetchedLists(msg)
	case publishedMsg:
		return m, m.published(msg)
	case wizardFoundMsg:
		return m, m.accessChecked(msg)
	case wizardHostsMsg:
		m.hostsFound(msg)
		return m, nil
	case wizardSavedMsg:
		return m, m.created(msg)
	case importMsg:
		return m, m.imported(msg)
	case importPlanMsg:
		return m, m.confirmImport(msg)
	case releasesMsg:
		m.gotReleases(msg)
	case movePlanMsg:
		return m, m.confirmMove(msg)
	case editedMsg:
		return m, m.editorClosed(msg)
	case checkedMsg:
		return m, m.checked(msg)
	case planMsg:
		m.planned(msg)
	case undoneMsg:
		return m, m.stepTaken(msg)
	case appliedMsg:
		return m, m.applied(msg)
	case openMsg:
		m.opened(msg)
		return m, tea.Batch(m.fetchRemote(), m.autoReach())
	case forgetMsg:
		if msg.said == m.said {
			m.status = ""
		}
	case tickMsg:
		m.expireResults()
		return m, tea.Batch(m.refresh(""), tick(), m.lookAgain())
	case tea.PasteMsg:
		text := strings.TrimSpace(sshconfig.Clean(msg.Content))
		switch {
		case m.form != nil && !m.form.saving:
			if m.pasteOptions(msg.Content) {
				return m, m.replan()
			}
			m.form.fields[m.form.cursor].paste(msg.Content)
			return m, m.replan()
		case m.prompt != nil:
			if m.prompt.secret {
				text = ""
				m.prompt.paste(msg.Content)
			}
			m.prompt.insert(text)
			m.prompt.err, m.prompt.picked, m.prompt.typed = "", -1, true
		case m.searching:
			m.setQuery(m.query + text)
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.MouseClickMsg:
		switch msg.Button {
		case tea.MouseLeft:
			return m, m.click(msg.X, msg.Y, msg.Mod.Contains(tea.ModShift) || msg.Mod.Contains(tea.ModAlt))
		case tea.MouseRight:
			m.rightClick(msg.X, msg.Y)
		}
	case tea.MouseWheelMsg:
		delta := map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}[msg.Button]
		if msg.Mod == tea.ModShift && delta != 0 {
			msg.Button = map[int]tea.MouseButton{-1: tea.MouseWheelLeft, 1: tea.MouseWheelRight}[delta]
			delta = 0
		}
		switch {
		case m.form != nil && m.form.drop == nil && m.menu == nil && m.prompt == nil:
			m.scrollForm(delta, map[tea.MouseButton]int{tea.MouseWheelLeft: -1, tea.MouseWheelRight: 1}[msg.Button])
		case msg.Button == tea.MouseWheelLeft && m.prompt == nil && m.form == nil:
			m.sideways(-1)
		case msg.Button == tea.MouseWheelRight && m.prompt == nil && m.form == nil:
			m.sideways(1)
		case delta == 0:
		case m.menu != nil:
			m.menu.step(delta)
		case m.prompt != nil:
			m.prompt.step(delta)
		case m.form != nil && m.form.drop != nil:
			if _, ok := m.form.optionAt(); ok {
				return m, m.optionKey(tea.KeyPressMsg{}, map[int]string{-1: "up", 1: "down"}[delta])
			}
			m.moveDrop(delta)
		case m.form != nil:
		case m.overDetails(msg.X, msg.Y):
			m.scrollDetails(delta)
		case m.overInfo(msg.X, msg.Y):
			m.scrollInfo(delta)
		case m.overFiles(msg.Y) && m.sideAt(msg.X) != m.files.at:
			m.toSide(m.sideAt(msg.X))
			m.move(delta)
		default:
			if t, ok := m.columnAt(msg.X, msg.Y); ok {
				m.toColumn(t)
			}
			m.move(delta)
		}
	}
	return m, nil
}

func (m *model) loaded(msg surveyMsg) (cmd tea.Cmd) {
	defer func() {
		switch m.tab {
		case tabKeys:
			cmd = tea.Batch(cmd, m.readAllKeys())
		case tabCleanup:
			cmd = tea.Batch(cmd, m.readSameKeys())
		}
	}()
	if msg.err != nil {
		if m.survey == nil && missing(msg.err) {
			return m.askSetup()
		}
		if m.survey == nil {
			m.loadErr = msg.err
			return tea.Quit
		}
		m.say(msg.err.Error(), true)
		return nil
	}
	// Keep the selected host selected, even if the list has changed.
	var keep sshconfig.Host
	var had bool
	m.atHosts(func() { keep, had = m.selectedHost() })
	member, inside := sshconfig.Host{}, m.grouped()
	if inside {
		member, inside = m.selectedHost()
	}
	suspect := m.suspectKey()
	problems := 0
	if m.survey != nil {
		problems = len(m.survey.Problems)
	}
	m.survey, m.cleanup.rows = msg.survey, nil // the rows are places in the old one
	m.findRepeats()
	m.findApplies()
	m.keepMarks(tabHosts, m.hosts())
	if had {
		m.atHosts(func() { m.selectHost(keep.Name) })
	}
	if inside {
		defer func() { m.selectHost(member.Name) }()
	}
	m.combineLists()
	m.readConnections()
	m.openArchive()
	m.openSnippets()
	m.openNetworks()
	m.readRecords()
	m.keepOn(tabCleanup, suspect)
	m.clamp()
	switch n := len(m.survey.Problems); {
	case m.tagsErr != "":
		m.say(m.tagsErr, true)
	case m.settingsErr != "":
		m.say(m.settingsErr, true)
	case m.archive.err != "":
		m.say(m.archive.err, true)
	case m.snippets.err != "":
		m.say(m.snippets.err, true)
	case m.networks.err != "":
		m.say(m.networks.err, true)
	case msg.quiet && n <= problems:
		m.say(i18n.T("The SSH config has changed, ssc has read it again."), false)
	case n > 0:
		m.say(i18n.Count(n, "%d problem in your SSH config, details with 0", "%d problems in your SSH config, details with 0", n), true)
	case msg.reload:
		m.say(i18n.T("Config reloaded."), false)
	}
	var cmds []tea.Cmd
	if len(m.networkRows()) > 0 && !m.networks.checking {
		cmds = append(cmds, m.checkNetworks(false))
	}
	if m.imports.done || m.tab.picks() { // some may be in the config now
		cmds = append(cmds, m.scanImports(m.imports.done))
	}
	cmds = append(cmds, m.refresh(""))
	return tea.Batch(cmds...)
}

func (m *model) selectHost(name string) {
	for pos, i := range m.visible(tabHosts) {
		if m.survey.Hosts[i].Name == name {
			m.cursor[tabHosts] = pos
		}
	}
}

// typing reports whether letters are text now, not commands.
func (m *model) typing() bool {
	switch {
	case m.menu != nil:
		return m.menu.typing
	case m.form != nil, m.prompt != nil:
		return true
	}
	return m.searching
}

// textKeys reports whether letters are text now. Unlike for typing, a dropdown takes them
// as commands if its field has no text.
func (m *model) textKeys() bool {
	if f := m.form; m.menu == nil && f != nil && f.drop != nil {
		if r, ok := f.optionAt(); ok {
			return r.line()
		}
		return f.fields[f.drop.field].one
	}
	return m.typing()
}

func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	if msg.Code == tea.KeyCapsLock || msg.Code >= tea.KeyLeftShift && msg.Code <= tea.KeyIsoLevel5Shift {
		return nil // only some terminals report these
	}
	if msg.Code == tea.KeySpace && msg.Mod.Contains(tea.ModCtrl) {
		if m.control.Children || m.menu != nil || m.typing() {
			return nil // on Windows also Ctrl, Shift or Alt alone, so Ctrl+S would first change a choice
		}
		msg = char('-') // as in k9s
	}
	if !m.typing() || msg.Text == "" {
		var foreign bool
		msg, foreign = m.keyboard.Command(msg)
		m.foreign = m.foreign || foreign
	}
	name := msg.String()
	if name == "g" && !m.textKeys() { // gg is the first row everywhere, as in Vim
		if m.firstG = !m.firstG; m.firstG {
			return nil
		}
		name = "home"
	}
	m.firstG = false
	switch {
	case name == "ctrl+c":
		return tea.Quit
	case m.menu != nil:
		return m.menuKey(name)
	case m.form != nil && name == "?" && m.form.asksHelp():
		m.openHelp(m.form)
		return nil
	case m.form != nil && m.form.live && name == m.opener: // no field of it has text
		if m.form.drop != nil {
			m.closeDrop(false)
		}
		return m.formKey(msg, "esc")
	case m.form != nil:
		return m.formKey(msg, name)
	case m.prompt != nil:
		return m.promptKey(msg, name)
	}
	m.opener = name
	if name == "esc" && m.asking != nil {
		m.stopAsking()
		return nil
	}
	switch name {
	case "up", "ctrl+p":
		m.walk(-1)
	case "down", "ctrl+n":
		m.walk(1)
	case "left":
		m.goSideways(-1)
	case "right":
		m.goSideways(1)
	case "shift+left":
		m.sideways(-1)
	case "shift+right":
		m.sideways(1)
	case "shift+up":
		m.shiftWalk(-1)
	case "shift+down":
		m.shiftWalk(1)
	case "shift+pgup":
		m.shiftWalk(-m.rowsHeight())
	case "shift+pgdown":
		m.shiftWalk(m.rowsHeight())
	case "shift+home":
		m.shiftWalk(-toTheEnd)
	case "shift+end":
		m.shiftWalk(toTheEnd)
	case "pgup":
		m.walk(-m.rowsHeight())
	case "pgdown":
		m.walk(m.rowsHeight())
	case "tab", "shift+tab": // there are only two places
		m.switchPlace()
	case "enter":
		if m.typesPath() {
			return m.goToPath()
		}
		if m.searching { // back to the keys for the rows, with what was found
			m.searching = false
			return nil
		}
		return m.enter()
	case "esc":
		if m.scrolling() {
			m.inDetails = false
			return nil
		}
		if !m.searching && m.query == "" && m.marking() {
			m.clearMarks()
			return nil
		}
		if s := m.files.active(); m.tab == tabFiles && !m.searching && m.query == "" && len(s.marks) > 0 {
			s.marks, m.span = nil, span{}
			return nil
		}
		if !m.searching && m.query == "" {
			switch {
			case m.leaveColumn():
				return nil
			case !m.view().permanent():
				return m.show(m.back)
			case m.lists.only.any() && m.view().hasLists():
				m.chooseAll()
				return nil
			}
		}
		m.searching = false
		m.keepRow(func() { m.setQuery("") })
	default:
		if m.searching {
			m.setQuery(editText(m.query, msg, name))
			return nil
		}
		return m.command(name)
	}
	return nil
}

// command runs a single-key command. Every action the mouse offers is here too.
func (m *model) command(name string) tea.Cmd {
	switch name {
	case "1", "2", "3", "4", "5", "6":
		return m.visit(tab(name[0] - '1'))
	case "8":
		return m.visit(tabTags)
	case "0": // always the last one, however many there are
		return m.show(tabMessages)
	case "I":
		return m.visit(tabImport)
	case "X":
		return m.export()
	case "Z":
		return m.visit(tabCleanup)
	case "R":
		return m.visit(tabArchive)
	case "Y":
		return m.askResults()
	case "k":
		m.walk(-1)
	case "j":
		m.walk(1)
	case "h":
		m.goSideways(-1)
	case "l":
		m.goSideways(1)
	case "ctrl+u":
		m.walk(-max(1, m.rowsHeight()/2))
	case "ctrl+d":
		m.walk(max(1, m.rowsHeight()/2))
	case "ctrl+b":
		m.walk(-m.rowsHeight())
	case "ctrl+f":
		m.walk(m.rowsHeight())
	case "home": // also gg, see key
		m.walk(-toTheEnd)
	case "end", "G":
		m.walk(toTheEnd)
	case "s", "/":
		m.searching, m.inDetails = true, false
	case "r":
		switch m.tab {
		case tabFiles:
			return m.filesCommand(name)
		case tabLists:
			return m.sourceCommand(name)
		}
		return m.load(true)
	case "ctrl+z":
		return m.undo()
	case "ctrl+y":
		return m.redo()
	case "?":
		m.openMenu(m.keysMenu(-1))
	case "m":
		if d := m.rowMenu(); d != nil {
			m.openMenu(d)
		}
	case "7":
		if m.survey != nil {
			return m.toggleLists()
		}
	case ",":
		m.openForm(m.settingsForm(0))
	case ".":
		m.openMenu(m.pathsMenu())
	case "q":
		return m.quit()
	case "-":
		if m.survey != nil && m.hasBoxes() && !m.scrolling() {
			m.spanHere()
		}
	case "a":
		m.span = span{}
		switch {
		case m.survey == nil:
		case m.tab.marks():
			m.markAll()
		case m.tab == tabFiles:
			return m.filesCommand(name)
		case m.tab.picks():
			return m.importCommand(name)
		}
	case "c":
		switch {
		case m.survey == nil:
		case m.tab == tabPatterns:
			m.fixSelectedPattern()
		case m.tab == tabMessages:
			if n, ok := m.selectedMessage(); ok && n.problem != nil {
				return m.fixProblem(*n.problem)
			}
		}
	case "L":
		if m.survey != nil && (m.tab == tabHosts || m.tab == tabTunnels) {
			return m.shareHost()
		}
		if m.tab == tabSnippets {
			return m.snippetCommand(name)
		}
		if m.tab == tabNetworks {
			return m.networkCommand(name)
		}
	case "N":
		if m.survey != nil && (m.tab == tabHosts || m.tab == tabBastions) {
			m.networkMenu()
		}
	case "H":
		return m.askHostKeys()
	case "S":
		if m.control.Children {
			m.say(i18n.T("Windows has no sockets. The jump hosts and tunnels show what is open."), false)
			return nil
		}
		return m.visit(tabShared)
	case "O":
		if m.survey != nil && m.tab == tabTunnels {
			return m.openBrowser()
		}
	case "W":
		return m.askWhy()
	case "K":
		return m.askIdentities()
	case "B":
		if m.tab == tabFiles {
			return m.askFileBackup()
		}
		if m.survey != nil {
			m.askBackup()
		}
	case "C":
		if m.survey != nil {
			return m.askSetup()
		}
	case "E":
		if m.tab == tabFiles { // there is no form, so both keys lead to the editor
			return m.editFile()
		}
		if m.survey != nil {
			return m.openEditor()
		}
	case "f":
		if m.survey != nil && m.tab.hasFilter() {
			m.openMenu(m.filterMenu())
		}
	case "F":
		if m.survey != nil && m.tab.hasFavorites() {
			return m.toggleFavorite()
		}
	case "d":
		m.toggleDetails()
	case "U":
		return m.showUpdates()
	case "v":
		if m.survey != nil {
			return m.askMove()
		}
	case "y":
		m.askCopy()
	case "n", "e", "D":
		if c, ok := m.selectedConnection(); ok && name == "D" {
			return m.askDisconnectOrRemove(c)
		}
		switch {
		case m.survey == nil:
		case m.tab == tabList:
			return m.listCommand(name)
		case m.tab == tabLists:
			return m.sourceCommand(name)
		case m.tab == tabSnippets:
			return m.snippetCommand(name)
		case m.tab == tabNetworks:
			return m.networkCommand(name)
		case m.tab == tabTags:
			return m.tagCommand(name)
		case m.tab == tabResults:
			switch {
			case name != "D":
			case m.runs.going():
				m.stopRun()
			default:
				m.forgetGroup()
			}
		case m.tab == tabFiles:
			if name == "e" {
				return m.editFile()
			}
		case m.tab == tabKeys && name == "D":
			return m.askRemoveKeys()
		case m.tab == tabCleanup, m.tab == tabArchive:
			if name == "D" {
				return m.cleanupCommand(name)
			}
		default:
			return m.editCommand(name)
		}
	default:
		switch {
		case m.survey == nil:
		case m.tab == tabHosts:
			return m.hostCommand(name)
		case m.tab == tabBastions:
			return m.bastionCommand(name)
		case m.tab == tabPatterns && name == "t":
			m.tagMenu()
		case m.tab == tabTags:
			return m.tagCommand(name)
		case m.tab == tabFiles:
			return m.filesCommand(name)
		case m.tab == tabNetworks:
			return m.networkCommand(name)
		case m.tab == tabCleanup, m.tab == tabArchive:
			return m.cleanupCommand(name)
		case m.tab.picks():
			return m.importCommand(name)
		case m.tab == tabList:
			return m.listCommand(name)
		case m.tab == tabLists:
			return m.sourceCommand(name)
		}
	}
	return nil
}

func (m *model) bastionCommand(name string) tea.Cmd {
	switch name {
	case "p":
		if i, ok := m.selected(); ok {
			return m.checkReach(m.bastionTargets(i))
		}
	case "P":
		return m.checkReach(m.bastionTargets(m.visible(tabBastions)...))
	}
	return nil
}

func (m *model) hostCommand(name string) tea.Cmd {
	switch name {
	case "b":
		return m.toggleHostBastion()
	case "p":
		if rows, _ := m.markedHosts(); len(rows) > 0 {
			return m.checkReach(m.hostTargets(rows...))
		}
		if i, ok := m.selected(); ok {
			return m.checkReach(m.hostTargets(i))
		}
	case "P":
		return m.checkReach(m.hostTargets(m.visible(tabHosts)...))
	case "space":
		m.toggleSelected()
	case "x":
		if rows, hidden := m.markedHosts(); len(rows) > 0 {
			return m.askArchive(rows, hidden)
		}
		if i, ok := m.selected(); ok {
			return m.askArchive([]int{i}, 0)
		}
	case "M":
		if rows, hidden := m.markedHosts(); len(rows) > 0 {
			return m.askConnect(m.namesOf(rows), hidden)
		}
		if i, ok := m.selected(); ok {
			return m.askConnect(m.namesOf([]int{i}), 0)
		}
	case "J":
		if rows, hidden := m.markedHosts(); len(rows) > 0 {
			m.askSnippet(m.namesOf(rows), hidden)
		} else if i, ok := m.selected(); ok {
			m.askSnippet(m.namesOf([]int{i}), 0)
		}
	case "z":
		if rows, hidden := m.markedHosts(); len(rows) > 0 {
			return m.askFiles(m.namesOf(rows), hidden)
		}
		if i, ok := m.selected(); ok {
			return m.askFiles(m.namesOf([]int{i}), 0)
		}
	case "!":
		m.askCommand()
	case "t":
		m.tagMenu()
	case "T":
		if h, ok := m.selectedHost(); ok {
			if m.survey.Config.IncludedFile(edit.TunnelFile) == "" {
				return m.askSetup()
			}
			m.askTunnelKind(h.Name)
		}
	case "o":
		m.openMenu(m.sortMenu())
	}
	return nil
}

// enter runs the main action of the selected row.
func (m *model) enter() tea.Cmd {
	i, ok := m.selected()
	if !ok {
		return nil
	}
	switch m.tab {
	case tabHosts:
		if rows, _ := m.markedHosts(); len(rows) > 0 {
			m.openMenu(m.markedMenu(rows))
			return nil
		}
		return m.connect(m.survey.Hosts[i].Name)
	case tabBastions:
		return m.toggleBastion(m.survey.Bastions[i])
	case tabTunnels:
		return m.toggleTunnel(m.survey.Hosts[m.tunnels()[i]].Name)
	case tabImport, tabExport:
		return m.planImport()
	case tabShared:
		return m.endConnection()
	case tabList:
		return m.listCommand("enter")
	case tabLists:
		return m.sourceCommand("enter")
	case tabCleanup, tabArchive:
		return m.cleanupCommand("enter")
	case tabSnippets:
		return m.runSelectedSnippet()
	case tabNetworks:
		return m.networkCommand("enter")
	case tabTags:
		return m.tagCommand("enter")
	case tabResults:
		m.showOutput(m.runs.groups[i], m.runs.snippet.Name)
	case tabFiles:
		return m.openFolder()
	case tabMessages:
		return m.messages()[i].run()
	}
	return nil
}

// click is a left click. With upTo, it selects all rows up to the one below the mouse.
func (m *model) click(x, y int, upTo bool) tea.Cmd {
	if m.menu != nil || m.prompt != nil {
		for _, z := range m.zonesOf(m.bottom()) {
			if y == z.y && x >= z.from && x < z.to {
				return z.click()
			}
		}
	}
	if m.menu != nil {
		return m.clickMenu(x, y)
	}
	if m.prompt != nil {
		if cmd, done := m.clickPrompt(x, y); done {
			return cmd
		}
	}
	if m.form == nil {
		m.opener = "" // no key has opened what comes now
	}
	if t, ok := m.columnAt(x, y); ok && m.form == nil {
		m.toColumn(t)
	}
	for _, z := range m.zones() {
		if y == z.y && x >= z.from && x < z.to {
			if y != m.bottom().y { // the letter of a button is no text for the search
				m.searching = false
			}
			return z.click()
		}
	}
	if m.form != nil {
		m.closeDrop(false)
		return nil
	}
	if m.overDetails(x, y) {
		m.searching, m.inDetails = false, true
		return nil
	}
	if m.overFiles(y) {
		m.toSide(m.sideAt(x))
	}
	row, ok := m.rowAt(x, y)
	if !ok {
		return nil
	}
	m.inDetails = false
	if upTo && m.hasBoxes() {
		from := m.cursor[m.tab]
		m.cursor[m.tab], m.lastClickRow, m.searching = row, -1, false
		m.spanTo(from, row)
		return nil
	}
	again := row == m.lastClickRow && m.now().Sub(m.lastClick) < doubleClick
	m.cursor[m.tab] = row
	m.lastClickRow, m.lastClick = row, m.now()
	if m.tab.picks() { // a click selects, but never creates
		return m.importCommand("space")
	}
	if m.overBox(x) {
		m.lastClickRow = -1
		m.toggleSelected()
		return nil
	}
	if from := m.column().x + m.layout().left + len(m.beforeRow()) - lipgloss.Width(pickMark(true)); m.marking() && x >= from && x < from+lipgloss.Width(pickMark(true)) {
		m.lastClickRow = -1
		m.toggleSelected()
		return nil
	}
	if again {
		m.lastClickRow = -1
		return m.enter()
	}
	return nil
}

func (m *model) rowAt(x, y int) (row int, ok bool) {
	first := m.layout().rows
	if m.tab == tabFiles {
		above, _ := m.filesShape()
		first += above
	}
	row = y - first + m.offset[m.tab]
	left := m.column().x
	if m.previewing() {
		left, _ = m.sidePlace(m.files.at)
	}
	return row, y >= first && y < first+m.rowsHeight() && x >= left && x < left+m.listWidth() && row < m.rowCount()
}

// rightClick selects a row and shows what can be done with it.
func (m *model) rightClick(x, y int) {
	if m.form != nil || m.prompt != nil {
		return
	}
	m.menu = nil
	if m.overFiles(y) {
		m.toSide(m.sideAt(x))
	}
	if t, ok := m.columnAt(x, y); ok {
		m.toColumn(t)
	}
	row, ok := m.rowAt(x, y)
	if !ok {
		return
	}
	m.cursor[m.tab], m.lastClickRow, m.searching, m.inDetails = row, -1, false, false
	if d := m.rowMenu(); d != nil {
		d.at = &[2]int{x, y}
		m.openMenu(d)
		m.opener = "m" // the key for this menu
	}
}

// permanent reports whether a view is more than a short visit, which Esc ends.
func (t tab) permanent() bool { return t <= tabSnippets || t == tabMessages }

// marks reports whether several rows of a view can be selected for a change.
func (t tab) marks() bool { return t == tabHosts || t == tabCleanup || t == tabArchive }

// hasFavorites reports whether rows of a view can be marked as favorites.
func (t tab) hasFavorites() bool {
	return t == tabHosts || t == tabBastions || t == tabTunnels || t == tabSnippets
}

// hasFilter reports whether a view has a filter menu.
func (t tab) hasFilter() bool { return t.marks() || t.hasFavorites() || t == tabPatterns }

// picks reports whether a view collects hosts for the config, a list or a file.
func (t tab) picks() bool { return t == tabImport || t == tabExport }

// shown reports whether a view is among the titles now.
func (m *model) shown(t tab) bool {
	switch t {
	case m.view():
		return true
	case tabList:
		return len(m.unsaved()) > 0
	case tabResults:
		return m.runs.going()
	case tabMessages: // 0 opens it anyway
		return len(m.messages()) > 0
	}
	return t.permanent()
}

func (m *model) show(t tab) tea.Cmd {
	from := m.view()
	m.setColumn(from) // the search of its first column stays
	switch {
	case from.permanent(), m.tab == tabFiles && t == tabResults: // and back to the files
		m.back = from
	case t == tabFiles && m.back == tabFiles:
		m.back = tabHosts
	}
	if t == tabLists {
		return m.toLists()
	}
	m.showColumns(from, t)
	m.tab, m.inDetails = t, false
	m.lastClickRow = -1
	m.clamp()
	if from == tabFiles && t != tabFiles && t != tabResults {
		return tea.Batch(m.closeFiles(), m.entered(t))
	}
	return m.entered(t)
}

// visit is for the key of a view. In a view that Esc leaves, the same key leads back, too.
func (m *model) visit(t tab) tea.Cmd {
	if m.view() == t && !t.permanent() {
		t = m.back
	}
	return m.show(t)
}

// entered reads what a view needs.
func (m *model) entered(t tab) tea.Cmd {
	if t.picks() {
		return m.pickFor(t == tabExport, m.exportTarget)
	}
	switch t {
	case tabKeys:
		return m.readAllKeys()
	case tabCleanup:
		return m.readSameKeys()
	case tabFiles:
		return m.enterFiles()
	}
	return nil
}

// editable reports whether n, e and d work in the current view.
func (m *model) editable() bool { return m.tab <= tabPatterns }

func (m *model) setQuery(q string) {
	if q != m.query {
		m.query = q
		cursor, offset := m.cursor, m.offset
		m.cursor, m.offset = [tabCount]int{}, [tabCount]int{}
		for _, t := range []tab{m.view(), tabLists} {
			if t != m.tab { // the search is only for the column with the keys
				m.cursor[t], m.offset[t] = cursor[t], offset[t]
			}
		}
	}
}

func (m *model) move(delta int) {
	m.cursor[m.tab] += delta
	m.clamp()
}

// clamp keeps the cursor on a row and that row on the screen.
func (m *model) clamp() {
	c, o := &m.cursor[m.tab], &m.offset[m.tab]
	count, height := m.rowCount(), m.rowsHeight()
	*c = max(0, min(*c, count-1))
	*o = max(0, min(*o, count-height, *c))
	if *c >= *o+height {
		*o = *c - height + 1
	}
}

// visible returns the indexes of the rows that match the search.
func (m *model) visible(t tab) []int {
	if m.drawing == nil {
		return m.findVisible(t)
	}
	if _, known := m.drawing.visible[t]; !known {
		m.drawing.visible[t] = m.findVisible(t)
	}
	return m.drawing.visible[t]
}

func (m *model) findVisible(t tab) []int {
	var out, others []int
	if m.survey == nil {
		return nil
	}
	var texts []search.Row // of the others
	find := m.searchFor(t)
	var fields []field
	wanted := m.filterOf(t)
	if len(wanted) > 0 {
		fields = m.fieldsOf(t)
	}
	all, listed, member := m.cells(t), m.listed(t), func(int) bool { return true }
	if t == tabHosts && m.grouped() {
		member = m.inGroup()
	}
	for i, cells := range all {
		if !listed(i) || !member(i) {
			continue
		}
		if t == tabFiles && (m.typesPath() || i == 0 && m.query != "" && m.files.rows(m.files.at)[0].up) {
			if m.typesPath() {
				out = append(out, i) // the list stays while somebody types where to go
			}
			continue
		}
		if t.marks() && m.isHidden(t, i) || t.hasFilter() && !passesFilter(i, wanted, fields) {
			continue
		}
		text := m.searched(t, i, cells)
		if t == tabKeys {
			text.Hash = hostkeys.Fingerprint(m.keys.rows[i].Key)
		}
		if find.Finds(text) {
			out = append(out, i)
		} else if t != tabKeys { // "Remove all" must not take a key that was only guessed
			others, texts = append(others, i), append(texts, text)
		}
	}
	if len(out) == 0 && find.CanGuess() {
		for n, i := range others {
			if find.Guesses(texts[n]) {
				out = append(out, i)
			}
		}
	}
	if t.marks() {
		m.sortRows(t, out, all)
	}
	if t.hasFavorites() {
		m.pinFavorites(t, out)
	}
	return out
}

// keepRow shows more rows and leaves the same one selected. The next key would
// otherwise act on another host than the one that was just found.
func (m *model) keepRow(show func()) {
	row, had := m.selected()
	show()
	if pos := slices.Index(m.visible(m.tab), row); had && pos >= 0 {
		m.cursor[m.tab] = pos
	}
	m.clamp()
}

func (m *model) rowCount() int { return len(m.visible(m.tab)) }

// selected returns the index of the selected row in the survey.
func (m *model) selected() (int, bool) {
	rows := m.visible(m.tab)
	if c := m.cursor[m.tab]; c < len(rows) {
		return rows[c], true
	}
	return 0, false
}

func (m *model) selectedHost() (sshconfig.Host, bool) {
	if m.survey == nil {
		return sshconfig.Host{}, false
	}
	rows := m.visible(tabHosts)
	if c := m.cursor[tabHosts]; c < len(rows) {
		return m.survey.Hosts[rows[c]], true
	}
	return sshconfig.Host{}, false
}

// connect hands the terminal to ssh until the session ends.
func (m *model) connect(host string) tea.Cmd {
	if i := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return h.Name == host }); i >= 0 {
		h, s := m.survey.Hosts[i], m.survey.Settings[i]
		if m.refuseLoop(s) {
			return nil
		}
		if req, blocked := m.networkBlocked(h.Names(), s); blocked {
			return m.confirmNetwork(host, req, i18n.T("Connect anyway"), func() tea.Cmd { return m.connectNow(host) })
		}
	}
	return m.connectNow(host)
}

func (m *model) connectNow(host string) tea.Cmd {
	return m.ifAnswered([]string{host}, false, func() tea.Cmd { return m.startSession(host) })
}

func (m *model) startSession(host string) tea.Cmd {
	kitten := ""
	if m.own.KittenSSH {
		kitten = connect.Kitten(os.Getenv)
	}
	program, args, env, err := connect.Command(m.ctx, m.control.Self, kitten, m.resolver.Args(host))
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	cmd := exec.CommandContext(m.ctx, program, args...) //nolint:gosec // no shell, host follows "--"
	cmd.Env = env
	start := m.now().Truncate(time.Second) // as exact as the file
	loggedIn := func() bool {
		return m.connections != "" && !state.Connections(m.connections, m.path).Last(host).Before(start)
	}
	return m.foreground(&terminal.Program{Cmd: cmd, LoggedIn: loggedIn}, i18n.Tf("Connection to %s closed.", host), host)
}

// foreground runs a command that needs the terminal.
func (m *model) foreground(s *terminal.Program, done, host string) tea.Cmd {
	m.status = ""
	return tea.Exec(s, func(err error) tea.Msg {
		if errors.Is(err, terminal.ErrLost) {
			return sessionMsg{done: i18n.Tf("The connection to %s has ended: closed by the host, or the network is gone.", host)}
		}
		if err != nil {
			program := strings.TrimSuffix(filepath.Base(s.Cmd.Path), ".exe")
			if program == "kitten" { // it only hands on what ssh says
				program = "ssh"
			}
			return sessionMsg{program: program, host: host, err: err}
		}
		return sessionMsg{done: done}
	})
}
