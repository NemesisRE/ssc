package tui

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/transfer"
)

// The view for files has two sides: this computer at the left and one of the chosen hosts at
// the right. Enter only opens folders. Nothing is copied without a question, see filescopy.go.

const (
	here  = 0
	there = 1
)

type (
	filesState struct {
		session *transfer.Session
		ctx     context.Context
		stop    context.CancelFunc
		targets []fleet.Target // the hosts that get the files, or have them
		shown   int            // the one at the right
		at      int            // the side that the keys move in
		// looks is the side with the file in the preview, also while that slides away.
		looks int
		sides [2]filesSide
		// look finds out which hosts have the folder at the right. has is what it says.
		look  *fleet.Run
		has   map[string]fleet.Result
		all   bool // copy also what is the same, wanted the last time
		asked int  // counts the questions, so that an old answer opens none
		tries int  // counts the folders that were asked for
		view  filePreview
		// drafts are changes that nobody has saved yet, by host and path.
		drafts map[string]*fileChange
	}
	filesSide struct {
		dir     string
		list    []transfer.Entry
		marks   map[string]bool
		reading int    // the number of the last try, 0 if it has ended
		err     string // why there is no list
		note    string
		blind   bool // the host has no SFTP
		// Where the other side has its cursor. That of the side in use is as in every view.
		cursor, offset int
	}
	filesReadMsg struct {
		side, number int
		host, dir    string
		list         []transfer.Entry
		err          error
		wanted       string // the folder that was asked for
		focus        string // the entry for the cursor
	}
	// filesHasMsg has news about which hosts have the folder.
	filesHasMsg struct {
		look    *fleet.Run
		results []fleet.Result
		ended   bool
	}
	fileRow struct {
		transfer.Entry
		up bool // the folder above
	}
)

// askFiles opens the view for some hosts. It only asks if not all of them can be reached.
func (m *model) askFiles(hosts []string, hidden int) tea.Cmd {
	return m.ifAnswered(hosts, false, func() tea.Cmd { return m.askFilesOf(hosts, hidden) })
}

func (m *model) askFilesOf(hosts []string, hidden int) tea.Cmd {
	targets, skipped, login := m.readyFor(hosts)
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.Host
	}
	noNetwork := m.withoutNetwork(names)
	if len(targets) > 0 && len(skipped) == 0 && hidden == 0 && len(noNetwork) == 0 {
		return m.openFiles(targets)
	}
	d := &menu{title: i18n.Count(len(targets), "Show the files of %d host?", "Show the files of %d hosts?", len(targets)), dialog: true, items: []menuItem{cancelItem()}}
	switch {
	case len(targets) > 0:
		yes := i18n.T("Show")
		d.items = append(d.items, menuItem{label: yes, enter: yes, run: func() tea.Cmd { return m.openFiles(targets) }})
	case len(login) > 0:
		d.title = i18n.T("A jump host is not connected yet")
	default:
		d.title = i18n.T("These hosts cannot be connected")
	}
	d.items = append(d.items, m.loginItems(login, func() tea.Cmd { return m.askFilesOf(hosts, hidden) })...)
	_, section := d.report(m.dialogWidth())
	if len(targets) > 0 {
		section(i18n.T("Hosts"), draw.Base, strings.Join(names, ", "))
	}
	if len(noNetwork) > 0 {
		section(i18n.T("Without the network they need"), draw.Warn, noNetwork...)
	}
	if hidden > 0 {
		skipped = append(skipped, i18n.Count(hidden, "%d selected host is hidden by search or filter.", "%d selected hosts are hidden by search or filter.", hidden))
	}
	if len(skipped) > 0 {
		section(i18n.T("Not on these hosts"), draw.Dim, skipped...)
	}
	m.openMenu(d)
	return nil
}

func (m *model) openFiles(targets []fleet.Target) tea.Cmd {
	old := &m.files
	now := filesState{targets: targets, all: old.all, asked: old.asked + 1, tries: old.tries, drafts: old.drafts}
	now.session = &transfer.Session{SSH: m.resolver, Self: m.control.Self}
	now.ctx, now.stop = context.WithCancel(m.ctx)
	now.sides[here].dir = old.sides[here].dir
	same := func(a, b fleet.Target) bool { return a.Host == b.Host }
	if slices.EqualFunc(old.targets, targets, same) {
		now.sides[there].dir = old.sides[there].dir
	}
	if m.preview {
		now.at, now.looks = there, there
	}
	if h, ok := m.selectedHost(); ok { // the one under the cursor is the one to look at
		now.shown = max(0, slices.IndexFunc(targets, func(t fleet.Target) bool { return t.Host == h.Name }))
	}
	left := m.closeFiles()
	m.files = now
	m.query, m.searching, m.status = "", false, ""
	m.cursor[tabFiles], m.offset[tabFiles] = 0, 0
	m.show(tabFiles)
	return tea.Batch(left, m.readBothSides())
}

// closeFiles ends the connections for the view. They come back if somebody uses it again.
func (m *model) closeFiles() tea.Cmd {
	s, stop := m.files.session, m.files.stop
	if s == nil {
		return nil
	}
	stop()
	m.files.session = nil
	return func() tea.Msg { s.Close(); return nil }
}

// enterFiles comes back to the view, for which ssc may have closed the connections.
func (m *model) enterFiles() tea.Cmd {
	if len(m.files.targets) == 0 {
		return nil
	}
	if m.files.session == nil {
		m.files.session = &transfer.Session{SSH: m.resolver, Self: m.control.Self}
		m.files.ctx, m.files.stop = context.WithCancel(m.ctx)
	}
	return m.readBothSides()
}

func (m *model) readBothSides() tea.Cmd {
	m.files.view.previewKey = previewKey{path: m.files.view.path} // read it again, too
	return tea.Batch(m.readSide(here, m.files.sides[here].dir, ""), m.readSide(there, m.files.sides[there].dir, ""))
}

// shownHost is the name of the host at the right.
func (f *filesState) shownHost() string {
	if f.shown < len(f.targets) {
		return f.targets[f.shown].Host
	}
	return ""
}

// source is the side with the files to copy: where something is selected, or where the
// cursor is.
func (m *model) source() int {
	f := &m.files
	if m.preview { // nobody sees what is selected at the other side
		return f.at
	}
	for at := range f.sides {
		if len(f.sides[at].marks) > 0 {
			return at
		}
	}
	return f.at
}

func (f *filesState) active() *filesSide { return &f.sides[f.at] }

// folderUp leads to the folder above.
var folderUp = fileRow{Name: "..", Dir: true, up: true}

// hasUp reports whether the first row of a side is folderUp.
func (f *filesState) hasUp(at int) bool {
	s := &f.sides[at]
	return s.dir != "" && !s.blind && f.place(at).Up(s.dir) != ""
}

// rows are the lines of a side.
func (f *filesState) rows(at int) []fileRow {
	var out []fileRow
	if f.hasUp(at) {
		out = append(out, folderUp)
	}
	for _, e := range f.sides[at].list {
		out = append(out, fileRow{Entry: e})
	}
	return out
}

// row returns one of the rows of the side in use, without making the others.
func (f *filesState) row(i int) fileRow {
	if f.hasUp(f.at) {
		if i == 0 {
			return folderUp
		}
		i--
	}
	return fileRow{Entry: f.active().list[i]}
}

func (f *filesState) place(at int) transfer.Place {
	if at == here {
		return transfer.Local{}
	}
	if f.session == nil || len(f.targets) == 0 {
		return transfer.Remote{}
	}
	return f.session.On(f.targets[f.shown])
}

// readSide opens a folder on one of the sides. "" is where a login starts, and where ssc was
// started. Until the folder is there, the old one stays.
func (m *model) readSide(at int, dir, focus string) tea.Cmd {
	return m.readFolder(at, dir, focus, false)
}

// readFolder can also take the next folder above that is there.
func (m *model) readFolder(at int, dir, focus string, nearest bool) tea.Cmd {
	f := &m.files
	if f.session == nil || len(f.targets) == 0 {
		return nil
	}
	s := &f.sides[at]
	f.tries++
	s.reading = f.tries
	place, ctx := f.place(at), f.ctx
	msg := filesReadMsg{side: at, number: s.reading, host: f.shownHost(), wanted: dir, focus: focus}
	return func() tea.Msg {
		msg.dir, msg.list, msg.err = listFolder(ctx, place, at == here, dir, nearest)
		return msg
	}
}

func listFolder(ctx context.Context, place transfer.Place, local bool, dir string, nearest bool) (string, []transfer.Entry, error) {
	rest, fromHome := strings.CutPrefix(dir, "~")
	fromHome = fromHome && (rest == "" || strings.ContainsRune(`/\`, rune(rest[0])))
	if dir == "" || fromHome {
		home, err := place.Home(ctx)
		if local && fromHome {
			home, err = sshconfig.HomeDir()
		}
		switch {
		case errors.Is(err, transfer.ErrNoSFTP): // the programs to copy start there as well
			return path.Clean("." + rest), nil, err
		case err != nil:
			return dir, nil, err
		}
		if dir = home; fromHome {
			dir = place.Join(home, strings.TrimLeft(rest, `/\`))
		}
	}
	if local {
		dir = filepath.Clean(dir)
	} else {
		dir = path.Clean(dir)
	}
	for {
		list, err := place.List(ctx, dir)
		if up := place.Up(dir); nearest && up != "" && errors.Is(err, os.ErrNotExist) {
			dir = up
			continue
		}
		return dir, list, err
	}
}

func (m *model) gotFolder(msg filesReadMsg) tea.Cmd {
	f := &m.files
	s := &f.sides[msg.side]
	if msg.number != s.reading || msg.side == there && msg.host != f.shownHost() {
		return nil
	}
	s.reading = 0
	blind := errors.Is(msg.err, transfer.ErrNoSFTP)
	if msg.err != nil && !blind {
		why := oneLine(msg.err.Error())
		if errors.Is(msg.err, os.ErrNotExist) {
			why = i18n.Tf("%s is not there", m.showDir(msg.side, msg.dir))
		} else if errors.Is(msg.err, os.ErrPermission) {
			why = i18n.Tf("no permission for %s", m.showDir(msg.side, msg.dir))
		}
		if s.dir == "" || s.list == nil { // nothing else to show
			s.err = why
		}
		if msg.side == there && !errors.Is(msg.err, os.ErrNotExist) && !errors.Is(msg.err, os.ErrPermission) {
			if f.has == nil {
				f.has = map[string]fleet.Result{}
			}
			f.has[msg.host] = fleet.Result{State: fleet.Disconnected, Reason: why}
		}
		m.say(why, true)
		return nil
	}
	s.err, s.note = "", ""
	if msg.wanted != "" && msg.dir != msg.wanted && !strings.HasPrefix(msg.wanted, "~") && path.Clean(filepath.ToSlash(msg.wanted)) != filepath.ToSlash(msg.dir) {
		s.note = i18n.Tf("%s is missing, this is the folder above.", sshconfig.Clean(path.Base(filepath.ToSlash(msg.wanted))))
	}
	moved := s.dir != msg.dir
	s.dir, s.list, s.blind = msg.dir, msg.list, blind
	cursor, offset := &s.cursor, &s.offset
	if f.at == msg.side {
		cursor, offset = &m.cursor[tabFiles], &m.offset[tabFiles]
	}
	if moved {
		s.marks, *cursor, *offset = nil, 0, 0
	}
	for name := range s.marks {
		if !slices.ContainsFunc(s.list, func(e transfer.Entry) bool { return e.Name == name }) {
			delete(s.marks, name)
		}
	}
	if i := slices.IndexFunc(f.rows(msg.side), func(r fileRow) bool { return r.Name == msg.focus }); i >= 0 && m.query == "" {
		*cursor = i
	}
	if m.tab == tabFiles {
		m.clamp()
	}
	if msg.side == there {
		return m.lookForFolder()
	}
	return nil
}

// lookForFolder finds out which of the other hosts have the folder at the right.
func (m *model) lookForFolder() tea.Cmd {
	f := &m.files
	f.has = map[string]fleet.Result{f.shownHost(): {State: fleet.Done}}
	var others []fleet.Target
	for i, t := range f.targets {
		if i != f.shown {
			others = append(others, t)
		}
	}
	f.look = nil
	if f.session == nil || len(others) == 0 || f.sides[there].blind { // somewhere else, the login starts in another folder
		return nil
	}
	session, dir := f.session, f.sides[there].dir
	f.look = fleet.Each(f.ctx, others, func(ctx context.Context, t fleet.Target, _ func(fleet.Result)) (fleet.Result, bool) {
		out := fleet.Result{Host: t.Host, State: fleet.Done}
		switch err := session.On(t).Has(ctx, dir); {
		case errors.Is(err, transfer.ErrNoSFTP):
			out.State, out.Reason = fleet.Disconnected, i18n.T("no SFTP")
		case errors.Is(err, os.ErrNotExist):
			out.State = fleet.Failed
		case err != nil:
			out.State, out.Reason = fleet.Disconnected, oneLine(err.Error())
		}
		return out, false
	})
	return waitForFolders(f.look)
}

func waitForFolders(look *fleet.Run) tea.Cmd {
	return func() tea.Msg {
		r, more := <-look.Results
		if !more {
			return filesHasMsg{look: look, ended: true}
		}
		return filesHasMsg{look: look, results: []fleet.Result{r}}
	}
}

func (m *model) gotFolders(msg filesHasMsg) tea.Cmd {
	if msg.look != m.files.look || msg.ended {
		return nil
	}
	for _, r := range msg.results {
		m.files.has[r.Host] = r
	}
	return waitForFolders(msg.look)
}

// showDir is a folder as somebody would write it.
func (m *model) showDir(at int, dir string) string {
	switch {
	case at == there && dir == ".":
		dir = "~"
	case at == there && dir != "" && !strings.ContainsRune("/~", rune(dir[0])): // without SFTP
		dir = "~/" + dir
	case at == here:
		if home, err := sshconfig.HomeDir(); err == nil && home != "" {
			if rest, ok := strings.CutPrefix(dir, home); ok && (rest == "" || os.IsPathSeparator(rest[0])) {
				dir = "~" + rest
			}
		}
	}
	return sshconfig.Clean(dir)
}

// isPath reports whether a search is the path of a folder.
func isPath(text string) bool {
	return strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~") || runtime.GOOS == "windows" && filepath.VolumeName(text) != ""
}

// typesPath reports whether somebody types a folder to go to.
func (m *model) typesPath() bool { return m.tab == tabFiles && m.searching && isPath(m.query) }

func (m *model) goToPath() tea.Cmd {
	dir := m.query
	m.query, m.searching = "", false
	return m.readSide(m.files.at, dir, "")
}

func (m *model) selectedFile() (fileRow, bool) {
	i, ok := m.selected()
	if !ok || m.tab != tabFiles {
		return fileRow{}, false
	}
	return m.files.rows(m.files.at)[i], true
}

// overBox reports whether a column of the screen has the boxes of the side in use.
func (m *model) overBox(x int) bool {
	if m.tab != tabFiles || len(m.files.active().marks) == 0 {
		return false
	}
	from, _ := m.sidePlace(m.files.at)
	from += 1 + len(noMarker) // the frame or the line
	r, ok := m.selectedFile()
	return ok && !r.up && x >= from && x < from+lipgloss.Width(pickMark(true))
}

// openFolder is what Enter does. It never copies anything, and only looks into files.
func (m *model) openFolder() tea.Cmd {
	r, ok := m.selectedFile()
	if !ok {
		return nil
	}
	if !r.Dir {
		if !m.preview {
			m.togglePreview()
		}
		m.searching, m.inDetails = false, true
		return nil
	}
	if r.up {
		return m.folderAbove()
	}
	f := &m.files
	m.keepRow(func() { m.query = "" })
	return m.readSide(f.at, f.place(f.at).Join(f.active().dir, r.Name), "")
}

func (m *model) folderAbove() tea.Cmd {
	f := &m.files
	s := f.active()
	if s.dir == "" || s.blind {
		return nil
	}
	place := f.place(f.at)
	up := place.Up(s.dir)
	if up == "" {
		return nil
	}
	m.query = ""
	name := path.Base(s.dir)
	if f.at == here {
		name = filepath.Base(s.dir)
	}
	return m.readSide(f.at, up, name)
}

// toSide moves the keys to one of the sides.
func (m *model) toSide(at int) {
	f := &m.files
	m.searching = false
	if at == f.at {
		return
	}
	m.keepRow(func() { m.query = "" })
	f.active().cursor, f.active().offset = m.cursor[tabFiles], m.offset[tabFiles]
	f.at = at
	m.cursor[tabFiles], m.offset[tabFiles] = f.active().cursor, f.active().offset
	m.lastClickRow = -1
	m.clamp()
}

// markFile selects an entry. Only one side can have some, because it is the one to copy from.
func (m *model) markFile(r fileRow) {
	if r.up {
		return
	}
	s := m.files.active()
	if s.marks[r.Name] {
		delete(s.marks, r.Name)
		return
	}
	m.files.sides[1-m.files.at].marks = nil
	if s.marks == nil {
		s.marks = map[string]bool{}
	}
	s.marks[r.Name] = true
}

func (m *model) markAllFiles() {
	rows := m.files.rows(m.files.at)
	all := true
	var visible []fileRow
	for _, i := range m.visible(tabFiles) {
		if !rows[i].up {
			visible = append(visible, rows[i])
			all = all && m.files.active().marks[rows[i].Name]
		}
	}
	for _, r := range visible {
		if all || !m.files.active().marks[r.Name] {
			m.markFile(r)
		}
	}
}

// filesCommand runs the keys of the view.
func (m *model) filesCommand(name string) tea.Cmd {
	f := &m.files
	if len(f.targets) == 0 {
		return nil
	}
	switch name {
	case "space":
		m.toggleSelected()
	case "a":
		m.markAllFiles()
	case "backspace":
		return m.folderAbove()
	case "r":
		return m.readBothSides()
	case "Q":
		if m.showsHost() && len(f.targets) > 1 {
			m.openMenu(m.shownMenu())
		}
	case "z":
		return m.checkFiles()
	case "#":
		return m.toggleSudo()
	}
	return nil
}

// showsHost reports whether the files of the host are on the screen.
func (m *model) showsHost() bool { return !m.preview || m.files.looks == there }

// shownMenu chooses the host at the right.
func (m *model) shownMenu() *menu {
	f := &m.files
	d := &menu{title: i18n.T("Show the files of"), cursor: f.shown}
	for i, t := range f.targets {
		d.items = append(d.items, choice(i == f.shown, t.Host, func() tea.Cmd { return m.showHost(i) }))
	}
	return d
}

func (m *model) showHost(i int) tea.Cmd {
	f := &m.files
	if i == f.shown {
		return nil
	}
	f.shown = i
	s := &f.sides[there]
	dir := s.dir
	if s.blind {
		dir = ""
	}
	focus := "" // the same file on the other host, to compare them
	if r, ok := m.selectedFile(); ok && f.at == there {
		focus = r.Name
	}
	s.list, s.err, s.note, s.blind = nil, "", "", false
	m.clamp()
	return m.readFolder(there, dir, focus, true)
}

func (r fileRow) title() string {
	if r.Dir && !r.up {
		return r.Name + "/"
	}
	return r.Name
}

func (r fileRow) cells() []string {
	size, changed := noValue, noValue
	if r.up {
		return []string{r.title(), "", ""}
	}
	if !r.Dir {
		size = sizeText(r.Size)
	}
	if !r.Time.IsZero() && r.Time.Unix() != 0 {
		changed = i18n.DateTime(r.Time)
	}
	return []string{r.title(), size, changed}
}

// sizeText is a size with at most four digits.
func sizeText(bytes int64) string {
	if bytes < 1000 {
		return i18n.Tf("%d B", bytes)
	}
	size, name := float64(bytes), ""
	for _, name = range []string{"KB", "MB", "GB", "TB", "PB", "EB"} {
		if size /= 1024; size < 1000 {
			break
		}
	}
	if size < 9.95 {
		return i18n.Tf("%.1f %s", size, name)
	}
	return i18n.Tf("%.0f %s", size, name)
}

// selectedFiles says how much is selected on a side.
func (s *filesSide) selectedFiles() string {
	if len(s.marks) == 0 {
		return ""
	}
	var size int64
	folders := false
	for _, e := range s.list {
		if s.marks[e.Name] {
			folders = folders || e.Dir
			if !e.Dir {
				size += e.Size
			}
		}
	}
	text := i18n.Tf("%d selected", len(s.marks))
	if !folders { // how much is in a folder comes with the question
		text += ", " + sizeText(size)
	}
	return text
}

// fileActions are the keys of the view for files, after Enter.
func (m *model) fileActions(out *[]action) {
	if m.tab != tabFiles {
		return
	}
	f := &m.files
	add := func(on bool, a action) {
		if on {
			*out = append(*out, a)
		}
	}
	r, selected := m.selectedFile()
	file := selected && !r.up
	add(file, action{key: tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, name: i18n.T("Space"), text: i18n.T("select"), row: true})
	add(file, action{key: char('-'), name: "-", text: i18n.T("select up to here"), row: m.spanWaits(), quiet: true})
	add(!m.preview, action{key: tea.KeyPressMsg{Code: tea.KeyTab}, name: i18n.T("Tab"), text: i18n.T("other side")})
	add(file && !r.Dir, action{key: char('e'), name: "e", text: i18n.T("edit"), row: true})
	names := m.filesToCopy()
	text := i18n.T("upload")
	if m.source() == there {
		text = i18n.T("download")
	}
	if n := len(f.sides[m.source()].marks); n > 0 {
		text += " (" + strconv.Itoa(n) + ")"
	}
	add(len(names) > 0, action{key: char('z'), name: "z", text: text, row: true})
	add(true, action{key: char('#'), name: "#", text: i18n.T("sudo on or off")})
	add(m.showsHost() && len(f.targets) > 1, action{key: char('Q'), name: "Q", text: i18n.T("other host")})
	add(len(f.active().list) > 0, action{key: char('a'), name: "a", text: i18n.T("select all or none"), quiet: true})
	add(f.active().dir != "", action{key: tea.KeyPressMsg{Code: tea.KeyBackspace}, name: i18n.T("Backspace"), text: i18n.T("the folder above"), quiet: true})
}
