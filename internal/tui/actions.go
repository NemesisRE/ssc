package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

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
	enter := map[tab]string{
		tabHosts: i18n.T("connect"), tabBastions: i18n.T("connect or disconnect"), tabTunnels: i18n.T("start or stop"),
		tabImport: i18n.T("create selected"), tabShared: i18n.T("end the connection"),
	}[m.tab]
	if t := m.target(); m.tab == tabImport && t == fileTarget {
		enter = i18n.T("write selected to a file")
	} else if m.tab == tabImport && t != "" {
		enter = i18n.Tf("write selected to %s", t)
	}
	if selected && m.tab == tabCheck && fixable(m.survey.Problems[i]) {
		enter = i18n.T("fix")
	}
	if enter != "" {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeyEnter}, name: "Enter", text: enter, row: selected})
	}
	letter(hosts, 'f', false, i18n.T("filter"))
	letter(hosts, 'o', false, i18n.T("sort"))
	letter(m.editable(), 'n', false, i18n.T("new"))
	letter(m.editable(), 'e', true, i18n.T("edit"))
	letter(m.editable(), 'd', true, i18n.T("delete"))
	letter(m.tab == tabShared, 'd', true, i18n.T("disconnect"))
	if m.tab == tabImport && selected {
		out = append(out, action{key: tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, name: i18n.T("Space"), text: i18n.T("select"), row: true})
	}
	letter(m.tab == tabImport, 'l', false, i18n.T("choose the target"))
	letter(m.tab == tabImport, 'a', false, i18n.T("all or none"))
	letter(m.tab == tabImport, 'i', false, i18n.T("Ansible inventory"))
	letter(hosts, 't', true, i18n.T("tags"))
	letter(hosts, 'p', true, i18n.T("reachable?"))
	letter(m.tab == tabPatterns, 'c', true, i18n.T("correct"))
	letter(true, ':', false, i18n.T("commands"))
	letter(hosts, 'b', true, i18n.T("jump host on or off"))
	letter(hosts, 'w', true, i18n.T("tunnel"))
	letter(hosts && len(m.team.lists) > 0, 'l', true, i18n.T("write to a team list"))
	letter(true, 'q', false, i18n.T("quit"))
	letter(true, 'r', false, i18n.T("reload"))
	quiet(hosts, 'P', i18n.T("check all hosts in the list"))
	quiet(hosts && len(m.filter) > 0, 'F', i18n.T("clear filter"))
	quiet(true, 's', i18n.T("search"))
	quiet(true, 'C', i18n.T("check the setup of the SSH config"))
	quiet(true, 'g', i18n.T("team lists"))
	quiet(true, ',', i18n.T("settings"))
	for t, title := range m.tabTitles() {
		quiet(tab(t) != m.tab, tabKey(tab(t)), i18n.Tf("view: %s", title.name))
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
	d := &menu{title: m.cells(m.tab)[i][0], help: menuHelp()}
	width := 0
	for _, a := range list {
		width = max(width, ansi.StringWidth(a.name))
	}
	for _, a := range list {
		d.items = append(d.items, menuItem{
			label: a.name + strings.Repeat(" ", width-ansi.StringWidth(a.name)+2) + a.text,
			key:   a.name,
			run:   func() tea.Cmd { return m.act(a) },
		})
	}
	return d
}

// act runs an action as if its key had been pressed in the view.
func (m *model) act(a action) tea.Cmd {
	m.menu, m.prompt = nil, nil
	return m.key(a.key)
}

// askCommand lists all commands by name. Typing narrows the list.
func (m *model) askCommand() {
	run := map[string]action{}
	var names []string
	for _, a := range m.actions() {
		if a.name != ":" {
			name := a.text + " (" + a.name + ")"
			run[name] = a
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
	m.prompt.title, m.prompt.enter = i18n.T("Commands"), i18n.T("run")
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
