package network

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

// All checks have to succeed, and the cheap ones spare the others.
func TestCheckerNeedsAllChecks(t *testing.T) {
	v := hostlist.Network{Name: "corp", Subnets: []string{"198.51.100.0/24", "2001:db8::/32"}, DNS: "intranet.example.com", DNSAddress: "192.0.2.0/24", Probe: "192.0.2.1:443"}
	for _, tc := range []struct {
		name, local, dns string
		closed           bool
		want             Result
		asked            string // what ssc did in the network
	}{
		{"all", "198.51.100.7", "192.0.2.10", false, Result{State: Up, Via: "subnet 198.51.100.0/24 (198.51.100.7), DNS intranet.example.com = 192.0.2.10, probe 192.0.2.1:443"}, "dns tcp"},
		{"IPv6", "2001:db8::7", "::ffff:192.0.2.10", false, Result{State: Up, Via: "subnet 2001:db8::/32 (2001:db8::7), DNS intranet.example.com = ::ffff:192.0.2.10, probe 192.0.2.1:443"}, "dns tcp"},
		{"other network", "203.0.113.7", "192.0.2.10", false, Result{State: Down, Kind: CheckSubnet, Reason: "no local address in 198.51.100.0/24, 2001:db8::/32"}, ""},
		{"same network without the network", "198.51.100.7", "", false, Result{State: Down, Kind: CheckDNS, Reason: "intranet.example.com does not resolve"}, "dns"},
		{"every name resolves", "198.51.100.7", "203.0.113.1", false, Result{State: Down, Kind: CheckDNS, Reason: "intranet.example.com resolves to 203.0.113.1 instead of 192.0.2.0/24"}, "dns"},
		{"no answer", "198.51.100.7", "192.0.2.10", true, Result{State: Down, Kind: CheckProbe, Reason: "no answer from 192.0.2.1:443"}, "dns tcp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			c := Checker{
				Addrs: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr(tc.local)}, nil },
				Lookup: func(context.Context, string) ([]string, error) {
					asked = append(asked, "dns")
					if tc.dns == "" {
						return nil, net.UnknownNetworkError("nope")
					}
					return []string{tc.dns}, nil
				},
				Dial: func(context.Context, string, string) (net.Conn, error) {
					asked = append(asked, "tcp")
					if tc.closed {
						return nil, os.ErrDeadlineExceeded
					}
					conn, _ := net.Pipe()
					return conn, nil
				},
			}
			if got := c.Check(t.Context(), v); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
			if got := strings.Join(asked, " "); got != tc.asked {
				t.Errorf("asked %q, want %q", got, tc.asked)
			}
		})
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if res := (Checker{}).Check(t.Context(), hostlist.Network{Name: "p", Probe: ln.Addr().String()}); res.State != Up {
		t.Errorf("a real port: %+v", res)
	}
	if res := (Checker{}).Check(t.Context(), hostlist.Network{Name: "nothing"}); res.State != Down {
		t.Errorf("without checks: %+v", res)
	}
}

func TestStoreRoundTripAndHostAssignments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "networks.yaml")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Networks()) != 0 {
		t.Fatalf("expected empty store, got %+v", s.Networks())
	}
	home := hostlist.Network{Name: "home", Subnets: []string{"192.0.2.0/24"}}
	if err := s.ChangeNetwork(hostlist.NetworkChange{New: &home}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHostNetwork([]string{"nas", "nas.example.com"}, "home"); err != nil {
		t.Fatal(err)
	}
	if got := s.HostNetwork([]string{"nas"}); got != "" {
		t.Fatalf("expected stored under last name only, got %q", got)
	}
	if got := s.HostNetwork([]string{"nas", "nas.example.com"}); got != "home" {
		t.Fatalf("expected home, got %q", got)
	}
	// Rename propagates to local host assignment.
	lab := hostlist.Network{Name: "lab", Subnets: []string{"192.0.2.0/24"}}
	if err := s.ChangeNetwork(hostlist.NetworkChange{Old: &home, New: &lab}); err != nil {
		t.Fatal(err)
	}
	// Delete refused while still referenced by local host.
	if err := s.ChangeNetwork(hostlist.NetworkChange{Old: &lab}); err == nil {
		t.Fatal("expected delete refusal while referenced")
	}
	// Re-open from disk and clear host assignment.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.HostNetwork([]string{"nas.example.com"}); got != "lab" {
		t.Fatalf("expected lab after reopen, got %q", got)
	}
	if err := reopened.SetHostNetwork([]string{"nas.example.com"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := reopened.ChangeNetwork(hostlist.NetworkChange{Old: &lab}); err != nil {
		t.Fatalf("expected delete after unassign, got %v", err)
	}
}

func TestCatalogRequireInheritanceAndCycles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "networks.yaml")
	own, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := own.ChangeNetwork(hostlist.NetworkChange{New: &hostlist.Network{Name: "corp", Subnets: []string{"198.51.100.0/24"}}}); err != nil {
		t.Fatal(err)
	}
	if err := own.SetHostNetwork([]string{"direct.example.com"}, "corp"); err != nil {
		t.Fatal(err)
	}
	combined := hostlist.Combined{
		Networks:  []hostlist.Network{{Name: "corp", Subnets: []string{"192.0.2.0/24"}}},
		JumpHosts: []hostlist.JumpHost{{Name: "bastion", Address: "bastion.example.com", Network: "corp"}},
		Hosts:     []hostlist.Host{{Name: "web01.example.com", Jump: "bastion"}},
	}
	cat := BuildCatalog(combined, own)
	if cat.Networks["corp"].Subnets[0] != "198.51.100.0/24" {
		t.Fatalf("own network should override shared list, got %+v", cat.Networks["corp"])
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
		t.Fatalf("expected no requirements for cyclic jump without network, got %+v", reqs)
	}

	// Direct host network overrides nothing needed for jump.
	reqs = cat.Require([]string{"direct.example.com"}, "", nil)
	if len(reqs) != 1 || reqs[0].Name != "corp" || reqs[0].Via != "" {
		t.Fatalf("expected direct corp network, got %+v", reqs)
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
	res := c.Check(t.Context(), hostlist.Network{Name: "corp", Subnets: []string{"not-a-cidr", "192.0.2.0/24"}})
	if res.State != Up || !strings.Contains(res.Via, "192.0.2.0/24") {
		t.Fatalf("expected invalid CIDR skipped and valid matched, got %+v", res)
	}

	// The real DNS.
	def := Checker{Timeout: time.Second}
	res = def.Check(t.Context(), hostlist.Network{Name: "local", DNS: "localhost"})
	if res.State != Up {
		t.Fatalf("expected localhost to resolve, got %+v", res)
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
	if len(empty.Networks) != 0 || len(empty.HostNetworks) != 0 {
		t.Fatalf("expected empty catalog, got %+v", empty)
	}
	if reqs := empty.Require([]string{"web01"}, "", nil); reqs != nil {
		t.Fatalf("expected nil requirements for empty HostNetworks, got %+v", reqs)
	}

	// BuildCatalog with combined.Hosts (address + aliases) and nil own store.
	combined := hostlist.Combined{
		Networks: []hostlist.Network{{Name: "corp", Subnets: []string{"192.0.2.0/24"}}},
		Hosts: []hostlist.Host{
			{Name: "web01.example.com", Address: "192.0.2.10", Aliases: []string{"w1"}, Network: "corp"},
			{Name: "missing.example.com", Network: "unknown"},
		},
	}
	cat := BuildCatalog(combined, nil)
	for _, key := range []string{"web01.example.com", "192.0.2.10", "w1"} {
		if got := cat.Require([]string{key}, "", nil); len(got) != 1 || got[0].Name != "corp" {
			t.Fatalf("expected %s -> corp, got %+v", key, got)
		}
	}
	// Undefined network returns Defined: false.
	reqs := cat.Require([]string{"missing.example.com"}, "", nil)
	if len(reqs) != 1 || reqs[0].Defined || reqs[0].Name != "unknown" {
		t.Fatalf("expected undefined network requirement, got %+v", reqs)
	}
	// Duplicate network required by both jump and host is deduplicated.
	cat.HostNetworks["gate"] = "corp"
	reqs = cat.Require([]string{"web01.example.com"}, "gate", nil)
	if len(reqs) != 1 || reqs[0].Via != "gate" {
		t.Fatalf("expected deduplicated requirement via gate, got %+v", reqs)
	}

	// LoadCatalog merges accepted lists and local networks.yaml, ignoring unaccepted lists.
	dir := t.TempDir()
	listDir := filepath.Join(dir, "lists")
	sharedFile := filepath.Join(dir, "shared.yaml")
	ignoredFile := filepath.Join(dir, "ignored.yaml")
	if err := os.WriteFile(sharedFile, []byte("version: 1\nnetworks:\n  - name: shared\n    subnets: [192.0.2.0/24]\nhosts:\n  - name: app.example.com\n    network: shared\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignoredFile, []byte("version: 1\nnetworks:\n  - name: ignored\n    subnets: [198.51.100.0/24]\n"), 0o600); err != nil {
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
	networkPath := filepath.Join(dir, "networks.yaml")
	if err := os.WriteFile(networkPath, []byte("version: 1\nnetworks:\n  - name: local\n    dns: local.example.com\nhosts:\n  - name: box.example.com\n    network: local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := LoadCatalog(cfg, listDir, networkPath)
	if _, ok := loaded.Networks["shared"]; !ok {
		t.Fatalf("expected shared network loaded, got %+v", loaded.Networks)
	}
	if _, ok := loaded.Networks["local"]; !ok {
		t.Fatalf("expected local network loaded, got %+v", loaded.Networks)
	}
	if _, ok := loaded.Networks["ignored"]; ok {
		t.Fatalf("unaccepted list network must be ignored, got %+v", loaded.Networks)
	}
	if loaded.HostNetworks["app.example.com"] != "shared" || loaded.HostNetworks["box.example.com"] != "local" {
		t.Fatalf("unexpected HostNetworks: %+v", loaded.HostNetworks)
	}
	// Missing networks.yaml still loads shared lists.
	onlyShared := LoadCatalog(cfg, listDir, filepath.Join(dir, "missing.yaml"))
	if _, ok := onlyShared.Networks["shared"]; !ok || len(onlyShared.Networks) != 1 {
		t.Fatalf("expected only shared network, got %+v", onlyShared.Networks)
	}
}

func TestStoreErrorsAndUpdates(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataDir)
	gotPath, err := DefaultPath()
	if err != nil || gotPath != filepath.Join(dataDir, "ssc", "networks.yaml") {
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
		{"malformed", "version: 1\nnetworks: [\n", ""},
		{"jump_hosts", "version: 1\njump_hosts:\n  - {name: gate, address: 192.0.2.1}\n", "can only have networks, and hosts"},
		{"tunnels", "version: 1\ntunnels:\n  - {name: t, host: gate, local_port: 8080, target: localhost:80}\n", "can only have networks, and hosts"},
		{"snippets", "version: 1\nsnippets:\n  - {name: s, command: uptime}\n", "can only have networks, and hosts"},
		{"host_address", "version: 1\nhosts:\n  - {name: a.example.com, address: 192.0.2.1, network: corp}\n", "can only have name and network"},
		{"host_user", "version: 1\nhosts:\n  - {name: a.example.com, user: root, network: corp}\n", "can only have name and network"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "networks.yaml")
			if err := os.WriteFile(p, []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Open(p)
			if err == nil || (tc.want != "" && !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("Open(%s) = %v, want %q", tc.name, err, tc.want)
			}
		})
	}

	// Store.List returns a clone and SetAllHostNetworks covers no-op, update, and alias migration.
	path := filepath.Join(t.TempDir(), "networks.yaml")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	home := hostlist.Network{Name: "home", Subnets: []string{"192.0.2.0/24"}}
	lab := hostlist.Network{Name: "lab", Subnets: []string{"198.51.100.0/24"}}
	if err := s.ChangeNetwork(hostlist.NetworkChange{New: &home}); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeNetwork(hostlist.NetworkChange{New: &lab}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllHostNetworks(nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllHostNetworks([]HostEntry{{}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllHostNetworks([]HostEntry{
		{Names: []string{"nas"}, Network: "home"},
		{Names: []string{"other.example.com"}, Network: "lab"},
	}); err != nil {
		t.Fatal(err)
	}
	// Setting the exact same assignment is a no-op.
	if err := s.SetHostNetwork([]string{"nas"}, "home"); err != nil {
		t.Fatal(err)
	}
	// Changing network in place keeps unrelated host intact.
	if err := s.SetHostNetwork([]string{"nas"}, "lab"); err != nil {
		t.Fatal(err)
	}
	if s.HostNetwork([]string{"nas"}) != "lab" || s.HostNetwork([]string{"other.example.com"}) != "lab" {
		t.Fatalf("unexpected assignments: %+v", s.AllHostNetworks())
	}
	// Migrating short name to full name removes the old entry.
	if err := s.SetHostNetwork([]string{"nas", "nas.example.com"}, "home"); err != nil {
		t.Fatal(err)
	}
	if s.HostNetwork([]string{"nas"}) != "" || s.HostNetwork([]string{"nas.example.com"}) != "home" {
		t.Fatalf("alias migration failed: %+v", s.AllHostNetworks())
	}
	list := s.List()
	if list.Version != 1 || len(list.Networks) != 2 || len(list.Hosts) != 2 {
		t.Fatalf("unexpected List(): %+v", list)
	}

	// Stale ChangeNetwork and corrupted file errors.
	stale := hostlist.Network{Name: "home", Subnets: []string{"203.0.113.0/24"}}
	if err := s.ChangeNetwork(hostlist.NetworkChange{Old: &stale, New: &home}); err == nil {
		t.Fatal("expected stale ChangeNetwork error")
	}
	if err := os.WriteFile(path, []byte("version: 1\nnetworks: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeNetwork(hostlist.NetworkChange{New: &home}); err == nil {
		t.Fatal("expected ChangeNetwork error on corrupt file")
	}
	if err := s.SetHostNetwork([]string{"nas"}, "home"); err == nil {
		t.Fatal("expected SetHostNetwork error on corrupt file")
	}

	// Unwritable path (parent is a regular file).
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	unwritable := makeStore(filepath.Join(blocker, "networks.yaml"), hostlist.List{Version: 1})
	if err := unwritable.ChangeNetwork(hostlist.NetworkChange{New: &home}); err == nil {
		t.Fatal("expected write error for unwritable ChangeNetwork path")
	}
	if err := unwritable.SetHostNetwork([]string{"nas"}, "home"); err == nil {
		t.Fatal("expected write error for unwritable SetHostNetwork path")
	}
}

// A list may name the host by its short name, while the own assignment has the full one.
func TestOwnAssignmentWinsUnderAnyName(t *testing.T) {
	own, err := Open(filepath.Join(t.TempDir(), "networks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"web01", "web01.example.com"}
	if err := own.SetHostNetwork(names, "mine"); err != nil {
		t.Fatal(err)
	}
	combined := hostlist.Combined{Hosts: []hostlist.Host{{Name: "web01", Network: "theirs"}}}
	if got := BuildCatalog(combined, own).Require(names, "", nil); len(got) != 1 || got[0].Name != "mine" {
		t.Fatalf("got %+v", got)
	}
}

// Customers use the same private addresses, so an address alone must not decide.
func TestAddressIsOnlyAHint(t *testing.T) {
	combined := hostlist.Combine([]hostlist.Named{{Name: "a", List: hostlist.List{
		Networks: []hostlist.Network{{Name: "A", DNS: "a.example.com"}, {Name: "B", DNS: "b.example.com"}},
		JumpHosts: []hostlist.JumpHost{
			{Name: "gate-a", Address: "192.0.2.1", Network: "A", Domains: []string{"a.example.com"}},
			{Name: "gate-b", Address: "192.0.2.1", Network: "B"},
		},
		Hosts: []hostlist.Host{
			{Name: "only.b.example.com", Address: "192.0.2.10", Network: "B"},
			{Name: "web.a.example.com", Address: "192.0.2.20"}, // needs A because of its domain
			{Name: "web.b.example.com", Address: "192.0.2.20", Network: "B"},
			{Name: "db.example.com", Address: "192.0.2.30", Network: "A"},
			{Name: "nas.example.com", Address: "192.0.2.30"},
			{Name: "behind.a.example.com", Address: "192.0.2.40"},
			{Name: "192.0.2.50", Network: "A"},
			{Name: "alias.example.com", Address: "192.0.2.60", Aliases: []string{"192.0.2.50"}, Network: "B"},
		},
	}}}, func(string) bool { return false })
	own, err := Open(filepath.Join(t.TempDir(), "networks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := own.SetAllHostNetworks([]HostEntry{
		{Names: []string{"mine", "192.0.2.20"}, Network: "A"}, // the address is not the name
		{Names: []string{"home"}, Network: None},
	}); err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog(combined, own)
	hop := func(name string) ([]string, string, bool) { return []string{name, "192.0.2.1"}, "", true }
	for _, tc := range []struct {
		names, jump, want string
	}{
		{"x 192.0.2.10", "", "B"},
		{"x 192.0.2.20", "", "A or B"},
		{"x 192.0.2.30", "", "A or none"},
		{"x 192.0.2.40", "", ""}, // nobody says that it needs a network without the jump host
		{"x 192.0.2.99", "", ""},
		{"nas.example.com 192.0.2.30", "", ""}, // the list says that it needs none
		{"db.example.com 192.0.2.30", "", "A"},
		{"192.0.2.50", "", "A"},
		{"mine 192.0.2.20", "", "A"},
		{"home 192.0.2.20", "", ""},
		{"x 192.0.2.10", "gate-a", "A via gate-a"}, // the address is one behind the jump host
		{"web.b.example.com 192.0.2.20", "gate-a", "A via gate-a, B"},
		{"x 192.0.2.10", "other", "A or B via other"}, // the jump host has to be settled first
	} {
		var got []string
		for _, r := range cat.Require(strings.Fields(tc.names), tc.jump, hop) {
			text := r.Label()
			if r.Via != "" {
				text += " via " + r.Via
			}
			if r.Defined != (len(r.Options) == 0) {
				t.Errorf("%s: %+v", tc.names, r)
			}
			got = append(got, text)
		}
		if text := strings.Join(got, ", "); text != tc.want {
			t.Errorf("%s through %q needs %q, want %q", tc.names, tc.jump, text, tc.want)
		}
	}

	// The same file again: a host without a network needs none.
	again, err := Open(own.path)
	if err != nil || again.HostNetwork([]string{"home"}) != None || again.HostNetwork([]string{"other", "192.0.2.20"}) != "" {
		t.Fatalf("%v: %+v", err, again)
	}
	if err := again.SetHostNetwork([]string{"home"}, ""); err != nil || again.HostNetwork([]string{"home"}) != "" {
		t.Fatalf("%v: %+v", err, again.AllHostNetworks())
	}
}

func TestNoNetworkAsksNothing(t *testing.T) {
	cat := BuildCatalog(hostlist.Combined{Hosts: []hostlist.Host{{Name: "web.example.com", Address: "192.0.2.1"}}}, nil)
	if len(cat.HostNetworks)+len(cat.Addresses) != 0 {
		t.Errorf("%+v", cat)
	}
}
