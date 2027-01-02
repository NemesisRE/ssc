package tui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Each host has a file where ssh would have the socket of an open connection, see keep.
const wayHosts = `Host web01
  ProxyJump gate
Host web02
  ProxyJump outer,gate
Host db01
  HostName 192.0.2.10
Host lost
  ProxyJump unknown:2222
Host gate
  ProxyJump outer
Host *
  ControlPath @DIR@/cm-%n
`

func keep(t *testing.T, names ...string) *model {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("ssh has no sockets there")
	}
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "")
	if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.d", "10-work.conf"), []byte(strings.ReplaceAll(wayHosts, "@DIR@", dir)), 0o600); err != nil {
		t.Fatal(err)
	}
	settle(m, m.load(false))
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, "cm-"+n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func dests(list []sshconfig.Bastion) string {
	var out []string
	for _, b := range list {
		out = append(out, b.Dest)
	}
	return strings.Join(out, " ")
}

func TestOpenWay(t *testing.T) {
	m := keep(t, "web01", "gate", "outer")
	for _, c := range []struct {
		host    string
		through bool
		want    string
	}{
		{"web01", false, "web01 gate outer"},
		{"web01", true, "gate outer"},
		{"web02", false, "gate outer"},
		{"gate", false, "gate outer"},
		{"db01", false, ""},
		{"lost", false, ""},
	} {
		i := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return h.Name == c.host })
		if got := dests(m.openWay(i, c.through)); got != c.want {
			t.Errorf("%s: %q instead of %q", c.host, got, c.want)
		}
	}
}

func TestFirstSilent(t *testing.T) {
	b := func(names ...string) (out []sshconfig.Bastion) {
		for _, n := range names {
			out = append(out, sshconfig.Bastion{Dest: n})
		}
		return out
	}
	ways := [][]sshconfig.Bastion{b("web01", "gate", "outer"), b("gate", "outer"), nil}
	for _, c := range []struct{ silent, want string }{
		{"", ""},
		{"outer", ""}, // gate answers, so nothing needs a new way through outer
		{"gate", "gate"},
		{"gate outer", "gate outer"},
		{"web01 outer", "web01"},
	} {
		silent := map[string]bool{}
		for n := range strings.FieldsSeq(c.silent) {
			silent[n] = true
		}
		if got := dests(firstSilent(ways, silent)); got != c.want {
			t.Errorf("without an answer of %q: %q instead of %q", c.silent, got, c.want)
		}
	}
}

func TestAskFirst(t *testing.T) {
	m := keep(t, "gate")
	m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
	went := 0
	then := func() tea.Cmd { went++; return func() tea.Msg { return nil } }
	gate, _ := m.bastion("gate")
	silent := []sshconfig.Bastion{gate}
	ask := func() *asking {
		t.Helper()
		m.ifAnswered([]string{"web01"}, false, then)
		if m.asking == nil {
			t.Fatal("ssc does not ask")
		}
		return m.asking
	}

	if m.ifAnswered([]string{"db01"}, false, then); went != 1 || m.asking != nil {
		t.Error("without an open connection, there is nothing to ask")
	}
	// The file is no socket, so ssh ends at once. That is not a dead connection.
	if settle(m, m.ifAnswered([]string{"web01"}, false, then)); went != 2 || m.menu != nil {
		t.Errorf("went on %d times:\n%s", went, screen(m))
	}

	a := ask()
	m.Update(stillAskingMsg{a})
	if s := screen(m); !strings.Contains(s, "Waiting for an answer of gate") || !strings.Contains(s, "Esc  cancel") {
		t.Errorf("screen:\n%s", s)
	}
	press(m, "esc")
	m.Update(answeredMsg{asking: a})
	if went != 2 || m.status != "" || a.ctx.Err() == nil {
		t.Errorf("Esc has to stop it, status %q", m.status)
	}

	old := ask()
	a = ask()
	m.Update(stillAskingMsg{old})
	m.Update(answeredMsg{asking: old, silent: silent})
	if m.menu != nil || m.status != "" || m.asking != a {
		t.Error("only the last question counts")
	}
	press(m, "?")
	open := m.menu
	if m.Update(answeredMsg{asking: a, silent: silent}); m.menu != open {
		t.Error("what the user has opened meanwhile has to stay")
	}
	typed(m, "esc")

	m.Update(answeredMsg{asking: ask(), silent: silent})
	if s := screen(m); !strings.Contains(s, "The open connection to gate no longer answers") || !strings.Contains(s, "▌ Cancel") {
		t.Errorf("screen:\n%s", s)
	}
	press(m, "esc")
	if m.menu != nil || went != 2 {
		t.Error("Esc has to do nothing")
	}
	m.Update(answeredMsg{asking: ask(), silent: silent})
	if press(m, "down", "down", "enter"); went != 3 {
		t.Error("the user wanted to go on anyway")
	}

	// The login to the jump host comes before what the user wanted.
	m.open.bastions = map[string]bool{"gate": true}
	m.Update(droppedMsg{silent: silent, then: then})
	if m.open.bastions["gate"] || m.why == nil || went != 3 {
		t.Error("there has to be a login first")
	}
	if m.Update(sessionMsg{}); went != 4 {
		t.Error("ssc has to go on after the login")
	}
	m.Update(droppedMsg{silent: []sshconfig.Bastion{{Name: "db01", Dest: "db01"}}, then: then})
	if went != 5 {
		t.Error("ssh itself logs in to a host")
	}
	m.Update(droppedMsg{err: errors.New("it stays")})
	if went != 5 || m.status != "it stays" {
		t.Errorf("status %q", m.status)
	}
}

// Esc leads back to the choice of a snippet, although the question comes later.
func TestAskFirstLeadsBack(t *testing.T) {
	m := keep(t, "gate")
	addSnippets(t, m)
	m.askSnippet([]string{"web01"}, 0)
	from := m.menu
	press(m, "enter")
	if m.asking == nil || m.menu != nil {
		t.Fatal("ssc does not ask")
	}
	gate, _ := m.bastion("gate")
	m.Update(answeredMsg{asking: m.asking, silent: []sshconfig.Bastion{gate}})
	if m.menu == nil || m.menu.back != from {
		t.Errorf("screen:\n%s", screen(m))
	}
}

// Whoever starts something on hosts has to see which network they lack.
func TestNamesMissingNetwork(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addSnippets(t, m)
	addNetworks(t, m)
	if err := m.networks.store.SetHostNetwork([]string{"gate"}, "corp"); err != nil {
		t.Fatal(err)
	}
	m.Update(networksCheckedMsg{results: map[string]network.Result{"corp": {State: network.Down}}})
	rows := m.snippetRows()
	for name, ask := range map[string]func(){
		"snippet": func() { m.askRun(rows[0], []string{"gate"}, 0) },
		"files":   func() { m.askFiles([]string{"gate"}, 0) },
	} {
		ask()
		if s := screen(m); m.menu == nil || !strings.Contains(s, "Without the network they need") || !strings.Contains(s, "gate: corp") {
			t.Errorf("%s:\n%s", name, s)
		}
		m.menu = nil
	}
}
