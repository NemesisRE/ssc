package tui

import (
	"errors"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// switches are the options that a form offers without typing. Everything else
// goes into the field for further options.
type switches struct {
	inputs []*input
	raw    []string // how each option is written in the file so far
	more   string   // the options without a switch
}

// newSwitches takes the options with a switch out of more. now are the settings
// in effect, to show what an option that is not set leads to.
func newSwitches(more string, now map[string]string) switches {
	s := switches{inputs: []*input{
		{label: "ForwardAgent", choices: []string{"", "yes", "no"}, note: i18n.T("Use your SSH keys on the target as well. Its administrators can then use them too while you are connected, so turn this on only for hosts you trust.")},
		{label: "Compression", choices: []string{"", "yes", "no"}, note: i18n.T("Compress the connection. Helps on slow lines, slows down fast ones.")},
		{label: "IdentitiesOnly", choices: []string{"", "yes", "no"}, note: i18n.T("Offer only the key file from the config, not every key of the agent. Helps against \"Too many authentication failures\".")},
		{label: "ServerAliveInterval", choices: []string{"", "30", "60", "0"}, note: i18n.T("Send a sign of life every so many seconds, so that firewalls keep an idle connection. 0 turns it off.")},
	}}
	s.raw = make([]string, len(s.inputs))
	var rest []string
	for o := range strings.SplitSeq(more, ";") {
		o = strings.TrimSpace(o)
		key, args := sshconfig.SplitLine(o)
		at := slices.IndexFunc(s.inputs, func(in *input) bool { return strings.EqualFold(in.label, key) })
		if at < 0 || s.raw[at] != "" || len(args) != 1 {
			if o != "" {
				rest = append(rest, o)
			}
			continue
		}
		in, value := s.inputs[at], args[0]
		if i := slices.IndexFunc(in.choices, func(c string) bool { return strings.EqualFold(c, value) }); i >= 0 {
			in.chosen = i
		} else { // such as a socket for ForwardAgent
			in.choices = append(in.choices, value)
			in.chosen = len(in.choices) - 1
		}
		s.raw[at] = o
	}
	for i, in := range s.inputs {
		if s.raw[i] == "" {
			in.hint = now[strings.ToLower(in.label)]
		}
	}
	s.more = strings.Join(rest, "; ")
	return s
}

// join adds the switches to the text of the further options.
func (s switches) join(more string) (string, error) {
	var out []string
	for i, in := range s.inputs {
		value := in.choices[in.chosen]
		if value == "" {
			continue
		}
		for o := range strings.SplitSeq(more, ";") {
			if key, _ := sshconfig.SplitLine(o); strings.EqualFold(key, in.label) {
				return "", errors.New(i18n.Tf("%s has a field of its own", in.label))
			}
		}
		text := in.label + " " + value
		if _, args := sshconfig.SplitLine(s.raw[i]); len(args) == 1 && strings.EqualFold(args[0], value) {
			text = s.raw[i] // unchanged, so leave the line as it is
		}
		out = append(out, text)
	}
	return strings.Join(append(out, more), "; "), nil
}

// choose handles a key for a field with fixed values.
func (f *input) choose(msg tea.KeyPressMsg, name string) bool {
	n := len(f.choices)
	switch {
	case name == "left":
		f.chosen = (f.chosen + n - 1) % n
	case name == "right", msg.Code == tea.KeySpace:
		f.chosen = (f.chosen + 1) % n
	case msg.Code == tea.KeyBackspace, msg.Code == tea.KeyDelete:
		changed := f.chosen != 0
		f.chosen = 0
		return changed
	default:
		return false
	}
	return true
}

// choiceLabel returns the display text of a choice without its selection box.
func (f *input) choiceLabel(c int) string {
	text := f.choices[c]
	switch {
	case f.keeps && c == 0:
		text = unchanged(f.hint)
	case f.keeps && text == "":
		text = i18n.T("not set")
	case text == "":
		if text = i18n.T("not set"); f.hint != "" {
			text += " (" + f.hint + ")"
		}
	}
	return sshconfig.Clean(text)
}

// choiceText names a value, with a mark that also works without colours.
func (f *input) choiceText(c int) string {
	return pickMark(c == f.chosen) + f.choiceLabel(c)
}

// choiceWidths returns the widths of the columns that the values of all fields share.
func (f *form) choiceWidths() []int {
	var out []int
	for _, in := range f.fields {
		if in.locked || in.dropdown {
			continue
		}
		for c := range in.choices {
			if c == len(out) {
				out = append(out, 0)
			}
			out[c] = max(out[c], ansi.StringWidth(in.choiceText(c)))
		}
	}
	return out
}

// choicePieces shows all values of a field, below those of the others.
func (m *model) choicePieces(i int) []draw.Piece {
	in, widths := m.form.fields[i], m.form.choiceWidths()
	out := make([]draw.Piece, 0, 3*len(in.choices))
	for c := range in.choices {
		text := in.choiceText(c)
		look := draw.Dim
		if c == in.chosen {
			if look = draw.Accent; i == m.form.cursor {
				look = draw.OnCursor(draw.Accent.Bold(true))
			}
		}
		click := func() tea.Cmd {
			m.closeDrop(false)
			m.form.cursor, in.chosen = i, c
			if in.onChange != nil {
				in.onChange(in.chosen)
			}
			return m.replan()
		}
		box := pickMark(c == in.chosen)
		out = append(out, draw.Piece{Text: box, Style: look, Click: click}, draw.Piece{Text: strings.TrimPrefix(text, box), Style: look, Click: click}, draw.Piece{Text: strings.Repeat(" ", widths[c]-ansi.StringWidth(text)+2)})
	}
	return out
}
