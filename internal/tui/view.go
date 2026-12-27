package tui

import (
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

// Screen layout, from the top: tabs, blank, search, filter, header, rows. The
// last two lines are the status and the key hints.
const (
	searchLine   = 2
	filterLine   = 3
	headerLine   = 4
	firstRow     = headerLine + 1
	footerLines  = 2
	minWidth     = 40
	minHeight    = firstRow + footerLines + 1
	detailWidth  = 44
	detailFrom   = 110 // show details beside the list from this width on
	columnGap    = 2
	maxCellWidth = 48

	// The marker shows the selected row in terminals without colours.
	marker   = "› "
	noMarker = "  "
)

// Colours of the One Dark Pro theme.
var (
	background = lipgloss.Color("#282c34")
	foreground = lipgloss.Color("#abb2bf")
	bright     = lipgloss.Color("#e6e6e6")
	muted      = lipgloss.Color("#8b929e")
	blue       = lipgloss.Color("#61afef")
	yellow     = lipgloss.Color("#e5c07b")
	green      = lipgloss.Color("#98c379")
	red        = lipgloss.Color("#e06c75")
	cyan       = lipgloss.Color("#56b6c2")

	tagColours = []color.Color{cyan, lipgloss.Color("#c678dd"), green, yellow, blue}

	base     = lipgloss.NewStyle().Foreground(foreground)
	strong   = base.Foreground(bright).Bold(true)
	dim      = base.Foreground(muted)
	heading  = base.Foreground(yellow)
	accent   = base.Foreground(blue)
	good     = base.Foreground(green)
	bad      = base.Foreground(red)
	jump     = base.Foreground(cyan)
	active   = accent.Bold(true).Underline(true)
	selected = lipgloss.NewStyle().Foreground(background).Background(blue)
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

func (m *model) render() string {
	if m.width == 0 {
		return ""
	}
	if m.width < minWidth || m.height < minHeight {
		return ansi.Truncate(i18n.T("The window is too small."), m.width, "")
	}
	lines := make([]string, 0, m.height)
	lines = append(lines, m.renderPieces(m.tabPieces()), "", m.renderPieces(m.searchPieces()), m.renderPieces(m.filterPieces()))
	body := ""
	switch {
	case m.form != nil:
		body = m.renderForm()
	default:
		body = m.renderList()
	}
	if m.form == nil && m.width >= detailFrom {
		body = lipgloss.JoinHorizontal(lipgloss.Top, body, m.renderDetail())
	}
	lines = append(lines, strings.Split(body, "\n")...)
	lines = append(lines, m.renderStatus(), m.renderPieces(m.hintPieces()))
	screen := strings.Join(lines, "\n")
	if m.menu != nil {
		return m.renderMenu(screen)
	}
	return screen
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
	style := good
	if m.statusBad {
		style = bad
	}
	return style.Render(m.fit(m.status, m.width))
}

func (m *model) tabPieces() []piece {
	count := func(n int) string { return " " + strconv.Itoa(n) }
	names := []string{i18n.T("Hosts"), i18n.T("Patterns"), i18n.T("Jump hosts"), i18n.T("Tunnels"), i18n.T("Check")}
	if m.survey != nil {
		names[tabHosts] += count(len(m.survey.Hosts))
		names[tabPatterns] += count(len(m.survey.Patterns))
		names[tabBastions] += count(len(m.survey.Bastions))
		names[tabTunnels] += count(len(m.tunnels()))
		names[tabCheck] += count(len(m.survey.Problems))
	}
	out := []piece{{text: " ssc ", style: selected.Bold(true)}}
	for i, name := range names {
		style := base
		switch {
		case tab(i) == m.tab:
			style = active
		case tab(i) == tabCheck && m.survey != nil && len(m.survey.Problems) > 0:
			style = bad
		}
		out = append(out, piece{text: "  "}, piece{
			text: string(tabKey(tab(i))) + " " + name, style: style, key: char(tabKey(tab(i))),
		})
	}
	return append(out, m.bastionPieces(piecesWidth(out))...)
}

// tabKey is the key of a view. The check stays on 0 when views are added.
func tabKey(t tab) rune {
	if t == tabCheck {
		return '0'
	}
	return rune("123456789"[t])
}

// bastionPieces shows the state of all jump hosts at the right edge, as long as
// there is room.
func (m *model) bastionPieces(used int) []piece {
	if m.survey == nil {
		return nil
	}
	var out []piece
	for _, b := range m.survey.Bastions {
		mark, style := "○ ", dim
		if m.open.bastions[b.Dest] {
			mark, style = "● ", good
		}
		out = append(out, piece{text: "  "}, piece{
			text: mark + sshconfig.Clean(b.Name), style: style,
			click: func() tea.Cmd { return m.toggleBastion(b) },
		})
	}
	room := m.width - used - piecesWidth(out)
	if len(out) == 0 || room < 0 {
		return nil
	}
	return append([]piece{{text: strings.Repeat(" ", room)}}, out...)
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
		{text: "f ", style: accent, key: char('f')},
		{text: sshconfig.Clean(m.filterText()), style: heading, key: char('f')},
		{text: "   F ", style: accent, key: char('F')},
		{text: i18n.T("clear filter"), style: dim, key: char('F')},
	}
}

func (m *model) searchPieces() []piece {
	text, style := i18n.T("Search: name, address, jump host, tag"), dim
	if m.searching || m.query != "" {
		text, style = m.query, strong
		if m.searching {
			text += "█"
		}
	}
	out := []piece{{text: "s ", style: accent, key: char('s')}, {text: text, style: style, key: char('s')}}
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
		add(true, enterKey, "Enter", i18n.T("select"))
		for _, k := range m.menu.keys {
			letter(true, k.key, k.text)
		}
		add(true, escKey, "Esc", i18n.T("close"))
	default:
		enter := map[tab]string{
			tabHosts: i18n.T("connect"), tabBastions: i18n.T("connect or disconnect"), tabTunnels: i18n.T("start or stop"),
		}[m.tab]
		if i, ok := m.selected(); ok && m.tab == tabCheck && fixable(m.survey.Problems[i]) {
			enter = i18n.T("fix")
		}
		idle, hosts := !m.searching, m.tab == tabHosts && !m.searching
		add(enter != "", enterKey, "Enter", enter)
		add(m.searching || m.query != "", escKey, "Esc", i18n.T("clear"))
		letter(idle, 's', i18n.T("search"))
		letter(hosts, 'f', i18n.T("filter"))
		letter(hosts, 'o', i18n.T("sort"))
		letter(idle && m.tab != tabCheck, 'n', i18n.T("new"))
		letter(idle && m.tab != tabCheck, 'e', i18n.T("edit"))
		letter(idle && m.tab != tabCheck, 'd', i18n.T("delete"))
		letter(hosts, 't', i18n.T("tags"))
		letter(hosts, 'b', i18n.T("jump host on or off"))
		letter(idle && m.tab == tabPatterns, 'c', i18n.T("correct"))
		add(true, tabKey, "Tab", i18n.T("view"))
		letter(idle, 'q', i18n.T("quit"))
		letter(hosts, 'w', i18n.T("tunnel"))
		letter(idle, 'r', i18n.T("reload"))
		letter(idle, 'l', i18n.T("language"))
	}
	var out []piece
	used := 0
	for _, h := range hints {
		// Leave out what does not fit, instead of showing half of it.
		if used += ansi.StringWidth(h.name + " " + h.text); used > m.width {
			break
		}
		used += 3
		out = append(out, piece{text: h.name, style: accent, key: h.key},
			piece{text: " " + h.text, style: base, key: h.key}, piece{text: "   "})
	}
	return out
}

func (m *model) renderPieces(pieces []piece) string {
	var b strings.Builder
	left := m.width
	for _, p := range pieces {
		text := ansi.Truncate(p.text, left, "")
		left -= ansi.StringWidth(text)
		b.WriteString(p.style.Render(text))
	}
	return b.String()
}

func (m *model) zones() []zone {
	if m.form != nil {
		return append(m.formZones(), m.pieceZones(map[int][]piece{m.height - 1: m.hintPieces()})...)
	}
	return append(m.headerZones(), m.pieceZones(map[int][]piece{
		0: m.tabPieces(), searchLine: m.searchPieces(), filterLine: m.filterPieces(), m.height - 1: m.hintPieces(),
	})...)
}

func (m *model) pieceZones(lines map[int][]piece) []zone {
	var out []zone
	for y, pieces := range lines {
		x := 0
		for _, p := range pieces {
			w := ansi.StringWidth(p.text)
			click := p.click
			if click == nil && p.key.Code != 0 {
				click = func() tea.Cmd { return m.key(p.key) }
			}
			if click != nil {
				out = append(out, zone{y: y, from: x, to: x + w, click: click})
			}
			x += w
		}
	}
	return out
}

// headerZones makes the column titles of the host list sort it.
func (m *model) headerZones() []zone {
	if m.tab != tabHosts || m.survey == nil {
		return nil
	}
	var out []zone
	x := len(noMarker)
	for i, w := range columnWidths(m.header(tabHosts), m.cells(tabHosts), m.listWidth()-len(noMarker)) {
		if w == 0 {
			continue
		}
		out = append(out, zone{y: headerLine, from: x, to: x + w, click: func() tea.Cmd { m.sortBy(i); return nil }})
		x += w + columnGap
	}
	return out
}

func (m *model) rowsHeight() int { return max(1, m.height-firstRow-footerLines) }

func (m *model) listWidth() int {
	if m.width >= detailFrom {
		return m.width - detailWidth
	}
	return m.width
}

func (m *model) header(t tab) []string {
	switch t {
	case tabPatterns:
		return []string{i18n.T("PATTERN"), i18n.T("SETTINGS"), i18n.T("SOURCE")}
	case tabBastions:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("ADDRESS"), i18n.T("USER"), i18n.T("HOSTS")}
	case tabTunnels:
		return []string{i18n.T("NAME"), i18n.T("STATE"), i18n.T("KIND"), i18n.T("PORT"), i18n.T("SERVICE"), i18n.T("JUMP HOST")}
	case tabCheck:
		return []string{i18n.T("PROBLEM"), i18n.T("WHERE")}
	}
	head := []string{i18n.T("NAME"), i18n.T("ADDRESS"), i18n.T("JUMP HOST"), i18n.T("TAGS"), i18n.T("USER"), i18n.T("SOURCE")}
	head[m.sortColumn()] += map[bool]string{false: " ▲", true: " ▼"}[m.descending]
	return head
}

// cells returns the text of all rows of a tab, before the search.
func (m *model) cells(t tab) [][]string {
	var out [][]string
	if m.survey == nil {
		return nil
	}
	switch t {
	case tabPatterns:
		for _, b := range m.survey.Patterns {
			title := strings.Join(b.Patterns, " ")
			if b.Match {
				title = b.Title()
			}
			out = append(out, []string{title, optionSummary(b), baseName(b.File)})
		}
	case tabBastions:
		for _, b := range m.survey.Bastions {
			out = append(out, []string{b.Name, m.bastionState(b), b.Settings.HostName, b.Settings.User, strconv.Itoa(b.Hosts)})
		}
	case tabTunnels:
		for _, i := range m.tunnels() {
			h, s := m.survey.Hosts[i], m.survey.Settings[i]
			out = append(out, []string{
				h.Name, m.tunnelState(h.Name), joinForwards(s.Forwards, forwardKind),
				joinForwards(s.Forwards, func(f sshconfig.Forward) string { return f.Listen }),
				joinForwards(s.Forwards, func(f sshconfig.Forward) string { return f.Target }), jumpLabel(s),
			})
		}
	case tabCheck:
		for _, p := range m.survey.Problems {
			out = append(out, []string{oneLine(p.Message()), baseName(p.File) + ":" + strconv.Itoa(max(1, p.Line))})
		}
	default:
		for i, h := range m.survey.Hosts {
			s := m.survey.Settings[i]
			out = append(out, []string{h.Name, s.HostName, jumpLabel(s), m.tagSummary(i), s.User, baseName(h.File)})
		}
	}
	for _, row := range out {
		for i := range row {
			row[i] = sshconfig.Clean(row[i])
		}
	}
	return out
}

func (m *model) renderList() string {
	width, height := m.listWidth(), m.rowsHeight()
	lines := make([]string, 0, height+1)
	all, rows := m.cells(m.tab), m.visible(m.tab)
	head := m.header(m.tab)
	widths := columnWidths(head, all, width-len(noMarker))
	lines = append(lines, heading.Render(m.fit(noMarker+joinCells(head, widths), width)))

	for pos := m.offset[m.tab]; pos < len(rows) && len(lines) <= height; pos++ {
		cells := all[rows[pos]]
		line := m.fit(noMarker+joinCells(cells, widths), width)
		switch {
		case pos == m.cursor[m.tab]:
			line = selected.Render(m.fit(marker+joinCells(cells, widths), width))
		case m.tab == tabHosts && m.survey.Settings[rows[pos]].Err != nil,
			m.tab == tabCheck && m.survey.Problems[rows[pos]].Severity == sshconfig.Error:
			line = bad.Render(line)
		case m.isOpen(rows[pos]):
			line = good.Render(line)
		default:
			line = base.Render(line)
		}
		lines = append(lines, line)
	}
	if len(rows) == 0 {
		text := i18n.T("Nothing found.")
		switch {
		case m.survey == nil:
			text = i18n.T("reading settings …")
		case m.tab == tabCheck && m.query == "":
			text = i18n.T("No problems found.")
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
	return strings.Join(lines, "\n")
}

func (m *model) renderDetail() string {
	var lines []string
	title := func(s string) { lines = append(lines, "", heading.Render(s)) }
	field := func(name, value string, style lipgloss.Style) {
		if value != "" {
			lines = append(lines, dim.Render(name+strings.Repeat(" ", max(1, 14-ansi.StringWidth(name))))+style.Render(sshconfig.Clean(value)))
		}
	}
	i, ok := m.selected()
	switch {
	case !ok:
	case m.tab == tabHosts:
		h, s := m.survey.Hosts[i], m.survey.Settings[i]
		lines = append(lines, strong.Render(sshconfig.Clean(h.Name)))
		if s.Err != nil {
			lines = append(lines, bad.Render(sshconfig.Clean(oneLine(s.Err.Error()))))
		}
		title(i18n.T("Connection"))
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
		if list := m.tagsOf(i); len(list) > 0 {
			title(i18n.T("Tags"))
			for _, t := range list {
				lines = append(lines, renderTag(t))
			}
		}
		if len(h.Aliases) > 0 {
			title(i18n.T("Also known as"))
			for _, a := range h.Aliases {
				lines = append(lines, base.Render(sshconfig.Clean(a)))
			}
		}
		title(i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(h.File)+":"+strconv.Itoa(h.Line)))
		title(i18n.T("Without ssc"))
		lines = append(lines, accent.Render("ssh "+sshconfig.Clean(h.Name)))
	case m.tab == tabBastions:
		b := m.survey.Bastions[i]
		lines = append(lines, strong.Render(sshconfig.Clean(b.Name)), base.Render(m.bastionState(b)))
		title(i18n.T("Connection"))
		field(i18n.T("Address"), b.Settings.HostName, base)
		field(i18n.T("User"), b.Settings.User, base)
		field(i18n.T("Port"), b.Settings.Port, base)
		title(i18n.T("Hosts through it"))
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
		lines = append(lines, strong.Render(sshconfig.Clean(h.Name)), base.Render(m.tunnelState(h.Name)))
		title(i18n.T("Forwards"))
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
		title(i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(h.File)+":"+strconv.Itoa(h.Line)))
		title(i18n.T("Without ssc"))
		lines = append(lines, accent.Render("ssh -N "+sshconfig.Clean(h.Name)))
	case m.tab == tabPatterns:
		b := m.survey.Patterns[i]
		lines = append(lines, strong.Render(sshconfig.Clean(b.Title())), "")
		for _, o := range b.Options {
			lines = append(lines, dim.Render(sshconfig.Clean(o.Key))+" "+base.Render(sshconfig.Clean(o.Value)))
		}
		title(i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(b.File)+":"+strconv.Itoa(b.Line)))
	default:
		p := m.survey.Problems[i]
		lines = append(lines, bad.Render(p.Severity.Label()), base.Render(sshconfig.Clean(oneLine(p.Message()))))
		if advice := p.Advice(); len(advice) > 0 {
			title(i18n.T("Suggestion"))
			for _, a := range advice {
				lines = append(lines, good.Render(sshconfig.Clean(a)))
			}
		}
		title(i18n.T("Defined in"))
		lines = append(lines, dim.Render(sshconfig.Clean(p.Where())))
	}
	const inner = detailWidth - 3
	wrapped := strings.Split(lipgloss.Wrap(strings.Join(lines, "\n"), inner, "/"), "\n")
	height := m.rowsHeight() + 1
	out := make([]string, height)
	for i := range out {
		out[i] = dim.Render(" │ ")
		if i < len(wrapped) {
			out[i] += wrapped[i]
		}
	}
	return strings.Join(out, "\n")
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

// renderTag shows a scoped tag as two parts and gives each group its colour.
func renderTag(text string) string {
	t := tags.Parse(text)
	value := sshconfig.Clean(t.Value)
	if t.Group == "" {
		return base.Render(value)
	}
	colour := tagColours[tags.Colour(t.Group, len(tagColours))]
	group := sshconfig.Clean(t.Group)
	if t.Scoped {
		return lipgloss.NewStyle().Foreground(background).Background(colour).Render(" "+group+" ") + base.Foreground(colour).Render(" "+value)
	}
	return base.Foreground(colour).Render(group + ":" + value)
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
