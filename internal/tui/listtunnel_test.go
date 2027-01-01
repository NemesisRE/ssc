package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/config"
)

// tunnelList is a config that uses a list with the text tunnelText.
func tunnelList(t *testing.T, work string) (m *model, dir, list string) {
	t.Helper()
	m, dir = realConfig(t, "Include @DIR@/config.d/*\n", work)
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	list = filepath.Join(dir, "hosts.yaml")
	if err := os.WriteFile(list, []byte(tunnelText), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, list)
	toLists(m)
	typed(m, "down", "down", "enter")
	return m, dir, list
}

const tunnelText = `version: 1
jump_hosts:
  - {name: gate, address: gate.example.com, domains: [example.com, "root@example.net:2222"]}
tunnels:
  - name: grafana
    host: mon01.example.net
    local_port: 3000
    target: localhost:3000
`

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTunnelOfList(t *testing.T) {
	m, dir, list := tunnelList(t, "Host web01\n  HostName web01.example.com\nHost *\n  ControlMaster auto\n")
	if s := screen(m); !strings.Contains(s, "only after you have started them") || !strings.Contains(s, "+ grafana: local port 3000 to localhost:3000 through mon01.example.net") || !strings.Contains(s, "root@*.example.net:2222") {
		t.Fatalf("no preview:\n%s", s)
	}
	typed(m, "down", "enter")
	leaveLists(m)
	typed(m, "3")
	at := m.tunnels()
	if len(at) != 1 {
		t.Fatalf("%d tunnels, status %q", len(at), m.status)
	}
	s := m.survey.Settings[at[0]]
	if s.HostName != "mon01.example.net" || s.User != "root" || s.Port != "2222" || s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}
	if len(m.survey.Problems) > 0 {
		t.Errorf("problems: %+v", m.survey.Problems)
	}
	if s := screen(m); !strings.Contains(s, "from the list hosts") || !strings.Contains(s, "ssh -N grafana") || m.open.tunnels["grafana"] {
		t.Errorf("tunnel view:\n%s", s)
	}

	// Another port only for this user.
	typed(m, "e", "enter", "99999")
	if m.form == nil || !strings.Contains(m.form.err, "from 1 to 65535") {
		t.Fatal("a wrong port must be reported")
	}
	typed(m, "ctrl+u", "13000", "ctrl+s")
	early := filepath.Join(dir, "config.d", "00-ssc-shared-01-file-hosts.conf")
	if m.form != nil || !strings.Contains(content(t, early), "LocalForward localhost:13000 localhost:3000") || content(t, list) != tunnelText {
		t.Fatalf("status %q\n%s", m.status, content(t, early))
	}
	own, err := config.Load(m.settings)
	if err != nil || own.Lists[0].TunnelPorts["grafana"] != 13000 {
		t.Fatalf("settings %+v, %v\n%s", own, err, content(t, m.settings))
	}
	if m.lists.outdated {
		t.Error("the files must fit the settings")
	}
	typed(m, "e", "enter", "ctrl+u", "ctrl+s")
	if !strings.Contains(content(t, early), "LocalForward localhost:3000 ") || strings.Contains(content(t, m.settings), "tunnel_ports") {
		t.Errorf("not back to the port of the list:\n%s\n%s", content(t, early), content(t, m.settings))
	}

	// For everybody.
	typed(m, "e", "down", "enter", "tab", "tab", "ctrl+u", "3001", "ctrl+s", "down", "enter")
	if got := content(t, list); got != strings.Replace(tunnelText, "3000", "3001", 1) {
		t.Fatalf("status %q, list:\n%s", m.status, got)
	}
	typed(m, "down", "enter", "D", "down", "enter")
	if strings.Contains(content(t, list), "grafana") {
		t.Fatal("not deleted")
	}
	typed(m, "down", "enter")
	if _, err := os.Stat(early); err == nil || len(m.tunnels()) != 0 {
		t.Errorf("%d tunnels are left, %v", len(m.tunnels()), err)
	}
}

func TestEditTunnelsOfList(t *testing.T) {
	m, _, list := tunnelList(t, "Host db01\n  HostName db01.example.org\n  User me2\n")
	typed(m, "down", "enter", "e", "n", "down", "down", "enter", "db", "tab", "db99.example.org", "tab", "5432", "tab", "localhost:5432")
	if m.form == nil || !strings.Contains(m.form.err, "The list has no host db99.example.org, please add it first.") {
		t.Fatalf("form %+v", m.form)
	}
	// A host of the own config comes along, but not its user.
	typed(m, "up", "up", "ctrl+u", "db01", "ctrl+s")
	if row := m.listRow(m.visible(tabList)[m.cursor[tabList]]); row.name() != "db" || m.rowCount() != 4 {
		t.Fatalf("%d rows, status %q", m.rowCount(), m.status)
	}
	if s := screen(m); !strings.Contains(s, "Local port") || !strings.Contains(s, "5432") {
		t.Errorf("no details:\n%s", s)
	}
	typed(m, "w", "down", "enter")
	want := tunnelText + "  - name: db\n    host: db01.example.org\n    local_port: 5432\n    target: localhost:5432\nhosts:\n  - name: db01.example.org\n"
	if got := content(t, list); got != want {
		t.Fatalf("status %q, list:\n%s", m.status, got)
	}
}

func TestAddProxyToList(t *testing.T) {
	m, _, list := tunnelList(t, "Host db01\n  HostName db01.example.org\n")
	typed(m, "down", "enter", "e", "n", "down", "down", "down", "enter")
	typed(m, "proxy", "tab", "db01.example.org", "tab", "1080")
	if s := screen(m); !strings.Contains(s, "reach everything that the host can reach") || strings.Contains(s, "Service, seen") {
		t.Errorf("form for a proxy:\n%s", s)
	}
	typed(m, "ctrl+s")
	if s := screen(m); !strings.Contains(s, "SOCKS") {
		t.Errorf("no proxy:\n%s", s)
	}
	typed(m, "w", "down", "enter")
	if got := content(t, list); !strings.Contains(got, "  - name: proxy\n    host: db01.example.org\n    local_port: 1080\n    target: socks\n") {
		t.Fatalf("status %q, list:\n%s", m.status, got)
	}
}

func TestShareOwnProxy(t *testing.T) {
	m, _, list := tunnelList(t, "Host db01\n  HostName db01.example.org\n")
	typed(m, "down", "enter")
	leaveLists(m)
	m.selectHost("db01")
	typed(m, "T", "down", "down", "enter", "1080", "ctrl+s")
	typed(m, "3", "home", "L", "ctrl+s")
	if s := screen(m); !strings.Contains(s, "SOCKS proxy on local port 1080 through db01.example.org") {
		t.Fatalf("no question, status %q:\n%s", m.status, s)
	}
	typed(m, "down", "enter")
	if got := content(t, list); !strings.Contains(got, "    local_port: 1080\n    target: socks\n") {
		t.Fatalf("status %q, list:\n%s", m.status, got)
	}
}

func TestShareOwnTunnel(t *testing.T) {
	m, dir, list := tunnelList(t, "Host db01\n  HostName db01.example.org\n")
	typed(m, "down", "enter")
	leaveLists(m)
	m.selectHost("db01")
	typed(m, "T", "enter", "8080", "tab", "localhost:80", "ctrl+s")
	if own := content(t, filepath.Join(dir, "config.d", "00-ssc-tunnels.conf")); !strings.Contains(own, "Host db01-8080") {
		t.Fatalf("status %q", m.status)
	}
	typed(m, "3", "home", "L", "enter")
	if s := screen(m); !strings.Contains(s, "+ db01-8080: local port 8080 to localhost:80 through db01.example.org") || !strings.Contains(s, "+ db01.example.org") {
		t.Fatalf("no question, status %q:\n%s", m.status, s)
	}
	typed(m, "esc", "X")
	if s := screen(m); !strings.Contains(s, "your tunnel to db01.example.org") || strings.Contains(s, "mon01") || !strings.Contains(s, "2222  list hosts") {
		t.Fatalf("not in the export:\n%s", s)
	}
	typed(m, "down", "enter", " ", "down", " ", "enter")
	if s := screen(m); !strings.Contains(s, "+ db01-8080: ") || strings.Count(s, "+ db01.example.org") != 1 {
		t.Fatalf("no question:\n%s", s)
	}
	typed(m, "down", "enter")
	if got := content(t, list); !strings.Contains(got, "  - name: db01-8080\n    host: db01.example.org\n    local_port: 8080\n    target: localhost:80\n") {
		t.Fatalf("status %q, list:\n%s", m.status, got)
	}
}

func TestShareRemoteTunnel(t *testing.T) {
	m, _, _ := tunnelList(t, "Host back\n  HostName db01.example.org\n  RemoteForward 9000 localhost:80\n  SessionType none\n")
	typed(m, "down", "enter")
	leaveLists(m)
	typed(m, "3", "s", "back", "enter")
	if file, line := m.place(); filepath.Base(file) != "10-work.conf" || line != 1 {
		t.Errorf("E would open %s:%d", file, line)
	}
	if typed(m, "L"); m.form != nil || !strings.Contains(m.status, "A list can only have tunnels") {
		t.Errorf("a tunnel of this kind opens a port on the host, status %q\n%s", m.status, screen(m))
	}
}
