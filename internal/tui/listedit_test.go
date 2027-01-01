package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/config"
)

func TestEditList(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	list := filepath.Join(dir, "hosts.yaml")
	read := func() string { data, _ := os.ReadFile(list); return string(data) }

	// A list that does not exist yet.
	addList(t, m, list)
	if !strings.Contains(m.status, "There is no file "+list+" yet. n adds the first entry") || m.tab != tabList {
		t.Fatalf("status %q", m.status)
	}
	if s := screen(m); !strings.Contains(s, "This list does not exist yet") {
		t.Errorf("no hint:\n%s", s)
	}
	typed(m, "n", "down", "enter", "gate", "tab", "gate.example.com", "tab", "2222", "tab", "*.example.com", "ctrl+s")
	if s := screen(m); !strings.Contains(s, "1 change, w saves it") || !strings.Contains(s, "+ gate: gate.example.com:2222 ") || !strings.Contains(s, "Save (1)") {
		t.Fatalf("the draft is missing:\n%s", s)
	}
	typed(m, "n", "enter", "db01.example.com", "tab", "tab", "tab", "gate", "ctrl+s")
	typed(m, "n", "enter", "db02.example.com", "ctrl+s")
	if len(m.edited().edits) != 3 || m.rowCount() != 3 || read() != "" {
		t.Fatalf("%d edits, %d rows, file %q, status %q", len(m.edited().edits), m.rowCount(), read(), m.status)
	}

	// Nothing gets lost by accident.
	if typed(m, "q"); m.menu == nil || !strings.Contains(m.menu.title, "not saved in: hosts") {
		t.Fatal("quitting must ask")
	}
	typed(m, "enter", "home", "D")
	if !strings.Contains(m.status, "db01.example.com still goes through gate") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "end", "D", "u", "down", "enter") // deletes db02 and brings it back
	if m.rowCount() != 3 {
		t.Errorf("%d rows after undo", m.rowCount())
	}

	typed(m, "w", "down", "enter")
	want := "version: 1\njump_hosts:\n  - name: gate\n    address: gate.example.com\n    port: 2222\n    domains: [example.com]\nhosts:\n  - name: db01.example.com\n    jump: gate\n  - name: db02.example.com\n"
	if read() != want || len(m.unsaved()) != 0 {
		t.Fatalf("status %q, list:\n%s", m.status, read())
	}
	if m.menu == nil || !strings.Contains(m.menu.title, "Use the new version") {
		t.Fatal("the new state must be shown before it is used")
	}
	typed(m, "down", "enter")

	// A new name of the jump host, while somebody else changes another host.
	typed(m, "home", "e")
	if m.form == nil {
		t.Fatalf("no form, status %q", m.status)
	}
	typed(m, "backspace", "backspace", "backspace", "backspace", "bastion", "ctrl+s")
	if err := os.WriteFile(list, []byte(want+"  - name: db03.example.com # theirs\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "w", "down", "enter", "esc")
	if got := read(); !strings.Contains(got, "name: bastion") || !strings.Contains(got, "jump: bastion") || !strings.Contains(got, "db03.example.com # theirs") {
		t.Errorf("status %q, list:\n%s", m.status, got)
	}

	// Both change the same host: theirs stays, the draft waits.
	toLists(m)
	typed(m, "r")
	atList(m, "hosts")
	typed(m, "e", "end", "e", "tab", "192.0.2.9", "ctrl+s")
	if err := os.WriteFile(list, []byte(strings.Replace(read(), "db03.example.com", "db03.example.com\n    port: 7", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "w", "down", "enter")
	if !strings.Contains(m.status, "Somebody else has changed db03.example.com") || len(m.edited().edits) != 1 || strings.Contains(read(), "192.0.2.9") {
		t.Errorf("status %q, list:\n%s", m.status, read())
	}
	toLists(m)
	typed(m, "r")
	atList(m, "hosts")
	typed(m, "e", "w")
	if !strings.Contains(m.status, "u drops your changes") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "u", "down", "down", "enter")
	if len(m.unsaved()) != 0 {
		t.Error("the draft must be gone")
	}
}

// The messages have a title only if there is something to see, but 0 always opens it.
func TestMessagesHideWithoutAny(t *testing.T) {
	m := start(t, 130, 30)
	if !strings.Contains(screen(m), "0 Messages ✗") {
		t.Fatalf("messages need a title:\n%s", screen(m))
	}
	m.survey.Problems = nil
	if strings.Contains(screen(m), "0 Messages") {
		t.Errorf("nothing to see:\n%s", screen(m))
	}
	if press(m, "0"); m.tab != tabMessages || !strings.Contains(screen(m), "0 Messages (0)") {
		t.Errorf("0 does not open it:\n%s", screen(m))
	}
}

func TestDetailWidth(t *testing.T) {
	for width, want := range map[int]int{110: 46, 130: 46, 146: 46, 150: 50, 200: 70, 300: 105} {
		m := start(t, width, 30)
		if got := m.detailWidth(); got != want {
			t.Errorf("window %d: details %d, want %d", width, got, want)
		}
		for _, view := range []string{"1", "2", "3", "4", "5", "S", "0", "I", "X"} {
			press(m, view)
			for l := range strings.SplitSeq(screen(m), "\n") {
				if ansi.StringWidth(l) > width {
					t.Fatalf("window %d, view %s: %q is too wide", width, view, l)
				}
			}
		}
	}
}

func TestRareViews(t *testing.T) {
	m := start(t, 130, 30)
	title := func(name string) bool {
		return strings.Contains(strings.Join(strings.Split(screen(m), "\n")[:3], ""), name)
	}
	if title("Import") || title("Shared lists") {
		t.Errorf("rare views need no permanent title:\n%s", screen(m))
	}
	press(m, "2", "I")
	if m.tab != tabImport || !title("I Import") {
		t.Errorf("view %d:\n%s", m.tab, screen(m))
	}
	if press(m, "esc"); m.tab != tabBastions || title("Import") {
		t.Errorf("Esc must lead back, view %d", m.tab)
	}
}

func TestVimMoves(t *testing.T) {
	m := start(t, 130, 13) // fewer rows than hosts
	last := m.rowCount() - 1
	half := max(1, m.rowsHeight()/2)
	for _, step := range []struct {
		keys string
		want int
	}{
		{"j", 1},
		{"k", 0},
		{"G", last},
		{"g g", 0},
		{"ctrl+d", min(last, half)},
		{"ctrl+u", 0},
		{"ctrl+f", min(last, m.rowsHeight())},
		{"ctrl+b", 0},
		{"ctrl+n", 1},
		{"ctrl+p", 0},
	} {
		if press(m, strings.Fields(step.keys)...); m.cursor[tabHosts] != step.want || m.menu != nil {
			t.Errorf("%s leads to row %d, want %d", step.keys, m.cursor[tabHosts], step.want)
		}
	}
	press(m, "G", "g")
	if m.cursor[tabHosts] != last || m.menu != nil {
		t.Error("a single g must do nothing")
	}
	if press(m, "k", "g"); m.cursor[tabHosts] != last-1 {
		t.Error("another key must come between, so this g is a first one again")
	}
	press(m, "s", "g", "g", "j", "ctrl+n")
	if m.query != "ggj" {
		t.Errorf("letters are text in the search, got %q", m.query)
	}
	press(m, "esc", "m")
	if press(m, "G"); m.menu.cursor == 0 {
		t.Error("G must lead to the end of a menu")
	}
	if press(m, "g"); m.menu == nil || m.menu.cursor == 0 {
		t.Error("a single g must do nothing")
	}
	if press(m, "g"); m.menu == nil || m.menu.cursor > 1 {
		t.Error("gg must lead to the first entry of a menu")
	}
	press(m, "G")
	if press(m, "ctrl+b", "ctrl+b", "ctrl+b", "ctrl+b"); m.menu.cursor > 1 {
		t.Errorf("entry %d, want the first one", m.menu.cursor)
	}
}

// Others need the full name of a host whose address is a number, however it is written first.
func TestSharedNameOfAddress(t *testing.T) {
	for _, c := range []struct {
		names         []string
		name, address string
	}{
		{[]string{"web", "web01.example.com"}, "web01.example.com", "192.0.2.7"},
		{[]string{"web01.example.com", "web"}, "web01.example.com", "192.0.2.7"},
		{[]string{"example.com", "web01.example.com"}, "web01.example.com", "192.0.2.7"},
		{[]string{"web", "www"}, "web", "192.0.2.7"},
		{[]string{"192.0.2.7"}, "192.0.2.7", ""},
	} {
		m := start(t, 130, 30)
		m.survey.Hosts[0].Name, m.survey.Hosts[0].Aliases = c.names[0], c.names[1:]
		m.survey.Settings[0].HostName = "192.0.2.7"
		got, err := m.shared(0)
		if err != nil || got.Name != c.name || got.Address != c.address {
			t.Errorf("%v: name %q, address %q, error %v, want %q and %q", c.names, got.Name, got.Address, err, c.name, c.address)
		}
	}
}

// A list can lose its content while it is open, for example if its source changes in the
// settings. Nothing can be edited then, and ssc says why.
func TestEditUnknownList(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.lists.dir = filepath.Join(dir, "lists")
	m.own.Lists = []config.List{{Name: "infra", SSH: "gate", Path: "/srv/infra.yaml"}}
	m.openLists()
	m.editList(0)
	const why = "The list has not been fetched yet, 7 shows why."
	if s := screen(m); !strings.Contains(s, why) {
		t.Errorf("no reason:\n%s", s)
	}
	if typed(m, "n"); m.status != why || m.menu != nil || m.form != nil {
		t.Errorf("status %q", m.status)
	}
}
