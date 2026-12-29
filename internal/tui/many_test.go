package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/edit"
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
	for _, want := range []string{"Edit 2 hosts", "unchanged (different)", "unchanged (direct)", "unchanged (no)"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing:\n%s", want, s)
		}
	}
	typed(m, "enter")
	if m.form == nil || !strings.Contains(m.form.err, "nothing to change") {
		t.Fatalf("nothing is filled in, status %q", m.status)
	}
	// Remove the user, set the key file, turn on compression.
	typed(m, "tab", "backspace")
	if !strings.Contains(screen(m), "remove the value") {
		t.Errorf("not shown\n%s", screen(m))
	}
	typed(m, "tab", "tab", "~/.ssh/work", "tab", "tab", "right", "right", "enter")
	if m.menu == nil || !strings.Contains(screen(m), "Change 2 hosts?") || !strings.Contains(screen(m), "Compression yes") {
		t.Fatalf("no question, form error %v\n%s", m.form, screen(m))
	}
	typed(m, "esc")
	if m.form == nil || m.form.fields[3].value() != "~/.ssh/work" {
		t.Fatal("Esc has to lead back to the form")
	}
	typed(m, "enter", "down", "enter")
	want := strings.NewReplacer("  User root\n", "  IdentityFile ~/.ssh/work\n  Compression yes\n", "  User admin\n  Port 2222\n", "  Port 2222\n  IdentityFile ~/.ssh/work\n  Compression yes\n").Replace(manyHosts)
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

// What nobody sees must not change.
func TestHiddenHostsStay(t *testing.T) {
	m, file := manyModel(t)
	typed(m, "a", "s", "web1", "enter")
	if !strings.Contains(screen(m), "4 of them hidden") && !strings.Contains(screen(m), "3 of them hidden") {
		t.Errorf("the hidden ones are not mentioned\n%s", screen(m))
	}
	typed(m, "e", "gate.example.com", "enter")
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
		list = append(list, edit.Skipped{Name: n, Why: map[bool]string{true: "a list", false: "chezmoi"}[strings.HasPrefix(n, "web")]})
	}
	want := "a list\n  web1, web2\nchezmoi\n  db1.with-a-long-name.example.com,\n  db2.with-a-long-name.example.com"
	if got := strings.Join(skippedLines(list), "\n"); got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestMarkWithTheMouse(t *testing.T) {
	m, _ := manyModel(t)
	row := m.layout().rows
	x := m.layout().left + len(hostMarker)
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
