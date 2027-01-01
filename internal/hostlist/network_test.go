package hostlist

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNetworkValidationAndLint(t *testing.T) {
	valid := []byte(`version: 1
networks:
  - name: corp
    subnets: [192.0.2.0/24]
    dns: intranet.example.com
    probe: 192.0.2.1:443
jump_hosts:
  - name: gate
    address: 192.0.2.10
    network: corp
hosts:
  - name: web01.example.com
    network: corp
`)
	l, findings := Check(valid)
	if len(findings) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
	if len(l.Networks) != 1 || l.JumpHosts[0].Network != "corp" || l.Hosts[0].Network != "corp" {
		t.Fatalf("unexpected parsed list: %+v", l)
	}

	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{"empty network", "version: 1\nnetworks:\n  - name: corp\n", "at least one of subnets, dns or probe"},
		{"bad subnet", "version: 1\nnetworks:\n  - name: corp\n    subnets: [not-a-cidr]\n", "subnets"},
		{"zone subnet", "version: 1\nnetworks:\n  - name: corp\n    subnets: [fe80::1%eth0/64]\n", "subnets"},
		{"ip as dns", "version: 1\nnetworks:\n  - name: corp\n    dns: 192.0.2.1\n", "dns"},
		{"bad address", "version: 1\nnetworks:\n  - name: corp\n    dns: a.example.com\n    dns_address: fe80::1%eth0\n", "dns_address"},
		{"address without dns", "version: 1\nnetworks:\n  - name: corp\n    subnets: [192.0.2.0/24]\n    dns_address: 192.0.2.1\n", "needs dns"},
		{"bad probe", "version: 1\nnetworks:\n  - name: corp\n    probe: 192.0.2.1\n", "probe"},
		{"duplicate network", "version: 1\nnetworks:\n  - name: corp\n    dns: a.example.com\n  - name: CORP\n    dns: b.example.com\n", "twice"},
		{"bad jump network", "version: 1\njump_hosts:\n  - name: gate\n    address: 192.0.2.1\n    network: \"bad network\"\n", "network"},
		{"bad host network", "version: 1\nhosts:\n  - name: web01.example.com\n    network: \"bad network\"\n", "network"},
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
    network: missing
hosts:
  - name: web01.example.com
    network: missing2
`)
	_, wf := Check(warn)
	if len(wf) != 2 || !wf[0].Warning || !wf[1].Warning {
		t.Fatalf("expected 2 warnings for missing networks, got %+v", wf)
	}
	other := List{Version: 1, Networks: []Network{{Name: "missing", DNS: "a.example.com"}, {Name: "missing2", Probe: "192.0.2.1:22"}}}
	if _, wf2 := Check(warn, other); len(wf2) != 0 {
		t.Fatalf("expected no warnings when together list defines networks, got %+v", wf2)
	}
}

func TestNetworkCombineAndBorrow(t *testing.T) {
	first := Named{
		Name: "a", Git: "repo", Path: "a.yaml",
		List: List{
			Version:   1,
			Networks:  []Network{{Name: "corp", Subnets: []string{"192.0.2.0/24"}}},
			JumpHosts: []JumpHost{{Name: "gate", Address: "192.0.2.1", Network: "corp"}},
			Hosts:     []Host{{Name: "web01.example.com", Network: "corp"}},
		},
	}
	second := Named{
		Name: "b", Git: "repo", Path: "b.yaml",
		List: List{
			Version:   1,
			Networks:  []Network{{Name: "corp", Subnets: []string{"198.51.100.0/24"}}},
			JumpHosts: []JumpHost{{Name: "gate", Address: "192.0.2.1", Network: "other"}},
			Hosts:     []Host{{Name: "web01.example.com", Network: "other"}, {Name: "db01.example.com", Network: "nope"}},
		},
	}
	c := Combine([]Named{first, second}, func(string) bool { return false })
	if len(c.Networks) != 1 || c.Networks[0].Subnets[0] != "192.0.2.0/24" {
		t.Fatalf("first network should win, got %+v", c.Networks)
	}
	if c.NetworkFrom["corp"] != "a" || !slices.Equal(c.LacksNetworks, []string{"nope"}) {
		t.Fatalf("unexpected NetworkFrom/LacksNetworks: %+v / %+v", c.NetworkFrom, c.LacksNetworks)
	}
	if len(c.Notes) < 3 {
		t.Fatalf("expected conflict notes, got %v", c.Notes)
	}

	// Borrowing networks from another file in the same repo.
	b := Named{
		Name: "b", Git: "repo", Path: "b.yaml",
		List: List{
			Version:          1,
			Hosts:            []Host{{Name: "db01.example.com", Network: "corp"}},
			BorrowedNetworks: []BorrowedNetwork{{Name: "corp", Subnets: []string{"192.0.2.0/24"}, File: "a.yaml"}},
		},
	}
	cb := Combine([]Named{b}, func(string) bool { return false })
	if len(cb.Networks) != 1 || cb.Networks[0].Name != "corp" {
		t.Fatalf("expected borrowed network, got %+v", cb.Networks)
	}
	// Diff puts networks first and includes borrowed origin.
	diff := b.List.Diff(List{Version: 1})
	if len(diff.Networks) != 1 || !strings.Contains(diff.Networks[0], "a.yaml") {
		t.Fatalf("unexpected network diff: %+v", diff)
	}
	if !strings.HasPrefix(diff.All()[0], "+ corp:") {
		t.Fatalf("Networks should come first in Diff.All(): %+v", diff.All())
	}
}

func TestNetworkChangeAndHostNetwork(t *testing.T) {
	initial := []byte(`version: 1
networks:
  - name: corp
    subnets: [192.0.2.0/24]
jump_hosts:
  - name: gate
    address: 192.0.2.1
    network: corp
hosts:
  - name: web01.example.com
    network: corp
`)
	// Cannot delete while referenced.
	del := NetworkChange{Old: &Network{Name: "corp", Subnets: []string{"192.0.2.0/24"}}}
	if _, err := del.Apply(initial); err == nil || !strings.Contains(err.Error(), "still needs") {
		t.Fatalf("expected delete refusal, got %v", err)
	}
	// Rename propagates to jump host and host.
	ren := NetworkChange{
		Old: &Network{Name: "corp", Subnets: []string{"192.0.2.0/24"}},
		New: &Network{Name: "work", Subnets: []string{"192.0.2.0/24"}, DNS: "intranet.example.com"},
	}
	after, err := ren.Apply(initial)
	if err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	l, err := Parse(after)
	if err != nil {
		t.Fatal(err)
	}
	if l.Networks[0].Name != "work" || l.JumpHosts[0].Network != "work" || l.Hosts[0].Network != "work" {
		t.Fatalf("rename did not propagate: %+v", l)
	}
	// Adding host with attached network adds missing network too.
	add := Change{
		New:     &Host{Name: "home.example.com", Network: "home"},
		Network: &Network{Name: "home", Probe: "198.51.100.1:22"},
	}
	withHome, err := add.Apply(after)
	if err != nil {
		t.Fatalf("add host with network failed: %v", err)
	}
	l2, err := Parse(withHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(l2.Networks) != 2 || l2.Networks[1].Name != "home" {
		t.Fatalf("attached network missing: %+v", l2.Networks)
	}
	// Unreferenced network can be deleted.
	remHost := Change{Old: &Host{Name: "home.example.com", Network: "home"}}
	noHost, err := remHost.Apply(withHome)
	if err != nil {
		t.Fatal(err)
	}
	delHome := NetworkChange{Old: &Network{Name: "home", Probe: "198.51.100.1:22"}}
	clean, err := delHome.Apply(noHost)
	if err != nil {
		t.Fatalf("delete unreferenced network failed: %v", err)
	}
	if l3, err := Parse(clean); err != nil || len(l3.Networks) != 1 {
		t.Fatalf("expected 1 network after delete, got %+v, err=%v", l3, err)
	}
}

func TestNetworkTitleDiffSameChecksAndErrors(t *testing.T) {
	corp := Network{Name: "corp", Subnets: []string{"192.0.2.0/24"}}
	corpEdited := Network{Name: "corp", Subnets: []string{"192.0.2.0/24"}, DNS: "intranet.example.com"}

	if got := (NetworkChange{New: &corp}).Title(); got != "Add network corp" {
		t.Fatalf("add title = %q", got)
	}
	if got := (NetworkChange{Old: &corp, New: &corpEdited}).Title(); got != "Change network corp" {
		t.Fatalf("change title = %q", got)
	}
	if got := (NetworkChange{Old: &corp}).Title(); got != "Remove network corp" {
		t.Fatalf("remove title = %q", got)
	}
	if diff := (NetworkChange{New: &corp}).Diff(); len(diff.Networks) != 1 || !strings.HasPrefix(diff.Networks[0], "+ corp:") {
		t.Fatalf("add diff = %+v", diff.Networks)
	}
	if diff := (NetworkChange{Old: &corp, New: &corpEdited}).Diff(); len(diff.Networks) != 1 || !strings.HasPrefix(diff.Networks[0], "~ corp:") {
		t.Fatalf("change diff = %+v", diff.Networks)
	}
	if diff := (NetworkChange{Old: &corp}).Diff(); len(diff.Networks) != 1 || !strings.HasPrefix(diff.Networks[0], "- corp:") {
		t.Fatalf("remove diff = %+v", diff.Networks)
	}

	// sameChecks covers mismatches, masked/reordered CIDRs, and invalid CIDR fallback.
	if (Network{Name: "a", DNS: "x.example.com"}).sameChecks(Network{Name: "a", DNS: "y.example.com"}) {
		t.Fatal("different DNS must not match")
	}
	if (Network{Name: "a", Subnets: []string{"192.0.2.0/24", "198.51.100.0/24"}}).sameChecks(Network{Name: "a", Subnets: []string{"192.0.2.0/24"}}) {
		t.Fatal("different subnet counts must not match")
	}
	if !(Network{Name: "a", Subnets: []string{"198.51.100.7/24", "192.0.2.5/24"}}).sameChecks(Network{Name: "a", Subnets: []string{"192.0.2.0/24", "198.51.100.0/24"}}) {
		t.Fatal("equivalent masked CIDRs in different order must match")
	}
	if !(Network{Name: "a", Subnets: []string{"BAD"}}).sameChecks(Network{Name: "a", Subnets: []string{"bad"}}) {
		t.Fatal("case-insensitive invalid CIDR fallback must match")
	}

	one, same, other := Network{Name: "a", DNS: "x.example.com", DNSAddress: "192.0.2.1"}, Network{Name: "a", DNS: "x.example.com", DNSAddress: "192.0.2.1/32"}, Network{Name: "a", DNS: "x.example.com"}
	if !one.sameChecks(same) || one.sameChecks(other) {
		t.Fatal("the address for DNS must count, in any form")
	}
	if got := one.Summary(); got != "DNS x.example.com = 192.0.2.1" {
		t.Fatalf("summary = %q", got)
	}

	// NetworkChange.Apply error paths and same-name edits while referenced.
	if _, err := (NetworkChange{New: &corp}).Apply([]byte("version: 1\nnetworks: [\n")); err == nil {
		t.Fatal("expected parse error")
	}
	initial := []byte(`version: 1
networks:
  - name: corp
    subnets: [192.0.2.0/24]
jump_hosts:
  - name: gate
    address: 192.0.2.1
    network: corp
hosts:
  - name: web01.example.com
    network: corp
`)
	if _, err := (NetworkChange{Old: &corpEdited, New: &corp}).Apply(initial); err == nil || !strings.Contains(err.Error(), "Somebody else") {
		t.Fatalf("expected stale change error, got %v", err)
	}
	// Editing checks without renaming keeps both jump host and host untouched.
	edited, err := (NetworkChange{Old: &corp, New: &corpEdited}).Apply(initial)
	if err != nil {
		t.Fatalf("same-name edit failed: %v", err)
	}
	if l, err := Parse(edited); err != nil || l.Networks[0].DNS != "intranet.example.com" {
		t.Fatalf("unexpected edited list: %+v, %v", l, err)
	}
	// Deleting a network referenced only by a host is refused.
	hostOnly := []byte(`version: 1
networks:
  - name: corp
    subnets: [192.0.2.0/24]
hosts:
  - name: web01.example.com
    network: corp
`)
	if _, err := (NetworkChange{Old: &corp}).Apply(hostOnly); err == nil || !strings.Contains(err.Error(), "web01.example.com still needs") {
		t.Fatalf("expected host reference refusal, got %v", err)
	}

	// Change.Diff includes attached network, and Additions deduplicates existing networks.
	h := Host{Name: "db01.example.com", Network: "home"}
	home := Network{Name: "home", Probe: "198.51.100.1:22"}
	if diff := (Change{New: &h, Network: &home}).Diff(); len(diff.Networks) != 1 || !strings.HasPrefix(diff.Networks[0], "+ home:") {
		t.Fatalf("Change.Diff missing network: %+v", diff.Networks)
	}
	added, err := (Additions{Networks: []Network{corp, home}}).Apply(hostOnly)
	if err != nil {
		t.Fatalf("Additions.Apply failed: %v", err)
	}
	if l, err := Parse(added); err != nil || len(l.Networks) != 2 || l.Networks[1].Name != "home" {
		t.Fatalf("expected deduplicated corp + added home, got %+v, %v", l, err)
	}

	// Combine with identical network checks produces no conflict note.
	sameA := Named{Name: "a", List: List{Version: 1, Networks: []Network{corp}}}
	sameB := Named{Name: "b", List: List{Version: 1, Networks: []Network{corp}}}
	if c := Combine([]Named{sameA, sameB}, func(string) bool { return false }); len(c.Notes) != 0 || len(c.Networks) != 1 {
		t.Fatalf("identical networks should not emit notes: %+v", c)
	}
}

func TestNetworkRepositoryBorrowAndFollow(t *testing.T) {
	if !looksLikeList([]byte("version: 1\nnetworks:\n  - name: corp\n    subnets: [192.0.2.0/24]\n")) {
		t.Fatal("networks-only file should look like a list")
	}
	address, _ := repo(t, map[string]string{
		"networks.yaml":  "version: 1\nnetworks:\n  - {name: corp, subnets: [192.0.2.0/24]}\n  - {name: dup, subnets: [192.0.2.0/24]}\n",
		"networks2.yaml": "version: 1\nnetworks:\n  - {name: dup, subnets: [198.51.100.0/24]}\n",
		"infra.yaml":     "version: 1\njump_hosts:\n  - {name: gate, address: gate.example.com, network: corp}\n",
		"app.yaml":       "version: 1\nhosts:\n  - {name: web01.example.com, jump: gate}\n  - {name: db01.example.com, network: dup}\n",
	})
	state := t.TempDir()
	src := func(name string) Source {
		return Source{Name: name, Git: address, Path: name + ".yaml", Dir: filepath.Join(state, name)}
	}
	appSrc := src("app")
	if err := appSrc.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	appList, err := appSrc.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !appList.HasNetwork("corp") {
		t.Fatalf("expected app list to see nearby network corp: %+v", appList)
	}
	if appList.HasNetwork("dup") {
		t.Fatalf("ambiguous network dup must not pass HasNetwork: %+v", appList)
	}
	if len(appList.BorrowedNetworks) != 2 {
		t.Fatalf("expected corp (via borrowed gate) and dup (direct) borrowed, got %+v", appList.BorrowedNetworks)
	}
	followed := (List{Version: 1}).Follow(appList)
	if !followed.HasNetwork("corp") || len(followed.BorrowedNetworks) != 2 {
		t.Fatalf("Follow did not preserve network borrowing: %+v", followed)
	}
	files, _, err := appSrc.Files(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !(List{Version: 1}).Near(files).HasNetwork("corp") {
		t.Fatal("Near should expose corp network")
	}

	// Combine uses the accepted networks.yaml definition when available and notes ambiguous dup.
	networksAccepted := Named{
		Name: "networks", Git: address, Path: "networks.yaml",
		List: List{Version: 1, Networks: []Network{{Name: "corp", DNS: "updated.example.com"}}},
	}
	combined := Combine([]Named{
		networksAccepted,
		{Name: "app", Git: address, Path: "app.yaml", List: appList},
	}, func(string) bool { return false })
	if len(combined.Networks) != 1 || combined.Networks[0].DNS != "updated.example.com" {
		t.Fatalf("expected accepted networks.yaml override, got %+v", combined.Networks)
	}
	if !slices.ContainsFunc(combined.Notes, func(n string) bool { return strings.Contains(n, "dup") }) {
		t.Fatalf("expected conflict note for ambiguous dup network, got %v", combined.Notes)
	}
}
