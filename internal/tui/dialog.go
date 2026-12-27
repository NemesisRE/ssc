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
	stay   bool // keep the menu open after a choice
	reopen func() *menu
	cancel func() tea.Cmd // instead of only closing it
	keys   []menuKey      // more actions for the current item
}

// menuKey is a letter that does something with the item under the cursor.
type menuKey struct {
	key  rune
	text string
	run  func(item int)
}

type menuItem struct {
	label   string
	heading bool // not selectable
	run     func() tea.Cmd
}

// prompt asks for one line of text in the status line.
type prompt struct {
	*input
	err      string
	complete func(string) string
	submit   func(string) tea.Cmd
}

func (m *model) openMenu(d *menu) {
	m.menu = d
	m.menu.step(0)
}

// step moves the cursor and skips headings.
func (d *menu) step(delta int) {
	next := d.cursor + delta
	if delta == 0 {
		delta = 1
	}
	for next >= 0 && next < len(d.items) {
		if !d.items[next].heading {
			d.cursor = next
			return
		}
		next += delta
	}
}

func (m *model) menuKey(name string) tea.Cmd {
	for _, k := range m.menu.keys {
		if name == string(k.key) {
			d := m.menu
			m.menu = nil
			k.run(d.cursor)
			return nil
		}
	}
	switch name {
	case "up", "k":
		m.menu.step(-1)
	case "down", "j":
		m.menu.step(1)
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
	case "enter":
		return p.submit(p.value())
	case "tab":
		if p.complete != nil {
			p.input = newInput(p.label, "", p.complete(p.value()))
		}
	default:
		if p.key(msg, name) {
			p.err = ""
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
func (m *model) menuBox() (x, y, width, rows, first int) {
	d := m.menu
	width = max(ansi.StringWidth(d.title), ansi.StringWidth(d.help))
	for _, it := range d.items {
		width = max(width, ansi.StringWidth(it.label)+2)
	}
	width = min(width, m.width-6)
	top := m.layout().head
	rows = min(len(d.items), m.height-top-6)
	rows = max(1, rows)
	first = max(0, d.cursor-rows+1)
	// Show the heading above the first item as well.
	if d.cursor < rows {
		first = 0
	}
	return 2, top, width, rows, first
}

func (m *model) renderMenu(screen string) string {
	d := m.menu
	x, y, width, rows, first := m.menuBox()
	lines := []string{heading.Background(panel).Render(m.fit(d.title, width))}
	for i := first; i < min(first+rows, len(d.items)); i++ {
		it := d.items[i]
		text := m.fit("  "+sshconfig.Clean(it.label), width)
		switch {
		case it.heading:
			text = dim.Background(panel).Render(m.fit(sshconfig.Clean(it.label), width))
		case i == d.cursor:
			text = selected.Render(m.fit(marker+sshconfig.Clean(it.label), width))
		default:
			text = base.Background(panel).Render(text)
		}
		lines = append(lines, text)
	}
	lines = append(lines, dim.Background(panel).Render(m.fit(d.help, width)))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent.GetForeground()).
		Background(panel).BorderBackground(panel).Padding(0, 1).Render(strings.Join(lines, "\n"))
	canvas := lipgloss.NewCanvas(m.width, m.height)
	canvas.Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(box).X(x).Y(y).Z(1),
	))
	return canvas.Render()
}

func (m *model) clickMenu(x, y int) tea.Cmd {
	left, top, width, rows, first := m.menuBox()
	row := y - top - 2 + first // border and title
	if x < left || x >= left+width+4 || y < top || y >= top+rows+4 {
		return m.closeMenu()
	}
	if y < top+2 || row >= first+rows || row >= len(m.menu.items) || m.menu.items[row].heading {
		return nil
	}
	m.menu.cursor = row
	return m.choose()
}

func menuHelp() string { return i18n.T("↑ ↓ select, Enter runs, Esc closes") }
