package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/tags"
)

const manyHosts = `Host web1
  HostName web1.example.com
  User root

# keep me
Host web2
  HostName web2.example.com
  User admin
  Port 2222

Host db1
  HostName db1.example.com

Host pair1 pair2
  HostName %h.example.com
`

func manyModel(t *testing.T) (*model, func() string) {
	t.Helper()
	m, dir := realConfig(t, "Include @DIR@/config.d/*\nHost *\n  User me\n", manyHosts)
	return m, func() string {
		data, err := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func TestEditMany(t *testing.T) {
	m, file := manyModel(t)
	if strings.Contains(screen(m), strings.TrimSpace(pickMark(false))) {
		t.Error("no boxes before the first selection")
	}
	typed(m, "s", "web", "enter", "a")
	if rows, hidden := m.markedHosts(); len(rows) != 2 || hidden != 0 || !strings.Contains(screen(m), "2 selected") {
		t.Fatalf("%d and %d selected\n%s", len(rows), hidden, screen(m))
	}
	typed(m, "e")
	s := screen(m)
	for _, want := range []string{"Edit 2 hosts", "different", "unchanged (direct)", "unchanged ▾"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing:\n%s", want, s)
		}
	}
	typed(m, "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "nothing to change") {
		t.Fatalf("nothing is filled in, status %q", m.status)
	}
	// User and Port differ between web1 and web2, so they must be locked.
	typed(m, "tab", "x", "backspace")
	if m.form.fields[1].value() != "" || m.form.fields[1].removed || !m.form.fields[1].locked {
		t.Fatalf("differing User field must stay locked: %+v", m.form.fields[1])
	}
	typed(m, "tab", "9", "backspace")
	if m.form.fields[2].value() != "" || m.form.fields[2].removed || !m.form.fields[2].locked {
		t.Fatalf("differing Port field must stay locked: %+v", m.form.fields[2])
	}
	// Set the key file and turn on compression (both equal on web1 and web2).
	typed(m, "tab", "~/.ssh/work")
	option(t, m, "Compression")
	typed(m, "right", "right", "esc")
	settle(m, m.replan())
	if fs := screen(m); !strings.Contains(fs, "1 option changed ▾") || !strings.Contains(fs, "⋮  4 │  IdentityFile ~/.ssh/work") || !strings.Contains(fs, "⋮  5 │  Compression yes") {
		t.Fatalf("expected live diff in manyForm:\n%s", fs)
	}
	typed(m, "ctrl+s")
	if cs := screen(m); m.menu == nil || !strings.Contains(cs, "Change 2 hosts?") || !strings.Contains(cs, "+4 -0") || !strings.Contains(cs, "⋮ 13 │  Compression yes") {
		t.Fatalf("expected diff with +4 -0 in confirm dialog, form error %v\n%s", m.form, cs)
	}
	typed(m, "esc")
	if m.form == nil || m.form.fields[3].value() != "~/.ssh/work" {
		t.Fatal("Esc has to lead back to the form")
	}
	typed(m, "ctrl+s", "down", "enter")
	want := strings.NewReplacer(
		"  User root\n", "  User root\n  IdentityFile ~/.ssh/work\n  Compression yes\n",
		"  User admin\n  Port 2222\n", "  User admin\n  Port 2222\n  IdentityFile ~/.ssh/work\n  Compression yes\n",
	).Replace(manyHosts)
	if got := file(); got != want {
		t.Errorf("status %q, got\n%s", m.status, got)
	}
	if !strings.Contains(m.status, "2 hosts saved") || !strings.Contains(m.status, "backup") {
		t.Errorf("status %q", m.status)
	}

	// One step at a time: the search first, then the selection.
	typed(m, "esc")
	if m.query != "" || len(m.marked()) != 2 {
		t.Errorf("query %q, %d selected", m.query, len(m.marked()))
	}
	if typed(m, "esc"); len(m.marked()) != 0 {
		t.Error("still selected")
	}
}

func TestEditManyExtraFieldsAndLock(t *testing.T) {
	m, file := manyModel(t)
	addNetworks(t, m)
	focus := func(label string) {
		t.Helper()
		for i, f := range m.form.fields {
			if f.label == label {
				m.form.cursor = i
				return
			}
		}
		t.Fatalf("field %q not found", label)
	}

	// Select web1 and web2: Further options, Tags, and network all match initially (empty).
	typed(m, "s", "web", "enter", "a", "e")
	focus("Further options")
	typed(m, "ConnectTimeout 10", "esc")
	focus("Tags")
	typed(m, "ENV::prod, SVC:web")
	focus("Network")
	typed(m, " ", "down", "down", "enter") // unchanged -> not set -> corp
	settle(m, m.replan())
	if m.form.err != "" {
		t.Fatalf("unexpected form error: %s", m.form.err)
	}
	typed(m, "ctrl+s")
	if m.menu == nil || !strings.Contains(screen(m), "Tags: ENV::prod, SVC:web") || !strings.Contains(screen(m), "Network: corp") {
		t.Fatalf("expected Tags and network summary in confirm dialog:\n%s", screen(m))
	}
	typed(m, "down", "enter")
	if got := file(); strings.Count(got, "ConnectTimeout 10") != 2 {
		t.Fatalf("expected ConnectTimeout 10 on both hosts:\n%s", got)
	}
	if got := strings.Join(m.tags.Get([]string{"web1"}), ","); got != "ENV::prod,SVC:web" {
		t.Fatalf("expected web1 tags, got %q", got)
	}
	if got := m.networks.store.HostNetwork([]string{"web2"}); got != "corp" {
		t.Fatalf("expected web2 network corp, got %q", got)
	}

	// Editing only Tags and network (no SSH changes) works and is undoable with Ctrl+Z.
	typed(m, "e")
	focus("Tags")
	typed(m, "backspace") // remove tags from both
	focus("Network")
	typed(m, " ", "down", "enter") // unchanged -> not set (remove network)
	settle(m, m.replan())
	if m.form.err != "" {
		t.Fatalf("unexpected form error for Tags/network only: %s", m.form.err)
	}
	typed(m, "ctrl+s", "down", "enter")
	if len(m.tags.Get([]string{"web1"})) != 0 || m.networks.store.HostNetwork([]string{"web2"}) != "" {
		t.Fatalf("expected tags and network removed: tags=%v network=%q", m.tags.Get([]string{"web1"}), m.networks.store.HostNetwork([]string{"web2"}))
	}
	if cmd := press(m, "ctrl+z"); cmd != nil {
		settle(m, cmd)
	}
	if got := strings.Join(m.tags.Get([]string{"web1"}), ","); got != "ENV::prod,SVC:web" {
		t.Fatalf("expected Ctrl+Z to restore tags, got %q", got)
	}
	if got := m.networks.store.HostNetwork([]string{"web2"}); got != "corp" {
		t.Fatalf("expected Ctrl+Z to restore network, got %q", got)
	}

	// Diverging Tags and network must lock those fields in multi-edit and block dropdowns.
	if err := m.tags.Set([]string{"web1"}, []string{"only-one"}); err != nil {
		t.Fatal(err)
	}
	if err := m.networks.store.SetHostNetwork([]string{"web1"}, ""); err != nil {
		t.Fatal(err)
	}
	typed(m, "e")
	focus("Tags")
	typed(m, "bad", "backspace")
	press(m, "enter")
	if !m.form.fields[m.form.cursor].locked || m.form.fields[m.form.cursor].value() != "" || m.form.drop != nil {
		t.Fatal("differing Tags field must stay locked and refuse dropdown")
	}
	focus("Network")
	typed(m, " ")
	if !m.form.fields[m.form.cursor].locked || m.form.fields[m.form.cursor].chosen != 0 || m.form.drop != nil {
		t.Fatal("differing network field must stay locked and refuse dropdown")
	}
}

func TestEditManyEdgeCases(t *testing.T) {
	focus := func(m *model, label string) {
		t.Helper()
		for i, f := range m.form.fields {
			if f.label == label {
				m.form.cursor = i
				return
			}
		}
		t.Fatalf("field %q not found", label)
	}

	// Differing switch field is locked, and pasting into a locked field is ignored.
	work := strings.Replace(manyHosts, "  User root\n", "  User root\n  ForwardAgent yes\n", 1)
	m, _ := realConfig(t, "Include @DIR@/config.d/*\nHost *\n  User me\n", work)
	addNetworks(t, m)
	typed(m, "s", "web", "enter", "a", "e")
	agent := option(t, m, "ForwardAgent")
	typed(m, "right", " ", "backspace")
	if !agent.locked || agent.chosen != 0 || m.form.drop == nil {
		t.Fatalf("differing ForwardAgent must be locked: %+v", agent)
	}
	s := screen(m)
	for y, l := range strings.Split(s, "\n") {
		if before, _, ok := strings.Cut(l, "ForwardAgent "); ok {
			m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before) + 2, Y: y, Button: tea.MouseLeft})
		}
	}
	if agent.chosen != 0 || !strings.Contains(s, "different values here") || !strings.Contains(s, "unchanged (no)") {
		t.Fatalf("a click must not change it either, and the form has to say why:\n%s", s)
	}
	typed(m, "esc")
	focus(m, "User")
	m.Update(tea.PasteMsg{Content: "pasted"})
	if !m.form.fields[m.form.cursor].locked || m.form.fields[m.form.cursor].value() != "" {
		t.Fatalf("paste into locked User field must be ignored, got %+v", m.form.fields[m.form.cursor])
	}

	// Invalid tag reports an error during replan.
	focus(m, "Tags")
	typed(m, ":bad")
	settle(m, m.replan())
	if m.form.err == "" {
		t.Fatal("expected invalid tag error in manyForm")
	}
	typed(m, "esc", "down", "enter", "esc", "esc")

	// Hidden selected hosts and skipped hosts are noted when editing Tags/network alongside SSH fields.
	typed(m, "s", "web1", "enter", " ", "s", "ctrl+u", "pair1", "enter", " ", "e")
	focus(m, "Jump host")
	typed(m, "gate.example.com")
	focus(m, "Tags")
	typed(m, "SVC:web")
	settle(m, m.replan())
	typed(m, "ctrl+s")
	if cs := screen(m); !strings.Contains(cs, "These stay as they are:") {
		t.Fatalf("expected skipped hosts note in confirm dialog:\n%s", cs)
	}
	typed(m, "esc", "esc", "down", "enter", "esc", "esc")

	typed(m, "a", "s", "web1", "enter", "e")
	focus(m, "Tags")
	typed(m, "SVC:web")
	settle(m, m.replan())
	typed(m, "ctrl+s")
	if cs := screen(m); !strings.Contains(cs, "hidden by search or filter") {
		t.Fatalf("expected hidden hosts note when editing Tags:\n%s", cs)
	}
	typed(m, "esc", "esc", "down", "enter", "esc", "esc")

	// Save errors from tags and network stores surface in status.
	blocker := filepath.Join(t.TempDir(), "blocker")
	tagStore, err := tags.Open(filepath.Join(blocker, "tags.json"))
	if err != nil {
		t.Fatal(err)
	}
	networkStore, err := network.Open(filepath.Join(blocker, "networks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.tags = tagStore
	m.networks.path = ""
	m.networks.store = networkStore
	m.lists.combined.Networks = []hostlist.Network{{Name: "corp"}}
	typed(m, "s", "web", "enter", "a", "e")
	focus(m, "Tags")
	typed(m, "SVC:web")
	focus(m, "Network")
	typed(m, " ", "down", "down", "enter") // unchanged -> not set -> corp
	settle(m, m.replan())
	typed(m, "ctrl+s", "down", "enter")
	if !strings.Contains(m.status, "The networks could not be saved") {
		t.Fatalf("expected network save error in status, got %q", m.status)
	}
}

// What nobody sees must not change.
func TestHiddenHostsStay(t *testing.T) {
	m, file := manyModel(t)
	typed(m, "a", "s", "web1", "enter")
	if !strings.Contains(screen(m), "4 of them hidden") && !strings.Contains(screen(m), "3 of them hidden") {
		t.Errorf("the hidden ones are not mentioned\n%s", screen(m))
	}
	typed(m, "e", "gate.example.com", "ctrl+s")
	if !strings.Contains(screen(m), "hidden by search or filter") {
		t.Errorf("no note in the question\n%s", screen(m))
	}
	typed(m, "down", "enter")
	if n := strings.Count(file(), "ProxyJump"); n != 1 {
		t.Errorf("%d hosts changed\n%s", n, file())
	}
	// With no selected host on the screen, the keys work on the row as always.
	typed(m, "esc", "esc", "s", "web1", "enter", " ", "s", "ctrl+u", "db1", "enter", "D")
	if m.menu == nil || !strings.Contains(m.menu.title, "db1") {
		t.Errorf("menu %+v", m.menu)
	}
}

func TestDeleteMany(t *testing.T) {
	m, file := manyModel(t)
	for _, h := range m.survey.Hosts {
		if err := m.tags.Set(h.Names(), []string{"old"}); err != nil {
			t.Fatal(err)
		}
	}
	typed(m, "s", "web", "enter", "a", "D", "down", "enter")
	if s := file(); strings.Contains(s, "web") || !strings.Contains(s, "db1") || len(m.marked()) != 0 {
		t.Errorf("status %q, %d selected\n%s", m.status, len(m.marked()), s)
	}
	if len(m.tags.Get([]string{"web1"})) != 0 || len(m.tags.Get([]string{"db1"})) != 1 {
		t.Error("only the tags of deleted hosts go away")
	}
}

func TestTagMany(t *testing.T) {
	m, _ := manyModel(t)
	get := func(name string) string { return strings.Join(m.tags.Get([]string{name}), " ") }
	if err := m.tags.SetAll([]tags.Entry{{Names: []string{"web1"}, Tags: []string{"ENV::test", "old"}}}); err != nil {
		t.Fatal(err)
	}
	typed(m, "s", "web", "enter", "a", "t")
	if s := screen(m); !strings.Contains(s, "Tags of 2 hosts") || !strings.Contains(s, "old (1 of 2)") {
		t.Fatalf("got\n%s", s)
	}
	typed(m, "n", "ENV::prod", "enter")
	if m.menu == nil || !strings.Contains(m.menu.title, "exclude") || get("web2") != "" {
		t.Fatalf("no question before replacing: %q", get("web2"))
	}
	typed(m, "down", "enter")
	if get("web1") != "ENV::prod old" || get("web2") != "ENV::prod" {
		t.Errorf("web1 %q, web2 %q", get("web1"), get("web2"))
	}
	typed(m, "down", "enter") // Enter gives a tag of one to all
	if get("web2") != "ENV::prod old" {
		t.Errorf("web2 %q, status %q", get("web2"), m.status)
	}
	typed(m, "D")
	if get("web1") != "ENV::prod" || get("web2") != "ENV::prod" {
		t.Errorf("web1 %q, web2 %q", get("web1"), get("web2"))
	}
	typed(m, "n", "a,b", "enter")
	if m.prompt == nil || m.prompt.err == "" {
		t.Error("a wrong tag needs an explanation")
	}
}

func TestSkippedLines(t *testing.T) {
	var list []edit.Skipped
	for n := range strings.FieldsSeq("web1 db1.with-a-long-name.example.com web2 db2.with-a-long-name.example.com") {
		list = append(list, edit.Skipped{Name: n, Why: map[bool]string{true: "a list", false: "outside"}[strings.HasPrefix(n, "web")]})
	}
	want := "a list\n  web1, web2\noutside\n  db1.with-a-long-name.example.com,\n  db2.with-a-long-name.example.com"
	if got := strings.Join(skippedLines(list), "\n"); got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestMarkWithTheMouse(t *testing.T) {
	m, _ := manyModel(t)
	row := m.layout().rows
	x := m.layout().left + ansi.StringWidth(m.beforeRow())
	m.Update(tea.MouseClickMsg{X: x, Y: row, Button: tea.MouseLeft})
	if len(m.marked()) != 0 {
		t.Error("there is no box yet")
	}
	typed(m, " ")
	m.Update(tea.MouseClickMsg{X: x, Y: row + 1, Button: tea.MouseLeft})
	if len(m.marked()) != 2 {
		t.Errorf("%d selected", len(m.marked()))
	}
	m.Update(tea.MouseClickMsg{X: x + 5, Y: row + 2, Button: tea.MouseLeft})
	if len(m.marked()) != 2 || m.cursor[tabHosts] != 2 {
		t.Error("a click on the name only moves the cursor")
	}
	typed(m, "enter")
	if m.menu == nil || !strings.Contains(screen(m), "edit (2)") {
		t.Errorf("Enter goes on with the selection\n%s", screen(m))
	}
}
