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
// a row and the list of commands all show the same ones.
type action struct {
	key   tea.KeyPressMsg
	name  string // of the key
	text  string
	row   bool // it works on the selected row
	quiet bool // not in the last line, which has little room
	every bool // the same in every view
	many  bool // with a selection, it works on all hosts in it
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
		tabSnippets: i18n.T("run on the selected hosts"), tabVPNs: i18n.T("check connection"), tabResults: i18n.T("show the output"),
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
	if enter != "" {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeyEnter}, name: i18n.T("Enter"), text: enter, row: selected})
	}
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
	letter(m.tab == tabSnippets, 'n', false, i18n.T("new"))
	letter(m.tab == tabSnippets, 'e', true, i18n.T("edit"))
	letter(m.tab == tabSnippets, 'D', true, i18n.T("delete"))
	letter(m.tab == tabVPNs, 'n', false, i18n.T("new"))
	letter(m.tab == tabVPNs, 'e', true, i18n.T("edit"))
	letter(m.tab == tabVPNs, 'D', true, i18n.T("delete"))
	letter(m.tab == tabResults && m.runs.going(), 'D', true, i18n.T("stop"))
	letter(m.tab == tabShared, 'D', true, i18n.T("disconnect"))
	if (m.tab.marks() || m.tab.picks()) && selected {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, name: i18n.T("Space"), text: i18n.T("select"), row: true})
	}
	letter(selected, 'd', false, i18n.T("details"))
	letter(m.tab.picks(), 'P', false, i18n.T("check all"))
	letter(m.tab.picks(), 'a', false, i18n.T("reachable, all or none"))
	letter(m.tab.marks(), 'a', false, i18n.T("select all or none"))
	letter(m.tab.picks(), 'i', false, i18n.T("Ansible inventory"))
	letter(hosts, 't', true, i18n.T("tags"))
	letter(m.tab.hasFavorites(), 'F', true, i18n.T("favorite"))
	rare(hosts || m.tab == tabBastions, 'N', i18n.T("VPN"))
	letter(hosts, 'J', true, i18n.T("run a snippet"))
	letter(hosts || m.tab == tabCleanup || m.tab.picks() || m.tab == tabVPNs, 'p', true, i18n.T("check connection"))
	letter(m.tab == tabPatterns, 'c', true, i18n.T("correct"))
	rare(isMessage && note.problem != nil && fixable(*note.problem), 'c', i18n.T("correct"))
	every(':', false, i18n.T("commands"))
	letter(hosts || m.tab.picks(), 'b', true, i18n.T("jump host on or off"))
	letter(hosts, 'T', true, i18n.T("tunnel"))
	letter(m.tab == tabCleanup, 'x', true, i18n.T("archive"))
	rare(hosts, 'x', i18n.T("archive"))
	letter((hosts || m.tab == tabTunnels || m.tab == tabSnippets || m.tab == tabVPNs) && len(m.lists.all) > 0, 'L', true, i18n.T("write to a list"))
	every('q', false, i18n.T("quit"))
	every('r', false, i18n.T("reload"))
	quiet(hosts || m.tab == tabCleanup || m.tab == tabVPNs, 'P', i18n.T("check all connections"))
	quiet(selected, 'm', i18n.T("menu of the selected row"))
	every('s', true, i18n.T("search"))
	every('C', true, i18n.T("check the setup of the SSH config"))
	if !m.tab.permanent() {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeyEscape}, name: i18n.T("Esc"), text: i18n.T("back")})
	}
	ctrl := func(key rune, text string) {
		out = append(out, action{key: tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl}, name: i18n.T("Ctrl") + "+" + strings.ToUpper(string(key)), text: text, quiet: true, every: true})
	}
	ctrl('z', i18n.T("undo the last change"))
	ctrl('y', i18n.T("make the undone change again"))
	every('B', true, i18n.T("restore a backup"))
	every(',', false, i18n.T("settings"))
	every('?', true, i18n.T("keys"))
	every('U', true, i18n.T("look for a new version of ssc"))
	every('6', true, i18n.Tf("view: %s", i18n.T("VPNs")))
	every('g', true, i18n.Tf("view: %s", i18n.T("Shared lists")))
	every('I', true, i18n.Tf("view: %s", i18n.T("Import")))
	every('X', true, i18n.Tf("view: %s", i18n.T("Export")))
	every('Z', true, i18n.Tf("view: %s", i18n.T("Clean up")))
	every('R', true, i18n.Tf("view: %s", i18n.T("Archive")))
	if m.runs.run != nil {
		every('Y', true, i18n.Tf("view: %s", i18n.T("Results")))
	}
	every('H', true, i18n.Tf("view: %s", i18n.T("Host keys")))
	out[len(out)-1].row = selected && (hosts || m.tab == tabBastions) // it compares the key of the host as well
	if !m.control.Children {                                          // Windows has none
		every('S', true, i18n.Tf("view: %s", i18n.T("Sockets")))
	}
	for i := range out {
		if a := &out[i]; len(marked) > 0 && slices.Contains([]string{"e", "D", "t", "N", "p", "x", "J", "F"}, a.name) {
			a.many, a.text = true, a.text+" ("+strconv.Itoa(len(marked))+")"
		}
	}
	for t, title := range m.tabTitles() {
		quiet(tab(t) != m.tab && tab(t).permanent(), tabKey(tab(t)), i18n.Tf("view: %s", title.name))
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

// keysMenu is an overview of the keys that work now. They work there too. Only
// those that also belong to a menu, such as Enter and q, just close it.
func (m *model) keysMenu() *menu {
	var here, every []action
	for _, a := range m.actions() {
		switch {
		case a.name == "?", a.name >= "0" && a.name <= "9":
		case a.every:
			every = append(every, a)
		default:
			here = append(here, a)
		}
	}
	moves := []action{
		{name: "↑ ↓ k j", text: i18n.T("select a row")},
		{name: "← → h l", text: i18n.T("sideways, if something does not fit")},
		{name: i18n.T("PgUp PgDn"), text: i18n.T("one page up or down")},
		{name: i18n.T("Home End"), text: i18n.T("first or last row")},
		{name: "gg G", text: i18n.T("first or last row")},
		{name: i18n.T("Ctrl") + "+U/D", text: i18n.T("half a page up or down")},
		{name: i18n.T("Ctrl") + "+B/F", text: i18n.T("one page up or down")},
		{name: i18n.T("Ctrl") + "+P/N", text: i18n.T("up or down, also while typing")},
		{name: i18n.T("Tab"), text: i18n.T("next view, with Shift the one before")},
		{name: "1-" + string(tabKey(tabVPNs)) + ", 0", text: i18n.T("open a view")},
		{name: i18n.T("Esc"), text: i18n.T("clear the search")},
	}
	nameWidth := 0
	for _, a := range slices.Concat(here, every, moves) {
		nameWidth = max(nameWidth, ansi.StringWidth(a.name))
	}
	section := func(title string, list []action) [][]draw.Piece {
		out := [][]draw.Piece{{{Text: title, Style: draw.Heading}}}
		for _, a := range list {
			out = append(out, []draw.Piece{
				{Text: "  "},
				{Text: " " + a.name + " ", Style: keycap()},
				{Text: strings.Repeat(" ", nameWidth-ansi.StringWidth(a.name)+hintGap) + a.text, Style: draw.Base},
			})
		}
		return out
	}
	left := section(i18n.Tf("In this view: %s", m.tabTitles()[m.tab].name), here)
	right := append(section(i18n.T("Everywhere"), every), section(i18n.T("Move around"), moves)...)
	if m.width < twoColumns {
		left, right = append(left, right...), nil
	}
	width := 0
	for _, l := range left {
		width = max(width, draw.Width(l))
	}
	var keys []menuItem
	for i := range max(len(left), len(right)) {
		var l []draw.Piece
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			l = append(append(l, draw.Piece{Text: strings.Repeat(" ", width-draw.Width(l)+4)}), right[i]...)
		}
		keys = append(keys, menuItem{heading: true, pieces: l})
	}
	d := &menu{title: i18n.T("Keys, they work here too"), info: true, passes: true, resize: m.keysMenu}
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
	d.other = func(name string) (tea.Cmd, bool) {
		for _, a := range slices.Concat(here, every) {
			if (a.name == name || a.key.Mod == tea.ModCtrl && a.key.String() == name) && name != "q" {
				return m.act(a), true
			}
		}
		if name == "?" {
			return m.closeMenu(), true
		}
		return nil, false
	}
	return d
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

// askCommand lists all commands by name. Typing narrows the list.
func (m *model) askCommand() {
	run := map[string]action{}
	keys := map[string]string{}
	var names []string
	for _, a := range m.actions() {
		if a.name != ":" {
			name := a.text
			if _, twice := run[name]; twice {
				name += " (" + a.name + ")"
			}
			run[name], keys[name] = a, a.name
			names = append(names, name)
		}
	}
	m.prompt = newPrompt(":", "", names, func(text string) tea.Cmd {
		a, ok := run[text]
		if list := m.prompt.matches(); !ok && strings.TrimSpace(text) != "" && len(list) > 0 {
			a, ok = run[list[0]]
		}
		switch {
		case ok:
			return m.act(a)
		case strings.TrimSpace(text) == "":
			m.prompt = nil
		default:
			m.prompt.err = i18n.T("There is no such command.")
		}
		return nil
	})
	m.prompt.title, m.prompt.enter, m.prompt.keys = i18n.T("Commands"), i18n.T("run"), keys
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

// appliesTo returns the hosts of a pattern. Only ssh knows the ones of a Match
// block with conditions.
func (m *model) appliesTo(pattern int) (hosts []int, known bool) {
	b := m.survey.Patterns[pattern]
	return m.applies[pattern], !b.Match || b.Matches("", true)
}
