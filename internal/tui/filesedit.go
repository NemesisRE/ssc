package tui

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/terminal"
	"github.com/NemesisRE/ssc/internal/transfer"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// A file on a host is changed in the user's editor on this computer. Nothing reaches the
// host without a question that shows the change, and a backup. A file of this computer opens
// in its place, so that the editor knows its folder, and the old version becomes a backup.

type (
	// fileChange is a new content for a file.
	fileChange struct {
		side          int
		target        fleet.Target // empty for this computer
		path          string
		before, after []byte
		local         string // a copy for the editor, empty for a backup and on this computer
		line          int
		conflict      bool // somebody else has changed it in the meantime
	}
	// fileReadMsg has the present content of a file, for the editor or for a change.
	fileReadMsg struct {
		asked  int
		change *fileChange
		data   []byte
		err    error
	}
	fileEditedMsg struct {
		change *fileChange
		err    error
	}
	fileSavedMsg struct {
		change *fileChange
		backup string
		err    error
	}
)

func draftKey(host, name string) string { return host + "\x00" + name }

func (m *model) draftOf(host, name string) *fileChange { return m.files.drafts[draftKey(host, name)] }

// name is that of the file, for the screen.
func (c *fileChange) name() string { return sshconfig.Clean(c.base()) }

func (c *fileChange) base() string {
	if c.side == here {
		return filepath.Base(c.path)
	}
	return path.Base(c.path)
}

// placeOf is where the file is.
func (f *filesState) placeOf(c *fileChange) transfer.Place {
	if c.side == here {
		return transfer.Local{}
	}
	return f.session.On(c.target)
}

// forget deletes the copy for the editor.
func (c *fileChange) forget() {
	if c.local != "" {
		_ = os.RemoveAll(filepath.Dir(c.local))
	}
}

func (m *model) dropDraft(c *fileChange) {
	c.forget()
	if m.draftOf(c.target.Host, c.path) == c {
		delete(m.files.drafts, draftKey(c.target.Host, c.path))
	}
}

func (m *model) keepDraft(c *fileChange) {
	if m.files.drafts == nil {
		m.files.drafts = map[string]*fileChange{}
	}
	m.files.drafts[draftKey(c.target.Host, c.path)] = c
}

// changeOf begins a change of a file at the side in use.
func (m *model) changeOf(name string) *fileChange {
	f := &m.files
	c := &fileChange{side: f.at, path: name, line: 1}
	if f.at == there {
		c.target = f.targets[f.shown]
	}
	return c
}

// editFile opens the file under the cursor in the user's editor.
func (m *model) editFile() tea.Cmd {
	r, name, ok := m.fileHere()
	if !ok {
		m.say(i18n.T("Select a file."), false)
		return nil
	}
	if r.Size > transfer.MostToEdit {
		m.say(i18n.Tf("%s is too large to edit it here, the limit is %s.", sshconfig.Clean(r.Name), sizeText(transfer.MostToEdit)), true)
		return nil
	}
	f := &m.files
	c := m.changeOf(name)
	if p := f.view; m.scrolling() && p.path == name && p.top > 0 {
		c.line = p.top + 1
	}
	if old := m.draftOf(c.target.Host, name); old != nil {
		again, fresh := i18n.T("Go on with it"), i18n.T("Discard it and open the file of the host")
		m.openMenu(&menu{title: i18n.Tf("Your changes of %s are not saved", sshconfig.Clean(r.Name)), dialog: true, items: []menuItem{
			cancelItem(),
			{label: again, enter: again, run: func() tea.Cmd { return m.runFileEditor(old) }},
			{label: fresh, enter: i18n.T("Discard"), run: func() tea.Cmd { m.dropDraft(old); return m.readFile(c) }},
		}})
		return nil
	}
	return m.readFile(c)
}

// readFile reads the whole file as it is now.
func (m *model) readFile(c *fileChange) tea.Cmd {
	f := &m.files
	if f.session == nil {
		return nil
	}
	f.asked++
	on, ctx, asked := f.placeOf(c), f.ctx, f.asked
	m.say(i18n.Tf("reading %s …", c.name()), false)
	return func() tea.Msg {
		data, _, more, err := on.Read(ctx, c.path, transfer.MostToEdit)
		if err == nil && more {
			err = errors.New(i18n.Tf("%s is too large to edit it here, the limit is %s.", c.name(), sizeText(transfer.MostToEdit)))
		}
		if err == nil {
			err = on.Writable(ctx, c.path)
		}
		return fileReadMsg{asked: asked, change: c, data: data, err: err}
	}
}

func (m *model) gotFile(msg fileReadMsg) tea.Cmd {
	c := msg.change
	if !m.waitsFor(msg.asked) {
		return nil
	}
	switch {
	case errors.Is(msg.err, os.ErrPermission) && c.side == here:
		m.say(i18n.Tf("No permission to change %s.", c.name()), true)
		return nil
	case errors.Is(msg.err, os.ErrPermission) && !m.files.session.Sudo():
		m.say(i18n.Tf("No permission to change %s. # tries it with sudo.", c.name()), true)
		return nil
	case msg.err != nil:
		m.say(m.whyNoFile(c.side, msg.err, true), true)
		return nil
	case c.after != nil: // a backup, or the file has changed while somebody edited it
		c.before = msg.data
		return m.askSaveFile(c)
	case !draw.IsText(msg.data):
		m.say(i18n.Tf("%s is not a text, so an editor would damage it.", c.name()), true)
		return nil
	}
	if c.before = msg.data; c.side == here {
		return m.runFileEditor(c)
	}
	// The editor knows the kind of the file by its name.
	dir, err := os.MkdirTemp("", "ssc-edit-")
	if err == nil {
		c.local = filepath.Join(dir, transfer.LocalName(path.Base(c.path)))
		err = os.WriteFile(c.local, msg.data, 0o600)
	}
	if err != nil {
		c.forget()
		m.say(oneLine(err.Error()), true)
		return nil
	}
	m.keepDraft(c)
	return m.runFileEditor(c)
}

// opened is the file that the editor gets.
func (c *fileChange) opened() string {
	if c.side == here {
		return c.path
	}
	return c.local
}

func (m *model) runFileEditor(c *fileChange) tea.Cmd {
	command, err := edit.OpenCommand(c.opened(), c.line)
	if err != nil {
		m.dropDraft(c)
		m.say(oneLine(err.Error()), true)
		return nil
	}
	m.status = ""
	cmd := exec.CommandContext(m.ctx, command[0], command[1:]...) //nolint:gosec // the user's own editor, no shell
	return tea.Exec(&terminal.Program{Cmd: cmd, Strict: true}, func(err error) tea.Msg { return fileEditedMsg{change: c, err: err} })
}

// fileEdited looks at the file after the editor.
func (m *model) fileEdited(msg fileEditedMsg) tea.Cmd {
	c, name := msg.change, msg.change.name()
	now, err := xdg.ReadFile(c.opened())
	switch {
	case err != nil:
		m.dropDraft(c)
		m.say(oneLine(err.Error()), true)
		return nil
	case bytes.Equal(now, c.before):
		m.dropDraft(c)
		if msg.err != nil {
			m.say(i18n.Tf("The editor ended with an error: %v", msg.err), true)
		} else {
			m.say(i18n.Tf("%s is unchanged", name), false)
		}
		return nil
	case c.side == here:
		return m.editedHere(c)
	}
	if c.after = now; now == nil {
		c.after = []byte{}
	}
	return m.askSaveFile(c)
}

// editedHere keeps the old version of a file that the editor has saved already.
func (m *model) editedHere(c *fileChange) tea.Cmd {
	if _, err := m.backups.Keep("", c.path, c.before, time.Now()); err != nil {
		m.noUndo(i18n.T("ssc does not undo what you change in your editor."))
		m.say(i18n.Tf("%s is changed, but there is no backup of the old version: %v", c.name(), err), true)
		return m.reloadFile(c)
	}
	return m.changedHere(c)
}

func (m *model) changedHere(c *fileChange) tea.Cmd {
	m.noUndo(i18n.T("ssc does not undo changes of these files. B on the file has its old versions."))
	m.say(i18n.Tf("%s saved, B has the old version", c.name()), false)
	return m.reloadFile(c)
}

// askSaveFile shows what would change.
func (m *model) askSaveFile(c *fileChange) tea.Cmd {
	name := c.name()
	same, title := i18n.Tf("%s is like this already", name), i18n.Tf("Save %s?", name)
	if c.side == there {
		same, title = i18n.Tf("%s on %s is like this already", name, c.target.Host), i18n.Tf("Save %s on %s?", name, c.target.Host)
	}
	if bytes.Equal(c.before, c.after) {
		m.dropDraft(c)
		m.say(same, false)
		return nil
	}
	save := i18n.T("Save")
	d := &menu{title: title, dialog: true, items: []menuItem{
		cancelItem(),
		{label: save, enter: save, run: func() tea.Cmd { return m.saveFile(c) }},
	}}
	if c.local != "" {
		again := i18n.T("Open the editor again")
		d.items = append(d.items, menuItem{label: again, enter: again, run: func() tea.Cmd { return m.runFileEditor(c) }})
		d.cancel = func() tea.Cmd {
			m.say(i18n.T("Not saved. e goes on with your changes, until ssc ends."), false)
			return nil
		}
	}
	width := m.dialogWidth()
	line, section := d.report(width)
	section(i18n.T("File"), draw.Base, c.path)
	if c.side == there && m.files.session != nil && m.files.session.Sudo() {
		section(i18n.T("With sudo"), draw.Warn, i18n.T("You write as root. The file keeps its owner and its rights."))
	}
	if c.conflict {
		section(i18n.T("Changed in the meantime"), draw.Bad, i18n.T("Somebody else has changed the file since you opened it. Saving takes back what is red below."))
	}
	section(i18n.T("Changes"), draw.Base)
	rows := draw.SourceDiff(c.path, c.before, c.after)
	if len(rows) == 0 {
		line(draw.Piece{Text: draw.ConfigIndent + i18n.T("Only the ends of lines differ."), Style: draw.Dim})
	}
	for _, r := range rows {
		line(r...)
	}
	m.openMenu(d)
	return nil
}

// saveFile keeps the old version and writes the new one. It goes on if the user leaves the
// view, and ssc does not end before it is done.
func (m *model) saveFile(c *fileChange) tea.Cmd {
	f := &m.files
	if f.session == nil {
		return nil
	}
	on := f.placeOf(c)
	m.say(i18n.Tf("saving %s …", c.name()), false)
	return func() tea.Msg {
		out := fileSavedMsg{change: c}
		out.err = m.writing.do(func() (err error) {
			if out.backup, err = m.backups.Keep(c.target.Host, c.path, c.before, time.Now()); err != nil {
				return errors.New(i18n.Tf("no backup possible, nothing was changed: %v", err))
			}
			if err = on.Write(m.ctx, c.path, c.before, c.after); errors.Is(err, transfer.ErrChanged) || errors.Is(err, os.ErrPermission) {
				_ = xdg.Remove(out.backup) // nothing has changed
			}
			return err
		})
		return out
	}
}

func (m *model) fileSaved(msg fileSavedMsg) tea.Cmd {
	c, name := msg.change, msg.change.name()
	switch {
	case errors.Is(msg.err, transfer.ErrChanged):
		c.conflict = true
		return m.readFile(c)
	case msg.err != nil:
		m.say(i18n.Tf("%s is not saved: %s", name, m.whyNoFile(c.side, msg.err, m.files.session == nil || m.files.session.Sudo())), true)
		return m.reloadFile(c)
	}
	if c.side == here {
		return m.changedHere(c)
	}
	m.dropDraft(c)
	m.noUndo(i18n.T("ssc does not undo changes on hosts. B on the file has its old versions."))
	m.say(i18n.Tf("%s saved on %s, B has the old version", name, c.target.Host), false)
	return m.reloadFile(c)
}

// reloadFile reads the folder again, and with it the preview.
func (m *model) reloadFile(c *fileChange) tea.Cmd {
	m.files.view.previewKey = previewKey{path: m.files.view.path} // also if size and time are the same
	if m.tab != tabFiles {
		return nil
	}
	return m.readSide(c.side, m.files.sides[c.side].dir, c.base())
}

// askFileBackup lists the old versions of the file under the cursor.
func (m *model) askFileBackup() tea.Cmd {
	r, name, ok := m.fileHere()
	if !ok {
		m.say(i18n.T("Select a file."), false)
		return nil
	}
	list, err := m.backups.List(m.changeOf(name).target.Host, name)
	switch {
	case err != nil:
		m.say(oneLine(err.Error()), true)
		return nil
	case len(list) == 0:
		m.say(i18n.Tf("There is no backup of %s, ssc makes one before each change.", sshconfig.Clean(r.Name)), false)
		return nil
	}
	d := &menu{title: i18n.Tf("Backups of %s, from before each change", sshconfig.Clean(r.Name)), enter: i18n.T("show changes")}
	show := func(i int) tea.Cmd {
		data, err := xdg.ReadFile(list[i].Path)
		if err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
		if data == nil {
			data = []byte{}
		}
		c := m.changeOf(name)
		c.after = data
		return m.readFile(c)
	}
	d.keys = []menuKey{{key: 'V', text: i18n.T("show changes"), start: show}} // as for the SSH config
	for i, b := range list {
		d.items = append(d.items, menuItem{label: i18n.Exact(b.Time), run: func() tea.Cmd { return show(i) }})
	}
	m.openMenu(d)
	return nil
}
