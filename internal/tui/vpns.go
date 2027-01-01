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
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/vpn"
)

type (
	vpnState struct {
		path        string // empty without a place for the file
		store       *vpn.Store
		err         string
		checker     vpn.Checker
		results     map[string]vpnResult // lower-case VPN name -> last check result
		checking    bool
		fingerprint string      // digest of active local interfaces/IPs
		recheck     []time.Time // when to look again after the network has changed
		known       vpnKnown
	}
	vpnResult struct {
		vpn.Result
		at time.Time
	}
	// vpnKnown keeps what is asked for every row. It holds for as long as key is the same.
	vpnKnown struct {
		key     vpnKey
		catalog vpn.Catalog
		hops    map[string]vpnHop
	}
	vpnKey struct {
		store  *vpn.Store
		saves  int
		survey *sshconfig.Survey
		vpns   *hostlist.VPN
		jumps  *hostlist.JumpHost
		hosts  *hostlist.Host
		counts [3]int
	}
	vpnHop struct {
		names     []string
		proxyJump string
		ok        bool
	}
	vpnRow struct {
		hostlist.VPN
		list string // name of the shared list, empty for an own one
	}
	vpnsCheckedMsg struct {
		results     map[string]vpn.Result
		fingerprint string
		loud        bool
	}
)

func (r vpnRow) source() string {
	if r.list == "" {
		return i18n.T("local")
	}
	return i18n.Tf("list %s", r.list)
}

func (m *model) openVPNs() {
	if m.vpns.path == "" {
		return
	}
	store, err := vpn.Open(m.vpns.path)
	if m.vpns.store, m.vpns.err = store, ""; err != nil {
		m.vpns.store, m.vpns.err = nil, i18n.Tf("The VPNs cannot be read: %v", oneLine(err.Error()))
	}
}

func (m *model) hasVPNStore() bool {
	if m.vpns.store == nil {
		m.say(cmp.Or(m.vpns.err, i18n.T("There is no folder for the VPNs")), true)
	}
	return m.vpns.store != nil
}

func (m *model) vpnCatalog() vpn.Catalog { return m.knownVPNs().catalog }

func (m *model) knownVPNs() *vpnKnown {
	c := m.lists.combined
	key := vpnKey{
		store: m.vpns.store, survey: m.survey,
		vpns: first(c.VPNs), jumps: first(c.JumpHosts), hosts: first(c.Hosts),
		counts: [3]int{len(c.VPNs), len(c.JumpHosts), len(c.Hosts)},
	}
	if key.store != nil {
		key.saves = key.store.Saves()
	}
	if k := &m.vpns.known; k.hops == nil || k.key != key {
		*k = vpnKnown{key: key, catalog: vpn.BuildCatalog(c, m.vpns.store), hops: map[string]vpnHop{}}
	}
	return &m.vpns.known
}

// first tells lists apart that were combined at different times.
func first[T any](list []T) *T {
	if len(list) == 0 {
		return nil
	}
	return &list[0]
}

func (m *model) vpnRows() []vpnRow {
	var out []vpnRow
	seen := map[string]bool{}
	if m.vpns.store != nil {
		for _, v := range m.vpns.store.VPNs() {
			key := strings.ToLower(v.Name)
			seen[key] = true
			out = append(out, vpnRow{VPN: v})
		}
	}
	for _, v := range m.lists.combined.VPNs {
		key := strings.ToLower(v.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, vpnRow{VPN: v, list: m.lists.combined.VPNFrom[key]})
	}
	slices.SortStableFunc(out, func(a, b vpnRow) int { return natural.Compare(a.Name, b.Name) })
	return out
}

func (m *model) selectedVPN() (vpnRow, bool) {
	i, ok := m.selected()
	if !ok || m.tab != tabVPNs {
		return vpnRow{}, false
	}
	rows := m.vpnRows()
	if i >= len(rows) {
		return vpnRow{}, false
	}
	return rows[i], true
}

func (m *model) vpnResultOf(name string) (vpnResult, bool) {
	r, ok := m.vpns.results[strings.ToLower(name)]
	return r, ok
}

func (m *model) vpnUpCount() int {
	up := 0
	for _, r := range m.vpnRows() {
		if res, ok := m.vpnResultOf(r.Name); ok && res.State == vpn.Up {
			up++
		}
	}
	return up
}

func (m *model) vpnStatus(name string) (text string, look lipgloss.Style) {
	if m.vpns.checking {
		return i18n.T("checking …"), draw.Dim
	}
	r, ok := m.vpnResultOf(name)
	if !ok || r.State == vpn.Unknown {
		return i18n.T("not checked"), draw.Dim
	}
	if r.State == vpn.Up {
		return i18n.T("connected"), draw.Good
	}
	return i18n.T("disconnected"), draw.Warn
}

func (m *model) vpnMark(name string) string {
	if m.vpns.checking {
		return "… "
	}
	r, ok := m.vpnResultOf(name)
	if !ok || r.State == vpn.Unknown {
		return "· "
	}
	if r.State == vpn.Up {
		return draw.StateMark(true)
	}
	return draw.VPNMark
}

// vpnHop resolves a jump host name to all its known names and its own ProxyJump.
func (m *model) vpnHop(name string) (names []string, proxyJump string, ok bool) {
	if m.survey == nil {
		return nil, "", false
	}
	hops, key := m.knownVPNs().hops, strings.ToLower(name)
	hop, known := hops[key]
	if !known {
		hop = m.findHop(name)
		hops[key] = hop
	}
	return hop.names, hop.proxyJump, hop.ok
}

func (m *model) findHop(name string) (hop vpnHop) {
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
	// As a host, it may have a VPN under a name that no ProxyJump uses.
	for i, h := range m.survey.Hosts {
		if containsFold(h.Names(), name) {
			add(h.Names(), m.survey.Settings[i])
			break
		}
	}
	return hop
}

func (m *model) vpnOfHost(i int) (vpn.Requirement, bool) {
	return m.vpnOfTarget(m.survey.Hosts[i].Names(), m.survey.Settings[i])
}

// vpnNames are all VPNs that a host needs, also those of its jump hosts.
func (m *model) vpnNames(i int) []string {
	var out []string
	for _, req := range m.requiredVPNs(m.survey.Hosts[i].Names(), m.survey.Settings[i]) {
		out = append(out, req.Name)
	}
	return out
}

func (m *model) requiredVPNs(names []string, s sshconfig.Settings) []vpn.Requirement {
	cat := m.vpnCatalog()
	if len(cat.HostVPNs) == 0 {
		return nil
	}
	list := slices.Clone(names)
	if s.HostName != "" && !containsFold(list, s.HostName) {
		list = append(list, s.HostName)
	}
	return cat.Require(list, s.ProxyJump, m.vpnHop)
}

func (m *model) vpnOfTarget(names []string, s sshconfig.Settings) (vpn.Requirement, bool) {
	reqs := m.requiredVPNs(names, s)
	if len(reqs) == 0 {
		return vpn.Requirement{}, false
	}
	// Prefer a disconnected defined VPN if several are required.
	for _, req := range reqs {
		if req.Defined {
			if r, ok := m.vpnResultOf(req.Name); ok && r.State == vpn.Down {
				return req, true
			}
		}
	}
	return reqs[0], true
}

func (m *model) vpnBlocked(names []string, s sshconfig.Settings) (vpn.Requirement, bool) {
	req, ok := m.vpnOfTarget(names, s)
	if !ok || !req.Defined {
		return vpn.Requirement{}, false
	}
	r, known := m.vpnResultOf(req.Name)
	return req, known && r.State == vpn.Down
}

func (m *model) vpnAffected(vpnName string) []string {
	if m.survey == nil {
		return nil
	}
	var out []string
	for i, h := range m.survey.Hosts {
		if containsFold(m.vpnNames(i), vpnName) {
			out = append(out, h.Name)
		}
	}
	return out
}

func (m *model) hostVPNs() []string {
	if m.survey == nil {
		return nil
	}
	var out []string
	for i := range m.survey.Hosts {
		for _, name := range m.vpnNames(i) {
			if !containsFold(out, name) {
				out = append(out, name)
			}
		}
	}
	slices.SortFunc(out, natural.Compare)
	return out
}

// checkVPNs checks all known VPNs in the background.
func (m *model) checkVPNs(loud bool) tea.Cmd {
	rows := m.vpnRows()
	if len(rows) == 0 {
		m.vpns.results = nil
		m.vpns.checking = false
		return nil
	}
	m.vpns.checking = true
	checker := m.vpns.checker
	return func() tea.Msg {
		net := vpn.Fingerprint() // before the checks: what changes meanwhile counts as new
		found := make([]vpn.Result, len(rows))
		var all sync.WaitGroup
		for i, r := range rows {
			all.Go(func() { found[i] = checker.Check(m.ctx, r.VPN) })
		}
		all.Wait()
		results := make(map[string]vpn.Result, len(rows))
		for i, r := range rows {
			results[strings.ToLower(r.Name)] = found[i]
		}
		return vpnsCheckedMsg{results: results, fingerprint: net, loud: loud}
	}
}

// followNetwork checks the VPNs again when the network has changed. Name resolution and
// routes often follow some seconds after the address, which nothing else would notice.
func (m *model) followNetwork(net string) tea.Cmd {
	if net == "" || m.vpns.checking {
		return nil
	}
	now, v := m.now(), &m.vpns
	if net != v.fingerprint {
		v.fingerprint = net
		v.recheck = []time.Time{now.Add(4 * time.Second), now.Add(12 * time.Second), now.Add(30 * time.Second)}
		return m.checkVPNs(false)
	}
	if len(v.recheck) == 0 || now.Before(v.recheck[0]) {
		return nil
	}
	v.recheck = v.recheck[1:]
	if m.vpnUpCount() == len(m.vpnRows()) {
		return nil
	}
	return m.checkVPNs(false)
}

func (m *model) gotVPNs(msg vpnsCheckedMsg) tea.Cmd {
	m.vpns.checking = false
	if msg.fingerprint != "" {
		m.vpns.fingerprint = msg.fingerprint
	}
	if m.vpns.results == nil {
		m.vpns.results = map[string]vpnResult{}
	}
	var cameUp []string
	now := m.now()
	for key, res := range msg.results {
		if prev, ok := m.vpns.results[key]; ok && prev.State == vpn.Down && res.State == vpn.Up {
			cameUp = append(cameUp, key)
		}
		m.vpns.results[key] = vpnResult{Result: res, at: now}
	}
	if msg.loud {
		up, total := 0, len(msg.results)
		for _, res := range msg.results {
			if res.State == vpn.Up {
				up++
			}
		}
		m.say(i18n.Tf("%d of %d VPNs connected", up, total), up < total)
	}
	if len(cameUp) == 0 || m.survey == nil {
		return nil
	}
	// Clear stale tried/results so autoReach immediately re-checks hosts whose VPN came up.
	m.reach.prepare()
	for i := range m.survey.Hosts {
		if slices.ContainsFunc(m.vpnNames(i), func(n string) bool { return slices.Contains(cameUp, strings.ToLower(n)) }) {
			key := m.hostTargets(i)[0].target()
			delete(m.reach.tried, key)
			delete(m.reach.results, key)
		}
	}
	return m.autoReach()
}

// pathPieces renders the connection path including any required VPN and shared jump host state.
// Only the next disconnected link is highlighted with draw.Warn.
func (m *model) pathPieces(names []string, s sshconfig.Settings) []draw.Piece {
	req, hasVPN := m.vpnOfTarget(names, s)
	jump := jumpLabel(s)
	hasJump := jump != i18n.T("direct")
	if !hasVPN && !hasJump {
		return []draw.Piece{{Text: sshconfig.Clean(jump), Style: draw.Jump}}
	}
	var out []draw.Piece
	vpnDown := false
	if hasVPN {
		look, prefix := draw.Dim, ""
		if req.Defined {
			if r, ok := m.vpnResultOf(req.Name); ok {
				switch r.State {
				case vpn.Up:
					look, prefix = draw.Good, draw.StateMark(true)
				case vpn.Down:
					look, prefix, vpnDown = draw.Warn, draw.VPNMark, true
				}
			}
		}
		out = append(out,
			draw.Piece{Text: prefix + "VPN " + sshconfig.Clean(req.Name), Style: look},
			draw.Piece{Text: " → ", Style: draw.Dim},
		)
	}
	if hasJump {
		if hops := sshconfig.JumpHosts(s.ProxyJump); len(hops) > 0 {
			blocked := vpnDown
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

func (m *model) confirmVPN(hostName string, req vpn.Requirement, yes string, proceed func() tea.Cmd) tea.Cmd {
	why := i18n.Tf("%s needs VPN %s.", hostName, req.Name)
	if req.Via != "" {
		why = i18n.Tf("%s needs VPN %s (via %s).", hostName, req.Name, req.Via)
	}
	d := &menu{
		title:  i18n.Tf("VPN %s is not connected", req.Name),
		dialog: true,
		items: []menuItem{
			cancelItem(),
			{label: yes, enter: yes, run: proceed},
			{heading: true},
			{heading: true, label: why},
			{heading: true, label: i18n.Tf("Checks: %s", req.VPN.Summary())},
		},
	}
	m.openMenu(d)
	return nil
}

func (m *model) describeVPN(r vpnRow, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) {
	status, look := m.vpnStatus(r.Name)
	mark := m.vpnMark(r.Name)
	title(draw.IconPath, i18n.T("Connection"))
	field(i18n.T("Status"), mark+status, look)
	res, hasRes := m.vpnResultOf(r.Name)
	switch {
	case hasRes && res.State == vpn.Up:
		field(i18n.T("Matched"), res.Via, draw.Good)
	case hasRes && res.State == vpn.Down:
		field(i18n.T("Matched"), i18n.T("no check succeeded"), draw.Dim)
	default:
		field(i18n.T("Matched"), "", draw.Dim)
	}
	checkField := func(name, value string, kind vpn.CheckKind) {
		if value != "" && hasRes && res.State == vpn.Up && res.Kind == kind {
			field(name, draw.StateMark(true)+value, draw.Good)
			return
		}
		field(name, value, draw.Base)
	}
	title(draw.IconVPN, i18n.T("Checks"))
	checkField(i18n.T("Subnets"), strings.Join(r.Subnets, ", "), vpn.CheckSubnet)
	checkField("DNS", r.DNS, vpn.CheckDNS)
	checkField(i18n.T("Probe"), r.Probe, vpn.CheckProbe)
	title(draw.IconFile, i18n.T("Source"))
	if r.list == "" {
		add(draw.Dim.Render(sshconfig.Clean(m.vpns.path)))
	} else {
		add(draw.Dim.Render(i18n.Tf("from the list %s", sshconfig.Clean(r.list))))
	}
	title(draw.IconHost, i18n.T("Hosts"))
	affected := m.vpnAffected(r.Name)
	for _, h := range affected {
		add(draw.Base.Render(sshconfig.Clean(h)))
	}
	if len(affected) == 0 {
		add(draw.Dim.Render(i18n.T("None")))
	}
}

func (m *model) vpnCommand(name string) tea.Cmd {
	switch name {
	case "n":
		return m.newVPN()
	case "p", "P", "enter":
		return m.checkVPNs(true)
	}
	r, ok := m.selectedVPN()
	if !ok {
		return nil
	}
	at := slices.IndexFunc(m.lists.all, func(l sharedList) bool { return l.source.Name == r.list })
	switch old := r.VPN; name {
	case "e":
		if at >= 0 {
			l := m.lists.all[at]
			return m.listVPNForm(l, l.used, &old, old, func(c hostlist.VPNChange) { m.askPublish(at, c) })
		}
		return m.ownVPNForm(&old)
	case "D":
		if at >= 0 {
			m.askPublish(at, hostlist.VPNChange{Old: &old})
			return nil
		}
		m.askDeleteVPN(old)
	case "L":
		if at >= 0 {
			return m.vpnCommand("e")
		}
		return m.askList(old.Name, func(at int) tea.Cmd {
			l := m.lists.all[at]
			return m.listVPNForm(l, l.used, nil, old, func(c hostlist.VPNChange) { m.askPublish(at, c) })
		})
	}
	return nil
}

func (m *model) newVPN() tea.Cmd {
	if !m.hasVPNStore() {
		return nil
	}
	return m.ownVPNForm(nil)
}

func (m *model) ownVPNForm(old *hostlist.VPN) tea.Cmd {
	var v hostlist.VPN
	f := &form{title: i18n.T("New VPN"), info: i18n.T("Only you have this VPN. L writes it to a shared list.")}
	if old != nil {
		v, f.title = *old, i18n.Tf("Edit %s", old.Name)
	}
	return m.vpnForm(f, m.vpns.store.List(), old, v, func(c hostlist.VPNChange) tea.Cmd {
		if changes, ok := m.saveVPN(c); ok {
			m.selectVPN(c.New.Name)
			m.sayDone(i18n.Tf("VPN %s saved", c.New.Name), changes)
			return m.checkVPNs(false)
		}
		return nil
	})
}

func (m *model) listVPNForm(l sharedList, now hostlist.List, old *hostlist.VPN, v hostlist.VPN, then func(hostlist.VPNChange)) tea.Cmd {
	f := &form{title: i18n.Tf("New VPN in the list %s", l.source.Name), info: i18n.T("Everybody who uses the list gets this VPN.")}
	if old != nil {
		f.title = i18n.Tf("Edit %s in the list %s", old.Name, l.source.Name)
	}
	return m.vpnForm(f, now, old, v, func(c hostlist.VPNChange) tea.Cmd {
		then(c)
		return nil
	})
}

func (m *model) vpnForm(f *form, now hostlist.List, old *hostlist.VPN, v hostlist.VPN, then func(hostlist.VPNChange) tea.Cmd) tea.Cmd {
	var (
		name    = newExample(i18n.T("Name"), "corp", v.Name)
		subnets = newExample(i18n.T("Subnets"), "192.0.2.0/24 198.51.100.0/24", strings.Join(v.Subnets, " "))
		dns     = newExample("DNS", "intranet.example.com", v.DNS)
		probe   = newExample(i18n.T("Probe"), "192.0.2.1:443", v.Probe)
	)
	subnets.note = i18n.T("Local IP ranges assigned by the VPN client, checked first without network traffic.")
	dns.note = i18n.T("An internal host name that resolves only while the VPN is connected.")
	probe.note = i18n.T("An internal host:port reachable over TCP while the VPN is connected.")
	f.fields = []*input{name, subnets, dns, probe}
	read := func() (hostlist.VPNChange, error) {
		n := hostlist.VPN{
			Name:    strings.TrimSpace(name.value()),
			Subnets: edit.SplitNames(subnets.value()),
			DNS:     strings.TrimSpace(dns.value()),
			Probe:   strings.TrimSpace(probe.value()),
		}
		c := hostlist.VPNChange{Old: old, New: &n}
		if n.Name == "" {
			return c, errors.New(i18n.T("A VPN needs a name."))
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

func (m *model) draftVPN(old *hostlist.VPN, v hostlist.VPN) tea.Cmd {
	l := m.edited()
	return m.listVPNForm(*l, l.work, old, v, func(c hostlist.VPNChange) {
		m.addEdit(c)
		m.selectEntry(c.New.Name)
	})
}

func (m *model) saveVPN(c hostlist.VPNChange) (changes []edit.FileChange, ok bool) {
	var err error
	changes = watching(m.vpns.path, func() {
		err = m.writing.do(func() error { return m.vpns.store.ChangeVPN(c) })
	})
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil, false
	}
	m.clamp()
	return changes, true
}

func (m *model) selectVPN(name string) {
	rows := m.vpnRows()
	for pos, i := range m.visible(tabVPNs) {
		if rows[i].Name == name && rows[i].list == "" {
			m.cursor[tabVPNs] = pos
		}
	}
	m.clamp()
}

func (m *model) askDeleteVPN(v hostlist.VPN) {
	yes := i18n.T("Delete")
	m.openMenu(&menu{
		title:  i18n.Tf("Really delete %s?", v.Name),
		dialog: true,
		items: []menuItem{
			cancelItem(),
			{label: yes, enter: yes, run: func() tea.Cmd {
				if changes, ok := m.saveVPN(hostlist.VPNChange{Old: &v}); ok {
					m.sayDone(i18n.Tf("%s deleted", v.Name), changes)
				}
				return nil
			}},
		},
	})
}

// vpnMenu assigns a local VPN to the selected host(s) or bastion.
func (m *model) vpnMenu() {
	if !m.hasVPNStore() {
		return
	}
	var entries []vpn.HostEntry
	var title, current string
	var listNote string
	switch m.tab {
	case tabHosts:
		if rows, _ := m.markedHosts(); len(rows) > 0 {
			title = i18n.Count(len(rows), "VPN for %d host", "VPN for %d hosts", len(rows))
			for _, i := range rows {
				entries = append(entries, vpn.HostEntry{Names: m.survey.Hosts[i].Names()})
			}
			current = m.vpns.store.HostVPN(m.survey.Hosts[rows[0]].Names())
			for _, i := range rows[1:] {
				if !strings.EqualFold(m.vpns.store.HostVPN(m.survey.Hosts[i].Names()), current) {
					current = "\x00"
					break
				}
			}
		} else if i, ok := m.selected(); ok {
			h := m.survey.Hosts[i]
			title = i18n.Tf("VPN for %s", h.Name)
			entries = []vpn.HostEntry{{Names: h.Names()}}
			current = m.vpns.store.HostVPN(h.Names())
			if req, has := m.vpnOfHost(i); has && req.Via != "" {
				listNote = i18n.Tf("Inherited: %s (via %s)", req.Name, req.Via)
			} else if lh, ok := m.listHost(i); ok && lh.VPN != "" {
				listNote = i18n.Tf("From a list: %s", lh.VPN)
			}
		} else {
			return
		}
	case tabBastions:
		i, ok := m.selected()
		if !ok {
			return
		}
		b := m.survey.Bastions[i]
		names := savedNames(b)
		title = i18n.Tf("VPN for %s", b.Name)
		entries = []vpn.HostEntry{{Names: names}}
		current = m.vpns.store.HostVPN(names)
	default:
		return
	}
	assign := func(vpnName string) tea.Cmd {
		next := make([]vpn.HostEntry, len(entries))
		for i, e := range entries {
			next[i] = vpn.HostEntry{Names: e.Names, VPN: vpnName}
		}
		var err error
		changes := watching(m.vpns.path, func() {
			err = m.writing.do(func() error { return m.vpns.store.SetAllHostVPNs(next) })
		})
		if err != nil {
			m.say(oneLine(err.Error()), true)
			return nil
		}
		if vpnName == "" {
			m.sayDone(i18n.T("VPN removed"), changes)
		} else {
			m.sayDone(i18n.Tf("VPN %s set", vpnName), changes)
		}
		return m.checkVPNs(false)
	}
	d := &menu{
		title: title,
		keys:  []menuKey{{key: 'n', text: i18n.T("new VPN"), start: func(int) tea.Cmd { return m.newVPN() }}},
		items: []menuItem{choice(current == "", i18n.T("none"), func() tea.Cmd { return assign("") })},
	}
	for _, r := range m.vpnRows() {
		name := r.Name
		d.items = append(d.items, choice(strings.EqualFold(current, name), name, func() tea.Cmd { return assign(name) }))
	}
	if listNote != "" {
		d.items = append(d.items, menuItem{label: listNote, heading: true})
	}
	m.openMenu(d)
}

func (m *model) moveVPN(old []string, name string) {
	if m.vpns.store == nil {
		return
	}
	current := m.vpns.store.HostVPN(old)
	if current == "" {
		return
	}
	for _, h := range m.survey.Hosts {
		if !containsFold(h.Names(), name) || slices.Equal(h.Names(), old) {
			continue
		}
		if m.vpns.store.SetHostVPN(h.Names(), current) == nil && !slices.ContainsFunc(old, func(o string) bool { return containsFold(h.Names(), o) }) {
			_ = m.vpns.store.SetHostVPN(old, "")
		}
	}
}
