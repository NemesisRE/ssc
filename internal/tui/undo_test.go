package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/tags"
)

func contents(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// TestUndoDelete brings a host back with its tags, and deletes it again.
func TestUndoDelete(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	work, labels := filepath.Join(dir, "config.d", "10-work.conf"), filepath.Join(dir, "tags.json")
	if typed(m, "ctrl+z"); !strings.HasPrefix(m.status, "Nothing to undo") {
		t.Fatalf("status %q", m.status)
	}
	typed(m, "s", "db01", "enter", "t", "n", "important", "enter", "esc", "esc")
	config, tagged := contents(t, work), contents(t, labels)
	m.selectHost("db01")
	typed(m, "D", "down", "enter")
	if strings.Contains(hostNames(m), "db01") || !strings.Contains(m.status, "db01 deleted, Ctrl+Z undoes it") {
		t.Fatalf("hosts %s, status %q", hostNames(m), m.status)
	}
	gone, untagged := contents(t, work), contents(t, labels)

	for range 2 {
		typed(m, "ctrl+z")
		if contents(t, work) != config || contents(t, labels) != tagged || current(m) != "db01" || len(m.tags.Get([]string{"db01.example.com"})) != 1 {
			t.Fatalf("not back, on %q, status %q", current(m), m.status)
		}
		if m.status != "Undone: db01 deleted, Ctrl+Y does it again" {
			t.Errorf("status %q", m.status)
		}
		typed(m, "ctrl+y")
		if contents(t, work) != gone || contents(t, labels) != untagged || strings.Contains(hostNames(m), "db01") {
			t.Fatalf("not deleted again, status %q", m.status)
		}
	}

	// Step by step to the start, where the file with the tags did not exist.
	typed(m, "ctrl+z", "ctrl+z")
	if _, err := os.Stat(labels); !os.IsNotExist(err) || len(m.tags.Get([]string{"db01.example.com"})) != 0 {
		t.Errorf("the tag is still there, status %q", m.status)
	}
	// A new change ends the way forward.
	typed(m, "ctrl+y", "t", "n", "other", "enter", "esc", "ctrl+y")
	if m.status != "Nothing to do again." {
		t.Errorf("status %q", m.status)
	}
}

// TestUndoCreate removes a new host together with the file that ssc has created for it.
func TestUndoCreate(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "n", "web01.example.com", "ctrl+s")
	if typed(m, "ctrl+z"); m.status != "Undone: web01 created, Ctrl+Y does it again" || strings.Contains(hostNames(m), "web01") {
		t.Fatalf("hosts %s, status %q", hostNames(m), m.status)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.d", "00-ssc-hosts.conf")); !os.IsNotExist(err) {
		t.Error("the new file is still there")
	}
}

// TestUndoLeavesOthersAlone does not overwrite what somebody else has saved.
func TestUndoLeavesOthersAlone(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	work := filepath.Join(dir, "config.d", "10-work.conf")
	m.selectHost("db01")
	typed(m, "t", "n", "important", "enter", "esc", "D", "down", "enter")
	theirs := contents(t, work) + "\nHost theirs\n"
	write(t, work, theirs)
	typed(m, "ctrl+z")
	if contents(t, work) != theirs || !m.statusBad || !strings.Contains(m.status, "has changed since then") || !strings.HasSuffix(m.status, "Tag important set") {
		t.Fatalf("status %q", m.status)
	}
	if len(m.tags.Get([]string{"db01.example.com"})) != 0 {
		t.Error("half of the change was undone")
	}

	other, err := tags.Open(m.tagFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Set([]string{"gate"}, []string{"theirs"}); err != nil {
		t.Fatal(err)
	}
	if typed(m, "ctrl+z"); !m.statusBad || !strings.Contains(contents(t, m.tagFile), "theirs") {
		t.Errorf("status %q", m.status)
	}
	if typed(m, "ctrl+z"); !strings.HasPrefix(m.status, "Nothing to undo") {
		t.Errorf("status %q", m.status)
	}
}

func TestUndoRunningTunnel(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.selectHost("db01")
	typed(m, "T", "enter", "8080", "tab", "localhost:80", "ctrl+s")
	if len(m.tunnels()) != 1 {
		t.Fatalf("no tunnel, status %q", m.status)
	}
	name := m.survey.Hosts[m.tunnels()[0]].Name
	m.open.tunnels = map[string]bool{name: true}
	if typed(m, "ctrl+z"); !strings.Contains(m.status, "is running") || len(m.tunnels()) != 1 {
		t.Errorf("status %q", m.status)
	}
	m.open.tunnels = nil
	if typed(m, "ctrl+z"); len(m.tunnels()) != 0 {
		t.Errorf("status %q", m.status)
	}
}

// TestUndoOwnFiles covers changes that ssh does not care about.
func TestUndoOwnFiles(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.archive.path, m.snippets.path = filepath.Join(dir, "archive.yaml"), filepath.Join(dir, "snippets.yaml")
	m.openArchive()
	m.openSnippets()
	work := filepath.Join(dir, "config.d", "10-work.conf")
	config := contents(t, work)

	m.selectHost("db01")
	typed(m, "x", "down", "enter")
	archived := contents(t, m.archive.path)
	if len(m.archive.hosts) != 1 {
		t.Fatalf("not archived, status %q", m.status)
	}
	typed(m, "R", "D", "down", "enter")
	if len(m.archive.hosts) != 0 || !strings.Contains(m.status, "Ctrl+Z") {
		t.Fatalf("status %q", m.status)
	}
	if typed(m, "ctrl+z"); len(m.archive.hosts) != 1 || contents(t, m.archive.path) != archived {
		t.Errorf("not in the archive again, status %q", m.status)
	}
	if typed(m, "ctrl+z"); len(m.archive.hosts) != 0 || contents(t, work) != config || !strings.Contains(m.status, "1 host archived") {
		t.Errorf("not in the config again, status %q", m.status)
	}

	typed(m, "5", "n", "disk", "tab", "tab", "df -h", "ctrl+s")
	typed(m, "D", "down", "enter")
	if m.rowCount() != 0 {
		t.Fatalf("not deleted, status %q", m.status)
	}
	if typed(m, "ctrl+z"); m.rowCount() != 1 || m.status != "Undone: disk deleted, Ctrl+Y does it again" {
		t.Errorf("%d snippets, status %q", m.rowCount(), m.status)
	}
}

// TestUndoDraft works on the open list and not on the SSH config.
func TestUndoDraft(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	m.selectHost("web01")
	typed(m, "t", "n", "important", "enter", "esc")
	addList(t, m, filepath.Join(dir, "hosts.yaml"))
	typed(m, "n", "enter", "db01.example.com", "ctrl+s")
	typed(m, "n", "enter", "db02.example.com", "ctrl+s")
	if typed(m, "ctrl+z"); m.rowCount() != 1 {
		t.Fatalf("%d rows, status %q", m.rowCount(), m.status)
	}
	if typed(m, "ctrl+y"); m.rowCount() != 2 {
		t.Fatalf("%d rows, status %q", m.rowCount(), m.status)
	}
	typed(m, "ctrl+z", "ctrl+z", "ctrl+z")
	if m.rowCount() != 0 || m.status != "This list has no changes that are not saved." || len(m.tags.Get([]string{"web01"})) != 1 {
		t.Errorf("%d rows, status %q", m.rowCount(), m.status)
	}

	// What is saved there is not the change before it.
	typed(m, "ctrl+y", "w", "down", "enter", "down", "enter", "1")
	if typed(m, "ctrl+z"); !strings.HasPrefix(m.status, "ssc does not undo changes of shared lists.") || !strings.HasSuffix(m.status, "Tag important set") {
		t.Errorf("status %q", m.status)
	}
	if typed(m, "ctrl+z"); len(m.tags.Get([]string{"web01"})) != 0 {
		t.Errorf("status %q", m.status)
	}
}

func TestUndoKeysInOverview(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.selectHost("db01")
	typed(m, "D", "down", "enter", "?")
	if s := screen(m); !strings.Contains(s, "Ctrl+Z") {
		t.Errorf("no key:\n%s", s)
	}
	if typed(m, "ctrl+z"); !strings.Contains(hostNames(m), "db01") {
		t.Errorf("status %q", m.status)
	}
}
