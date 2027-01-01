package vpn

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
)

func TestCheckerFastFirstAndFallbacks(t *testing.T) {
	v := hostlist.VPN{
		Name:    "corp",
		Subnets: []string{"192.0.2.0/24", "2001:db8::/32"},
		DNS:     "intranet.example.com",
		Probe:   "192.0.2.1:443",
	}
	dnsCalled, dialCalled := false, false
	c := Checker{
		Addrs: func() ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("192.0.2.42")}, nil
		},
		Lookup: func(context.Context, string) ([]string, error) {
			dnsCalled = true
			return []string{"192.0.2.10"}, nil
		},
		Dial: func(context.Context, string, string) (net.Conn, error) {
			dialCalled = true
			return nil, nil
		},
	}
	res := c.Check(t.Context(), v)
	if res.State != Up || res.Kind != CheckSubnet || !strings.Contains(res.Via, "192.0.2.0/24") || dnsCalled || dialCalled {
		t.Fatalf("expected subnet short-circuit, got %+v dns=%v dial=%v", res, dnsCalled, dialCalled)
	}

	// IPv6 subnet match.
	c.Addrs = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2001:db8::7")}, nil
	}
	if res := c.Check(t.Context(), v); res.State != Up || res.Kind != CheckSubnet || !strings.Contains(res.Via, "2001:db8::/32") {
		t.Fatalf("expected IPv6 subnet hit, got %+v", res)
	}

	// DNS fallback when subnet does not match.
	c.Addrs = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.51.100.1")}, nil
	}
	if res := c.Check(t.Context(), v); res.State != Up || res.Kind != CheckDNS || !dnsCalled || dialCalled || !strings.Contains(res.Via, "intranet.example.com") {
		t.Fatalf("expected DNS fallback, got %+v dns=%v dial=%v", res, dnsCalled, dialCalled)
	}

	// TCP probe fallback against local listener.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()
	c2 := Checker{
		Addrs:  func() ([]netip.Addr, error) { return nil, nil },
		Lookup: func(context.Context, string) ([]string, error) { return nil, net.UnknownNetworkError("nope") },
	}
	probeVPN := hostlist.VPN{Name: "p", Subnets: []string{"192.0.2.0/24"}, DNS: "x.example.com", Probe: ln.Addr().String()}
	if res := c2.Check(t.Context(), probeVPN); res.State != Up || res.Kind != CheckProbe || !strings.Contains(res.Via, ln.Addr().String()) {
		t.Fatalf("expected probe hit, got %+v", res)
	}

	// Down when nothing matches.
	probeVPN.Probe = ""
	if res := c2.Check(t.Context(), probeVPN); res.State != Down || res.Kind != CheckNone {
		t.Fatalf("expected Down, got %+v", res)
	}
}

func TestStoreRoundTripAndHostAssignments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vpns.yaml")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.VPNs()) != 0 {
		t.Fatalf("expected empty store, got %+v", s.VPNs())
	}
	home := hostlist.VPN{Name: "home", Subnets: []string{"192.0.2.0/24"}}
	if err := s.ChangeVPN(hostlist.VPNChange{New: &home}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHostVPN([]string{"nas", "nas.example.com"}, "home"); err != nil {
		t.Fatal(err)
	}
	if got := s.HostVPN([]string{"nas"}); got != "" {
		t.Fatalf("expected stored under last name only, got %q", got)
	}
	if got := s.HostVPN([]string{"nas", "nas.example.com"}); got != "home" {
		t.Fatalf("expected home, got %q", got)
	}
	// Rename propagates to local host assignment.
	lab := hostlist.VPN{Name: "lab", Subnets: []string{"192.0.2.0/24"}}
	if err := s.ChangeVPN(hostlist.VPNChange{Old: &home, New: &lab}); err != nil {
		t.Fatal(err)
	}
	// Delete refused while still referenced by local host.
	if err := s.ChangeVPN(hostlist.VPNChange{Old: &lab}); err == nil {
		t.Fatal("expected delete refusal while referenced")
	}
	// Re-open from disk and clear host assignment.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.HostVPN([]string{"nas.example.com"}); got != "lab" {
		t.Fatalf("expected lab after reopen, got %q", got)
	}
	if err := reopened.SetHostVPN([]string{"nas.example.com"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := reopened.ChangeVPN(hostlist.VPNChange{Old: &lab}); err != nil {
		t.Fatalf("expected delete after unassign, got %v", err)
	}
}

func TestCatalogRequireInheritanceAndCycles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vpns.yaml")
	own, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := own.ChangeVPN(hostlist.VPNChange{New: &hostlist.VPN{Name: "corp", Subnets: []string{"198.51.100.0/24"}}}); err != nil {
		t.Fatal(err)
	}
	if err := own.SetHostVPN([]string{"direct.example.com"}, "corp"); err != nil {
		t.Fatal(err)
	}
	combined := hostlist.Combined{
		VPNs:      []hostlist.VPN{{Name: "corp", Subnets: []string{"192.0.2.0/24"}}},
		JumpHosts: []hostlist.JumpHost{{Name: "bastion", Address: "bastion.example.com", VPN: "corp"}},
		Hosts:     []hostlist.Host{{Name: "web01.example.com", Jump: "bastion"}},
	}
	cat := BuildCatalog(combined, own)
	if cat.VPNs["corp"].Subnets[0] != "198.51.100.0/24" {
		t.Fatalf("own VPN should override shared list, got %+v", cat.VPNs["corp"])
	}
	reqs := cat.Require([]string{"web01.example.com"}, "bastion", func(name string) ([]string, string, bool) {
		if name == "bastion" {
			return []string{"bastion", "bastion.example.com"}, "", true
		}
		return nil, "", false
	})
	if len(reqs) != 1 || reqs[0].Name != "corp" || reqs[0].Via != "bastion" || !reqs[0].Defined {
		t.Fatalf("expected inherited corp via bastion, got %+v", reqs)
	}

	// Cycle protection across multi-hop jumps.
	reqs = cat.Require([]string{"loop.example.com"}, "a", func(name string) ([]string, string, bool) {
		if name == "a" {
			return []string{"a"}, "b", true
		}
		return []string{"b"}, "a", true
	})
	if len(reqs) != 0 {
		t.Fatalf("expected no requirements for cyclic jump without VPN, got %+v", reqs)
	}

	// Direct host VPN overrides nothing needed for jump.
	reqs = cat.Require([]string{"direct.example.com"}, "", nil)
	if len(reqs) != 1 || reqs[0].Name != "corp" || reqs[0].Via != "" {
		t.Fatalf("expected direct corp VPN, got %+v", reqs)
	}
}

func TestCheckEdgeCases(t *testing.T) {
	if got := (Checker{}).timeout(); got != DefaultTimeout {
		t.Fatalf("default timeout = %v, want %v", got, DefaultTimeout)
	}
	if got := (Checker{Timeout: 250 * time.Millisecond}).timeout(); got != 250*time.Millisecond {
		t.Fatalf("custom timeout = %v, want 250ms", got)
	}

	// Invalid CIDR is skipped before matching the valid subnet.
	c := Checker{
		Addrs: func() ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("192.0.2.5")}, nil
		},
	}
	res := c.Check(t.Context(), hostlist.VPN{Name: "corp", Subnets: []string{"not-a-cidr", "192.0.2.0/24"}})
	if res.State != Up || !strings.Contains(res.Via, "192.0.2.0/24") {
		t.Fatalf("expected invalid CIDR skipped and valid matched, got %+v", res)
	}

	// Default Addrs (LocalAddrs) and default Lookup (localhost) run without panicking.
	def := Checker{Timeout: time.Second}
	res = def.Check(t.Context(), hostlist.VPN{Name: "local", Subnets: []string{"192.0.2.0/24"}, DNS: "localhost"})
	if res.State != Up {
		t.Fatalf("expected localhost DNS or local subnet check to succeed, got %+v", res)
	}

	if _, err := LocalAddrs(); err != nil {
		t.Fatalf("LocalAddrs() failed: %v", err)
	}
	fp1, fp2 := Fingerprint(), Fingerprint()
	if len(fp1) != 64 || fp1 != fp2 {
		t.Fatalf("Fingerprint() = %q / %q, want deterministic 64-char hex", fp1, fp2)
	}

	// addrFromNet handles *net.IPNet, *net.IPAddr (including IPv4-mapped IPv6), nil IP, and other types.
	if ip, ok := addrFromNet(&net.IPNet{IP: net.ParseIP("192.0.2.1")}); !ok || ip.String() != "192.0.2.1" {
		t.Fatalf("IPNet = (%v, %v), want (192.0.2.1, true)", ip, ok)
	}
	if ip, ok := addrFromNet(&net.IPAddr{IP: net.ParseIP("::ffff:192.0.2.2")}); !ok || ip.String() != "192.0.2.2" {
		t.Fatalf("IPAddr = (%v, %v), want (192.0.2.2, true)", ip, ok)
	}
	if _, ok := addrFromNet(&net.IPAddr{}); ok {
		t.Fatal("expected nil IPAddr to return false")
	}
	if _, ok := addrFromNet(&net.TCPAddr{IP: net.ParseIP("192.0.2.3"), Port: 22}); ok {
		t.Fatal("expected TCPAddr to return false")
	}
}

func TestLoadCatalogAndRequireEdges(t *testing.T) {
	// Empty inputs return empty catalog.
	empty := LoadCatalog(config.Config{}, "", "")
	if len(empty.VPNs) != 0 || len(empty.HostVPNs) != 0 {
		t.Fatalf("expected empty catalog, got %+v", empty)
	}
	if reqs := empty.Require([]string{"web01"}, "", nil); reqs != nil {
		t.Fatalf("expected nil requirements for empty HostVPNs, got %+v", reqs)
	}

	// BuildCatalog with combined.Hosts (address + aliases) and nil own store.
	combined := hostlist.Combined{
		VPNs: []hostlist.VPN{{Name: "corp", Subnets: []string{"192.0.2.0/24"}}},
		Hosts: []hostlist.Host{
			{Name: "web01.example.com", Address: "192.0.2.10", Aliases: []string{"w1"}, VPN: "corp"},
			{Name: "missing.example.com", VPN: "unknown"},
		},
	}
	cat := BuildCatalog(combined, nil)
	for _, key := range []string{"web01.example.com", "192.0.2.10", "w1"} {
		if cat.HostVPNs[key] != "corp" {
			t.Fatalf("expected %s -> corp, got %+v", key, cat.HostVPNs)
		}
	}
	// Undefined VPN returns Defined: false.
	reqs := cat.Require([]string{"missing.example.com"}, "", nil)
	if len(reqs) != 1 || reqs[0].Defined || reqs[0].Name != "unknown" {
		t.Fatalf("expected undefined VPN requirement, got %+v", reqs)
	}
	// Duplicate VPN required by both jump and host is deduplicated.
	cat.HostVPNs["gate"] = "corp"
	reqs = cat.Require([]string{"web01.example.com"}, "gate", nil)
	if len(reqs) != 1 || reqs[0].Via != "gate" {
		t.Fatalf("expected deduplicated requirement via gate, got %+v", reqs)
	}

	// LoadCatalog merges accepted lists and local vpns.yaml, ignoring unaccepted lists.
	dir := t.TempDir()
	listDir := filepath.Join(dir, "lists")
	sharedFile := filepath.Join(dir, "shared.yaml")
	ignoredFile := filepath.Join(dir, "ignored.yaml")
	if err := os.WriteFile(sharedFile, []byte("version: 1\nvpns:\n  - name: shared\n    subnets: [192.0.2.0/24]\nhosts:\n  - name: app.example.com\n    vpn: shared\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignoredFile, []byte("version: 1\nvpns:\n  - name: ignored\n    subnets: [198.51.100.0/24]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Lists: []config.List{
			{Name: "shared", File: sharedFile},
			{Name: "ignored", File: ignoredFile},
		},
	}
	src := cfg.Lists[0].Source(listDir)
	l, err := src.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := src.Accept(l); err != nil {
		t.Fatal(err)
	}
	vpnPath := filepath.Join(dir, "vpns.yaml")
	if err := os.WriteFile(vpnPath, []byte("version: 1\nvpns:\n  - name: local\n    dns: local.example.com\nhosts:\n  - name: box.example.com\n    vpn: local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := LoadCatalog(cfg, listDir, vpnPath)
	if _, ok := loaded.VPNs["shared"]; !ok {
		t.Fatalf("expected shared VPN loaded, got %+v", loaded.VPNs)
	}
	if _, ok := loaded.VPNs["local"]; !ok {
		t.Fatalf("expected local VPN loaded, got %+v", loaded.VPNs)
	}
	if _, ok := loaded.VPNs["ignored"]; ok {
		t.Fatalf("unaccepted list VPN must be ignored, got %+v", loaded.VPNs)
	}
	if loaded.HostVPNs["app.example.com"] != "shared" || loaded.HostVPNs["box.example.com"] != "local" {
		t.Fatalf("unexpected HostVPNs: %+v", loaded.HostVPNs)
	}
	// Missing vpns.yaml still loads shared lists.
	onlyShared := LoadCatalog(cfg, listDir, filepath.Join(dir, "missing.yaml"))
	if _, ok := onlyShared.VPNs["shared"]; !ok || len(onlyShared.VPNs) != 1 {
		t.Fatalf("expected only shared VPN, got %+v", onlyShared.VPNs)
	}
}

func TestStoreErrorsAndUpdates(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataDir)
	gotPath, err := DefaultPath()
	if err != nil || gotPath != filepath.Join(dataDir, "ssc", "vpns.yaml") {
		t.Fatalf("DefaultPath() = (%q, %v)", gotPath, err)
	}

	// Open rejects directories, malformed YAML, forbidden sections, and extra host fields.
	if _, err := Open(t.TempDir()); err == nil {
		t.Fatal("expected error opening directory")
	}
	for _, tc := range []struct {
		name string
		text string
		want string
	}{
		{"malformed", "version: 1\nvpns: [\n", ""},
		{"jump_hosts", "version: 1\njump_hosts:\n  - {name: gate, address: 192.0.2.1}\n", "can only have VPNs and host VPN assignments"},
		{"tunnels", "version: 1\ntunnels:\n  - {name: t, host: gate, local_port: 8080, target: localhost:80}\n", "can only have VPNs and host VPN assignments"},
		{"snippets", "version: 1\nsnippets:\n  - {name: s, command: uptime}\n", "can only have VPNs and host VPN assignments"},
		{"host_address", "version: 1\nhosts:\n  - {name: a.example.com, address: 192.0.2.1, vpn: corp}\n", "can only have name and vpn"},
		{"host_user", "version: 1\nhosts:\n  - {name: a.example.com, user: root, vpn: corp}\n", "can only have name and vpn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "vpns.yaml")
			if err := os.WriteFile(p, []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Open(p)
			if err == nil || (tc.want != "" && !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("Open(%s) = %v, want %q", tc.name, err, tc.want)
			}
		})
	}

	// Store.List returns a clone and SetAllHostVPNs covers no-op, update, and alias migration.
	path := filepath.Join(t.TempDir(), "vpns.yaml")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	home := hostlist.VPN{Name: "home", Subnets: []string{"192.0.2.0/24"}}
	lab := hostlist.VPN{Name: "lab", Subnets: []string{"198.51.100.0/24"}}
	if err := s.ChangeVPN(hostlist.VPNChange{New: &home}); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeVPN(hostlist.VPNChange{New: &lab}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllHostVPNs(nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllHostVPNs([]HostEntry{{}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllHostVPNs([]HostEntry{
		{Names: []string{"nas"}, VPN: "home"},
		{Names: []string{"other.example.com"}, VPN: "lab"},
	}); err != nil {
		t.Fatal(err)
	}
	// Setting the exact same assignment is a no-op.
	if err := s.SetHostVPN([]string{"nas"}, "home"); err != nil {
		t.Fatal(err)
	}
	// Changing VPN in place keeps unrelated host intact.
	if err := s.SetHostVPN([]string{"nas"}, "lab"); err != nil {
		t.Fatal(err)
	}
	if s.HostVPN([]string{"nas"}) != "lab" || s.HostVPN([]string{"other.example.com"}) != "lab" {
		t.Fatalf("unexpected assignments: %+v", s.AllHostVPNs())
	}
	// Migrating short name to full name removes the old entry.
	if err := s.SetHostVPN([]string{"nas", "nas.example.com"}, "home"); err != nil {
		t.Fatal(err)
	}
	if s.HostVPN([]string{"nas"}) != "" || s.HostVPN([]string{"nas.example.com"}) != "home" {
		t.Fatalf("alias migration failed: %+v", s.AllHostVPNs())
	}
	list := s.List()
	if list.Version != 1 || len(list.VPNs) != 2 || len(list.Hosts) != 2 {
		t.Fatalf("unexpected List(): %+v", list)
	}

	// Stale ChangeVPN and corrupted file errors.
	stale := hostlist.VPN{Name: "home", Subnets: []string{"203.0.113.0/24"}}
	if err := s.ChangeVPN(hostlist.VPNChange{Old: &stale, New: &home}); err == nil {
		t.Fatal("expected stale ChangeVPN error")
	}
	if err := os.WriteFile(path, []byte("version: 1\nvpns: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeVPN(hostlist.VPNChange{New: &home}); err == nil {
		t.Fatal("expected ChangeVPN error on corrupt file")
	}
	if err := s.SetHostVPN([]string{"nas"}, "home"); err == nil {
		t.Fatal("expected SetHostVPN error on corrupt file")
	}

	// Unwritable path (parent is a regular file).
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	unwritable := makeStore(filepath.Join(blocker, "vpns.yaml"), hostlist.List{Version: 1})
	if err := unwritable.ChangeVPN(hostlist.VPNChange{New: &home}); err == nil {
		t.Fatal("expected write error for unwritable ChangeVPN path")
	}
	if err := unwritable.SetHostVPN([]string{"nas"}, "home"); err == nil {
		t.Fatal("expected write error for unwritable SetHostVPN path")
	}
}

// A list may name the host by its short name, while the own assignment has the full one.
func TestOwnAssignmentWinsUnderAnyName(t *testing.T) {
	own, err := Open(filepath.Join(t.TempDir(), "vpns.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"web01", "web01.example.com"}
	if err := own.SetHostVPN(names, "mine"); err != nil {
		t.Fatal(err)
	}
	combined := hostlist.Combined{Hosts: []hostlist.Host{{Name: "web01", VPN: "theirs"}}}
	if got := BuildCatalog(combined, own).Require(names, "", nil); len(got) != 1 || got[0].Name != "mine" {
		t.Fatalf("got %+v", got)
	}
}
