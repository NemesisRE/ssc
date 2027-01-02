package tui

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/terminal"
)

// Commands start programs on this computer with the values of a host, such as an editor that
// works on files over ssh.

// commandMsg tells that such a program has ended.
type commandMsg struct {
	name, host string
	err        error
}

// commandValues are what the placeholders of a command stand for.
func commandValues(h sshconfig.Host, s sshconfig.Settings) map[string]string {
	out := map[string]string{"name": h.Name, "address": s.HostName, "user": s.User, "port": s.Port}
	if s.ProxyJump != noJump {
		out["jump"] = s.ProxyJump
	}
	return out
}

// askCommand lists the commands for the selected host. They show what will run.
func (m *model) askCommand() {
	row, ok := m.selected()
	if !ok {
		return
	}
	if len(m.marks[tabHosts]) > 0 {
		m.say(i18n.T("A program starts for one host. Esc takes the selection back."), true)
		return
	}
	h, s := m.survey.Hosts[row], m.survey.Settings[row]
	list := m.own.Commands
	d := &menu{title: i18n.Tf("Start for %s on this computer", h.Name)}
	create := func(int) tea.Cmd { return m.commandForm(row, nil) }
	d.keys = []menuKey{{key: 'n', text: i18n.T("new command"), start: create}}
	if len(list) == 0 {
		d.items, d.same = []menuItem{{label: i18n.T("No command yet"), run: func() tea.Cmd { return create(0) }}}, 'n'
		m.openMenu(d)
		return
	}
	d.keys = append(d.keys,
		menuKey{key: 'e', text: i18n.T("edit"), start: func(i int) tea.Cmd { return m.commandForm(row, &list[i]) }},
		menuKey{key: 'D', text: i18n.T("delete"), run: func(i int) { m.askDeleteCommand(list[i], i) }})
	for _, c := range list {
		words, err := c.Fill(commandValues(h, s))
		code := c.Run
		if err == nil {
			code = shellLine(words)
		}
		d.items = append(d.items, menuItem{label: c.Name, code: sshconfig.Clean(code), run: func() tea.Cmd {
			if err == nil {
				err = s.Err
			}
			if err != nil {
				m.say(oneLine(err.Error()), true)
				return nil
			}
			return m.startCommand(c, h.Name, words)
		}})
	}
	m.openMenu(d)
}

// askDeleteCommand asks as for a snippet. at is its place in the menu.
func (m *model) askDeleteCommand(c config.Command, at int) {
	yes := i18n.T("Delete")
	m.openMenu(&menu{title: i18n.Tf("Really delete %s?", c.Name), dialog: true, items: []menuItem{
		cancelItem(),
		{label: yes, enter: yes, run: func() tea.Cmd {
			if m.saveCommand(&c, nil, i18n.Tf("%s deleted", c.Name)) {
				m.askCommand()
				m.menu.cursor = min(at, len(m.menu.items)-1)
			}
			return nil
		}},
		{heading: true},
		{heading: true, pieces: append([]draw.Piece{{Text: draw.ConfigIndent}}, commandPieces(c.Run)...)},
	}})
}

func (m *model) startCommand(c config.Command, host string, words []string) tea.Cmd {
	// A window stays open when ssc ends.
	cmd := exec.CommandContext(context.WithoutCancel(m.ctx), words[0], words[1:]...) //nolint:gosec // the user's own command, no shell
	if c.Terminal {
		m.status = ""
		return tea.Exec(&terminal.Program{Cmd: cmd, Strict: true}, func(err error) tea.Msg { return commandMsg{c.Name, host, err} })
	}
	detach.FromTerminal(cmd)
	if err := cmd.Start(); err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	m.say(i18n.Tf("%s started for %s", c.Name, host), false)
	return func() tea.Msg {
		if err := cmd.Wait(); err != nil {
			return commandMsg{c.Name, host, err}
		}
		return nil
	}
}

func (m *model) commandEnded(msg commandMsg) {
	if msg.err != nil {
		m.say(i18n.Tf("%s for %s ended with an error: %v", msg.name, msg.host, msg.err), true)
	}
}

// commandForm asks for a command. row is the host that the preview uses.
func (m *model) commandForm(row int, old *config.Command) tea.Cmd {
	if m.settings == "" {
		m.say(i18n.T("There is no folder for the settings"), true)
		return nil
	}
	var v config.Command
	f := &form{title: i18n.T("New command"), info: i18n.T("It starts a program on this computer, without a shell. Only you have it.")}
	if old != nil {
		v, f.title = *old, i18n.Tf("Edit %s", old.Name)
	}
	var (
		name  = newExample(i18n.T("Name"), "VS Code", v.Name)
		run   = newExample(i18n.T("Command"), "code --remote ssh-remote+{{name}} /", v.Run)
		where = &input{label: i18n.T("Runs"), choices: []string{i18n.T("beside ssc"), i18n.T("in this terminal")}}
	)
	name.free, run.free = true, true
	run.note = i18n.Tf("These become the values of the host: %s. Quotes keep words with spaces together.", "{{"+strings.Join(config.Placeholders(), "}} {{")+"}}")
	where.note = i18n.T("A program with a window runs beside ssc. One without a window needs the terminal, and ssc comes back when it ends.")
	if v.Terminal {
		where.chosen = 1
	}
	f.fields = []*input{name, run, where}
	h, s := m.survey.Hosts[row], m.survey.Settings[row]
	read := func() (config.Command, error) {
		c := config.Command{Name: strings.TrimSpace(name.value()), Run: strings.TrimSpace(run.value()), Terminal: where.chosen == 1}
		if c.Name == "" || c.Run == "" {
			return c, errors.New(i18n.T("It needs a name and a command."))
		}
		if err := c.Check(); err != nil {
			return c, err
		}
		if slices.ContainsFunc(m.own.Commands, func(o config.Command) bool {
			return strings.EqualFold(o.Name, c.Name) && (old == nil || o != *old)
		}) {
			return c, errors.New(i18n.Tf("There are two commands with the name %s", c.Name))
		}
		return c, nil
	}
	f.read = func() func() (*edit.Plan, error) {
		c, err := read()
		return func() (*edit.Plan, error) {
			if err != nil {
				return nil, err
			}
			words, wrong := c.Fill(commandValues(h, s))
			if wrong != nil { // another host can have the value
				return &edit.Plan{Preview: wrong.Error()}, nil
			}
			return &edit.Plan{Preview: shellLine(words)}, nil
		}
	}
	f.then = func() tea.Cmd {
		c, _ := read() // without an error, or the form would still be open
		if m.saveCommand(old, &c, i18n.Tf("%s saved", c.Name)) {
			m.askCommand()
			if m.menu != nil {
				m.menu.cursor = max(0, slices.Index(m.own.Commands, c))
			}
		}
		return nil
	}
	return m.openForm(f)
}

func (m *model) saveCommand(old, now *config.Command, done string) bool {
	var err error
	changes := watching(m.settings, func() {
		err = m.writing.do(func() error { return config.ChangeCommand(m.settings, old, now) })
	})
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return false
	}
	own, err := config.Load(m.settings)
	if m.own.Commands = own.Commands; err != nil {
		m.settingsErr = oneLine(err.Error())
	}
	m.sayDone(done, changes)
	return true
}
