package tui

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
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
	press(m, "5", "tab")
	if m.tab != tabMessages && m.tab != tabHosts {
		t.Fatalf("Tab must skip hidden VPNs view, got %d", m.tab)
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
	press(m, "esc", "2", "N", "enter") // select "none"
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
