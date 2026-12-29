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
	if s := screen(m); !strings.Contains(s, "Hosts (7)") || !strings.Contains(s, "7 of 7") || !strings.Contains(s, "Tunnels (7)") {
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
