package tui

import (
	"cmp"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/terminal"
)

// publishedMsg tells how saving a change in a list went.
type publishedMsg struct {
	name   string // of the list
	branch string
	draft  bool // the changes of the view for lists
	err    error
}

// shareHost offers to write the selected host to a list.
func (m *model) shareHost() tea.Cmd {
	i, ok := m.selected()
	if !ok {
		return nil
	}
	if m.tab == tabTunnels {
		return m.shareTunnel(m.tunnels()[i])
	}
	if len(m.survey.Settings[i].Forwards) > 0 && filepath.Base(m.survey.Hosts[i].File) == edit.TunnelFile {
		return m.shareTunnel(i)
	}
	if sshconfig.IsListFile(m.survey.Hosts[i].File) {
		return m.changeListHost(i, false)
	}
	h, err := m.shared(i)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	first, _, _ := strings.Cut(h.Name, ".") // everybody gets this name anyway
	for _, n := range m.survey.Hosts[i].Names() {
		if !containsFold([]string{h.Name, h.Address, first}, n) {
			h.Aliases = append(h.Aliases, n)
		}
	}
	return m.askList(m.survey.Hosts[i].Name, func(at int) tea.Cmd {
		v := h
		if v.Jump == "" && m.lists.all[at].used.Covers(v) {
			v.Jump = hostlist.NoJump // otherwise the list would send it through a jump host
		}
		return m.shareForm(at, nil, v)
	})
}

// askList asks for the list that something goes to, if there is a choice.
func (m *model) askList(name string, then func(at int) tea.Cmd) tea.Cmd {
	d := &menu{title: i18n.Tf("Add %s to a list", name)}
	for at, l := range m.lists.all {
		d.items = append(d.items, menuItem{label: l.source.Name, run: func() tea.Cmd { return then(at) }})
	}
	switch {
	case len(m.lists.all) == 0:
		m.say(i18n.T("There is no list yet, 7 adds one."), false)
	case len(d.items) == 1:
		return d.items[0].run()
	default:
		m.openMenu(d)
	}
	return nil
}

// shared is what others can need to know of a host. Whether they need the user
// is for the person to decide, see listHostForm. Aliases can be personal as well,
// so only the form offers them.
func (m *model) shared(host int) (hostlist.Host, error) {
	h, s := m.survey.Hosts[host], m.survey.Settings[host]
	out := hostlist.Host{Name: s.HostName, User: otherUser(s), Tags: slices.Clone(m.ownTags(host))}
	if m.networks.store != nil {
		out.Network = strings.TrimPrefix(m.networks.store.HostNetwork(h.Names()), network.None)
	}
	if _, err := netip.ParseAddr(s.HostName); err == nil || out.Name == "" {
		full := func(n string) bool { _, err := netip.ParseAddr(n); return err != nil && strings.Contains(n, ".") }
		out.Name = slices.MaxFunc(h.Names(), func(a, b string) int { // the longest full name, or the first of the others
			switch fa, fb := full(a), full(b); {
			case fa != fb:
				return map[bool]int{true: 1, false: -1}[fa]
			case fa:
				return cmp.Compare(len(a), len(b))
			}
			return 0
		})
		if out.Name != s.HostName {
			out.Address = s.HostName
		}
	}
	err := setRoute(&out, s)
	return out, err
}

// setRoute takes the jump host and the port from the settings of ssh.
func setRoute(h *hostlist.Host, s sshconfig.Settings) error {
	hops := sshconfig.JumpHosts(s.ProxyJump)
	if len(hops) > 1 {
		return errors.New(i18n.Tf("%s goes through several jump hosts, which a list cannot describe.", h.Name))
	}
	if h.Jump = ""; len(hops) == 1 {
		h.Jump = hops[0]
	}
	if port, err := strconv.Atoi(s.Port); err == nil && port != 22 {
		h.Port = port
	}
	return nil
}

// changeListHost edits or deletes a host in the list that it comes from.
func (m *model) changeListHost(host int, remove bool) tea.Cmd {
	if m.listTunnel(host) != nil {
		return m.changeListTunnel(host, remove)
	}
	h, ok := m.listHost(host)
	at := slices.IndexFunc(m.lists.all, func(l sharedList) bool {
		return l.source.Name == m.lists.combined.From[strings.ToLower(h.Name)]
	})
	if !ok || at < 0 {
		m.say(i18n.T("This comes from a list, please change it there."), true)
		return nil
	}
	l := m.lists.all[at]
	i := slices.IndexFunc(l.used.Hosts, func(o hostlist.Host) bool { return strings.EqualFold(o.Name, h.Name) })
	old := l.used.Hosts[i]
	if remove {
		m.askPublish(at, hostlist.Change{Old: &old})
		return nil
	}
	return m.shareForm(at, &old, old)
}

// shareForm changes a host in a list and saves it at once.
func (m *model) shareForm(at int, old *hostlist.Host, v hostlist.Host) tea.Cmd {
	l := m.lists.all[at]
	return m.listHostForm(l, l.used, old, v, func(c hostlist.Change) { m.askPublish(at, c) })
}

// otherUser returns the user of a host if it is not the local one, which ssh
// takes without any setting.
func otherUser(s sshconfig.Settings) string {
	if sshconfig.IsLocalUser(s.User) {
		return ""
	}
	return s.User
}

// listHostForm asks for the values of a host in a list, whose state is now. then
// gets the change.
func (m *model) listHostForm(l sharedList, now hostlist.List, old *hostlist.Host, v hostlist.Host, then func(hostlist.Change)) tea.Cmd {
	f := &form{title: i18n.Tf("New host in the list %s", l.source.Name), info: i18n.T("Everybody who uses the list gets this host. Your own entry stays.")}
	if old != nil {
		f.title, f.info = i18n.Tf("Edit %s in the list %s", old.Name, l.source.Name), i18n.T("Everybody who uses the list gets the change.")
	}
	port := ""
	if v.Port != 0 {
		port = strconv.Itoa(v.Port)
	}
	var (
		name      = newExample(i18n.T("Full name"), "web03.example.com", v.Name)
		address   = newInput(i18n.T("Address"), i18n.T("the same as the name"), v.Address)
		alias     = newExample(i18n.T("Aliases"), "test_example 192.0.2.7", strings.Join(v.Aliases, " "))
		jumpTo    = newInput(i18n.T("Jump host"), i18n.T("as its domain says"), v.Jump)
		user      = newInput(i18n.T("User"), i18n.T("everybody their own"), v.User)
		portIn    = newExample(i18n.T("Port"), "22", port)
		tagsIn    = newExample(i18n.T("Tags"), "ENV::prod, SVC:web", strings.Join(v.Tags, ", "))
		networkIn = newExample(i18n.T("Network"), "corp", v.Network)
	)
	jumpTo.note = i18n.T("Empty leaves it to the domain of a jump host. \"none\" always goes directly.")
	networkIn.note = i18n.T("The VPN or LAN that is needed to reach this host.")
	who := func() string { return strings.TrimSpace(user.value()) }
	if old == nil && v.User != "" { // can be personal, so it never goes along unasked
		user = &input{label: user.label, choices: []string{user.hint, v.User}, note: i18n.T("Choose the name only if everybody logs in with it, such as root or deploy. A personal name does not work for others.")}
		who = func() string { return []string{"", v.User}[user.chosen] }
	}
	suggest(jumpTo, m.suggestListJumps(now))
	suggest(networkIn, m.suggestNetworks(now))
	known := m.suggestTags(nil)
	var used []string // what the list has decides before the user's own tags
	for _, h := range now.Hosts {
		used = append(used, h.Tags...)
		for _, t := range h.Tags {
			if !containsFold(known, t) {
				known = append(known, t)
			}
		}
	}
	spell := tags.Spelling(used, m.standardTags())
	for i, t := range known {
		known[i] = spell(t)
	}
	slices.SortFunc(known, m.tagOrder())
	readTags := func() []string {
		list := splitTags(tagsIn.value())
		for i, t := range list {
			if old == nil || !containsFold(old.Tags, t) {
				list[i] = spell(m.spellTag(t, nil))
			}
		}
		return list
	}
	tagsIn.suggest = func() []string { return known }
	f.fields = []*input{name, address, alias, jumpTo, user, portIn, tagsIn, networkIn}
	var change hostlist.Change
	f.read = func() func() (*edit.Plan, error) {
		c, err := m.listChange(now, old, hostlist.Host{
			Name: strings.TrimSpace(name.value()), Address: strings.TrimSpace(address.value()),
			Aliases: edit.SplitNames(alias.value()),
			Jump:    readJump(jumpTo.value()), User: who(), Tags: readTags(),
			Network: strings.TrimSpace(networkIn.value()),
		}, strings.TrimSpace(portIn.value()))
		change = c
		return func() (*edit.Plan, error) { return editPreview(c), err }
	}
	f.then = func() tea.Cmd { then(change); return nil }
	return m.openForm(f)
}

// readJump also takes the word that ssc shows for no jump host.
func readJump(text string) string {
	text = strings.TrimSpace(text)
	if strings.EqualFold(text, "direct") || strings.EqualFold(text, i18n.T("direct")) || strings.EqualFold(text, hostlist.NoJump) {
		return hostlist.NoJump
	}
	return text
}

func splitTags(text string) []string {
	var out []string
	for t := range strings.SplitSeq(text, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// listChange puts the values of the form together. A jump host or network that the list
// does not know yet comes along, because nobody else could use the host.
func (m *model) listChange(l hostlist.List, old *hostlist.Host, now hostlist.Host, port string) (hostlist.Change, error) {
	c := hostlist.Change{Old: old, New: &now}
	if now.Name == "" {
		return c, errors.New(i18n.T("Only the full name is needed."))
	}
	var err error
	if now.Port, err = readPort(port); err != nil {
		return c, err
	}
	if now.Jump != "" && !l.HasJump(now.Jump) {
		if c.Jump, err = m.jumpFor(now.Jump); err != nil {
			return c, err
		}
	}
	if now.Network != "" && !l.HasNetwork(now.Network) {
		if c.Network, err = m.networkFor(now.Network); err != nil {
			return c, err
		}
	}
	// The same check as when saving, on the last known state.
	d := hostlist.Draft{Base: l}
	return c, d.Add(c)
}

// networkFor describes a network from the combined lists or local store for a list.
func (m *model) networkFor(name string) (*hostlist.Network, error) {
	if v, ok := m.networkCatalog().Networks[strings.ToLower(name)]; ok {
		return &v, nil
	}
	return nil, errors.New(i18n.Tf("Neither the list nor your networks have %s.", name))
}

// jumpFor describes a jump host of the user's config for a list.
func (m *model) jumpFor(name string) (*hostlist.JumpHost, error) {
	for _, j := range m.lists.combined.JumpHosts {
		if strings.EqualFold(j.Name, name) {
			return &j, nil
		}
	}
	at := slices.IndexFunc(m.survey.Bastions, func(b sshconfig.Bastion) bool { return b.Is(name) })
	if at < 0 {
		return nil, errors.New(i18n.Tf("Neither the list nor your config has the jump host %s.", name))
	}
	s := m.survey.Bastions[at].Settings
	j := &hostlist.JumpHost{Name: name, Address: s.HostName}
	if p, err := strconv.Atoi(s.Port); err == nil && p != 22 {
		j.Port = p
	}
	return j, nil
}

// askPublish asks where to save a change. Nothing leaves the computer before.
// notes are shown below the change.
func (m *model) askPublish(at int, c hostlist.Edit, notes ...string) {
	l := m.lists.all[at]
	lines := c.Diff().All()
	if len(lines) == 0 {
		m.say(i18n.T("Nothing has changed."), false)
		return
	}
	d := &menu{title: i18n.Tf("Change the list %s?", l.source.Name), dialog: true, items: []menuItem{
		cancelItem(),
	}}
	switch {
	case l.source.SSH != "":
		d.items = append(d.items, menuItem{label: i18n.Tf("Save on %s", l.source.SSH), run: func() tea.Cmd { return m.publish(l.source, c, "") }})
	case l.source.Git == "":
		d.items = append(d.items, menuItem{label: i18n.T("Save in the file"), run: func() tea.Cmd { return m.publish(l.source, c, "") }})
	default:
		branch := "ssc/" + hostlist.Slug(c.Title()) + "-" + m.now().Format("20060102-150405")
		d.items = append(d.items,
			menuItem{label: i18n.T("Save for everybody at once"), run: func() tea.Cmd { return m.publish(l.source, c, "") }},
			menuItem{label: i18n.T("Save on a branch of its own, for a review"), run: func() tea.Cmd { return m.publish(l.source, c, branch) }})
	}
	d.items = append(d.items, menuItem{heading: true}, menuItem{label: l.source.Place(), heading: true})
	d.items = append(d.items, m.changeItems(slices.Concat(lines, notes))...)
	m.openMenu(d)
}

func (m *model) publish(s hostlist.Source, c hostlist.Edit, branch string) tea.Cmd {
	if s.SSH != "" {
		if err := m.remoteBlocked(); err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
	}
	m.status = ""
	_, draft := c.(hostlist.Draft)
	p := &terminal.Task{In: os.Stdin, Out: os.Stdout, ErrOut: os.Stderr, Wait: branch != ""}
	p.Do = func(in io.Reader, out, errOut io.Writer) error { return s.Publish(m.ctx, c, branch, in, out, errOut) }
	done := func(err error) tea.Msg { return publishedMsg{name: s.Name, branch: branch, draft: draft, err: err} }
	if s.File != "" { // needs no terminal
		return func() tea.Msg { return done(p.Do(nil, io.Discard, io.Discard)) }
	}
	return tea.Exec(p, done)
}

// published takes the new state over, which again shows what it changes here.
func (m *model) published(msg publishedMsg) tea.Cmd {
	if msg.err != nil {
		m.say(oneLine(msg.err.Error()), true)
		return nil
	}
	m.noUndo(i18n.T("ssc does not undo changes of shared lists."))
	at := slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == msg.name })
	if at >= 0 && msg.draft {
		l := &m.lists.all[at]
		l.edits, l.undone = nil, nil
		l.redo()
		m.clamp()
	}
	if msg.branch != "" {
		m.say(i18n.Tf("Saved on the branch %s. It counts once it is merged.", msg.branch), false)
		return nil
	}
	if at < 0 {
		return nil
	}
	found := map[string]fetched{}
	for _, s := range m.sameRepository(m.lists.all[at].source) { // others can need a jump host of this one
		var f fetched
		f.list, f.err = s.Read(m.ctx)
		found[s.Name] = f
	}
	m.fetchedLists(listsMsg{found: found, loud: true})
	return tea.Batch(m.takeOver(at), m.rescanImports())
}
