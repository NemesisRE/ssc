package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditTeamList(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n")
	m.settings, m.team.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "team")
	list := filepath.Join(dir, "hosts.yaml")
	read := func() string { data, _ := os.ReadFile(list); return string(data) }

	// A list that does not exist yet.
	if typed(m, "7"); !strings.Contains(screen(m), "No team list yet, n adds one") {
		t.Fatalf("empty view:\n%s", screen(m))
	}
	typed(m, "n", list, "enter")
	if !strings.Contains(m.status, "There is no file "+list+" yet. 7 fills the list") {
		t.Fatalf("status %q", m.status)
	}
	if s := screen(m); !strings.Contains(s, "This list does not exist yet") {
		t.Errorf("no hint:\n%s", s)
	}
	typed(m, "n", "down", "enter", "gate", "tab", "gate.example.com", "tab", "2222", "tab", "*.example.com", "enter")
	if s := screen(m); !strings.Contains(s, "1 changes, w saves them") || !strings.Contains(s, "+ gate: gate.example.com:2222 ") || !strings.Contains(s, "Save (1)") {
		t.Fatalf("the draft is missing:\n%s", s)
	}
	typed(m, "n", "enter", "db01.example.com", "tab", "tab", "tab", "gate", "enter")
	typed(m, "n", "enter", "db02.example.com", "enter")
	if len(m.edited().edits) != 3 || m.rowCount() != 3 || read() != "" {
		t.Fatalf("%d edits, %d rows, file %q, status %q", len(m.edited().edits), m.rowCount(), read(), m.status)
	}

	// Nothing gets lost by accident.
	if typed(m, "q"); m.menu == nil || !strings.Contains(m.menu.title, "not saved in: hosts") {
		t.Fatal("quitting must ask")
	}
	typed(m, "enter", "home", "d")
	if !strings.Contains(m.status, "db01.example.com still goes through gate") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "end", "d", "u", "down", "enter") // deletes db02 and brings it back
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
	typed(m, "backspace", "backspace", "backspace", "backspace", "bastion", "enter")
	if err := os.WriteFile(list, []byte(want+"  - name: db03.example.com # theirs\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "w", "down", "enter", "esc")
	if got := read(); !strings.Contains(got, "name: bastion") || !strings.Contains(got, "jump: bastion") || !strings.Contains(got, "db03.example.com # theirs") {
		t.Errorf("status %q, list:\n%s", m.status, got)
	}

	// Both change the same host: theirs stays, the draft waits.
	typed(m, "g", "r", "end", "e", "tab", "192.0.2.9", "enter")
	if err := os.WriteFile(list, []byte(strings.Replace(read(), "db03.example.com", "db03.example.com\n    port: 7", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "w", "down", "enter")
	if !strings.Contains(m.status, "Somebody else has changed db03.example.com") || len(m.edited().edits) != 1 || strings.Contains(read(), "192.0.2.9") {
		t.Errorf("status %q, list:\n%s", m.status, read())
	}
	typed(m, "g", "r", "w")
	if !strings.Contains(m.status, "u drops your changes") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "u", "down", "down", "enter")
	if len(m.unsaved()) != 0 {
		t.Error("the draft must be gone")
	}
}
