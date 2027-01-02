package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// menu is a window above the current view. A list of choices opens at the bottom left
// and always has the same size there. What asks a question or only informs is a dialog
// in the middle, as large as its text.
type menu struct {
	title  string
	aside  []string // at the right end of the title, the first one that fits
	items  []menuItem
	cursor int
	side   int  // cells to the right, for lines wider than the window
	scroll int  // lines below the last choice, such as a long preview
	stay   bool // keep the menu open after a choice
	reopen func() *menu
	resize func() *menu   // rebuilds the menu when the window size changes
	cancel func() tea.Cmd // instead of only closing it
	leave  func() tea.Cmd // what the key that has opened it does, instead of closing it
	back   *menu          // where it was opened, Esc leads there
	open   func() tea.Cmd // it stands for a form, which Esc opens again
	redone bool           // the same question after a change, even if its title is another one
	passes bool           // it only presses keys for the user and is no step of its own
	keys   []menuKey      // more actions for the current item
	at     *[2]int        // column and line of the mouse, nil for the usual place
	dialog bool           // a question, in the middle
	info   bool           // only to read, there is nothing to choose, also in the middle
	wizard bool           // one of several steps, in the middle and as large as a form
	enter  string         // what Enter does, "select" by default
	esc    string         // what Esc does, if it does not go back
	next   func() tea.Cmd // Enter goes on with everything that Space has selected
	same   rune           // one of keys if Enter does the same
	other  func(key string) (cmd tea.Cmd, known bool)
	typing bool                      // letters are text for a search
	move   func(delta int)           // instead of moving the cursor by rows
	click  func(item, x int) tea.Cmd // instead of choosing the item, for more than one in a row
	size   [2]int                    // width and lines below the title, if they are not up to the items
}

// codePieces are the command behind the label.
func (it menuItem) codePieces() []draw.Piece {
	if it.code == "" {
		return nil
	}
	return append([]draw.Piece{{Text: "  "}}, commandPieces(it.code)...)
}

// noEnter leaves Enter out of the hints, because it does nothing useful.
const noEnter = "-"

// menuKey is a letter that does something with the item under the cursor.
type menuKey struct {
	key  rune
	text string
	run  func(item int)
	// start is run for what goes on in the background or in the terminal.
	start func(item int) tea.Cmd
	can   func(item int) bool // nil if it works for every item
}

func (k menuKey) works(item int) bool { return k.can == nil || k.can(item) }

type menuItem struct {
	code    string // a command of a shell behind the label, in its colours
	label   string
	key     string       // runs the item at once, and stands in front of it
	enter   string       // what Enter does here, if it differs from the menu
	heading bool         // not selectable, with a key only to read
	cancel  bool         // the same as Esc
	toggle  bool         // on or off, Space changes it
	choice  bool         // it has a mark, see choice and toggle
	picked  bool         // selected
	pieces  []draw.Piece // instead of the label, with a look of their own
	run     func() tea.Cmd
}

// cap is the name of the key as it stands on the keyboard.
func (it menuItem) cap() string {
	if it.key == "space" {
		return i18n.T("Space")
	}
	return it.key
}

// prompt asks for one line of text in the status line.
type prompt struct {
	*input
	enter   string // what Enter does, "save" by default
	err     string
	suggest []string
	picked  int  // position in matches, -1 for the text itself
	typed   bool // the text has changed
	submit  func(string) tea.Cmd
	advice  func(string) string // points out what is allowed, but maybe not meant
	back    *menu               // where it was opened, Esc leads there
}

// cancelItem is the first answer to every question. It changes nothing.
func cancelItem() menuItem { return menuItem{label: i18n.T("Cancel"), cancel: true} }

// choice is one of several items of which only one can be selected. It has a round mark,
// filled and in colour if it is selected.
func choice(picked bool, label string, run func() tea.Cmd) menuItem {
	return menuItem{label: radioMark(picked) + label, choice: true, picked: picked, run: run}
}

// toggle is an item that Space turns on and off, whatever the others are. It has a box
// like a row in a view.
func toggle(on bool, label string, run func() tea.Cmd) menuItem {
	return menuItem{label: pickMark(on) + label, choice: true, toggle: true, picked: on, run: run}
}

// mark is what stands in front of an item that can be selected.
func (it menuItem) mark() string {
	switch {
	case it.toggle:
		return pickMark(it.picked)
	case it.choice:
		return radioMark(it.picked)
	}
	return ""
}

func newPrompt(label, text string, suggest []string, submit func(string) tea.Cmd) *prompt {
	return &prompt{input: newInput(label, "", text), suggest: suggest, picked: -1, submit: submit}
}

// matches are the suggestions that contain the text, or all of them as long as
// nothing was typed.
func (p *prompt) matches() []string {
	if !p.typed {
		return p.suggest
	}
	var out []string
	for _, s := range p.suggest {
		if strings.Contains(strings.ToLower(s), strings.ToLower(strings.TrimSpace(p.value()))) {
			out = append(out, s)
		}
	}
	return out
}

func (p *prompt) step(delta int) { p.picked = max(-1, min(p.picked+delta, len(p.matches())-1)) }

// menu shows the suggestions. It is nil without any.
func (p *prompt) menu() *menu {
	if len(p.suggest) == 0 {
		return nil
	}
	list := p.matches()
	d := &menu{title: i18n.T("Suggestions"), cursor: p.picked}
	for _, s := range list {
		d.items = append(d.items, menuItem{label: s, run: func() tea.Cmd { return p.submit(s) }})
	}
	if len(list) == 0 {
		d.items = []menuItem{{label: i18n.T("no suggestion fits"), heading: true}}
	}
	return d
}

func (m *model) openMenu(d *menu) {
	m.menu = d
	if !d.info {
		d.step(0)
	}
}

// step moves the cursor and skips headings.
func (d *menu) step(delta int) {
	if d.move != nil {
		d.move(delta)
		return
	}
	next := d.cursor + delta
	if delta == 0 {
		delta = 1
	} else if delta < 0 && d.scroll > 0 {
		d.scroll--
		return
	}
	for next >= 0 && next < len(d.items) {
		if !d.items[next].heading {
			d.cursor = next
			return
		}
		next += delta
	}
	if delta > 0 && len(d.items) > 0 && d.items[len(d.items)-1].heading {
		d.scroll++ // menuBox limits it
	}
}

// menuPage is how many entries PgUp and PgDn skip in a menu.
const menuPage = 10

func (d *menu) steps(n int) {
	for range max(n, -n) {
		d.step(n / max(n, -n))
	}
}

func (m *model) menuKey(name string) tea.Cmd {
	if m.menu.other != nil {
		if cmd, known := m.menu.other(name); known {
			return cmd
		}
	}
	for _, k := range m.menu.keys {
		if name == string(k.key) && k.works(m.menu.cursor) {
			d := m.menu
			m.menu = nil
			if k.start != nil {
				cmd := k.start(d.cursor)
				m.leadsBack(d)
				return cmd
			}
			k.run(d.cursor)
			m.leadsBack(d)
			return nil
		}
	}
	for i, it := range m.menu.items {
		if it.key != "" && it.key == name {
			m.menu.cursor = i
			return m.choose()
		}
	}
	switch name {
	case "up", "k", "ctrl+p":
		m.menu.step(-1)
	case "down", "j", "ctrl+n":
		m.menu.step(1)
	case "shift+up":
		m.spanMenu(-1)
	case "shift+down":
		m.spanMenu(1)
	case "-":
		m.spanMenu(0)
	case "left", "h":
		m.sideways(-1)
	case "right", "l":
		m.sideways(1)
	case "pgup", "ctrl+u", "ctrl+b":
		m.menu.steps(-menuPage)
	case "pgdown", "ctrl+d", "ctrl+f":
		m.menu.steps(menuPage)
	case "home":
		m.menu.steps(-len(m.menu.items))
	case "end", "G":
		m.menu.steps(len(m.menu.items))
	case "esc", "q":
		return m.closeMenu()
	case "enter":
		if d := m.menu; d.next != nil {
			cmd := d.next()
			if m.menu != d {
				m.leadsBack(d)
			}
			return cmd
		}
		return m.choose()
	case "space":
		return m.choose()
	case m.opener:
		return m.closeWindow()
	}
	return nil
}

// closeWindow is for the key that has opened the window. Unlike Esc, it also closes the
// menus that have led to this one, unless one of them has more to do than to close.
func (m *model) closeWindow() tea.Cmd {
	if m.menu.leave != nil {
		return m.menu.leave()
	}
	if m.menu.wizard && m.menu.back != nil {
		return nil // somebody has entered something in the steps before
	}
	for d := m.menu; d != nil; d = d.back {
		if d.cancel != nil || d.open != nil {
			return m.closeMenu()
		}
	}
	m.menu = nil
	return nil
}

// closeMenu goes one step back.
func (m *model) closeMenu() tea.Cmd {
	d := m.menu
	if d.cancel != nil {
		m.menu = nil
		return d.cancel()
	}
	return m.goBack(d.back)
}

// goBack opens the menu again that led to a menu, a question or a form.
func (m *model) goBack(to *menu) tea.Cmd {
	if to != nil && to.open != nil {
		cmd := to.open()
		m.form.back = to.back
		return cmd
	}
	if m.menu = to; to != nil && to.reopen != nil {
		m.menu = to.again()
	}
	return nil
}

// again returns the menu with its current content.
func (d *menu) again() *menu {
	next := d.reopen()
	next.back, next.at = d.back, d.at
	next.cursor = min(d.cursor, len(next.items)-1)
	// Another item can have come above it, such as the one that clears the filter.
	keys, at := d.boxes()
	if i := slices.Index(at, d.cursor); i >= 0 {
		now, places := next.boxes()
		if to := slices.Index(now, keys[i]); to >= 0 {
			next.cursor = places[to]
		}
	}
	return next
}

// leadsBack remembers for what a choice has opened that Esc leads back to the menu.
func (m *model) leadsBack(from *menu) {
	if from == nil || from.passes {
		return
	}
	if m.asking != nil && m.asking.back == nil && m.menu == nil {
		m.asking.back = from
		return
	}
	switch {
	case m.menu != nil && m.menu != from:
		m.menu.back = from
		if m.menu.redone {
			m.menu.back = from.back
		}
		for d := from; d != nil; d = d.back {
			if d.title == m.menu.title { // the same one after a change
				m.menu.back = d.back
			}
		}
	case m.prompt != nil:
		m.prompt.back = from
	case m.form != nil:
		m.form.back = from
	}
}

func (m *model) choose() tea.Cmd {
	d := m.menu
	keys, at := d.boxes()
	cmd := m.runItem()
	if i := slices.Index(at, d.cursor); i >= 0 { // a selection of several can begin here
		m.span = span{place: d.title, anchor: keys[i], end: keys[i], on: !d.items[d.cursor].picked, before: map[string]bool{}}
	}
	return cmd
}

// runItem does what the item under the cursor is for.
func (m *model) runItem() tea.Cmd {
	d := m.menu
	if d.cursor < len(d.items) && d.items[d.cursor].cancel {
		return m.closeMenu()
	}
	if d.cursor >= len(d.items) || d.items[d.cursor].run == nil {
		m.menu = nil
		return nil
	}
	cmd := d.items[d.cursor].run()
	if !d.stay {
		if m.menu == d {
			m.menu = nil
		}
		m.leadsBack(d)
		return cmd
	}
	m.menu = d.again()
	return cmd
}

func (m *model) promptKey(msg tea.KeyPressMsg, name string) tea.Cmd {
	p := m.prompt
	switch name {
	case "esc":
		m.prompt = nil
		return m.goBack(p.back)
	case "up", "ctrl+p":
		p.step(-1)
	case "down", "ctrl+n":
		p.step(1)
	case "pgup":
		p.step(-menuPage)
	case "pgdown":
		p.step(menuPage)
	case "enter", "ctrl+s": // as in a form
		text := p.value()
		if p.picked >= 0 {
			text = p.matches()[p.picked]
		}
		cmd := p.submit(text)
		m.leadsBack(p.back)
		return cmd
	case "tab":
		if list := p.matches(); len(list) > 0 {
			p.input = newInput(p.label, "", list[max(0, p.picked)])
			p.err, p.picked, p.typed = "", -1, true
		}
	default:
		if p.key(msg, name) {
			p.err, p.picked, p.typed = "", -1, true
		}
	}
	return nil
}

// editText applies a key at the end of a text.
func editText(text string, msg tea.KeyPressMsg, name string) string {
	in := newInput("", "", text)
	in.key(msg, name)
	return in.value()
}

// menuBox says where a menu is and what it shows.
type menuBox struct {
	x, y, width int
	rows, first int
	caps        int            // width of the keys in front of the items
	note        int            // 1 with a line that says how much is left
	foot        [][]draw.Piece // keys, if the last line has no room for them
}

// The size of a menu at the bottom left, if the window has enough room for it, and the
// smallest width of a dialog.
const (
	menuWidth = 60
	menuRows  = 12
)

// menuRoom returns how many item rows fit inside d without scrolling, given the
// number of footer lines below the items.
func (m *model) menuRoom(d *menu, foot int) int {
	centered := d.dialog || d.info || d.wizard
	list := !centered && d.at == nil
	top := m.layout().head
	if centered {
		top = 0
	}
	room := m.height - top - 4 // the frame, the title and the last line
	if list {
		// The line for the filter comes and goes, and must not change the size.
		room = min(m.height-7, max(menuRows, m.height/2-5)+1) // one for the note
	}
	return room - foot
}

// menuSpace returns the inner width of d and how many item rows fit without
// scrolling, using the same sizing logic as menuBox.
func (m *model) menuSpace(d *menu) (width, room int) {
	b := m.boxOf(d)
	return b.width, m.menuRoom(d, len(b.foot))
}

// boxOf returns the place that d has as soon as it is open.
func (m *model) boxOf(d *menu) menuBox {
	prev := m.menu
	m.menu = d
	b := m.menuBox(d)
	m.menu = prev
	return b
}

// box works out the place of a menu and how many items fit.
func (m *model) menuBox(d *menu) menuBox {
	b := menuBox{width: ansi.StringWidth(d.title)}
	for _, it := range d.items {
		if it.key != "" {
			b.caps = max(b.caps, ansi.StringWidth(it.cap())+hintGap+2)
		}
	}
	for _, it := range d.items {
		b.width = max(b.width, ansi.StringWidth(it.label)+2+b.caps+draw.Width(it.codePieces()), draw.Width(it.pieces))
	}
	full := b.width
	centered := d.dialog || d.info || d.wizard
	list := !centered && d.at == nil
	most := max(1, m.width-6)
	switch {
	case list:
		b.width = menuWidth
	case centered:
		b.width = max(b.width, menuWidth)
	}
	if d.wizard {
		_, _, width, _ := m.formArea()
		if b.width, most = width, max(1, m.width-4); d.dialog {
			b.width = max(b.width, full)
		}
	}
	if d.size[0] > 0 {
		b.width = d.size[0]
	}
	b.foot = m.foot(min(max(b.width, 30), most))
	for _, l := range b.foot {
		if !list {
			b.width = max(b.width, draw.Width(l))
		}
	}
	b.width = max(1, min(b.width, most))
	d.side = max(0, min(d.side, full-b.width))
	top := m.layout().head
	if centered {
		top = 0
	}
	room := m.menuRoom(d, len(b.foot))
	b.rows = len(d.items)
	if b.rows > room || list {
		b.rows, b.note = room-1, 1
	}
	if lines := d.size[1] - len(b.foot); d.size[1] > 0 {
		if b.rows, b.note = lines, 0; len(d.items) > lines {
			b.rows, b.note = lines-1, 1
		}
	}
	_, formY, _, formHeight := m.formArea()
	if d.wizard {
		b.rows, b.note = formHeight-2-len(b.foot), 1
	}
	b.rows = max(1, b.rows)
	// Show the heading above the first item as well.
	if d.cursor >= b.rows {
		b.first = d.cursor - b.rows + 1
	}
	d.scroll = min(d.scroll, max(0, len(d.items)-b.rows-b.first))
	b.first += d.scroll
	height := b.rows + b.note + len(b.foot) + 4
	b.y = m.height - height // right above the last line, where the prompt is
	if centered {
		b.x, b.y = (m.width-b.width-4)/2, (m.height-1-height+1)/2
	}
	if d.wizard {
		b.y = formY - 1
	}
	if d.at != nil { // beside the mouse, but completely visible
		b.x = max(0, min(d.at[0], m.width-b.width-4))
		b.y = max(top, min(d.at[1], m.height-height))
	}
	return b
}

func (m *model) renderMenu(d *menu, screen string) string {
	b := m.menuBox(d)
	title := draw.Heading.Background(draw.Panel).Render(m.fit(d.title, b.width))
	for _, text := range d.aside {
		if room := b.width - ansi.StringWidth(text); room >= ansi.StringWidth(d.title)+hintGap {
			title = draw.Heading.Background(draw.Panel).Render(m.fit(d.title, room)) + draw.Dim.Background(draw.Panel).Render(text)
			break
		}
	}
	lines := []string{title}
	// line shows pieces with a common background, or the part that fits.
	line := func(pieces []draw.Piece, back lipgloss.Style, side int) string {
		var text strings.Builder
		for _, p := range pieces {
			if p.Style.GetBackground() == (lipgloss.NoColor{}) {
				p.Style = p.Style.Background(back.GetBackground())
			}
			text.WriteString(p.Style.Render(p.Text))
		}
		text.WriteString(back.Render(strings.Repeat(" ", max(0, side+b.width-draw.Width(pieces)))))
		if side == 0 {
			end := "…"
			if ansi.StringWidth(strings.TrimRight(ansi.Strip(text.String()), " ")) <= b.width {
				end = "" // only spaces are missing
			}
			return ansi.Truncate(text.String(), b.width, end)
		}
		return ansi.Cut(text.String(), side, side+b.width)
	}
	plain := draw.Base.Background(draw.Panel)
	for i := b.first; i < b.first+b.rows; i++ {
		if i >= len(d.items) {
			lines = append(lines, plain.Render(strings.Repeat(" ", b.width)))
			continue
		}
		it := d.items[i]
		label := sshconfig.Clean(it.label)
		switch {
		case it.pieces != nil:
			lines = append(lines, line(it.pieces, plain.Background(draw.Edge(it.pieces, draw.Panel)), d.side))
			continue
		case it.heading && it.key == "":
			lines = append(lines, draw.Dim.Background(draw.Panel).Render(m.window(label, d.side, b.width)))
			continue
		}
		look, mark, markLook := plain, noMarker, plain
		if it.picked {
			look = draw.Accent.Background(draw.Panel)
		}
		box, boxLook := it.mark(), pickLook(it.picked)
		if i == d.cursor {
			look, boxLook = draw.OnCursor(look.Bold(true)), draw.OnCursor(boxLook)
			mark, markLook = draw.Marker(), draw.OnCursor(draw.Accent)
		}
		if it.choice {
			lines = append(lines, line([]draw.Piece{
				{Text: mark, Style: markLook}, {Text: box, Style: boxLook}, {Text: strings.TrimPrefix(label, box), Style: look},
			}, look, d.side))
			continue
		}
		if it.key == "" {
			text := strings.Repeat(" ", b.caps) + label
			if d.side == 0 {
				text = ansi.Truncate(text, b.width-len(noMarker), "…")
			}
			pieces := []draw.Piece{{Text: mark, Style: markLook}, {Text: text, Style: look}}
			for _, p := range it.codePieces() {
				if i == d.cursor {
					p.Style = draw.OnCursor(p.Style)
				}
				pieces = append(pieces, p)
			}
			lines = append(lines, line(pieces, look, d.side))
			continue
		}
		chip := " " + it.cap() + " "
		lines = append(lines, line([]draw.Piece{
			{Text: mark, Style: markLook},
			{Text: chip, Style: keycap()},
			{Text: strings.Repeat(" ", b.caps-ansi.StringWidth(chip)) + label, Style: look},
		}, look, d.side))
	}
	if b.note > 0 {
		text := ""
		if more := len(d.items) - b.first - b.rows; more > 0 {
			text = "↓ " + i18n.Tf("%d more", more)
		}
		lines = append(lines, draw.Dim.Background(draw.Panel).Render(m.fit(text, b.width)))
	}
	for _, pieces := range b.foot {
		lines = append(lines, line(pieces, plain, 0))
	}
	return draw.Overlay(screen, lines, b.x, b.y, m.width, m.height)
}

// itemAt returns the item of an open menu at that place, or -1, and whether the
// place is inside of the menu.
func (m *model) itemAt(d *menu, x, y int) (item int, inside bool) {
	b := m.menuBox(d)
	if x < b.x || x >= b.x+b.width+4 || y < b.y || y >= b.y+b.rows+b.note+len(b.foot)+3 {
		return -1, false
	}
	item = y - b.y - 2 + b.first // border and title
	if y < b.y+2 || item >= b.first+b.rows || item >= len(d.items) || d.items[item].heading {
		return -1, true
	}
	return item, true
}

func (m *model) clickMenu(x, y int) tea.Cmd {
	if cmd, done := m.clickFoot(m.menu, x, y); done {
		return cmd
	}
	item, inside := m.itemAt(m.menu, x, y)
	switch {
	case !inside:
		return m.closeMenu()
	case m.menu.click != nil:
		b := m.menuBox(m.menu)
		return m.menu.click(y-b.y-2+b.first, x-b.x-2+m.menu.side)
	case item < 0:
		return nil
	}
	m.menu.cursor = item
	return m.choose()
}

// clickFoot presses the key in the foot of a menu.
func (m *model) clickFoot(d *menu, x, y int) (cmd tea.Cmd, done bool) {
	b := m.menuBox(d)
	for i, pieces := range b.foot {
		for _, z := range m.zonesOf(strip{x: b.x + 2, y: b.y + 2 + b.rows + b.note + i, pieces: pieces}) {
			if y == z.y && x >= z.from && x < z.to {
				return z.click(), true
			}
		}
	}
	return nil, false
}

// clickPrompt chooses a suggestion. A click elsewhere closes the prompt.
func (m *model) clickPrompt(x, y int) (cmd tea.Cmd, done bool) {
	p := m.prompt
	if d := p.menu(); d != nil {
		if cmd, done := m.clickFoot(d, x, y); done {
			return cmd, true
		}
		if item, inside := m.itemAt(d, x, y); inside {
			if item < 0 {
				return nil, true
			}
			cmd := d.items[item].run()
			m.leadsBack(p.back)
			return cmd, true
		}
	}
	m.prompt = nil
	return nil, false
}
