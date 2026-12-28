package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// menu is a list of choices above the current view.
type menu struct {
	title  string
	help   string
	items  []menuItem
	cursor int
	side   int  // cells to the right, for lines wider than the window
	scroll int  // lines below the last choice, such as a long preview
	stay   bool // keep the menu open after a choice
	reopen func() *menu
	cancel func() tea.Cmd // instead of only closing it
	keys   []menuKey      // more actions for the current item
	at     *[2]int        // column and line of the mouse, nil for the usual place
	info   bool           // only to read, there is nothing to choose
	other  func(key string) (cmd tea.Cmd, known bool)
}

// menuKey is a letter that does something with the item under the cursor.
type menuKey struct {
	key  rune
	text string
	run  func(item int)
	// start is run for what goes on in the background or in the terminal.
	start func(item int) tea.Cmd
}

type menuItem struct {
	label   string
	key     string  // runs the item at once
	heading bool    // not selectable
	pieces  []piece // instead of the label, with a look of their own
	run     func() tea.Cmd
}

// prompt asks for one line of text in the status line.
type prompt struct {
	*input
	title   string // of the suggestions
	enter   string // what Enter does, "save" by default
	err     string
	suggest []string
	picked  int  // position in matches, -1 for the text itself
	typed   bool // the text has changed
	submit  func(string) tea.Cmd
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
	list := p.matches()
	if len(list) == 0 {
		return nil
	}
	title := p.title
	if title == "" {
		title = i18n.T("Suggestions")
	}
	d := &menu{title: title, help: i18n.T("↑ ↓ select, Tab takes it over, or just type"), cursor: p.picked}
	for _, s := range list {
		d.items = append(d.items, menuItem{label: s, run: func() tea.Cmd { return p.submit(s) }})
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
		if name == string(k.key) {
			d := m.menu
			m.menu = nil
			if k.start != nil {
				return k.start(d.cursor)
			}
			k.run(d.cursor)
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
	case "enter", "space":
		return m.choose()
	}
	return nil
}

func (m *model) closeMenu() tea.Cmd {
	cancel := m.menu.cancel
	if m.menu = nil; cancel != nil {
		return cancel()
	}
	return nil
}

func (m *model) choose() tea.Cmd {
	d := m.menu
	if d.cursor >= len(d.items) || d.items[d.cursor].run == nil {
		m.menu = nil
		return nil
	}
	cmd := d.items[d.cursor].run()
	if !d.stay {
		if m.menu == d {
			m.menu = nil
		}
		return cmd
	}
	cursor := d.cursor
	m.menu = d.reopen()
	m.menu.cursor = min(cursor, len(m.menu.items)-1)
	return cmd
}

func (m *model) promptKey(msg tea.KeyPressMsg, name string) tea.Cmd {
	p := m.prompt
	switch name {
	case "esc":
		m.prompt = nil
	case "up", "ctrl+p":
		p.step(-1)
	case "down", "ctrl+n":
		p.step(1)
	case "enter":
		if p.picked >= 0 {
			return p.submit(p.matches()[p.picked])
		}
		return p.submit(p.value())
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

// menuBox returns the menu's position and how many items fit.
func (m *model) menuBox(d *menu) (x, y, width, rows, first int) {
	width = max(ansi.StringWidth(d.title), ansi.StringWidth(d.help))
	if len(d.items) > m.height-m.layout().head-5 {
		width += 14 // for the note that there is more
	}
	for _, it := range d.items {
		width = max(width, ansi.StringWidth(it.label)+2, piecesWidth(it.pieces))
	}
	full := width
	width = max(1, min(width, m.width-6))
	d.side = max(0, min(d.side, full-width))
	top := m.layout().head
	rows = min(len(d.items), m.height-top-5)
	rows = max(1, rows)
	first = max(0, d.cursor-rows+1)
	// Show the heading above the first item as well.
	if d.cursor < rows {
		first = 0
	}
	d.scroll = min(d.scroll, max(0, len(d.items)-rows-first))
	first += d.scroll
	x, y = 0, m.height-rows-5 // right above the last line, where the prompt is
	if d.at != nil {          // beside the mouse, but completely visible
		x = max(0, min(d.at[0], m.width-width-4))
		y = max(top, min(d.at[1], m.height-rows-5))
	}
	return x, y, width, rows, first
}

func (m *model) renderMenu(d *menu, screen string) string {
	x, y, width, rows, first := m.menuBox(d)
	lines := []string{heading.Background(panel).Render(m.fit(d.title, width))}
	for i := first; i < min(first+rows, len(d.items)); i++ {
		it := d.items[i]
		text := m.window("  "+sshconfig.Clean(it.label), d.side, width)
		switch {
		case it.pieces != nil:
			var b strings.Builder
			for _, p := range it.pieces {
				b.WriteString(p.style.Background(panel).Render(p.text))
			}
			b.WriteString(base.Background(panel).Render(strings.Repeat(" ", max(0, d.side+width-piecesWidth(it.pieces)))))
			if text = ansi.Cut(b.String(), d.side, d.side+width); d.side == 0 {
				text = ansi.Truncate(b.String(), width, "…")
			}
		case it.heading:
			text = dim.Background(panel).Render(m.window(sshconfig.Clean(it.label), d.side, width))
		case i == d.cursor:
			text = selected.Render(m.window(marker+sshconfig.Clean(it.label), d.side, width))
		default:
			text = base.Background(panel).Render(text)
		}
		lines = append(lines, text)
	}
	help := d.help
	if first+rows < len(d.items) {
		help = "↓ " + i18n.Tf("%d more", len(d.items)-first-rows) + " · " + help
	}
	lines = append(lines, dim.Background(panel).Render(m.window(help, d.side, width)))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent.GetForeground()).
		Background(panel).BorderBackground(panel).Padding(0, 1).Render(strings.Join(lines, "\n"))
	canvas := lipgloss.NewCanvas(m.width, m.height)
	canvas.Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(box).X(x).Y(y).Z(1),
	))
	return canvas.Render()
}

// itemAt returns the item of an open menu at that place, or -1, and whether the
// place is inside of the menu.
func (m *model) itemAt(d *menu, x, y int) (item int, inside bool) {
	left, top, width, rows, first := m.menuBox(d)
	if x < left || x >= left+width+4 || y < top || y >= top+rows+4 {
		return -1, false
	}
	item = y - top - 2 + first // border and title
	if y < top+2 || item >= first+rows || item >= len(d.items) || d.items[item].heading {
		return -1, true
	}
	return item, true
}

func (m *model) clickMenu(x, y int) tea.Cmd {
	item, inside := m.itemAt(m.menu, x, y)
	switch {
	case !inside:
		return m.closeMenu()
	case item < 0:
		return nil
	}
	m.menu.cursor = item
	return m.choose()
}

// clickPrompt chooses a suggestion. A click elsewhere closes the prompt.
func (m *model) clickPrompt(x, y int) (cmd tea.Cmd, done bool) {
	if d := m.prompt.menu(); d != nil {
		if item, inside := m.itemAt(d, x, y); inside {
			if item < 0 {
				return nil, true
			}
			return d.items[item].run(), true
		}
	}
	m.prompt = nil
	return nil, false
}

func menuHelp() string { return i18n.T("↑ ↓ select, Enter runs, Esc closes") }
