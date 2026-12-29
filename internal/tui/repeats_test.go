package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/edit"
)

// TestTunnelsAreNoHostsTwice has every kind of entry with a tunnel. Only those whose host is
// there anyway may be missing in the host view.
func TestTunnelsAreNoHostsTwice(t *testing.T) {
	m, dir := realConfig(t, `Include "@DIR@/config.d/*"
Host gate mail mail.example.com
Host mail
  HostName mail.example.com
Host inner
  HostName 10.0.0.5
  ProxyJump gate
Host own
  HostName mail.example.com
  LocalForward 8081 localhost:81
Host other-user
  HostName mail.example.com
  User backup
  LocalForward 8082 localhost:82
Host both
  HostName both.example.com
  LocalForward 8083 localhost:83
`, "")
	if err := os.MkdirAll(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.d", edit.TunnelFile), []byte(`Host mail-proxy
  HostName mail.example.com
  User tunnel
  DynamicForward 1080
Host lonely-web
  HostName lonely.example.com
  LocalForward 8084 localhost:84
Host elsewhere-web
  HostName 10.0.0.5
  LocalForward 8085 localhost:85
Host inner-web
  HostName 10.0.0.5
  ProxyJump gate
  LocalForward 8086 localhost:86
`), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "r")
	names := func(rows []int) []string {
		var out []string
		for _, i := range rows {
			out = append(out, m.survey.Hosts[i].Name)
		}
		slices.Sort(out)
		return out
	}
	want := []string{"both", "elsewhere-web", "gate", "inner", "lonely-web", "mail", "other-user"}
	if got := names(m.visible(tabHosts)); !slices.Equal(got, want) {
		t.Errorf("the host view has %q, want %q", got, want)
	}
	if got := names(m.tunnels()); len(got) != 7 || !slices.Contains(got, "mail-proxy") || !slices.Contains(got, "own") {
		t.Errorf("the tunnel view has %q", got)
	}
	if s := screen(m); !strings.Contains(s, "Hosts (7)") || !strings.Contains(s, "7 of 7") || !strings.Contains(s, "Tunnels (0/7)") {
		t.Errorf("wrong numbers:\n%s", s)
	}
	if m.setQuery("mail-proxy"); m.rowCount() != 0 {
		t.Error("the search of the host view finds a tunnel")
	}
	m.tab = tabTunnels
	if m.rowCount() != 1 {
		t.Error("the search of the tunnel view does not find it")
	}
}

// TestNoSocketsOnWindows leaves the view out where it could only repeat the others.
func TestNoSocketsOnWindows(t *testing.T) {
	m := start(t, 130, 30)
	m.control.Children = true
	if press(m, "2", "S"); m.tab != tabBastions || !strings.Contains(m.status, "Windows has no sockets") {
		t.Errorf("view %d, status %q", m.tab, m.status)
	}
	for _, a := range m.actions() {
		if a.name == "S" {
			t.Error("the key does nothing there")
		}
	}
}

// TestDisconnectAsks must not end the sessions of others by one key.
func TestDisconnectAsks(t *testing.T) {
	m := start(t, 130, 30)
	press(m, "2")
	b := m.survey.Bastions[0]
	m.Update(openMsg{turn: 99, bastions: map[string]bool{b.Dest: true}})
	if cmd := press(m, "enter"); cmd != nil || m.menu == nil || !m.menu.items[0].cancel {
		t.Fatal("there must be a question first")
	}
	if s := screen(m); !strings.Contains(s, "Really disconnect "+b.Name) || !strings.Contains(s, "All sessions, copies and tunnels") || !strings.Contains(s, "These hosts are reached through it") {
		t.Errorf("screen:\n%s", s)
	}
	if press(m, "enter"); m.menu != nil || !m.open.bastions[b.Dest] {
		t.Error("Enter once too often must change nothing")
	}
}

// TestHostKeysMenu compares the selected host first. Without one, there is only the list.
func TestHostKeysMenu(t *testing.T) {
	m := start(t, 130, 30)
	for _, view := range []string{"1", "2", "3"} { // it is a view everywhere, and in the menu of a host
		press(m, view)
		list := m.actions()
		i := slices.IndexFunc(list, func(a action) bool { return a.name == "H" })
		if a := list[i]; a.text != "view: Host keys" || !a.every || a.row != (view != "3") {
			t.Errorf("view %s: %+v", view, a)
		}
	}
	press(m, "1")
	if press(m, "H"); m.menu == nil || !strings.Contains(m.menu.items[0].label, "Compare the host key of "+current(m)) {
		t.Fatalf("menu %+v", m.menu)
	}
	if text := screen(m); !strings.Contains(text, " Space   Compare") || !strings.Contains(text, " H       All host keys") {
		t.Errorf("no keys in the menu:\n%s", text)
	}
	if press(m, "H"); m.menu != nil || m.tab != tabKeys {
		t.Errorf("HH shows view %d, menu %+v", m.tab, m.menu)
	}
	if press(m, "1", "H", "down", " "); m.menu != nil || !strings.HasPrefix(m.status, "Asking "+current(m)) {
		t.Errorf("Space does not compare: %q, menu %+v", m.status, m.menu)
	}
	if press(m, "3", "H"); m.menu != nil || m.tab != tabKeys {
		t.Errorf("view %d, menu %+v", m.tab, m.menu)
	}
}
