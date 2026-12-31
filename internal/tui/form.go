package tui

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// form asks for several values and shows what they lead to in the SSH config.
type form struct {
	title  string
	info   string
	fields []*input
	cursor int
	back   *menu // where it was opened, Esc leads there

	// read takes the current values and returns what to do with them. That runs in
	// the background, so it must not look at the fields any more.
	read func() func() (*edit.Plan, error)
	show func(*edit.Plan) // optional, looks at a new preview
	// saved is called with the new config in place and returns what to say.
	saved func() string
	// then replaces saving: the form closes and the change goes on from there.
	then func() tea.Cmd
	step bool // Enter goes on and Esc goes back, instead of saving and cancelling

	seq     int // number of the last change, to ignore late answers
	preview *edit.Plan
	err     string
	failed  bool // err is the answer to saving, not only a hint while typing
	saving  bool
}

// input is one line of text.
type input struct {
	label string
	hint  string // shown while the field is empty
	text  []rune
	pos   int

	code    bool // a command, with colours and several lines
	example bool // the hint is a value that the user can take over, not an explanation

	choices []string // fixed values instead of a text, the first is "not set"
	chosen  int
	note    string // explains the field while it is selected

	// In a form for several hosts an empty field changes nothing.
	removes bool // Backspace in the empty field removes the value from all of them
	removed bool
	keeps   bool // the first of the choices is "unchanged"
	locked  bool // values differ across selected hosts, so editing is prevented
}

func newInput(label, hint, value string) *input {
	r := []rune(value)
	return &input{label: label, hint: hint, text: r, pos: len(r)}
}

// newExample is a field whose hint is a value that the user can take over.
func newExample(label, example, value string) *input {
	in := newInput(label, example, value)
	in.example = true
	return in
}

// offers reports whether → takes over the hint.
func (f *input) offers() bool {
	return f.example && f.hint != "" && len(f.text) == 0 && f.choices == nil
}

func (f *input) value() string { return string(f.text) }

// paste inserts what comes from the clipboard. A command stays as it is: its field shows
// every character, and hostlist.Snippet refuses those that do not belong there.
func (f *input) paste(text string) {
	if f.locked {
		return
	}
	if f.code {
		f.insert(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")))
		return
	}
	f.insert(strings.TrimSpace(sshconfig.Clean(text)))
}

func (f *input) insert(s string) {
	if f.locked || f.choices != nil {
		return
	}
	r := []rune(s)
	f.removed = f.removed && len(r) == 0
	f.text = slices.Insert(f.text, f.pos, r...)
	f.pos += len(r)
}

// key edits the text and reports whether it changed.
func (f *input) key(msg tea.KeyPressMsg, name string) bool {
	if f.locked {
		return false
	}
	if f.choices != nil {
		return f.choose(msg, name)
	}
	if f.code && slices.Contains(newLineKeys, name) {
		f.insert("\n")
		return true
	}
	// Terminals report these keys in several ways, for example with Shift or with
	// a text. Only the code is always the same.
	switch {
	case msg.Code == tea.KeyBackspace && msg.Mod&(tea.ModAlt|tea.ModCtrl) != 0:
		name = "ctrl+w"
	case msg.Code == tea.KeyBackspace, name == "ctrl+h":
		name = "backspace"
	case msg.Code == tea.KeyDelete:
		name = "delete"
	}
	if f.removes && len(f.text) == 0 && (name == "backspace" || name == "delete") {
		f.removed = !f.removed
		return true
	}
	switch name {
	case "left":
		f.pos = max(0, f.pos-1)
	case "right":
		if f.offers() {
			f.insert(sshconfig.Clean(f.hint))
			return true
		}
		f.pos = min(len(f.text), f.pos+1)
	case "home":
		f.pos = 0
	case "end":
		f.pos = len(f.text)
	case "backspace":
		if f.pos > 0 {
			f.text = slices.Delete(f.text, f.pos-1, f.pos)
			f.pos--
			return true
		}
	case "delete":
		if f.pos < len(f.text) {
			f.text = slices.Delete(f.text, f.pos, f.pos+1)
			return true
		}
	case "ctrl+w":
		from := f.pos
		for from > 0 && !isWord(f.text[from-1]) {
			from--
		}
		for from > 0 && isWord(f.text[from-1]) {
			from--
		}
		changed := from < f.pos
		f.text, f.pos = slices.Delete(f.text, from, f.pos), from
		return changed
	case "ctrl+u":
		f.text, f.pos = nil, 0
		return true
	default:
		text := strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return -1
		}, msg.Text)
		if text != "" {
			f.insert(text)
			return true
		}
	}
	return false
}

// newLineKeys start a new line in a command. Every terminal knows the first one, some use
// the others for themselves.
var newLineKeys = []string{"ctrl+j", "alt+enter", "shift+enter"}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

type (
	planMsg struct {
		form *form
		seq  int
		plan *edit.Plan
		err  error
	}
	appliedMsg struct {
		form   *form // nil for a change without a form
		plan   *edit.Plan
		result *edit.Result
		err    error
		saved  func() string
	}
)

func (m *model) openForm(f *form) tea.Cmd {
	m.form, m.menu, m.prompt, m.status = f, nil, nil, ""
	return m.replan()
}

// replan computes the preview for the current values.
func (m *model) replan() tea.Cmd {
	f := m.form
	f.seq++
	seq, plan := f.seq, f.read()
	return func() tea.Msg {
		p, err := plan()
		return planMsg{form: f, seq: seq, plan: p, err: err}
	}
}

func (m *model) planned(msg planMsg) {
	f := m.form
	if f == nil || msg.form != f || msg.seq != f.seq || f.saving {
		return
	}
	f.preview, f.err, f.failed = msg.plan, "", false
	if msg.err != nil {
		f.err = msg.err.Error()
	} else if f.show != nil {
		f.show(msg.plan)
	}
}

func (m *model) formKey(msg tea.KeyPressMsg, name string) tea.Cmd {
	f := m.form
	if f.saving {
		return nil
	}
	switch name {
	case "esc":
		m.form = nil
		return m.goBack(f.back)
	case "tab", "down", "ctrl+n":
		f.cursor = (f.cursor + 1) % len(f.fields)
	case "shift+tab", "up", "ctrl+p":
		f.cursor = (f.cursor + len(f.fields) - 1) % len(f.fields)
	case "enter":
		return m.saveForm()
	default:
		if f.fields[f.cursor].key(msg, name) {
			return m.replan()
		}
	}
	return nil
}

func (m *model) saveForm() tea.Cmd {
	f := m.form
	if f.then != nil {
		if _, err := f.read()(); err != nil {
			f.err, f.failed = oneLine(err.Error()), true
			return nil
		}
		m.form = nil
		return f.then()
	}
	f.saving = true
	f.err = ""
	plan, saved, editor := f.read(), f.saved, m.editor()
	return func() tea.Msg {
		p, err := plan()
		if err != nil {
			return appliedMsg{form: f, err: err}
		}
		result, err := m.writing.apply(m.ctx, editor, p)
		return appliedMsg{form: f, plan: p, result: result, err: err, saved: saved}
	}
}

// apply makes a change that has been confirmed in a menu.
func (m *model) apply(p *edit.Plan, saved func() string) tea.Cmd {
	editor := m.editor()
	return func() tea.Msg {
		result, err := m.writing.apply(m.ctx, editor, p)
		return appliedMsg{plan: p, result: result, err: err, saved: saved}
	}
}

func (m *model) applied(msg appliedMsg) tea.Cmd {
	if msg.err != nil {
		text := oneLine(msg.err.Error())
		if msg.form != nil && msg.form == m.form {
			m.form.saving, m.form.err, m.form.failed = false, text, true
			return nil
		}
		m.say(text, true)
		if m.survey == nil { // the first config could not be created
			m.loadErr = msg.err
			return tea.Quit
		}
		return nil
	}
	if f := msg.form; f != nil && f == m.form {
		if f.show != nil {
			f.show(msg.plan)
		}
		m.form = nil
	}
	first := m.survey == nil // without a config, there would be nothing to go back to
	cmd := m.loaded(surveyMsg{survey: msg.result.Survey})
	var text string
	m.steps.title = ""
	var vpnChanges []edit.FileChange
	labels := watching(m.tagFile, func() {
		vpnChanges = watching(m.vpns.path, func() { text = msg.saved() })
	})
	if !m.vpns.checking {
		for _, r := range m.vpnRows() {
			if _, ok := m.vpnResultOf(r.Name); !ok {
				cmd = tea.Batch(cmd, m.checkVPNs(false))
				break
			}
		}
	}
	title := text
	if n := len(msg.result.Changed); n > 0 {
		text += ", " + i18n.Tf("changed hosts: %d", n)
	}
	if !first {
		s := step{title: title, names: msg.plan.Names, changes: slices.Concat(msg.plan.Changes, labels, vpnChanges)}
		if m.remember(s); len(s.changes) > 0 && !slices.ContainsFunc(s.changes, edit.FileChange.OfList) {
			text = canUndo(text)
		}
	}
	if len(msg.result.Backups) > 0 {
		text += ", " + i18n.Tf("backup in %s", filepath.Dir(msg.result.Backups[0]))
	}
	m.say(text, false)
	return cmd
}

// labelWidth leaves at least half of a narrow window to the values.
func (m *model) labelWidth() int {
	width := 0
	for _, in := range m.form.fields {
		width = max(width, ansi.StringWidth(in.label))
	}
	_, _, full, _ := m.formArea()
	return min(width, full/2-4)
}

// formLines returns the visible lines and the line of each field in them.
func (m *model) formLines() (lines []string, at []int) {
	f, width := m.form, m.labelWidth()
	_, _, full, height := m.formArea()
	lines = append(lines, draw.Heading.Render(m.fit(f.title, full)), "")
	at = make([]int, len(f.fields))
	for i, in := range f.fields {
		at[i] = len(lines)
		mark, label := noMarker, draw.Dim
		if i == f.cursor {
			mark, label = draw.Marker(), draw.Accent
		}
		value := in.render(i == f.cursor, full-width-6)
		if in.choices != nil && !in.locked {
			value = draw.Render(m.choicePieces(i), full-width-6)
		}
		lines = append(lines, label.Render(mark+m.fit(in.label, width)+"  ")+value)
	}
	wrap := func(text string, look lipgloss.Style) {
		// Paths break between folders, not at a hyphen within a file name.
		const hyphen = "\u2011"
		text = strings.ReplaceAll(sshconfig.Clean(oneLine(text)), "-", hyphen)
		for l := range strings.SplitSeq(lipgloss.Wrap(text, full-4, `/\`), "\n") {
			lines = append(lines, look.Render(noMarker+strings.ReplaceAll(l, hyphen, "-")))
		}
	}
	lines = append(lines, "")
	switch {
	case f.saving:
		wrap(i18n.T("Saving and checking all hosts …"), draw.Heading)
	case f.err != "" && f.failed:
		wrap(f.err, draw.Bad)
	case f.err != "" && (!f.step || f.fields[f.cursor].value() != ""): // a step explains an empty field first
		wrap(f.err, draw.Dim)
	case f.fields[f.cursor].note != "":
		wrap(f.fields[f.cursor].note, draw.Dim)
	case f.info != "":
		wrap(f.info, draw.Dim)
	}
	if f.preview != nil && f.err == "" {
		if f.preview.Note != "" {
			wrap(f.preview.Note, draw.Heading)
		}
		lines = append(lines, "")
		if f.preview.ShowDiff && len(f.preview.Changes) > 0 {
			for _, c := range f.preview.Changes {
				wrap(i18n.Tf("Entry in %s:", c.Path), draw.Heading)
				for _, l := range draw.Diff(c.Diff()) {
					lines = append(lines, noMarker+ansi.Truncate(draw.RenderRow(l, full-len(noMarker)), full-len(noMarker), "…"))
				}
			}
		} else {
			var files []string
			for _, c := range f.preview.Changes {
				files = append(files, c.Path)
			}
			if len(files) > 0 {
				wrap(i18n.Tf("Entry in %s:", strings.Join(files, ", ")), draw.Heading)
			}
			rows := draw.Preview(f.preview, draw.Good, full-len(noMarker))
			if changed := f.preview.BlockDiff(); len(changed) > 0 {
				rows = draw.Diff(changed)
			}
			for _, l := range rows {
				lines = append(lines, noMarker+ansi.Truncate(draw.RenderRow(l, full-len(noMarker)), full-len(noMarker), "…"))
			}
		}
	}
	// A low window shows the part around the current field.
	if from := min(at[f.cursor]-height/2, len(lines)-height); from > 0 {
		lines = lines[from:]
		for i := range at {
			at[i] -= from
		}
	}
	return lines[:min(len(lines), height)], at
}

func (f *input) render(focus bool, width int) string {
	if f.locked {
		return draw.Faint.Render(ansi.Truncate(sshconfig.Clean(f.hint), width, "…"))
	}
	if f.removed {
		text := " "
		if !focus {
			text = ""
		}
		return draw.Selected.Render(text) + draw.Strong.Render(ansi.Truncate(i18n.T("remove the value"), width-1, "…"))
	}
	if f.code && len(f.text) > 0 {
		return f.renderCode(focus, width)
	}
	if !focus {
		if len(f.text) == 0 {
			return draw.Faint.Render(ansi.Truncate(sshconfig.Clean(f.hint), width, "…"))
		}
		return draw.Strong.Render(ansi.Truncate(sshconfig.Clean(f.value()), width, "…"))
	}
	// Keep the cursor visible in a long text.
	from := max(0, f.pos-width+1)
	before := sshconfig.Clean(string(f.text[from:f.pos]))
	under, after := " ", ""
	if f.pos < len(f.text) {
		under = sshconfig.Clean(string(f.text[f.pos]))
		after = ansi.Truncate(sshconfig.Clean(string(f.text[f.pos+1:])), max(0, width-ansi.StringWidth(before)-1), "")
	}
	out := draw.Strong.Render(before) + draw.Selected.Render(under) + draw.Strong.Render(after)
	if len(f.text) == 0 {
		out += draw.Faint.Render(ansi.Truncate(sshconfig.Clean(f.hint), width-1, "…"))
	}
	return out
}

// renderCode shows a command in one line. A mark stands for the end of each of its lines.
func (f *input) renderCode(focus bool, width int) string {
	pieces := draw.ShellRunes(f.text)
	if !focus {
		return ansi.Truncate(draw.Render(pieces, draw.Width(pieces)), width, "…")
	}
	pieces = append(pieces, draw.Piece{Text: " "})
	pieces[f.pos].Style = draw.Selected
	from := f.pos
	for used := draw.Width(pieces[f.pos : f.pos+1]); from > 0; from-- { // the cursor stays visible
		if used += draw.Width(pieces[from-1 : from]); used > width {
			break
		}
	}
	return draw.Render(pieces[from:], width)
}

// A form always has the same size, so that it stays where it is while its preview
// changes. A small window makes it smaller.
const (
	formWidth  = 90
	formHeight = 28
)

// formArea is the part of the screen inside the frame of a form.
func (m *model) formArea() (x, y, width, height int) {
	width, height = max(1, min(formWidth, m.width-4)), max(1, min(formHeight, m.height-3))
	return (m.width - width) / 2, (m.height - 1 - height) / 2, width, height
}

func (m *model) renderForm(screen string) string {
	lines, _ := m.formLines()
	x, y, width, height := m.formArea()
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = draw.OnPanel(draw.Pad(lines[i], width))
	}
	return draw.Overlay(screen, lines, x-2, y-1, m.width, m.height)
}

func (m *model) formZones() []zone {
	_, at := m.formLines()
	left, top, width, height := m.formArea()
	var out []zone
	for i, y := range at {
		if y < 0 || y >= height {
			continue
		}
		if m.form.fields[i].choices != nil && !m.form.fields[i].locked {
			out = append(out, m.zonesOf(strip{x: left + m.labelWidth() + 4, y: top + y, pieces: m.choicePieces(i)})...)
		}
		out = append(out, zone{y: top + y, from: left, to: left + width, click: func() tea.Cmd { m.form.cursor = i; return nil }})
	}
	return out
}
