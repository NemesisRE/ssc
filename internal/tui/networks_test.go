package tui

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/diagnose"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// addNetworks creates an isolated local networks.yaml and stubs network checks offline.
func addNetworks(t *testing.T, m *model) {
	t.Helper()
	m.networks.path = filepath.Join(t.TempDir(), "networks.yaml")
	text := "version: 1\nnetworks:\n  - name: corp\n    subnets: [192.0.2.0/24]\n"
	if err := os.WriteFile(m.networks.path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	m.networks.checker = network.Checker{
		Addrs:  func() ([]netip.Addr, error) { return nil, nil },
		Lookup: func(context.Context, string) ([]string, error) { return nil, nil },
		Dial:   func(context.Context, string, string) (net.Conn, error) { return nil, os.ErrNotExist },
	}
	if m.openNetworks(); m.networks.err != "" {
		t.Fatal(m.networks.err)
	}
}

func TestNetworkTabHiddenByDefault(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)
	title := func(name string) bool {
		return strings.Contains(strings.Join(strings.Split(ansi.Strip(screen(m)), "\n")[:3], ""), name)
	}
	if title("6 Networks") {
		t.Fatalf("6 networks must be hidden by default:\n%s", screen(m))
	}
	press(m, "1", "6")
	if m.tab != tabNetworks || !title("6 Networks") {
		t.Fatalf("6 must open networks view, got tab %d:\n%s", m.tab, screen(m))
	}
	press(m, "esc")
	if m.tab != tabHosts || title("6 Networks") {
		t.Fatalf("Esc must return to Hosts and hide networks again, got tab %d:\n%s", m.tab, screen(m))
	}
}

func TestNetworkInheritanceMarkAndPath(t *testing.T) {
	const tunnelWork = `Host gate
  HostName 192.0.2.1
Host db01 db01.example.com
  HostName db01.example.com
  ProxyJump gate
Host web-tun
  HostName db01.example.com
  ProxyJump gate
  LocalForward 8080 localhost:80
`
	m, _ := realConfig(t, mainText, tunnelWork)
	addNetworks(t, m)
	if err := m.networks.store.SetHostNetwork([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.Update(networksCheckedMsg{results: map[string]network.Result{
		"corp": {State: network.Down},
	}})

	// Host db01 inherits network corp from gate.
	m.selectHost("db01")
	i, _ := m.selected()
	s, path := ansi.Strip(screen(m)), ""
	for _, p := range m.pathPieces(m.survey.Hosts[i].Names(), m.survey.Settings[i]) {
		path += p.Text
	}
	if !strings.Contains(s, draw.NetworkMark+"network corp") || path != draw.NetworkMark+"network corp → gate → target" {
		t.Fatalf("expected diamond mark and network path for db01:\n%s", s)
	}

	// Bastion row shows network disconnected.
	press(m, "2")
	bs := ansi.Strip(screen(m))
	if !strings.Contains(bs, draw.NetworkMark+"network disconnected") {
		t.Fatalf("expected network disconnected on bastion:\n%s", bs)
	}

	// Tunnel row inherits network corp via gate.
	press(m, "3")
	ts := ansi.Strip(screen(m))
	if !strings.Contains(ts, draw.NetworkMark+"network disconnected") {
		t.Fatalf("expected network disconnected on tunnel:\n%s", ts)
	}

	// When network comes up, diamond disappears from host details.
	m.Update(networksCheckedMsg{results: map[string]network.Result{
		"corp": {State: network.Up, Via: "subnet 192.0.2.0/24 (192.0.2.10)"},
	}})
	press(m, "1")
	m.selectHost("db01")
	upScreen := ansi.Strip(screen(m))
	if strings.Contains(upScreen, "network disconnected") {
		t.Fatalf("Network disconnected must clear once network is up:\n%s", upScreen)
	}
}

func TestNetworkConfirmDialogOnConnect(t *testing.T) {
	const tunnelWork = `Host *
  ControlPath ~/.ssh/cm-%C
Host gate
  HostName 192.0.2.1
Host db01 db01.example.com
  HostName db01.example.com
  ProxyJump gate
Host web-tun
  HostName db01.example.com
  ProxyJump gate
  LocalForward 8080 localhost:80
`
	m, _ := realConfig(t, mainText, tunnelWork)
	addNetworks(t, m)
	if err := m.networks.store.SetHostNetwork([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.Update(networksCheckedMsg{results: map[string]network.Result{
		"corp": {State: network.Down},
	}})

	// Host Enter opens centered confirmation dialog with Cancel first.
	m.selectHost("db01")
	press(m, "enter")
	if m.menu == nil || !m.menu.dialog || !m.menu.items[0].cancel || m.menu.cursor != 0 {
		t.Fatalf("expected dialog starting on Cancel, got menu=%+v", m.menu)
	}
	if m.menu.items[1].label != "Connect anyway" {
		t.Fatalf("expected Connect anyway second option, got %q", m.menu.items[1].label)
	}
	press(m, "esc")
	if m.menu != nil {
		t.Fatal("Esc must close network dialog")
	}

	// Bastion Enter opens dialog with Connect anyway.
	press(m, "2", "enter")
	if m.menu == nil || !m.menu.dialog || m.menu.items[1].label != "Connect anyway" {
		t.Fatalf("expected bastion network dialog, got %+v (status: %s)", m.menu, m.status)
	}
	press(m, "esc")

	// Tunnel Enter opens dialog with Start anyway.
	press(m, "3", "enter")
	if m.menu == nil || !m.menu.dialog || m.menu.items[1].label != "Start anyway" {
		t.Fatalf("expected tunnel network dialog, got %+v (status: %s)", m.menu, m.status)
	}
	press(m, "esc")
}

func TestNetworkAssignMenuAndUndo(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)
	m.selectHost("db01")
	db01Names := m.survey.Hosts[m.cursor[tabHosts]].Names()
	// Open N menu on single host and pick corp (index 1 after "none").
	press(m, "N", "down", "enter")
	if got := m.networks.store.HostNetwork(db01Names); got != "corp" {
		t.Fatalf("expected db01 network corp, got %q (status: %s)", got, m.status)
	}

	// Undo restores previous networks.yaml.
	cmd := press(m, "ctrl+z")
	if cmd == nil {
		t.Fatal("expected undo command")
	}
	m.Update(cmd())
	m.openNetworks()
	if got := m.networks.store.HostNetwork(db01Names); got != "" {
		t.Fatalf("expected undo to clear network corp, got %q", got)
	}

	// Multi-select assigns network to all selected hosts.
	press(m, "a", "N", "down", "enter")
	for _, h := range m.survey.Hosts {
		if got := m.networks.store.HostNetwork(h.Names()); got != "corp" {
			t.Fatalf("expected %s to have network corp, got %q", h.Name, got)
		}
	}

	// Bastion assignment works via N on tabBastions.
	press(m, "esc", "2", "N", "enter") // select "automatic"
	if got := m.networks.store.HostNetwork(m.survey.Bastions[0].Names()); got != "" {
		t.Fatalf("expected bastion network cleared, got %q", got)
	}
}

func TestNetworkAutoReachSkipAndRecheck(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)
	m.reach.file = filepath.Join(t.TempDir(), "checks.yaml")
	m.own.CheckReachability = new(true)
	if err := m.networks.store.SetHostNetwork([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.Update(networksCheckedMsg{results: map[string]network.Result{
		"corp": {State: network.Down},
	}})
	due := m.dueForReach()
	for _, tg := range due {
		if tg.name == "db01" {
			t.Fatalf("dueForReach must skip network-blocked host db01, got %+v", due)
		}
	}
	// Transitioning corp Down -> Up clears stale reach and returns an autoReach cmd.
	cmd := m.gotNetworks(networksCheckedMsg{results: map[string]network.Result{
		"corp": {State: network.Up, Via: "subnet 192.0.2.0/24 (192.0.2.5)"},
	}})
	if cmd == nil {
		t.Fatal("expected gotNetworks Down->Up to trigger autoReach")
	}
}

func TestNetworkDiagnoseStep(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)
	if err := m.networks.store.SetHostNetwork([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("db01")
	cmd := m.askWhy()
	if cmd == nil {
		t.Fatal("expected askWhy command")
	}
	if m.menu == nil {
		t.Fatal("expected diagnose dialog")
	}
	// Advance diagnose steps until the network check finishes.
	var s string
	for range 4 {
		if cmd == nil {
			break
		}
		_, cmd = m.Update(cmd())
		s = ansi.Strip(screen(m))
		if strings.Contains(s, draw.NetworkMark) {
			break
		}
	}
	if !strings.Contains(s, draw.NetworkMark) || !strings.Contains(s, "corp") {
		t.Fatalf("expected disconnected network warning in diagnose dialog:\n%s", s)
	}
	// Ensure Warn sits after Bad to preserve existing enum indices.
	if diagnose.Warn <= diagnose.Bad {
		t.Fatal("diagnose.Warn must sit after diagnose.Bad to preserve existing enum indices")
	}
}

func TestNetworkSharedListAndFilter(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)
	m.lists.dir = t.TempDir()
	m.own.Lists = []config.List{{Name: "infra", SSH: "gate", Path: "/srv/infra.yaml"}}
	m.openLists()
	m.Update(listsMsg{found: map[string]fetched{"infra": {list: hostlist.List{
		Networks:  []hostlist.Network{{Name: "teamvpn", Subnets: []string{"198.51.100.0/24"}}},
		JumpHosts: []hostlist.JumpHost{{Name: "gate", Address: "192.0.2.1", Network: "teamvpn"}},
		Hosts:     []hostlist.Host{{Name: "db01.example.com", Jump: "gate"}},
	}}}})
	// Edit list via g -> e, confirm network row appears first.
	toLists(m)
	press(m, "down", "down", "e")
	if m.tab != tabList {
		t.Fatalf("expected tabList, got %d", m.tab)
	}
	rows := m.listRows()
	if len(rows) == 0 || rows[0].network == nil || rows[0].network.Name != "teamvpn" {
		t.Fatalf("expected teamvpn first in listRows, got %+v", rows)
	}
	// Delete network draft via D (fails guard while gate uses it, or check status).
	press(m, "D")
	if !strings.Contains(m.status, "gate") {
		t.Fatalf("expected delete guard mentioning gate, got status %q", m.status)
	}
	// Search network= on tabHosts.
	if err := m.networks.store.SetHostNetwork([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	press(m, "esc")
	leaveLists(m)
	m.setQuery("network=corp")
	if m.rowCount() != 1 {
		t.Fatalf("expected network=corp to match 1 host, got %d", m.rowCount())
	}
	m.setQuery("")
	// Filter menu exposes network when at least one host has a network.
	press(m, "f")
	if !strings.Contains(ansi.Strip(screen(m)), "Network") {
		t.Fatalf("expected network section in filter menu:\n%s", screen(m))
	}
}

func TestNetworkPathChainStyles(t *testing.T) {
	const cfg = `Host *
  ControlPath ~/.ssh/cm-%C
Host gate
  HostName 192.0.2.1
Host db01 db01.example.com
  HostName db01.example.com
  ProxyJump gate
`
	m, _ := realConfig(t, mainText, cfg)
	addNetworks(t, m)
	if err := m.networks.store.SetHostNetwork([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("db01")
	i, ok := m.selected()
	if !ok {
		t.Fatal("db01 not selected")
	}
	h, s := m.survey.Hosts[i], m.survey.Settings[i]
	gate := m.survey.Bastions[0]

	// 1. network down + shared bastion closed -> network Warn, bastion Dim.
	m.Update(networksCheckedMsg{results: map[string]network.Result{"corp": {State: network.Down}}})
	m.open.bastions = map[string]bool{}
	pieces := m.pathPieces(h.Names(), s)
	if pieces[0].Text != draw.NetworkMark+"network corp" || pieces[0].Style.GetForeground() != draw.Warn.GetForeground() {
		t.Fatalf("state 1 network piece = %q (%v), want Warn", pieces[0].Text, pieces[0].Style.GetForeground())
	}
	if pieces[2].Text != draw.StateMark(false)+"gate" || pieces[2].Style.GetForeground() != draw.Dim.GetForeground() {
		t.Fatalf("state 1 jump piece = %q (%v), want Dim", pieces[2].Text, pieces[2].Style.GetForeground())
	}

	// 2. network up + shared bastion closed -> network Good, bastion Warn, reachText shows 1-line hint.
	m.Update(networksCheckedMsg{results: map[string]network.Result{"corp": {State: network.Up}}})
	pieces = m.pathPieces(h.Names(), s)
	if pieces[0].Text != draw.StateMark(true)+"network corp" || pieces[0].Style.GetForeground() != draw.Good.GetForeground() {
		t.Fatalf("state 2 network piece = %q (%v), want Good", pieces[0].Text, pieces[0].Style.GetForeground())
	}
	if pieces[2].Text != draw.StateMark(false)+"gate" || pieces[2].Style.GetForeground() != draw.Warn.GetForeground() {
		t.Fatalf("state 2 jump piece = %q (%v), want Warn", pieces[2].Text, pieces[2].Style.GetForeground())
	}
	if text, why, look := m.reachText(m.hostTargets(i)[0]); text != "gate disconnected (b)" || why != "" || look.GetForeground() != draw.Dim.GetForeground() {
		t.Fatalf("state 2 reachText = (%q, %q, %v), want (\"gate disconnected (b)\", \"\", Dim)", text, why, look.GetForeground())
	}

	// 3. network up + shared bastion open -> network Good, bastion Good.
	m.open.bastions = map[string]bool{gate.Dest: true}
	pieces = m.pathPieces(h.Names(), s)
	if pieces[0].Text != draw.StateMark(true)+"network corp" || pieces[0].Style.GetForeground() != draw.Good.GetForeground() {
		t.Fatalf("state 3 network piece = %q (%v), want Good", pieces[0].Text, pieces[0].Style.GetForeground())
	}
	if pieces[2].Text != draw.StateMark(true)+"gate" || pieces[2].Style.GetForeground() != draw.Good.GetForeground() {
		t.Fatalf("state 3 jump piece = %q (%v), want Good", pieces[2].Text, pieces[2].Style.GetForeground())
	}
	if text, _, _ := m.reachText(m.hostTargets(i)[0]); text != "" {
		t.Fatalf("state 3 reachText = %q, want empty", text)
	}

	// 4. Unshared bastion (no ControlPath) -> no dot prefix, draw.Jump style.
	m.survey.Bastions[0].Settings.ControlPath = ""
	m.open.bastions = map[string]bool{}
	pieces = m.pathPieces(h.Names(), s)
	if pieces[2].Text != "gate" || pieces[2].Style.GetForeground() != draw.Jump.GetForeground() {
		t.Fatalf("state 4 jump piece = %q (%v), want plain gate in Jump style", pieces[2].Text, pieces[2].Style.GetForeground())
	}
}

func TestOwnNetworksCRUDAndView(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.networks.path = filepath.Join(dir, "networks.yaml")
	m.networks.checker = network.Checker{
		Addrs:  func() ([]netip.Addr, error) { return nil, nil },
		Lookup: func(context.Context, string) ([]string, error) { return nil, nil },
		Dial:   func(context.Context, string, string) (net.Conn, error) { return nil, os.ErrNotExist },
	}
	m.openNetworks()

	press(m, "6")
	if m.checkNetworks(true) != nil || m.networks.results != nil || m.networks.checking {
		t.Fatal("checkNetworks on empty list must clear results and return nil")
	}
	if _, ok := m.selectedNetwork(); ok {
		t.Fatal("selectedNetwork must be false when empty")
	}

	// Validation: empty name and missing checks.
	press(m, "n", "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "needs a name") {
		t.Fatalf("expected missing name error, got form=%+v", m.form)
	}
	press(m, "c", "o", "r", "p", "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "at least one") {
		t.Fatalf("expected missing checks error, got form=%+v", m.form)
	}
	press(m, "tab", "192.0.2.0/24", "tab", "intranet.example.com", "tab", "nonsense", "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "dns_address") {
		t.Fatalf("expected an error for the address, got form=%+v", m.form)
	}
	press(m, "ctrl+u", "192.0.2.0/24", "tab", "192.0.2.1:443")
	settle(m, m.replan())
	press(m, "ctrl+s")
	if data, err := os.ReadFile(m.networks.path); err != nil || !strings.Contains(string(data), "name: corp") {
		t.Fatalf("saved networks.yaml err=%v:\n%s", err, data)
	}
	if !strings.Contains(m.status, "Network corp saved") || !m.networks.checking {
		t.Fatalf("unexpected status=%q checking=%v", m.status, m.networks.checking)
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "checking …") {
		t.Fatalf("expected checking indicator in screen:\n%s", s)
	}

	// Duplicate name is refused.
	m.networks.checking = false
	press(m, "n", "C", "O", "R", "P", "tab", "192.0.2.0/24", "ctrl+s")
	if m.form == nil || m.form.err == "" {
		t.Fatalf("expected duplicate network error, got form=%+v status=%q", m.form, m.status)
	}
	press(m, "esc", "down", "enter")

	// Unknown state before first check result.
	if st, _ := m.networkStatus("corp"); st != "not checked" || m.networkMark("corp") != "· " {
		t.Fatalf("unexpected unknown status=%q mark=%q", st, m.networkMark("corp"))
	}

	// Run check via p -> offline checker marks corp Down loudly.
	cmd := press(m, "p")
	if cmd == nil {
		t.Fatal("expected checkNetworks command on p")
	}
	m.Update(cmd())
	if !strings.Contains(m.status, "0 of 1 networks connected") {
		t.Fatalf("unexpected loud down status: %q", m.status)
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "no local address in") || !strings.Contains(s, draw.NetworkMark+"192.0.2.0/24") {
		t.Fatalf("expected down details:\n%s", s)
	}

	// Up state with Via and affected host listed in describeNetwork.
	m.selectHost("db01")
	db01Names := m.survey.Hosts[m.cursor[tabHosts]].Names()
	if err := m.networks.store.SetHostNetwork(db01Names, "corp"); err != nil {
		t.Fatal(err)
	}
	press(m, "6")
	m.Update(networksCheckedMsg{
		results: map[string]network.Result{"corp": {State: network.Up, Via: "subnet 192.0.2.0/24 (192.0.2.10)"}},
		loud:    true,
	})
	if !strings.Contains(m.status, "1 of 1 networks connected") || m.networkUpCount() != 1 {
		t.Fatalf("unexpected loud up status=%q upCount=%d", m.status, m.networkUpCount())
	}
	// The path can wrap anywhere, depending on the folder for tests.
	info := strings.ReplaceAll(ansi.Strip(strings.Join(m.infoLines(40), "")), " ", "")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "Result        subnet 192.0.2.0/24") || !strings.Contains(s, draw.StateMark(true)+"192.0.2.0/24") || !strings.Contains(info, "networks.yaml") || !strings.Contains(s, "db01") {
		t.Fatalf("expected up details with the result, highlighted check, local source, and affected host:\n%s", s)
	}

	// Edit corp -> corp2 (propagates to db01).
	press(m, "e", "end", "2", "ctrl+s")
	if data, _ := os.ReadFile(m.networks.path); !strings.Contains(string(data), "name: corp2") {
		t.Fatalf("expected renamed corp2 in networks.yaml:\n%s", data)
	}
	// Delete while still referenced by db01 fails with saveNetwork error.
	press(m, "D", "down", "enter")
	if !strings.Contains(m.status, "still needs") {
		t.Fatalf("expected delete refusal while referenced, got status %q", m.status)
	}
	// Unassign and delete cleanly.
	if err := m.networks.store.SetHostNetwork(db01Names, ""); err != nil {
		t.Fatal(err)
	}
	press(m, "D", "down", "enter")
	if data, _ := os.ReadFile(m.networks.path); strings.Contains(string(data), "corp2") || !strings.Contains(m.status, "deleted") {
		t.Fatalf("expected corp2 deleted, status=%q file:\n%s", m.status, data)
	}

	if err := m.networks.store.SetHostNetwork(db01Names, network.None); err != nil {
		t.Fatal(err)
	}
	// Corrupted networks.yaml and missing path trigger hasNetworkStore errors.
	if err := os.WriteFile(m.networks.path, []byte("version: 1\nhosts:\n  - {name: a, user: root, network: x}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if text := m.dropNetworksAndFavorites([]sshconfig.Host{{Name: db01Names[0], Aliases: db01Names[1:]}}); !strings.Contains(text, "could not be saved") {
		t.Errorf("a file that cannot be read was changed: %q", text)
	}
	m.openNetworks()
	if m.networks.err == "" || m.newNetwork() != nil || !strings.Contains(m.status, "can only have") {
		t.Fatalf("expected corrupt store error, err=%q status=%q", m.networks.err, m.status)
	}
	m.networks.path, m.networks.store, m.networks.err = "", nil, ""
	m.openNetworks()
	if m.hasNetworkStore() || !strings.Contains(m.status, "no folder") {
		t.Fatalf("expected missing folder error, status=%q", m.status)
	}
}

func TestSharedNetworksAndListEditing(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", workText)
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	addNetworks(t, m)

	ops := filepath.Join(dir, "ops.yaml")
	if err := os.WriteFile(ops, []byte("version: 1\nnetworks:\n  - name: teamvpn\n    subnets: [198.51.100.0/24]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, ops)
	toLists(m)
	typed(m, "down", "down", "enter")
	typed(m, "down", "enter")

	// A list without hosts leads to what it has.
	m.show(tabHosts)
	atList(m, "ops")
	typed(m, "enter")
	if m.tab != tabNetworks || m.rowCount() != 1 {
		t.Fatalf("expected only the network of the list, got tab=%d with %d rows (status=%q)", m.tab, m.rowCount(), m.status)
	}
	typed(m, "7")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "List: ops") || !strings.Contains(s, "from the list ops") {
		t.Fatalf("expected shared network source details:\n%s", s)
	}

	// L and e on shared network open listNetworkForm; D opens delete confirmation.
	press(m, "L")
	if m.form == nil || !strings.Contains(m.form.title, "Edit teamvpn") {
		t.Fatalf("expected listNetworkForm on L for shared network, got form=%+v", m.form)
	}
	press(m, "tab", "tab", "team.example.com", "ctrl+s")
	if m.menu == nil || !strings.Contains(m.menu.title, "Change the list ops") {
		t.Fatalf("expected publish dialog after editing shared network, got menu=%+v", m.menu)
	}
	press(m, "esc", "D")
	if m.menu == nil || !strings.Contains(m.menu.title, "Change the list ops") {
		t.Fatalf("expected publish dialog on D for shared network, got menu=%+v", m.menu)
	}
	press(m, "esc")

	// L on own corp shares it to ops.yaml (askList skips selection when only one list exists).
	m.chooseAll()
	m.selectNetwork("corp")
	typed(m, "L")
	if m.form == nil || !strings.Contains(m.form.title, "New network in the list ops") {
		t.Fatalf("expected share network form, got form=%+v", m.form)
	}
	typed(m, "ctrl+s", "down", "enter")
	if data, _ := os.ReadFile(ops); !strings.Contains(string(data), "name: corp") {
		t.Fatalf("expected corp published to ops.yaml:\n%s", data)
	}

	// Local override deduplicates shared teamvpn in networkRows.
	if err := m.networks.store.ChangeNetwork(hostlist.NetworkChange{New: &hostlist.Network{Name: "teamvpn", DNS: "local.example.com"}}); err != nil {
		t.Fatal(err)
	}
	teamCount := 0
	for _, r := range m.networkRows() {
		if strings.EqualFold(r.Name, "teamvpn") {
			teamCount++
			if r.list != "" {
				t.Fatalf("local override must take precedence over shared list, got %+v", r)
			}
		}
	}
	if teamCount != 1 {
		t.Fatalf("expected deduplicated teamvpn, got %d", teamCount)
	}

	// Whoever stops using a list learns that its networks go too.
	m.removeList(0)
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "Its 1 network goes away as well.") {
		t.Fatalf("nothing about the networks:\n%s", s)
	}
	press(m, "esc")

	// Edit a second list with network, jump host (with network), and host (with network).
	infra := filepath.Join(dir, "infra.yaml")
	if err := os.WriteFile(infra, []byte(`version: 1
networks:
  - name: netvpn
    subnets: [198.51.100.0/24]
jump_hosts:
  - name: gw
    address: 192.0.2.1
    network: netvpn
hosts:
  - name: app.example.com
    jump: gw
    network: netvpn
`), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, infra)
	toLists(m)
	typed(m, "down", "down", "down", "enter", "down", "enter")
	toLists(m)
	typed(m, "down", "down", "down", "e")
	if m.tab != tabList {
		t.Fatalf("expected tabList, got %d (status=%q)", m.tab, m.status)
	}
	// Render network, jump host, and host detail panes.
	for _, want := range []string{"Checks", "netvpn", "netvpn"} {
		if s := ansi.Strip(screen(m)); !strings.Contains(s, want) {
			t.Fatalf("missing %q on list editor screen:\n%s", want, s)
		}
		press(m, "down")
	}
	// Create, edit, and delete a draft network.
	press(m, "n", "down", "down", "down", "down", "down", "enter")
	press(m, "draftvpn", "tab", "192.0.2.0/24", "ctrl+s")
	if l := m.edited(); len(l.edits) != 1 || len(l.work.Networks) != 2 {
		t.Fatalf("expected draftvpn added, edits=%d networks=%+v", len(l.edits), l.work.Networks)
	}
	press(m, "e", "tab", "tab", "draft.example.com", "ctrl+s")
	press(m, "D")
	if l := m.edited(); len(l.work.Networks) != 1 {
		t.Fatalf("expected draftvpn deleted, networks=%+v", l.work.Networks)
	}
	press(m, "esc")

	// Sharing a host with a local network attaches the network via networkFor; unknown network fails.
	m.selectHost("db01")
	db01Idx, _ := m.selected()
	if err := m.networks.store.SetHostNetwork(m.survey.Hosts[db01Idx].Names(), "corp"); err != nil {
		t.Fatal(err)
	}
	sharedHost, err := m.shared(db01Idx)
	if err != nil || sharedHost.Network != "corp" {
		t.Fatalf("shared() = (%+v, %v), want network corp", sharedHost, err)
	}
	ch, err := m.listChange(hostlist.List{Version: 1}, nil, sharedHost, "")
	if err != nil || ch.Network == nil || ch.Network.Name != "corp" {
		t.Fatalf("listChange should attach local network corp, got (%+v, %v)", ch, err)
	}
	if _, err := m.listChange(hostlist.List{Version: 1}, nil, hostlist.Host{Name: "x.example.com", Network: "nope"}, ""); err == nil || !strings.Contains(err.Error(), "Neither the list nor your networks") {
		t.Fatalf("expected missing network error from networkFor, got %v", err)
	}

	// combineWith notes when another list's unaccepted next version has a missing network.
	m.lists.all[0].used.Hosts = append(m.lists.all[0].used.Hosts, hostlist.Host{Name: "need.example.com", Network: "futurevpn"})
	m.lists.all[1].next = &hostlist.List{Version: 1, Networks: []hostlist.Network{{Name: "futurevpn", DNS: "f.example.com"}}}
	combined := m.combineWith(-1, nil)
	if !strings.Contains(strings.Join(combined.Notes, "\n"), "futurevpn") {
		t.Fatalf("expected combineWith note for futurevpn, got %v", combined.Notes)
	}
}

func TestNetworkInteractionsAndEdgeCases(t *testing.T) {
	const cfg = `Host *
  ControlPath ~/.ssh/cm-%C
Host gate
  HostName 192.0.2.1
Host db01
  HostName 192.0.2.10
  ProxyJump gate
Host web01
  HostName 192.0.2.20
  ProxyCommand ssh -W %h:%p gate
Host tun01
  HostName 192.0.2.30
  ProxyJump gate
  LocalForward 8080 localhost:80
`
	m, _ := realConfig(t, mainText, cfg)
	addNetworks(t, m)
	m.reach.file = filepath.Join(t.TempDir(), "checks.yaml")
	m.own.CheckReachability = new(false)

	// Host rename migrates local network, and delete clears it.
	m.selectHost("db01")
	if err := m.networks.store.SetHostNetwork([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	typed(m, "e", "tab", "backspace", "2", "ctrl+s")
	if m.networks.store.HostNetwork([]string{"db02"}) != "corp" || m.networks.store.HostNetwork([]string{"db01"}) != "" {
		t.Fatalf("rename did not migrate local network: %+v (status=%q)", m.networks.store.AllHostNetworks(), m.status)
	}
	m.selectHost("db02")
	typed(m, "D", "down", "enter")
	if m.networks.store.HostNetwork([]string{"db02"}) != "" {
		t.Fatalf("delete did not clear local network: %+v (status=%q)", m.networks.store.AllHostNetworks(), m.status)
	}

	// networkHop covers host lookup (non-bastion), unknown host, and nil survey.
	if names, pj, ok := m.networkHop("web01"); !ok || len(names) < 2 || pj != "" {
		t.Fatalf("networkHop(web01) = (%v, %q, %v)", names, pj, ok)
	}
	if _, _, ok := m.networkHop("unknown-hop"); ok {
		t.Fatal("expected unknown networkHop to return false")
	}
	savedSurvey := m.survey
	m.survey = nil
	if _, _, ok := m.networkHop("gate"); ok {
		t.Fatal("expected nil survey networkHop to return false")
	}
	if m.networkAffected("corp") != nil || m.hostNetworks() != nil {
		t.Fatal("expected nil slices when survey is nil")
	}
	m.survey = savedSurvey

	// pathPieces handles ProxyCommand (no ProxyJump) with network.
	if err := m.networks.store.SetHostNetwork([]string{"web01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("web01")
	i, _ := m.selected()
	pieces := m.pathPieces(m.survey.Hosts[i].Names(), m.survey.Settings[i])
	if len(pieces) < 5 || !strings.Contains(pieces[0].Text, "network corp") || pieces[2].Text != "ProxyCommand" {
		t.Fatalf("unexpected ProxyCommand pathPieces: %+v", pieces)
	}

	// networkMenu edge cases: differing multi-select, inherited note, list note, other tab, and 'n'.
	if err := m.networks.store.SetHostNetwork([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("web01")
	press(m, " ")
	m.selectHost("tun01")
	press(m, " ")
	press(m, "N")
	if m.menu == nil || m.menu.items[0].picked || m.menu.items[1].picked {
		t.Fatalf("expected neither network picked for differing multi-select, got %+v", m.menu)
	}
	press(m, "esc", "esc")
	m.selectHost("tun01")
	press(m, "N")
	if m.menu == nil || !strings.Contains(ansi.Strip(screen(m)), "Inherited: corp") {
		t.Fatalf("expected Inherited note in networkMenu:\n%s", screen(m))
	}
	press(m, "n")
	if m.form == nil || !strings.Contains(m.form.title, "New network") {
		t.Fatalf("expected n inside networkMenu to open newNetwork form, got %+v", m.form)
	}
	press(m, "esc", "esc")
	m.lists.hosts["web01"] = hostlist.Host{Name: "web01", Network: "corp"}
	m.selectHost("web01")
	press(m, "N")
	if m.menu == nil || !strings.Contains(ansi.Strip(screen(m)), "From a list: corp") {
		t.Fatalf("expected list note in networkMenu:\n%s", screen(m))
	}
	press(m, "esc")
	m.show(tabSnippets)
	m.networkMenu()
	if m.menu != nil {
		t.Fatal("networkMenu on tabSnippets must be a no-op")
	}

	// Manual reach check on network-blocked host skips and schedules checkNetworks.
	m.Update(networksCheckedMsg{results: map[string]network.Result{"corp": {State: network.Down}}})
	m.show(tabHosts)
	m.selectHost("web01")
	cmd := press(m, "p")
	if cmd == nil || !strings.Contains(m.status, "Connect to the network corp first.") {
		t.Fatalf("expected network skip on manual reach check, status=%q cmd=%v", m.status, cmd)
	}

	// watch.go: look computes net fingerprint, lookedAt triggers checkNetworks, readOwnFiles rechecks, rowName includes list.
	m.networks.checking = false
	if msg, ok := m.look(false)().(lookedMsg); !ok || msg.net == "" {
		t.Fatalf("expected lookedMsg with net fingerprint, got %#v", msg)
	}
	if cmd := m.lookedAt(lookedMsg{from: m.survey, net: "changed-fp"}); cmd == nil || m.networks.fingerprint != "changed-fp" {
		t.Fatalf("expected fingerprint update and check cmd, fp=%q cmd=%v", m.networks.fingerprint, cmd)
	}
	m.networks.checking = false
	if cmd := m.readOwnFiles(); cmd == nil {
		t.Fatal("expected readOwnFiles to schedule checkNetworks")
	}
	if got := m.rowName(tabNetworks, 0); got != "corp\x00" {
		t.Fatalf("rowName(tabNetworks, 0) = %q, want %q", got, "corp\x00")
	}

	// Filter menu toggles network filter on and off.
	press(m, "f")
	for _, it := range m.menu.items {
		if strings.Contains(it.label, "corp") && it.run != nil {
			it.run()
			break
		}
	}
	if len(m.filter["network"]) != 1 || m.filter["network"][0] != "corp" {
		t.Fatalf("expected network filter active, got %+v", m.filter)
	}
	m.toggleFilter("network", "corp")
	if len(m.filter["network"]) != 0 {
		t.Fatalf("expected network filter cleared, got %+v", m.filter)
	}
	press(m, "esc")

	// Diagnose on tabBastions includes network step.
	press(m, "2")
	cmd = m.askWhy()
	if cmd == nil || m.menu == nil {
		t.Fatal("expected bastion diagnose dialog")
	}
	var ds string
	for range 4 {
		if cmd == nil {
			break
		}
		_, cmd = m.Update(cmd())
		ds = ansi.Strip(screen(m))
		if strings.Contains(ds, draw.NetworkMark) {
			break
		}
	}
	if !strings.Contains(ds, draw.NetworkMark) || !strings.Contains(ds, "corp") {
		t.Fatalf("expected network warning in bastion diagnose:\n%s", ds)
	}
	press(m, "esc")

	// Confirm dialog proceed callbacks return non-nil commands (never executed).
	m.show(tabHosts)
	m.selectHost("web01")
	if cmd := press(m, "enter", "down", "enter"); cmd == nil {
		t.Fatal("expected host connect command after confirm")
	}
	press(m, "2")
	if cmd := press(m, "enter", "down", "enter"); cmd == nil {
		t.Fatal("expected bastion connect command after confirm")
	}
	press(m, "3")
	if cmd := press(m, "enter", "down", "enter"); cmd == nil {
		t.Fatal("expected tunnel start command after confirm")
	}

	// Open tunnel with network renders open state and Path.
	m.open.tunnels["tun01"] = true
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "network corp") {
		t.Fatalf("expected Path with network corp on open tunnel:\n%s", s)
	}

	// Empty networks tab row check on networkMenu without selection.
	m.show(tabHosts)
	m.survey.Hosts = nil
	m.networkMenu()
	if m.menu != nil {
		t.Fatal("networkMenu without selected host must be a no-op")
	}
}

// Two customers with the same private addresses: ssc asks once instead of guessing.
func TestUnclearNetwork(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", `Host gate
  HostName 192.0.2.1
Host db01
  HostName 192.0.2.10
  ProxyJump gate
Host web01
  HostName 192.0.2.20
Host web02
  HostName 192.0.2.20
`)
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	addNetworks(t, m)
	file := filepath.Join(dir, "customers.yaml")
	if err := os.WriteFile(file, []byte(`version: 1
networks:
  - {name: alpha, dns: a.example.com}
  - {name: beta, dns: b.example.com}
jump_hosts:
  - {name: gate-a, address: 192.0.2.1, network: alpha}
  - {name: gate-b, address: 192.0.2.1, network: beta}
hosts:
  - {name: web.a.example.com, address: 192.0.2.20, network: alpha}
  - {name: web.b.example.com, address: 192.0.2.20, network: beta}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, file)
	toLists(m)
	typed(m, "down", "down", "enter", "down", "enter")
	leaveLists(m)
	m.setQuery("")
	m.Update(networksCheckedMsg{results: map[string]network.Result{"alpha": {State: network.Down}, "beta": {State: network.Down}}})

	m.show(tabHosts)
	m.selectHost("db01")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "network alpha or beta") {
		t.Fatalf("the path does not say that it is unclear:\n%s", s)
	}
	if got := m.networkAffected("alpha"); containsFold(got, "db01") || containsFold(got, "web01") {
		t.Errorf("alpha has hosts that only might need it: %v", got)
	}

	unclear := func() (out []string) {
		for _, n := range m.messages() {
			if strings.HasPrefix(n.text, "Which network") {
				out = append(out, n.text)
			}
		}
		return out
	}
	want := []string{"Which network does gate need: alpha or beta?", "Which network does web01 need: alpha or beta?", "Which network does web02 need: alpha or beta?"}
	if got := unclear(); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Enter on a message offers the networks, the choice counts for what is behind the jump host.
	choose := func(text string, keys ...string) {
		t.Helper()
		m.show(tabMessages)
		m.cursor[tabMessages] = slices.IndexFunc(m.messages(), func(n message) bool { return strings.Contains(n.text, text) })
		press(m, "enter")
		if s := ansi.Strip(screen(m)); m.menu == nil || !strings.Contains(s, "The address fits: alpha or beta") {
			t.Fatalf("no menu with the networks:\n%s", s)
		}
		press(m, append(keys, "enter")...)
	}
	choose("gate", "down")
	choose("web01", "end")
	if got := unclear(); !slices.Equal(got, want[2:]) {
		t.Errorf("still asks %q (%s)", got, m.status)
	}
	if got := m.networkAffected("alpha"); !containsFold(got, "db01") || containsFold(got, "web01") || containsFold(got, "gate-b") {
		t.Errorf("alpha is needed by %v", got)
	}

	// The form shows that web01 needs none, and sharing it writes no network.
	m.show(tabHosts)
	m.selectHost("web01")
	typed(m, "e")
	for _, in := range m.form.fields {
		if in.label == "Network" && in.choices[in.chosen] != "none" {
			t.Errorf("the form has %q", in.choices[in.chosen])
		}
	}
	press(m, "esc")
	i, _ := m.selected()
	if h, err := m.shared(i); err != nil || h.Network != "" {
		t.Errorf("shared with %q, %v", h.Network, err)
	}

	// N knows the possible ones too.
	m.selectHost("web02")
	press(m, "N")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "The address fits: alpha or beta") {
		t.Errorf("N does not say what fits:\n%s", s)
	}
}
