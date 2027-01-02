package tui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/theme"
)

const (
	minWidth     = 40
	minHeight    = 8
	detailFrom   = 110 // show details beside the list from this width on
	detailMin    = 46
	detailShare  = 35  // percent of the window, as soon as the list has listRoom
	listRoom     = 100 // enough for all columns with common names
	detailFrame  = 5
	columnGap    = 2
	maxCellWidth = 48

	// Rows without the cursor have this instead of the marker.
	noMarker = "  "
	// In the host list, the marker is followed by the mark for reachability.
	hostMarker = "   "
)

// zone is a clickable part of one line.
type zone struct {
	y, from, to int
	click       func() tea.Cmd
}

func char(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "ssc"
	// Which key was it, if the letter is not Latin? Terminals with the protocol of kitty
	// tell, but for letters only if every key comes that way. So ssc asks for that only
	// if somebody needs it, and never while letters are text.
	all := (m.foreign || m.keyboard.Expected) && !m.typing()
	v.KeyboardEnhancements = tea.KeyboardEnhancements{ReportAlternateKeys: true, ReportAllKeysAsEscapeCodes: all, ReportAssociatedText: all}
	v.BackgroundColor = draw.Background
	v.ForegroundColor = draw.Foreground
	return v
}

func (m *model) tooSmall() bool { return m.width > 0 && (m.width < minWidth || m.height < minHeight) }

func (m *model) render() string {
	if m.width == 0 {
		return ""
	}
	if m.tooSmall() {
		return ansi.Truncate(i18n.T("The window is too small."), m.width, "")
	}
	m.drawing = &drawing{cells: map[tab][][]string{}, visible: map[tab][]int{}}
	defer func() { m.drawing = nil }()
	l := m.layout()
	lines := make([]string, m.height)
	draw := func(s strip) { lines[s.y] = draw.Render(s.pieces, m.width) }
	for _, s := range m.top() {
		draw(s)
	}
	var body []string
	switch {
	case m.tab == tabFiles:
		body = m.renderFiles()
	case m.sliding > 0:
		body = m.renderColumns(m.onTheWay())
	default:
		body = m.renderColumns(m.shownColumns())
	}
	first := l.head
	if l.framed {
		first--
	}
	copy(lines[first:], body)
	draw(m.bottom())
	screen := strings.Join(lines, "\n")
	if m.form != nil {
		return m.renderForm(screen)
	}
	if m.menu != nil {
		return m.renderMenu(m.menu, screen)
	}
	if m.prompt != nil {
		if d := m.prompt.menu(); d != nil {
			return m.renderMenu(d, screen)
		}
	}
	return screen
}

type tabTitle struct {
	icon, name, count string
	key               tea.KeyPressMsg
	active, bad, good bool // good and bad colour the number
	hidden            bool
	levels            []draw.Piece   // several numbers instead of count
	click             func() tea.Cmd // instead of key
}

func (m *model) tabTitles() []tabTitle {
	names := []string{i18n.T("Hosts"), i18n.T("Jump hosts"), i18n.T("Tunnels"), i18n.T("Patterns"), i18n.T("Snippets"), i18n.T("Networks"), i18n.T("Tags"), i18n.T("Sockets"), i18n.T("Import"), i18n.T("Export"), i18n.T("Shared lists"), i18n.T("Host keys"), i18n.T("Clean up"), i18n.T("Archive"), i18n.T("Files"), i18n.T("Results"), i18n.T("Messages"), i18n.T("Shared lists")}
	icons := []string{draw.IconHost, draw.IconBastion, draw.IconTunnel, draw.IconPattern, draw.IconCommand, draw.IconNetwork, draw.IconTag, draw.IconShared, draw.IconImport, draw.IconExport, draw.IconFile, draw.IconKey, draw.IconCleanup, draw.IconArchive, draw.IconFolder, draw.IconResult, draw.IconMessage, draw.IconFile}
	var counts []int
	if m.survey != nil {
		counts = []int{m.total(tabHosts), m.total(tabBastions), m.total(tabTunnels), m.total(tabPatterns), m.total(tabSnippets), m.total(tabNetworks), m.total(tabTags), len(m.open.shared), len(m.imports.rows), len(m.imports.rows), len(m.listRows()), len(m.keys.rows), m.total(tabCleanup), len(m.archive.hosts), 0, len(m.runs.results), 0, 0}
	}
	out := make([]tabTitle, len(names))
	for i, name := range names {
		t := tab(i)
		out[i] = tabTitle{icon: icons[i], name: name, key: char(tabKey(t)), active: t == m.view(), hidden: !m.shown(t)}
		if t == tabList { // its key opens the menu of all lists
			out[i].click = func() tea.Cmd { return m.show(tabList) }
		}
		if t == tabFiles { // where its key copies
			out[i].click = func() tea.Cmd { return nil }
			continue
		}
		if counts != nil {
			if t.picks() && !m.imports.done || t == tabKeys && !m.keys.done {
				continue // not known yet
			}
			out[i].count = " (" + strconv.Itoa(counts[i]) + ")"
			if (t == tabBastions || t == tabTunnels || t == tabNetworks) && counts[i] > 0 {
				open := m.connectedBastions()
				switch t {
				case tabTunnels:
					open = m.openTunnels()
				case tabNetworks:
					open = m.networkUpCount()
				}
				out[i].count, out[i].good = " ("+strconv.Itoa(open)+"/"+strconv.Itoa(counts[i])+")", open > 0
			}
			if t == tabResults {
				out[i].count = " (" + strconv.Itoa(m.runs.finished()) + "/" + strconv.Itoa(counts[i]) + ")"
			}
			if t == tabMessages {
				if out[i].levels = m.levelCounts(); len(out[i].levels) > 0 {
					out[i].count = ""
				}
				out[i].bad = slices.ContainsFunc(m.messages(), func(n message) bool { return n.level == levelError })
			}
		}
	}
	return out
}

// tabDetail says how much of a tab title there is room for.
type tabDetail int

const (
	tabTiny  tabDetail = iota // like tabShort, but shorter
	tabShort                  // long names are cut, but not the one of the current view
	tabNames
	tabCounts
	tabIcons
)

// looks returns the styles of the name and of the number.
func (t tabTitle) looks() (name, count lipgloss.Style) {
	name, count = draw.Base, draw.Dim
	switch {
	case t.active:
		name = draw.Active
	case t.bad:
		name, count = draw.Bad, draw.Bad
	}
	if t.good {
		count = draw.Good
	}
	return name, count
}

// pieces keeps the key and the number of entries apart, by colour and brackets.
func (t tabTitle) pieces(d tabDetail, key, name, count lipgloss.Style) []draw.Piece {
	if short := map[tabDetail]int{tabTiny: 4, tabShort: 5}[d]; short > 0 && !t.active {
		t.name = ansi.Truncate(t.name, short, "…")
	}
	out := []draw.Piece{
		{Text: when(d >= tabIcons, draw.Icon(t.icon)), Style: name.Underline(false), Key: t.key},
		{Text: t.key.Text, Style: key.Bold(true), Key: t.key},
		{Text: " ", Style: name.Underline(false), Key: t.key},
		{Text: t.name, Style: name, Key: t.key},
	}
	if d >= tabCounts {
		out = append(out, draw.Piece{Text: t.count, Style: count, Key: t.key})
	}
	for _, l := range t.levels { // these matter also where there is no room for the others
		look := count.Foreground(l.Style.GetForeground())
		if t.active || draw.Style == theme.Retro { // on a background that would hide the colours
			look = count
		}
		out = append(out, draw.Piece{Text: l.Text, Style: look, Key: t.key})
	}
	for i := range out {
		out[i].Click = t.click
	}
	return out
}

// fitTabs takes the most detailed version that fits.
func fitTabs(width int, build func(tabDetail) []draw.Piece) []draw.Piece {
	for d := tabIcons; d > tabTiny; d-- {
		if out := build(d); draw.Width(out) <= width {
			return out
		}
	}
	return build(tabTiny)
}

func (m *model) tabPieces() []draw.Piece {
	room := m.width
	if m.layout().boxed {
		room -= 4
	}
	out := fitTabs(room, func(d tabDetail) []draw.Piece {
		out := []draw.Piece{{Text: " " + when(d >= tabIcons, draw.Icon(draw.IconApp)) + "ssc ", Style: draw.Selected.Bold(true)}}
		for _, t := range m.tabTitles() {
			if t.hidden {
				continue
			}
			name, count := t.looks()
			out = append(append(out, draw.Piece{Text: "  "}), t.pieces(d, draw.Accent, name, count)...)
		}
		return out
	})
	if draw.Width(out) > room {
		out = draw.Cut(out, room)
	}
	return out
}

// tabKey is the key of a view. The check stays on 0 when views are added.
func tabKey(t tab) rune {
	switch t {
	case tabMessages:
		return '0'
	case tabShared:
		return 'S'
	case tabImport:
		return 'I'
	case tabExport:
		return 'X'
	case tabList, tabLists:
		return '7'
	case tabTags:
		return '8'
	case tabKeys:
		return 'H'
	case tabCleanup:
		return 'Z'
	case tabArchive:
		return 'R'
	case tabFiles:
		return 'z'
	case tabResults:
		return 'Y'
	}
	return rune("123456789"[t])
}

func (m *model) filterPieces() []draw.Piece {
	if !m.filtered() {
		return nil
	}
	return []draw.Piece{
		{Text: "f " + draw.Icon(draw.IconFilter), Style: draw.Accent, Key: char('f')},
		{Text: sshconfig.Clean(m.filterText()), Style: draw.Heading, Key: char('f')},
		{Text: "   "},
		{Text: "× " + i18n.T("clear filter"), Style: draw.Dim, Click: func() tea.Cmd { m.clearFilter(); return nil }},
	}
}

// searchHint names what the search looks at, which are the columns of the view.
func searchHint(t tab) string {
	switch t {
	case tabHosts:
		return i18n.T("Search: name, address or tag=prod")
	case tabBastions:
		return i18n.T("Search: name, address or user=root")
	case tabTunnels:
		return i18n.T("Search: name, port, service or jump=gate")
	case tabShared:
		return i18n.T("Search: name or target")
	case tabPatterns:
		return i18n.T("Search: pattern, option, file")
	case tabImport, tabExport:
		return i18n.T("Search: address or jump=gate")
	case tabList:
		return i18n.T("Search: name, address or tag=prod")
	case tabLists:
		return i18n.T("Search: name or state")
	case tabKeys:
		return i18n.T("Search: name, host, fingerprint, file")
	case tabCleanup:
		return i18n.T("Search: name or source=work")
	case tabArchive:
		return i18n.T("Search: name, address or tag=prod")
	case tabSnippets:
		return i18n.T("Search: name, command or source=work")
	case tabNetworks:
		return i18n.T("Search: name, state or source=work")
	case tabTags:
		return i18n.T("Search: tag or source=work")
	case tabFiles:
		return i18n.T("Search, or a path that begins with / or ~")
	case tabResults:
		return i18n.T("Search: host, result, output")
	case tabMessages:
		return i18n.T("Search: message, file")
	}
	return ""
}

func (m *model) searchPieces() []draw.Piece {
	text, look := searchHint(m.tab), draw.Dim
	if m.searching || m.query != "" {
		text, look = m.query, draw.Strong
		if m.searching {
			text += "█"
		}
	}
	out := []draw.Piece{{Text: "s " + draw.Icon(draw.IconSearch), Style: draw.Accent, Key: char('s')}, {Text: text, Style: look, Key: char('s')}}
	if m.survey != nil {
		total := m.total(m.tab)
		found := m.rowCount()
		if m.tab == tabFiles && total > 0 && m.files.rows(m.files.at)[0].up { // the folder above does not count
			if total--; m.query == "" || m.typesPath() {
				found--
			}
		}
		count := i18n.Tf("%d of %d", found, total)
		if m.searchFor(m.tab).Wrong && !m.typesPath() {
			count = i18n.T("expression not complete")
		}
		if m.tab == tabHosts && m.grouped() { // whose hosts they are
			count = ansi.Truncate(m.groupName(), maxCellWidth/2, "…") + ": " + count
		}
		out = append(out, draw.Piece{Text: "   " + m.markedText() + count, Style: draw.Dim})
	}
	return out
}

// hints returns the most important keys, as many as there is room for. The rest is
// only not empty with an open menu.
func (m *model) hints(room int) (line, rest []hint) {
	var hints []hint
	var last *hint // always there, whatever else fits
	add := func(on bool, key tea.KeyPressMsg, name, text string) {
		if on {
			hints = append(hints, hint{key, name, text})
		}
	}
	enterKey, escKey, tabKey := tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEscape}, tea.KeyPressMsg{Code: tea.KeyTab}
	switch {
	case m.form != nil:
		m.formLines() // finds out what does not fit
		if m.form.asksHelp() {
			last = &hint{char('?'), "?", i18n.T("help")}
		}
		if d := m.form.drop; d != nil {
			if r, ok := m.form.optionAt(); ok {
				does := i18n.T("close")
				if add(!r.line() && !r.in.locked, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Space"), i18n.T("change")); r.line() && len(r.in.text) > 0 {
					does = i18n.T("next option")
				}
				if r.in == m.form.fields[d.field].opts.editing {
					does = i18n.T("take over")
				}
				add(true, enterKey, i18n.T("Enter"), does)
				add(true, tea.KeyPressMsg{}, "↑ ↓", i18n.T("move"))
				add(true, escKey, i18n.T("Esc"), i18n.T("close"))
				add(r.in.offers(), tea.KeyPressMsg{Code: tea.KeyRight}, "→", i18n.T("take over"))
				add(!r.line() && r.in.free && !r.in.locked, char('e'), "e", i18n.T("edit"))
			} else if in := m.form.fields[d.field]; in.choices != nil || in.one {
				add(true, enterKey, i18n.T("Enter"), i18n.T("select"))
				add(true, tea.KeyPressMsg{}, "↑ ↓", i18n.T("move"))
				add(true, escKey, i18n.T("Esc"), i18n.T("close"))
			} else {
				add(true, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Space"), i18n.T("select"))
				add(true, enterKey, i18n.T("Enter"), i18n.T("close"))
				add(true, tea.KeyPressMsg{}, "↑ ↓", i18n.T("move"))
				add(true, escKey, i18n.T("Esc"), i18n.T("close"))
			}
			break
		}
		cur := m.form.fields[m.form.cursor]
		if m.form.live {
			if cur.choices != nil && cur.dropdown && !cur.locked {
				add(true, enterKey, i18n.T("Enter"), i18n.T("select"))
				add(len(m.form.fields) > 1, tabKey, i18n.T("Tab"), i18n.T("next field"))
				add(true, escKey, i18n.T("Esc"), i18n.T("close"))
			} else {
				add(len(m.form.fields) > 1, tabKey, i18n.T("Tab"), i18n.T("next field"))
				if cur.choices != nil && !cur.locked {
					add(true, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Space"), i18n.T("change"))
				}
				add(true, escKey, i18n.T("Esc"), i18n.T("close"))
			}
			break
		}
		if m.form.step {
			add(true, enterKey, i18n.T("Enter"), i18n.T("continue"))
			add(len(m.form.fields) > 1, tabKey, i18n.T("Tab"), i18n.T("next field"))
			add(true, escKey, i18n.T("Esc"), i18n.T("back"))
		} else {
			add(cur.button, enterKey, i18n.T("Enter"), i18n.T("save"))
			add(!cur.button, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}, i18n.T("Ctrl")+"+S", i18n.T("save"))
			add(cur.hasDropdown(), enterKey, i18n.T("Enter"), i18n.T("select"))
			add(len(m.form.fields) > 1, tabKey, i18n.T("Tab"), i18n.T("next field"))
			if cur.choices != nil && !cur.dropdown && !cur.locked {
				add(true, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Space"), i18n.T("change"))
			}
			add(true, escKey, i18n.T("Esc"), i18n.T("cancel"))
		}
		// Last, so that the others stay in place while it comes and goes.
		add(cur.offers(), tea.KeyPressMsg{Code: tea.KeyRight}, "→", i18n.T("take over"))
		keys := m.form.scroll.keys()
		add(keys != "", tea.KeyPressMsg{}, i18n.T("Shift")+"+"+keys, i18n.T("scroll"))
	case m.menu != nil:
		return splitHints(m.menu.hints(), room)
	case m.prompt != nil:
		enter := m.prompt.enter
		if enter == "" {
			enter = i18n.T("save")
		}
		add(true, enterKey, i18n.T("Enter"), enter)
		some := len(m.prompt.matches()) > 0
		add(some, tabKey, i18n.T("Tab"), i18n.T("take over"))
		add(true, escKey, i18n.T("Esc"), i18n.T("cancel"))
		add(some, tea.KeyPressMsg{}, "↑ ↓", i18n.T("move"))
		return splitHints(hints, room)
	default:
		// The search line shows its own key, and so do the buttons beside it.
		buttons := m.hasSearchButtons()
		add(m.asking != nil && m.asking.slow, escKey, i18n.T("Esc"), i18n.T("cancel"))
		if m.searching {
			if m.typesPath() {
				add(true, enterKey, i18n.T("Enter"), i18n.T("open the folder"))
			} else {
				add(true, enterKey, i18n.T("Enter"), i18n.T("to the list"))
			}
			add(true, escKey, i18n.T("Esc"), i18n.T("clear"))
		}
		if m.scrolling() {
			add(true, tea.KeyPressMsg{}, "↑ ↓", i18n.T("scroll"))
			add(true, tabKey, i18n.T("Tab")+"/"+i18n.T("Esc"), i18n.T("to the list"))
		}
		_, some := m.selected()
		actions := m.actions()
		if text := m.otherPlace(); text != "" && !m.scrolling() { // not only if the details are cut off, or the other keys would jump
			after := 0
			if actions[0].key.Code == tea.KeyEnter {
				after = 1
			}
			actions = slices.Insert(actions, after, action{key: tabKey, name: i18n.T("Tab"), text: text})
		}
		for _, a := range actions {
			switch {
			case m.searching, a.quiet, buttons && (a.name == "f" || a.name == "n" || m.tab.picks() && a.name == "P"):
			default:
				add(true, a.key, a.name, a.text)
			}
			if a.key.Code == tea.KeyEnter {
				add(!m.searching && !m.scrolling() && m.query != "", escKey, i18n.T("Esc"), i18n.T("clear"))
			}
		}
		add(m.searching && some && m.tab != tabFiles, tabKey, i18n.T("Tab"), i18n.T("details"))
		if !m.searching {
			last = &hint{char('?'), "?", i18n.T("keys")}
		}
	}
	if last == nil {
		return fitHints(hints, room), nil
	}
	if room -= last.width(); room < 0 {
		return nil, nil
	}
	return append(fitHints(hints, room-hintGap), *last), nil
}

func (m *model) zones() []zone {
	if m.form != nil {
		return append(m.formZones(), m.zonesOf(m.bottom())...)
	}
	out := append(m.headerZones(), m.zonesOf(m.top()...)...)
	return append(out, m.zonesOf(m.bottom(), m.buttons())...)
}

func (m *model) zonesOf(strips ...strip) []zone {
	var out []zone
	for _, s := range strips {
		x := s.x
		for _, p := range s.pieces {
			w := ansi.StringWidth(p.Text)
			click := p.Click
			if click == nil && p.Key.Code != 0 {
				click = func() tea.Cmd { return m.key(p.Key) }
			}
			if click != nil {
				out = append(out, zone{y: s.y, from: x, to: x + w, click: click})
			}
			x += w
		}
	}
	return out
}

// headerZones makes the arrows beside the column titles go sideways, and the titles
// of the host list sort it.
func (m *model) headerZones() []zone {
	if m.survey == nil || m.tab == tabFiles {
		return nil
	}
	var out []zone
	l, t := m.layout(), m.table()
	x := m.column().x + l.left + ansi.StringWidth(m.beforeRow())
	arrow := func(at, delta int) {
		out = append(out, zone{y: l.head, from: x + at, to: x + at + 1, click: func() tea.Cmd { m.sideways(delta); return nil }})
	}
	if t.from >= 0 {
		arrow(t.fixed-1, -1)
	}
	if m.side[m.tab] < t.steps {
		arrow(t.room-1, 1)
	}
	if !m.tab.marks() {
		return out
	}
	for i := range t.widths {
		if from, to, ok := t.column(i); ok {
			out = append(out, zone{y: l.head, from: x + from, to: x + to, click: func() tea.Cmd { m.sortBy(i); return nil }})
		}
	}
	return out
}

func (m *model) rowsHeight() int {
	l := m.layout()
	room := m.height - l.rows - l.below
	if m.tab == tabFiles {
		above, below := m.filesShape()
		room -= above + below
	}
	if info := m.infoHeight(); info > 0 {
		room -= info + 1
	}
	return max(1, room)
}

// listInner is the width of the list without its frame or line.
func (m *model) listInner() int {
	l := m.layout()
	if l.framed {
		return m.listWidth() - 2*l.left
	}
	return m.listWidth() - l.left
}

func (m *model) listWidth() int {
	if m.previewing() {
		_, width := m.sidePlace(m.files.looks)
		return width
	}
	return m.column().width
}

func (m *model) detailWidth() int {
	return max(detailMin, min(m.width*detailShare/100, m.width-listRoom))
}

// detailInner is the width of the details without their frame.
func (m *model) detailInner() int {
	if m.column().side { // the text below its rows
		return max(1, m.listInner()-2)
	}
	return m.detailWidth() - detailFrame
}

func (m *model) header(t tab) []string {
	switch t {
	case tabPatterns:
		return []string{i18n.T("PATTERN"), i18n.T("SETTINGS"), i18n.T("HOSTS"), i18n.T("SOURCE")}
	case tabBastions:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("ADDRESS"), i18n.T("USER"), i18n.T("HOSTS")}
	case tabTunnels:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("KIND"), i18n.T("PORT"), i18n.T("SERVICE"), i18n.T("JUMP HOST")}
	case tabImport, tabExport:
		return []string{i18n.T("ADDRESS"), i18n.T("JUMP HOST"), i18n.T("USER"), i18n.T("PORT"), i18n.T("FOUND IN")}
	case tabShared:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("KIND"), i18n.T("TARGET"), i18n.T("SINCE"), i18n.T("PROCESS")}
	case tabList:
		return []string{i18n.T("NAME"), i18n.T("KIND"), i18n.T("ADDRESS"), i18n.T("JUMP HOST"), i18n.T("TAGS"), i18n.T("USER"), i18n.T("PORT"), i18n.T("ALIASES, DOMAINS")}
	case tabKeys:
		return []string{i18n.T("NAME"), i18n.T("USED BY"), i18n.T("KIND"), i18n.T("FINGERPRINT"), i18n.T("SOURCE")}
	case tabSnippets:
		return []string{i18n.T("NAME"), i18n.T("DESCRIPTION"), i18n.T("COMMAND"), i18n.T("SOURCE")}
	case tabNetworks:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("CHECKS"), i18n.T("HOSTS"), i18n.T("SOURCE")}
	case tabTags:
		return []string{i18n.T("TAG"), i18n.T("HOSTS"), i18n.T("PATTERNS"), i18n.T("SOURCE")}
	case tabFiles:
		return []string{i18n.T("NAME"), i18n.T("SIZE"), i18n.T("CHANGED")}
	case tabResults:
		return []string{i18n.T("RESULT"), i18n.T("HOSTS"), i18n.T("OUTPUT")}
	case tabMessages:
		return []string{i18n.T("KIND"), i18n.T("MESSAGE"), i18n.T("WHERE")}
	case tabLists:
		return []string{i18n.T("LIST"), i18n.T("HOSTS"), i18n.T("STATE")}
	}
	head := []string{i18n.T("NAME"), i18n.T("ADDRESS"), i18n.T("JUMP HOST"), i18n.T("TAGS"), i18n.T("USER"), i18n.T("SOURCE"), i18n.T("LAST")}
	switch t {
	case tabCleanup:
		head = []string{i18n.T("NAME"), i18n.T("WHY"), i18n.T("LAST ANSWER"), i18n.T("LAST CONNECTION"), i18n.T("SOURCE")}
	case tabArchive:
		head[len(head)-1] = i18n.T("ARCHIVED")
	}
	column, descending := m.order(t)
	head[column] += map[bool]string{false: " ▲", true: " ▼"}[descending]
	return head
}

// total is the number of rows of a tab without any search or filter.
func (m *model) total(t tab) int {
	if m.survey == nil {
		return 0
	}
	if !t.marks() && !t.hasLists() {
		return len(m.cells(t))
	}
	n, listed, member := 0, m.listed(t), func(int) bool { return true }
	if t == tabHosts && m.tab == tabHosts && m.grouped() { // but the title counts all
		member = m.inGroup()
	}
	for _, i := range m.rowsOf(t) {
		if !m.isHidden(t, i) && listed(i) && member(i) {
			n++
		}
	}
	return n
}

// cells returns the text of all rows of a tab, before the search.
func (m *model) cells(t tab) [][]string {
	if m.drawing == nil {
		return m.readCells(t)
	}
	if _, known := m.drawing.cells[t]; !known {
		m.drawing.cells[t] = m.readCells(t)
	}
	return m.drawing.cells[t]
}

func (m *model) readCells(t tab) [][]string {
	var out [][]string
	if m.survey == nil {
		return nil
	}
	switch t {
	case tabPatterns:
		for i, b := range m.survey.Patterns {
			count := "?"
			if _, known := m.appliesTo(i); known {
				count = strconv.Itoa(m.memberCount(t, i))
			}
			title := strings.Join(b.Patterns, " ")
			if b.Match {
				title = b.Title()
			}
			out = append(out, []string{title, optionSummary(b), count, baseName(b.File)})
		}
	case tabBastions:
		for i, b := range m.survey.Bastions {
			mark, state := draw.StateMark(m.open.bastions[b.Dest]), m.bastionState(b)
			if !m.open.bastions[b.Dest] {
				if _, blocked := m.networkBlocked(b.Names(), b.Settings); blocked {
					mark, state = draw.NetworkMark, i18n.T("network disconnected")
				}
			}
			out = append(out, []string{b.Name, mark + state, b.Settings.HostName, b.Settings.User, strconv.Itoa(m.memberCount(t, i))})
		}
	case tabTunnels:
		for _, i := range m.tunnels() {
			h, s := m.survey.Hosts[i], m.survey.Settings[i]
			mark, state := draw.StateMark(m.open.tunnels[h.Name]), m.tunnelState(h.Name)
			if !m.open.tunnels[h.Name] {
				if _, blocked := m.networkBlocked(h.Names(), s); blocked {
					mark, state = draw.NetworkMark, i18n.T("network disconnected")
				}
			}
			out = append(out, []string{
				h.Name, mark + state, joinForwards(s.Forwards, forwardKind),
				joinForwards(s.Forwards, func(f sshconfig.Forward) string { return f.Listen }),
				joinForwards(s.Forwards, func(f sshconfig.Forward) string { return f.Target }), jumpLabel(s),
			})
		}
	case tabImport, tabExport:
		for _, r := range m.imports.rows {
			found := strings.Join(r.Sources, ", ")
			if r.archived {
				found = i18n.T("archived") + ", " + found
			}
			out = append(out, []string{pickMark(r.picked) + r.Address, jumpLabel(r.settings), r.settings.User, r.settings.Port, found})
		}
	case tabShared:
		for _, c := range m.open.shared {
			out = append(out, []string{connectionName(c), draw.StateMark(c.State == control.Open) + connectionState(c), connectionKind(c), connectionTarget(c), m.connectionAge(c), processID(c)})
		}
	case tabList:
		for _, r := range m.listRows() {
			out = append(out, r.cells())
		}
	case tabKeys:
		for _, r := range m.keys.rows {
			out = append(out, r.cells())
		}
	case tabCleanup:
		for _, r := range m.cleanup.rows {
			out = append(out, m.suspectCells(r))
		}
	case tabArchive:
		for _, h := range m.archive.hosts {
			out = append(out, archivedCells(h))
		}
	case tabSnippets:
		for _, r := range m.snippetRows() {
			out = append(out, r.cells())
		}
	case tabNetworks:
		for i, r := range m.networkRows() {
			mark := m.networkMark(r.Name)
			state, _ := m.networkStatus(r.Name)
			out = append(out, []string{r.Name, mark + state, r.Summary(), strconv.Itoa(m.memberCount(t, i)), r.source()})
		}
	case tabTags:
		for _, r := range m.tagRows() {
			out = append(out, []string{r.text, strconv.Itoa(m.countHosts(r.hosts)), strconv.Itoa(len(r.patterns)), r.source()})
		}
	case tabFiles:
		for _, r := range m.files.rows(m.files.at) {
			out = append(out, r.cells())
		}
	case tabResults:
		for _, g := range m.runs.groups {
			out = append(out, g.cells())
		}
	case tabLists:
		out = m.scopeCells()
	case tabMessages:
		for _, n := range m.messages() {
			out = append(out, []string{strings.TrimSpace(n.level.mark()) + " " + n.level.label(), oneLine(n.text), n.where()})
		}
	default:
		for i, h := range m.survey.Hosts {
			s := m.survey.Settings[i]
			out = append(out, []string{h.Name, s.HostName, jumpLabel(s), tagText(m.tagsOf(i)), s.User, m.sourceName(i), m.lastConnected(i)})
		}
	}
	for _, row := range out {
		for i := range row {
			row[i] = sshconfig.Clean(row[i])
		}
	}
	return out
}

// beforeRow is the room in front of the columns, for the cursor, the favorite star, the dot and the box.
func (m *model) beforeRow() string {
	blank := noMarker
	if m.hasDots() {
		blank = hostMarker
	}
	if m.tab.hasFavorites() {
		blank += strings.Repeat(" ", lipgloss.Width(draw.FavMark))
	}
	if m.marking() {
		blank += strings.Repeat(" ", lipgloss.Width(pickMark(true)))
	}
	return blank
}

func (m *model) renderList() []string {
	width, height := m.listInner(), m.rowsHeight()
	lines := make([]string, 0, height+1)
	all, rows := m.cells(m.tab), m.visible(m.tab)
	blank := m.beforeRow()
	t := m.table()
	join := func(cells []string) string { return t.line(joinAll(cells, t.widths)) }
	title := t.arrows(m.side[m.tab], join(m.header(m.tab)))
	before := blank
	if t.from >= 0 && t.fixed == 0 {
		before = blank[1:] + "‹"
	}
	lines = append(lines, draw.Heading.Render(m.fit(before+title, width)))

	for pos := m.offset[m.tab]; pos < len(rows) && len(lines) <= height; pos++ {
		lines = append(lines, m.renderRow(rows[pos], all[rows[pos]], t, pos == m.cursor[m.tab] && !m.beingDrawn().quiet))
	}
	if len(rows) == 0 {
		text := i18n.T("Nothing found.")
		switch {
		case m.survey == nil:
			text = i18n.T("reading settings …")
		case m.tab.picks() && m.imports.scanning:
			text = i18n.T("looking for hosts …")
		case m.query != "" && otherColumns(m.tab) != "":
			text += " " + i18n.Tf("Other columns: %s", otherColumns(m.tab))
		case m.tab == tabHosts && m.query == "" && m.grouped():
			text = m.noMembers()
		case m.query == "" && m.lists.only.any() && m.tab.hasLists() && m.total(m.tab) == 0:
			text = i18n.T("Nothing in the selected list.")
		case m.tab == tabExport && m.query == "" && m.targetList() >= 0:
			text = i18n.Tf("The list %s has all hosts that ssc knows.", m.target())
		case m.tab == tabExport && m.query == "":
			text = i18n.T("Nothing to export. i reads an Ansible inventory.")
		case m.tab == tabImport && m.query == "":
			text = i18n.T("Nothing new found. i reads an Ansible inventory.")
		case m.tab == tabMessages && m.query == "":
			text = i18n.T("Nothing to report.")
		case m.tab == tabList && m.query == "":
			text = m.emptyListText()
		case m.tab == tabCleanup && m.query == "":
			text = i18n.Tf("Nothing to clean up: no host is without an answer or a connection for %d days, and none is there twice.", m.own.UnusedAfter())
		case m.tab == tabArchive && m.archive.err != "":
			text = m.archive.err
		case m.tab == tabArchive && m.query == "":
			text = i18n.T("The archive is empty. x puts a host here instead of deleting it.")
		case m.tab == tabSnippets && m.snippets.err != "":
			text = m.snippets.err
		case m.tab == tabSnippets && m.query == "":
			text = i18n.T("No snippet yet, n adds one. It is a command that you can run on several hosts.")
		case m.tab == tabNetworks && m.networks.err != "":
			text = m.networks.err
		case m.tab == tabNetworks && m.query == "":
			text = i18n.T("No network yet, n adds a VPN or LAN. ssc checks subnets, DNS or a TCP port.")
		case m.tab == tabTags && m.query == "":
			text = i18n.T("No tag yet, n adds one. Tags group hosts, for example ENV::prod or SVC:web.")
		case m.tab == tabKeys && !m.keys.done:
			text = i18n.T("reading host keys …")
		case m.tab == tabKeys && m.query == "":
			text = i18n.T("No host key is saved yet.")
		case m.tab == tabShared && m.query == "":
			text = i18n.T("No shared connection is open.")
		case m.tab == tabBastions && m.query == "":
			text = i18n.T("No host uses ProxyJump.")
		case m.tab == tabTunnels && m.query == "":
			text = i18n.T("No host has a LocalForward, RemoteForward or DynamicForward.")
		}
		lines = append(lines, draw.Dim.Render(m.fit(noMarker+text, width)))
	}
	for len(lines) <= height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	if info := m.infoHeight(); info > 0 {
		lines = append(lines, draw.Line.Render(strings.Repeat("─", width)))
		for _, l := range m.infoLines(info) {
			lines = append(lines, " "+draw.Pad(l, width-1))
		}
	}
	if l := m.layout(); l.titled {
		t := m.tabTitles()[m.tab]
		return draw.TitledFrame(lines, width, t.icon, t.name, m.beingDrawn().active)
	} else if l.framed {
		return draw.Frame(lines, width, m.beingDrawn().active)
	} else if l.barred {
		bar := draw.EdgeLook(m.beingDrawn().active).Render("│")
		for i := range lines {
			lines[i] = bar + lines[i]
		}
	}
	return lines
}

// renderRow draws a row of the list. Only the row with the cursor has a background, and
// what is selected has a filled box and its name in the colour of the box.
func (m *model) renderRow(row int, cells []string, t table, current bool) string {
	broken := m.tab == tabHosts && m.survey.Settings[row].Err != nil
	picked := m.tab.picks() && m.imports.rows[row].picked || m.isMarked(row)

	var columns strings.Builder
	for i, c := range cells {
		if t.widths[i] == 0 {
			continue
		}
		look, room := m.cellStyle(row, i), t.widths[i]
		switch {
		case broken:
			look = draw.Bad
		case picked && i == 0:
			look = draw.Accent
		}
		if current {
			look = draw.OnCursor(look.Bold(i == 0))
		}
		if box := pickMark(picked); m.tab.picks() && i == 0 && room > lipgloss.Width(box) {
			mark := pickLook(picked)
			if current {
				mark = draw.OnCursor(mark)
			}
			columns.WriteString(mark.Render(box))
			c, room = strings.TrimPrefix(c, box), room-lipgloss.Width(box)
		}
		if command, ok := m.cellCommand(row, i); ok {
			columns.WriteString(m.commandCell(command, room, look))
			continue
		}
		if list, ok := m.cellTags(row, i); ok {
			columns.WriteString(tagCell(list, room, broken, current))
			continue
		}
		columns.WriteString(look.Render(m.fit(c, room) + strings.Repeat(" ", columnGap)))
	}

	front, rest, end := noMarker, draw.Base, ""
	side := draw.Base
	if current {
		rest, end = draw.OnCursor(draw.Base), draw.CursorEnd()
		front = draw.OnCursor(draw.Accent).Render(draw.Marker())
		if draw.Style != theme.Retro {
			side = rest
		}
	}
	fav := ""
	if m.tab.hasFavorites() {
		if m.isFavorite(m.tab, row) {
			star := draw.Warn
			if current {
				star = draw.OnCursor(star)
			}
			fav = star.Render(draw.FavMark)
		} else {
			fav = side.Render(strings.Repeat(" ", lipgloss.Width(draw.FavMark)))
		}
	}
	if m.hasDots() {
		// The dot keeps its colour, also in a full bar.
		mark, look := m.reachMark(m.rowTarget(row))
		if current && draw.Style != theme.Retro {
			look = look.Background(draw.CursorBack)
		}
		front = side.Render(" ") + fav + look.Render(mark)
		if current {
			front = draw.Accent.Background(side.GetBackground()).Render(strings.TrimSpace(draw.Marker())) + fav + look.Render(mark)
		}
	} else {
		front += fav
	}
	if m.marking() {
		on := m.isMarked(row)
		look := pickLook(on)
		if current {
			look = draw.OnCursor(look)
		}
		front += look.Render(pickMark(on))
	}
	width := m.listInner() - ansi.StringWidth(end)
	out := ansi.Truncate(front+t.line(columns.String()), width, "") // half of a wide letter may be too much
	return out + rest.Render(strings.Repeat(" ", max(0, width-ansi.StringWidth(out)))) + end
}

// cellStyle gives the columns their colours, so that the eye finds them.
func (m *model) cellStyle(row, column int) lipgloss.Style {
	if m.tab == tabMessages {
		return []lipgloss.Style{m.messages()[row].level.look(), draw.Base, draw.Dim}[column]
	}
	if m.tab == tabResults {
		g := m.runs.groups[row]
		output := draw.Base
		if g.Reason != "" || g.Text == "" {
			output = draw.Dim
		}
		return []lipgloss.Style{g.look(), draw.Strong.Bold(false), output}[column]
	}
	if m.tab == tabTags && column == 0 {
		return draw.TagStyle(tags.Parse(m.tagRows()[row].text))
	}
	if column == 0 {
		return draw.Strong.Bold(false)
	}
	if m.tab == tabSnippets && column == 3 {
		return draw.Dim
	}
	if m.tab == tabTags && column == 3 {
		return draw.Dim
	}
	if m.tab == tabNetworks {
		switch column {
		case 1:
			_, look := m.networkStatus(m.networkRows()[row].Name)
			return look
		case 4:
			return draw.Dim
		}
	}
	if m.tab == tabCleanup && column > 1 {
		return draw.Dim
	}
	if m.tab == tabArchive {
		return archivedStyle(m.archive.hosts[row], column)
	}
	if (m.tab == tabBastions || m.tab == tabTunnels || m.tab == tabShared) && column == 1 {
		if m.isOpen(row) {
			return draw.Good
		}
		switch m.tab {
		case tabBastions:
			b := m.survey.Bastions[row]
			if _, blocked := m.networkBlocked(b.Names(), b.Settings); blocked {
				return draw.Warn
			}
		case tabTunnels:
			at := m.tunnels()[row]
			if _, blocked := m.networkBlocked(m.survey.Hosts[at].Names(), m.survey.Settings[at]); blocked {
				return draw.Warn
			}
		}
		return draw.Dim
	}
	if m.tab == tabLists {
		return m.scopeStyle(row, column)
	}
	if m.tab == tabList {
		return m.listRow(row).style(column)
	}
	if m.tab == tabKeys && (column > 2 || column == 1 && len(m.keys.rows[row].hosts) == 0) {
		return draw.Dim
	}
	if m.tab.picks() && column == 1 {
		return m.jumpStyle(m.imports.rows[row].settings)
	}
	if m.tab == tabHosts {
		switch column {
		case 2:
			return m.jumpStyle(m.survey.Settings[row])
		case 5, 6:
			return draw.Dim
		}
	}
	return draw.Base
}

func (m *model) jumpStyle(s sshconfig.Settings) lipgloss.Style {
	if jumpValue(s) == noJump {
		return draw.Dim
	}
	return draw.ColourOf(sshconfig.FirstHop(s.ProxyJump))
}

// detail returns the lines about the selected row. Its name is the first one, unless the
// frame has it.
func (m *model) detail() []string {
	// The activity must not push the rest and the buttons out of the window.
	for _, bars := range []int{3, 2, 1, 0, noActivity} {
		if lines := m.detailWith(bars); len(lines) < m.rowsHeight() {
			return lines
		}
	}
	// Something is cut off anyway. The activity is in the middle, so without it more of the
	// rest is visible.
	return m.detailWith(noActivity)
}

func (m *model) detailWith(bars int) []string {
	name, lines := m.describe(bars)
	if name != "" && !m.layout().titled {
		lines = append([]string{draw.Strong.Render(name)}, lines...)
	} else if len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	return strings.Split(lipgloss.Wrap(strings.Join(lines, "\n"), m.detailInner(), "/"), "\n")
}

// noValue stands for an empty value in the details.
const noValue = "–"

// describe returns the name of the selected row, if it has one, and what is below it.
// The bars of the activity have so many rows, see activityOf.
func (m *model) describe(bars int) (name string, lines []string) {
	title := func(symbol, s string) { lines = append(lines, "", draw.Title(symbol, s, detailMin-detailFrame)) }
	field := func(name, value string, look lipgloss.Style) {
		// A line that comes and goes would move all others while the cursor moves through
		// the list, so an empty value has one as well.
		if value == "" {
			value, look = noValue, draw.Dim
		}
		lines = append(lines, draw.Dim.Render(name+strings.Repeat(" ", max(1, 14-ansi.StringWidth(name))))+look.Render(sshconfig.Clean(value)))
	}
	none := func() { lines = append(lines, draw.Dim.Render(i18n.T("None"))) }
	status := func(open bool, text string) {
		look := draw.Dim
		if open {
			look = draw.Good
		}
		field(i18n.T("Status"), draw.StateMark(open)+text, look)
	}
	reachable := func(t reachTarget) {
		text, why, look := m.reachText(t)
		switch {
		case text == "":
			text = i18n.T("not checked")
		case !m.reach.waiting[t.name]:
			mark, _ := m.reachMark(t)
			text = mark + text
		}
		field(i18n.T("Reachable"), text, look)
		field(i18n.T("Details"), strings.Join(strings.Fields(why), " "), draw.Dim)
		if last := m.reach.answered[t.target()]; m.reach.results[t.target()].State == reach.Down && !last.IsZero() {
			lines = append(lines, draw.Dim.Render(i18n.Tf("last answered %s", i18n.DateTime(last))))
		}
	}
	fieldPieces := func(name string, pieces []draw.Piece) {
		if len(pieces) > 0 {
			var b strings.Builder
			b.WriteString(draw.Dim.Render(name + strings.Repeat(" ", max(1, 14-ansi.StringWidth(name)))))
			for _, p := range pieces {
				b.WriteString(p.Style.Render(p.Text))
			}
			lines = append(lines, b.String())
		}
	}
	showTags := func(list []string) {
		title(draw.IconTag, i18n.T("Tags"))
		if len(list) == 0 {
			lines = append(lines, draw.Dim.Render(i18n.T("None")))
			return
		}
		parts := make([]string, len(list))
		for i, t := range list {
			parts[i] = draw.Tag(t)
		}
		lines = append(lines, draw.Flow(parts, m.detailInner())...)
	}
	i, ok := m.selected()
	switch {
	case !ok && m.tab == tabList && m.edited() != nil:
		m.draftDetail(title, func(s string) { lines = append(lines, s) })
	case !ok:
	case m.tab == tabHosts:
		h, s := m.survey.Hosts[i], m.survey.Settings[i]
		name = sshconfig.Clean(h.Name)
		if s.Err != nil {
			lines = append(lines, draw.Bad.Render(sshconfig.Clean(oneLine(s.Err.Error()))))
		}
		title(draw.IconPath, i18n.T("Connection"))
		fieldPieces(i18n.T("Path"), m.pathPieces(h.Names(), s))
		field(i18n.T("User"), s.User, draw.Base)
		field(i18n.T("Port"), s.Port, draw.Base)
		if s.ForwardAgent {
			field(i18n.T("Agent"), i18n.T("forwarded"), draw.Bad)
		} else {
			field(i18n.T("Agent"), i18n.T("not forwarded"), draw.Dim)
		}
		lastText, lastLook := i18n.T("never"), draw.Dim
		if last := m.lastTime(i); !last.IsZero() {
			lastText, lastLook = recently(last, m.now()), draw.Base
		}
		if bars == noActivity {
			field(i18n.T("Last"), lastText, lastLook)
		}
		reachable(m.hostTargets(i)[0])
		title(draw.IconName, i18n.T("Aliases"))
		if len(h.Aliases) > 0 {
			for _, a := range h.Aliases {
				lines = append(lines, draw.Base.Render(sshconfig.Clean(a)))
			}
		} else {
			lines = append(lines, draw.Dim.Render(i18n.T("None")))
		}
		showTags(m.tagsOf(i))
		if _, lost := hostlist.JoinTags(m.listTags(i), m.ownTags(i)); len(lost) > 0 {
			lines = append(lines, draw.Bad.Render(sshconfig.Clean(i18n.Tf("A list overrides your tag: %s", strings.Join(lost, ", ")))))
		}
		if bars != noActivity {
			count, total, chart := m.activityOf(i, m.detailInner(), bars)
			countLook := draw.Base
			if total == 0 {
				countLook = draw.Dim
			}
			title(draw.IconHistory, i18n.T("Activity"))
			field(i18n.T("Last"), lastText, lastLook)
			field(i18n.T("Connections"), count, countLook)
			lines = append(lines, chart...)
		}
		title(draw.IconCommand, i18n.T("Command"))
		lines = append(lines, draw.Accent.Render("ssh "+sshconfig.Clean(h.Name)))
		title(draw.IconFile, i18n.T("Source"))
		lines = append(lines, draw.Dim.Render(sshconfig.Clean(h.File)+":"+strconv.Itoa(h.Line)))
		title(draw.IconPattern, i18n.T("Patterns"))
		inherited := false
		for _, o := range m.survey.Config.Origins(h, s) {
			if o.Block.File == h.File && o.Block.Line == h.Line {
				continue
			}
			inherited = true
			lines = append(lines, draw.Origin(o, m.detailInner())...)
		}
		if !inherited {
			none()
		}
		title(draw.IconKey, i18n.T("Host key"))
		lines = append(lines, m.keyLines(h.Name, s)...)
		if len(m.saved.runs) > 0 {
			m.hostResults(h, title, field, func(l string) { lines = append(lines, l) })
		}
	case m.tab == tabBastions:
		b := m.survey.Bastions[i]
		name = sshconfig.Clean(b.Name)
		title(draw.IconPath, i18n.T("Connection"))
		open := m.open.bastions[b.Dest]
		if _, blocked := m.networkBlocked(b.Names(), b.Settings); blocked && !open {
			field(i18n.T("Status"), draw.NetworkMark+i18n.T("network disconnected"), draw.Warn)
		} else {
			status(open, m.bastionState(b))
		}
		fieldPieces(i18n.T("Path"), m.pathPieces(b.Names(), b.Settings))
		field(i18n.T("Address"), b.Settings.HostName, draw.Base)
		field(i18n.T("User"), b.Settings.User, draw.Base)
		field(i18n.T("Port"), b.Settings.Port, draw.Base)
		reachable(m.bastionTargets(i)[0])
		title(draw.IconKey, i18n.T("Host key"))
		lines = append(lines, m.keyLines(b.Name, b.Settings)...)
		if !m.column().side { // they are beside it otherwise
			title(draw.IconHost, i18n.T("Hosts through it"))
			before := len(lines)
			for j, s := range m.survey.Settings {
				if b.Is(sshconfig.FirstHop(s.ProxyJump)) {
					lines = append(lines, draw.Base.Render(sshconfig.Clean(m.survey.Hosts[j].Name)))
				}
			}
			if len(lines) == before {
				none()
			}
		}
		if !m.control.CanShare(b.Settings) {
			lines = append(lines, "", draw.Bad.Render(m.whyNotShared()))
		}
	case m.tab == tabTunnels:
		at := m.tunnels()[i]
		h, s := m.survey.Hosts[at], m.survey.Settings[at]
		name = sshconfig.Clean(h.Name)
		title(draw.IconPath, i18n.T("Connection"))
		open := m.open.tunnels[h.Name]
		if _, blocked := m.networkBlocked(h.Names(), s); blocked && !open {
			field(i18n.T("Status"), draw.NetworkMark+i18n.T("network disconnected"), draw.Warn)
		} else {
			status(open, m.tunnelState(h.Name))
		}
		fieldPieces(i18n.T("Path"), m.pathPieces(h.Names(), s))
		title(draw.IconTunnel, i18n.T("Forwards"))
		for _, f := range s.Forwards {
			text := f.Listen
			if f.Target != "" {
				text += " → " + f.Target
			}
			field(forwardKind(f), text, draw.Base)
			if exposed(f) {
				lines = append(lines, draw.Bad.Render(i18n.T("Other computers in the network can reach this port.")))
			}
		}
		title(draw.IconFile, i18n.T("Source"))
		lines = append(lines, draw.Dim.Render(sshconfig.Clean(h.File)+":"+strconv.Itoa(h.Line)))
		if t := m.listTunnel(at); t != nil {
			lines = append(lines, draw.Dim.Render(i18n.Tf("from the list %s", sshconfig.Clean(m.lists.combined.TunnelFrom[strings.ToLower(t.Name)]))))
		}
		title(draw.IconCommand, i18n.T("Command"))
		lines = append(lines, draw.Accent.Render("ssh -N "+sshconfig.Clean(h.Name)))
	case m.tab.picks():
		r := m.imports.rows[i]
		name = sshconfig.Clean(r.Address)
		lines = append(lines, draw.Dim.Render(strings.TrimSpace(pickMark(r.picked)+map[bool]string{true: i18n.T("selected"), false: i18n.T("not selected")}[r.picked])))
		title(draw.IconPath, i18n.T("Connection"))
		field(i18n.T("Path"), jumpLabel(r.settings), draw.Jump)
		field(i18n.T("User"), r.settings.User, draw.Base)
		field(i18n.T("Port"), r.settings.Port, draw.Base)
		reachable(r.target())
		switch {
		case r.IsIP():
			lines = append(lines, "", draw.Dim.Render(i18n.T("Only the IP address is known, so your patterns for domains do not apply.")))
		case jumpValue(r.settings) == noJump:
			lines = append(lines, "", draw.Dim.Render(i18n.T("None of your patterns sets a jump host for this name.")))
		}
		title(draw.IconFile, i18n.T("Found in"))
		lines = append(lines, draw.Base.Render(sshconfig.Clean(strings.Join(r.Sources, ", "))))
	case m.tab == tabShared:
		c := m.open.shared[i]
		name = sshconfig.Clean(connectionName(c))
		m.sharedDetail(c, title, status, field, func(s string) { lines = append(lines, s) })
	case m.tab == tabSnippets:
		r := m.snippetRows()[i]
		name = sshconfig.Clean(r.Name)
		m.describeSnippet(r, title, func(s string) { lines = append(lines, s) })
	case m.tab == tabNetworks:
		r := m.networkRows()[i]
		name = sshconfig.Clean(r.Name)
		m.describeNetwork(r, title, field, func(s string) { lines = append(lines, s) })
	case m.tab == tabTags:
		r := m.tagRows()[i]
		name = sshconfig.Clean(r.text)
		m.describeTag(r, title, field, func(s string) { lines = append(lines, s) })
	case m.tab == tabResults:
		g := m.runs.groups[i]
		name = sshconfig.Clean(g.hosts[0])
		if n := len(g.hosts); n > 1 {
			name = i18n.Count(n, "%d host", "%d hosts", n)
		}
		m.describeResult(g, title, field, func(s string) { lines = append(lines, s) })
	case m.tab == tabList && m.listRow(i).network != nil:
		v := m.listRow(i).network
		name = sshconfig.Clean(v.Name)
		lines = append(lines, draw.Warn.Render(i18n.T("Network")))
		title(draw.IconNetwork, i18n.T("Checks"))
		field(i18n.T("Subnets"), strings.Join(v.Subnets, ", "), draw.Base)
		field("DNS", v.DNSText(), draw.Base)
		field(i18n.T("Probe"), v.Probe, draw.Base)
		m.draftDetail(title, func(s string) { lines = append(lines, s) })
	case m.tab == tabList && m.listRow(i).snippet != nil:
		s := m.listRow(i).snippet
		name = sshconfig.Clean(s.Name)
		lines = append(lines, draw.Dim.Render(i18n.T("snippet")), "", draw.Base.Render(sshconfig.Clean(cmp.Or(s.Description, noValue))))
		title(draw.IconCommand, i18n.T("Command"))
		m.addCommand(s.Command, func(s string) { lines = append(lines, s) })
		title(draw.IconCommand, i18n.T("Shell"))
		lines = append(lines, draw.Base.Render(shellText(s.Interactive)))
		m.draftDetail(title, func(s string) { lines = append(lines, s) })
	case m.tab == tabList:
		r := m.listRow(i)
		c := r.cells()
		names := []string{"", "", i18n.T("Address"), i18n.T("Jump host"), i18n.T("Tags"), i18n.T("User"), i18n.T("Port"), i18n.T("Aliases")}
		if r.jump != nil {
			names[7] = i18n.T("Domains")
		}
		if r.tunnel != nil {
			names[2], names[3], names[6] = i18n.T("Target"), i18n.T("Host"), i18n.T("Local port")
		}
		name = sshconfig.Clean(c[0])
		lines = append(lines, draw.Dim.Render(c[1]), "")
		for at := 2; at < len(c); at++ {
			field(names[at], c[at], r.style(at))
		}
		if r.jump != nil {
			field(i18n.T("Network"), r.jump.Network, draw.Warn)
		}
		if r.host != nil {
			field(i18n.T("Network"), r.host.Network, draw.Warn)
		}
		m.draftDetail(title, func(s string) { lines = append(lines, s) })
	case m.tab == tabKeys:
		name = sshconfig.Clean(m.keys.rows[i].title())
		m.keyRowDetail(m.keys.rows[i], title, func(s string) { lines = append(lines, s) })
	case m.tab == tabPatterns:
		b := m.survey.Patterns[i]
		lines = append(lines, draw.BlockTitle(b, m.detailInner())...)
		for _, o := range b.Options {
			lines = append(lines, draw.Option(o, m.detailInner())...)
		}
		if m.tags != nil {
			showTags(m.tags.Get([]string{b.Title()}))
		}
		if hosts, known := m.appliesTo(i); known && !m.column().side {
			title(draw.IconHost, i18n.T("Applies to")+" ("+strconv.Itoa(len(hosts))+")")
			shown := min(len(hosts), maxApplies)
			for _, h := range hosts[:shown] {
				lines = append(lines, draw.Base.Render(sshconfig.Clean(m.survey.Hosts[h].Name)))
			}
			if more := len(hosts) - shown; more > 0 {
				lines = append(lines, draw.Dim.Render(i18n.Tf("and %d more", more)))
			}
			if len(hosts) == 0 {
				none()
			}
		} else if !m.column().side {
			title(draw.IconHost, i18n.T("Applies to"))
			lines = append(lines, draw.Dim.Render(i18n.T("Only ssh knows to which hosts it applies.")))
		}
		title(draw.IconFile, i18n.T("Source"))
		lines = append(lines, draw.Dim.Render(sshconfig.Clean(b.File)+":"+strconv.Itoa(b.Line)))
	case m.tab == tabCleanup:
		r := m.cleanup.rows[i]
		name = sshconfig.Clean(m.survey.Hosts[r.host].Name)
		m.describeSuspect(r, title, field, func(l string) { lines = append(lines, l) })
	case m.tab == tabArchive:
		h := m.archive.hosts[i]
		name = sshconfig.Clean(h.Name)
		m.describeArchived(h, title, field, func(l string) { lines = append(lines, l) })
	case m.tab == tabLists:
		name = m.describeScope(i, title, field, func(l string) { lines = append(lines, l) })
	default:
		m.messages()[i].describe(m.detailInner(), title, func(l string) { lines = append(lines, l) })
	}
	return name, lines
}

// buttons are the main actions, on the last line of the details if it is free.
func (m *model) buttons() strip {
	i, ok := m.selected()
	if height := m.rowsHeight() + 1; !ok || !m.showsDetails() || len(m.detail()) > height-2 {
		return strip{y: -1}
	}
	s := strip{x: m.listWidth() + 3, y: m.layout().head + m.rowsHeight()}
	add := func(key tea.KeyPressMsg, text string) {
		look := draw.Chip
		if len(s.pieces) == 0 {
			look = draw.Selected
		} else {
			s.pieces = append(s.pieces, draw.Piece{Text: " "})
		}
		label := draw.Piece{Text: "  " + text + "  ", Style: look, Key: key}
		if draw.Style == theme.Pills {
			label.Text = " " + text + " "
			s.pieces = append(s.pieces, draw.Capsule([]draw.Piece{label}, look)...)
			return
		}
		s.pieces = append(s.pieces, label)
	}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	switch m.tab {
	case tabHosts:
		if rows, _ := m.markedHosts(); len(rows) > 0 { // the keys act on all of them
			add(enter, i18n.Count(len(rows), "%d host selected", "%d hosts selected", len(rows)))
			return s
		}
		add(enter, i18n.T("Connect"))
	case tabBastions:
		add(enter, map[bool]string{false: i18n.T("Connect"), true: i18n.T("Disconnect")}[m.isOpen(i)])
	case tabTunnels:
		add(enter, map[bool]string{false: i18n.T("Start"), true: i18n.T("Stop")}[m.isOpen(i)])
	case tabImport, tabExport:
		switch m.target() {
		case "":
			add(enter, i18n.Tf("Create %d", len(m.picked())))
		default:
			add(enter, i18n.Tf("Write %d", len(m.picked())))
		}
		add(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Select"))
		return s
	case tabShared:
		if m.open.shared[i].State == control.Dead {
			add(enter, i18n.T("Remove"))
		} else {
			add(enter, i18n.T("End"))
			add(char('D'), i18n.T("Disconnect"))
		}
		return s
	case tabList:
		add(enter, i18n.T("Edit"))
		add(char('D'), i18n.T("Delete"))
		return s
	case tabKeys:
		add(char('D'), i18n.T("Delete"))
		return s
	case tabSnippets:
		add(enter, i18n.T("Run"))
		add(char('e'), i18n.T("Edit"))
		add(char('D'), i18n.T("Delete"))
		return s
	case tabNetworks:
		add(enter, i18n.T("Check"))
		add(char('e'), i18n.T("Edit"))
		add(char('D'), i18n.T("Delete"))
		return s
	case tabResults:
		add(enter, i18n.T("Show the output"))
		if m.runs.going() {
			add(char('D'), i18n.T("Stop"))
		} else if m.runs.file != "" {
			add(char('D'), i18n.T("Delete"))
		}
		return s
	case tabCleanup, tabArchive:
		if rows, _ := m.markedRows(); len(rows) > 0 {
			add(enter, i18n.Count(len(rows), "%d host selected", "%d hosts selected", len(rows)))
			return s
		}
		if m.tab == tabArchive {
			add(enter, i18n.T("Bring back"))
			add(char('D'), i18n.T("Delete"))
			return s
		}
		add(enter, i18n.T("Decide"))
		add(char('x'), i18n.T("Archive this"))
		return s
	case tabMessages:
		add(enter, m.messages()[i].button)
		return s
	}
	add(char('e'), i18n.T("Edit"))
	if m.tab == tabHosts || m.tab == tabPatterns {
		add(char('t'), i18n.T("Tags"))
	}
	return s
}

func (m *model) renderDetail() []string {
	lines, height := m.detail(), m.rowsHeight()+1
	if all, room := len(lines), m.detailRoom(len(lines)); all > room {
		top := m.detailTop(all)
		lines = append(lines[top:top+room:top+room], moreDetails(top, all-top-room))
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	if b := m.buttons(); b.y >= 0 {
		lines[height-1] = draw.Render(b.pieces, m.detailInner())
	}
	l, here := m.layout(), m.beingDrawn().active
	edge := draw.EdgeLook(here)
	for i := range lines {
		switch {
		case l.framed:
			lines[i] = " " + draw.Pad(lines[i], m.detailInner()) + " "
		case draw.Style == theme.Cards:
			lines[i] = edge.Render("│") + draw.OnPanel("  "+draw.Pad(lines[i], m.detailInner())+"  ")
		default:
			lines[i] = edge.Render(" │ ") + lines[i]
		}
	}
	switch {
	case l.titled:
		name, _ := m.describe(0)
		lines = draw.TitledFrame(lines, m.detailInner()+2, m.tabTitles()[m.tab].icon, name, here)
	case l.framed:
		lines = draw.Frame(lines, m.detailInner()+2, here)
	default:
		return lines
	}
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	return lines
}

func (m *model) fit(s string, width int) string {
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func joinCells(cells []string, widths []int) string {
	var b strings.Builder
	for i, c := range cells {
		if widths[i] == 0 {
			continue
		}
		c = ansi.Truncate(c, widths[i], "…")
		b.WriteString(c)
		b.WriteString(strings.Repeat(" ", widths[i]-ansi.StringWidth(c)+columnGap))
	}
	return strings.TrimRight(b.String(), " ")
}

// fullColumnWidths returns the widest cell or header in each column.
func fullColumnWidths(head []string, rows [][]string) []int {
	widths := make([]int, len(head))
	for i, h := range head {
		widths[i] = ansi.StringWidth(h)
	}
	for _, row := range rows {
		for i, c := range row {
			widths[i] = max(widths[i], ansi.StringWidth(c))
		}
	}
	return widths
}

// fitColumnWidths fits columns into width. Columns start capped by maxCellWidth
// (or caps[i] when set); if they still need more, the last ones are left out
// first, then the widest one shrinks. Spare room expands visible columns up to
// their full width.
func fitColumnWidths(full, caps []int, width int) []int {
	const (
		least    = 6
		keepCols = 3
	)
	widths := make([]int, len(full))
	limit := maxCellWidth
	if len(full) == 2 {
		limit = width
	}
	for i, w := range full {
		capWidth := limit
		if i < len(caps) && caps[i] > 0 {
			capWidth = min(capWidth, caps[i])
		}
		widths[i] = min(w, capWidth)
	}
	total := max(0, len(widths)-1) * columnGap
	for _, w := range widths {
		total += w
	}
	for i := len(widths) - 1; i >= keepCols && total > width; i-- {
		total -= widths[i] + columnGap
		widths[i] = 0
	}
	for ; total > width; total-- {
		widest := 0
		for i, w := range widths {
			if w > widths[widest] {
				widest = i
			}
		}
		if widths[widest] <= least {
			break
		}
		widths[widest]--
	}
	for total < width {
		grew := false
		for i := range widths {
			if total >= width {
				break
			}
			if widths[i] > 0 && widths[i] < full[i] {
				widths[i]++
				total++
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	return widths
}

// columnWidths fits the columns into width. If they need more, the last ones
// are left out first; then the widest one shrinks, so that short columns such
// as the name stay readable. A left out column has the width 0.
func columnWidths(head []string, rows [][]string, width int) []int {
	return fitColumnWidths(fullColumnWidths(head, rows), nil, width)
}

func (m *model) bastionState(b sshconfig.Bastion) string {
	switch {
	case m.open.bastions[b.Dest]:
		return i18n.T("connected")
	case !m.control.CanShare(b.Settings):
		return i18n.T("not shared")
	}
	return i18n.T("disconnected")
}

func (m *model) tunnelState(host string) string {
	if m.open.tunnels[host] {
		return i18n.T("running")
	}
	return i18n.T("stopped")
}

// isOpen reports whether a row of the current tab is an open connection.
func (m *model) isOpen(row int) bool {
	switch m.tab {
	case tabBastions:
		return m.open.bastions[m.survey.Bastions[row].Dest]
	case tabTunnels:
		return m.open.tunnels[m.survey.Hosts[m.tunnels()[row]].Name]
	case tabShared:
		return m.open.shared[row].State == control.Open
	}
	return false
}

func jumpLabel(s sshconfig.Settings) string {
	return valueLabel("jump", jumpValue(s))
}

// noJump is what ssh calls a direct connection.
const noJump = "none"

func jumpValue(s sshconfig.Settings) string {
	switch {
	case s.Err != nil:
		return "?"
	case s.ProxyJump != "" && s.ProxyJump != "none":
		return s.ProxyJump
	case s.ProxyCommand != "" && s.ProxyCommand != "none":
		return "ProxyCommand"
	}
	return noJump
}

func optionSummary(b sshconfig.Block) string {
	parts := make([]string, 0, len(b.Options))
	for _, o := range b.Options {
		parts = append(parts, o.Key+" "+o.Value)
	}
	return strings.Join(parts, ", ")
}

// oneLine prepares an error for a single line.
func oneLine(s string) string { return i18n.System(strings.Join(strings.Fields(s), " ")) }

func baseName(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}
