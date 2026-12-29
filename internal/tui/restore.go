package tui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// askBackup lists the old versions of the config files.
func (m *model) askBackup() {
	list, err := m.editor().Backups()
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return
	}
	if len(list) == 0 {
		m.say(i18n.T("There is no backup that differs from your files."), false)
		return
	}
	d := &menu{title: i18n.T("Backups, from before each change"), enter: i18n.T("show changes")}
	show := func(i int) tea.Cmd {
		b := list[i]
		return m.askRestore(i18n.Exact(b.Time), b.Files, d)
	}
	d.keys = []menuKey{{key: 'V', text: i18n.T("show changes"), start: show}}
	for i, b := range list {
		at := i18n.Exact(b.Time)
		d.items = append(d.items, menuItem{label: at + "  " + m.fileNames(b.Files), run: func() tea.Cmd { return show(i) }})
	}
	m.openMenu(d)
}

func (m *model) fileNames(files []edit.BackupFile) string {
	var out []string
	for _, f := range files {
		out = append(out, m.shortPath(f.Path))
	}
	return strings.Join(out, ", ")
}

// shortPath leaves the folder of the main file out.
func (m *model) shortPath(path string) string {
	if rel, err := filepath.Rel(filepath.Dir(m.path), path); err == nil && filepath.IsLocal(rel) {
		path = rel
	}
	return sshconfig.Clean(path)
}

func (m *model) askRestore(at string, files []edit.BackupFile, back *menu) tea.Cmd {
	p, err := m.editor().Restore(m.ctx, files)
	yes := i18n.T("Restore")
	if len(files) > 1 {
		yes = i18n.T("Restore all")
	}
	cmd := m.confirm(i18n.Tf("Restore the state from before %s?", at), yes, p, err, func() string {
		return i18n.Tf("Restored: %s", m.fileNames(files))
	})
	if err != nil {
		return cmd
	}
	d := m.menu
	d.back = back
	d.items = d.items[:2]
	if len(files) > 1 {
		first := len(d.items)
		only := func(i int) tea.Cmd { return m.askRestore(at, files[i-first:i-first+1], d) }
		d.keys = []menuKey{{key: 'V', text: i18n.T("show changes"), start: only, can: func(i int) bool { return i >= first && i < first+len(files) }}}
		for i, f := range files {
			d.items = append(d.items, menuItem{label: i18n.Tf("Only %s", m.shortPath(f.Path)), enter: i18n.T("show changes"), run: func() tea.Cmd { return only(first + i) }})
		}
	}
	for _, c := range p.Changes {
		lines := c.Diff()
		count := func(op byte) string {
			n := 0
			for _, l := range lines {
				if l.Op == op {
					n++
				}
			}
			return strconv.Itoa(n)
		}
		d.items = append(d.items, menuItem{heading: true}, menuItem{heading: true, pieces: []draw.Piece{
			{Text: m.shortPath(c.Path) + "  ", Style: draw.Heading}, {Text: "+" + count('+'), Style: draw.Good}, {Text: " "}, {Text: "-" + count('-'), Style: draw.Bad},
		}})
		if c.Removes() {
			d.items = append(d.items, menuItem{heading: true, label: i18n.T("This file goes away, it did not exist yet.")})
		}
		for _, l := range lines {
			d.items = append(d.items, menuItem{heading: true, pieces: diffPieces(l)})
		}
	}
	return nil
}

func diffPieces(l edit.DiffLine) []draw.Piece {
	mark := draw.Piece{Text: "  "}
	switch l.Op {
	case 0:
		return []draw.Piece{{Text: "  …", Style: draw.Dim}}
	case '+':
		mark = draw.Piece{Text: "+ ", Style: draw.Good}
	case '-':
		mark = draw.Piece{Text: "- ", Style: draw.Bad}
	}
	return slices.Insert(draw.Config(l.Text), 0, mark)
}
