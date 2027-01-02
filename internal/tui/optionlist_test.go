package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Each further option has a line of its own, and the closed field counts them.
func TestOptionList(t *testing.T) {
	work := strings.Replace(workText, "  HostName db01.example.com\n", "  HostName db01.example.com\n  LogLevel ERROR\n  SendEnv LANG\n  ConnectTimeout 5\n", 1)
	m, dir := realConfig(t, mainText, work)
	typed(m, "e")
	in := fieldAt(t, m, "Further options")
	m.form.cursor = slices.Index(m.form.fields, in)
	before := in.value()
	line := func(text string) int {
		t.Helper()
		for y, l := range strings.Split(screen(m), "\n") {
			if strings.Contains(l, "│ "+text) {
				return y
			}
		}
		t.Fatalf("no line %q:\n%s", text, screen(m))
		return 0
	}
	at := func(want int) {
		t.Helper()
		if m.form.drop == nil || m.form.drop.cursor != want {
			t.Fatalf("not in line %d: %+v\n%s", want, m.form.drop, screen(m))
		}
	}
	if s := screen(m); !strings.Contains(s, "3 options set ▾") {
		t.Errorf("the closed field counts:\n%s", s)
	}
	typed(m, "enter")
	at(0)
	if first := line("LogLevel ERROR"); line("SendEnv LANG") != first+1 || line("ConnectTimeout 5") != first+2 || line("next option") != first+3 {
		t.Errorf("one below the other:\n%s", screen(m))
	}

	// Moving around changes nothing, also not at both ends.
	typed(m, "up")
	at(0)
	typed(m, "ctrl+n", "down", "down", "down")
	at(3)
	typed(m, ";", "backspace") // an empty line has nothing to separate or to delete
	at(2)
	if in.value() != before || m.form.dirty() {
		t.Errorf("changed to %q", in.value())
	}

	// A line can be changed, emptied and added.
	typed(m, "backspace", "9", "ctrl+p", "ctrl+u", "up")
	at(0)
	if in.value() != "LogLevel ERROR; ConnectTimeout 9" || len(in.lines) != 3 {
		t.Errorf("the empty line has to go: %q", in.value())
	}
	typed(m, "enter", "TCPKeepAlive", ";")
	at(2)
	typed(m, "up", "ctrl+u", "enter") // Enter in an empty line closes
	if m.form.drop != nil || in.value() != "LogLevel ERROR; ConnectTimeout 9" {
		t.Errorf("open %v, %q", m.form.drop != nil, in.value())
	}

	// Typing in the closed field starts the next option.
	typed(m, "IPQoS none")
	at(2)
	_, cmd := m.Update(tea.PasteMsg{Content: "AddressFamily inet\r\n\t# a comment\r\n\tHostKeyAlias\tdb\n"})
	settle(m, cmd)
	at(4)
	m.Update(tea.PasteMsg{Content: "2"}) // a part of an option stays in its line
	typed(m, "backspace")
	at(4)
	y := line("IPQoS none")
	before, _, _ = strings.Cut(strings.Split(screen(m), "\n")[y], "IPQoS")
	m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft})
	at(2)
	typed(m, "ctrl+s")
	want := strings.Replace(work, "  SendEnv LANG\n  ConnectTimeout 5\n", "  ConnectTimeout 9\n  IPQoS none\n  AddressFamily inet\n  HostKeyAlias db\n", 1)
	if data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf")); string(data) != want {
		t.Errorf("status %q, file\n%s", m.status, data)
	}
}

// An empty field shows an example, and the keys for other fields leave the list.
func TestEmptyOptionList(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n")
	in := fieldAt(t, m, "Further options")
	field := slices.Index(m.form.fields, in)
	m.form.cursor = field
	if s := screen(m); !strings.Contains(s, "not set ▾") {
		t.Errorf("nothing is set:\n%s", s)
	}
	typed(m, " ")
	if s := screen(m); m.form.drop == nil || !strings.Contains(s, "ConnectTimeout 10") || !strings.Contains(s, "take over") {
		t.Fatalf("no example:\n%s", s)
	}
	typed(m, "right", "tab")
	if m.form.drop != nil || m.form.cursor != field+1 || in.value() != "ConnectTimeout 10" {
		t.Errorf("Tab goes to the next field with the value: %q", in.value())
	}
	typed(m, "up", "enter", "shift+tab")
	if m.form.drop != nil || m.form.cursor != field-1 {
		t.Errorf("Shift+Tab goes to the field before, not %d", m.form.cursor)
	}
	m.form.cursor = field
	_, cmd := m.Update(tea.PasteMsg{Content: "LogLevel ERROR\nIPQoS none"}) // the field is closed
	settle(m, cmd)
	if m.form.drop == nil || in.value() != "ConnectTimeout 10; LogLevel ERROR; IPQoS none" {
		t.Errorf("pasted: %q", in.value())
	}
	for range 2 * dropMaxRows {
		m.form.drop.cursor = len(in.lines) - 1
		typed(m, "SendEnv A", "enter")
	}
	typed(m, "pgup")
	if got := m.form.drop.cursor; got != len(in.lines)-1-dropMaxRows {
		t.Errorf("PgUp leads to %d of %d", got, len(in.lines))
	}
	if typed(m, "pgdown"); m.form.drop.cursor != len(in.lines)-1 {
		t.Errorf("PgDn leads to %d of %d", m.form.drop.cursor, len(in.lines))
	}
}

// The options that several hosts have in common can be changed one by one.
func TestOptionListOfMany(t *testing.T) {
	work := strings.ReplaceAll(manyHosts, "  HostName web", "  LogLevel ERROR\n  ConnectTimeout 5\n  HostName web")
	m, dir := realConfig(t, "Include @DIR@/config.d/*\nHost *\n  User me\n", work)
	file := func() string {
		data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
		return string(data)
	}
	open := func() *input {
		typed(m, "e")
		in := fieldAt(t, m, "Further options")
		m.form.cursor = slices.Index(m.form.fields, in)
		return in
	}
	typed(m, "s", "web", "enter", "a")
	open()
	if s := screen(m); !strings.Contains(s, "unchanged (2 options set) ▾") {
		t.Errorf("both have the same two:\n%s", s)
	}
	typed(m, "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "nothing to change") {
		t.Fatalf("nothing has changed, status %q", m.status)
	}
	typed(m, "enter", "down", "backspace", "7", "esc")
	if s := screen(m); !strings.Contains(s, "2 options set ▾") || strings.Contains(s, "unchanged (2") {
		t.Errorf("one is different now:\n%s", s)
	}
	typed(m, "ctrl+s", "down", "enter")
	if got, want := file(), strings.ReplaceAll(work, "ConnectTimeout 5", "ConnectTimeout 7"); got != want {
		t.Errorf("status %q, file\n%s", m.status, got)
	}

	in := open()
	typed(m, "enter", "ctrl+u", "down", "ctrl+u", "esc")
	if in.value() != "" || !strings.Contains(screen(m), "not set ▾") {
		t.Errorf("all are gone: %q", in.value())
	}
	typed(m, "ctrl+s", "down", "enter")
	if got := file(); got != manyHosts {
		t.Errorf("status %q, file\n%s", m.status, got)
	}

	// Where they differ, no key and no clipboard changes them.
	if err := os.WriteFile(filepath.Join(dir, "config.d", "10-work.conf"), []byte(strings.Replace(manyHosts, "  HostName web1", "  LogLevel ERROR\n  HostName web1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	settle(m, press(m, "r"))
	in = open()
	typed(m, "x", " ", "enter")
	m.form.cursor = slices.Index(m.form.fields, in)
	m.Update(tea.PasteMsg{Content: "IPQoS none"})
	if s := screen(m); !in.locked || in.value() != "" || m.form.drop != nil || !strings.Contains(s, "different values here") {
		t.Errorf("must stay locked: %+v\n%s", in, s)
	}
}
