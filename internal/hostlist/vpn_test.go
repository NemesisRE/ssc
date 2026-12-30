package hostlist

import (
	"slices"
	"strings"
	"testing"
)

func TestVPNValidationAndLint(t *testing.T) {
	valid := []byte(`version: 1
vpns:
  - name: corp
    subnets: [192.0.2.0/24]
    dns: intranet.example.com
    probe: 192.0.2.1:443
jump_hosts:
  - name: gate
    address: 192.0.2.10
    vpn: corp
hosts:
  - name: web01.example.com
    vpn: corp
`)
	l, findings := Check(valid)
	if len(findings) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
	if len(l.VPNs) != 1 || l.JumpHosts[0].VPN != "corp" || l.Hosts[0].VPN != "corp" {
		t.Fatalf("unexpected parsed list: %+v", l)
	}

	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{"empty vpn", "version: 1\nvpns:\n  - name: corp\n", "at least one of subnets, dns or probe"},
		{"bad subnet", "version: 1\nvpns:\n  - name: corp\n    subnets: [not-a-cidr]\n", "subnets"},
		{"zone subnet", "version: 1\nvpns:\n  - name: corp\n    subnets: [fe80::1%eth0/64]\n", "subnets"},
		{"ip as dns", "version: 1\nvpns:\n  - name: corp\n    dns: 192.0.2.1\n", "dns"},
		{"bad probe", "version: 1\nvpns:\n  - name: corp\n    probe: 192.0.2.1\n", "probe"},
		{"duplicate vpn", "version: 1\nvpns:\n  - name: corp\n    dns: a.example.com\n  - name: CORP\n    dns: b.example.com\n", "twice"},
		{"bad jump vpn", "version: 1\njump_hosts:\n  - name: gate\n    address: 192.0.2.1\n    vpn: \"bad vpn\"\n", "vpn"},
		{"bad host vpn", "version: 1\nhosts:\n  - name: web01.example.com\n    vpn: \"bad vpn\"\n", "vpn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, findings := Check([]byte(tc.yaml))
			if !slices.ContainsFunc(findings, func(f Finding) bool { return !f.Warning && strings.Contains(f.Text, tc.want) }) {
				t.Fatalf("expected error containing %q, got %+v", tc.want, findings)
			}
		})
	}

	warn := []byte(`version: 1
jump_hosts:
  - name: gate
    address: 192.0.2.1
    vpn: missing
hosts:
  - name: web01.example.com
    vpn: missing2
`)
	_, wf := Check(warn)
	if len(wf) != 2 || !wf[0].Warning || !wf[1].Warning {
		t.Fatalf("expected 2 warnings for missing VPNs, got %+v", wf)
	}
	other := List{Version: 1, VPNs: []VPN{{Name: "missing", DNS: "a.example.com"}, {Name: "missing2", Probe: "192.0.2.1:22"}}}
	if _, wf2 := Check(warn, other); len(wf2) != 0 {
		t.Fatalf("expected no warnings when together list defines VPNs, got %+v", wf2)
	}
}

func TestVPNCombineAndBorrow(t *testing.T) {
	first := Named{
		Name: "a", Git: "repo", Path: "a.yaml",
		List: List{
			Version:   1,
			VPNs:      []VPN{{Name: "corp", Subnets: []string{"192.0.2.0/24"}}},
			JumpHosts: []JumpHost{{Name: "gate", Address: "192.0.2.1", VPN: "corp"}},
			Hosts:     []Host{{Name: "web01.example.com", VPN: "corp"}},
		},
	}
	second := Named{
		Name: "b", Git: "repo", Path: "b.yaml",
		List: List{
			Version:   1,
			VPNs:      []VPN{{Name: "corp", Subnets: []string{"198.51.100.0/24"}}},
			JumpHosts: []JumpHost{{Name: "gate", Address: "192.0.2.1", VPN: "other"}},
			Hosts:     []Host{{Name: "web01.example.com", VPN: "other"}, {Name: "db01.example.com", VPN: "nope"}},
		},
	}
	c := Combine([]Named{first, second}, func(string) bool { return false })
	if len(c.VPNs) != 1 || c.VPNs[0].Subnets[0] != "192.0.2.0/24" {
		t.Fatalf("first VPN should win, got %+v", c.VPNs)
	}
	if c.VPNFrom["corp"] != "a" || !slices.Equal(c.LacksVPNs, []string{"nope"}) {
		t.Fatalf("unexpected VPNFrom/LacksVPNs: %+v / %+v", c.VPNFrom, c.LacksVPNs)
	}
	if len(c.Notes) < 3 {
		t.Fatalf("expected conflict notes, got %v", c.Notes)
	}

	// Borrowing VPNs from another file in the same repo.
	b := Named{
		Name: "b", Git: "repo", Path: "b.yaml",
		List: List{
			Version:      1,
			Hosts:        []Host{{Name: "db01.example.com", VPN: "corp"}},
			BorrowedVPNs: []BorrowedVPN{{Name: "corp", Subnets: []string{"192.0.2.0/24"}, File: "a.yaml"}},
		},
	}
	cb := Combine([]Named{b}, func(string) bool { return false })
	if len(cb.VPNs) != 1 || cb.VPNs[0].Name != "corp" {
		t.Fatalf("expected borrowed VPN, got %+v", cb.VPNs)
	}
	// Diff puts VPNs first and includes borrowed origin.
	diff := b.List.Diff(List{Version: 1})
	if len(diff.VPNs) != 1 || !strings.Contains(diff.VPNs[0], "a.yaml") {
		t.Fatalf("unexpected VPN diff: %+v", diff)
	}
	if !strings.HasPrefix(diff.All()[0], "+ corp:") {
		t.Fatalf("VPNs should come first in Diff.All(): %+v", diff.All())
	}
}

func TestVPNChangeAndHostVPN(t *testing.T) {
	initial := []byte(`version: 1
vpns:
  - name: corp
    subnets: [192.0.2.0/24]
jump_hosts:
  - name: gate
    address: 192.0.2.1
    vpn: corp
hosts:
  - name: web01.example.com
    vpn: corp
`)
	// Cannot delete while referenced.
	del := VPNChange{Old: &VPN{Name: "corp", Subnets: []string{"192.0.2.0/24"}}}
	if _, err := del.Apply(initial); err == nil || !strings.Contains(err.Error(), "still needs") {
		t.Fatalf("expected delete refusal, got %v", err)
	}
	// Rename propagates to jump host and host.
	ren := VPNChange{
		Old: &VPN{Name: "corp", Subnets: []string{"192.0.2.0/24"}},
		New: &VPN{Name: "work", Subnets: []string{"192.0.2.0/24"}, DNS: "intranet.example.com"},
	}
	after, err := ren.Apply(initial)
	if err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	l, err := Parse(after)
	if err != nil {
		t.Fatal(err)
	}
	if l.VPNs[0].Name != "work" || l.JumpHosts[0].VPN != "work" || l.Hosts[0].VPN != "work" {
		t.Fatalf("rename did not propagate: %+v", l)
	}
	// Adding host with attached VPN adds missing VPN too.
	add := Change{
		New: &Host{Name: "home.example.com", VPN: "home"},
		VPN: &VPN{Name: "home", Probe: "198.51.100.1:22"},
	}
	withHome, err := add.Apply(after)
	if err != nil {
		t.Fatalf("add host with VPN failed: %v", err)
	}
	l2, err := Parse(withHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(l2.VPNs) != 2 || l2.VPNs[1].Name != "home" {
		t.Fatalf("attached VPN missing: %+v", l2.VPNs)
	}
	// Unreferenced VPN can be deleted.
	remHost := Change{Old: &Host{Name: "home.example.com", VPN: "home"}}
	noHost, err := remHost.Apply(withHome)
	if err != nil {
		t.Fatal(err)
	}
	delHome := VPNChange{Old: &VPN{Name: "home", Probe: "198.51.100.1:22"}}
	clean, err := delHome.Apply(noHost)
	if err != nil {
		t.Fatalf("delete unreferenced VPN failed: %v", err)
	}
	if l3, err := Parse(clean); err != nil || len(l3.VPNs) != 1 {
		t.Fatalf("expected 1 VPN after delete, got %+v, err=%v", l3, err)
	}
}
