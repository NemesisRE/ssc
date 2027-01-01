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
	"github.com/NemesisRE/ssc/internal/vpn"
)

// addVPNs creates an isolated local vpns.yaml and stubs network checks offline.
func addVPNs(t *testing.T, m *model) {
	t.Helper()
	m.vpns.path = filepath.Join(t.TempDir(), "vpns.yaml")
	text := "version: 1\nvpns:\n  - name: corp\n    subnets: [192.0.2.0/24]\n"
	if err := os.WriteFile(m.vpns.path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	m.vpns.checker = vpn.Checker{
		Addrs:  func() ([]netip.Addr, error) { return nil, nil },
		Lookup: func(context.Context, string) ([]string, error) { return nil, nil },
		Dial:   func(context.Context, string, string) (net.Conn, error) { return nil, os.ErrNotExist },
	}
	if m.openVPNs(); m.vpns.err != "" {
		t.Fatal(m.vpns.err)
	}
}

func TestVPNTabHiddenByDefault(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addVPNs(t, m)
	title := func(name string) bool {
		return strings.Contains(strings.Join(strings.Split(ansi.Strip(screen(m)), "\n")[:3], ""), name)
	}
	if title("6 VPNs") {
		t.Fatalf("6 VPNs must be hidden by default:\n%s", screen(m))
	}
	press(m, "1", "6")
	if m.tab != tabVPNs || !title("6 VPNs") {
		t.Fatalf("6 must open VPNs view, got tab %d:\n%s", m.tab, screen(m))
	}
	press(m, "esc")
	if m.tab != tabHosts || title("6 VPNs") {
		t.Fatalf("Esc must return to Hosts and hide VPNs again, got tab %d:\n%s", m.tab, screen(m))
	}
}

func TestVPNInheritanceMarkAndPath(t *testing.T) {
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
	addVPNs(t, m)
	if err := m.vpns.store.SetHostVPN([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{
		"corp": {State: vpn.Down},
	}})

	// Host db01 inherits VPN corp from gate.
	m.selectHost("db01")
	s := ansi.Strip(screen(m))
	if !strings.Contains(s, draw.VPNMark) || !strings.Contains(s, "VPN corp") || !strings.Contains(s, "gate → target") {
		t.Fatalf("expected diamond mark and VPN path for db01:\n%s", s)
	}

	// Bastion row shows VPN disconnected.
	press(m, "2")
	bs := ansi.Strip(screen(m))
	if !strings.Contains(bs, draw.VPNMark+"VPN disconnected") {
		t.Fatalf("expected VPN disconnected on bastion:\n%s", bs)
	}

	// Tunnel row inherits VPN corp via gate.
	press(m, "3")
	ts := ansi.Strip(screen(m))
	if !strings.Contains(ts, draw.VPNMark+"VPN disconnected") {
		t.Fatalf("expected VPN disconnected on tunnel:\n%s", ts)
	}

	// When VPN comes up, diamond disappears from host details.
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{
		"corp": {State: vpn.Up, Via: "subnet 192.0.2.0/24 (192.0.2.10)"},
	}})
	press(m, "1")
	m.selectHost("db01")
	upScreen := ansi.Strip(screen(m))
	if strings.Contains(upScreen, "VPN disconnected") {
		t.Fatalf("VPN disconnected must clear once VPN is up:\n%s", upScreen)
	}
}

func TestVPNConfirmDialogOnConnect(t *testing.T) {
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
	addVPNs(t, m)
	if err := m.vpns.store.SetHostVPN([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{
		"corp": {State: vpn.Down},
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
		t.Fatal("Esc must close VPN dialog")
	}

	// Bastion Enter opens dialog with Connect anyway.
	press(m, "2", "enter")
	if m.menu == nil || !m.menu.dialog || m.menu.items[1].label != "Connect anyway" {
		t.Fatalf("expected bastion VPN dialog, got %+v (status: %s)", m.menu, m.status)
	}
	press(m, "esc")

	// Tunnel Enter opens dialog with Start anyway.
	press(m, "3", "enter")
	if m.menu == nil || !m.menu.dialog || m.menu.items[1].label != "Start anyway" {
		t.Fatalf("expected tunnel VPN dialog, got %+v (status: %s)", m.menu, m.status)
	}
	press(m, "esc")
}

func TestVPNAssignMenuAndUndo(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addVPNs(t, m)
	m.selectHost("db01")
	db01Names := m.survey.Hosts[m.cursor[tabHosts]].Names()
	// Open N menu on single host and pick corp (index 1 after "none").
	press(m, "N", "down", "enter")
	if got := m.vpns.store.HostVPN(db01Names); got != "corp" {
		t.Fatalf("expected db01 VPN corp, got %q (status: %s)", got, m.status)
	}

	// Undo restores previous vpns.yaml.
	cmd := press(m, "ctrl+z")
	if cmd == nil {
		t.Fatal("expected undo command")
	}
	m.Update(cmd())
	m.openVPNs()
	if got := m.vpns.store.HostVPN(db01Names); got != "" {
		t.Fatalf("expected undo to clear VPN corp, got %q", got)
	}

	// Multi-select assigns VPN to all selected hosts.
	press(m, "a", "N", "down", "enter")
	for _, h := range m.survey.Hosts {
		if got := m.vpns.store.HostVPN(h.Names()); got != "corp" {
			t.Fatalf("expected %s to have VPN corp, got %q", h.Name, got)
		}
	}

	// Bastion assignment works via N on tabBastions.
	press(m, "esc", "2", "N", "enter") // select "automatic"
	if got := m.vpns.store.HostVPN(m.survey.Bastions[0].Names()); got != "" {
		t.Fatalf("expected bastion VPN cleared, got %q", got)
	}
}

func TestVPNAutoReachSkipAndRecheck(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addVPNs(t, m)
	m.reach.file = filepath.Join(t.TempDir(), "checks.yaml")
	m.own.CheckReachability = new(true)
	if err := m.vpns.store.SetHostVPN([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{
		"corp": {State: vpn.Down},
	}})
	due := m.dueForReach()
	for _, tg := range due {
		if tg.name == "db01" {
			t.Fatalf("dueForReach must skip VPN-blocked host db01, got %+v", due)
		}
	}
	// Transitioning corp Down -> Up clears stale reach and returns an autoReach cmd.
	cmd := m.gotVPNs(vpnsCheckedMsg{results: map[string]vpn.Result{
		"corp": {State: vpn.Up, Via: "subnet 192.0.2.0/24 (192.0.2.5)"},
	}})
	if cmd == nil {
		t.Fatal("expected gotVPNs Down->Up to trigger autoReach")
	}
}

func TestVPNDiagnoseStep(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addVPNs(t, m)
	if err := m.vpns.store.SetHostVPN([]string{"db01"}, "corp"); err != nil {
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
	// Advance diagnose steps until the VPN check finishes.
	var s string
	for range 4 {
		if cmd == nil {
			break
		}
		_, cmd = m.Update(cmd())
		s = ansi.Strip(screen(m))
		if strings.Contains(s, draw.VPNMark) {
			break
		}
	}
	if !strings.Contains(s, draw.VPNMark) || !strings.Contains(s, "corp") {
		t.Fatalf("expected disconnected VPN warning in diagnose dialog:\n%s", s)
	}
	// Ensure Warn sits after Bad to preserve existing enum indices.
	if diagnose.Warn <= diagnose.Bad {
		t.Fatal("diagnose.Warn must sit after diagnose.Bad to preserve existing enum indices")
	}
}

func TestVPNSharedListAndFilter(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addVPNs(t, m)
	m.lists.dir = t.TempDir()
	m.own.Lists = []config.List{{Name: "infra", SSH: "gate", Path: "/srv/infra.yaml"}}
	m.openLists()
	m.Update(listsMsg{found: map[string]fetched{"infra": {list: hostlist.List{
		VPNs:      []hostlist.VPN{{Name: "teamvpn", Subnets: []string{"198.51.100.0/24"}}},
		JumpHosts: []hostlist.JumpHost{{Name: "gate", Address: "192.0.2.1", VPN: "teamvpn"}},
		Hosts:     []hostlist.Host{{Name: "db01.example.com", Jump: "gate"}},
	}}}})
	// Edit list via g -> e, confirm VPN row appears first.
	press(m, "g", "e")
	if m.tab != tabList {
		t.Fatalf("expected tabList, got %d", m.tab)
	}
	rows := m.listRows()
	if len(rows) == 0 || rows[0].vpn == nil || rows[0].vpn.Name != "teamvpn" {
		t.Fatalf("expected teamvpn first in listRows, got %+v", rows)
	}
	// Delete VPN draft via D (fails guard while gate uses it, or check status).
	press(m, "D")
	if !strings.Contains(m.status, "gate") {
		t.Fatalf("expected delete guard mentioning gate, got status %q", m.status)
	}
	// Search vpn= on tabHosts.
	if err := m.vpns.store.SetHostVPN([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	press(m, "esc")
	m.show(tabHosts)
	m.setQuery("vpn=corp")
	if m.rowCount() != 1 {
		t.Fatalf("expected vpn=corp to match 1 host, got %d", m.rowCount())
	}
	m.setQuery("")
	// Filter menu exposes VPN when at least one host has a VPN.
	press(m, "f")
	if !strings.Contains(ansi.Strip(screen(m)), "VPN") {
		t.Fatalf("expected VPN section in filter menu:\n%s", screen(m))
	}
}

func TestVPNPathChainStyles(t *testing.T) {
	const cfg = `Host *
  ControlPath ~/.ssh/cm-%C
Host gate
  HostName 192.0.2.1
Host db01 db01.example.com
  HostName db01.example.com
  ProxyJump gate
`
	m, _ := realConfig(t, mainText, cfg)
	addVPNs(t, m)
	if err := m.vpns.store.SetHostVPN([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("db01")
	i, ok := m.selected()
	if !ok {
		t.Fatal("db01 not selected")
	}
	h, s := m.survey.Hosts[i], m.survey.Settings[i]
	gate := m.survey.Bastions[0]

	// 1. VPN down + shared bastion closed -> VPN Warn, bastion Dim.
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{"corp": {State: vpn.Down}}})
	m.open.bastions = map[string]bool{}
	pieces := m.pathPieces(h.Names(), s)
	if pieces[0].Text != draw.VPNMark+"VPN corp" || pieces[0].Style.GetForeground() != draw.Warn.GetForeground() {
		t.Fatalf("state 1 VPN piece = %q (%v), want Warn", pieces[0].Text, pieces[0].Style.GetForeground())
	}
	if pieces[2].Text != draw.StateMark(false)+"gate" || pieces[2].Style.GetForeground() != draw.Dim.GetForeground() {
		t.Fatalf("state 1 jump piece = %q (%v), want Dim", pieces[2].Text, pieces[2].Style.GetForeground())
	}

	// 2. VPN up + shared bastion closed -> VPN Good, bastion Warn, reachText shows 1-line hint.
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{"corp": {State: vpn.Up}}})
	pieces = m.pathPieces(h.Names(), s)
	if pieces[0].Text != draw.StateMark(true)+"VPN corp" || pieces[0].Style.GetForeground() != draw.Good.GetForeground() {
		t.Fatalf("state 2 VPN piece = %q (%v), want Good", pieces[0].Text, pieces[0].Style.GetForeground())
	}
	if pieces[2].Text != draw.StateMark(false)+"gate" || pieces[2].Style.GetForeground() != draw.Warn.GetForeground() {
		t.Fatalf("state 2 jump piece = %q (%v), want Warn", pieces[2].Text, pieces[2].Style.GetForeground())
	}
	if text, why, look := m.reachText(m.hostTargets(i)[0]); text != "gate disconnected (b)" || why != "" || look.GetForeground() != draw.Dim.GetForeground() {
		t.Fatalf("state 2 reachText = (%q, %q, %v), want (\"gate disconnected (b)\", \"\", Dim)", text, why, look.GetForeground())
	}

	// 3. VPN up + shared bastion open -> VPN Good, bastion Good.
	m.open.bastions = map[string]bool{gate.Dest: true}
	pieces = m.pathPieces(h.Names(), s)
	if pieces[0].Text != draw.StateMark(true)+"VPN corp" || pieces[0].Style.GetForeground() != draw.Good.GetForeground() {
		t.Fatalf("state 3 VPN piece = %q (%v), want Good", pieces[0].Text, pieces[0].Style.GetForeground())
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

func TestOwnVPNsCRUDAndView(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.vpns.path = filepath.Join(dir, "vpns.yaml")
	m.vpns.checker = vpn.Checker{
		Addrs:  func() ([]netip.Addr, error) { return nil, nil },
		Lookup: func(context.Context, string) ([]string, error) { return nil, nil },
		Dial:   func(context.Context, string, string) (net.Conn, error) { return nil, os.ErrNotExist },
	}
	m.openVPNs()

	press(m, "6")
	if m.checkVPNs(true) != nil || m.vpns.results != nil || m.vpns.checking {
		t.Fatal("checkVPNs on empty list must clear results and return nil")
	}
	if _, ok := m.selectedVPN(); ok {
		t.Fatal("selectedVPN must be false when empty")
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
	if data, err := os.ReadFile(m.vpns.path); err != nil || !strings.Contains(string(data), "name: corp") {
		t.Fatalf("saved vpns.yaml err=%v:\n%s", err, data)
	}
	if !strings.Contains(m.status, "VPN corp saved") || !m.vpns.checking {
		t.Fatalf("unexpected status=%q checking=%v", m.status, m.vpns.checking)
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "checking …") {
		t.Fatalf("expected checking indicator in screen:\n%s", s)
	}

	// Duplicate name is refused.
	m.vpns.checking = false
	press(m, "n", "C", "O", "R", "P", "tab", "192.0.2.0/24", "ctrl+s")
	if m.form == nil || m.form.err == "" {
		t.Fatalf("expected duplicate VPN error, got form=%+v status=%q", m.form, m.status)
	}
	press(m, "esc", "down", "enter")

	// Unknown state before first check result.
	if st, _ := m.vpnStatus("corp"); st != "not checked" || m.vpnMark("corp") != "· " {
		t.Fatalf("unexpected unknown status=%q mark=%q", st, m.vpnMark("corp"))
	}

	// Run check via p -> offline checker marks corp Down loudly.
	cmd := press(m, "p")
	if cmd == nil {
		t.Fatal("expected checkVPNs command on p")
	}
	m.Update(cmd())
	if !strings.Contains(m.status, "0 of 1 VPNs connected") {
		t.Fatalf("unexpected loud down status: %q", m.status)
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "no local address in") || !strings.Contains(s, draw.VPNMark+"192.0.2.0/24") {
		t.Fatalf("expected down details:\n%s", s)
	}

	// Up state with Via and affected host listed in describeVPN.
	m.selectHost("db01")
	db01Names := m.survey.Hosts[m.cursor[tabHosts]].Names()
	if err := m.vpns.store.SetHostVPN(db01Names, "corp"); err != nil {
		t.Fatal(err)
	}
	press(m, "6")
	m.Update(vpnsCheckedMsg{
		results: map[string]vpn.Result{"corp": {State: vpn.Up, Via: "subnet 192.0.2.0/24 (192.0.2.10)"}},
		loud:    true,
	})
	if !strings.Contains(m.status, "1 of 1 VPNs connected") || m.vpnUpCount() != 1 {
		t.Fatalf("unexpected loud up status=%q upCount=%d", m.status, m.vpnUpCount())
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "Result        subnet 192.0.2.0/24") || !strings.Contains(s, draw.StateMark(true)+"192.0.2.0/24") || !strings.Contains(s, "local") || !strings.Contains(s, "db01") {
		t.Fatalf("expected up details with the result, highlighted check, local source, and affected host:\n%s", s)
	}

	// Edit corp -> corp2 (propagates to db01).
	press(m, "e", "end", "2", "ctrl+s")
	if data, _ := os.ReadFile(m.vpns.path); !strings.Contains(string(data), "name: corp2") {
		t.Fatalf("expected renamed corp2 in vpns.yaml:\n%s", data)
	}
	// Delete while still referenced by db01 fails with saveVPN error.
	press(m, "D", "down", "enter")
	if !strings.Contains(m.status, "still needs") {
		t.Fatalf("expected delete refusal while referenced, got status %q", m.status)
	}
	// Unassign and delete cleanly.
	if err := m.vpns.store.SetHostVPN(db01Names, ""); err != nil {
		t.Fatal(err)
	}
	press(m, "D", "down", "enter")
	if data, _ := os.ReadFile(m.vpns.path); strings.Contains(string(data), "corp2") || !strings.Contains(m.status, "deleted") {
		t.Fatalf("expected corp2 deleted, status=%q file:\n%s", m.status, data)
	}

	// Corrupted vpns.yaml and missing path trigger hasVPNStore errors.
	if err := os.WriteFile(m.vpns.path, []byte("version: 1\nhosts:\n  - {name: a, user: root, vpn: x}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.openVPNs()
	if m.vpns.err == "" || m.newVPN() != nil || !strings.Contains(m.status, "can only have") {
		t.Fatalf("expected corrupt store error, err=%q status=%q", m.vpns.err, m.status)
	}
	m.vpns.path, m.vpns.store, m.vpns.err = "", nil, ""
	m.openVPNs()
	if m.hasVPNStore() || !strings.Contains(m.status, "no folder") {
		t.Fatalf("expected missing folder error, status=%q", m.status)
	}
}

func TestSharedVPNsAndListEditing(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", workText)
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	addVPNs(t, m)

	ops := filepath.Join(dir, "ops.yaml")
	if err := os.WriteFile(ops, []byte("version: 1\nvpns:\n  - name: teamvpn\n    subnets: [198.51.100.0/24]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, ops)
	typed(m, "g", "enter")
	typed(m, "down", "enter")

	// showList on VPN-only list opens tabVPNs filtered to that list.
	m.showList(0)
	if m.tab != tabVPNs || m.query != "source=ops" {
		t.Fatalf("expected tabVPNs with source=ops, got tab=%d query=%q (status=%q)", m.tab, m.query, m.status)
	}
	m.setQuery("")
	press(m, "down")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "list ops") || !strings.Contains(s, "from the list ops") {
		t.Fatalf("expected shared VPN source details:\n%s", s)
	}

	// L and e on shared VPN open listVPNForm; D opens delete confirmation.
	press(m, "L")
	if m.form == nil || !strings.Contains(m.form.title, "Edit teamvpn") {
		t.Fatalf("expected listVPNForm on L for shared VPN, got form=%+v", m.form)
	}
	press(m, "tab", "tab", "team.example.com", "ctrl+s")
	if m.menu == nil || !strings.Contains(m.menu.title, "Change the list ops") {
		t.Fatalf("expected publish dialog after editing shared VPN, got menu=%+v", m.menu)
	}
	press(m, "esc", "D")
	if m.menu == nil || !strings.Contains(m.menu.title, "Change the list ops") {
		t.Fatalf("expected publish dialog on D for shared VPN, got menu=%+v", m.menu)
	}
	press(m, "esc")

	// L on own corp shares it to ops.yaml (askList skips selection when only one list exists).
	m.selectVPN("corp")
	typed(m, "L")
	if m.form == nil || !strings.Contains(m.form.title, "New VPN in the list ops") {
		t.Fatalf("expected share VPN form, got form=%+v", m.form)
	}
	typed(m, "ctrl+s", "down", "enter")
	if data, _ := os.ReadFile(ops); !strings.Contains(string(data), "name: corp") {
		t.Fatalf("expected corp published to ops.yaml:\n%s", data)
	}

	// Local override deduplicates shared teamvpn in vpnRows.
	if err := m.vpns.store.ChangeVPN(hostlist.VPNChange{New: &hostlist.VPN{Name: "teamvpn", DNS: "local.example.com"}}); err != nil {
		t.Fatal(err)
	}
	teamCount := 0
	for _, r := range m.vpnRows() {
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

	// Edit a second list with VPN, jump host (with VPN), and host (with VPN).
	infra := filepath.Join(dir, "infra.yaml")
	if err := os.WriteFile(infra, []byte(`version: 1
vpns:
  - name: netvpn
    subnets: [198.51.100.0/24]
jump_hosts:
  - name: gw
    address: 192.0.2.1
    vpn: netvpn
hosts:
  - name: app.example.com
    jump: gw
    vpn: netvpn
`), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, infra)
	typed(m, "g", "down", "enter", "down", "enter")
	typed(m, "g", "down", "e")
	if m.tab != tabList {
		t.Fatalf("expected tabList, got %d (status=%q)", m.tab, m.status)
	}
	// Render VPN, jump host, and host detail panes.
	for _, want := range []string{"Checks", "netvpn", "netvpn"} {
		if s := ansi.Strip(screen(m)); !strings.Contains(s, want) {
			t.Fatalf("missing %q on list editor screen:\n%s", want, s)
		}
		press(m, "down")
	}
	// Create, edit, and delete a draft VPN.
	press(m, "n", "down", "down", "down", "down", "down", "enter")
	press(m, "draftvpn", "tab", "192.0.2.0/24", "ctrl+s")
	if l := m.edited(); len(l.edits) != 1 || len(l.work.VPNs) != 2 {
		t.Fatalf("expected draftvpn added, edits=%d vpns=%+v", len(l.edits), l.work.VPNs)
	}
	press(m, "e", "tab", "tab", "draft.example.com", "ctrl+s")
	press(m, "D")
	if l := m.edited(); len(l.work.VPNs) != 1 {
		t.Fatalf("expected draftvpn deleted, vpns=%+v", l.work.VPNs)
	}
	press(m, "esc")

	// Sharing a host with a local VPN attaches the VPN via vpnFor; unknown VPN fails.
	m.selectHost("db01")
	db01Idx, _ := m.selected()
	if err := m.vpns.store.SetHostVPN(m.survey.Hosts[db01Idx].Names(), "corp"); err != nil {
		t.Fatal(err)
	}
	sharedHost, err := m.shared(db01Idx)
	if err != nil || sharedHost.VPN != "corp" {
		t.Fatalf("shared() = (%+v, %v), want VPN corp", sharedHost, err)
	}
	ch, err := m.listChange(hostlist.List{Version: 1}, nil, sharedHost, "")
	if err != nil || ch.VPN == nil || ch.VPN.Name != "corp" {
		t.Fatalf("listChange should attach local VPN corp, got (%+v, %v)", ch, err)
	}
	if _, err := m.listChange(hostlist.List{Version: 1}, nil, hostlist.Host{Name: "x.example.com", VPN: "nope"}, ""); err == nil || !strings.Contains(err.Error(), "Neither the list nor your VPNs") {
		t.Fatalf("expected missing VPN error from vpnFor, got %v", err)
	}

	// combineWith notes when another list's unaccepted next version has a missing VPN.
	m.lists.all[0].used.Hosts = append(m.lists.all[0].used.Hosts, hostlist.Host{Name: "need.example.com", VPN: "futurevpn"})
	m.lists.all[1].next = &hostlist.List{Version: 1, VPNs: []hostlist.VPN{{Name: "futurevpn", DNS: "f.example.com"}}}
	combined := m.combineWith(-1, nil)
	if !strings.Contains(strings.Join(combined.Notes, "\n"), "futurevpn") {
		t.Fatalf("expected combineWith note for futurevpn, got %v", combined.Notes)
	}
}

func TestVPNInteractionsAndEdgeCases(t *testing.T) {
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
	addVPNs(t, m)
	m.reach.file = filepath.Join(t.TempDir(), "checks.yaml")
	m.own.CheckReachability = new(false)

	// Host rename migrates local VPN, and delete clears it.
	m.selectHost("db01")
	if err := m.vpns.store.SetHostVPN([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	typed(m, "e", "tab", "backspace", "2", "ctrl+s")
	if m.vpns.store.HostVPN([]string{"db02"}) != "corp" || m.vpns.store.HostVPN([]string{"db01"}) != "" {
		t.Fatalf("rename did not migrate local VPN: %+v (status=%q)", m.vpns.store.AllHostVPNs(), m.status)
	}
	m.selectHost("db02")
	typed(m, "D", "down", "enter")
	if m.vpns.store.HostVPN([]string{"db02"}) != "" {
		t.Fatalf("delete did not clear local VPN: %+v (status=%q)", m.vpns.store.AllHostVPNs(), m.status)
	}

	// vpnHop covers host lookup (non-bastion), unknown host, and nil survey.
	if names, pj, ok := m.vpnHop("web01"); !ok || len(names) < 2 || pj != "" {
		t.Fatalf("vpnHop(web01) = (%v, %q, %v)", names, pj, ok)
	}
	if _, _, ok := m.vpnHop("unknown-hop"); ok {
		t.Fatal("expected unknown vpnHop to return false")
	}
	savedSurvey := m.survey
	m.survey = nil
	if _, _, ok := m.vpnHop("gate"); ok {
		t.Fatal("expected nil survey vpnHop to return false")
	}
	if m.vpnAffected("corp") != nil || m.hostVPNs() != nil {
		t.Fatal("expected nil slices when survey is nil")
	}
	m.survey = savedSurvey

	// pathPieces handles ProxyCommand (no ProxyJump) with VPN.
	if err := m.vpns.store.SetHostVPN([]string{"web01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("web01")
	i, _ := m.selected()
	pieces := m.pathPieces(m.survey.Hosts[i].Names(), m.survey.Settings[i])
	if len(pieces) < 5 || !strings.Contains(pieces[0].Text, "VPN corp") || pieces[2].Text != "ProxyCommand" {
		t.Fatalf("unexpected ProxyCommand pathPieces: %+v", pieces)
	}

	// vpnMenu edge cases: differing multi-select, inherited note, list note, other tab, and 'n'.
	if err := m.vpns.store.SetHostVPN([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("web01")
	press(m, " ")
	m.selectHost("tun01")
	press(m, " ")
	press(m, "N")
	if m.menu == nil || m.menu.items[0].picked || m.menu.items[1].picked {
		t.Fatalf("expected neither VPN picked for differing multi-select, got %+v", m.menu)
	}
	press(m, "esc", "esc")
	m.selectHost("tun01")
	press(m, "N")
	if m.menu == nil || !strings.Contains(ansi.Strip(screen(m)), "Inherited: corp") {
		t.Fatalf("expected Inherited note in vpnMenu:\n%s", screen(m))
	}
	press(m, "n")
	if m.form == nil || !strings.Contains(m.form.title, "New VPN") {
		t.Fatalf("expected n inside vpnMenu to open newVPN form, got %+v", m.form)
	}
	press(m, "esc", "esc")
	m.lists.hosts["web01"] = hostlist.Host{Name: "web01", VPN: "corp"}
	m.selectHost("web01")
	press(m, "N")
	if m.menu == nil || !strings.Contains(ansi.Strip(screen(m)), "From a list: corp") {
		t.Fatalf("expected list note in vpnMenu:\n%s", screen(m))
	}
	press(m, "esc")
	m.show(tabSnippets)
	m.vpnMenu()
	if m.menu != nil {
		t.Fatal("vpnMenu on tabSnippets must be a no-op")
	}

	// Manual reach check on VPN-blocked host skips and schedules checkVPNs.
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{"corp": {State: vpn.Down}}})
	m.show(tabHosts)
	m.selectHost("web01")
	cmd := press(m, "p")
	if cmd == nil || !strings.Contains(m.status, "Connect VPN corp first.") {
		t.Fatalf("expected VPN skip on manual reach check, status=%q cmd=%v", m.status, cmd)
	}

	// watch.go: look computes net fingerprint, lookedAt triggers checkVPNs, readOwnFiles rechecks, rowName includes list.
	m.vpns.checking = false
	if msg, ok := m.look(false)().(lookedMsg); !ok || msg.net == "" {
		t.Fatalf("expected lookedMsg with net fingerprint, got %#v", msg)
	}
	if cmd := m.lookedAt(lookedMsg{from: m.survey, net: "changed-fp"}); cmd == nil || m.vpns.fingerprint != "changed-fp" {
		t.Fatalf("expected fingerprint update and check cmd, fp=%q cmd=%v", m.vpns.fingerprint, cmd)
	}
	m.vpns.checking = false
	if cmd := m.readOwnFiles(); cmd == nil {
		t.Fatal("expected readOwnFiles to schedule checkVPNs")
	}
	if got := m.rowName(tabVPNs, 0); got != "corp\x00" {
		t.Fatalf("rowName(tabVPNs, 0) = %q, want %q", got, "corp\x00")
	}

	// Filter menu toggles VPN filter on and off.
	press(m, "f")
	for _, it := range m.menu.items {
		if strings.Contains(it.label, "corp") && it.run != nil {
			it.run()
			break
		}
	}
	if len(m.filter["vpn"]) != 1 || m.filter["vpn"][0] != "corp" {
		t.Fatalf("expected VPN filter active, got %+v", m.filter)
	}
	m.toggleFilter("vpn", "corp")
	if len(m.filter["vpn"]) != 0 {
		t.Fatalf("expected VPN filter cleared, got %+v", m.filter)
	}
	press(m, "esc")

	// Diagnose on tabBastions includes VPN step.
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
		if strings.Contains(ds, draw.VPNMark) {
			break
		}
	}
	if !strings.Contains(ds, draw.VPNMark) || !strings.Contains(ds, "corp") {
		t.Fatalf("expected VPN warning in bastion diagnose:\n%s", ds)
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

	// Open tunnel with VPN renders open state and Path.
	m.open.tunnels["tun01"] = true
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "VPN corp") {
		t.Fatalf("expected Path with VPN corp on open tunnel:\n%s", s)
	}

	// Empty vpns tab row check on vpnMenu without selection.
	m.show(tabHosts)
	m.survey.Hosts = nil
	m.vpnMenu()
	if m.menu != nil {
		t.Fatal("vpnMenu without selected host must be a no-op")
	}
}

// Two customers with the same private addresses: ssc asks once instead of guessing.
func TestUnclearVPN(t *testing.T) {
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
	addVPNs(t, m)
	file := filepath.Join(dir, "customers.yaml")
	if err := os.WriteFile(file, []byte(`version: 1
vpns:
  - {name: alpha, dns: a.example.com}
  - {name: beta, dns: b.example.com}
jump_hosts:
  - {name: gate-a, address: 192.0.2.1, vpn: alpha}
  - {name: gate-b, address: 192.0.2.1, vpn: beta}
hosts:
  - {name: web.a.example.com, address: 192.0.2.20, vpn: alpha}
  - {name: web.b.example.com, address: 192.0.2.20, vpn: beta}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, file)
	typed(m, "g", "enter", "down", "enter")
	m.setQuery("")
	m.Update(vpnsCheckedMsg{results: map[string]vpn.Result{"alpha": {State: vpn.Down}, "beta": {State: vpn.Down}}})

	m.show(tabHosts)
	m.selectHost("db01")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "VPN alpha or beta → ") {
		t.Fatalf("the path does not say that it is unclear:\n%s", s)
	}
	if got := m.vpnAffected("alpha"); containsFold(got, "db01") || containsFold(got, "web01") {
		t.Errorf("alpha has hosts that only might need it: %v", got)
	}

	unclear := func() (out []string) {
		for _, n := range m.messages() {
			if strings.HasPrefix(n.text, "Which VPN") {
				out = append(out, n.text)
			}
		}
		return out
	}
	want := []string{"Which VPN does gate need: alpha or beta?", "Which VPN does web01 need: alpha or beta?", "Which VPN does web02 need: alpha or beta?"}
	if got := unclear(); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Enter on a message offers the VPNs, the choice counts for what is behind the jump host.
	choose := func(text string, keys ...string) {
		t.Helper()
		m.show(tabMessages)
		m.cursor[tabMessages] = slices.IndexFunc(m.messages(), func(n message) bool { return strings.Contains(n.text, text) })
		press(m, "enter")
		if s := ansi.Strip(screen(m)); m.menu == nil || !strings.Contains(s, "The address fits: alpha or beta") {
			t.Fatalf("no menu with the VPNs:\n%s", s)
		}
		press(m, append(keys, "enter")...)
	}
	choose("gate", "down")
	choose("web01", "end")
	if got := unclear(); !slices.Equal(got, want[2:]) {
		t.Errorf("still asks %q (%s)", got, m.status)
	}
	if got := m.vpnAffected("alpha"); !containsFold(got, "db01") || containsFold(got, "web01") || containsFold(got, "gate-b") {
		t.Errorf("alpha is needed by %v", got)
	}

	// The form shows that web01 needs none, and sharing it writes no VPN.
	m.show(tabHosts)
	m.selectHost("web01")
	typed(m, "e")
	for _, in := range m.form.fields {
		if in.label == "VPN" && in.choices[in.chosen] != "none" {
			t.Errorf("the form has %q", in.choices[in.chosen])
		}
	}
	press(m, "esc")
	i, _ := m.selected()
	if h, err := m.shared(i); err != nil || h.VPN != "" {
		t.Errorf("shared with %q, %v", h.VPN, err)
	}

	// N knows the possible ones too.
	m.selectHost("web02")
	press(m, "N")
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "The address fits: alpha or beta") {
		t.Errorf("N does not say what fits:\n%s", s)
	}
}
