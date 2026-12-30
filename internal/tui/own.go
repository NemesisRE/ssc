package tui

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/terminal"
)

// Entries move from the user's own files to those of ssc, or open in the user's
// editor.

type (
	movePlanMsg struct {
		survey *sshconfig.Survey // the one that the plan is for
		back   *menu
		move   *edit.Move
		err    error
	}
	editedMsg struct {
		manual *edit.Manual
		err    error // of the editor
	}
	checkedMsg struct {
		manual *edit.Manual
		result *edit.Result // nil if nothing has changed
		err    error
	}
)

// blocksOf returns the blocks of a row that make up the entry.
func (m *model) blocksOf(row int) []sshconfig.Block {
	switch m.tab {
	case tabHosts:
		return m.editor().Blocks(m.survey.Hosts[row])
	case tabTunnels:
		return m.editor().Blocks(m.survey.Hosts[m.tunnels()[row]])
	case tabBastions:
		b := m.survey.Bastions[row]
		if at := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return slices.ContainsFunc(h.Names(), b.Is) }); at >= 0 {
			return m.editor().Blocks(m.survey.Hosts[at])
		}
	case tabPatterns:
		return []sshconfig.Block{m.survey.Patterns[row]}
	}
	return nil
}

// movable leaves out what is in the files of ssc already or comes from a list.
func movable(blocks []sshconfig.Block) []sshconfig.Block {
	var out []sshconfig.Block
	for _, b := range blocks {
		same := func(o sshconfig.Block) bool { return o.File == b.File && o.Line == b.Line }
		if !edit.IsOwnFile(b.File) && !sshconfig.IsListFile(b.File) && !slices.ContainsFunc(out, same) {
			out = append(out, b)
		}
	}
	return out
}

// askMove offers to move the selected entry, all that the view shows, or a file.
func (m *model) askMove() tea.Cmd {
	row, ok := m.selected()
	if !ok || !m.editable() {
		return nil
	}
	if m.survey.Config.IncludedFile(edit.HostFile) == "" {
		return m.askSetup()
	}
	d := &menu{title: i18n.T("Move to the files of ssc"), enter: i18n.T("show what changes")}
	add := func(label string, blocks []sshconfig.Block) {
		d.items = append(d.items, menuItem{label: label, run: func() tea.Cmd { return m.planMove(blocks, d) }})
	}
	one := m.blocksOf(row)
	if list := movable(one); len(list) > 0 {
		add(i18n.Tf("Only %s", m.cells(m.tab)[row][0]), list)
	}
	var all []sshconfig.Block
	for _, i := range m.visible(m.tab) {
		all = append(all, m.blocksOf(i)...)
	}
	if list := movable(all); len(list) > 1 {
		add(i18n.Tf("All that this view shows now (%d)", len(list)), list)
	}
	for _, file := range m.survey.Config.Files {
		if !slices.ContainsFunc(movable(one), func(b sshconfig.Block) bool { return b.File == file }) {
			continue
		}
		var list []sshconfig.Block
		for _, b := range m.survey.Config.Blocks {
			if b.File == file && !b.Match {
				list = append(list, b)
			}
		}
		if list = movable(list); len(list) > 1 {
			add(i18n.Tf("All hosts and patterns from %s (%d)", baseName(file), len(list)), list)
		}
	}
	switch {
	case len(d.items) > 0:
		m.openMenu(d)
	case len(one) == 0:
		m.say(i18n.Tf("%s has no entry of its own", m.cells(m.tab)[row][0]), false)
	case sshconfig.IsListFile(one[0].File):
		m.say(i18n.T("This comes from a list, please change it there."), true)
	default:
		m.say(i18n.T("Everything here is in the files of ssc already."), false)
	}
	return nil
}

func (m *model) planMove(blocks []sshconfig.Block, back *menu) tea.Cmd {
	m.say(i18n.T("Asking ssh what would change …"), false)
	survey, editor := m.survey, m.editor()
	return func() tea.Msg {
		move, err := editor.Move(m.ctx, blocks)
		return movePlanMsg{survey: survey, back: back, move: move, err: err}
	}
}

func (m *model) confirmMove(msg movePlanMsg) tea.Cmd {
	if m.status = ""; m.menu != nil || m.form != nil || m.prompt != nil {
		return nil // the user does something else by now
	}
	if msg.err == nil && msg.survey != m.survey {
		m.say(i18n.T("The config has changed in the meantime, please try again."), true)
		return nil
	}
	if msg.err != nil {
		return m.confirm("", "", nil, msg.err, nil)
	}
	move := msg.move
	yes := i18n.T("Move")
	if len(move.Differences) > 0 {
		yes = i18n.T("Move all anyway")
	}
	cmd := m.confirm(i18n.Tf("Move to the files of ssc? Entries: %d", move.Count), yes, move.Plan, nil, func() string {
		return i18n.Tf("Entries moved: %d", move.Count)
	})
	m.menu.back = msg.back
	var more []menuItem
	if n := len(move.Same); len(move.Differences) > 0 && n > 0 && n < move.Count {
		more = append(more, menuItem{label: i18n.Tf("Only those that stay the same (%d)", n), run: func() tea.Cmd { return m.planMove(move.Same, m.menu) }})
	}
	note := func(text string) {
		more = append(more, menuItem{label: sshconfig.Clean(oneLine(text)), heading: true})
	}
	if note(""); len(move.Differences) == 0 {
		note(i18n.T("ssh uses the same values as before for all hosts."))
	} else {
		note(i18n.T("ssh would use other values, because the first one counts:"))
		for _, c := range move.Differences {
			for _, o := range c.Options {
				more = append(more, menuItem{label: sshconfig.Clean("  " + c.Name + "  " + oneLine(o)), heading: true})
			}
		}
	}
	if len(move.Skipped) > 0 {
		note(i18n.T("Not everything can move:"))
		for _, s := range move.Skipped {
			note("  " + s)
		}
	}
	m.menu.items = slices.Insert(m.menu.items, 2, more...)
	return cmd
}

// place tells where the selected row is written.
func (m *model) place() (file string, line int) {
	row, ok := m.selected()
	if !ok {
		return "", 0
	}
	switch m.tab {
	case tabTunnels:
		if _, blocks := m.editor().ReadTunnels(m.survey.Hosts[m.tunnels()[row]]); len(blocks) > 0 {
			return blocks[0].File, blocks[0].Line
		}
	case tabKeys:
		return m.keys.rows[row].File, m.keys.rows[row].Number
	case tabMessages:
		if p := m.messages()[row].problem; p != nil {
			return p.File, p.Line
		}
		return "", 0
	}
	if blocks := m.blocksOf(row); len(blocks) > 0 {
		return blocks[0].File, blocks[0].Line
	}
	return "", 0
}

// openEditor opens the selected entry in the user's editor.
func (m *model) openEditor() tea.Cmd {
	row, ok := m.selected()
	if !ok || !m.hasPlaces() {
		return nil
	}
	file, line := m.place()
	if file == "" && m.tab == tabMessages {
		m.say(i18n.T("This message is not about a file"), false)
		return nil
	}
	if file == "" {
		m.say(i18n.Tf("%s has no entry of its own", m.cells(m.tab)[row][0]), false)
		return nil
	}
	manual, err := m.editor().Manually(m.ctx, file, line)
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	return m.runEditor(manual)
}

// hasPlaces reports whether the rows of the view are lines in the SSH config.
func (m *model) hasPlaces() bool { return m.editable() || m.tab == tabMessages || m.tab == tabKeys }

func (m *model) runEditor(manual *edit.Manual) tea.Cmd {
	m.status = ""
	cmd := exec.CommandContext(m.ctx, manual.Command[0], manual.Command[1:]...) //nolint:gosec // the user's own editor, no shell
	return tea.Exec(&terminal.Program{Cmd: cmd, Strict: true}, func(err error) tea.Msg { return editedMsg{manual: manual, err: err} })
}

// editorClosed looks at the file after the editor. That it ended with an error does not
// say that it has not saved anything.
func (m *model) editorClosed(msg editedMsg) tea.Cmd {
	manual := msg.manual
	if !manual.Changed() {
		if msg.err != nil {
			m.say(i18n.Tf("The editor ended with an error: %v", msg.err), true)
		} else {
			m.say(i18n.Tf("%s is unchanged", baseName(manual.Path)), false)
		}
		return nil
	}
	m.say(i18n.T("Asking ssh what has changed …"), false)
	editor := m.editor()
	return func() tea.Msg {
		result, err := editor.Check(m.ctx, manual)
		return checkedMsg{manual: manual, result: result, err: err}
	}
}

func (m *model) checked(msg checkedMsg) tea.Cmd {
	manual := msg.manual
	var cmd tea.Cmd
	if msg.result != nil {
		cmd = m.loaded(surveyMsg{survey: msg.result.Survey})
	}
	name := baseName(manual.Path)
	keep := func() bool { // for Ctrl+Z
		if manual.Managed {
			m.noUndo(i18n.T("chezmoi manages this file, so ssc does not undo changes in it."))
			return false
		}
		c, err := manual.Change()
		if err != nil {
			return false
		}
		m.remember(step{title: i18n.Tf("%s saved", name), changes: []edit.FileChange{c}})
		return true
	}
	if msg.err == nil {
		text := i18n.Tf("%s saved", name)
		if n := len(msg.result.Changed); n > 0 {
			text += ", " + i18n.Tf("changed hosts: %d", n)
		}
		if keep() {
			text = canUndo(text)
		}
		if len(msg.result.Backups) > 0 {
			text += ", " + i18n.Tf("backup in %s", filepath.Dir(msg.result.Backups[0]))
		}
		m.say(text, false)
		return cmd
	}
	problem := oneLine(msg.err.Error())
	leave := func() tea.Cmd { keep(); m.say(problem, true); return nil }
	d := &menu{title: i18n.Tf("ssh cannot use %s like this", name), dialog: true, cancel: leave, items: []menuItem{
		{label: i18n.T("Open the editor again"), run: func() tea.Cmd { return m.runEditor(manual) }},
	}}
	if !manual.Managed {
		d.items = append(d.items, menuItem{label: i18n.T("Take the old version back"), run: func() tea.Cmd { return m.takeBack(manual) }})
	}
	d.items = append(d.items, menuItem{label: i18n.T("Leave it like this"), run: leave}, menuItem{heading: true})
	for l := range strings.SplitSeq(msg.err.Error(), "\n") {
		d.items = append(d.items, menuItem{label: sshconfig.Clean(oneLine(l)), heading: true})
	}
	m.form, m.prompt = nil, nil
	m.openMenu(d)
	return cmd
}

func (m *model) takeBack(manual *edit.Manual) tea.Cmd {
	return func() tea.Msg {
		if err := m.writing.do(manual.Undo); err != nil {
			return actionMsg{err: err}
		}
		s, err := sshconfig.Take(m.ctx, m.path, m.resolver)
		return surveyMsg{survey: s, err: err, reload: true}
	}
}
