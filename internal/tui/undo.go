package tui

import (
	"bytes"
	"errors"
	"io/fs"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Ctrl+Z takes the last change back, Ctrl+Y makes it again. ssc remembers whole files, as
// they were before and after each change, until it ends. It never touches a file that is
// different by now: another window or an editor may have saved it.

// maxSteps limits how many changes ssc remembers.
const maxSteps = 100

// step is a change that can be taken back.
type step struct {
	title   string // what was done, such as "web01 deleted"
	names   []string
	changes []edit.FileChange
	why     string // set if ssc cannot take it back
	moved   moved
}

// moved are the names of a host before and after a change that gave it other ones.
type moved struct{ from, to []string }

// steps are the changes since the start, the last one at the end.
type steps struct {
	done, undone []*step
	title        string // for the next step, if its message says more than that
	moved        moved  // for the next step
	lost         string // what its message adds if the history of the host could not move along
	busy         bool   // one is being taken back or made again
}

type undoneMsg struct {
	step   *step
	again  bool
	plan   *edit.Plan
	result *edit.Result
	err    error
}

// remember notes a change that has been made.
func (m *model) remember(s step) {
	if m.steps.title != "" {
		s.title, m.steps.title = m.steps.title, ""
	}
	if s.why == "" && slices.ContainsFunc(s.changes, edit.FileChange.OfList) {
		s.why = i18n.T("ssc does not undo changes of shared lists.")
	}
	n := len(m.steps.done)
	if s.why == "" && len(s.changes) == 0 || s.why != "" && n > 0 && m.steps.done[n-1].why == s.why {
		return
	}
	m.steps.done = append(m.steps.done, &s)
	m.steps.done = m.steps.done[max(0, n+1-maxSteps):]
	m.steps.undone = nil
}

// noUndo notes something that ssc cannot take back. Otherwise Ctrl+Z would silently undo
// what the user has done before it.
func (m *model) noUndo(why string) { m.remember(step{why: why}) }

// watching runs a change of one of ssc's own files and returns what it did there.
func watching(path string, change func()) []edit.FileChange {
	if path == "" {
		change()
		return nil
	}
	before, err := xdg.ReadFile(path)
	existed := err == nil
	known := existed || errors.Is(err, fs.ErrNotExist)
	change()
	after, err := xdg.ReadFile(path)
	if !known || err != nil || existed && bytes.Equal(before, after) {
		return nil
	}
	return []edit.FileChange{edit.DataChange(path, before, existed, after)}
}

// canUndo adds to a message how to take the change back.
func canUndo(text string) string { return text + ", " + i18n.T("Ctrl+Z undoes it") }

// sayDone tells that a change of ssc's own files is made, and remembers it.
func (m *model) sayDone(text string, changes []edit.FileChange) {
	if m.remember(step{title: text, changes: changes}); len(changes) > 0 {
		text = canUndo(text)
	}
	m.say(text, false)
}

func (m *model) undo() tea.Cmd {
	if m.tab == tabList && m.edited() != nil {
		m.undoDraft()
		return nil
	}
	n := len(m.steps.done)
	switch {
	case m.survey == nil || m.steps.busy:
		return nil
	case n == 0:
		m.say(i18n.T("Nothing to undo since the start of ssc, B has older versions."), false)
		return nil
	}
	s := m.steps.done[n-1]
	if s.why != "" {
		m.steps.done = m.steps.done[:n-1]
		m.say(m.thenBefore(s.why), false)
		return nil
	}
	return m.takeStep(s, false)
}

// thenBefore says what the next Ctrl+Z does after a change that stays.
func (m *model) thenBefore(text string) string {
	if n := len(m.steps.done); n > 0 && m.steps.done[n-1].why == "" {
		text += " " + i18n.Tf("Ctrl+Z again undoes the change before: %s", m.steps.done[n-1].title)
	}
	return text
}

func (m *model) redo() tea.Cmd {
	if m.tab == tabList && m.edited() != nil {
		m.redoDraft()
		return nil
	}
	n := len(m.steps.undone)
	switch {
	case m.survey == nil || m.steps.busy:
		return nil
	case n == 0:
		m.say(i18n.T("Nothing to do again."), false)
		return nil
	}
	return m.takeStep(m.steps.undone[n-1], true)
}

func (m *model) takeStep(s *step, again bool) tea.Cmd {
	for _, name := range s.names {
		if m.open.tunnels[name] {
			m.say(i18n.Tf("Tunnel %s is running, stop it with Enter first", name), true)
			return nil
		}
	}
	m.steps.busy = true
	m.say(i18n.T("Saving and checking all hosts …"), false)
	editor := m.editor()
	return func() tea.Msg {
		msg := undoneMsg{step: s, again: again}
		if msg.plan, msg.err = editor.Reverse(m.ctx, s.changes, s.names); msg.err == nil {
			msg.result, msg.err = m.writing.apply(m.ctx, editor, msg.plan)
		}
		return msg
	}
}

func (m *model) stepTaken(msg undoneMsg) tea.Cmd {
	m.steps.busy = false
	from, to := &m.steps.done, &m.steps.undone
	if msg.again {
		from, to = to, from
	}
	if msg.err == nil || msg.plan == nil { // without a plan, it would never work: do not block those before it
		// Something else may have been changed in the meantime, and is a step of its own.
		*from = slices.DeleteFunc(*from, func(s *step) bool { return s == msg.step })
	}
	if msg.err != nil {
		text := oneLine(msg.err.Error())
		if !msg.again {
			text = i18n.Tf("Not undone: %s", msg.step.title) + ". " + text
			if msg.plan == nil {
				text = m.thenBefore(text)
			}
		}
		m.say(text, true)
		return nil
	}
	*to = append(*to, &step{title: msg.step.title, names: msg.step.names, changes: msg.plan.Changes, moved: msg.step.moved})
	if m.tagFile != "" {
		m.openTags(m.tagFile)
	}
	if m.favFile != "" {
		m.openFavorites(m.favFile)
	}
	if m.settings != "" {
		_ = m.readSettings() // nothing that ssc takes back there needs to be fetched
	}
	cmd := m.loaded(surveyMsg{survey: msg.result.Survey})
	was, names := msg.step.moved.to, msg.step.moved.from
	if msg.again {
		was, names = names, was
	}
	lost := m.moveHistory(was, names)
	if m.tab == tabHosts && len(msg.step.names) > 0 {
		m.selectHost(msg.step.names[0])
		m.clamp()
	}
	text := i18n.Tf("Undone: %s", msg.step.title) + ", " + i18n.T("Ctrl+Y does it again")
	if msg.again {
		text = canUndo(i18n.Tf("Done again: %s", msg.step.title))
	}
	m.say(text+lost, false)
	return cmd
}

// undoDraft takes back the last change of a shared list that is not saved yet.
func (m *model) undoDraft() {
	l := m.edited()
	n := len(l.edits)
	if n == 0 {
		m.say(i18n.T("This list has no changes that are not saved."), false)
		return
	}
	last := l.edits[n-1]
	l.edits, l.undone = l.edits[:n-1:n-1], append(l.undone, last)
	l.redo()
	m.clamp()
	m.say(i18n.Tf("Undone: %s", last.Title())+", "+i18n.T("Ctrl+Y does it again"), false)
}

func (m *model) redoDraft() {
	l := m.edited()
	n := len(l.undone)
	if n == 0 {
		m.say(i18n.T("Nothing to do again."), false)
		return
	}
	last, rest := l.undone[n-1], l.undone[:n-1]
	before := len(l.edits)
	if m.addEdit(last); len(l.edits) > before {
		l.undone = rest
		m.say(canUndo(i18n.Tf("Done again: %s", last.Title())), false)
	}
}
