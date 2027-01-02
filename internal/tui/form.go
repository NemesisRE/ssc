package tui

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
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
	live    bool         // changes apply immediately without a save/replan step
	drop    *formDrop    // open dropdown for a choice or tag suggestion field
	initial []fieldState // field values when the form opened, for discard warnings
	scroll  formScroll
}

type fieldState struct {
	text    string
	chosen  int
	removed bool
}

func (f *form) snapshot() {
	f.initial = make([]fieldState, len(f.fields))
	for i, in := range f.fields {
		f.initial[i] = fieldState{text: in.value(), chosen: in.chosen, removed: in.removed}
	}
}

func (f *form) dirty() bool {
	if f.live || f.step || len(f.initial) != len(f.fields) {
		return false
	}
	for i, in := range f.fields {
		if in.value() != f.initial[i].text || in.chosen != f.initial[i].chosen || in.removed != f.initial[i].removed {
			return true
		}
	}
	return false
}

type formDrop struct {
	field  int
	cursor int
	scroll int
	rows   int // visible at once, 0 for dropMaxRows
}

func (d *formDrop) page() int { return cmp.Or(d.rows, dropMaxRows) }

const (
	dropMaxRows = 6
	optionRows  = 8 // for the many options of ssh, with their titles
)

// input is one line of text.
type input struct {
	label string
	hint  string // shown while the field is empty
	text  []rune
	pos   int

	secret  bool // a password, nobody may read it on the screen
	code    bool // a command, with colours and several lines
	example bool // the hint is a value that the user can take over, not an explanation

	choices   []string // fixed values instead of a text, the first is "not set"
	chosen    int
	dropdown  bool                     // render choices as a compact dropdown instead of inline boxes
	onChange  func(int)                // called immediately when a choice changes
	onPreview func(int)                // called while moving inside a choice dropdown without committing
	onCancel  func()                   // called when closing a dropdown without committing
	suggest   func() []string          // values for autocomplete and the dropdown, tags with commas in between
	one       bool                     // the field takes one of the suggestions, or any other text
	opts      *optionSet               // options of ssh, each with a row in the dropdown
	button    bool                     // saves the form
	note      string                   // explains the field while it is selected
	advice    func(text string) string // points out what is allowed, but maybe not meant
	help      string                   // explains it in the help for the form, if fieldHelp does not
	free      bool                     // a text that can have a ?
	wild      bool                     // a pattern, which can also begin with ?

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

func (f *input) hasDropdown() bool {
	if f.locked {
		return false
	}
	if f.choices != nil && f.dropdown || f.opts != nil {
		return true
	}
	return f.suggest != nil && len(f.suggest()) > 0
}

// offers reports whether → takes over the hint or completes a tag.
func (f *input) offers() bool {
	if f.example && f.hint != "" && len(f.text) == 0 && f.choices == nil && !f.locked {
		return true
	}
	_, suffix := f.tagCompletion()
	return suffix != ""
}

func (f *input) value() string {
	if f.opts != nil {
		return f.opts.value()
	}
	return string(f.text)
}

// touched reports whether the field is more than it was without the user.
func (f *input) touched() bool {
	if f.opts != nil {
		return f.opts.summary() != i18n.T("unchanged")
	}
	return f.value() != ""
}

// tagParts splits a comma-separated tag field into complete preceding tags and
// the trimmed current trailing token.
func (f *input) tagParts() (before []string, current string) {
	val := f.value()
	if head, tail, ok := strings.CutLast(val, ","); ok {
		return splitTags(head), strings.TrimSpace(tail)
	}
	return nil, strings.TrimSpace(val)
}

func (f *input) tagCompletion() (full, suffix string) {
	if f.locked || f.suggest == nil || f.pos != len(f.text) {
		return "", ""
	}
	before, prefix := f.tagParts()
	if f.one {
		before, prefix = nil, f.value()
	}
	if prefix == "" {
		return "", ""
	}
	low := strings.ToLower(prefix)
	for _, c := range f.suggest() {
		if containsFold(before, c) {
			continue
		}
		if len(c) > len(prefix) && strings.HasPrefix(strings.ToLower(c), low) {
			return c, c[len(prefix):]
		}
	}
	return "", ""
}

func (f *input) applyCompletion() {
	full, _ := f.tagCompletion()
	if full == "" {
		return
	}
	next := full
	if before, _ := f.tagParts(); !f.one {
		next = strings.Join(append(before, full), ", ")
	}
	f.text = []rune(next)
	f.pos = len(f.text)
	f.removed = false
}

// take replaces the text with a suggestion.
func (f *input) take(text string) {
	f.text, f.removed = []rune(text), false
	f.pos = len(f.text)
}

func (f *input) hasTag(tag string) bool {
	if f.one {
		return strings.EqualFold(strings.TrimSpace(f.value()), tag)
	}
	return containsFold(splitTags(f.value()), tag)
}

func (f *input) toggleTag(tag string) {
	list := splitTags(f.value())
	if containsFold(list, tag) {
		list = tags.Remove(list, tag)
	} else if next, err := tags.Add(list, tag, true); err == nil {
		list = next
	}
	f.text = []rune(strings.Join(list, ", "))
	f.pos = len(f.text)
	f.removed = false
}

// paste inserts what comes from the clipboard. A command stays as it is: its field shows
// every character, and hostlist.Snippet refuses those that do not belong there.
func (f *input) paste(text string) {
	if f.locked {
		return
	}
	if f.secret {
		f.insert(strings.TrimRight(text, "\r\n"))
		return
	}
	if f.code {
		f.insert(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")))
		return
	}
	f.insert(strings.TrimSpace(sshconfig.Clean(text)))
}

func (f *input) insert(s string) {
	if f.locked || f.choices != nil || f.opts != nil {
		return
	}
	r := []rune(s)
	f.removed = f.removed && len(r) == 0
	f.text = slices.Insert(f.text, f.pos, r...)
	f.pos += len(r)
}

// key edits the text and reports whether it changed.
func (f *input) key(msg tea.KeyPressMsg, name string) bool {
	if f.locked || f.opts != nil {
		return false
	}
	if f.choices != nil {
		if f.dropdown {
			return false
		}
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
		if f.example && f.hint != "" && len(f.text) == 0 && f.choices == nil {
			f.insert(sshconfig.Clean(f.hint))
			return true
		}
		if full, _ := f.tagCompletion(); full != "" {
			f.applyCompletion()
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
	if f.initial == nil {
		if !f.live && !f.step {
			// Some terminals and Zellij keep Ctrl+S for themselves.
			f.fields = append(f.fields, &input{button: true, locked: true})
		}
		f.snapshot()
	}
	m.form, m.menu, m.prompt, m.status = f, nil, nil, ""
	return m.replan()
}

// replan computes the preview for the current values.
func (m *model) replan() tea.Cmd {
	f := m.form
	if f == nil || f.read == nil {
		return nil
	}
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

func (m *model) askDiscard(f *form) {
	backToForm := m.behind(f)
	m.form = nil
	m.openMenu(&menu{
		title:  i18n.T("Discard changes?"),
		dialog: true,
		passes: true,
		back:   backToForm,
		items: []menuItem{
			{label: i18n.T("Cancel"), cancel: true},
			{label: i18n.T("Discard"), run: func() tea.Cmd {
				return m.goBack(f.back)
			}},
		},
	})
}

func (m *model) openDrop(field int) {
	f := m.form
	if f == nil || field < 0 || field >= len(f.fields) {
		return
	}
	in := f.fields[field]
	items := f.dropItems(field)
	if in.locked || len(items) == 0 {
		return
	}
	cursor := 0
	switch {
	case in.opts != nil:
		rows := in.opts.rows()
		cursor = max(1, slices.IndexFunc(rows, func(r optionRow) bool { return r.in != nil && (r.in.chosen != 0 || len(r.in.text) > 0) }))
	case in.choices != nil:
		cursor = in.chosen
	case in.one:
		cursor = max(0, slices.IndexFunc(items, in.hasTag))
	}
	f.drop = &formDrop{field: field, cursor: cursor}
	if in.opts != nil {
		f.drop.rows = optionRows
	}
	ensureDropScroll(f.drop, len(items))
}

func (m *model) closeDrop(commit bool) {
	f := m.form
	if f == nil || f.drop == nil {
		return
	}
	in := f.fields[f.drop.field]
	f.drop = nil
	if in.opts != nil {
		in.opts.tidy(true)
	}
	if !commit && in.onCancel != nil {
		in.onCancel()
	}
}

func (m *model) moveDrop(delta int) {
	f := m.form
	if f == nil || f.drop == nil || delta == 0 {
		return
	}
	d := f.drop
	items := f.dropItems(d.field)
	if len(items) == 0 {
		return
	}
	next := max(0, min(len(items)-1, d.cursor+delta))
	if next == d.cursor {
		return
	}
	d.cursor = next
	ensureDropScroll(d, len(items))
	if in := f.fields[d.field]; in.choices != nil && in.onPreview != nil {
		in.onPreview(d.cursor)
	}
}

func (m *model) formKey(msg tea.KeyPressMsg, name string) tea.Cmd {
	f := m.form
	if f.saving {
		return nil
	}
	if f.drop != nil {
		return m.dropKey(msg, name)
	}
	if m.scrollFormKey(name) {
		return nil
	}
	f.scroll.release()
	if f.live { // no field of it has text, so the letters do the same as in a menu
		name = cmp.Or(map[string]string{"k": "up", "j": "down", "h": "left", "l": "right", "q": "esc"}[name], name)
	}
	cur := f.fields[f.cursor]
	switch name {
	case "esc":
		if f.dirty() {
			m.askDiscard(f)
			return nil
		}
		m.form = nil
		return m.goBack(f.back)
	case "tab", "down", "ctrl+n":
		f.cursor = (f.cursor + 1) % len(f.fields)
	case "shift+tab", "up", "ctrl+p":
		f.cursor = (f.cursor + len(f.fields) - 1) % len(f.fields)
	case "ctrl+s":
		if !f.live {
			return m.saveForm()
		}
	case "enter":
		if cur.button {
			return m.saveForm()
		}
		if cur.hasDropdown() {
			m.openDrop(f.cursor)
			return nil
		}
		if f.step {
			return m.saveForm()
		}
		if !f.live && len(f.fields) > 1 {
			f.cursor = (f.cursor + 1) % len(f.fields)
		}
	default:
		if (cur.choices != nil && cur.dropdown || cur.opts != nil) && !cur.locked && msg.Code == tea.KeySpace {
			m.openDrop(f.cursor)
			return nil
		}
		if cur.opts != nil && msg.Text != "" {
			m.addOption()
			return m.optionKey(msg, name)
		}
		if cur.key(msg, name) {
			if cur.onChange != nil {
				cur.onChange(cur.chosen)
			}
			return m.replan()
		}
	}
	return nil
}

func ensureDropScroll(d *formDrop, total int) {
	if total <= d.page() {
		d.scroll = 0
		return
	}
	if d.cursor < d.scroll {
		d.scroll = d.cursor
	}
	if d.cursor >= d.scroll+d.page() {
		d.scroll = d.cursor - d.page() + 1
	}
	d.scroll = max(0, min(d.scroll, total-d.page()))
}

func (f *form) dropItems(field int) []string {
	in := f.fields[field]
	if in.choices != nil {
		out := make([]string, len(in.choices))
		for i := range in.choices {
			out[i] = in.choiceLabel(i)
		}
		return out
	}
	if in.opts != nil {
		return make([]string, len(in.opts.rows()))
	}
	if in.suggest == nil {
		return nil
	}
	all := in.suggest()
	if !in.one || slices.ContainsFunc(all, in.hasTag) {
		return all
	}
	// What is typed so far narrows a long list down. A value of one's own leaves it as it is.
	low := strings.ToLower(strings.TrimSpace(in.value()))
	var out []string
	for _, s := range all {
		if strings.Contains(strings.ToLower(s), low) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// listKeys are the other names of keys in an open dropdown, as in a menu.
var listKeys = map[string]string{
	"k": "up", "j": "down", "G": "end", "q": "esc",
	"ctrl+u": "pgup", "ctrl+b": "pgup", "ctrl+d": "pgdown", "ctrl+f": "pgdown",
}

func (m *model) dropKey(msg tea.KeyPressMsg, name string) tea.Cmd {
	f := m.form
	d := f.drop
	in := f.fields[d.field]
	if in.opts != nil {
		return m.optionKey(msg, name)
	}
	items := f.dropItems(d.field)
	if !in.one { // there, letters belong to the text
		name = cmp.Or(listKeys[name], name)
	}
	switch name {
	case "pgup":
		m.moveDrop(-dropMaxRows)
	case "pgdown":
		m.moveDrop(dropMaxRows)
	case "home":
		m.moveDrop(-len(items))
	case "end":
		m.moveDrop(len(items))
	case "esc":
		m.closeDrop(false)
	case "tab":
		m.closeDrop(false)
		f.cursor = (f.cursor + 1) % len(f.fields)
	case "shift+tab":
		m.closeDrop(false)
		f.cursor = (f.cursor + len(f.fields) - 1) % len(f.fields)
	case "up", "ctrl+p":
		m.moveDrop(-1)
	case "down", "ctrl+n":
		m.moveDrop(1)
	case "ctrl+s":
		if !f.live {
			m.closeDrop(false)
			return m.saveForm()
		}
	case "enter":
		if in.choices != nil && len(items) > 0 {
			in.chosen = d.cursor
			m.closeDrop(true)
			if in.onChange != nil {
				in.onChange(in.chosen)
			}
			return m.replan()
		}
		m.closeDrop(true)
		if in.one && d.cursor < len(items) {
			in.take(items[d.cursor])
			return m.replan()
		}
	case "space", " ":
		if in.choices != nil && len(items) > 0 {
			in.chosen = d.cursor
			m.closeDrop(true)
			if in.onChange != nil {
				in.onChange(in.chosen)
			}
			return m.replan()
		}
		if in.one && d.cursor < len(items) {
			m.closeDrop(true)
			in.take(items[d.cursor])
			return m.replan()
		}
		if in.suggest != nil && len(items) > 0 {
			in.toggleTag(items[d.cursor])
			return m.replan()
		}
	default:
		if in.one && in.key(msg, name) {
			d.cursor, d.scroll = 0, 0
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
	m.steps.title, m.steps.moved, m.steps.lost = "", moved{}, ""
	var networkChanges, favChanges []edit.FileChange
	labels := watching(m.tagFile, func() {
		networkChanges = watching(m.networks.path, func() {
			favChanges = watching(m.favFile, func() { text = msg.saved() })
		})
	})
	if !m.networks.checking {
		for _, r := range m.networkRows() {
			if _, ok := m.networkResultOf(r.Name); !ok {
				cmd = tea.Batch(cmd, m.checkNetworks(false))
				break
			}
		}
	}
	title := text
	if n := len(msg.result.Changed); n > 0 {
		text += ", " + i18n.Tf("changed hosts: %d", n)
	}
	if !first {
		s := step{title: title, names: msg.plan.Names, changes: slices.Concat(msg.plan.Changes, labels, networkChanges, favChanges), moved: m.steps.moved}
		if m.remember(s); len(s.changes) > 0 && !slices.ContainsFunc(s.changes, edit.FileChange.OfList) {
			text = canUndo(text)
		}
	}
	if len(msg.result.Backups) > 0 {
		text += ", " + i18n.Tf("backup in %s", filepath.Dir(msg.result.Backups[0]))
	}
	m.say(text+m.steps.lost, false)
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

// advice is what the field with the cursor points out about its text.
func (f *form) advice() string {
	if in := f.fields[f.cursor]; in.advice != nil && !in.locked {
		return in.advice(in.value())
	}
	return ""
}

// note explains the field with the cursor, or the option in its open dropdown.
func (f *form) note() string {
	in := f.fields[f.cursor]
	if r, ok := f.optionAt(); ok {
		in = r.in
	}
	return in.note
}

// formLines returns the visible lines, the line of each field in them, and extra
// click zones relative to the form's top-left inner corner.
func (m *model) formLines() (lines []string, at []int, extra []zone) {
	f, width := m.form, m.labelWidth()
	_, _, full, height := m.formArea()
	valueX := width + 4
	valueWidth := max(1, full-width-6)
	lines = append(lines, draw.Heading.Render(m.fit(f.title, full)), "")
	at = make([]int, len(f.fields))
	for i, in := range f.fields {
		at[i] = len(lines)
		mark, label := noMarker, draw.Dim
		if i == f.cursor {
			mark, label = draw.Marker(), draw.Accent
		}
		var value string
		switch {
		case (in.choices != nil && in.dropdown || in.opts != nil) && !in.locked:
			arrow := " ▾"
			if f.drop != nil && f.drop.field == i {
				arrow = " ▴"
			}
			text := ansi.Truncate(in.dropLabel(), max(1, valueWidth-ansi.StringWidth(arrow)), "…") + arrow
			look := draw.Strong
			if i == f.cursor {
				look = draw.OnCursor(draw.Accent.Bold(true))
			}
			value = look.Render(text)
			idx := i
			extra = append(extra, zone{y: at[i], from: valueX, to: full, click: func() tea.Cmd {
				if f.drop != nil && f.drop.field == idx {
					m.closeDrop(false)
					return nil
				}
				m.closeDrop(false)
				f.cursor = idx
				m.openDrop(idx)
				return nil
			}})
		case in.button:
			look := draw.Dim
			if i == f.cursor {
				look = draw.OnCursor(draw.Accent.Bold(true))
			}
			text := "[ " + i18n.T("Save") + " ]"
			value = look.Render(text)
			extra = append(extra, zone{y: at[i], from: valueX, to: valueX + ansi.StringWidth(text), click: func() tea.Cmd {
				m.closeDrop(false)
				if f.cursor = i; f.saving {
					return nil
				}
				return m.saveForm()
			}})
		case in.choices != nil && !in.locked:
			value = draw.Render(m.choicePieces(i), valueWidth)
		case in.hasDropdown():
			arrow := " ▾"
			if f.drop != nil && f.drop.field == i {
				arrow = " ▴"
			}
			rendered := in.render(i == f.cursor, max(1, valueWidth-2))
			arrowLook := draw.Dim
			if i == f.cursor {
				arrowLook = draw.Accent
			}
			arrowFrom := valueX + ansi.StringWidth(rendered)
			value = rendered + arrowLook.Render(arrow)
			idx := i
			extra = append(extra, zone{y: at[i], from: arrowFrom, to: full, click: func() tea.Cmd {
				if f.drop != nil && f.drop.field == idx {
					m.closeDrop(false)
					return nil
				}
				m.closeDrop(false)
				f.cursor = idx
				m.openDrop(idx)
				return nil
			}})
		default:
			value = in.render(i == f.cursor, valueWidth)
		}
		lines = append(lines, label.Render(mark+m.fit(in.label, width)+"  ")+value)

		if f.drop != nil && f.drop.field == i {
			items := f.dropItems(i)
			ensureDropScroll(f.drop, len(items))
			end := min(len(items), f.drop.scroll+f.drop.page())
			indent := strings.Repeat(" ", valueX)
			var options []optionRow
			names := 0
			if in.opts != nil {
				options = in.opts.rows()
				names = in.opts.names(options, max(1, valueWidth-2))
			}
			for idx := f.drop.scroll; idx < end; idx++ {
				rowY := len(lines)
				var selected bool
				var marker string
				if in.choices != nil {
					selected = idx == in.chosen
					marker = radioMark(selected)
				} else {
					selected = in.hasTag(items[idx])
					if in.one || tags.Parse(items[idx]).Scoped {
						marker = radioMark(selected)
					} else {
						marker = pickMark(selected)
					}
				}
				text := ansi.Truncate(marker+sshconfig.Clean(items[idx]), max(1, valueWidth-2), "…")
				look := draw.Dim
				if selected {
					look = draw.Accent
				}
				if idx == f.drop.cursor {
					look = draw.OnCursor(look.Bold(selected))
				}
				row := look.Render(text)
				if in.opts != nil {
					row = options[idx].render(idx == f.drop.cursor, names, max(1, valueWidth-2))
				}
				lines = append(lines, indent+draw.Dim.Render("│ ")+row)
				itemIdx := idx
				extra = append(extra, zone{y: rowY, from: valueX, to: full, click: func() tea.Cmd {
					switch {
					case in.opts != nil:
						o := options[itemIdx].in
						if o == nil { // a title
							return nil
						}
						cmd := m.toOption(o)
						if o.locked || o.choices == nil {
							return cmd
						}
						o.chosen = (o.chosen + 1) % len(o.choices)
					case in.choices != nil:
						in.chosen = itemIdx
						m.closeDrop(true)
						if in.onChange != nil {
							in.onChange(in.chosen)
						}
					case in.one:
						m.closeDrop(true)
						in.take(items[itemIdx])
					default:
						f.drop.cursor = itemIdx
						in.toggleTag(items[itemIdx])
					}
					return m.replan()
				}})
			}
			if len(items) > f.drop.page() {
				hint := ""
				if f.drop.scroll > 0 {
					hint += "↑ "
				}
				if end < len(items) {
					hint += "↓ "
				}
				hint = strings.TrimSpace(hint)
				lines = append(lines, indent+draw.Faint.Render("│ "+hint))
			}
		}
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
	case f.err != "" && (!f.step && f.then == nil || f.fields[f.cursor].button || f.fields[f.cursor].touched()): // a form that leads on explains an empty field first
		wrap(f.err, draw.Dim)
	case f.advice() != "":
		wrap(f.advice(), draw.Warn)
	case f.note() != "":
		wrap(f.note(), draw.Dim)
	case f.info != "":
		wrap(f.info, draw.Dim)
	}
	head, widest := len(lines), 0
	config := map[int][]draw.Piece{} // rendered as soon as the widest line is known
	show := func(rows [][]draw.Piece) {
		for _, l := range rows {
			widest = max(widest, draw.Width(l))
			config[len(lines)] = l
			lines = append(lines, "")
		}
	}
	if f.preview != nil && f.err == "" {
		if f.preview.Note != "" {
			wrap(f.preview.Note, draw.Heading)
		}
		lines = append(lines, "")
		head = len(lines)
		if f.preview.ShowDiff && len(f.preview.Changes) > 0 {
			for _, c := range f.preview.Changes {
				wrap(i18n.Tf("Entry in %s:", c.Path), draw.Heading)
				show(draw.Diff(c.Diff()))
			}
		} else {
			var files []string
			for _, c := range f.preview.Changes {
				files = append(files, c.Path)
			}
			if len(files) > 0 {
				wrap(i18n.Tf("Entry in %s:", strings.Join(files, ", ")), draw.Heading)
				head = len(lines)
			}
			rows := draw.Preview(f.preview, draw.Good, full-len(noMarker))
			if changed := f.preview.BlockDiff(); len(changed) > 0 {
				rows = draw.Diff(changed)
			}
			show(rows)
		}
	}
	room := full - len(noMarker)
	f.scroll.over = max(0, widest-room)
	if len(config) > 0 { // while a value is wrong, there is no preview
		f.scroll.side = min(f.scroll.side, f.scroll.over)
	}
	for i, l := range config {
		lines[i] = noMarker + ansi.Truncate(ansi.TruncateLeft(draw.RenderRow(l, f.scroll.side+room), f.scroll.side, ""), room, "…")
	}
	around := at[f.cursor] - height/2
	if d := f.drop; d != nil { // opening it moves the form only if the selected row would be hidden
		around = max(around, at[d.field]+1+d.cursor-d.scroll-height+2)
	}
	lines, move := f.scroll.fit(lines, head, height, around)
	for i := range at {
		at[i] = move(at[i])
	}
	for i := range extra {
		extra[i].y = move(extra[i].y)
	}
	return lines, at, extra
}

func (f *input) render(focus bool, width int) string {
	if f.secret {
		hidden := *f
		hidden.secret, hidden.text = false, []rune(strings.Repeat("•", len(f.text)))
		return hidden.render(focus, width)
	}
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
		if f.suggest != nil && !f.one {
			pieces := formTagPieces(splitTags(f.value()), width)
			return draw.Render(pieces, draw.Width(pieces))
		}
		return draw.Strong.Render(ansi.Truncate(sshconfig.Clean(f.value()), width, "…"))
	}
	// Keep the cursor visible in a long text.
	from := max(0, f.pos-width+1)
	before := sshconfig.Clean(string(f.text[from:f.pos]))
	under, after, ghost := " ", "", ""
	if f.pos < len(f.text) {
		under = sshconfig.Clean(string(f.text[f.pos]))
		after = ansi.Truncate(sshconfig.Clean(string(f.text[f.pos+1:])), max(0, width-ansi.StringWidth(before)-1), "")
	} else if len(f.text) > 0 {
		if _, suffix := f.tagCompletion(); suffix != "" {
			r, size := utf8.DecodeRuneInString(suffix)
			under = sshconfig.Clean(string(r))
			ghost = ansi.Truncate(sshconfig.Clean(suffix[size:]), max(0, width-ansi.StringWidth(before)-ansi.StringWidth(under)), "…")
		}
	}
	out := draw.Strong.Render(before) + draw.Selected.Render(under) + draw.Strong.Render(after)
	if len(f.text) == 0 {
		out += draw.Faint.Render(ansi.Truncate(sshconfig.Clean(f.hint), width-1, "…"))
	} else if ghost != "" {
		out += draw.Faint.Render(ghost)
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
	lines, _, _ := m.formLines()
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
	_, at, extra := m.formLines()
	left, top, width, height := m.formArea()
	var out []zone
	for _, z := range extra {
		if z.y < 0 || z.y >= height {
			continue
		}
		z.y += top
		z.from += left
		z.to += left
		out = append(out, z)
	}
	for i, y := range at {
		if y < 0 || y >= height {
			continue
		}
		if in := m.form.fields[i]; in.choices != nil && !in.dropdown && !in.locked {
			out = append(out, m.zonesOf(strip{x: left + m.labelWidth() + 4, y: top + y, pieces: m.choicePieces(i)})...)
		}
		idx := i
		out = append(out, zone{y: top + y, from: left, to: left + width, click: func() tea.Cmd {
			m.closeDrop(false)
			m.form.cursor = idx
			m.form.scroll.release()
			return nil
		}})
	}
	return out
}
