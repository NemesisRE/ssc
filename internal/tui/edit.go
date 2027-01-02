package tui

import (
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/favorites"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

func (m *model) editor() edit.Editor {
	return edit.Editor{Survey: m.survey, Path: m.path, Resolver: m.resolver}
}

// editCommand runs the keys that create, change and delete.
func (m *model) editCommand(name string) tea.Cmd {
	switch name {
	case "n":
		if m.survey.Config.IncludedFile(edit.HostFile) == "" {
			return m.askSetup()
		}
		switch m.tab {
		case tabHosts:
			return m.hostForm(nil, false, "")
		case tabPatterns:
			return m.patternForm(nil)
		case tabBastions:
			return m.hostForm(nil, true, "")
		case tabTunnels:
			m.askTunnelKind("")
		}
	case "e", "D":
		if rows, hidden := m.markedHosts(); len(rows) > 0 {
			if name == "D" {
				return m.askDeleteHosts(rows, hidden)
			}
			return m.manyForm(rows, hidden)
		}
		i, ok := m.selected()
		if !ok {
			return nil
		}
		return m.changeRow(i, name == "D")
	}
	return nil
}

func (m *model) changeRow(i int, remove bool) tea.Cmd {
	switch m.tab {
	case tabHosts:
		h := m.survey.Hosts[i]
		if sshconfig.IsListFile(h.File) {
			return m.changeListHost(i, remove)
		}
		if remove {
			return m.askDeleteHost(h)
		}
		return m.hostForm(&h, false, "")
	case tabPatterns:
		b := m.survey.Patterns[i]
		if !remove {
			return m.patternForm(&b)
		}
		p, err := m.editor().DeletePattern(m.ctx, b)
		return m.confirm(i18n.Tf("Really delete %s?", b.Title()), i18n.T("Delete"), p, err, func() string {
			m.movePatternTags(b.Title(), "")
			return i18n.Tf("%s deleted", b.Title())
		})
	case tabBastions:
		b := m.survey.Bastions[i]
		at := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return slices.ContainsFunc(h.Names(), b.Is) })
		switch {
		case at < 0 && remove:
			m.say(i18n.Tf("%s has no entry of its own", b.Name), false)
			return nil
		case at < 0:
			return m.hostForm(nil, true, b.Name)
		case remove:
			return m.askDeleteHost(m.survey.Hosts[at])
		}
		return m.hostForm(&m.survey.Hosts[at], true, "")
	case tabTunnels:
		if at := m.tunnels()[i]; m.listTunnel(at) != nil {
			return m.changeListTunnel(at, remove)
		}
		return m.changeTunnel(m.survey.Hosts[m.tunnels()[i]], remove)
	}
	return nil
}

// confirm shows a change and makes it after a yes.
func (m *model) confirm(title, yes string, p *edit.Plan, err error, saved func() string) tea.Cmd {
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	d := &menu{title: title, dialog: true, items: []menuItem{
		cancelItem(),
		{label: yes, enter: yes, run: func() tea.Cmd { return m.apply(p, saved) }},
		{heading: true},
	}}
	if p.ShowDiff && len(p.Changes) > 0 {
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
			d.items = append(d.items, menuItem{heading: true, pieces: []draw.Piece{
				{Text: m.shortPath(c.Path) + "  ", Style: draw.Heading},
				{Text: "+" + count('+'), Style: draw.Good},
				{Text: " "},
				{Text: "-" + count('-'), Style: draw.Bad},
			}})
			for _, l := range draw.Diff(lines) {
				d.items = append(d.items, menuItem{heading: true, pieces: draw.OnBack(l, draw.Panel)})
			}
		}
	} else {
		for _, c := range p.Changes {
			d.items = append(d.items, menuItem{label: c.Path, heading: true})
		}
		for _, l := range draw.Preview(p, draw.Dim, m.dialogWidth()) {
			d.items = append(d.items, menuItem{pieces: append([]draw.Piece{{Text: draw.ConfigIndent}}, l...), heading: true})
		}
	}
	m.openMenu(d)
	return nil
}

func (m *model) askDeleteHost(h sshconfig.Host) tea.Cmd {
	p, err := m.editor().DeleteHost(m.ctx, h)
	return m.confirm(i18n.Tf("Really delete %s?", h.Name), i18n.T("Delete"), p, err, func() string {
		if m.tags != nil && len(m.tags.Get(h.Names())) > 0 {
			if err := m.tags.Set(h.Names(), nil); err != nil {
				return i18n.Tf("The tags could not be saved: %v", err)
			}
		}
		if text := m.dropNetworksAndFavorites([]sshconfig.Host{h}); text != "" {
			return text
		}
		return i18n.Tf("%s deleted", h.Name)
	})
}

// dropNetworksAndFavorites forgets hosts that are gone. A new one with the same name would
// otherwise get their network and star. It returns what went wrong.
func (m *model) dropNetworksAndFavorites(hosts []sshconfig.Host) string {
	var networks []network.HostEntry
	var names [][]string
	for _, h := range hosts {
		names = append(names, h.Names())
		if m.networks.store != nil && m.networks.store.HostNetwork(h.Names()) != "" {
			networks = append(networks, network.HostEntry{Names: h.Names()})
		}
	}
	if len(networks) > 0 {
		if err := m.networks.store.SetAllHostNetworks(networks); err != nil {
			return i18n.Tf("The networks could not be saved: %v", err)
		}
	}
	for _, kind := range []favorites.Kind{favorites.Host, favorites.Tunnel} {
		if m.favs == nil || !slices.ContainsFunc(names, func(n []string) bool { return m.favs.Has(kind, n) }) {
			continue
		}
		if err := m.favs.SetAll(kind, names, false); err != nil {
			return i18n.Tf("The favorites could not be saved: %v", err)
		}
	}
	return ""
}

// dropTunnel does the same after a forward was deleted. The host may still be there, with
// other forwards or without any.
func (m *model) dropTunnel(h sshconfig.Host) string {
	same := func(o sshconfig.Host) bool { return o.Name == h.Name }
	switch {
	case !slices.ContainsFunc(m.survey.Hosts, same):
		return m.dropNetworksAndFavorites([]sshconfig.Host{h})
	case slices.ContainsFunc(m.tunnels(), func(i int) bool { return same(m.survey.Hosts[i]) }):
		return ""
	case m.favs != nil && m.favs.Has(favorites.Tunnel, h.Names()):
		if err := m.favs.Set(favorites.Tunnel, h.Names(), false); err != nil {
			return i18n.Tf("The favorites could not be saved: %v", err)
		}
	}
	return ""
}

// hostForm creates or changes a host or a jump host.
func (m *model) hostForm(h *sshconfig.Host, bastion bool, name string) tea.Cmd {
	e := m.editor()
	v := edit.Entry{Name: name}
	f := &form{title: i18n.T("New host"), info: i18n.T("Only the full name is needed. Your patterns provide the rest.")}
	if bastion {
		f.title = i18n.T("New jump host")
		f.info = i18n.T("ssh asks for passwords and one-time codes when you connect.")
	}
	var block sshconfig.Block
	several := false
	if h != nil {
		blocks := e.Blocks(*h)
		if len(blocks) == 0 {
			return nil
		}
		block = blocks[0]
		var err error
		if v, err = e.Read(m.ctx, block); err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
		f.title, f.info = i18n.Tf("Edit %s", h.Name), i18n.T("ssc makes a backup before it saves.")
		if several = block.Machines() > 1; several {
			f.info = i18n.Tf("This block applies to several hosts: %s", strings.Join(block.Patterns, " "))
		}
	}
	var now map[string]string
	if h != nil {
		if at := slices.IndexFunc(m.survey.Hosts, func(o sshconfig.Host) bool { return o.Name == h.Name }); at >= 0 {
			now = m.survey.Settings[at].Options
		}
	}
	var (
		addr    = newExample(i18n.T("Full name or IP"), "web03.example.com", v.Address)
		short   = newInput(i18n.T("Short name"), i18n.T("is suggested"), v.Name)
		alias   = newExample(i18n.T("Aliases"), "test_example 192.0.2.7", v.Aliases)
		jumpTo  = newInput(i18n.T("Jump host"), i18n.T("from your patterns, or direct"), v.Jump)
		user    = newInput(i18n.T("User"), i18n.T("from your patterns, or your local user"), v.User)
		port    = newExample(i18n.T("Port"), "22", v.Port)
		key     = newInput(i18n.T("Key file"), i18n.T("default of ssh"), v.Key)
		domains = newExample(i18n.T("Domains behind it"), "*.example.com", "")
		more    = newOptions(v.More, now, m.knownOptions())
	)
	var (
		tagsIn    *input
		networkIn *input

		networkValues []string
	)
	if h != nil {
		suggest(jumpTo, m.suggestJumps(h.Names()...))
	} else {
		suggest(jumpTo, m.suggestJumps())
	}
	suggest(key, suggestKeys())
	domains.note = i18n.T("Hosts with these names go through the jump host. ssc adds a pattern for them.")
	if !several {
		f.fields = append(f.fields, addr, short, alias)
	}
	if !bastion {
		f.fields = append(f.fields, jumpTo)
	}
	f.fields = append(f.fields, user, port, key)
	if bastion && h == nil {
		f.fields = append(f.fields, domains)
	}
	f.fields = append(f.fields, more)
	if !several && !bastion && m.tags != nil {
		var have []string
		if h != nil {
			have = m.tags.Get(h.Names())
		}
		tagsIn = m.tagInput(have)
		f.fields = append(f.fields, tagsIn)
	}
	if !several && m.networks.store != nil {
		currentNetwork := ""
		if h != nil {
			currentNetwork = m.networks.store.HostNetwork(h.Names())
		}
		var labels []string
		labels, networkValues = m.networkChoices(currentNetwork)
		at := slices.IndexFunc(networkValues, func(o string) bool { return strings.EqualFold(o, currentNetwork) })
		networkIn = &input{label: i18n.T("Network"), choices: labels, chosen: at, dropdown: true, note: i18n.T("The VPN or LAN that is needed to reach this host.")}
		f.fields = append(f.fields, networkIn)
	}
	f.read = func() func() (*edit.Plan, error) {
		n := edit.Entry{
			Name: short.value(), Address: addr.value(), Aliases: alias.value(), Jump: jumpTo.value(), User: user.value(),
			Port: port.value(), Key: key.value(), Domains: domains.value(),
		}
		var err error
		if n.More, err = more.opts.all(); err != nil {
			return func() (*edit.Plan, error) { return nil, err }
		}
		if tagsIn != nil {
			if _, err = m.parseTags(tagsIn.value(), nil); err != nil {
				return func() (*edit.Plan, error) { return nil, err }
			}
		}
		if h == nil {
			return func() (*edit.Plan, error) { return e.NewHost(m.ctx, n, bastion) }
		}
		return func() (*edit.Plan, error) { return e.EditHost(m.ctx, *h, block, n) }
	}
	f.show = func(p *edit.Plan) {
		if h != nil || p == nil {
			return
		}
		short.hint, short.example = p.Names[0], true
		if s := p.Inherited; s.Err == nil {
			user.hint, port.hint, jumpTo.hint = s.User, s.Port, jumpLabel(s)
			user.example, jumpTo.example = true, s.ProxyJump != "" && s.ProxyJump != noJump
			for _, in := range more.opts.choices {
				in.hint = s.Options[strings.ToLower(in.label)]
			}
		}
	}
	f.saved = func() string {
		saved := strings.TrimSpace(short.value())
		if saved == "" {
			saved = short.hint
		}
		if several {
			saved = h.Name
		}
		if h != nil {
			m.moveTags(h.Names(), saved)
			m.moveNetwork(h.Names(), saved)
			m.moveFavorite(h.Names(), saved)
			m.moveConnections(h.Names(), saved)
		}
		names := []string{saved}
		if at := slices.IndexFunc(m.survey.Hosts, func(o sshconfig.Host) bool { return containsFold(o.Names(), saved) }); at >= 0 {
			names = m.survey.Hosts[at].Names()
		}
		var saveErr string
		if tagsIn != nil && m.tags != nil {
			if wantTags, err := m.parseTags(tagsIn.value(), m.tags.Get(names)); err == nil && !slices.Equal(m.tags.Get(names), wantTags) {
				if err := m.tags.Set(names, wantTags); err != nil {
					saveErr = i18n.Tf("The tags could not be saved: %v", err)
				}
			}
		}
		if networkIn != nil && m.networks.store != nil {
			wantNetwork := networkValues[networkIn.chosen]
			if !strings.EqualFold(m.networks.store.HostNetwork(names), wantNetwork) {
				if err := m.networks.store.SetHostNetwork(names, wantNetwork); err != nil {
					saveErr = i18n.Tf("The networks could not be saved: %v", err)
				}
			}
		}
		if !bastion {
			m.reveal(saved)
		}
		if saveErr != "" {
			return saveErr
		}
		if h == nil {
			m.steps.title = i18n.Tf("%s created", saved)
			return i18n.Tf("%s created, also usable without ssc: ssh %s", saved, saved)
		}
		return i18n.Tf("%s saved", saved)
	}
	return m.openForm(f)
}

// moveTags keeps the tags of a host whose names have changed.
func (m *model) moveTags(old []string, name string) {
	if m.tags == nil || len(m.tags.Get(old)) == 0 {
		return
	}
	for _, h := range m.survey.Hosts {
		if !containsFold(h.Names(), name) || slices.Equal(h.Names(), old) {
			continue
		}
		list := m.tags.Get(old)
		if m.tags.Set(h.Names(), list) == nil && !slices.ContainsFunc(old, func(o string) bool { return containsFold(h.Names(), o) }) {
			_ = m.tags.Set(old, nil) // at worst, tags of a name that is gone remain
		}
	}
}

// reveal selects a host, even if search or filter would hide it.
func (m *model) reveal(name string) {
	if m.tab != tabHosts || m.grouped() && !m.inGroupNamed(name) {
		m.show(tabHosts)
	}
	m.searching = false
	m.setQuery("")
	for _, h := range m.survey.Hosts {
		if !containsFold(h.Names(), name) {
			continue
		}
		if m.selectHost(h.Name); m.isSelected(h.Name) {
			break
		}
		m.setFilter(tabHosts, map[string][]string{})
		if m.selectHost(h.Name); m.isSelected(h.Name) {
			break
		}
		m.chooseAll()
		m.selectHost(h.Name)
	}
	m.clamp()
}

func (m *model) isSelected(name string) bool {
	h, ok := m.selectedHost()
	return ok && h.Name == name
}

func (m *model) patternForm(b *sshconfig.Block) tea.Cmd {
	e := m.editor()
	var v edit.Entry
	f := &form{title: i18n.T("New pattern"), info: i18n.T("* and ? are allowed, several patterns with spaces, exceptions with ! in front. Values of your existing patterns win.")}
	global, empty := false, false // empty: nothing in config.override yet
	if b != nil {
		f.title, f.info = i18n.Tf("Edit %s", b.Title()), i18n.T("ssc makes a backup before it saves.")
		if b.Match {
			m.say(i18n.T("ssc cannot change Match blocks, please use an editor."), true)
			return nil
		}
		var err error
		v, err = e.Read(m.ctx, *b)
		if path, own := e.Global(); err != nil && path != "" && slices.Equal(b.Patterns, []string{"*"}) {
			// The main file is taboo, but the override file wins over it.
			global, empty, err, v = true, own == nil, nil, edit.Entry{}
			f.info = i18n.Tf("ssc leaves %s alone. Values in %s win over it.", b.File, path)
			if own != nil {
				v, err = e.Read(m.ctx, *own)
			}
		}
		if err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
	}
	var (
		words  = newExample(i18n.T("Pattern"), "*.example.com", v.Name)
		jumpTo = newInput(i18n.T("Jump host"), "", v.Jump)
		user   = newInput(i18n.T("User"), "", v.User)
		port   = newInput(i18n.T("Port"), "", v.Port)
		key    = newInput(i18n.T("Key file"), "", v.Key)
		more   = newOptions(v.More, nil, m.knownOptions())
	)
	words.wild = true
	suggest(jumpTo, m.suggestJumps())
	suggest(key, suggestKeys())
	if !global {
		f.fields = append(f.fields, words)
	}
	f.fields = append(f.fields, jumpTo, user, port, key, more)
	var (
		tagsIn *input
		have   []string
	)
	if m.tags != nil {
		if b != nil {
			have = m.tags.Get([]string{b.Title()})
		}
		tagsIn = m.tagInput(have)
		f.fields = append(f.fields, tagsIn)
	}
	f.read = func() func() (*edit.Plan, error) {
		n := edit.Entry{Name: words.value(), Jump: jumpTo.value(), User: user.value(), Port: port.value(), Key: key.value()}
		var err error
		if n.More, err = more.opts.all(); err != nil {
			return func() (*edit.Plan, error) { return nil, err }
		}
		var want []string
		if tagsIn != nil {
			if want, err = m.parseTags(tagsIn.value(), have); err != nil {
				return func() (*edit.Plan, error) { return nil, err }
			}
		}
		switch {
		case empty && n == (edit.Entry{}) && !slices.Equal(want, have): // only the tags
			return func() (*edit.Plan, error) { return &edit.Plan{}, nil }
		case global:
			return func() (*edit.Plan, error) { return e.EditGlobal(m.ctx, n) }
		case b == nil:
			return func() (*edit.Plan, error) { return e.NewPattern(m.ctx, n) }
		}
		return func() (*edit.Plan, error) { return e.EditPattern(m.ctx, *b, n) }
	}
	f.saved = func() string {
		name, title := words.value(), "Host "+strings.Join(strings.Fields(words.value()), " ")
		if global {
			name, title = "Host *", b.Title()
		}
		if b != nil {
			m.movePatternTags(b.Title(), title)
		}
		if tagsIn != nil {
			if b == nil {
				have = m.tags.Get([]string{title}) // left over from a pattern that an editor has deleted
			}
			if want, err := m.parseTags(tagsIn.value(), have); err == nil && !slices.Equal(want, have) {
				if err := m.tags.Set([]string{title}, want); err != nil {
					return i18n.Tf("The tags could not be saved: %v", err)
				}
			}
		}
		return i18n.Tf("%s saved", name)
	}
	return m.openForm(f)
}

// movePatternTags keeps the tags of a pattern that has changed, or drops them without a new
// title. They stay as long as another block has the same patterns.
func (m *model) movePatternTags(old, title string) {
	if m.tags == nil || old == title {
		return
	}
	list := m.tags.Get([]string{old})
	if len(list) == 0 {
		return
	}
	var entries []tags.Entry
	if !slices.ContainsFunc(m.survey.Patterns, func(b sshconfig.Block) bool { return b.Title() == old }) {
		entries = append(entries, tags.Entry{Names: []string{old}})
	}
	if title != "" {
		entries = append(entries, tags.Entry{Names: []string{title}, Tags: list})
	}
	_ = m.tags.SetAll(entries) // at worst, tags of a pattern that is gone remain
}

// askTunnelKind is the first step for a new tunnel.
func (m *model) askTunnelKind(host string) {
	d := &menu{title: i18n.T("New tunnel")}
	for _, k := range []sshconfig.ForwardKind{sshconfig.LocalForward, sshconfig.RemoteForward, sshconfig.DynamicForward} {
		d.items = append(d.items, menuItem{label: tunnelTitle(k), run: func() tea.Cmd {
			return m.tunnelForm(nil, nil, edit.Tunnel{Host: host, Kind: k})
		}})
	}
	m.openMenu(d)
}

func tunnelTitle(k sshconfig.ForwardKind) string {
	switch k {
	case sshconfig.RemoteForward:
		return i18n.T("Open a local service on the target (-R)")
	case sshconfig.DynamicForward:
		return i18n.T("SOCKS proxy through the target (-D)")
	}
	return i18n.T("Open a service of the target here (-L)")
}

// tunnelForm creates a tunnel, or changes the forward old in a block of h.
func (m *model) tunnelForm(h *sshconfig.Host, block *sshconfig.Block, old edit.Tunnel) tea.Cmd {
	e := m.editor()
	f := &form{title: tunnelTitle(old.Kind), info: i18n.T("ssc makes a backup before it saves.")}
	if h != nil {
		f.title, f.info = i18n.Tf("Edit %s", h.Name), f.title+". "+f.info
	}
	host := newExample(i18n.T("Host"), "web01", old.Host)
	host.help = i18n.T("The target of the tunnel. Enter shows the hosts that ssc knows.")
	suggest(host, m.suggestHosts())
	listenAt := newExample(i18n.T("Port on your computer"), "8080", old.Listen)
	target := newExample(i18n.T("Service, seen from the target"), "localhost:8080", old.Target)
	if old.Kind == sshconfig.RemoteForward {
		listenAt.label, target.label = i18n.T("Port on the target"), i18n.T("Service, seen from your computer")
	}
	if h == nil {
		f.info = i18n.T("The tunnel gets an entry of its own and also works without ssc: ssh -N name")
		f.fields = append(f.fields, host)
		if old.Host != "" {
			f.cursor = 1
		}
	}
	f.fields = append(f.fields, listenAt)
	if old.Kind != sshconfig.DynamicForward {
		f.fields = append(f.fields, target)
	}
	called := newExample(i18n.T("Name"), "", "")
	if h != nil {
		called = newInput(i18n.T("Name"), h.Name, h.Name)
	}
	if h == nil || edit.OwnTunnel(*block) { // otherwise the name is the one of the host
		called.note = i18n.T("The tunnel is also ssh -N with this name.")
		f.fields = append(f.fields, called)
	}
	name := ""
	f.read = func() func() (*edit.Plan, error) {
		n := edit.Tunnel{Name: called.value(), Host: host.value(), Kind: old.Kind, Listen: listenAt.value(), Target: target.value()}
		if h == nil {
			return func() (*edit.Plan, error) { p, _, err := e.NewTunnel(m.ctx, n); return p, err }
		}
		return func() (*edit.Plan, error) { return e.EditTunnel(m.ctx, *h, *block, old, &n) }
	}
	f.show = func(p *edit.Plan) {
		if p != nil {
			name = p.Names[0]
			if h == nil && called.value() == "" {
				called.hint = name
			}
		}
	}
	f.saved = func() string {
		if h != nil {
			m.moveTags(h.Names(), name)
			m.moveFavorite(h.Names(), name)
			m.moveConnections(h.Names(), name)
		}
		m.show(tabTunnels)
		for pos, i := range m.visible(tabTunnels) {
			if m.survey.Hosts[m.tunnels()[i]].Name == name {
				m.cursor[tabTunnels] = pos
			}
		}
		m.clamp()
		m.steps.title = i18n.Tf("%s saved", name)
		return i18n.Tf("%s saved, Enter starts it", name)
	}
	return m.openForm(f)
}

func (m *model) changeTunnel(h sshconfig.Host, remove bool) tea.Cmd {
	if m.open.tunnels[h.Name] {
		m.say(i18n.Tf("Tunnel %s is running, stop it with Enter first", h.Name), true)
		return nil
	}
	e := m.editor()
	list, blocks := e.ReadTunnels(h)
	change := func(i int) tea.Cmd {
		if !remove {
			return m.tunnelForm(&h, &blocks[i], list[i])
		}
		p, err := e.EditTunnel(m.ctx, h, blocks[i], list[i], nil)
		return m.confirm(i18n.Tf("Really delete %s?", list[i].Listen+" "+list[i].Target), i18n.T("Delete"), p, err,
			func() string {
				if text := m.dropTunnel(h); text != "" {
					return text
				}
				return i18n.Tf("%s deleted", list[i].Listen)
			})
	}
	switch len(list) {
	case 0:
		m.say(i18n.T("This forward comes from a pattern, change it there"), true)
		return nil
	case 1:
		return change(0)
	}
	d := &menu{title: i18n.Tf("Forwards of %s", h.Name), enter: i18n.T("edit")}
	if remove {
		d.enter = i18n.T("delete")
	}
	for i, t := range list {
		d.items = append(d.items, menuItem{label: strings.TrimSpace(t.Kind.Keyword() + " " + t.Listen + " " + t.Target), run: func() tea.Cmd { return change(i) }})
	}
	m.openMenu(d)
	return nil
}

// fixProblem solves a problem, if ssc can do that.
func (m *model) fixProblem(p sshconfig.Problem) tea.Cmd {
	switch p.Kind {
	case sshconfig.ShortNamesDiffer:
		m.askShortNames()
	case sshconfig.BracketPattern:
		m.askPatternFix(p)
	case sshconfig.IncludeInBlock, sshconfig.IncludeLate:
		return m.askSetup()
	default:
		m.say(i18n.T("ssc cannot fix this by itself, see the suggestion"), false)
	}
	return nil
}

func fixable(p sshconfig.Problem) bool {
	return slices.Contains([]sshconfig.Kind{sshconfig.ShortNamesDiffer, sshconfig.BracketPattern, sshconfig.IncludeInBlock, sshconfig.IncludeLate}, p.Kind)
}

// fixSelectedPattern is the same from the view of the patterns.
func (m *model) fixSelectedPattern() {
	i, ok := m.selected()
	if !ok {
		return
	}
	b := m.survey.Patterns[i]
	for _, p := range m.survey.Problems {
		if p.Kind == sshconfig.BracketPattern && p.File == b.File && p.Line == b.Line {
			m.askPatternFix(p)
			return
		}
	}
	m.say(i18n.T("This pattern needs no correction"), false)
}

func (m *model) askPatternFix(problem sshconfig.Problem) {
	d := &menu{title: i18n.Tf("Replace %s by", problem.Subject)}
	for _, s := range problem.Suggestions {
		label := i18n.Tf("Hosts: %s", s)
		if strings.Contains(s, "?") {
			label = i18n.Tf("Pattern, also matches other hosts: %s", s)
		}
		d.items = append(d.items, menuItem{label: label, run: func() tea.Cmd {
			p, err := m.editor().FixPattern(m.ctx, problem, s)
			return m.confirm(i18n.Tf("Replace %s by", problem.Subject), i18n.T("Save"), p, err, func() string { return i18n.Tf("%s saved", s) })
		}})
	}
	m.openMenu(d)
}

// askSetup offers what is missing for ssh to read the files of ssc.
func (m *model) askSetup() tea.Cmd {
	p, err := m.editor().Setup(m.ctx)
	if err == nil && p == nil {
		m.say(i18n.T("Your SSH config is set up for ssc"), false)
		return nil
	}
	if err != nil && m.survey != nil {
		m.say(i18n.T("The config needs this line at its top: Include ~/.ssh/config.d/*")+". "+oneLine(err.Error()), true)
		return nil
	}
	if m.survey != nil {
		return m.confirm(i18n.T("Put at the top of your SSH config"), i18n.T("Save"), p, err, func() string { return i18n.T("Include set up") })
	}
	cmd := m.confirm(i18n.T("No SSH config found. Create this one?"), i18n.T("Create"), p, err, func() string { return i18n.Tf("%s created", m.path) })
	if d := m.menu; d != nil { // there is nothing to go back to, and Esc never ends ssc
		quit := func() tea.Cmd {
			m.loadErr = fs.ErrNotExist
			return tea.Quit
		}
		d.items[0] = menuItem{label: i18n.T("Quit"), enter: i18n.T("quit"), run: quit}
		d.cancel = func() tea.Cmd { m.menu = d; return nil }
		d.other = func(name string) (tea.Cmd, bool) {
			if name != "q" {
				return nil, false
			}
			return quit(), true
		}
	}
	return cmd
}

func missing(err error) bool { return errors.Is(err, fs.ErrNotExist) }
