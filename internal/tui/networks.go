package tui

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

type (
	networkState struct {
		path        string // empty without a place for the file
		store       *network.Store
		err         string
		checker     network.Checker
		results     map[string]networkResult // lower-case network name -> last check result
		checking    bool
		fingerprint string      // digest of active local interfaces/IPs
		recheck     []time.Time // when to look again after the network has changed
		known       networkKnown
	}
	networkResult struct {
		network.Result
		at time.Time
	}
	// networkKnown keeps what is asked for every row. It holds for as long as key is the same.
	networkKnown struct {
		key     networkKey
		catalog network.Catalog
		hops    map[string]networkHop
		unclear []unclearNetwork
		asked   bool // unclear is filled
	}
	networkKey struct {
		store    *network.Store
		saves    int
		survey   *sshconfig.Survey
		networks *hostlist.Network
		jumps    *hostlist.JumpHost
		hosts    *hostlist.Host
		counts   [3]int
	}
	networkHop struct {
		names     []string
		proxyJump string
		ok        bool
	}
	networkRow struct {
		hostlist.Network
		list string // name of the shared list, empty for an own one
	}
	networksCheckedMsg struct {
		results     map[string]network.Result
		fingerprint string
		loud        bool
	}
)

func (r networkRow) source() string {
	if r.list == "" {
		return i18n.T("local")
	}
	return i18n.Tf("list %s", r.list)
}

func (m *model) openNetworks() {
	if m.networks.path == "" {
		return
	}
	store, err := network.Open(m.networks.path)
	if m.networks.store, m.networks.err = store, ""; err != nil {
		m.networks.store, m.networks.err = nil, i18n.Tf("The networks cannot be read: %v", oneLine(err.Error()))
	}
}

func (m *model) hasNetworkStore() bool {
	if m.networks.store == nil {
		m.say(cmp.Or(m.networks.err, i18n.T("There is no folder for the networks")), true)
	}
	return m.networks.store != nil
}

func (m *model) networkCatalog() network.Catalog { return m.knownNetworks().catalog }

func (m *model) knownNetworks() *networkKnown {
	c := m.lists.combined
	key := networkKey{
		store: m.networks.store, survey: m.survey,
		networks: first(c.Networks), jumps: first(c.JumpHosts), hosts: first(c.Hosts),
		counts: [3]int{len(c.Networks), len(c.JumpHosts), len(c.Hosts)},
	}
	if key.store != nil {
		key.saves = key.store.Saves()
	}
	if k := &m.networks.known; k.hops == nil || k.key != key {
		*k = networkKnown{key: key, catalog: network.BuildCatalog(c, m.networks.store), hops: map[string]networkHop{}}
	}
	return &m.networks.known
}

// first tells lists apart that were combined at different times.
func first[T any](list []T) *T {
	if len(list) == 0 {
		return nil
	}
	return &list[0]
}

func (m *model) networkRows() []networkRow {
	var out []networkRow
	seen := map[string]bool{}
	if m.networks.store != nil {
		for _, v := range m.networks.store.Networks() {
			key := strings.ToLower(v.Name)
			seen[key] = true
			out = append(out, networkRow{Network: v})
		}
	}
	for _, v := range m.lists.combined.Networks {
		key := strings.ToLower(v.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, networkRow{Network: v, list: m.lists.combined.NetworkFrom[key]})
	}
	slices.SortStableFunc(out, func(a, b networkRow) int { return natural.Compare(a.Name, b.Name) })
	return out
}

func (m *model) selectedNetwork() (networkRow, bool) {
	i, ok := m.selected()
	if !ok || m.tab != tabNetworks {
		return networkRow{}, false
	}
	rows := m.networkRows()
	if i >= len(rows) {
		return networkRow{}, false
	}
	return rows[i], true
}

func (m *model) networkResultOf(name string) (networkResult, bool) {
	r, ok := m.networks.results[strings.ToLower(name)]
	return r, ok
}

func (m *model) networkUpCount() int {
	up := 0
	for _, r := range m.networkRows() {
		if res, ok := m.networkResultOf(r.Name); ok && res.State == network.Up {
			up++
		}
	}
	return up
}

func (m *model) networkStatus(name string) (text string, look lipgloss.Style) {
	if m.networks.checking {
		return i18n.T("checking …"), draw.Dim
	}
	r, ok := m.networkResultOf(name)
	if !ok || r.State == network.Unknown {
		return i18n.T("not checked"), draw.Dim
	}
	if r.State == network.Up {
		return i18n.T("connected"), draw.Good
	}
	return i18n.T("disconnected"), draw.Warn
}

func (m *model) networkMark(name string) string {
	if m.networks.checking {
		return "… "
	}
	r, ok := m.networkResultOf(name)
	if !ok || r.State == network.Unknown {
		return "· "
	}
	if r.State == network.Up {
		return draw.StateMark(true)
	}
	return draw.NetworkMark
}

// networkHop resolves a jump host name to all its known names and its own ProxyJump.
func (m *model) networkHop(name string) (names []string, proxyJump string, ok bool) {
	if m.survey == nil {
		return nil, "", false
	}
	hops, key := m.knownNetworks().hops, strings.ToLower(name)
	hop, known := hops[key]
	if !known {
		hop = m.findHop(name)
		hops[key] = hop
	}
	return hop.names, hop.proxyJump, hop.ok
}

func (m *model) findHop(name string) (hop networkHop) {
	add := func(names []string, s sshconfig.Settings) {
		for _, n := range append(names, s.HostName) {
			if n != "" && !containsFold(hop.names, n) {
				hop.names = append(hop.names, n)
			}
		}
		if !hop.ok {
			hop.proxyJump, hop.ok = s.ProxyJump, true
		}
	}
	if b, found := m.bastion(name); found {
		add(b.Names(), b.Settings)
	}
	// As a host, it may have a network under a name that no ProxyJump uses.
	for i, h := range m.survey.Hosts {
		if containsFold(h.Names(), name) {
			add(h.Names(), m.survey.Settings[i])
			break
		}
	}
	return hop
}

func (m *model) networkOfHost(i int) (network.Requirement, bool) {
	return m.networkOfTarget(m.survey.Hosts[i].Names(), m.survey.Settings[i])
}

// networkNames are all networks that a host needs, also those of its jump hosts, but none that is
// only possible.
func (m *model) networkNames(i int) []string {
	var out []string
	for _, req := range m.requiredNetworks(m.survey.Hosts[i].Names(), m.survey.Settings[i]) {
		if len(req.Options) == 0 {
			out = append(out, req.Name)
		}
	}
	return out
}

func (m *model) requiredNetworks(names []string, s sshconfig.Settings) []network.Requirement {
	cat := m.networkCatalog()
	if len(cat.HostNetworks) == 0 {
		return nil
	}
	list := slices.Clone(names)
	if s.HostName != "" && !containsFold(list, s.HostName) {
		list = append(list, s.HostName)
	}
	return cat.Require(list, s.ProxyJump, m.networkHop)
}

func (m *model) networkOfTarget(names []string, s sshconfig.Settings) (network.Requirement, bool) {
	reqs := m.requiredNetworks(names, s)
	if len(reqs) == 0 {
		return network.Requirement{}, false
	}
	// Prefer a disconnected defined network if several are required.
	for _, req := range reqs {
		if req.Defined {
			if r, ok := m.networkResultOf(req.Name); ok && r.State == network.Down {
				return req, true
			}
		}
	}
	return reqs[0], true
}

func (m *model) networkBlocked(names []string, s sshconfig.Settings) (network.Requirement, bool) {
	req, ok := m.networkOfTarget(names, s)
	if !ok || !req.Defined {
		return network.Requirement{}, false
	}
	r, known := m.networkResultOf(req.Name)
	return req, known && r.State == network.Down
}

func (m *model) networkAffected(networkName string) []string {
	if m.survey == nil {
		return nil
	}
	var out []string
	for i, h := range m.survey.Hosts {
		if containsFold(m.networkNames(i), networkName) {
			out = append(out, h.Name)
		}
	}
	return out
}

func (m *model) hostNetworks() []string {
	if m.survey == nil {
		return nil
	}
	var out []string
	for i := range m.survey.Hosts {
		for _, name := range m.networkNames(i) {
			if !containsFold(out, name) {
				out = append(out, name)
			}
		}
	}
	slices.SortFunc(out, natural.Compare)
	return out
}

// checkNetworks checks all known networks in the background.
func (m *model) checkNetworks(loud bool) tea.Cmd {
	rows := m.networkRows()
	if len(rows) == 0 {
		m.networks.results = nil
		m.networks.checking = false
		return nil
	}
	m.networks.checking = true
	checker := m.networks.checker
	return func() tea.Msg {
		net := network.Fingerprint() // before the checks: what changes meanwhile counts as new
		found := make([]network.Result, len(rows))
		var all sync.WaitGroup
		for i, r := range rows {
			all.Go(func() { found[i] = checker.Check(m.ctx, r.Network) })
		}
		all.Wait()
		results := make(map[string]network.Result, len(rows))
		for i, r := range rows {
			results[strings.ToLower(r.Name)] = found[i]
		}
		return networksCheckedMsg{results: results, fingerprint: net, loud: loud}
	}
}

// followNetwork checks the networks again when the network has changed. Name resolution and
// routes often follow some seconds after the address, which nothing else would notice.
func (m *model) followNetwork(net string) tea.Cmd {
	if net == "" || m.networks.checking {
		return nil
	}
	now, v := m.now(), &m.networks
	if net != v.fingerprint {
		v.fingerprint = net
		v.recheck = []time.Time{now.Add(4 * time.Second), now.Add(12 * time.Second), now.Add(30 * time.Second)}
		return m.checkNetworks(false)
	}
	if len(v.recheck) == 0 || now.Before(v.recheck[0]) {
		return nil
	}
	v.recheck = v.recheck[1:]
	if m.networkUpCount() == len(m.networkRows()) {
		return nil
	}
	return m.checkNetworks(false)
}

func (m *model) gotNetworks(msg networksCheckedMsg) tea.Cmd {
	m.networks.checking = false
	if msg.fingerprint != "" {
		m.networks.fingerprint = msg.fingerprint
	}
	if m.networks.results == nil {
		m.networks.results = map[string]networkResult{}
	}
	var cameUp []string
	now := m.now()
	for key, res := range msg.results {
		if prev, ok := m.networks.results[key]; ok && prev.State == network.Down && res.State == network.Up {
			cameUp = append(cameUp, key)
		}
		m.networks.results[key] = networkResult{Result: res, at: now}
	}
	if msg.loud {
		up, total := 0, len(msg.results)
		for _, res := range msg.results {
			if res.State == network.Up {
				up++
			}
		}
		m.say(i18n.Tf("%d of %d networks connected", up, total), up < total)
	}
	if len(cameUp) == 0 || m.survey == nil {
		return nil
	}
	// Clear stale tried/results so autoReach immediately re-checks hosts whose network came up.
	m.reach.prepare()
	for i := range m.survey.Hosts {
		if slices.ContainsFunc(m.networkNames(i), func(n string) bool { return slices.Contains(cameUp, strings.ToLower(n)) }) {
			key := m.hostTargets(i)[0].target()
			delete(m.reach.tried, key)
			delete(m.reach.results, key)
		}
	}
	return m.autoReach()
}

// pathPieces renders the connection path including any required network and shared jump host state.
// Only the next disconnected link is highlighted with draw.Warn.
func (m *model) pathPieces(names []string, s sshconfig.Settings) []draw.Piece {
	req, hasNetwork := m.networkOfTarget(names, s)
	jump := jumpLabel(s)
	hasJump := jump != i18n.T("direct")
	if !hasNetwork && !hasJump {
		return []draw.Piece{{Text: sshconfig.Clean(jump), Style: draw.Jump}}
	}
	var out []draw.Piece
	networkDown := false
	if hasNetwork {
		look, prefix := draw.Dim, ""
		if req.Defined {
			if r, ok := m.networkResultOf(req.Name); ok {
				switch r.State {
				case network.Up:
					look, prefix = draw.Good, draw.StateMark(true)
				case network.Down:
					look, prefix, networkDown = draw.Warn, draw.NetworkMark, true
				}
			}
		}
		out = append(out,
			draw.Piece{Text: prefix + i18n.Tf("network %s", sshconfig.Clean(req.Label())), Style: look},
			draw.Piece{Text: " → ", Style: draw.Dim},
		)
	}
	if hasJump {
		if hops := sshconfig.JumpHosts(s.ProxyJump); len(hops) > 0 {
			blocked := networkDown
			for _, hop := range hops {
				text, look := sshconfig.Clean(hop), draw.Jump
				if b, known := m.bastion(hop); known && m.control.CanShare(b.Settings) {
					if m.open.bastions[b.Dest] {
						text, look = draw.StateMark(true)+text, draw.Good
					} else {
						text = draw.StateMark(false) + text
						if blocked {
							look = draw.Dim
						} else {
							look, blocked = draw.Warn, true
						}
					}
				}
				out = append(out,
					draw.Piece{Text: text, Style: look},
					draw.Piece{Text: " → ", Style: draw.Dim},
				)
			}
		} else {
			out = append(out,
				draw.Piece{Text: sshconfig.Clean(jump), Style: draw.Jump},
				draw.Piece{Text: " → ", Style: draw.Dim},
			)
		}
	}
	out = append(out, draw.Piece{Text: i18n.T("target"), Style: draw.Jump})
	return out
}

func (m *model) confirmNetwork(hostName string, req network.Requirement, yes string, proceed func() tea.Cmd) tea.Cmd {
	why := i18n.Tf("%s needs the network %s.", hostName, req.Name)
	if req.Via != "" {
		why = i18n.Tf("%s needs the network %s (via %s).", hostName, req.Name, req.Via)
	}
	d := &menu{
		title:  i18n.Tf("The network %s is not connected", req.Name),
		dialog: true,
		items: []menuItem{
			cancelItem(),
			{label: yes, enter: yes, run: proceed},
			{heading: true},
			{heading: true, label: why},
			{heading: true, label: i18n.Tf("Checks: %s", req.Network.Summary())},
		},
	}
	m.openMenu(d)
	return nil
}

func (m *model) describeNetwork(r networkRow, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) {
	status, look := m.networkStatus(r.Name)
	mark := m.networkMark(r.Name)
	title(draw.IconPath, i18n.T("Connection"))
	field(i18n.T("Status"), mark+status, look)
	res, hasRes := m.networkResultOf(r.Name)
	switch {
	case hasRes && res.State == network.Up:
		field(i18n.T("Result"), res.Via, draw.Good)
	case hasRes && res.State == network.Down:
		field(i18n.T("Result"), res.Reason, draw.Warn)
	default:
		field(i18n.T("Result"), "", draw.Dim)
	}
	// All checks have to succeed, and the first that does not is the last one that runs.
	checkField := func(name, value string, kind network.CheckKind) {
		look := draw.Base
		switch {
		case value == "" || !hasRes || res.State == network.Unknown:
		case res.State == network.Up || kind < res.Kind:
			value, look = draw.StateMark(true)+value, draw.Good
		case kind == res.Kind:
			value, look = draw.NetworkMark+value, draw.Warn
		}
		field(name, value, look)
	}
	title(draw.IconNetwork, i18n.T("Checks"))
	checkField(i18n.T("Subnets"), strings.Join(r.Subnets, ", "), network.CheckSubnet)
	checkField("DNS", r.DNSText(), network.CheckDNS)
	checkField(i18n.T("Probe"), r.Probe, network.CheckProbe)
	title(draw.IconFile, i18n.T("Source"))
	if r.list == "" {
		add(draw.Dim.Render(sshconfig.Clean(m.networks.path)))
	} else {
		add(draw.Dim.Render(i18n.Tf("from the list %s", sshconfig.Clean(r.list))))
	}
	if m.column().side { // they are beside it
		return
	}
	title(draw.IconHost, i18n.T("Hosts"))
	affected := m.networkAffected(r.Name)
	for _, h := range affected {
		add(draw.Base.Render(sshconfig.Clean(h)))
	}
	if len(affected) == 0 {
		add(draw.Dim.Render(i18n.T("None")))
	}
}

func (m *model) networkCommand(name string) tea.Cmd {
	switch name {
	case "n":
		return m.newNetwork()
	case "p", "P", "enter":
		return m.checkNetworks(true)
	}
	r, ok := m.selectedNetwork()
	if !ok {
		return nil
	}
	at := slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == r.list })
	switch old := r.Network; name {
	case "e":
		if at >= 0 {
			l := m.lists.all[at]
			return m.listNetworkForm(l, l.used, &old, old, func(c hostlist.NetworkChange) { m.askPublish(at, c) })
		}
		return m.ownNetworkForm(&old)
	case "D":
		if at >= 0 {
			m.askPublish(at, hostlist.NetworkChange{Old: &old})
			return nil
		}
		m.askDeleteNetwork(old)
	case "L":
		if at >= 0 {
			return m.networkCommand("e")
		}
		return m.askList(old.Name, func(at int) tea.Cmd {
			l := m.lists.all[at]
			return m.listNetworkForm(l, l.used, nil, old, func(c hostlist.NetworkChange) { m.askPublish(at, c) })
		})
	}
	return nil
}

func (m *model) newNetwork() tea.Cmd {
	if !m.hasNetworkStore() {
		return nil
	}
	return m.ownNetworkForm(nil)
}

func (m *model) ownNetworkForm(old *hostlist.Network) tea.Cmd {
	var v hostlist.Network
	f := &form{title: i18n.T("New network"), info: i18n.T("Only you have this network. L writes it to a shared list.")}
	if old != nil {
		v, f.title = *old, i18n.Tf("Edit %s", old.Name)
	}
	return m.networkForm(f, m.networks.store.List(), old, v, func(c hostlist.NetworkChange) tea.Cmd {
		if changes, ok := m.saveNetwork(c); ok {
			m.selectNetwork(c.New.Name)
			m.sayDone(i18n.Tf("Network %s saved", c.New.Name), changes)
			return m.checkNetworks(false)
		}
		return nil
	})
}

func (m *model) listNetworkForm(l sharedList, now hostlist.List, old *hostlist.Network, v hostlist.Network, then func(hostlist.NetworkChange)) tea.Cmd {
	f := &form{title: i18n.Tf("New network in the list %s", l.source.Name), info: i18n.T("Everybody who uses the list gets this network.")}
	if old != nil {
		f.title = i18n.Tf("Edit %s in the list %s", old.Name, l.source.Name)
	}
	return m.networkForm(f, now, old, v, func(c hostlist.NetworkChange) tea.Cmd {
		then(c)
		return nil
	})
}

func (m *model) networkForm(f *form, now hostlist.List, old *hostlist.Network, v hostlist.Network, then func(hostlist.NetworkChange) tea.Cmd) tea.Cmd {
	var (
		name    = newExample(i18n.T("Name"), "corp", v.Name)
		subnets = newExample(i18n.T("Subnets"), "192.0.2.0/24 198.51.100.0/24", strings.Join(v.Subnets, " "))
		dns     = newExample("DNS", "intranet.example.com", v.DNS)
		answer  = newExample(i18n.T("DNS address"), "192.0.2.0/24", v.DNSAddress)
		probe   = newExample(i18n.T("Probe"), "192.0.2.1:443", v.Probe)
	)
	subnets.note = i18n.T("IP ranges of the VPN or LAN. This computer needs an address in one of them.")
	dns.note = i18n.T("An internal host name that resolves only in this network.")
	answer.note = i18n.T("The address or range that the name must lead to, for networks where every name resolves.")
	probe.note = i18n.T("An internal host:port that only answers in this network, over TCP.")
	f.fields = []*input{name, subnets, dns, answer, probe}
	if f.info != "" {
		f.info += " "
	}
	f.info += i18n.T("It counts as connected if all checks that you fill in succeed.")
	read := func() (hostlist.NetworkChange, error) {
		n := hostlist.Network{
			Name:       strings.TrimSpace(name.value()),
			Subnets:    edit.SplitNames(subnets.value()),
			DNS:        strings.TrimSpace(dns.value()),
			DNSAddress: strings.TrimSpace(answer.value()),
			Probe:      strings.TrimSpace(probe.value()),
		}
		c := hostlist.NetworkChange{Old: old, New: &n}
		if n.Name == "" {
			return c, errors.New(i18n.T("A network needs a name."))
		}
		if wrong := n.Check(); len(wrong) > 0 {
			return c, wrong[0]
		}
		d := hostlist.Draft{Base: now}
		return c, d.Add(c)
	}
	f.read = func() func() (*edit.Plan, error) {
		c, err := read()
		return func() (*edit.Plan, error) { return editPreview(c), err }
	}
	f.then = func() tea.Cmd {
		c, _ := read()
		return then(c)
	}
	return m.openForm(f)
}

func (m *model) draftNetwork(old *hostlist.Network, v hostlist.Network) tea.Cmd {
	l := m.edited()
	return m.listNetworkForm(*l, l.work, old, v, func(c hostlist.NetworkChange) {
		m.addEdit(c)
		m.selectEntry(c.New.Name)
	})
}

func (m *model) saveNetwork(c hostlist.NetworkChange) (changes []edit.FileChange, ok bool) {
	var err error
	changes = watching(m.networks.path, func() {
		err = m.writing.do(func() error { return m.networks.store.ChangeNetwork(c) })
	})
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil, false
	}
	m.clamp()
	return changes, true
}

func (m *model) selectNetwork(name string) {
	rows := m.networkRows()
	for pos, i := range m.visible(tabNetworks) {
		if rows[i].Name == name && rows[i].list == "" {
			m.cursor[tabNetworks] = pos
		}
	}
	m.clamp()
}

func (m *model) askDeleteNetwork(v hostlist.Network) {
	yes := i18n.T("Delete")
	m.openMenu(&menu{
		title:  i18n.Tf("Really delete %s?", v.Name),
		dialog: true,
		items: []menuItem{
			cancelItem(),
			{label: yes, enter: yes, run: func() tea.Cmd {
				if changes, ok := m.saveNetwork(hostlist.NetworkChange{Old: &v}); ok {
					m.sayDone(i18n.Tf("%s deleted", v.Name), changes)
				}
				return nil
			}},
		},
	})
}

// networkMenu assigns a local network to the selected host(s) or bastion.
func (m *model) networkMenu() {
	if !m.hasNetworkStore() {
		return
	}
	switch m.tab {
	case tabHosts:
		if rows, _ := m.markedHosts(); len(rows) > 0 {
			hosts := make([][]string, len(rows))
			for i, row := range rows {
				hosts[i] = m.survey.Hosts[row].Names()
			}
			m.chooseNetwork(i18n.Count(len(rows), "Network for %d host", "Network for %d hosts", len(rows)), hosts, nil, "")
		} else if i, ok := m.selected(); ok {
			h, note := m.survey.Hosts[i], ""
			var options []string
			req, has := m.networkOfHost(i)
			switch lh, listed := m.listHost(i); {
			case has && req.Via != "":
				note = i18n.Tf("Inherited: %s (via %s)", req.Label(), req.Via)
			case listed && lh.Network != "":
				note = i18n.Tf("From a list: %s", lh.Network)
			case len(req.Options) > 0:
				options = req.Options
			}
			m.chooseNetwork(i18n.Tf("Network for %s", h.Name), [][]string{h.Names()}, options, note)
		}
	case tabBastions:
		if i, ok := m.selected(); ok {
			b := m.survey.Bastions[i]
			req, _ := m.networkOfTarget(b.Names(), b.Settings)
			m.chooseNetwork(i18n.Tf("Network for %s", b.Name), [][]string{savedNames(b)}, req.Options, "")
		}
	}
}

// chooseNetwork opens the menu with the networks for hosts, each with all its names. The options are
// those that the address of the host stands for.
func (m *model) chooseNetwork(title string, hosts [][]string, options []string, note string) {
	current := m.networks.store.HostNetwork(hosts[0])
	for _, names := range hosts[1:] {
		if !strings.EqualFold(m.networks.store.HostNetwork(names), current) {
			current = "\x00"
			break
		}
	}
	assign := func(networkName string) tea.Cmd {
		next := make([]network.HostEntry, len(hosts))
		for i, names := range hosts {
			next[i] = network.HostEntry{Names: names, Network: networkName}
		}
		var err error
		changes := watching(m.networks.path, func() {
			err = m.writing.do(func() error { return m.networks.store.SetAllHostNetworks(next) })
		})
		if err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
		switch networkName {
		case "":
			m.sayDone(i18n.T("Network removed"), changes)
		case network.None:
			m.sayDone(i18n.T("No network needed, saved"), changes)
		default:
			m.sayDone(i18n.Tf("Network %s set", networkName), changes)
		}
		m.clamp() // a message may be gone
		return m.checkNetworks(false)
	}
	d := &menu{
		title: title,
		keys:  []menuKey{{key: 'n', text: i18n.T("new network"), start: func(int) tea.Cmd { return m.newNetwork() }}},
	}
	labels, values := m.networkChoices(current)
	for i, value := range values {
		d.items = append(d.items, choice(strings.EqualFold(current, value), labels[i], func() tea.Cmd { return assign(value) }))
	}
	if len(options) > 0 {
		note = i18n.Tf("The address fits: %s", network.Requirement{Options: options}.Label())
	}
	if note != "" {
		d.items = append(d.items, menuItem{label: note, heading: true})
	}
	m.openMenu(d)
}

// networkChoices are the networks that a host can have: without an assignment what the lists say
// counts, then all networks, and that it needs none. current is there even if nobody defines it.
func (m *model) networkChoices(current string) (labels, values []string) {
	values = []string{""}
	for _, r := range m.networkRows() {
		values = append(values, r.Name)
	}
	if current != network.None && current != "\x00" && !containsFold(values, current) {
		values = append(values, current)
	}
	labels = slices.Clone(values)
	labels[0] = i18n.T("automatic")
	return append(labels, i18n.T("none")), append(values, network.None)
}

// unclearNetwork is a host or jump host whose network only the user can tell.
type unclearNetwork struct {
	name    string
	names   []string // ssc saves the choice under the last one
	address string
	options network.Requirement
}

// unclearNetworks returns each of them once. What is behind a jump host waits for that one.
func (m *model) unclearNetworks() []unclearNetwork {
	known := m.knownNetworks()
	if known.asked || m.survey == nil {
		return known.unclear
	}
	known.asked = true
	seen := map[string]bool{}
	add := func(name string, names []string, s sshconfig.Settings) {
		for _, req := range m.requiredNetworks(names, s) {
			if len(req.Options) == 0 || req.Via != "" || slices.ContainsFunc(names, func(n string) bool { return seen[strings.ToLower(n)] }) {
				continue
			}
			seen[strings.ToLower(name)] = true
			known.unclear = append(known.unclear, unclearNetwork{name: name, names: names, address: s.HostName, options: req})
		}
	}
	for _, b := range m.survey.Bastions {
		add(b.Name, savedNames(b), b.Settings)
	}
	for i, h := range m.survey.Hosts {
		add(h.Name, h.Names(), m.survey.Settings[i])
	}
	return known.unclear
}

func (u unclearNetwork) message(m *model) message {
	return message{
		level: levelInfo, text: i18n.Tf("Which network does %s need: %s?", u.name, u.options.Label()),
		detail: func() []string {
			return []string{i18n.Tf("The shared lists have the address %s for hosts in different networks, so ssc cannot tell which one it is. Your choice stays on this computer.", u.address)}
		},
		enter: i18n.T("choose"), button: i18n.T("Choose"),
		run: func() tea.Cmd {
			if m.hasNetworkStore() {
				m.chooseNetwork(i18n.Tf("Network for %s", u.name), [][]string{u.names}, u.options.Options, "")
			}
			return nil
		},
	}
}

func (m *model) moveNetwork(old []string, name string) {
	if m.networks.store == nil {
		return
	}
	current := m.networks.store.HostNetwork(old)
	if current == "" {
		return
	}
	for _, h := range m.survey.Hosts {
		if !containsFold(h.Names(), name) || slices.Equal(h.Names(), old) {
			continue
		}
		if m.networks.store.SetHostNetwork(h.Names(), current) == nil && !slices.ContainsFunc(old, func(o string) bool { return containsFold(h.Names(), o) }) {
			_ = m.networks.store.SetHostNetwork(old, "")
		}
	}
}
