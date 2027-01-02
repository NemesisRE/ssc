package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// newOptionList is a field for any options of ssh. Its dropdown has a line for each, and
// one for the next. text separates them with semicolons, as edit.Entry does.
func newOptionList(text string) *input {
	in := &input{label: i18n.T("Further options"), list: true, note: i18n.T("One option per line, such as ConnectTimeout 10. Ctrl+U empties a line, and an empty line goes away.")}
	in.insertLines(0, text)
	in.was = in.value()
	return in
}

func (f *input) listValue() string {
	var out []string
	for _, l := range f.lines {
		if text := strings.TrimSpace(l.value()); text != "" {
			out = append(out, text)
		}
	}
	return strings.Join(out, "; ")
}

func (f *input) blank(line int) bool { return strings.TrimSpace(f.lines[line].value()) == "" }

// tidy removes the empty lines except for one at the end, and returns where a line is now.
func (f *input) tidy(line int) int {
	at := -1
	var left []*input
	for i, l := range f.lines {
		if f.blank(i) {
			continue
		}
		if i == line {
			at = len(left)
		}
		left = append(left, l)
	}
	if at < 0 {
		at = len(left)
	}
	left = append(left, nextLine(len(left)))
	f.lines = left
	return at
}

// nextLine is the empty line below n options. Only the first one needs an example.
func nextLine(n int) *input {
	if n == 0 {
		return newExample("", "ConnectTimeout 10", "")
	}
	return newInput("", i18n.T("next option"), "")
}

// insertLines adds text at the cursor of a line. Several options, such as from a config file,
// get a line each. The result is the line with the cursor.
func (f *input) insertLines(line int, text string) int {
	if len(f.lines) == 0 {
		f.tidy(0)
	}
	separator := func(r rune) bool { return r == ';' || r == '\n' || r == '\r' }
	var parts []string
	for part := range strings.FieldsFuncSeq(text, separator) {
		part = sshconfig.Clean(strings.ReplaceAll(strings.TrimSpace(part), "\t", " "))
		if part != "" && part[0] != '#' {
			parts = append(parts, part)
		}
	}
	for _, part := range parts {
		if !f.blank(line) && (len(parts) > 1 || strings.IndexFunc(text, separator) == 0) {
			line++
			f.lines = slices.Insert(f.lines, line, newInput("", "", ""))
		}
		f.lines[line].insert(part)
	}
	return f.tidy(line)
}

// openLines opens the field at the line for the next option.
func (m *model) openLines() *formDrop {
	m.openDrop(m.form.cursor)
	d := m.form.drop
	d.cursor = len(m.form.fields[d.field].lines) - 1
	return d
}

// linesKey handles the keys in the open dropdown of a list.
func (m *model) linesKey(msg tea.KeyPressMsg, name string) tea.Cmd {
	f := m.form
	d, in := f.drop, f.fields[f.drop.field]
	move := func(delta int) {
		d.cursor = in.tidy(max(0, min(len(in.lines)-1, d.cursor+delta)))
	}
	switch {
	case name == "esc", name == "enter" && in.blank(d.cursor):
		m.closeDrop(true)
	case name == "tab":
		m.closeDrop(true)
		f.cursor = (f.cursor + 1) % len(f.fields)
	case name == "shift+tab":
		m.closeDrop(true)
		f.cursor = (f.cursor + len(f.fields) - 1) % len(f.fields)
	case name == "ctrl+s":
		m.closeDrop(true)
		return m.saveForm()
	case name == "up", name == "ctrl+p":
		move(-1)
	case name == "down", name == "ctrl+n":
		move(1)
	case name == "pgup":
		move(-dropMaxRows)
	case name == "pgdown":
		move(dropMaxRows)
	case msg.Text == ";" && in.blank(d.cursor):
	case name == "enter", msg.Text == ";":
		if d.cursor++; !in.blank(d.cursor) {
			in.lines = slices.Insert(in.lines, d.cursor, newInput("", "", ""))
		}
	case in.blank(d.cursor) && d.cursor > 0 && msg.Code == tea.KeyBackspace:
		move(-1)
	case in.lines[d.cursor].key(msg, name):
		if last := len(in.lines) - 1; !in.blank(last) {
			in.lines = append(in.lines, nextLine(last+1))
		}
		return m.replan()
	}
	return nil
}
