package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/tags"
)

// tagged gives tags to hosts and patterns, by their names in the file for tags.
func tagged(t *testing.T, m *model, list map[string]string) {
	t.Helper()
	store, err := tags.Open(filepath.Join(t.TempDir(), "tags.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, tag := range list {
		if err := store.Set([]string{name}, []string{tag}); err != nil {
			t.Fatal(err)
		}
	}
	m.tags = store
}

func never(t *testing.T, m *model, unwanted ...string) {
	t.Helper()
	s := screen(m)
	for _, text := range unwanted {
		if strings.Contains(s, text) {
			t.Errorf("%q is there:\n%s", text, s)
		}
	}
}

// targets are the hosts that the question would use.
func targets(t *testing.T, m *model) string {
	t.Helper()
	for i, it := range m.menu.items {
		if it.heading && len(it.pieces) == 1 && it.pieces[0].Text == "Hosts" {
			return strings.TrimSpace(m.menu.items[i+1].pieces[0].Text)
		}
	}
	return ""
}

func TestProductionInSnippets(t *testing.T) {
	m, _ := realConfig(t, "Include @DIR@/config.d/*\nHost db*\n  User me\n",
		"Host web01\n  HostName 192.0.2.7\nHost web02\n  HostName 192.0.2.8\nHost db01\n  HostName 192.0.2.9\n")
	tagged(t, m, map[string]string{"web02": "env:PROD", "Host db*": "ENV::prod"})
	r := snippetRow{Name: "reboot", Command: "reboot"}
	all := []string{"db01", "web01", "web02"}

	before := &menu{title: "Snippets"}
	before.items = []menuItem{{label: "reboot", run: nil}}
	before.items[0].run = func() (none tea.Cmd) { m.askRun(r, all, 0); return none }
	m.openMenu(before)
	typed(m, "enter")
	sees(t, m, "Run reboot on web01?", "□ Include 2 production systems", "Left out, because", "ENV::prod:", "db01", "env:PROD:")
	if got := targets(t, m); got != "web01" {
		t.Errorf("it would run on %q", got)
	}
	typed(m, "down", "down", " ")
	sees(t, m, "Run reboot on 3 hosts?", "■ Include 2 production systems", "Production systems")
	never(t, m, "Left out, because")
	if got := targets(t, m); got != "db01, web01, web02" {
		t.Errorf("it would run on %q", got)
	}
	if it := m.menu.items[m.menu.cursor]; !it.toggle {
		t.Errorf("the cursor is at %q", it.label)
	}
	typed(m, " ")
	sees(t, m, "Run reboot on web01?")
	if typed(m, "esc"); m.menu != before {
		t.Errorf("Esc has to go back one step, not through each change:\n%s", screen(m))
	}

	// Nothing runs before the yes, if there are no others.
	m.askRun(r, []string{"db01", "web02"}, 0)
	sees(t, m, "Run reboot on production systems?", "□ Include 2")
	never(t, m, "  Run\n")
	typed(m, "down", "enter")
	sees(t, m, "Run reboot on 2 hosts?")

	// A single host was chosen on purpose.
	m.askRun(r, []string{"db01"}, 0)
	sees(t, m, "Run reboot on db01?", "Production systems")
	never(t, m, "Include 1")

	m.own.ProductionTags = []string{"critical"}
	m.askRun(r, all, 0)
	sees(t, m, "Run reboot on 3 hosts?")
	never(t, m, "roduction system")
}

func TestProductionSideBySide(t *testing.T) {
	m, _ := realConfig(t, "Include @DIR@/config.d/*\n", gateHosts)
	tagged(t, m, map[string]string{"db01": "ENV::prod"})
	in(m, panes.Place{Kind: panes.Tmux}, panes.Place{Kind: panes.Kitty})
	m.askConnect([]string{"db01", "gate"}, 0)
	sees(t, m, "Connect to 1 host?", "□ Include 1 production system", "Left out, because")
	never(t, m, "type on all hosts at once")
	typed(m, "end", " ")
	sees(t, m, "Connect to 2 hosts?", "■ Include 1 production system", "type on all hosts at once")
	// Another program changes nothing about the hosts.
	typed(m, "up", "enter", "down", "enter")
	sees(t, m, "a new window of kitty", "Connect to 2 hosts?", "■ Include 1 production system")

	tagged(t, m, map[string]string{"db01": "ENV::prod", "gate": "ENV::prod"})
	m.askConnect([]string{"db01", "gate"}, 0)
	sees(t, m, "Connect to production systems?", "□ Include 2")
	never(t, m, "  Connect\n", "Choose where")
}

func TestProductionInCopies(t *testing.T) {
	m, dir := filesLab(t)
	tagged(t, m, map[string]string{"web02": "ENV::prod"})
	open(t, m, dir, "web")
	typed(m, "a", "z")
	sees(t, m, "Copy to 2 hosts?", "□ Include 1 production system", "ENV::prod:")
	if got := targets(t, m); got != "web01" {
		t.Errorf("it would copy to %q", got)
	}
	typed(m, "down", "down", "enter") // the trial run leaves it out, too
	sees(t, m, "This would be copied")
	never(t, m, "web01, web02")
	typed(m, "esc", "down", " ")
	sees(t, m, "■ Include 1 production system")
	if got := targets(t, m); got != "web01, web02" {
		t.Errorf("it would copy to %q", got)
	}
	typed(m, " ", "home", "down", "enter")
	sees(t, m, "Copying: 1 ok, 0 not")

	// A download changes nothing on the hosts.
	typed(m, "esc", "tab", "end", "z")
	sees(t, m, "Copy from 2 hosts?")
	never(t, m, "roduction system")
}
