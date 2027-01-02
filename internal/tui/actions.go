package tui

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// maxApplies limits the hosts in the details of a pattern.
const maxApplies = 10

// action is something a key does in the current view. The last line, the menu of
// a row and the overview of the keys all show the same ones.
type action struct {
	key   tea.KeyPressMsg
	name  string // of the key
	text  string
	row   bool   // it works on the selected row
	quiet bool   // not in the last line, which has little room
	every bool   // the same in every view
	view  string // the name of the view that it opens
	many  bool   // with a selection, it works on all hosts in it
}

func (m *model) actions() []action {
	var out []action
	i, selected := m.selected()
	hosts := m.tab == tabHosts
	letter := func(on bool, key rune, row bool, text string) {
		if on && (selected || !row) {
			out = append(out, action{key: char(key), name: string(key), text: text, row: row})
		}
	}
	quiet := func(on bool, key rune, text string) {
		if letter(on, key, false, text); on {
			out[len(out)-1].quiet = true
		}
	}
	// every is for the keys that do the same in every view.
	every := func(key rune, isQuiet bool, text string) {
		letter(true, key, false, text)
		out[len(out)-1].quiet, out[len(out)-1].every = isQuiet, true
	}
	enter := map[tab]string{
		tabHosts: i18n.T("connect"), tabBastions: i18n.T("connect or disconnect"), tabTunnels: i18n.T("start or stop"),
		tabImport: i18n.T("create selected"), tabExport: i18n.T("write selected to a file"), tabShared: i18n.T("end the connection"),
		tabList: i18n.T("edit"), tabCleanup: i18n.T("decide what to do"), tabArchive: i18n.T("bring back"),
		tabSnippets: i18n.T("run on the selected hosts"), tabNetworks: i18n.T("check connection"), tabResults: i18n.T("show the output"),
		tabTags: i18n.T("to the hosts"),
	}[m.tab]
	marked, _ := m.markedRows()
	if len(marked) > 0 {
		enter = i18n.T("continue with the selection")
	}
	if t := m.target(); m.tab == tabExport && t != fileTarget {
		enter = i18n.Tf("write selected to %s", t)
	}
	note, isMessage := m.selectedMessage()
	if isMessage {
		enter = note.enter
	}
	if f, ok := m.selectedFile(); ok && f.Dir {
		enter = i18n.T("open the folder")
	} else if ok && !m.scrolling() {
		enter = i18n.T("look into the file")
	}
	if m.tab == tabLists {
		enter = m.sourceEnter()
	}
	if enter != "" {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeyEnter}, name: i18n.T("Enter"), text: enter, row: selected})
	}
	m.fileActions(&out)
	letter(m.tab.hasFilter(), 'f', false, i18n.T("filter"))
	letter(m.tab.marks(), 'o', false, i18n.T("sort"))
	letter(selected && m.tab == tabTunnels && len(webForwards(m.survey.Settings[m.tunnels()[i]])) > 0, 'O', true, i18n.T("open in the browser"))
	letter(m.editable(), 'n', false, i18n.T("new"))
	letter(m.editable(), 'e', true, i18n.T("edit"))
	letter(m.editable(), 'D', true, i18n.T("delete"))
	rare := func(on bool, key rune, text string) { // for a row, but not in the last line
		if n := len(out); on {
			if letter(on, key, true, text); len(out) > n {
				out[n].quiet = true
			}
		}
	}
	letter(m.tab == tabKeys || m.tab == tabCleanup || m.tab == tabArchive, 'D', true, i18n.T("delete"))
	rare(m.hasPlaces() && (!isMessage || note.problem != nil), 'E', i18n.T("open in your editor"))
	rare(m.editable(), 'v', i18n.T("move to the files of ssc"))
	rare(hosts || m.tab == tabBastions, 'W', i18n.T("find out why it does not connect"))
	rare(hosts || m.tab == tabBastions, 'K', i18n.T("SSH keys for the login"))
	rare(hosts || m.tab == tabBastions, 'y', i18n.T("copy a command or the address"))
	if m.tab == tabList {
		letter(true, 'n', false, i18n.T("new"))
		letter(true, 'D', true, i18n.T("delete"))
		if l := m.edited(); l != nil && len(l.edits) > 0 {
			letter(true, 'w', false, i18n.Tf("save (%d)", len(l.edits)))
			letter(true, 'u', false, i18n.T("undo"))
		}
	}
	if m.tab == tabLists {
		m.sourceActions(letter)
	}
	letter(m.tab == tabSnippets, 'n', false, i18n.T("new"))
	letter(m.tab == tabSnippets, 'e', true, i18n.T("edit"))
	letter(m.tab == tabSnippets, 'D', true, i18n.T("delete"))
	letter(m.tab == tabNetworks, 'n', false, i18n.T("new"))
	letter(m.tab == tabNetworks, 'e', true, i18n.T("edit"))
	letter(m.tab == tabNetworks, 'D', true, i18n.T("delete"))
	letter(m.tab == tabTags, 'n', false, i18n.T("new"))
	letter(m.tab == tabTags, 'e', true, i18n.T("edit"))
	letter(m.tab == tabTags, 'D', true, i18n.T("delete"))
	letter(m.tab == tabTags, 't', true, i18n.T("give to hosts"))
	letter(m.tab == tabResults && m.runs.going(), 'D', true, i18n.T("stop"))
	letter(m.tab == tabResults && m.runs.file != "", 'D', true, i18n.T("delete"))
	letter(m.tab == tabResults && !m.runs.going() && len(m.saved.runs) > 0, 'Y', false, i18n.T("earlier results"))
	letter(m.tab == tabShared, 'D', true, i18n.T("disconnect"))
	if (m.tab.marks() || m.tab.picks()) && selected {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, name: i18n.T("Space"), text: i18n.T("select"), row: true})
		rare(true, '-', i18n.T("select up to here"))
		out[len(out)-1].row = m.spanWaits()
	}
	if m.tab == tabFiles {
		letter(true, 'd', false, i18n.T("preview on or off"))
	} else {
		letter(selected, 'd', false, i18n.T("details"))
	}
	letter(m.tab.picks(), 'P', false, i18n.T("check all"))
	letter(m.tab.picks(), 'a', false, i18n.T("reachable, all or none"))
	letter(m.tab.marks(), 'a', false, i18n.T("select all or none"))
	letter(m.tab.picks(), 'i', false, i18n.T("Ansible inventory"))
	letter(hosts || m.tab == tabPatterns, 't', true, i18n.T("tags"))
	letter(m.tab.hasFavorites(), 'F', true, i18n.T("favorite"))
	rare(hosts || m.tab == tabBastions, 'N', i18n.T("Network (VPN or LAN)"))
	letter(hosts, 'z', true, i18n.T("files: browse and copy"))
	letter(hosts, 'J', true, i18n.T("run a snippet"))
	rare(hosts, '!', i18n.T("start a program on this computer"))
	letter(hosts || m.tab == tabBastions || m.tab == tabCleanup || m.tab.picks() || m.tab == tabNetworks, 'p', true, i18n.T("check connection"))
	letter(m.tab == tabPatterns, 'c', true, i18n.T("correct"))
	rare(isMessage && note.problem != nil && fixable(*note.problem), 'c', i18n.T("correct"))
	letter(hosts || m.tab.picks(), 'b', true, i18n.T("jump host on or off"))
	letter(hosts, 'T', true, i18n.T("tunnel"))
	rare(hosts && m.canConnectBeside(), 'M', i18n.T("connect in a window beside ssc"))
	letter(m.tab == tabCleanup, 'x', true, i18n.T("archive"))
	rare(hosts, 'x', i18n.T("archive"))
	letter((hosts || m.tab == tabTunnels || m.tab == tabSnippets || m.tab == tabNetworks) && len(m.lists.all) > 0, 'L', true, i18n.T("write to a list"))
	every('q', false, i18n.T("quit"))
	every('r', false, when(m.tab != tabLists, i18n.T("reload"))+when(m.tab == tabLists, i18n.T("refresh")))
	quiet(hosts || m.tab == tabBastions || m.tab == tabCleanup || m.tab == tabNetworks, 'P', i18n.T("check all connections"))
	quiet(selected, 'm', i18n.T("menu of the selected row"))
	every('s', true, i18n.T("search"))
	every('C', true, i18n.T("check the setup of the SSH config"))
	// With a search, Esc clears that first, which stands beside Enter.
	if (!m.view().permanent() || m.tab != m.view() || m.listsShown()) && !m.scrolling() && m.query == "" {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeyEscape}, name: i18n.T("Esc"), text: i18n.T("back")})
	}
	ctrl := func(key rune, text string) {
		out = append(out, action{key: tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl}, name: i18n.T("Ctrl") + "+" + strings.ToUpper(string(key)), text: text, quiet: true, every: true})
	}
	ctrl('z', i18n.T("undo the last change"))
	ctrl('y', i18n.T("make the undone change again"))
	view := func(key rune, name string) {
		every(key, true, i18n.Tf("view: %s", name))
		out[len(out)-1].view = name
	}
	every('B', true, i18n.T("restore a backup"))
	every(',', false, i18n.T("settings"))
	every('.', true, i18n.T("where ssc keeps its files"))
	every('?', true, i18n.T("keys"))
	every('U', true, i18n.T("look for a new version of ssc"))
	view('6', i18n.T("Networks (VPN, LAN)"))
	view('7', i18n.T("Shared lists"))
	view('8', i18n.T("Tags"))
	view('I', i18n.T("Import"))
	view('X', i18n.T("Export"))
	view('Z', i18n.T("Clean up"))
	view('R', i18n.T("Archive"))
	if m.hasResults() && m.tab != tabResults {
		view('Y', i18n.T("Results"))
		_, out[len(out)-1].row = m.hostWithResults()
	}
	view('H', i18n.T("Host keys"))
	out[len(out)-1].row = selected && (hosts || m.tab == tabBastions) // it compares the key of the host as well
	if !m.control.Children {                                          // Windows has none
		view('S', i18n.T("Sockets"))
	}
	for i := range out {
		if a := &out[i]; len(marked) > 0 && slices.Contains([]string{"z", "M", "e", "D", "t", "N", "p", "x", "J", "F"}, a.name) {
			a.many, a.text = true, a.text+" ("+strconv.Itoa(len(marked))+")"
		}
	}
	for t, title := range m.tabTitles() {
		if tab(t).permanent() {
			view(tabKey(tab(t)), title.name)
		}
	}
	return out
}

// rowMenu lists what can be done with the selected row. The keys work there too.
func (m *model) rowMenu() *menu {
	i, ok := m.selected()
	if !ok {
		return nil
	}
	list := slices.DeleteFunc(m.actions(), func(a action) bool { return !a.row })
	if len(list) == 0 {
		return nil
	}
	d := &menu{title: m.cells(m.tab)[i][0], enter: i18n.T("run")}
	for _, a := range list {
		d.items = append(d.items, m.actionItem(a))
	}
	return d
}

func (m *model) actionItem(a action) menuItem {
	return menuItem{label: a.text, key: a.name, run: func() tea.Cmd { return m.act(a) }}
}

// twoColumns is the width from which the overview of the keys has two columns.
const twoColumns = 100

// moves are the keys that only go somewhere, for the overview. They have no key of
// their own that it could press.
func moves() []action {
	return []action{
		{name: "↑ ↓ k j", text: i18n.T("select a row, or scroll the details")},
		{name: "← → h l", text: i18n.T("to the next column: lists, hosts, details")},
		{name: i18n.T("Shift") + "+← →", text: i18n.T("sideways, if something does not fit")},
		{name: i18n.T("Shift") + "+↑ ↓", text: i18n.T("select rows, or scroll a text or a preview")},
		{name: i18n.T("PgUp PgDn"), text: i18n.T("one page up or down")},
		{name: i18n.T("Home End"), text: i18n.T("first or last row")},
		{name: "gg G", text: i18n.T("first or last row")},
		{name: i18n.T("Ctrl") + "+U/D", text: i18n.T("half a page up or down")},
		{name: i18n.T("Ctrl") + "+B/F", text: i18n.T("one page up or down")},
		{name: i18n.T("Ctrl") + "+P/N", text: i18n.T("up or down, also while typing")},
		{name: i18n.T("Tab"), text: i18n.T("between the two columns")},
		{name: i18n.T("Esc"), text: i18n.T("one step back: search, column, view, list")},
	}
}

// keysMenu is an overview of the keys that work now. They work there too. Only
// those that also belong to a menu, such as q, just close it. Enter runs the marked
// entry. At first there is none, so that it does nothing by accident.
func (m *model) keysMenu(marked int) *menu {
	var here, every, views []action
	for _, a := range m.actions() {
		switch {
		case a.name == "?":
		case a.view != "":
			a.text = a.view // below the title for views
			views = append(views, a)
		case a.every:
			every = append(every, a)
		default:
			here = append(here, a)
		}
	}
	// As the tabs, 0 after the other numbers, and then the letters.
	rank := func(a action) int {
		if at := strings.Index("1234567890", a.name); at >= 0 {
			return at
		}
		return 10
	}
	slices.SortStableFunc(views, func(a, b action) int { return rank(a) - rank(b) })
	moves := moves()
	entries := slices.Concat(here, every, views, moves)
	marked = min(marked, len(entries)-1)
	nameWidth := 0
	for _, a := range entries {
		nameWidth = max(nameWidth, ansi.StringWidth(a.name))
	}
	// A line is a title, or the entry with this position.
	type line struct {
		title string
		entry int
	}
	next := 0
	section := func(title string, list []action) []line {
		out := []line{{title: title}}
		for range list {
			out = append(out, line{entry: next})
			next++
		}
		return out
	}
	left := section(i18n.Tf("In this view: %s", m.tabTitles()[m.tab].name), here)
	right := slices.Concat(section(i18n.T("Everywhere"), every), section(i18n.T("Views"), views), section(i18n.T("Move around"), moves))
	if m.width < twoColumns {
		left, right = append(left, right...), nil
	}
	render := func(l line) []draw.Piece {
		if l.title != "" {
			return []draw.Piece{{Text: l.title, Style: draw.Heading}}
		}
		a, look, mark, markLook := entries[l.entry], draw.Base, noMarker, draw.Base
		if l.entry == marked {
			look, mark, markLook = draw.OnCursor(draw.Base.Bold(true)), draw.Marker(), draw.OnCursor(draw.Accent)
		}
		return []draw.Piece{
			{Text: mark, Style: markLook},
			{Text: " " + a.name + " ", Style: keycap()},
			{Text: strings.Repeat(" ", nameWidth-ansi.StringWidth(a.name)+hintGap) + a.text, Style: look},
		}
	}
	widest := func(list []line) (width int) {
		for _, l := range list {
			width = max(width, draw.Width(render(l)))
		}
		return width
	}
	const gap = 4
	leftWidth, rightWidth := widest(left), widest(right)
	// column adds one of the two columns to a row. The mark goes over all of it.
	column := func(row []draw.Piece, list []line, i, width int) []draw.Piece {
		if i >= len(list) {
			return append(row, draw.Piece{Text: strings.Repeat(" ", width)})
		}
		pieces := render(list[i])
		fill := draw.Piece{Text: strings.Repeat(" ", width-draw.Width(pieces))}
		if list[i].title == "" {
			fill.Style = pieces[len(pieces)-1].Style
		}
		return append(append(row, pieces...), fill)
	}
	rows := func() (out []menuItem) {
		for i := range max(len(left), len(right)) {
			row := column(nil, left, i, leftWidth)
			if right != nil {
				row = column(append(row, draw.Piece{Text: strings.Repeat(" ", gap)}), right, i, rightWidth)
			}
			out = append(out, menuItem{heading: true, pieces: row})
		}
		return out
	}
	// at returns the entry in a row of a column, or -1.
	at := func(list []line, row int) int {
		if row < 0 || row >= len(list) || list[row].title != "" {
			return -1
		}
		return list[row].entry
	}
	keys := rows()
	d := &menu{title: i18n.T("Keys"), info: true, passes: true}
	d.resize = func() *menu { return m.keysMenu(marked) }
	fits := func(header []menuItem) bool {
		cand := *d
		cand.items = slices.Concat(header, keys)
		w, room := m.menuSpace(&cand)
		if len(cand.items) > room {
			return false
		}
		for _, it := range header {
			if draw.Width(it.pieces) > w {
				return false
			}
		}
		return true
	}
	version := strings.TrimSpace(m.updates.build.Version)
	bigSide := map[int][]draw.Piece{
		1: {{Text: "SSH Session Console", Style: draw.Strong}},
	}
	if version != "" {
		bigSide[2] = []draw.Piece{{Text: version, Style: draw.Dim}}
	}
	smallTop := []draw.Piece{{Text: "ssc", Style: draw.Strong}}
	if version != "" {
		smallTop = append(smallTop, draw.Piece{Text: "  "}, draw.Piece{Text: version, Style: draw.Dim})
	}
	smallSide := map[int][]draw.Piece{
		0: smallTop,
		1: {{Text: "SSH Session Console", Style: draw.Dim}},
	}
	big := logoHeader(draw.LogoLines(), "   ", bigSide)
	small := logoHeader(draw.LogoIconLines(), "  ", smallSide)
	switch {
	case fits(big):
		d.items = slices.Concat(big, keys)
	case fits(small):
		d.items = slices.Concat(small, keys)
	default:
		d.items = keys
	}
	header := len(d.items) - len(keys)
	if header > 0 {
		d.title = "" // the logo is enough, and has the name beside it
	} else {
		d.aside = []string{strings.TrimSpace("SSH Session Console " + version), strings.TrimSpace("ssc " + version)}
	}
	mark := func(entry int) {
		marked = max(-1, min(entry, len(entries)-1))
		d.cursor, d.enter = 0, noEnter
		if marked >= 0 {
			if entries[marked].key.Code != 0 {
				d.enter = i18n.T("run")
			}
			is := func(l line) bool { return l.title == "" && l.entry == marked }
			d.cursor = header + max(slices.IndexFunc(left, is), slices.IndexFunc(right, is))
		}
		d.items = append(d.items[:header:header], rows()...)
	}
	mark(marked)
	d.move = func(delta int) { mark(marked + delta) }
	run := func(entry int) tea.Cmd {
		if entry < 0 || entries[entry].key.Code == 0 {
			return m.closeMenu()
		}
		return m.act(entries[entry])
	}
	d.click = func(item, x int) tea.Cmd {
		list := left
		if right != nil && x >= leftWidth+gap {
			list = right
		}
		if entry := at(list, item-header); entry >= 0 && entries[entry].key.Code != 0 {
			return run(entry)
		}
		return nil
	}
	d.keys = []menuKey{{key: '/', text: i18n.T("search the keys"), start: func(int) tea.Cmd {
		m.searchKeys(d, func() *menu { return m.keysMenu(marked) }, "")
		return nil
	}}}
	d.other = func(name string) (tea.Cmd, bool) {
		for _, a := range slices.Concat(here, every, views) {
			if (a.name == name || a.key.Mod == tea.ModCtrl && a.key.String() == name) && name != "q" {
				return m.act(a), true
			}
		}
		switch name {
		case "?":
			return m.closeMenu(), true
		case "enter":
			return run(marked), true
		case "space":
			return nil, true
		case "home":
			mark(0)
			return nil, true
		case "end", "G":
			mark(len(entries) - 1)
			return nil, true
		case "left", "h", "right", "l":
			if right == nil || marked < 0 {
				return nil, false
			}
			from, to := left, right
			if name == "left" || name == "h" {
				from, to = right, left
			}
			row := slices.IndexFunc(from, func(l line) bool { return l.title == "" && l.entry == marked })
			if row < 0 { // it is in that column already
				return nil, false
			}
			row = max(1, min(row, len(to)-1)) // below the title
			for row > 1 && at(to, row) < 0 {
				row--
			}
			mark(at(to, row))
			return nil, true
		}
		return nil, false
	}
	return d
}

// searchKeys finds keys by their name or by what they do. Letters are text here, and
// Enter runs the marked entry. The window stays as large as the overview behind it.
func (m *model) searchKeys(from *menu, overview func() *menu, query string) {
	d := &menu{title: i18n.Tf("Search the keys: %s", query+"█"), info: true, passes: true, typing: true, back: from, enter: noEnter}
	b := m.boxOf(from)
	d.size = [2]int{b.width, b.rows + b.note + len(b.foot)}
	for _, a := range findKeys(slices.Concat(m.actions(), moves()), query) {
		it := menuItem{label: a.text, key: a.name, heading: true}
		if a.key.Code != 0 {
			it.heading, it.run, d.enter = false, func() tea.Cmd { return m.act(a) }, i18n.T("run")
		}
		d.items = append(d.items, it)
	}
	if len(d.items) == 0 {
		d.items = []menuItem{{label: noMarker + i18n.T("no key fits"), heading: true}}
	}
	if first := slices.IndexFunc(d.items, func(it menuItem) bool { return !it.heading }); first > 0 {
		d.cursor = first
	}
	d.cancel = func() tea.Cmd {
		m.openMenu(overview())
		return nil
	}
	d.resize = func() *menu {
		m.searchKeys(overview(), overview, query)
		next := m.menu
		next.cursor = d.cursor
		return next
	}
	d.other = func(name string) (tea.Cmd, bool) {
		switch name {
		case "esc", "up", "down", "pgup", "pgdown", "home", "end", "ctrl+p", "ctrl+n":
			return nil, false
		case "enter":
			return nil, d.enter == noEnter // nothing to run
		}
		if text := editText(query, typedKey(name), name); text != query {
			m.searchKeys(from, overview, text)
		}
		return nil, true
	}
	m.openMenu(d)
}

// findKeys returns the actions with all words of the query in the key or the text. The
// one with exactly this key comes first, then the one with the other case.
func findKeys(list []action, query string) []action {
	query = strings.TrimSpace(query)
	var found [3][]action
	for _, a := range list {
		names, text := append(strings.Fields(a.name), a.name), strings.ToLower(a.name+" "+a.text)
		same := func(name string) bool { return strings.EqualFold(name, query) }
		switch {
		case a.name == "?": // it is open already
		case slices.Contains(names, query):
			found[0] = append(found[0], a)
		case slices.ContainsFunc(names, same):
			found[1] = append(found[1], a)
		case !slices.ContainsFunc(strings.Fields(strings.ToLower(query)), func(word string) bool { return !strings.Contains(text, word) }):
			found[2] = append(found[2], a)
		}
	}
	return slices.Concat(found[:]...)
}

// logoHeader joins pixel logo rows with optional text beside them, followed by a blank line.
func logoHeader(art [][]draw.Piece, gap string, side map[int][]draw.Piece) []menuItem {
	artWidth := 0
	for _, row := range art {
		artWidth = max(artWidth, draw.Width(row))
	}
	out := make([]menuItem, 0, len(art)+1)
	for i, row := range art {
		line := slices.Clone(row)
		if text, ok := side[i]; ok {
			pad := strings.Repeat(" ", max(0, artWidth-draw.Width(row)))
			line = append(line, draw.Piece{Text: pad + gap})
			line = append(line, text...)
		}
		out = append(out, menuItem{heading: true, pieces: line})
	}
	return append(out, menuItem{heading: true, pieces: []draw.Piece{{Text: ""}}})
}

// act runs an action as if its key had been pressed in the view.
func (m *model) act(a action) tea.Cmd {
	m.menu, m.prompt = nil, nil
	return m.key(a.key)
}

// findApplies works out once which hosts each pattern applies to.
func (m *model) findApplies() {
	m.applies = make([][]int, len(m.survey.Patterns))
	for p, b := range m.survey.Patterns {
		for i, h := range m.survey.Hosts {
			if m.survey.Config.Applies(b, h, m.survey.Settings[i]) {
				m.applies[p] = append(m.applies[p], i)
			}
		}
	}
}

// appliesTo returns the hosts of a pattern. Only ssh knows the ones of some
// Match blocks.
func (m *model) appliesTo(pattern int) (hosts []int, known bool) {
	return m.applies[pattern], m.survey.Patterns[pattern].Known()
}
