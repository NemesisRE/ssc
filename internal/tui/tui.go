// Package tui is ssc's interactive interface.
package tui

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

const doubleClick = 500 * time.Millisecond

type tab int

const (
	tabHosts tab = iota
	tabPatterns
	tabCheck
	tabCount
)

type model struct {
	ctx      context.Context
	path     string
	resolver sshconfig.Resolver

	survey  *sshconfig.Survey
	loadErr error

	width, height int
	tab           tab
	cursor        [tabCount]int // position within the filtered rows
	offset        [tabCount]int // first visible row
	query         string
	searching     bool
	status        string
	statusBad     bool

	lastClick    time.Time
	lastClickRow int
	now          func() time.Time
}

type (
	surveyMsg struct {
		survey *sshconfig.Survey
		err    error
		reload bool
	}
	sessionMsg struct {
		host string
		err  error
	}
)

// Run opens the interface and returns when the user leaves it.
func Run(ctx context.Context, path string, r sshconfig.Resolver) error {
	final, err := tea.NewProgram(newModel(ctx, path, r), tea.WithContext(ctx)).Run()
	if err != nil {
		return err
	}
	if m, ok := final.(*model); ok {
		return m.loadErr
	}
	return nil
}

func newModel(ctx context.Context, path string, r sshconfig.Resolver) *model {
	return &model{ctx: ctx, path: path, resolver: r, now: time.Now, lastClickRow: -1}
}

func (m *model) Init() tea.Cmd { return m.load(false) }

func (m *model) load(reload bool) tea.Cmd {
	return func() tea.Msg {
		s, err := sshconfig.Take(m.ctx, m.path, m.resolver)
		return surveyMsg{survey: s, err: err, reload: reload}
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clamp()
	case surveyMsg:
		return m, m.loaded(msg)
	case sessionMsg:
		if msg.err != nil {
			m.say(i18n.Tf("ssh to %s ended with an error: %v", msg.host, msg.err), true)
		} else {
			m.say(i18n.Tf("Connection to %s closed.", msg.host), false)
		}
	case tea.PasteMsg:
		if m.searching {
			m.setQuery(m.query + strings.TrimSpace(sshconfig.Clean(msg.Content)))
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			return m, m.click(msg.X, msg.Y)
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.move(-1)
		case tea.MouseWheelDown:
			m.move(1)
		}
	}
	return m, nil
}

func (m *model) loaded(msg surveyMsg) tea.Cmd {
	if msg.err != nil {
		if m.survey == nil {
			m.loadErr = msg.err
			return tea.Quit
		}
		m.say(msg.err.Error(), true)
		return nil
	}
	// Keep the selected host selected, even if the list has changed.
	selected, had := m.selectedHost()
	m.survey = msg.survey
	if had {
		for pos, i := range m.visible(tabHosts) {
			if m.survey.Hosts[i].Name == selected.Name {
				m.cursor[tabHosts] = pos
			}
		}
	}
	m.clamp()
	switch n := len(m.survey.Problems); {
	case n == 1:
		m.say(i18n.T("1 problem in your SSH config, details with 3"), true)
	case n > 1:
		m.say(i18n.Tf("%d problems in your SSH config, details with 3", n), true)
	case msg.reload:
		m.say(i18n.T("Config reloaded."), false)
	}
	return nil
}

func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	name := msg.String()
	switch name {
	case "ctrl+c":
		return tea.Quit
	case "up":
		m.move(-1)
	case "down":
		m.move(1)
	case "pgup":
		m.move(-m.rowsHeight())
	case "pgdown":
		m.move(m.rowsHeight())
	case "tab":
		m.show((m.tab + 1) % tabCount)
	case "shift+tab":
		m.show((m.tab + tabCount - 1) % tabCount)
	case "enter":
		return m.connect()
	case "esc":
		m.searching = false
		m.setQuery("")
	default:
		if m.searching {
			m.typeInSearch(msg, name)
			return nil
		}
		return m.command(name)
	}
	return nil
}

func (m *model) typeInSearch(msg tea.KeyPressMsg, name string) {
	switch name {
	case "backspace":
		if r := []rune(m.query); len(r) > 0 {
			m.setQuery(string(r[:len(r)-1]))
		}
	case "ctrl+u":
		m.setQuery("")
	default:
		if msg.Text != "" {
			m.setQuery(m.query + msg.Text)
		}
	}
}

// command runs a single-key command. Every action the mouse offers is here too.
func (m *model) command(name string) tea.Cmd {
	switch name {
	case "1", "2", "3":
		m.show(tab(name[0] - '1'))
	case "k":
		m.move(-1)
	case "j":
		m.move(1)
	case "home":
		m.move(-m.rowCount())
	case "end":
		m.move(m.rowCount())
	case "s", "/":
		m.searching = true
	case "r":
		return m.load(true)
	case "q":
		return tea.Quit
	}
	return nil
}

func (m *model) click(x, y int) tea.Cmd {
	for _, z := range m.zones() {
		if y == z.y && x >= z.from && x < z.to {
			return m.key(z.key)
		}
	}
	row := y - firstRow + m.offset[m.tab]
	if y < firstRow || y >= firstRow+m.rowsHeight() || x >= m.listWidth() || row >= m.rowCount() {
		return nil
	}
	again := row == m.lastClickRow && m.now().Sub(m.lastClick) < doubleClick
	m.cursor[m.tab] = row
	m.lastClickRow, m.lastClick = row, m.now()
	if again {
		m.lastClickRow = -1
		return m.connect()
	}
	return nil
}

func (m *model) show(t tab) {
	m.tab = t
	m.lastClickRow = -1
	m.clamp()
}

func (m *model) setQuery(q string) {
	if q != m.query {
		m.query = q
		m.cursor, m.offset = [tabCount]int{}, [tabCount]int{}
	}
}

func (m *model) say(text string, bad bool) { m.status, m.statusBad = text, bad }

func (m *model) move(delta int) {
	m.cursor[m.tab] += delta
	m.clamp()
}

// clamp keeps the cursor on a row and that row on the screen.
func (m *model) clamp() {
	c, o := &m.cursor[m.tab], &m.offset[m.tab]
	count, height := m.rowCount(), m.rowsHeight()
	*c = max(0, min(*c, count-1))
	*o = max(0, min(*o, count-height, *c))
	if *c >= *o+height {
		*o = *c - height + 1
	}
}

// visible returns the indexes of the rows that match the search.
func (m *model) visible(t tab) []int {
	var out []int
	if m.survey == nil {
		return nil
	}
	words := strings.Fields(strings.ToLower(m.query))
	for i, cells := range m.cells(t) {
		text := strings.ToLower(strings.Join(cells, "\n"))
		if t == tabHosts {
			text += "\n" + strings.ToLower(strings.Join(m.survey.Hosts[i].Aliases, "\n"))
		}
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			out = append(out, i)
		}
	}
	return out
}

func (m *model) rowCount() int { return len(m.visible(m.tab)) }

// selected returns the index of the selected row in the survey.
func (m *model) selected() (int, bool) {
	rows := m.visible(m.tab)
	if c := m.cursor[m.tab]; c < len(rows) {
		return rows[c], true
	}
	return 0, false
}

func (m *model) selectedHost() (sshconfig.Host, bool) {
	if m.survey == nil {
		return sshconfig.Host{}, false
	}
	rows := m.visible(tabHosts)
	if c := m.cursor[tabHosts]; c < len(rows) {
		return m.survey.Hosts[rows[c]], true
	}
	return sshconfig.Host{}, false
}

// connect hands the terminal to ssh until the session ends.
func (m *model) connect() tea.Cmd {
	h, ok := m.selectedHost()
	if m.tab != tabHosts || !ok {
		return nil
	}
	m.status = ""
	cmd := exec.CommandContext(m.ctx, m.resolver.Program(), m.resolver.Args(h.Name)...) //nolint:gosec // no shell, host follows "--"
	return tea.Exec(&session{cmd: cmd}, func(err error) tea.Msg {
		return sessionMsg{host: h.Name, err: err}
	})
}
