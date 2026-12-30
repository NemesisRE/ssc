package tui

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/crypto/ssh"

	"github.com/NemesisRE/ssc/internal/diagnose"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/hostkeys"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

type (
	// keyState is what ssc knows about host keys.
	keyState struct {
		files   map[string]keyFile
		rows    []keyRow
		done    bool // rows were read at least once
		turn    int
		changed map[string]string // hosts whose server has shown another key, and its fingerprint
	}
	keyFile struct {
		at    time.Time
		size  int64
		lines []hostkeys.Line
	}
	// keyRow is a line of the view of all host keys.
	keyRow struct {
		hostkeys.Line
		name   string // the name behind a hash, if a host of the config has it
		hosts  []string
		system bool // from a file of the system
	}
	keysMsg struct {
		turn int
		rows []keyRow
		err  error
	}
	// hostKeyMsg is what a server has shown.
	hostKeyMsg struct {
		host  string
		place hostkeys.Place
		lines []hostkeys.Line
		key   ssh.PublicKey
		err   error
		quiet bool // only speak up if the key has changed
	}
)

// readKeys reads a known_hosts file again only if it has changed.
func (s *keyState) readKeys(file string) ([]hostkeys.Line, error) {
	info, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if known, ok := s.files[file]; ok && known.at.Equal(info.ModTime()) && known.size == info.Size() {
		return known.lines, nil
	}
	lines, err := hostkeys.Read(file)
	if err != nil {
		return nil, err
	}
	if s.files == nil {
		s.files = map[string]keyFile{}
	}
	s.files[file] = keyFile{at: info.ModTime(), size: info.Size(), lines: lines}
	return lines, nil
}

// keyTarget returns the selected host or jump host.
func (m *model) keyTarget() (name string, s sshconfig.Settings, ok bool) {
	i, ok := m.selected()
	switch {
	case !ok:
	case m.tab == tabHosts:
		return m.survey.Hosts[i].Name, m.survey.Settings[i], true
	case m.tab == tabBastions:
		return m.survey.Bastions[i].Name, m.survey.Bastions[i].Settings, true
	}
	return "", sshconfig.Settings{}, false
}

// keyLines are the lines of the details about the host key. They only say what is
// saved, asking the server is up to the user.
func (m *model) keyLines(name string, s sshconfig.Settings) []string {
	place, err := hostkeys.PlaceOf(s)
	var lines []hostkeys.Line
	if err == nil {
		lines, err = place.Lines(m.keys.readKeys)
	}
	switch {
	case errors.Is(err, hostkeys.ErrCommand):
		return []string{draw.Dim.Render(i18n.T("A program knows the host keys (KnownHostsCommand)."))}
	case err != nil:
		return []string{draw.Bad.Render(sshconfig.Clean(oneLine(err.Error())))}
	case len(lines) == 0:
		return []string{draw.Dim.Render(i18n.T("not known yet, H asks the server"))}
	}
	var out []string
	for _, l := range lines {
		look := draw.Base
		if l.Marker == hostkeys.Revoked {
			look = draw.Bad
		}
		out = append(out, look.Render(keyKind(l)), draw.Dim.Render(hostkeys.Fingerprint(l.Key)))
	}
	if now := m.keys.changed[name]; now != "" {
		out = append(out, draw.Bad.Render(i18n.T("The server shows another key:")), draw.Bad.Render(now))
	}
	return out
}

func keyKind(l hostkeys.Line) string {
	switch l.Marker {
	case hostkeys.Authority:
		return hostkeys.Kind(l.Key) + ", " + i18n.T("certificate authority")
	case hostkeys.Revoked:
		return hostkeys.Kind(l.Key) + ", " + i18n.T("revoked")
	}
	return hostkeys.Kind(l.Key)
}

// askHostKeys offers the key of the selected host first, or all keys. Without such a host
// only the list makes sense.
func (m *model) askHostKeys() tea.Cmd {
	name, _, ok := m.keyTarget()
	if !ok {
		return m.show(tabKeys)
	}
	m.openMenu(&menu{title: i18n.T("Host keys"), items: []menuItem{
		{key: "space", label: i18n.Tf("Compare the host key of %s", name), run: m.askHostKey},
		{key: "H", label: i18n.T("All host keys"), run: func() tea.Cmd { return m.show(tabKeys) }},
	}})
	return nil
}

// askHostKey asks the server of the selected host for its key.
func (m *model) askHostKey() tea.Cmd {
	name, s, ok := m.keyTarget()
	if !ok || m.refuseLoop(s) {
		return nil
	}
	m.say(i18n.Tf("Asking %s for its host key …", name), false)
	return m.fetchKey(name, s, false)
}

func (m *model) fetchKey(name string, s sshconfig.Settings, quiet bool) tea.Cmd {
	checker := reach.Checker{SSH: m.resolver, Dial: m.control.Dial, NoLogin: quiet}
	return func() tea.Msg {
		msg := hostKeyMsg{host: name, quiet: quiet}
		msg.place, msg.lines, msg.key, msg.err = diagnose.AskKey(m.ctx, checker, s)
		return msg
	}
}

// afterFailure looks whether another host key is why ssh has failed. It uses no
// login that is not there yet.
func (m *model) afterFailure(host string) tea.Cmd {
	i := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return h.Name == host })
	if i < 0 || m.refuseLoop(m.survey.Settings[i]) {
		return nil
	}
	s := m.survey.Settings[i]
	cmds := []tea.Cmd{m.fetchKey(host, s, true)}
	if b, ok := m.bastion(sshconfig.FirstHop(s.ProxyJump)); ok {
		cmds = append(cmds, m.fetchKey(b.Name, b.Settings, true))
	}
	return tea.Batch(cmds...)
}

func (m *model) gotHostKey(msg hostKeyMsg) {
	if msg.err != nil {
		if !msg.quiet {
			reason := reachReason(msg.err)
			if errors.Is(msg.err, hostkeys.ErrCommand) {
				reason = i18n.T("A program knows the host keys (KnownHostsCommand).")
			}
			m.say(i18n.Tf("No host key from %s: %s", msg.host, reason), true)
		}
		return
	}
	state := hostkeys.Judge(msg.lines, msg.place.Name, msg.key)
	delete(m.keys.changed, msg.host)
	if state == hostkeys.Changed || state == hostkeys.Bad {
		if m.keys.changed == nil {
			m.keys.changed = map[string]string{}
		}
		m.keys.changed[msg.host] = hostkeys.Fingerprint(msg.key)
	}
	busy := m.menu != nil || m.form != nil || m.prompt != nil
	switch {
	case msg.quiet && state == hostkeys.Changed:
		m.say(i18n.Tf("The host key of %s has changed, H compares the keys.", msg.host), true)
	case !msg.quiet && !busy:
		m.status = ""
		m.openMenu(m.hostKeyMenu(msg, state))
	}
}

// hostKeyMenu compares the key of the server with the saved ones. ssc never decides
// itself to trust a key.
func (m *model) hostKeyMenu(msg hostKeyMsg, state hostkeys.State) *menu {
	d := &menu{dialog: true, items: []menuItem{cancelItem()}}
	line := func(text string, look lipgloss.Style) {
		d.items = append(d.items, menuItem{heading: true, pieces: []draw.Piece{{Text: sshconfig.Clean(text), Style: look}}})
	}
	key := func(kind string, k ssh.PublicKey, look lipgloss.Style) {
		line("  "+kind+"  "+hostkeys.Fingerprint(k), look)
	}
	saved := func(lines []hostkeys.Line) {
		for _, l := range lines {
			key(keyKind(l), l.Key, draw.Base)
			at := "  " + m.shortPath(l.File) + ":" + strconv.Itoa(l.Number)
			if strings.Contains(l.Names, ",") { // the line goes away for all of them
				at += "  " + strings.ReplaceAll(l.Names, ",", ", ")
			}
			line(at, draw.Dim)
		}
	}
	add := func(label string, remove []hostkeys.Line, trust bool, done string) {
		d.items = append(d.items, menuItem{label: label, enter: label, run: func() tea.Cmd {
			m.menu = nil
			return m.changeKeys(remove, msg, trust, done)
		}})
	}
	compare := i18n.T("Compare it with what the administrator of the server tells you.")
	own, _ := msg.place.Removable(msg.lines)
	file, noFile := msg.place.Target()
	switch state {
	case hostkeys.Known:
		d.title, d.dialog, d.info, d.items = i18n.Tf("The host key of %s is the saved one", msg.host), false, true, nil
		key(hostkeys.Kind(msg.key), msg.key, draw.Good)
		line("", draw.Base)
		line(i18n.T("Saved for this host:"), draw.Heading)
		saved(msg.lines)
	case hostkeys.Bad:
		d.title, d.dialog, d.info, d.items = i18n.Tf("The host key of %s is revoked", msg.host), false, true, nil
		line(i18n.T("Do not connect. Whoever has this key may not be the server."), draw.Bad)
		line("", draw.Base)
		key(hostkeys.Kind(msg.key), msg.key, draw.Bad)
	case hostkeys.Changed:
		d.title = i18n.Tf("The host key of %s has changed", msg.host)
		if len(own) > 0 && noFile == nil {
			add(i18n.T("Replace the saved keys by the new one"), own, true, i18n.Tf("New host key saved for %s", msg.host))
		}
		if len(own) > 0 {
			add(i18n.T("Only remove the saved keys"), own, false, i18n.Tf("Host keys of %s removed", msg.host))
		}
		line("", draw.Base)
		line(i18n.T("Somebody may be listening, or the server was set up again."), draw.Bad)
		line(i18n.T("Ask its administrator before you change anything here."), draw.Bad)
		line("", draw.Base)
		line(i18n.T("The server shows now:"), draw.Heading)
		key(hostkeys.Kind(msg.key), msg.key, draw.Bad)
		line("", draw.Base)
		line(i18n.T("Saved for this host:"), draw.Heading)
		saved(msg.lines)
		if len(own) == 0 {
			line("", draw.Base)
			line(i18n.T("The saved key is for several hosts or for the whole system, ssc does not change it."), draw.Dim)
		}
	default:
		d.title = i18n.Tf("Trust the host key of %s?", msg.host)
		if noFile == nil {
			add(i18n.T("Trust and save"), nil, true, i18n.Tf("New host key saved for %s", msg.host))
		}
		line("", draw.Base)
		line(i18n.T("The server shows now:"), draw.Heading)
		key(hostkeys.Kind(msg.key), msg.key, draw.Accent)
		line("", draw.Base)
		if len(msg.lines) > 0 {
			line(i18n.T("This type of key is new. Other keys are saved for this host:"), draw.Bad)
			saved(msg.lines)
			line("", draw.Base)
		}
		line(compare, draw.Base)
		if noFile != nil {
			line(noFile.Error(), draw.Dim)
		} else {
			line(i18n.Tf("ssh would save it in %s", m.shortPath(file)), draw.Dim)
		}
	}
	return d
}

// changeKeys removes lines, and saves the key of a server if the user trusts it.
func (m *model) changeKeys(remove []hostkeys.Line, msg hostKeyMsg, trust bool, done string) tea.Cmd {
	editor := m.editor()
	delete(m.keys.changed, msg.host)
	change := func() error {
		var files []string
		for _, l := range remove {
			if !slices.Contains(files, l.File) {
				files = append(files, l.File)
			}
		}
		target := ""
		if trust {
			var err error
			if target, err = msg.place.Target(); err != nil {
				return err
			}
			if !slices.Contains(files, target) {
				if err := editor.Unmanaged(m.ctx, target); err != nil {
					return err
				}
			}
		}
		for _, file := range files {
			before, err := os.ReadFile(file) //nolint:gosec // a known_hosts file of the user
			if err != nil {
				return err
			}
			after, ok := hostkeys.Without(before, slices.DeleteFunc(slices.Clone(remove), func(l hostkeys.Line) bool { return l.File != file }))
			if !ok {
				return errors.New(i18n.Tf("%s has changed in the meantime, press r to read it again", file))
			}
			if file == target {
				if len(after) > 0 && after[len(after)-1] != '\n' {
					after = append(after, '\n')
				}
				after = append(after, msg.place.NewLine(msg.key)+"\n"...)
				target = ""
			}
			if err := editor.Rewrite(m.ctx, file, before, after); err != nil {
				return err
			}
		}
		if target != "" {
			return msg.place.Add(msg.key)
		}
		return nil
	}
	final := i18n.T("ssc does not undo changes of host keys, B has a backup of the file.")
	return func() tea.Msg { return actionMsg{done: done, err: m.writing.do(change), final: final} }
}

// readAllKeys reads the files of all hosts and finds out which host uses which key.
func (m *model) readAllKeys() tea.Cmd {
	if m.survey == nil {
		return nil
	}
	m.keys.turn++
	turn, survey := m.keys.turn, m.survey
	return func() tea.Msg {
		rows, err := allKeys(survey)
		return keysMsg{turn: turn, rows: rows, err: err}
	}
}

func allKeys(survey *sshconfig.Survey) ([]keyRow, error) {
	type user struct {
		name  string
		names []string // as ssh looks for them
		files []string
	}
	var users []user
	var files []string
	system := map[string]bool{}
	see := func(name string, s sshconfig.Settings) {
		p, err := hostkeys.PlaceOf(s)
		if err != nil {
			return
		}
		u := user{name: name, names: []string{p.Name}, files: slices.Concat(p.User, p.Global)}
		if p.Fallback != "" {
			u.names = append(u.names, p.Fallback)
		}
		users = append(users, u)
		for _, f := range p.Global {
			system[f] = true
		}
		for _, f := range u.files {
			if !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
	}
	for i, h := range survey.Hosts {
		see(h.Name, survey.Settings[i])
	}
	for _, b := range survey.Bastions {
		if !slices.ContainsFunc(survey.Hosts, func(h sshconfig.Host) bool { return b.Is(h.Name) }) {
			see(b.Name, b.Settings)
		}
	}
	var out []keyRow
	var errs []error
	for _, file := range files {
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		lines, err := hostkeys.Read(file)
		errs = append(errs, err)
		for _, l := range lines {
			r := keyRow{Line: l, system: system[file]}
			for _, u := range users {
				if !slices.Contains(u.files, file) {
					continue
				}
				if at := slices.IndexFunc(u.names, l.Matches); at >= 0 {
					r.hosts = append(r.hosts, u.name)
					if l.Hashed() {
						r.name = u.names[at]
					}
				}
			}
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b keyRow) int { // hidden names say nothing, so they come last
		switch x, y := a.name == "" && a.Hashed(), b.name == "" && b.Hashed(); {
		case x && y:
			return 0
		case x:
			return 1
		case y:
			return -1
		}
		return natural.Compare(a.title(), b.title())
	})
	return out, errors.Join(errs...)
}

func (m *model) gotKeys(msg keysMsg) {
	if msg.turn != m.keys.turn {
		return
	}
	m.keys.rows, m.keys.done = msg.rows, true
	if msg.err != nil {
		m.say(oneLine(msg.err.Error()), true)
	}
	m.clamp()
}

func (r keyRow) title() string {
	switch {
	case r.name != "":
		return r.name
	case r.Hashed():
		return i18n.T("hidden name")
	}
	return strings.ReplaceAll(r.Names, ",", ", ")
}

func (r keyRow) cells() []string {
	hosts := i18n.T("no host")
	if len(r.hosts) > 0 {
		hosts = strings.Join(r.hosts, ", ")
	}
	return []string{r.title(), hosts, keyKind(r.Line), strings.TrimPrefix(hostkeys.Fingerprint(r.Key), "SHA256:"), baseName(r.File) + ":" + strconv.Itoa(r.Number)}
}

func (m *model) keyRowDetail(r keyRow, title func(symbol, s string), add func(string)) {
	if r.Hashed() {
		add(draw.Dim.Render(i18n.T("The file only has a hash of the name. ssc finds it if a host of your config has it.")))
	}
	title(draw.IconKey, i18n.T("Host key"))
	add(draw.Base.Render(keyKind(r.Line)))
	add(draw.Dim.Render(hostkeys.Fingerprint(r.Key)))
	title(draw.IconHost, i18n.T("Used by"))
	if len(r.hosts) == 0 {
		add(draw.Dim.Render(i18n.T("no host of your config")))
	}
	for _, h := range r.hosts {
		add(draw.Base.Render(sshconfig.Clean(h)))
	}
	title(draw.IconFile, i18n.T("Defined in"))
	add(draw.Dim.Render(sshconfig.Clean(r.File) + ":" + strconv.Itoa(r.Number)))
}

// askRemoveKeys removes the selected host key, or all that a search has found.
func (m *model) askRemoveKeys() tea.Cmd {
	i, ok := m.selected()
	if !ok {
		return nil
	}
	removable := func(r keyRow) bool { return !r.system && r.Marker == "" }
	one := m.keys.rows[i]
	if !removable(one) {
		m.say(i18n.T("This line is for the whole system or a rule for several keys. Please change it by hand."), true)
		return nil
	}
	d := &menu{title: i18n.Tf("Really remove the host key of %s?", sshconfig.Clean(one.title())), dialog: true, items: []menuItem{cancelItem()}}
	add := func(label string, rows []keyRow) {
		var lines []hostkeys.Line
		for _, r := range rows {
			lines = append(lines, r.Line)
		}
		d.items = append(d.items, menuItem{label: label, enter: label, run: func() tea.Cmd {
			m.menu = nil
			return m.changeKeys(lines, hostKeyMsg{}, false, i18n.Tf("Host keys removed: %d", len(lines)))
		}})
	}
	add(i18n.T("Remove"), []keyRow{one})
	if m.query != "" { // never everything at once
		var found []keyRow
		for _, row := range m.visible(tabKeys) {
			if r := m.keys.rows[row]; removable(r) {
				found = append(found, r)
			}
		}
		if len(found) > 1 {
			add(i18n.Tf("Remove all that the search has found (%d)", len(found)), found)
		}
	}
	line := func(text string, look lipgloss.Style) {
		d.items = append(d.items, menuItem{heading: true, pieces: []draw.Piece{{Text: sshconfig.Clean(text), Style: look}}})
	}
	line("", draw.Base)
	line(keyKind(one.Line)+"  "+hostkeys.Fingerprint(one.Key), draw.Base)
	line(m.shortPath(one.File)+":"+strconv.Itoa(one.Number), draw.Dim)
	line("", draw.Base)
	line(i18n.T("ssh then asks again whether to trust the server."), draw.Dim)
	m.openMenu(d)
	return nil
}
