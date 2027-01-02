package tui

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/panes"
)

const gateHosts = `Host web01
  HostName 192.0.2.7
  ProxyJump gate
Host web02
  HostName 192.0.2.8
  ProxyJump gate
Host web03
  HostName 192.0.2.9
  ProxyJump gate
Host db01
  HostName 192.0.2.10
Host gate
  HostName 192.0.2.1
  ControlPath /tmp/none-%C
`

func in(m *model, p ...panes.Place) {
	m.panes, m.places.known = func() []panes.Place { return p }, false
}

// Without a program for it, nothing offers to connect beside ssc. With several, there is a
// choice, which starts with the one from the settings.
func TestChoosePlace(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", gateHosts)
	m.settings = filepath.Join(dir, "ssc.yaml")
	offered := func() bool {
		return slices.ContainsFunc(m.actions(), func(a action) bool { return a.name == "M" })
	}
	sees := func(want ...string) {
		t.Helper()
		s := screen(m)
		for _, text := range want {
			if !strings.Contains(s, text) {
				t.Errorf("%q is missing:\n%s", text, s)
			}
		}
	}
	two := []string{"db01", "gate"}
	if offered() {
		t.Error("M is offered without a program")
	}
	if typed(m, ","); strings.Contains(screen(m), "Side by side") {
		t.Error("there is nothing to choose in the settings")
	}
	typed(m, "esc")
	in(m, panes.Place{Kind: panes.Tmux})
	if m.askConnect(two, 0); !offered() || strings.Contains(screen(m), "Choose where") {
		t.Errorf("one program:\n%s", screen(m))
	}
	typed(m, "esc")

	in(m, panes.Place{Kind: panes.Tmux}, panes.Place{Kind: panes.Kitty})
	m.set("sessions_in", "kitty")
	m.askConnect(two, 0)
	sees("a new window of kitty")
	typed(m, "end", "enter")
	sees("Open the sessions in", "tmux", "▌ ◉ kitty")
	typed(m, "up", "enter")
	sees("Connect to 2 hosts?", "This opens tmux here")
	if typed(m, "esc"); m.menu != nil {
		t.Errorf("Esc has to close the question:\n%s", screen(m))
	}

	m.set("sessions_in", "zellij") // from another computer
	m.askConnect(two, 0)
	sees("This opens tmux here", "settings is not available here")
	typed(m, "esc", ",")
	sees("Side by side", "Zellij (not available here)")
}

func TestAskConnect(t *testing.T) {
	m, _ := realConfig(t, "Include @DIR@/config.d/*\n", gateHosts)
	typed(m, "M")
	if m.menu != nil || !strings.Contains(m.status, "install tmux") {
		t.Errorf("without a place, status %q", m.status)
	}
	in(m, panes.Place{Kind: panes.Tmux, Inside: true})
	sees := func(what string, want []string, never ...string) {
		t.Helper()
		s := screen(m)
		for _, text := range want {
			if !strings.Contains(s, text) {
				t.Errorf("%s: %q is missing:\n%s", what, text, s)
			}
		}
		for _, text := range never {
			if strings.Contains(s, text) {
				t.Errorf("%s: %q is there:\n%s", what, text, s)
			}
		}
	}
	// Nobody types a code into three sessions: the jump host comes first.
	typed(m, "s", "web", "enter", "a", "enter")
	sees("menu", []string{"3 hosts selected", "connect in a window beside ssc (3)"})
	typed(m, "M")
	sees("not connected", []string{"A jump host is not connected yet", "Connect gate and go on", "Not connected to gate", "web01, web02, web03"}, "  Connect\n", "type on all hosts at once")
	typed(m, "esc", "esc")

	m.open.bastions = map[string]bool{}
	for _, b := range m.survey.Bastions {
		m.open.bastions[b.Dest] = true
	}
	typed(m, "M")
	sees("connected", []string{"Connect to 3 hosts?", "▌ Cancel", "Connect and type on all hosts at once", "a new tab in tmux", "synchronize-panes"}, "Not on these hosts")
	typed(m, "esc")
	// Windows Terminal leaves that to the user.
	in(m, panes.Place{Kind: panes.WindowsTerminal, Inside: true})
	typed(m, "M")
	sees("Windows Terminal", []string{"Connect to 3 hosts?", "command palette"}, "Connect and type")
	typed(m, "esc")

	in(m, panes.Place{Kind: panes.Kitty})
	m.askConnect([]string{"web01", "web02"}, 1)
	sees("kitty", []string{"a new window of kitty", "one more field", "1 selected host is hidden"})
	in(m, panes.Place{Kind: panes.Zellij})
	m.askConnect([]string{"web01", "web02"}, 0)
	sees("a Zellij of its own", []string{"This opens Zellij here", "Ctrl+T, then S"}, "Connect and type")
	m.survey.Settings[0].Err = errors.New("broken")
	m.askConnect([]string{m.survey.Hosts[0].Name}, 0)
	sees("unusable", []string{"These hosts cannot be connected", "broken"})
	m.survey.Settings[0].Err = nil

	m.width, m.height = 40, 8 // room for two
	m.askConnect([]string{"web01", "web02", "web03"}, 0)
	m.width, m.height = 140, 34
	sees("too small", []string{"Too many hosts for this window", "There is room for 2 hosts"}, "Connect and type")
}

// A single host needs no question, and an error of the program reaches the user.
func TestOpenPanes(t *testing.T) {
	m, _ := realConfig(t, "Include @DIR@/config.d/*\n", gateHosts)
	addNetworks(t, m)
	in(m, panes.Place{Kind: panes.Tmux, Inside: true}) // without a program
	if cmd := m.command("M"); m.menu != nil || cmd == nil {
		t.Fatalf("one host, status %q", m.status)
	} else if m.Update(cmd()); !m.statusBad || m.status == "" {
		t.Errorf("status %q", m.status)
	}
	m.Update(panesMsg{said: "web01: opened in tmux"})
	if !strings.Contains(m.status, "opened in tmux") {
		t.Errorf("status %q", m.status)
	}
	// A missing network is worth a question, also for one host.
	if err := m.networks.store.SetHostNetwork([]string{"db01"}, "corp"); err != nil {
		t.Fatal(err)
	}
	settle(m, m.checkNetworks(false))
	m.askConnect([]string{"db01"}, 0)
	if s := screen(m); !strings.Contains(s, "Connect to 1 host?") || !strings.Contains(s, "db01: corp") {
		t.Errorf("Network:\n%s", s)
	}
	if cmd := m.openedPanes(panesMsg{show: exec.Command("tmux"), done: func() {}}); cmd == nil {
		t.Error("the sessions have to be shown")
	}
}
