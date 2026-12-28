package tui

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/team"
	"github.com/NemesisRE/ssc/internal/theme"
)

const (
	minWidth     = 40
	minHeight    = 8
	detailInner  = 41
	detailWidth  = detailInner + 5
	detailFrom   = 110 // show details beside the list from this width on
	columnGap    = 2
	maxCellWidth = 48

	// The marker shows the selected row in terminals without colours.
	marker   = "› "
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
	case m.form != nil:
		body = m.renderForm()
	case m.width >= detailFrom:
		body = m.renderList()
		for i, d := range m.renderDetail() {
			body[i] += d
		}
	default:
		body = m.renderList()
	}
	copy(lines[l.head-l.left:], body)
	lines[m.height-2] = m.renderStatus()
	draw(m.hints())
	screen := strings.Join(lines, "\n")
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

func (m *model) renderStatus() string {
	if p := m.prompt; p != nil {
		// The end of a long text stays visible, also in a narrow window.
		label := ansi.Truncate(p.label, max(0, m.width-30), "…") + " "
		left := m.width - ansi.StringWidth(label)
		line := heading.Render(label) + p.render(true, left)
		if left -= max(ansi.StringWidth(p.value()), p.pos+1); p.err != "" && left > 0 {
			line += bad.Render(ansi.Truncate("  "+p.err, left, "…"))
		}
		return line
	}
	look, symbol := good, iconCheck
	if m.statusBad {
		look, symbol = bad, iconProblem
	}
	if m.status == "" {
		return ""
	}
	return look.Render(m.fit(icon(symbol)+m.status, m.width))
}

type tabTitle struct {
	icon, name, count string
	key               tea.KeyPressMsg
	active, bad       bool
	hidden            bool
	click             func() tea.Cmd // instead of key
}

func (m *model) tabTitles() []tabTitle {
	names := []string{i18n.T("Hosts"), i18n.T("Jump hosts"), i18n.T("Tunnels"), i18n.T("Sockets"), i18n.T("Patterns"), i18n.T("Import/Export"), i18n.T("Team lists"), i18n.T("Check")}
	icons := []string{iconHost, iconBastion, iconTunnel, iconShared, iconPattern, iconImport, iconFile, iconCheck}
	var counts []int
	if m.survey != nil {
		counts = []int{len(m.survey.Hosts), len(m.survey.Bastions), len(m.tunnels()), len(m.open.shared), len(m.survey.Patterns), len(m.imports.rows), len(m.teamRows()), len(m.survey.Problems)}
	}
	out := make([]tabTitle, len(names))
	for i, name := range names {
		t := tab(i)
		out[i] = tabTitle{icon: icons[i], name: name, key: char(tabKey(t)), active: t == m.tab, hidden: !m.shown(t)}
		if t == tabTeam { // its key opens the menu of all lists
			out[i].click = func() tea.Cmd { return m.show(tabTeam) }
		}
		if counts != nil {
			if t == tabImport && !m.imports.done {
				continue // not known yet
			}
			out[i].count = " (" + strconv.Itoa(counts[i]) + ")"
			if out[i].bad = t == tabCheck && counts[i] > 0; out[i].bad {
				out[i].icon = iconProblem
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
			name, count := base, dim
			switch {
			case t.active:
				name = active
			case t.bad:
				name, count = bad, bad
			}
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
	case tabCheck:
		return '0'
	case tabImport:
		return 'x'
	case tabTeam:
		return 'g'
	}
	return rune("123456789"[t])
}

// bastionPieces fills the room with the state of all jump hosts at the right edge,
// or with nothing if it is too small.
func (m *model) bastionPieces(room int) []piece {
	empty := []piece{{text: strings.Repeat(" ", max(0, room))}}
	if m.survey == nil {
		return empty
	}
	var out []piece
	for _, b := range m.survey.Bastions {
		open, look := m.open.bastions[b.Dest], dim
		if open {
			look = good
		}
		out = append(out, piece{text: "  "}, piece{
			text: stateMark(open) + sshconfig.Clean(b.Name), style: look,
			click: func() tea.Cmd { return m.toggleBastion(b) },
		})
	}
	left := room - piecesWidth(out)
	if left < 0 {
		return empty
	}
	return append([]piece{{text: strings.Repeat(" ", left)}}, out...)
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

func (m *model) searchPieces() []piece {
	text, look := i18n.T("Search: name, address, jump host, tag"), dim
	if m.searching || m.query != "" {
		text, look = m.query, strong
		if m.searching {
			text += "█"
		}
	}
	out := []piece{{text: "s " + icon(iconSearch), style: accent, key: char('s')}, {text: text, style: look, key: char('s')}}
	if m.survey != nil {
		total := len(m.cells(m.tab))
		out = append(out, piece{text: "   " + i18n.Tf("%d of %d", m.rowCount(), total), style: dim})
	}
	return out
}

func (m *model) hintPieces() []piece {
	type hint struct {
		key  tea.KeyPressMsg
		name string
		text string
	}
	var hints []hint
	var last *hint // always there, whatever else fits
	add := func(on bool, key tea.KeyPressMsg, name, text string) {
		if on {
			hints = append(hints, hint{key, name, text})
		}
	}
	letter := func(on bool, key rune, text string) { add(on, char(key), string(key), text) }
	enterKey, escKey, tabKey := tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEscape}, tea.KeyPressMsg{Code: tea.KeyTab}
	switch {
	case m.form != nil:
		add(true, enterKey, "Enter", i18n.T("save"))
		add(true, tabKey, "Tab", i18n.T("next field"))
		if m.form.fields[m.form.cursor].choices != nil {
			add(true, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Space"), i18n.T("change"))
		}
		add(true, escKey, "Esc", i18n.T("cancel"))
	case m.menu != nil:
		add(!m.menu.info, enterKey, "Enter", i18n.T("select"))
		for _, k := range m.menu.keys {
			letter(true, k.key, k.text)
		}
		add(true, escKey, "Esc", i18n.T("close"))
	case m.prompt != nil:
		enter := m.prompt.enter
		if enter == "" {
			enter = i18n.T("save")
		}
		add(true, enterKey, "Enter", enter)
		add(len(m.prompt.matches()) > 0, tabKey, "Tab", i18n.T("take over"))
		add(true, escKey, "Esc", i18n.T("cancel"))
	default:
		// The search line shows its own key, and so do the buttons beside it.
		buttons := m.hasSearchButtons()
		for _, a := range m.actions() {
			switch {
			case a.quiet, buttons && (a.name == "f" || a.name == "n"), m.searching && a.key.Text != "":
			default:
				add(true, a.key, a.name, a.text)
			}
			if a.name == "Enter" {
				add(m.searching || m.query != "", escKey, "Esc", i18n.T("clear"))
			}
		}
		add(m.searching, tabKey, "Tab", i18n.T("view"))
		if !m.searching {
			last = &hint{char('?'), "?", i18n.T("keys")}
		}
	}
	var out []piece
	width := func(h hint) int { return ansi.StringWidth(h.name+h.text) + 5 }
	left := m.width + 2 // the gap behind the last one needs no room
	if last != nil {
		left -= width(*last)
	}
	fits := 0
	for fits < len(hints) && width(hints[fits]) <= left {
		left -= width(hints[fits])
		fits++
	}
	// Leave out what does not fit, instead of showing half of it.
	if hints = hints[:fits]; last != nil {
		hints = append(hints, *last)
	}
	for _, h := range hints {
		out = append(out, piece{text: " " + h.name + " ", style: accent.Background(raised).Bold(true), key: h.key},
			piece{text: " " + h.text, style: base, key: h.key}, piece{text: "  "})
	}
	return out
}

// hints is the last line of the screen.
func (m *model) hints() strip { return strip{y: m.height - 1, pieces: m.hintPieces()} }

func (m *model) zones() []zone {
	if m.form != nil {
		return append(m.formZones(), m.zonesOf(m.hints())...)
	}
	out := append(m.headerZones(), m.zonesOf(m.top()...)...)
	return append(out, m.zonesOf(m.hints(), m.buttons())...)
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
	x := l.left + len(noMarker)
	if m.tab == tabHosts {
		x = l.left + len(hostMarker)
	}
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
	if m.width >= detailFrom {
		return m.width - detailWidth
	}
	return m.width
}

func (m *model) header(t tab) []string {
	switch t {
	case tabPatterns:
		return []string{i18n.T("PATTERN"), i18n.T("SETTINGS"), i18n.T("HOSTS"), i18n.T("SOURCE")}
	case tabBastions:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("ADDRESS"), i18n.T("USER"), i18n.T("HOSTS")}
	case tabTunnels:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("KIND"), i18n.T("PORT"), i18n.T("SERVICE"), i18n.T("JUMP HOST")}
	case tabImport:
		return []string{i18n.T("ADDRESS"), i18n.T("REACHABLE"), i18n.T("JUMP HOST"), i18n.T("USER"), i18n.T("PORT"), i18n.T("FOUND IN")}
	case tabShared:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("KIND"), i18n.T("TARGET"), i18n.T("SINCE"), i18n.T("PROCESS")}
	case tabTeam:
		return []string{i18n.T("NAME"), i18n.T("KIND"), i18n.T("ADDRESS"), i18n.T("JUMP HOST"), i18n.T("TAGS"), i18n.T("USER"), i18n.T("PORT"), i18n.T("ALIASES, DOMAINS")}
	case tabCheck:
		return []string{i18n.T("PROBLEM"), i18n.T("WHERE")}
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
	case tabImport:
		for _, r := range m.imports.rows {
			out = append(out, []string{stateMark(r.picked) + r.Address, m.reachWord(r), jumpLabel(r.settings), r.settings.User, r.settings.Port, strings.Join(r.Sources, ", ")})
		}
	case tabShared:
		for _, c := range m.open.shared {
			out = append(out, []string{connectionName(c), stateMark(c.State == control.Open) + connectionState(c), connectionKind(c), connectionTarget(c), m.connectionAge(c), processID(c)})
		}
	case tabTeam:
		for _, r := range m.teamRows() {
			out = append(out, r.cells())
		}
	case tabCheck:
		for _, p := range m.survey.Problems {
			out = append(out, []string{oneLine(p.Message()), baseName(p.File) + ":" + strconv.Itoa(max(1, p.Line))})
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

func (m *model) renderList() []string {
	width, height := m.listInner(), m.rowsHeight()
	lines := make([]string, 0, height+1)
	all, rows := m.cells(m.tab), m.visible(m.tab)
	blank := noMarker
	if m.tab == tabHosts {
		blank = hostMarker
	}
	t := m.table()
	join := func(cells []string) string { return t.line(joinAll(cells, t.widths)) }
	title := t.arrows(m.side[m.tab], join(m.header(m.tab)))
	before := blank
	if t.from >= 0 && t.fixed == 0 {
		before = blank[1:] + "‹"
	}
	lines = append(lines, heading.Render(m.fit(before+title, width)))

	for pos := m.offset[m.tab]; pos < len(rows) && len(lines) <= height; pos++ {
		row, cells := rows[pos], all[rows[pos]]
		current, mark, look := marker, "", dim
		if m.tab == tabHosts {
			mark, look = m.reachMark(m.hostTargets(row)[0])
			current = strings.TrimSpace(marker) + mark
		}
		tinted, cursor, tip := rowLook{}, selected, accent
		if m.tab == tabImport {
			if tinted = m.importLook(m.imports.rows[row]); tinted.cursor != nil {
				cursor = selected.Background(tinted.cursor)
				tip = accent.Foreground(tinted.cursor)
			}
		}
		switch {
		case pos == m.cursor[m.tab] && style == theme.P10k && nerdFont:
			lines = append(lines, cursor.Render(m.fit(current+join(cells), width-1))+tip.Render(arrowRight))
		case pos == m.cursor[m.tab]:
			lines = append(lines, cursor.Render(m.fit(current+join(cells), width)))
		case m.tab == tabHosts && m.survey.Settings[row].Err != nil,
			m.tab == tabCheck && m.survey.Problems[row].Severity == sshconfig.Error:
			lines = append(lines, bad.Render(m.fit(blank+join(cells), width)))
		case tinted.quiet:
			lines = append(lines, dim.Background(tinted.back).Render(m.fit(blank+join(cells), width)))
		default:
			var text strings.Builder
			if m.tab == tabHosts {
				text.WriteString(" " + look.Render(mark))
			} else {
				text.WriteString(noMarker)
			}
			tint := func(s lipgloss.Style) lipgloss.Style {
				if tinted.back != nil {
					return s.Background(tinted.back)
				}
				return s
			}
			var columns strings.Builder
			for i, c := range cells {
				if t.widths[i] > 0 {
					columns.WriteString(tint(m.cellStyle(row, i)).Render(m.fit(c, t.widths[i]) + strings.Repeat(" ", columnGap)))
				}
			}
			if tinted.back != nil {
				rest := t.line(columns.String())
				lines = append(lines, tint(base).Render(noMarker)+rest+tint(base).Render(strings.Repeat(" ", max(0, width-len(noMarker)-ansi.StringWidth(rest)))))
				continue
			}
			lines = append(lines, pad(text.String()+t.line(columns.String()), width))
		}
	}
	if len(rows) == 0 {
		text := i18n.T("Nothing found.")
		switch {
		case m.survey == nil:
			text = i18n.T("reading settings …")
		case m.tab == tabImport && m.imports.scanning:
			text = i18n.T("looking for hosts …")
		case m.tab == tabImport && m.query == "" && m.targetList() >= 0:
			text = i18n.Tf("The team list %s has all hosts that ssc knows.", m.target())
		case m.tab == tabImport && m.query == "":
			text = i18n.T("Nothing new found. i reads an Ansible inventory.")
		case m.tab == tabCheck && m.query == "":
			text = i18n.T("No problems found.")
		case m.tab == tabTeam && m.query == "":
			text = m.emptyTeamText()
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
	if m.layout().framed {
		return frame(lines, width)
	}
	return lines
}

// cellStyle gives the columns their colours, so that the eye finds them.
func (m *model) cellStyle(row, column int) lipgloss.Style {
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
	if m.tab == tabImport && column == 2 {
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

// detail returns the lines about the selected row.
func (m *model) detail() []string {
	var lines []string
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
		lines = append(lines, strong.Render(sshconfig.Clean(h.Name)))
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
		}
		if list := m.tagsOf(i); len(list) > 0 {
			title(iconTag, i18n.T("Tags"))
			parts := make([]string, len(list))
			for i, t := range list {
				parts[i] = renderTag(t)
			}
			lines = append(lines, flow(parts, detailInner)...)
		}
		if _, lost := team.JoinTags(m.teamTags(i), m.ownTags(i)); len(lost) > 0 {
			lines = append(lines, bad.Render(sshconfig.Clean(i18n.Tf("A team list overrides your tag: %s", strings.Join(lost, ", ")))))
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
			lines = append(lines, dim.Render(sshconfig.Clean(o.Key))+" "+base.Render(sshconfig.Clean(o.Block.Title())))
		}
		title(iconApp, i18n.T("Without ssc"))
		lines = append(lines, accent.Render("ssh "+sshconfig.Clean(h.Name)))
	case m.tab == tabBastions:
		b := m.survey.Bastions[i]
		lines = append(lines, strong.Render(sshconfig.Clean(b.Name)), m.renderState(m.open.bastions[b.Dest], m.bastionState(b)))
		title(iconPath, i18n.T("Connection"))
		field(i18n.T("Address"), b.Settings.HostName, base)
		field(i18n.T("User"), b.Settings.User, base)
		field(i18n.T("Port"), b.Settings.Port, base)
		title(iconHost, i18n.T("Hosts through it"))
		for j, s := range m.survey.Settings {
			if strings.EqualFold(sshconfig.FirstHop(s.ProxyJump), b.Dest) {
				lines = append(lines, base.Render(sshconfig.Clean(m.survey.Hosts[j].Name)))
			}
		}
		if !m.control.CanShare(b.Settings) {
			lines = append(lines, "", bad.Render(m.whyNotShared()))
		}
	case m.tab == tabTunnels:
		at := m.tunnels()[i]
		h, s := m.survey.Hosts[at], m.survey.Settings[at]
		lines = append(lines, strong.Render(sshconfig.Clean(h.Name)), m.renderState(m.open.tunnels[h.Name], m.tunnelState(h.Name)))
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
		title(iconApp, i18n.T("Without ssc"))
		lines = append(lines, accent.Render("ssh -N "+sshconfig.Clean(h.Name)))
	case m.tab == tabImport:
		r := m.imports.rows[i]
		lines = append(lines, strong.Render(sshconfig.Clean(r.Address)), m.renderState(r.picked, map[bool]string{true: i18n.T("selected"), false: i18n.T("not selected")}[r.picked]))
		title(iconPath, i18n.T("Connection"))
		field(i18n.T("Path"), jumpLabel(r.settings), jump)
		field(i18n.T("User"), r.settings.User, base)
		field(i18n.T("Port"), r.settings.Port, base)
		if text, why, look := m.reachText(r.target()); text != "" {
			field(i18n.T("Reachable"), text, look)
			if why != "" {
				lines = append(lines, dim.Render(sshconfig.Clean(why)))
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
		lines = append(lines, strong.Render(sshconfig.Clean(connectionName(c))), m.renderState(c.State == control.Open, connectionState(c)))
		m.sharedDetail(c, title, field, func(s string) { lines = append(lines, s) })
	case m.tab == tabTeam:
		r := m.teamRow(i)
		c := r.cells()
		names := []string{"", "", i18n.T("Address"), i18n.T("Jump host"), i18n.T("Tags"), i18n.T("User"), i18n.T("Port"), i18n.T("Aliases")}
		if r.jump != nil {
			names[7] = i18n.T("Domains")
		}
		lines = append(lines, strong.Render(sshconfig.Clean(c[0])), dim.Render(c[1]), "")
		for at := 2; at < len(c); at++ {
			field(names[at], c[at], r.style(at))
		}
		m.draftDetail(title, func(s string) { lines = append(lines, s) })
	case m.tab == tabPatterns:
		b := m.survey.Patterns[i]
		lines = append(lines, strong.Render(sshconfig.Clean(b.Title())), "")
		for _, o := range b.Options {
			lines = append(lines, dim.Render(sshconfig.Clean(o.Key))+" "+base.Render(sshconfig.Clean(o.Value)))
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
		p := m.survey.Problems[i]
		lines = append(lines, bad.Render(p.Severity.Label()), base.Render(sshconfig.Clean(oneLine(p.Message()))))
		if advice := p.Advice(); len(advice) > 0 {
			title(iconCheck, i18n.T("Suggestion"))
			for _, a := range advice {
				lines = append(lines, good.Render(sshconfig.Clean(a)))
			}
		}
		title(iconFile, i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(p.Where())))
	}
	return strings.Split(lipgloss.Wrap(strings.Join(lines, "\n"), detailInner, "/"), "\n")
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
	if height := m.rowsHeight() + 1; !ok || m.width < detailFrom || len(m.detail()) > height-2 {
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
		s.pieces = append(s.pieces, piece{text: "  " + text + "  ", style: look, key: key})
	}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	switch m.tab {
	case tabHosts:
		add(enter, i18n.T("Connect"))
	case tabBastions:
		add(enter, map[bool]string{false: i18n.T("Connect"), true: i18n.T("Disconnect")}[m.isOpen(i)])
	case tabTunnels:
		add(enter, map[bool]string{false: i18n.T("Start"), true: i18n.T("Stop")}[m.isOpen(i)])
	case tabImport:
		if m.target() == "" {
			add(enter, i18n.Tf("Create %d", len(m.picked())))
		} else {
			add(enter, i18n.Tf("Write %d", len(m.picked())))
		}
		add(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, i18n.T("Select"))
		return s
	case tabShared:
		if m.open.shared[i].State == control.Dead {
			add(enter, i18n.T("Remove"))
		} else {
			add(enter, i18n.T("End"))
			add(char('d'), i18n.T("Disconnect"))
		}
		return s
	case tabTeam:
		add(enter, i18n.T("Edit"))
		add(char('d'), i18n.T("Delete"))
		return s
	case tabCheck:
		if fixable(m.survey.Problems[i]) {
			add(enter, i18n.T("Fix"))
		}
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
		lines[height-1] = renderPieces(b.pieces, detailInner)
	}
	framed := m.layout().framed
	for i := range lines {
		if framed {
			lines[i] = " " + pad(lines[i], detailInner) + " "
		} else {
			lines[i] = line.Render(" │ ") + lines[i]
		}
	}
	if !framed {
		return lines
	}
	lines = frame(lines, detailInner+2)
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

// renderTag shows a scoped tag as two parts.
func renderTag(text string) string {
	t, look := tags.Parse(text), tagStyle(tags.Parse(text))
	value, group := sshconfig.Clean(t.Value), sshconfig.Clean(t.Group)
	switch {
	case t.Scoped && nerdFont:
		colour := look.GetForeground()
		return look.Render(roundLeft) + base.Foreground(background).Background(colour).Render(group+" ") +
			look.Background(raised).Render(" "+value) + base.Foreground(raised).Render(roundRight)
	case t.Scoped:
		return base.Foreground(background).Background(look.GetForeground()).Render(" "+group+" ") + look.Background(raised).Render(" "+value+" ")
	case t.Group != "":
		value = group + ":" + value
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

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func baseName(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}
