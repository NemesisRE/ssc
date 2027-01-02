package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/results"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// lookForChanges is how often ssc looks whether somebody else has changed its files, such as
// ssc in another window. Reading some small files is cheap, and also works for files that
// an Include finds only now. ssh is only asked if something has changed.
const lookForChanges = 2 * time.Second

type (
	// watch is what ssc has seen at the last look.
	watch struct {
		own    string // digest of ssc's own files
		failed string // digest of a config that cannot be used, to ask ssh only once
		errors int    // looks in a row that could not read the config
	}
	lookMsg struct{}
	// lookedMsg brings what is new since from.
	lookedMsg struct {
		from   *sshconfig.Survey
		survey *sshconfig.Survey // nil if it has not changed
		digest string            // of the config
		err    error
		own    string
		net    string // fingerprint of active local interfaces
		again  bool   // this look is one of the regular ones
	}
)

func (m *model) lookSoon() tea.Cmd {
	return tea.Tick(lookForChanges, func(time.Time) tea.Msg { return lookMsg{} })
}

// occupied reports whether something is open that belongs to the rows as they are now.
// A menu would otherwise act on another host than the one it was opened for.
func (m *model) occupied() bool {
	return m.survey == nil || m.menu != nil || m.form != nil || m.prompt != nil
}

// look finds out in the background what somebody else has changed.
func (m *model) look(again bool) tea.Cmd {
	if m.occupied() {
		if again {
			return m.lookSoon()
		}
		return nil
	}
	dir := m.saved.dir
	msg, files, failed, checkNet := lookedMsg{from: m.survey, again: again}, m.ownFiles(), m.watch.failed, len(m.networkCatalog().Networks) > 0
	return func() tea.Msg {
		if m.writing.busy() {
			return msg // what is there now may be taken back
		}
		msg.own = digest(files) + results.Digest(dir)
		if checkNet {
			msg.net = network.Fingerprint()
		}
		now, err := sshconfig.Load(m.path)
		if err != nil {
			msg.err = err
			return msg
		}
		if msg.digest = now.Digest; now.Digest == msg.from.Config.Digest || now.Digest == failed {
			return msg
		}
		survey, err := sshconfig.Take(m.ctx, m.path, m.resolver)
		if m.writing.busy() {
			return msg
		}
		msg.survey, msg.err = survey, err
		return msg
	}
}

// ownFiles are the files of ssc that are on the screen.
func (m *model) ownFiles() []string {
	out := []string{m.settings, m.tagFile, m.favFile, m.archive.path, m.snippets.path, m.networks.path, m.connections, m.knownHosts}
	for _, l := range m.lists.all {
		out = append(out, l.source.AcceptedFile())
	}
	return slices.DeleteFunc(out, func(file string) bool { return file == "" })
}

func digest(files []string) string {
	sum := sha256.New()
	for _, file := range files {
		data, err := xdg.ReadFile(file)
		_, _ = fmt.Fprintf(sum, "%q %q %v\n", file, data, err)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// lookedAt takes over what is new, unless the user has started something in the meantime.
// Then the next look finds it again.
func (m *model) lookedAt(msg lookedMsg) tea.Cmd {
	var cmds []tea.Cmd
	if msg.again {
		cmds = append(cmds, m.lookSoon())
	}
	if m.occupied() || msg.from != m.survey {
		return tea.Batch(cmds...)
	}
	switch {
	case msg.err != nil && msg.digest != "": // it can be read, but not used
		m.watch.failed = msg.digest
		m.say(oneLine(msg.err.Error()), true)
	case msg.err != nil:
		// An editor may be replacing the file right now.
		if m.watch.errors++; m.watch.errors == 2 {
			m.say(oneLine(msg.err.Error()), true)
		}
	default:
		m.watch.errors = 0
	}
	cmds = append(cmds, m.followNetwork(msg.net))
	own := msg.own != "" && msg.own != m.watch.own
	if !own && msg.survey == nil {
		return tea.Batch(cmds...)
	}
	m.lastClickRow = -1 // a second click would meet another row
	m.keepCursors(func() {
		if own {
			m.watch.own = msg.own
			cmds = append(cmds, m.readOwnFiles())
		}
		if msg.survey != nil {
			m.watch.failed = ""
			cmds = append(cmds, m.loaded(surveyMsg{survey: msg.survey, quiet: true}))
		}
	})
	return tea.Batch(cmds...)
}

// readOwnFiles reads everything but the SSH config again.
func (m *model) readOwnFiles() tea.Cmd {
	var cmds []tea.Cmd
	before := m.problemsOfFiles()
	if m.settings != "" {
		cmds = append(cmds, m.readSettings())
	}
	if m.tagFile != "" {
		m.openTags(m.tagFile)
	}
	if m.favFile != "" {
		m.openFavorites(m.favFile)
	}
	if m.lists.dir != "" {
		m.openLists()
	}
	if m.tab == tabList && !slices.ContainsFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == m.lists.edit }) {
		m.show(tabHosts) // the view would show another list
	}
	m.pruneFilter(tabHosts)
	m.openArchive()
	m.openSnippets()
	m.openNetworks()
	m.readConnections()
	m.readResults()
	m.readRecords()
	switch m.tab {
	case tabKeys:
		cmds = append(cmds, m.readAllKeys())
	case tabCleanup:
		cmds = append(cmds, m.readSameKeys())
	}
	for i, now := range m.problemsOfFiles() {
		if now != "" && now != before[i] {
			m.say(now, true)
		}
	}
	if len(m.networkRows()) > 0 && !m.networks.checking {
		cmds = append(cmds, m.checkNetworks(false))
	}
	return tea.Batch(cmds...)
}

func (m *model) problemsOfFiles() []string {
	return []string{m.tagsErr, m.favErr, m.settingsErr, m.archive.err, m.snippets.err, m.networks.err}
}

// readSettings follows the settings file. With a mistake in it, everything stays as it is:
// somebody may be writing it.
func (m *model) readSettings() tea.Cmd {
	own, err := config.Load(m.settings)
	if err != nil {
		m.settingsErr = oneLine(err.Error())
		return nil
	}
	m.settingsErr = ""
	if len(m.unsaved()) > 0 && !reflect.DeepEqual(own.Lists, m.own.Lists) {
		own.Lists = m.own.Lists // a list that is gone would take its draft along
		m.watch.own = ""        // so look again
	}
	if reflect.DeepEqual(own, m.own) {
		return nil
	}
	lists := !reflect.DeepEqual(own.Lists, m.own.Lists)
	m.use(own)
	m.tidyResults()
	if !lists || m.lists.dir == "" {
		return nil
	}
	m.openLists()
	return m.fetchAllLists(false)
}

// keepCursors leaves the cursor of each view on its row while others come or go. The next
// key would otherwise act on another one.
func (m *model) keepCursors(change func()) {
	names := map[tab]string{}
	for t := range tabCount {
		if rows := m.visible(t); m.cursor[t] < len(rows) {
			names[t] = m.rowName(t, rows[m.cursor[t]])
		}
	}
	change()
	for t, name := range names {
		for pos, i := range m.visible(t) {
			if m.rowName(t, i) == name {
				m.offset[t] += pos - m.cursor[t] // the row also stays where it is on the screen
				m.cursor[t] = pos
				break
			}
		}
	}
	m.clamp()
}

// rowName tells the rows of a view apart, also after others have come or gone.
func (m *model) rowName(t tab, row int) string {
	switch {
	case t.marks():
		return m.markKey(t, row)
	case t == tabPatterns:
		b := m.survey.Patterns[row]
		return b.Title() + "\x00" + b.File
	case t == tabTunnels:
		return m.survey.Hosts[m.tunnels()[row]].Name
	case t == tabBastions:
		return m.survey.Bastions[row].Dest
	case t == tabLists:
		return m.scopes()[row].label()
	case t == tabShared:
		return connectionKey(m.open.shared[row])
	case t == tabImport, t == tabExport:
		return m.imports.rows[row].Address
	case t == tabTags:
		return strings.ToLower(m.tagRows()[row].text)
	case t == tabNetworks:
		r := m.networkRows()[row]
		return r.Name + "\x00" + r.list
	}
	return strings.Join(m.cells(t)[row], "\x00")
}
