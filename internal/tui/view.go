package tui

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/team"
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

// piece is a styled part of a line that can be clicked if key or click is set.
type piece struct {
	text  string
	style lipgloss.Style
	key   tea.KeyPressMsg
	click func() tea.Cmd // instead of key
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
	v.BackgroundColor = background
	v.ForegroundColor = foreground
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
	draw := func(s strip) { lines[s.y] = renderPieces(s.pieces, m.width) }
	for _, s := range m.top() {
		draw(s)
	}
	var body []string
	switch {
	case m.showsDetails():
		body = m.renderList()
		for i, d := range m.renderDetail() {
			body[i] += d
		}
	default:
		body = m.renderList()
	}
	copy(lines[l.head-l.left:], body)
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

// frame puts a frame around lines of the same width.
func frame(lines []string, width int) []string {
	out := []string{line.Render("╭" + strings.Repeat("─", width) + "╮")}
	for _, l := range lines {
		out = append(out, line.Render("│")+l+line.Render("│"))
	}
	return append(out, line.Render("╰"+strings.Repeat("─", width)+"╯"))
}

type tabTitle struct {
	icon, name, count string
	key               tea.KeyPressMsg
	active, bad, good bool // good and bad colour the number
	hidden            bool
	levels            []piece        // several numbers instead of count
	click             func() tea.Cmd // instead of key
}

func (m *model) tabTitles() []tabTitle {
	names := []string{i18n.T("Hosts"), i18n.T("Jump hosts"), i18n.T("Tunnels"), i18n.T("Patterns"), i18n.T("Sockets"), i18n.T("Import"), i18n.T("Export"), i18n.T("Shared lists"), i18n.T("Host keys"), i18n.T("Messages")}
	icons := []string{iconHost, iconBastion, iconTunnel, iconPattern, iconShared, iconImport, iconExport, iconFile, iconKey, iconMessage}
	var counts []int
	if m.survey != nil {
		counts = []int{len(m.hosts()), len(m.survey.Bastions), len(m.tunnels()), len(m.survey.Patterns), len(m.open.shared), len(m.imports.rows), len(m.imports.rows), len(m.teamRows()), len(m.keys.rows), 0}
	}
	out := make([]tabTitle, len(names))
	for i, name := range names {
		t := tab(i)
		out[i] = tabTitle{icon: icons[i], name: name, key: char(tabKey(t)), active: t == m.tab, hidden: !m.shown(t)}
		if t == tabTeam { // its key opens the menu of all lists
			out[i].click = func() tea.Cmd { return m.show(tabTeam) }
		}
		if counts != nil {
			if t.picks() && !m.imports.done || t == tabKeys && !m.keys.done {
				continue // not known yet
			}
			out[i].count = " (" + strconv.Itoa(counts[i]) + ")"
			if (t == tabBastions || t == tabTunnels) && counts[i] > 0 {
				open := m.connectedBastions()
				if t == tabTunnels {
					open = m.openTunnels()
				}
				out[i].count, out[i].good = " ("+strconv.Itoa(open)+"/"+strconv.Itoa(counts[i])+")", open > 0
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
	name, count = base, dim
	switch {
	case t.active:
		name = active
	case t.bad:
		name, count = bad, bad
	}
	if t.good {
		count = good
	}
	return name, count
}

// pieces keeps the key and the number of entries apart, by colour and brackets.
func (t tabTitle) pieces(d tabDetail, key, name, count lipgloss.Style) []piece {
	if short := map[tabDetail]int{tabTiny: 4, tabShort: 5}[d]; short > 0 && !t.active {
		t.name = ansi.Truncate(t.name, short, "…")
	}
	out := []piece{
		{text: when(d >= tabIcons, icon(t.icon)), style: name.Underline(false), key: t.key},
		{text: t.key.Text, style: key.Bold(true), key: t.key},
		{text: " ", style: name.Underline(false), key: t.key},
		{text: t.name, style: name, key: t.key},
	}
	if d >= tabCounts {
		out = append(out, piece{text: t.count, style: count, key: t.key})
	}
	for _, l := range t.levels { // these matter also where there is no room for the others
		look := count.Foreground(l.style.GetForeground())
		if t.active || style == theme.Retro { // on a background that would hide the colours
			look = count
		}
		out = append(out, piece{text: l.text, style: look, key: t.key})
	}
	for i := range out {
		out[i].click = t.click
	}
	return out
}

// fitTabs takes the most detailed version that fits.
func fitTabs(width int, build func(tabDetail) []piece) []piece {
	for d := tabIcons; d > tabTiny; d-- {
		if out := build(d); piecesWidth(out) <= width {
			return out
		}
	}
	return build(tabTiny)
}

func (m *model) tabPieces() []piece {
	room := m.width
	if m.layout().boxed {
		room -= 4
	}
	out := fitTabs(room, func(d tabDetail) []piece {
		out := []piece{{text: " " + when(d >= tabIcons, icon(iconApp)) + "ssc ", style: selected.Bold(true)}}
		for _, t := range m.tabTitles() {
			if t.hidden {
				continue
			}
			name, count := t.looks()
			out = append(append(out, piece{text: "  "}), t.pieces(d, accent, name, count)...)
		}
		return out
	})
	if piecesWidth(out) > room {
		out = cutPieces(out, room)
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
	case tabTeam:
		return 'g'
	case tabKeys:
		return 'H'
	}
	return rune("123456789"[t])
}

// padPieces fills the line up to the width.
func padPieces(pieces []piece, width int) []piece {
	return append(pieces, piece{text: strings.Repeat(" ", max(0, width-piecesWidth(pieces)))})
}

func piecesWidth(pieces []piece) int {
	w := 0
	for _, p := range pieces {
		w += ansi.StringWidth(p.text)
	}
	return w
}

func (m *model) filterPieces() []piece {
	if len(m.filter) == 0 || m.survey == nil {
		return nil
	}
	return []piece{
		{text: "f " + icon(iconFilter), style: accent, key: char('f')},
		{text: sshconfig.Clean(m.filterText()), style: heading, key: char('f')},
		{text: "   F ", style: accent, key: char('F')},
		{text: i18n.T("clear filter"), style: dim, key: char('F')},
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
	case tabTeam:
		return i18n.T("Search: name, address or tag=prod")
	case tabKeys:
		return i18n.T("Search: name, host, fingerprint, file")
	case tabMessages:
		return i18n.T("Search: message, file")
	}
	return ""
}

func (m *model) searchPieces() []piece {
	text, look := searchHint(m.tab), dim
	if m.searching || m.query != "" {
		text, look = m.query, strong
		if m.searching {
			text += "█"
		}
	}
	out := []piece{{text: "s " + icon(iconSearch), style: accent, key: char('s')}, {text: text, style: look, key: char('s')}}
	if m.survey != nil {
		total := len(m.cells(m.tab))
		if m.tab == tabHosts {
			total = len(m.hosts())
		}
		count := i18n.Tf("%d of %d", m.rowCount(), total)
		if m.searchFor(m.tab).wrong {
			count = i18n.T("expression not complete")
		}
		out = append(out, piece{text: "   " + m.markedText() + count, style: dim})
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
		enter, esc := i18n.T("save"), i18n.T("cancel")
		if m.form.step {
			enter, esc = i18n.T("continue"), i18n.T("back")
		}
		add(true, enterKey, i18n.T("Enter"), enter)
		add(len(m.form.fields) > 1, tabKey, i18n.T("Tab"), i18n.T("next field"))
		if m.form.fields[m.form.cursor].choices != nil {
			add(true, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Space"), i18n.T("change"))
		}
		add(true, escKey, i18n.T("Esc"), esc)
		// Last, so that the others stay in place while it comes and goes.
		add(m.form.fields[m.form.cursor].offers(), tea.KeyPressMsg{Code: tea.KeyRight}, "→", i18n.T("take over"))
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
		if m.searching {
			add(true, enterKey, i18n.T("Enter"), i18n.T("to the list"))
			add(true, escKey, i18n.T("Esc"), i18n.T("clear"))
		}
		for _, a := range m.actions() {
			switch {
			case m.searching, a.quiet, buttons && (a.name == "f" || a.name == "n" || m.tab.picks() && a.name == "P"):
			default:
				add(true, a.key, a.name, a.text)
			}
			if a.key.Code == tea.KeyEnter {
				add(!m.searching && m.query != "", escKey, i18n.T("Esc"), i18n.T("clear"))
			}
		}
		add(m.searching, tabKey, i18n.T("Tab"), i18n.T("view"))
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
			w := ansi.StringWidth(p.text)
			click := p.click
			if click == nil && p.key.Code != 0 {
				click = func() tea.Cmd { return m.key(p.key) }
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
	if m.survey == nil {
		return nil
	}
	var out []zone
	l, t := m.layout(), m.table()
	x := l.left + ansi.StringWidth(m.beforeRow())
	arrow := func(at, delta int) {
		out = append(out, zone{y: l.head, from: x + at, to: x + at + 1, click: func() tea.Cmd { m.sideways(delta); return nil }})
	}
	if t.from >= 0 {
		arrow(t.fixed-1, -1)
	}
	if m.side[m.tab] < t.steps {
		arrow(t.room-1, 1)
	}
	if m.tab != tabHosts {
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
	return max(1, m.height-l.rows-l.below)
}

// listInner is the width of the list without its frame.
func (m *model) listInner() int { return m.listWidth() - 2*m.layout().left }

func (m *model) listWidth() int {
	if m.showsDetails() {
		return m.width - m.detailWidth()
	}
	return m.width
}

func (m *model) detailWidth() int {
	return max(detailMin, min(m.width*detailShare/100, m.width-listRoom))
}

// detailInner is the width of the details without their frame.
func (m *model) detailInner() int { return m.detailWidth() - detailFrame }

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
	case tabTeam:
		return []string{i18n.T("NAME"), i18n.T("KIND"), i18n.T("ADDRESS"), i18n.T("JUMP HOST"), i18n.T("TAGS"), i18n.T("USER"), i18n.T("PORT"), i18n.T("ALIASES, DOMAINS")}
	case tabKeys:
		return []string{i18n.T("NAME"), i18n.T("USED BY"), i18n.T("KIND"), i18n.T("FINGERPRINT"), i18n.T("SOURCE")}
	case tabMessages:
		return []string{i18n.T("KIND"), i18n.T("MESSAGE"), i18n.T("WHERE")}
	}
	head := []string{i18n.T("NAME"), i18n.T("ADDRESS"), i18n.T("JUMP HOST"), i18n.T("TAGS"), i18n.T("USER"), i18n.T("SOURCE"), i18n.T("LAST")}
	head[m.sortColumn()] += map[bool]string{false: " ▲", true: " ▼"}[m.descending]
	return head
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
			if hosts, known := m.appliesTo(i); known {
				count = strconv.Itoa(len(hosts))
			}
			title := strings.Join(b.Patterns, " ")
			if b.Match {
				title = b.Title()
			}
			out = append(out, []string{title, optionSummary(b), count, baseName(b.File)})
		}
	case tabBastions:
		for _, b := range m.survey.Bastions {
			out = append(out, []string{b.Name, stateMark(m.open.bastions[b.Dest]) + m.bastionState(b), b.Settings.HostName, b.Settings.User, strconv.Itoa(b.Hosts)})
		}
	case tabTunnels:
		for _, i := range m.tunnels() {
			h, s := m.survey.Hosts[i], m.survey.Settings[i]
			out = append(out, []string{
				h.Name, stateMark(m.open.tunnels[h.Name]) + m.tunnelState(h.Name), joinForwards(s.Forwards, forwardKind),
				joinForwards(s.Forwards, func(f sshconfig.Forward) string { return f.Listen }),
				joinForwards(s.Forwards, func(f sshconfig.Forward) string { return f.Target }), jumpLabel(s),
			})
		}
	case tabImport, tabExport:
		for _, r := range m.imports.rows {
			out = append(out, []string{pickMark(r.picked) + r.Address, jumpLabel(r.settings), r.settings.User, r.settings.Port, strings.Join(r.Sources, ", ")})
		}
	case tabShared:
		for _, c := range m.open.shared {
			out = append(out, []string{connectionName(c), stateMark(c.State == control.Open) + connectionState(c), connectionKind(c), connectionTarget(c), m.connectionAge(c), processID(c)})
		}
	case tabTeam:
		for _, r := range m.teamRows() {
			out = append(out, r.cells())
		}
	case tabKeys:
		for _, r := range m.keys.rows {
			out = append(out, r.cells())
		}
	case tabMessages:
		for _, n := range m.messages() {
			out = append(out, []string{strings.TrimSpace(n.level.mark()) + " " + n.level.label(), oneLine(n.text), n.where()})
		}
	default:
		for i, h := range m.survey.Hosts {
			s := m.survey.Settings[i]
			out = append(out, []string{h.Name, s.HostName, jumpLabel(s), m.tagSummary(i), s.User, m.sourceName(i), m.lastConnected(i)})
		}
	}
	for _, row := range out {
		for i := range row {
			row[i] = sshconfig.Clean(row[i])
		}
	}
	return out
}

// beforeRow is the room in front of the columns, for the cursor, the dot and the box.
func (m *model) beforeRow() string {
	switch {
	case m.marking():
		return hostMarker + strings.Repeat(" ", lipgloss.Width(pickMark(true)))
	case m.hasDots():
		return hostMarker
	}
	return noMarker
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
	lines = append(lines, heading.Render(m.fit(before+title, width)))

	for pos := m.offset[m.tab]; pos < len(rows) && len(lines) <= height; pos++ {
		lines = append(lines, m.renderRow(rows[pos], all[rows[pos]], t, pos == m.cursor[m.tab]))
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
		case m.tab == tabExport && m.query == "" && m.targetList() >= 0:
			text = i18n.Tf("The list %s has all hosts that ssc knows.", m.target())
		case m.tab == tabExport && m.query == "":
			text = i18n.T("Nothing to export. i reads an Ansible inventory.")
		case m.tab == tabImport && m.query == "":
			text = i18n.T("Nothing new found. i reads an Ansible inventory.")
		case m.tab == tabMessages && m.query == "":
			text = i18n.T("Nothing to report.")
		case m.tab == tabTeam && m.query == "":
			text = m.emptyTeamText()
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
		lines = append(lines, dim.Render(m.fit(noMarker+text, width)))
	}
	for len(lines) <= height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	if l := m.layout(); l.titled {
		t := m.tabTitles()[m.tab]
		return titledFrame(lines, width, t.icon, t.name, accent)
	} else if l.framed {
		return frame(lines, width)
	}
	return lines
}

// renderRow draws a row of the list. Only the row with the cursor has a background, and
// what is selected has a filled box and its name in the colour of the box.
func (m *model) renderRow(row int, cells []string, t table, current bool) string {
	broken := m.tab == tabHosts && m.survey.Settings[row].Err != nil
	picked := m.tab.picks() && m.imports.rows[row].picked || m.marking() && m.marked[m.survey.Hosts[row].Name]

	var columns strings.Builder
	for i, c := range cells {
		if t.widths[i] == 0 {
			continue
		}
		look, room := m.cellStyle(row, i), t.widths[i]
		switch {
		case broken:
			look = bad
		case picked && i == 0:
			look = accent
		}
		if current {
			look = onCursor(look.Bold(i == 0))
		}
		if box := pickMark(picked); m.tab.picks() && i == 0 && room > lipgloss.Width(box) {
			mark := pickLook(picked)
			if current {
				mark = onCursor(mark)
			}
			columns.WriteString(mark.Render(box))
			c, room = strings.TrimPrefix(c, box), room-lipgloss.Width(box)
		}
		columns.WriteString(look.Render(m.fit(c, room) + strings.Repeat(" ", columnGap)))
	}

	front, rest, end := noMarker, base, ""
	if current {
		rest, end = onCursor(base), cursorEnd()
		front = onCursor(accent).Render(marker())
	}
	if m.hasDots() {
		// The dot keeps its colour, also in a full bar.
		mark, look := m.reachMark(m.rowTarget(row))
		side := base
		if current && style != theme.Retro {
			side, look = rest, look.Background(cursorBack)
		}
		front = side.Render(" ") + look.Render(mark)
		if current {
			front = accent.Background(side.GetBackground()).Render(strings.TrimSpace(marker())) + look.Render(mark)
		}
	}
	if m.marking() {
		on := m.marked[m.survey.Hosts[row].Name]
		look := pickLook(on)
		if current {
			look = onCursor(look)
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
		return []lipgloss.Style{m.messages()[row].level.look(), base, dim}[column]
	}
	if column == 0 {
		return strong.Bold(false)
	}
	if (m.tab == tabBastions || m.tab == tabTunnels || m.tab == tabShared) && column == 1 {
		if m.isOpen(row) {
			return good
		}
		return dim
	}
	if m.tab == tabTeam {
		return m.teamRow(row).style(column)
	}
	if m.tab == tabKeys && (column > 2 || column == 1 && len(m.keys.rows[row].hosts) == 0) {
		return dim
	}
	if m.tab.picks() && column == 1 {
		return m.jumpStyle(m.imports.rows[row].settings)
	}
	if m.tab == tabHosts {
		switch column {
		case 2:
			return m.jumpStyle(m.survey.Settings[row])
		case 3:
			if list := m.tagsOf(row); len(list) > 0 {
				return tagStyle(tags.Parse(list[0]))
			}
		case 5, 6:
			return dim
		}
	}
	return base
}

func (m *model) jumpStyle(s sshconfig.Settings) lipgloss.Style {
	if jumpValue(s) == noJump {
		return dim
	}
	return colourOf(sshconfig.FirstHop(s.ProxyJump))
}

// detail returns the lines about the selected row. Its name is the first one, unless the
// frame has it.
func (m *model) detail() []string {
	name, lines := m.describe()
	if name != "" && !m.layout().titled {
		lines = append([]string{strong.Render(name)}, lines...)
	} else if len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	return strings.Split(lipgloss.Wrap(strings.Join(lines, "\n"), m.detailInner(), "/"), "\n")
}

// describe returns the name of the selected row, if it has one, and what is below it.
func (m *model) describe() (name string, lines []string) {
	title := func(symbol, s string) { lines = append(lines, "", renderTitle(symbol, s)) }
	field := func(name, value string, look lipgloss.Style) {
		if value != "" {
			lines = append(lines, dim.Render(name+strings.Repeat(" ", max(1, 14-ansi.StringWidth(name))))+look.Render(sshconfig.Clean(value)))
		}
	}
	i, ok := m.selected()
	switch {
	case !ok && m.tab == tabTeam && m.edited() != nil:
		m.draftDetail(title, func(s string) { lines = append(lines, s) })
	case !ok:
	case m.tab == tabHosts:
		h, s := m.survey.Hosts[i], m.survey.Settings[i]
		name = sshconfig.Clean(h.Name)
		if s.Err != nil {
			lines = append(lines, bad.Render(sshconfig.Clean(oneLine(s.Err.Error()))))
		}
		title(iconPath, i18n.T("Connection"))
		route := i18n.T("direct")
		if label := jumpLabel(s); label != route {
			route = label + " → " + i18n.T("target")
		}
		field(i18n.T("Path"), route, jump)
		field(i18n.T("User"), s.User, base)
		field(i18n.T("Port"), s.Port, base)
		if s.ForwardAgent {
			field(i18n.T("Agent"), i18n.T("forwarded"), bad)
		}
		field(i18n.T("Last"), m.lastConnected(i), base)
		if text, why, look := m.reachText(m.hostTargets(i)[0]); text != "" {
			if !m.reach.waiting[h.Name] {
				mark, _ := m.reachMark(m.hostTargets(i)[0])
				text = mark + text
			}
			field(i18n.T("Reachable"), text, look)
			if why != "" {
				lines = append(lines, dim.Render(sshconfig.Clean(why)))
			}
			target := m.hostTargets(i)[0].target()
			if last := m.reach.answered[target]; m.reach.results[target].State == reach.Down && !last.IsZero() {
				lines = append(lines, dim.Render(i18n.Tf("last answered %s", i18n.DateTime(last))))
			}
		}
		title(iconKey, i18n.T("Host key"))
		lines = append(lines, m.keyLines(h.Name, s)...)
		if list := m.tagsOf(i); len(list) > 0 {
			title(iconTag, i18n.T("Tags"))
			parts := make([]string, len(list))
			for i, t := range list {
				parts[i] = renderTag(t)
			}
			lines = append(lines, flow(parts, m.detailInner())...)
		}
		if _, lost := team.JoinTags(m.teamTags(i), m.ownTags(i)); len(lost) > 0 {
			lines = append(lines, bad.Render(sshconfig.Clean(i18n.Tf("A list overrides your tag: %s", strings.Join(lost, ", ")))))
		}
		if len(h.Aliases) > 0 {
			title(iconName, i18n.T("Also known as"))
			for _, a := range h.Aliases {
				lines = append(lines, base.Render(sshconfig.Clean(a)))
			}
		}
		title(iconFile, i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(h.File)+":"+strconv.Itoa(h.Line)))
		inherited := false
		for _, o := range m.survey.Config.Origins(h, s) {
			if o.Block.File == h.File && o.Block.Line == h.Line {
				continue
			}
			if !inherited {
				title(iconPattern, i18n.T("Set by a pattern"))
				inherited = true
			}
			lines = append(lines, renderOrigin(o, m.detailInner())...)
		}
		title(iconApp, i18n.T("Without ssc"))
		lines = append(lines, accent.Render("ssh "+sshconfig.Clean(h.Name)))
	case m.tab == tabBastions:
		b := m.survey.Bastions[i]
		name = sshconfig.Clean(b.Name)
		lines = append(lines, m.renderState(m.open.bastions[b.Dest], m.bastionState(b)))
		title(iconPath, i18n.T("Connection"))
		field(i18n.T("Address"), b.Settings.HostName, base)
		field(i18n.T("User"), b.Settings.User, base)
		field(i18n.T("Port"), b.Settings.Port, base)
		title(iconKey, i18n.T("Host key"))
		lines = append(lines, m.keyLines(b.Name, b.Settings)...)
		title(iconHost, i18n.T("Hosts through it"))
		for j, s := range m.survey.Settings {
			if b.Is(sshconfig.FirstHop(s.ProxyJump)) {
				lines = append(lines, base.Render(sshconfig.Clean(m.survey.Hosts[j].Name)))
			}
		}
		if !m.control.CanShare(b.Settings) {
			lines = append(lines, "", bad.Render(m.whyNotShared()))
		}
	case m.tab == tabTunnels:
		at := m.tunnels()[i]
		h, s := m.survey.Hosts[at], m.survey.Settings[at]
		name = sshconfig.Clean(h.Name)
		lines = append(lines, m.renderState(m.open.tunnels[h.Name], m.tunnelState(h.Name)))
		title(iconTunnel, i18n.T("Forwards"))
		for _, f := range s.Forwards {
			text := f.Listen
			if f.Target != "" {
				text += " → " + f.Target
			}
			field(forwardKind(f), text, base)
			if exposed(f) {
				lines = append(lines, bad.Render(i18n.T("Other computers in the network can reach this port.")))
			}
		}
		title(iconFile, i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(h.File)+":"+strconv.Itoa(h.Line)))
		if t := m.listTunnel(at); t != nil {
			lines = append(lines, dim.Render(i18n.Tf("from the list %s", sshconfig.Clean(m.team.combined.TunnelFrom[strings.ToLower(t.Name)]))))
		}
		title(iconApp, i18n.T("Without ssc"))
		lines = append(lines, accent.Render("ssh -N "+sshconfig.Clean(h.Name)))
	case m.tab.picks():
		r := m.imports.rows[i]
		name = sshconfig.Clean(r.Address)
		lines = append(lines, dim.Render(strings.TrimSpace(pickMark(r.picked)+map[bool]string{true: i18n.T("selected"), false: i18n.T("not selected")}[r.picked])))
		title(iconPath, i18n.T("Connection"))
		field(i18n.T("Path"), jumpLabel(r.settings), jump)
		field(i18n.T("User"), r.settings.User, base)
		field(i18n.T("Port"), r.settings.Port, base)
		if text, why, look := m.reachText(r.target()); text != "" {
			if !m.reach.waiting[r.Address] {
				mark, _ := m.reachMark(r.target())
				text = mark + text
			}
			field(i18n.T("Reachable"), text, look)
			for line := range strings.Lines(why) {
				lines = append(lines, dim.Render(sshconfig.Clean(strings.TrimSpace(line))))
			}
		}
		switch {
		case r.IsIP():
			lines = append(lines, "", dim.Render(i18n.T("Only the IP address is known, so your patterns for domains do not apply.")))
		case jumpValue(r.settings) == noJump:
			lines = append(lines, "", dim.Render(i18n.T("None of your patterns sets a jump host for this name.")))
		}
		title(iconFile, i18n.T("Found in"))
		lines = append(lines, base.Render(sshconfig.Clean(strings.Join(r.Sources, ", "))))
	case m.tab == tabShared:
		c := m.open.shared[i]
		name = sshconfig.Clean(connectionName(c))
		lines = append(lines, m.renderState(c.State == control.Open, connectionState(c)))
		m.sharedDetail(c, title, field, func(s string) { lines = append(lines, s) })
	case m.tab == tabTeam:
		r := m.teamRow(i)
		c := r.cells()
		names := []string{"", "", i18n.T("Address"), i18n.T("Jump host"), i18n.T("Tags"), i18n.T("User"), i18n.T("Port"), i18n.T("Aliases")}
		if r.jump != nil {
			names[7] = i18n.T("Domains")
		}
		if r.tunnel != nil {
			names[2], names[3], names[6] = i18n.T("Target"), i18n.T("Host"), i18n.T("Local port")
		}
		name = sshconfig.Clean(c[0])
		lines = append(lines, dim.Render(c[1]), "")
		for at := 2; at < len(c); at++ {
			field(names[at], c[at], r.style(at))
		}
		m.draftDetail(title, func(s string) { lines = append(lines, s) })
	case m.tab == tabKeys:
		name = sshconfig.Clean(m.keys.rows[i].title())
		m.keyRowDetail(m.keys.rows[i], title, func(s string) { lines = append(lines, s) })
	case m.tab == tabPatterns:
		b := m.survey.Patterns[i]
		lines = append(lines, renderBlockTitle(b, m.detailInner())...)
		for _, o := range b.Options {
			lines = append(lines, renderOption(o, m.detailInner())...)
		}
		if hosts, known := m.appliesTo(i); known {
			title(iconHost, i18n.T("Applies to")+" ("+strconv.Itoa(len(hosts))+")")
			shown := min(len(hosts), maxApplies)
			for _, h := range hosts[:shown] {
				lines = append(lines, base.Render(sshconfig.Clean(m.survey.Hosts[h].Name)))
			}
			if more := len(hosts) - shown; more > 0 {
				lines = append(lines, dim.Render(i18n.Tf("and %d more", more)))
			}
		}
		title(iconFile, i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(b.File)+":"+strconv.Itoa(b.Line)))
	default:
		m.messages()[i].describe(title, func(l string) { lines = append(lines, l) })
	}
	return name, lines
}

func (m *model) renderState(open bool, text string) string {
	if open {
		return good.Render(stateMark(open) + text)
	}
	return dim.Render(stateMark(open) + text)
}

// buttons are the main actions, on the last line of the details if it is free.
func (m *model) buttons() strip {
	i, ok := m.selected()
	if height := m.rowsHeight() + 1; !ok || !m.showsDetails() || len(m.detail()) > height-2 {
		return strip{y: -1}
	}
	s := strip{x: m.listWidth() + 3, y: m.layout().head + m.rowsHeight()}
	add := func(key tea.KeyPressMsg, text string) {
		look := chip
		if len(s.pieces) == 0 {
			look = selected
		} else {
			s.pieces = append(s.pieces, piece{text: " "})
		}
		label := piece{text: "  " + text + "  ", style: look, key: key}
		if style == theme.Pills {
			label.text = " " + text + " "
			s.pieces = append(s.pieces, capsule([]piece{label}, look)...)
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
	case tabTeam:
		add(enter, i18n.T("Edit"))
		add(char('D'), i18n.T("Delete"))
		return s
	case tabKeys:
		add(char('D'), i18n.T("Delete"))
		return s
	case tabMessages:
		add(enter, m.messages()[i].button)
		return s
	}
	add(char('e'), i18n.T("Edit"))
	if m.tab == tabHosts {
		add(char('t'), i18n.T("Tags"))
	}
	return s
}

func (m *model) renderDetail() []string {
	lines, height := m.detail(), m.rowsHeight()+1
	for len(lines) < height {
		lines = append(lines, "")
	}
	lines = lines[:height]
	if b := m.buttons(); b.y >= 0 {
		lines[height-1] = renderPieces(b.pieces, m.detailInner())
	}
	l := m.layout()
	for i := range lines {
		switch {
		case l.framed:
			lines[i] = " " + pad(lines[i], m.detailInner()) + " "
		case style == theme.Cards:
			lines[i] = " " + onPanel("  "+pad(lines[i], m.detailInner())+"  ")
		case style == theme.Pills:
			lines[i] = "   " + lines[i]
		default:
			lines[i] = line.Render(" │ ") + lines[i]
		}
	}
	switch {
	case l.titled:
		name, _ := m.describe()
		lines = titledFrame(lines, m.detailInner()+2, m.tabTitles()[m.tab].icon, name, line)
	case l.framed:
		lines = frame(lines, m.detailInner()+2)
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

// columnWidths fits the columns into width. If they need more, the last ones
// are left out first; then the widest one shrinks, so that short columns such
// as the name stay readable. A left out column has the width 0.
func columnWidths(head []string, rows [][]string, width int) []int {
	const (
		least    = 6
		keepCols = 3
	)
	widths := make([]int, len(head))
	for i, h := range head {
		widths[i] = ansi.StringWidth(h)
	}
	limit := maxCellWidth
	if len(head) == 2 {
		limit = width
	}
	for _, row := range rows {
		for i, c := range row {
			widths[i] = max(widths[i], min(limit, ansi.StringWidth(c)))
		}
	}
	total := (len(widths) - 1) * columnGap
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
	return widths
}

// tagStyle gives each group of tags its colour.
func tagStyle(t tags.Tag) lipgloss.Style {
	if t.Group == "" {
		return base
	}
	return colourOf(t.Group)
}

// renderTag shows a tag with a group as two parts. That a host can have only one value of a
// scoped group matters while editing, and only there the tag is shown as it is written.
func renderTag(text string) string {
	t, look := tags.Parse(text), tagStyle(tags.Parse(text))
	value, group := sshconfig.Clean(t.Value), sshconfig.Clean(t.Group)
	switch {
	case t.Group != "" && nerdFont:
		colour := look.GetForeground()
		return look.Render(roundLeft) + base.Foreground(background).Background(colour).Render(group+" ") +
			look.Background(raised).Render(" "+value) + base.Foreground(raised).Render(roundRight)
	case t.Group != "":
		return base.Foreground(background).Background(look.GetForeground()).Render(" "+group+" ") + look.Background(raised).Render(" "+value+" ")
	}
	return pill(value, look.Background(raised))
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
