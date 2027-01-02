package tui

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// optionSet is a field of a form for all options of ssh without a field of their own.
type optionSet struct {
	choices []*input          // the options in sshconfig.YesNo, with fixed values
	raw     []string          // how each of them is written in the file so far
	known   map[string]string // the options of the installed ssh, which refuses a config with any other
	lines   []*input          // one for each other option, the last one is empty
	group   map[*input]int    // where each line is shown
	differ  *input            // stands for the lines if they differ between several hosts
	many    bool              // for several hosts, so what is not touched stays
	was     string            // the lines at first
	given   map[*input]string // and each of them
}

// optionRow is a row in the open field: a title, a choice or a line.
type optionRow struct {
	title string
	in    *input
}

func (r optionRow) line() bool { return r.in != nil && r.in.choices == nil }

// optionGroup puts options that belong together below one title.
type optionGroup struct {
	title string
	names string // those with yes and no in this order, the others where the config has them
}

func optionGroups() []optionGroup {
	return []optionGroup{
		{i18n.T("Forwarding"), "ForwardAgent ForwardX11 ForwardX11Trusted ExitOnForwardFailure GatewayPorts StreamLocalBindUnlink " +
			"ClearAllForwardings DynamicForward ForwardX11Timeout LocalForward PermitRemoteOpen RemoteForward StreamLocalBindMask XAuthLocation"},
		{i18n.T("Login"), "IdentitiesOnly PubkeyAuthentication PasswordAuthentication KbdInteractiveAuthentication GSSAPIAuthentication " +
			"GSSAPIDelegateCredentials HostbasedAuthentication BatchMode " +
			"AddKeysToAgent CertificateFile HostbasedAcceptedAlgorithms IdentityAgent IdentityFile KbdInteractiveDevices NumberOfPasswordPrompts " +
			"PKCS11Provider PreferredAuthentications PubkeyAcceptedAlgorithms RequiredRSASize SecurityKeyProvider"},
		{i18n.T("Connection"), "Compression TCPKeepAlive " +
			"AddressFamily BindAddress BindInterface Ciphers ConnectionAttempts ConnectTimeout ControlMaster ControlPath ControlPersist " +
			"IPQoS KexAlgorithms MACs ProxyCommand ProxyUseFdpass RekeyLimit ServerAliveCountMax ServerAliveInterval"},
		{i18n.T("Host keys"), "CheckHostIP HashKnownHosts NoHostAuthenticationForLocalhost VisualHostKey " +
			"CASignatureAlgorithms FingerprintHash GlobalKnownHostsFile HostKeyAlgorithms HostKeyAlias KnownHostsCommand RevokedHostKeys " +
			"StrictHostKeyChecking UpdateHostKeys UserKnownHostsFile VerifyHostKeyDNS"},
		{i18n.T("Session"), "EnableEscapeCommandline PermitLocalCommand " +
			"EscapeChar LocalCommand LogLevel LogVerbose ObscureKeystrokeTiming RemoteCommand RequestTTY SendEnv SessionType SetEnv SyslogFacility"},
		{i18n.T("Others"), ""}, // and the line for the next one
	}
}

// groupOf returns the group of an option, the last one if ssc does not know it.
func groupOf(groups []optionGroup, option string) int {
	at := slices.IndexFunc(groups, func(g optionGroup) bool { return containsFold(strings.Fields(g.names), option) })
	if at < 0 {
		return len(groups) - 1
	}
	return at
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

// newOptions is the field for the options in text, which separates them with semicolons as
// edit.Entry does. now are the settings in effect, to show what an option that is not set
// leads to. known has all options of the installed ssh. Without it, all are offered.
func newOptions(text string, now, known map[string]string) *input {
	s := &optionSet{known: known}
	notes := yesNoNotes()
	for _, o := range sshconfig.YesNo {
		s.choices = append(s.choices, &input{label: o, choices: []string{"", "yes", "no"}, hint: now[strings.ToLower(o)], note: notes[o]})
	}
	s.raw = make([]string, len(s.choices))
	s.tidy(false)
	s.insert(s.next(), text+"\n", false)
	for _, o := range s.choices {
		if o.chosen != 0 {
			o.hint = "" // what it leads to without a value is unknown
		}
	}
	s.was, s.given = s.text(), map[*input]string{}
	for _, l := range s.lines {
		s.given[l] = l.value()
	}
	return &input{label: i18n.T("Options"), opts: s, note: i18n.T("All other options of ssh. Type to add one.")}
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

// next is the empty line for the next option.
func (s *optionSet) next() *input { return s.lines[len(s.lines)-1] }

func (s *optionSet) newLine(text string) *input {
	in := newInput("", i18n.T("next option"), text)
	in.free = true
	in.note = i18n.T("One option per line, such as ServerAliveInterval 60. Ctrl+U empties a line, and an empty line goes away.")
	return in
}

// text joins the lines.
func (s *optionSet) text() string {
	var out []string
	for _, l := range s.lines {
		if text := strings.TrimSpace(l.value()); text != "" {
			out = append(out, text)
		}
	}
	return strings.Join(out, "; ")
}

// value is different after every change of the field.
func (s *optionSet) value() string {
	var out []string
	for _, o := range s.choices {
		if o.chosen != 0 {
			out = append(out, o.label+" "+o.choiceLabel(o.chosen))
		}
	}
	return strings.Join(append(out, s.text()), "; ")
}

// all returns what goes into the config.
func (s *optionSet) all() (string, error) {
	var out []string
	for i, o := range s.choices {
		value := o.choices[o.chosen]
		if value == "" {
			continue
		}
		for _, l := range s.lines {
			if key, _ := sshconfig.SplitLine(l.value()); strings.EqualFold(key, o.label) {
				return "", errors.New(i18n.Tf("%s is set twice", o.label))
			}
		}
		text := o.label + " " + value
		if _, args := sshconfig.SplitLine(s.raw[i]); len(args) == 1 && strings.EqualFold(args[0], value) {
			text = s.raw[i] // unchanged, so leave the line as it is
		}
		out = append(out, text)
	}
	return strings.Join(append(out, s.text()), "; "), nil
}

// summary counts what is set, or what changes for several hosts.
func (s *optionSet) summary() string {
	n := 0
	for _, o := range s.choices {
		if o.chosen != 0 {
			n++
		}
	}
	if !s.many {
		if n += len(s.lines) - 1; n == 0 {
			return i18n.T("not set")
		}
		return i18n.Count(n, "%d option set", "%d options set", n)
	}
	before, after := strings.Split(s.was, "; "), strings.Split(s.text(), "; ")
	differs := func(list, from []string) (n int) {
		for _, o := range list {
			if o != "" && !slices.Contains(from, o) {
				n++
			}
		}
		return n
	}
	if n += max(differs(before, after), differs(after, before)); n == 0 {
		return i18n.T("unchanged")
	}
	return i18n.Count(n, "%d option changed", "%d options changed", n)
}

// tidy removes the empty lines except for one at the end, and puts each line into its
// group. A line that sets an option with fixed values changes that one instead. Without
// replace, only if it has no value yet: for ssh, the first of two counts. The same goes for
// a second line from the config, which must not win only because somebody looks at it.
func (s *optionSet) tidy(replace bool) {
	groups := optionGroups()
	s.group = map[*input]int{}
	var left []*input
	for _, l := range s.lines {
		key, _ := sshconfig.SplitLine(l.value())
		old, given := s.given[l]
		if key == "" || s.take(strings.TrimSpace(l.value()), replace && (!given || old != l.value())) {
			continue
		}
		left, s.group[l] = append(left, l), groupOf(groups, key)
	}
	empty := s.newLine("")
	if len(left) == 0 { // later on, an example would look like a value
		empty.hint, empty.example = "ServerAliveInterval 60", true
	}
	s.group[empty] = len(groups) - 1
	s.lines = append(slices.Clip(left), empty)
}

// take sets the choice for an option, if it has one.
func (s *optionSet) take(text string, replace bool) bool {
	key, args := sshconfig.SplitLine(text)
	at := slices.IndexFunc(s.choices, func(o *input) bool { return strings.EqualFold(o.label, key) })
	if at < 0 || len(args) != 1 || s.choices[at].locked || s.choices[at].chosen != 0 && !replace {
		return false
	}
	o := s.choices[at]
	i := slices.IndexFunc(o.choices, func(c string) bool { return c != "" && strings.EqualFold(c, args[0]) })
	if i < 0 { // such as a socket for ForwardAgent
		i, o.choices = len(o.choices), append(o.choices, args[0])
	}
	if o.chosen = i; s.raw[at] == "" {
		s.raw[at] = text
	}
	return true
}

// insert adds text at the cursor of a line. Several options, such as from a config file,
// get a line each. The result is the line with the cursor.
func (s *optionSet) insert(line *input, text string, replace bool) *input {
	separator := func(r rune) bool { return r == ';' || r == '\n' || r == '\r' }
	var parts []string
	for part := range strings.FieldsFuncSeq(text, separator) {
		part = sshconfig.Clean(strings.ReplaceAll(strings.TrimSpace(part), "\t", " "))
		if part != "" && part[0] != '#' {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return line
	}
	if len(parts) == 1 && strings.IndexFunc(text, separator) < 0 {
		line.insert(parts[0])
		if line == s.next() {
			s.addNext()
		}
		return line
	}
	for _, part := range parts {
		line = s.newLine(part)
		s.lines = slices.Insert(s.lines, len(s.lines)-1, line)
	}
	s.tidy(replace)
	return s.next()
}

// addNext keeps an empty line below the one that somebody has begun.
func (s *optionSet) addNext() {
	empty := s.newLine("")
	s.lines, s.group[empty] = append(s.lines, empty), s.group[s.next()]
}

// rows returns what the open field shows.
func (s *optionSet) rows() []optionRow {
	groups := optionGroups()
	var out []optionRow
	for g, group := range groups {
		begin := len(out)
		out = append(out, optionRow{title: group.title})
		for name := range strings.FieldsSeq(group.names) {
			at := slices.IndexFunc(s.choices, func(o *input) bool { return o.label == name })
			if at < 0 {
				break // the others follow those with yes and no
			}
			o := s.choices[at]
			if _, ok := s.known[strings.ToLower(name)]; ok || s.known == nil || o.chosen != 0 {
				out = append(out, optionRow{in: o})
			}
		}
		switch {
		case s.differ == nil:
			for _, l := range s.lines {
				if s.group[l] == g {
					out = append(out, optionRow{in: l})
				}
			}
		case g == len(groups)-1:
			out = append(out, optionRow{in: s.differ})
		}
		if len(out) == begin+1 {
			out = out[:begin]
		}
	}
	return out
}

// names returns the width of the column with the names, so that all values are below each
// other. A narrow window cuts the names first.
func (s *optionSet) names(rows []optionRow, width int) int {
	names, values := 0, 0
	for _, r := range rows {
		if r.in != nil && !r.line() {
			names, values = max(names, ansi.StringWidth(r.in.label)), max(values, ansi.StringWidth(r.in.stateLabel()))
		}
	}
	return max(1, min(names, width-values-len(draw.ConfigIndent)-2))
}

// stateLabel is the value of a choice in its row.
func (f *input) stateLabel() string {
	if f.locked {
		return f.hint
	}
	return f.choiceLabel(f.chosen)
}

func (r optionRow) render(focus bool, names, width int) string {
	if r.in == nil {
		return draw.Heading.Render(ansi.Truncate(r.title, width, "…"))
	}
	width = max(1, width-len(draw.ConfigIndent))
	column := func(name string) string { return draw.Pad(ansi.Truncate(name, names, "…"), names) + "  " }
	if r.line() {
		if focus || r.in.locked || len(r.in.text) == 0 {
			return draw.ConfigIndent + r.in.render(focus, width)
		}
		pieces := draw.Config(strings.TrimSpace(r.in.value())) // indent, name, separator and the value
		if len(pieces) > 3 {
			pieces[1].Text, pieces[2].Text = column(pieces[1].Text), ""
		}
		return draw.ConfigIndent + ansi.Truncate(draw.Render(pieces, draw.Width(pieces)), width, "…")
	}
	look := draw.Dim
	switch {
	case r.in.locked:
		look = draw.Faint
	case r.in.chosen != 0:
		look = draw.Accent
	}
	if focus {
		look = draw.OnCursor(look.Bold(r.in.chosen != 0))
	}
	return draw.ConfigIndent + look.Render(ansi.Truncate(column(r.in.label)+r.in.stateLabel(), width, "…"))
}

// optionAt returns the row with the cursor in the open field for options.
func (f *form) optionAt() (optionRow, bool) {
	if f.drop == nil || f.fields[f.drop.field].opts == nil {
		return optionRow{}, false
	}
	return f.fields[f.drop.field].opts.rows()[f.drop.cursor], true
}

// toOption moves the cursor in the open field. Whoever leaves a line is done with it.
func (m *model) toOption(to *input) tea.Cmd {
	f := m.form
	s := f.fields[f.drop.field].opts
	before, _ := s.all()
	wasNext := to == s.next()
	s.tidy(true)
	rows := s.rows()
	at := slices.IndexFunc(rows, func(r optionRow) bool { return r.in == to })
	if at < 0 || wasNext {
		at = len(rows) - 1
	}
	f.drop.cursor = at
	if rows[at-1].in == nil {
		f.drop.scroll = min(f.drop.scroll, at-1) // the title stays visible
	}
	if after, _ := s.all(); after != before || f.err != "" {
		return m.replan()
	}
	return nil
}

// addOption opens the field at the line for the next option.
func (m *model) addOption() {
	f := m.form
	m.openDrop(f.cursor)
	f.drop.cursor = len(f.fields[f.cursor].opts.rows()) - 1
}

// pasteOptions reports whether the current field is one for options.
func (m *model) pasteOptions(text string) bool {
	f := m.form
	s := f.fields[f.cursor].opts
	if s == nil {
		return false
	}
	if s.differ != nil {
		return true
	}
	if r, open := f.optionAt(); !open || !r.line() {
		m.closeDrop(true)
		m.addOption()
	}
	r, _ := f.optionAt()
	line := s.insert(r.in, text, true)
	f.drop.cursor = slices.IndexFunc(s.rows(), func(r optionRow) bool { return r.in == line })
	return true
}

// optionKey handles the keys in the open field for options.
func (m *model) optionKey(msg tea.KeyPressMsg, name string) tea.Cmd {
	f := m.form
	d := f.drop
	s := f.fields[d.field].opts
	rows := s.rows()
	cur := rows[d.cursor]
	edits := cur.line() && !cur.in.locked
	empty := edits && strings.TrimSpace(cur.in.value()) == ""
	move := func(delta int) tea.Cmd {
		at := max(1, min(len(rows)-1, d.cursor+delta))
		if rows[at].in == nil { // a title, which always has an option above it and below
			if delta < 0 {
				at--
			} else {
				at++
			}
		}
		return m.toOption(rows[at].in)
	}
	leave := func(delta int) tea.Cmd {
		m.closeDrop(true)
		f.cursor = (f.cursor + len(f.fields) + delta) % len(f.fields)
		return m.replan()
	}
	if !edits {
		name = cmp.Or(listKeys[name], name)
		name = cmp.Or(map[string]string{"home": "first", "end": "last"}[name], name)
	}
	switch {
	case name == "esc", name == "enter" && (!edits || empty):
		return leave(0)
	case name == "tab":
		return leave(1)
	case name == "shift+tab":
		return leave(-1)
	case name == "ctrl+s":
		m.closeDrop(true)
		return m.saveForm()
	case name == "up", name == "ctrl+p":
		return move(-1)
	case name == "down", name == "ctrl+n":
		return move(1)
	case name == "pgup":
		return move(-d.page())
	case name == "pgdown":
		return move(d.page())
	case name == "first":
		return move(-len(rows))
	case name == "last":
		return move(len(rows))
	case !edits:
		if !cur.in.locked && cur.in.choose(msg, name) {
			return m.replan()
		}
	case name == "enter", msg.Text == ";":
		return m.toOption(s.next())
	case empty && msg.Code == tea.KeyBackspace:
		return move(-1)
	case cur.in.key(msg, name):
		if cur.in == s.next() {
			s.addNext()
		}
		return m.replan()
	}
	return nil
}
