package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/favorites"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/vpn"
)

func addFavorites(t *testing.T, m *model) {
	t.Helper()
	if m.openFavorites(filepath.Join(t.TempDir(), "favorites.json")); m.favs == nil {
		t.Fatal(m.favErr)
	}
}

// star gives a host a star and the VPN corp.
func star(t *testing.T, m *model, names ...string) {
	t.Helper()
	if err := errors.Join(m.favs.Set(favorites.Host, names, true), m.vpns.store.SetHostVPN(names, "corp")); err != nil {
		t.Fatal(err)
	}
}

func has(m *model, name string) (favorite, needs bool) {
	return m.favs.Has(favorites.Host, []string{name}), m.vpns.store.HostVPN([]string{name}) != ""
}

const threeHosts = "Host web01\n  HostName 192.0.2.1\nHost web02\n  HostName 192.0.2.2\nHost web03\n  HostName 192.0.2.3\n"

func TestDeletedHostsLeaveNothingBehind(t *testing.T) {
	for name, drop := range map[string]func(*model) tea.Cmd{
		"one":     func(m *model) tea.Cmd { return m.askDeleteHost(m.survey.Hosts[0]) },
		"several": func(m *model) tea.Cmd { return m.askDeleteHosts([]int{0, 1}, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := realConfig(t, mainText, threeHosts)
			addVPNs(t, m)
			addFavorites(t, m)
			star(t, m, "web01")
			star(t, m, "web03")
			settle(m, drop(m))
			typed(m, "down", "enter")
			if fav, needs := has(m, "web01"); fav || needs {
				t.Errorf("web01 is gone, but has a star: %v, a VPN: %v (%s)", fav, needs, m.status)
			}
			if fav, needs := has(m, "web03"); !fav || !needs {
				t.Errorf("web03 has lost its star: %v or its VPN: %v", !fav, !needs)
			}
			typed(m, "ctrl+z")
			if fav, needs := has(m, "web01"); !fav || !needs {
				t.Errorf("undo did not bring back the star: %v or the VPN: %v (%s)", fav, needs, m.status)
			}
		})
	}
}

// The hosts are gone by then, so the message has to say what is left.
func TestDeletedHostsWithBrokenFavorites(t *testing.T) {
	for name, drop := range map[string]func(*model) tea.Cmd{
		"one":     func(m *model) tea.Cmd { return m.askDeleteHost(m.survey.Hosts[0]) },
		"several": func(m *model) tea.Cmd { return m.askDeleteHosts([]int{0, 1}, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := realConfig(t, mainText, threeHosts)
			addVPNs(t, m)
			addFavorites(t, m)
			star(t, m, "web01")
			settle(m, drop(m))
			if err := os.WriteFile(m.favFile, []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}
			typed(m, "down", "enter")
			if !strings.Contains(m.status, "The favorites could not be saved") {
				t.Errorf("got %q", m.status)
			}
			if data, _ := os.ReadFile(m.favFile); string(data) != "{broken" {
				t.Errorf("the broken file was overwritten: %q", data)
			}
		})
	}
}

func TestDeletedTunnelLosesItsStar(t *testing.T) {
	const tunnel = "Host web-tun\n  HostName 192.0.2.1\n  LocalForward 8080 localhost:80\n"
	for name, test := range map[string]struct {
		more         string // a further forward
		broken, star bool
	}{
		"the last forward":    {},
		"one of two forwards": {more: "  LocalForward 8081 localhost:81\n", star: true},
		"broken favorites":    {broken: true, star: true},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := realConfig(t, mainText, threeHosts+tunnel+test.more)
			addFavorites(t, m)
			typed(m, "3", "F", "D")
			if test.more != "" {
				typed(m, "enter") // the first one
			}
			if test.broken {
				if err := os.WriteFile(m.favFile, []byte("{broken"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			typed(m, "down", "enter")
			if !strings.Contains(m.status, "8080 deleted") && !test.broken {
				t.Fatalf("not deleted: %s", m.status)
			}
			if got := strings.Contains(m.status, "The favorites could not be saved"); got != test.broken {
				t.Errorf("got %q", m.status)
			}
			if got := m.favs.Has(favorites.Tunnel, []string{"web-tun"}); got != test.star {
				t.Errorf("star: %v", got)
			}
		})
	}
}

func TestSnippetStarFollowsItsName(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addFavorites(t, m)
	m.snippets.path = filepath.Join(t.TempDir(), "snippets.yaml")
	m.openSnippets()
	old, now := hostlist.Snippet{Name: "disk", Command: "df"}, hostlist.Snippet{Name: "space", Command: "df"}
	m.saveSnippet(hostlist.SnippetChange{New: &old})
	if err := m.favs.SetSnippet("", "disk", true); err != nil {
		t.Fatal(err)
	}
	changes, ok := m.saveSnippet(hostlist.SnippetChange{Old: &old, New: &now})
	if !ok || len(changes) != 2 || !m.favs.HasSnippet("", "space") || m.favs.HasSnippet("", "disk") {
		t.Fatalf("the star did not follow: %s", m.status)
	}
	if m.saveSnippet(hostlist.SnippetChange{Old: &now}); m.favs.HasSnippet("", "space") {
		t.Fatal("the star of a deleted snippet stays")
	}
}

// The further names of a jump host depend on the hosts that use it.
func TestJumpHostKeepsStarAndVPN(t *testing.T) {
	m, _ := realConfig(t, mainText, "Host gate gate.example.com\n  HostName 192.0.2.1\nHost a\n  HostName 192.0.2.5\n  ProxyJump me@gate:22\n")
	addVPNs(t, m)
	addFavorites(t, m)
	typed(m, "2", "F", "N", "down", "enter")
	name := m.survey.Bastions[0].Name
	if !m.favs.Has(favorites.Bastion, []string{name}) || m.vpns.store.HostVPN([]string{name}) != "corp" {
		t.Fatalf("not saved as %s: %s", name, m.status)
	}
}

func TestHostNeedsSeveralVPNs(t *testing.T) {
	m, _ := realConfig(t, mainText, "Host gate\n  HostName 192.0.2.1\nHost a\n  HostName 192.0.2.5\n  ProxyJump gate\n")
	addVPNs(t, m)
	lab := hostlist.VPN{Name: "lab", DNS: "lab.example.com"}
	if err := errors.Join(
		m.vpns.store.ChangeVPN(hostlist.VPNChange{New: &lab}),
		m.vpns.store.SetHostVPN([]string{"gate"}, "corp"),
		m.vpns.store.SetHostVPN([]string{"a"}, "lab"),
	); err != nil {
		t.Fatal(err)
	}
	if got := m.vpnAffected("lab"); !slices.Equal(got, []string{"a"}) {
		t.Errorf("lab: %q", got)
	}
	if got := m.vpnAffected("corp"); !slices.Equal(got, []string{"a", "gate"}) {
		t.Errorf("corp: %q", got)
	}
	m.setQuery("vpn=lab")
	if got := m.visible(tabHosts); len(got) != 1 {
		t.Errorf("vpn=lab finds %d hosts", len(got))
	}
}

// The name server of a VPN often answers only some seconds after its address is there.
func TestVPNThatComesUpSlowly(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addVPNs(t, m)
	lab := hostlist.VPN{Name: "lab", DNS: "lab.example.com"}
	if err := m.vpns.store.ChangeVPN(hostlist.VPNChange{New: &lab}); err != nil {
		t.Fatal(err)
	}
	now, ready := time.Now(), false
	m.now = func() time.Time { return now }
	m.vpns.checker.Lookup = func(context.Context, string) ([]string, error) {
		if ready {
			return []string{"192.0.2.1"}, nil
		}
		return nil, os.ErrNotExist
	}
	check := func(cmd tea.Cmd) {
		if cmd != nil {
			msg := cmd().(vpnsCheckedMsg)
			msg.fingerprint = "new"
			m.gotVPNs(msg)
		}
	}
	check(m.followNetwork("new"))
	ready = true
	if m.followNetwork("new") != nil {
		t.Fatal("it must not check at every look")
	}
	now = now.Add(5 * time.Second)
	check(m.followNetwork("new"))
	if r, _ := m.vpnResultOf("lab"); r.State != vpn.Up {
		t.Fatalf("lab is still %v", r.State)
	}
	m.vpns.results["corp"] = vpnResult{State: vpn.Up}
	now = now.Add(time.Minute)
	if m.followNetwork("new") != nil {
		t.Error("it checks again although all VPNs are connected")
	}
}

// BenchmarkVPNs draws the host list of a large config in which many hosts need a VPN.
func BenchmarkVPNs(b *testing.B) {
	m := largeModel(b)
	m.vpns.path = b.TempDir() + "/vpns.yaml"
	m.openVPNs()
	corp := hostlist.VPN{Name: "corp", Subnets: []string{"192.0.2.0/24"}}
	var hosts []vpn.HostEntry
	for _, h := range m.survey.Hosts[:200] {
		hosts = append(hosts, vpn.HostEntry{Names: h.Names(), VPN: "corp"})
	}
	if err := errors.Join(m.vpns.store.ChangeVPN(hostlist.VPNChange{New: &corp}), m.vpns.store.SetAllHostVPNs(hosts)); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		m.move(1)
		m.render()
	}
}
