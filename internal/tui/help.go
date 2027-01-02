package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// fieldHelp explains the fields that several forms have, by their label. What only counts
// for one form is in the help or the note of the field.
func fieldHelp() map[string]string {
	address := i18n.T("The name in DNS or the IP address that ssh connects to.")
	listens := i18n.T("The tunnel opens it on your computer, and your programs connect to it.")
	return map[string]string{
		i18n.T("Full name or IP"):                  address,
		i18n.T("Address"):                          address,
		i18n.T("Full name"):                        i18n.T("The name that everybody types after ssh."),
		i18n.T("Short name"):                       i18n.T("What you type after ssh, such as web03. Empty takes what ssc suggests."),
		i18n.T("Aliases"):                          i18n.T("More names for the same host, with spaces in between."),
		i18n.T("Jump host"):                        i18n.T("The connection goes through this host. Enter shows those that ssc knows, any other name works, too."),
		i18n.T("User"):                             i18n.T("The name for the login on the host."),
		i18n.T("Port"):                             i18n.T("The port of the SSH server, usually 22."),
		i18n.T("Key file"):                         i18n.T("The private key for the login. Enter shows those in ~/.ssh."),
		i18n.T("Tags"):                             i18n.T("Words of your own, to find and group hosts. The search finds them with tag=prod."),
		i18n.T("Pattern"):                          i18n.T("The names that the settings are for, as somebody types them after ssh. * stands for any text, ? for one character, and ! in front makes an exception. In this field, ? is text."),
		i18n.T("Name"):                             i18n.T("You recognize it by this name in ssc."),
		i18n.T("Description"):                      i18n.T("What it does, in a few words."),
		i18n.T("Port on your computer"):            listens,
		i18n.T("Local port"):                       listens,
		i18n.T("Port on the target"):               i18n.T("The tunnel opens it on the target, and programs there connect to it."),
		i18n.T("Service, seen from the target"):    i18n.T("The host and port that the target connects to. There, localhost is the target itself."),
		i18n.T("Service, seen from your computer"): i18n.T("The host and port that your computer connects to. Here, localhost is your computer."),
		i18n.T("Theme"):                            i18n.T("How frames and tabs look. ssc shows each one while you move through the list."),
		i18n.T("Colors"):                           i18n.T("ssc shows each color scheme while you move through the list."),
		i18n.T("Language"):                         i18n.T("The language of ssc. The names of options and commands stay the same."),
	}
}

// helpText explains a field in the help for its form.
func (f *input) helpText(known map[string]string) string {
	if f.opts != nil {
		return i18n.T("All options of ssh without a field of their own, in groups. Enter opens them. Those with a few fixed values are always there. Space goes through the values, and e edits one that can also be something else, such as a time. You can also add any other option: type it while the field is closed, or in the last line, which G leads to. Enter goes on with the next one, and Ctrl+U empties a line to remove it. Several lines from another config can be pasted at once.")
	}
	parts := []string{f.help}
	if f.help == "" {
		parts[0] = known[f.label]
	}
	if f.note != "" {
		parts = append(parts, f.note)
	}
	text := strings.TrimSpace(strings.Join(parts, " "))
	if example := sshconfig.Clean(f.hint); f.example && example != "" && !f.locked && !strings.Contains(text, example) {
		text += " " + i18n.Tf("Example: %s", example)
	}
	return text
}

// asksHelp reports whether ? opens the help, and is not text for the current field.
func (f *form) asksHelp() bool {
	in := f.fields[f.cursor]
	if f.drop != nil {
		in = f.fields[f.drop.field]
	}
	if r, ok := f.optionAt(); ok {
		in = r.in
	}
	switch {
	case f.saving:
		return false
	case in.choices != nil, in.opts != nil, in.locked:
		return true
	case in.secret, in.wild:
		return false
	case in.code, in.free:
		return len(in.text) == 0 // none of them begins with it
	}
	return true
}

// behind stands for a form while something else is open. Esc leads back to it.
func (m *model) behind(f *form) *menu {
	return &menu{back: f.back, open: func() tea.Cmd {
		m.menu, m.form = nil, f
		return m.replan() // the preview may have come meanwhile
	}}
}

// openHelp explains the form: first the current field, then the others and the keys.
func (m *model) openHelp(f *form) {
	back := m.behind(f)
	m.form = nil
	m.openMenu(m.helpMenu(f, back))
}

func (m *model) helpMenu(f *form, back *menu) *menu {
	d := &menu{title: i18n.Tf("Help: %s", f.title), info: true, back: back}
	d.resize = func() *menu { return m.helpMenu(f, back) }
	d.other = func(name string) (tea.Cmd, bool) {
		if name == "?" || name == "enter" {
			return m.closeMenu(), true
		}
		return nil, false
	}
	width := max(1, min(formWidth, m.width-6))
	line := func(pieces ...draw.Piece) {
		d.items = append(d.items, menuItem{heading: true, pieces: append(pieces, draw.Piece{})})
	}
	title := func(text string) {
		if len(d.items) > 0 {
			line()
		}
		line(draw.Piece{Text: ansi.Truncate(text, width, "…"), Style: draw.Heading})
	}
	known, keys := fieldHelp(), f.helpKeys()
	names := 0
	for _, in := range f.fields {
		names = max(names, ansi.StringWidth(in.label))
	}
	for _, k := range keys {
		names = max(names, ansi.StringWidth(k[0]))
	}
	names += 2
	below := names > width/2
	if below {
		names = len(draw.ConfigIndent)
	}
	// table writes names and what they mean in two columns, or below each other if the
	// window is too narrow for that.
	table := func(rows [][2]string) {
		for _, r := range rows {
			name := draw.Pad(r[0], names)
			if below {
				line(draw.Piece{Text: ansi.Truncate(r[0], width, "…"), Style: draw.Accent})
				name = draw.ConfigIndent
			}
			for _, text := range draw.WrapWords(r[1], max(1, width-names)) {
				line(draw.Piece{Text: name, Style: draw.Accent}, draw.Piece{Text: text, Style: draw.Base})
				name = strings.Repeat(" ", names)
			}
		}
	}

	var current, others [][2]string
	for i, in := range f.fields {
		text := in.helpText(known)
		switch {
		case in.button || text == "":
		case i == f.cursor:
			current = append(current, [2]string{in.label, text})
		default:
			others = append(others, [2]string{in.label, text})
		}
	}
	if f.info != "" {
		for _, text := range draw.WrapWords(f.info, width) {
			line(draw.Piece{Text: text, Style: draw.Dim})
		}
	}
	if len(current) > 0 {
		title(i18n.T("This field"))
		table(current)
	}
	if len(others) > 0 {
		title(i18n.T("The other fields"))
		table(others)
	}
	title(i18n.T("Keys"))
	table(keys)
	return d
}

// helpKeys are the keys that work in the form.
func (f *form) helpKeys() [][2]string {
	var out [][2]string
	add := func(on bool, key, text string) {
		if on {
			out = append(out, [2]string{key, text})
		}
	}
	some := func(is func(*input) bool) bool {
		for _, in := range f.fields {
			if !in.locked && is(in) {
				return true
			}
		}
		return false
	}
	ctrl, shift := i18n.T("Ctrl"), i18n.T("Shift")
	text := some(func(in *input) bool { return in.choices == nil && in.opts == nil })
	several := len(f.fields) > 1
	add(!f.live && !f.step, ctrl+"+S", i18n.T("save, as the button below the fields does"))
	add(several, i18n.T("Tab")+" ↓", i18n.T("next field"))
	add(several, shift+"+"+i18n.T("Tab")+" ↑", i18n.T("field before"))
	switch {
	case f.step:
		add(true, i18n.T("Enter"), i18n.T("continue"))
	case some((*input).hasDropdown):
		add(true, i18n.T("Enter"), i18n.T("open the list of a field with ▾, otherwise next field"))
	default:
		add(several && !f.live, i18n.T("Enter"), i18n.T("next field"))
	}
	add(some(func(in *input) bool { return in.choices != nil || in.opts != nil }), i18n.T("Space"), i18n.T("change a fixed value, or open its list"))
	add(some(func(in *input) bool { return in.example }), "→", i18n.T("take over the pale example in an empty field"))
	add(some(func(in *input) bool { return in.removes }), i18n.T("Backspace"), i18n.T("in an empty field, remove the value from all hosts"))
	add(text, ctrl+"+U", i18n.T("empty the field"))
	add(text, ctrl+"+W", i18n.T("delete a word"))
	add(f.read != nil && !f.step, shift+"+↑ ↓", i18n.T("scroll the preview"))
	switch {
	case f.live:
		add(true, i18n.T("Esc"), i18n.T("close, everything is saved already"))
	case f.step:
		add(true, i18n.T("Esc"), i18n.T("one step back"))
	default:
		add(true, i18n.T("Esc"), i18n.T("cancel, ssc asks first if you have changed something"))
	}
	add(true, "?", i18n.T("open and close this help, unless it is text in the field"))
	return out
}
