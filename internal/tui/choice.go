package tui

import (
	"errors"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// switches are the options that a form offers without typing. Everything else
// goes into the field for further options.
type switches struct {
	inputs []*input
	fields []*input // what the form shows: the options with yes and no share one field
	raw    []string // how each option is written in the file so far
	more   string   // the options without a switch
}

// yesNoNotes explains the options in sshconfig.YesNo.
func yesNoNotes() map[string]string {
	return map[string]string{
		"ForwardAgent":                     i18n.T("Use your SSH keys on the target as well. Its administrators can then use them too while you are connected, so turn this on only for hosts you trust."),
		"IdentitiesOnly":                   i18n.T("Offer only the key file from the config, not every key of the agent. Helps against \"Too many authentication failures\"."),
		"Compression":                      i18n.T("Compress the connection. Helps on slow lines, slows down fast ones."),
		"TCPKeepAlive":                     i18n.T("Let the system check whether the other side is still there."),
		"EnableEscapeCommandline":          i18n.T("Allow ~C in a session, for example to add a tunnel while you are connected."),
		"PubkeyAuthentication":             i18n.T("Log in with SSH keys."),
		"PasswordAuthentication":           i18n.T("Log in with a password."),
		"KbdInteractiveAuthentication":     i18n.T("Answer questions of the server, for example for a one-time code. Many servers ask for the password this way, too."),
		"GSSAPIAuthentication":             i18n.T("Log in with Kerberos. No can speed up a slow login."),
		"GSSAPIDelegateCredentials":        i18n.T("Hand your Kerberos ticket on to the target. Its administrators can then use it too, so turn this on only for hosts you trust."),
		"HostbasedAuthentication":          i18n.T("Log in with the key of this computer. The server has to trust it."),
		"BatchMode":                        i18n.T("Never ask for anything, such as a password or a one-time code. ssh gives up instead, which is meant for scripts."),
		"ForwardX11":                       i18n.T("Show windows of programs on the target here. Its administrators can then watch your keyboard, so turn this on only for hosts you trust."),
		"ForwardX11Trusted":                i18n.T("With ForwardX11, give these programs full access to your screen and keyboard."),
		"ExitOnForwardFailure":             i18n.T("End the connection if a tunnel cannot be opened, for example because the port is in use."),
		"GatewayPorts":                     i18n.T("Let other computers use your local tunnels, not only this one."),
		"StreamLocalBindUnlink":            i18n.T("Replace a socket file that is left over from an earlier tunnel."),
		"CheckHostIP":                      i18n.T("Also compare the IP address of the host with known_hosts."),
		"HashKnownHosts":                   i18n.T("Save new hosts in known_hosts without a readable name. Then ssc cannot find them for an import."),
		"NoHostAuthenticationForLocalhost": i18n.T("Do not check the host key of localhost. Nobody notices then if another server answers there."),
		"VisualHostKey":                    i18n.T("Show a picture of the host key at the login."),
		"PermitLocalCommand":               i18n.T("Run the command of LocalCommand on this computer after the login."),
	}
}

// newSwitches takes the options with a switch out of more. now are the settings
// in effect, to show what an option that is not set leads to. known has all options
// of the installed ssh, which refuses a config with any other. Without it, all are offered.
func newSwitches(more string, now, known map[string]string) switches {
	var s switches
	notes := yesNoNotes()
	for _, o := range sshconfig.YesNo {
		s.inputs = append(s.inputs, &input{label: o, choices: []string{"", "yes", "no"}, note: notes[o]})
	}
	alive := &input{label: "ServerAliveInterval", choices: []string{"", "30", "60", "0"}, note: i18n.T("Send a sign of life every so many seconds, so that firewalls keep an idle connection. 0 turns it off.")}
	s.inputs = append(s.inputs, alive)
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
	group := &input{label: i18n.T("Yes/no options"), note: i18n.T("All options of ssh that are only on or off.")}
	for i, in := range s.inputs {
		if _, ok := known[strings.ToLower(in.label)]; in != alive && (ok || known == nil || s.raw[i] != "") {
			group.group = append(group.group, in)
		}
	}
	s.fields = []*input{group, alive}
	return s
}

// knownOptions returns what ssh says about any host, because it always names all options.
func (m *model) knownOptions() map[string]string {
	for _, s := range m.survey.Settings {
		if s.Options != nil {
			return s.Options
		}
	}
	return nil
}

// groupValue names the options of the group that are set.
func (f *input) groupValue() string {
	var out []string
	for _, o := range f.group {
		if o.chosen != 0 {
			out = append(out, o.label+" "+o.choiceLabel(o.chosen))
		}
	}
	return strings.Join(out, ", ")
}

// dropLabel is what a field with a dropdown shows while that is closed.
func (f *input) dropLabel() string {
	if f.list {
		n, text := len(f.lines)-1, i18n.T("not set")
		if n > 0 {
			text = i18n.Count(n, "%d option set", "%d options set", n)
		}
		if f.keeps && f.value() == f.was {
			if n == 0 {
				text = ""
			}
			return unchanged(text)
		}
		return text
	}
	if f.group == nil {
		return f.choiceLabel(f.chosen)
	}
	n := 0
	for _, o := range f.group {
		if o.chosen != 0 {
			n++
		}
	}
	switch keeps := f.group[0].keeps; {
	case n == 0 && keeps:
		return i18n.T("unchanged")
	case n == 0:
		return i18n.T("not set")
	case keeps:
		return i18n.Count(n, "%d option changed", "%d options changed", n)
	}
	return i18n.Count(n, "%d option set", "%d options set", n)
}

// groupRow shows an option with its value. The values are below each other, and a
// narrow window cuts the names first.
func (f *input) groupRow(i, width int) (string, lipgloss.Style) {
	label := func(o *input) string {
		if o.locked {
			return o.hint
		}
		return o.choiceLabel(o.chosen)
	}
	names, values := 0, 0
	for _, o := range f.group {
		names, values = max(names, ansi.StringWidth(o.label)), max(values, ansi.StringWidth(label(o)))
	}
	names = max(1, min(names, width-values-2))
	o, look := f.group[i], draw.Dim
	switch {
	case o.locked:
		look = draw.Faint
	case o.chosen != 0:
		look = draw.Accent
	}
	return ansi.Truncate(draw.Pad(ansi.Truncate(o.label, names, "…"), names)+"  "+label(o), width, "…"), look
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
