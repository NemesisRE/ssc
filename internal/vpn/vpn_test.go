package vpn

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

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
	if res.State != Up || !strings.Contains(res.Via, "192.0.2.0/24") || dnsCalled || dialCalled {
		t.Fatalf("expected subnet short-circuit, got %+v dns=%v dial=%v", res, dnsCalled, dialCalled)
	}

	// IPv6 subnet match.
	c.Addrs = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2001:db8::7")}, nil
	}
	if res := c.Check(t.Context(), v); res.State != Up || !strings.Contains(res.Via, "2001:db8::/32") {
		t.Fatalf("expected IPv6 subnet hit, got %+v", res)
	}

	// DNS fallback when subnet does not match.
	c.Addrs = func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.51.100.1")}, nil
	}
	if res := c.Check(t.Context(), v); res.State != Up || !dnsCalled || dialCalled || !strings.Contains(res.Via, "intranet.example.com") {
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
	if res := c2.Check(t.Context(), probeVPN); res.State != Up || !strings.Contains(res.Via, ln.Addr().String()) {
		t.Fatalf("expected probe hit, got %+v", res)
	}

	// Down when nothing matches.
	probeVPN.Probe = ""
	if res := c2.Check(t.Context(), probeVPN); res.State != Down {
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
