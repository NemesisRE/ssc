package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// toOptions moves to the field for options and returns it.
func toOptions(t *testing.T, m *model) (*input, *optionSet) {
	t.Helper()
	in := fieldAt(t, m, "Options")
	return in, in.opts
}

// onOption fails unless the cursor is on the option, or on the line for the next one.
func onOption(t *testing.T, m *model, want string) {
	t.Helper()
	r, ok := m.form.optionAt()
	got := ""
	if ok && r.line() {
		got = r.in.value()
	} else if ok {
		got = r.in.label
	}
	if !ok || got != want {
		t.Fatalf("on %q instead of %q:\n%s", got, want, screen(m))
	}
}

// Everything with fixed values is explained and has one group.
func TestOptionGroups(t *testing.T) {
	seen := map[string]int{}
	for _, g := range optionGroups() {
		choices := true
		for name := range strings.FieldsSeq(g.names) {
			seen[name]++
			if is := slices.Contains(sshconfig.YesNo, name); is && !choices {
				t.Errorf("%s has to come before the options without fixed values", name)
			} else {
				choices = is
			}
		}
	}
	for name, n := range seen {
		if n != 1 {
			t.Errorf("%s is in %d groups", name, n)
		}
	}
	for _, name := range sshconfig.YesNo {
		if seen[name] != 1 || yesNoNotes()[name] == "" {
			t.Errorf("%s: in %d groups, note %q", name, seen[name], yesNoNotes()[name])
		}
	}
}

// Options that belong together are below one title, and the values below each other.
func TestOptionRows(t *testing.T) {
	work := strings.Replace(workText, "  HostName db01.example.com\n", "  HostName db01.example.com\n  LogLevel ERROR\n  SendEnv LANG\n  compression=yes\n  ConnectTimeout 5\n", 1)
	m, dir := realConfig(t, mainText, work)
	m.width, m.height = 110, 60
	typed(m, "e")
	in, s := toOptions(t, m)
	if got := screen(m); !strings.Contains(got, "4 options set ▾") {
		t.Errorf("the closed field counts:\n%s", got)
	}
	before := in.value()
	typed(m, "enter")
	onOption(t, m, "Compression")
	typed(m, "down", "down", "down")
	screen(m) // scrolls until the rows below are in sight
	typed(m, "up", "up")
	value := 0
	for _, want := range [][2]string{{"Compression", "yes"}, {"TCPKeepAlive", "not set (yes)"}, {"ConnectTimeout", "5"}} {
		found := false
		for l := range strings.SplitSeq(screen(m), "\n") {
			name, rest, _ := strings.Cut(l, "│   "+want[0]+" ")
			gap, _, ok := strings.Cut(rest, want[1])
			if !ok || strings.TrimSpace(gap) != "" {
				continue
			}
			at := ansi.StringWidth(name + want[0] + gap)
			if found = true; value != 0 && at != value {
				t.Errorf("%s starts at %d, not %d", want[0], at, value)
			}
			value = at
		}
		if !found {
			t.Errorf("no row %v:\n%s", want, screen(m))
		}
	}

	// The cursor skips the titles, and moving around changes nothing.
	typed(m, "up", "up")
	onOption(t, m, "BatchMode")
	typed(m, "j", "down", "ctrl+n")
	onOption(t, m, "ConnectTimeout 5")
	typed(m, "down", "k")
	onOption(t, m, "ConnectTimeout 5")
	typed(m, "pgup")
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	typed(m, "ctrl+p", "pgdown", "up", "pgup", "pgup", "pgup", "home")
	onOption(t, m, "ForwardAgent")
	if got := screen(m); !strings.Contains(got, "│ Forwarding") {
		t.Errorf("the first title is out of sight:\n%s", got)
	}
	typed(m, "up")
	onOption(t, m, "ForwardAgent")
	typed(m, "G", "down")
	onOption(t, m, "")
	typed(m, ";", "backspace") // an empty line has nothing to separate or to delete
	onOption(t, m, "SendEnv LANG")
	if in.value() != before || m.form.dirty() {
		t.Errorf("changed to %q", in.value())
	}

	// A line can be changed and emptied.
	typed(m, "ctrl+u", "up")
	onOption(t, m, "LogLevel ERROR")
	option(t, m, "TCPKeepAlive")
	typed(m, "down", "backspace", "9", "enter")
	onOption(t, m, "")
	typed(m, "enter")
	if m.form.drop != nil || s.text() != "LogLevel ERROR; ConnectTimeout 9" {
		t.Errorf("open %v, %q", m.form.drop != nil, s.text())
	}

	// Typing in the closed field starts the next option, and a paste can have several.
	typed(m, "IPQoS none")
	onOption(t, m, "IPQoS none")
	typed(m, ";")
	_, cmd := m.Update(tea.PasteMsg{Content: "AddressFamily inet\r\n\t# a comment\r\n\tHostKeyAlias\tdb\nbatchmode yes\n"})
	settle(m, cmd)
	onOption(t, m, "")
	m.Update(tea.PasteMsg{Content: "2"}) // a part of an option stays in its line
	onOption(t, m, "2")
	typed(m, "backspace")
	for y, l := range strings.Split(screen(m), "\n") {
		if name, _, ok := strings.Cut(l, "Session"); ok { // a title does nothing
			m.Update(tea.MouseClickMsg{X: ansi.StringWidth(name), Y: y, Button: tea.MouseLeft})
			onOption(t, m, "")
		}
		if name, _, ok := strings.Cut(l, "LogLevel"); ok {
			m.Update(tea.MouseClickMsg{X: ansi.StringWidth(name), Y: y, Button: tea.MouseLeft})
			break
		}
	}
	onOption(t, m, "LogLevel ERROR")
	typed(m, "ctrl+s")
	want := strings.Replace(work, "  SendEnv LANG\n  compression=yes\n  ConnectTimeout 5\n", "  compression=yes\n  ConnectTimeout 9\n  batchmode yes\n  IPQoS none\n  AddressFamily inet\n  HostKeyAlias db\n", 1)
	if data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf")); string(data) != want {
		t.Errorf("status %q, file\n%s", m.status, data)
	}
}

// For ssh, the first of two lines counts. Looking at the second one must not change that.
func TestOptionTwice(t *testing.T) {
	work := strings.Replace(workText, "  HostName db01.example.com\n", "  HostName db01.example.com\n  Compression yes\n  Compression no\n  ForwardAgent /run/agent\n", 1)
	m, _ := realConfig(t, mainText, work)
	typed(m, "e")
	in := option(t, m, "Compression")
	typed(m, "down", "up", "G", "enter")
	if in.choices[in.chosen] != "yes" || m.form.dirty() {
		t.Errorf("changed to %q", in.choices[in.chosen])
	}
	typed(m, "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "Compression is set twice") {
		t.Errorf("no error:\n%s", screen(m))
	}
	if agent := option(t, m, "ForwardAgent"); agent.choices[agent.chosen] != "/run/agent" {
		t.Errorf("a value that is neither yes nor no: %+v", agent)
	}
}

// What the installed ssh does not know is not offered, and no title stands alone.
func TestUnknownOptions(t *testing.T) {
	s := newOptions("Compression yes", nil, map[string]string{"forwardagent": "no"}).opts
	var got []string
	for _, r := range s.rows() {
		if r.in == nil {
			got = append(got, r.title)
		} else {
			got = append(got, r.in.label)
		}
	}
	if want := "Forwarding,ForwardAgent,Connection,Compression,Others,"; strings.Join(got, ",") != want {
		t.Errorf("got %q", got)
	}
}

// An empty field shows an example, and the keys for other fields leave the list.
func TestEmptyOptions(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n")
	in, s := toOptions(t, m)
	field := m.form.cursor
	if got := screen(m); !strings.Contains(got, "not set ▾") {
		t.Errorf("nothing is set:\n%s", got)
	}
	typed(m, " ")
	onOption(t, m, "ForwardAgent")
	typed(m, "end")
	if got := screen(m); !strings.Contains(got, "ServerAliveInterval 60") || !strings.Contains(got, "take over") {
		t.Fatalf("no example:\n%s", got)
	}
	typed(m, "right", "tab")
	if m.form.drop != nil || m.form.cursor != field+1 || in.value() != "ServerAliveInterval 60" {
		t.Errorf("Tab goes to the next field with the value: %q", in.value())
	}
	typed(m, "up", "enter", "shift+tab")
	if m.form.drop != nil || m.form.cursor != field-1 {
		t.Errorf("Shift+Tab goes to the field before, not %d", m.form.cursor)
	}
	m.form.cursor = field
	_, cmd := m.Update(tea.PasteMsg{Content: "LogLevel ERROR\nIPQoS none"}) // the field is closed
	settle(m, cmd)
	if m.form.drop == nil || s.text() != "ServerAliveInterval 60; LogLevel ERROR; IPQoS none" {
		t.Errorf("pasted: %q", s.text())
	}
	option(t, m, "BatchMode")
	m.Update(tea.PasteMsg{Content: "RequestTTY no"}) // on an option with fixed values
	onOption(t, m, "RequestTTY no")
}

// The options that several hosts have in common can be changed one by one.
func TestOptionsOfMany(t *testing.T) {
	work := strings.ReplaceAll(manyHosts, "  HostName web", "  LogLevel ERROR\n  ConnectTimeout 5\n  HostName web")
	m, dir := realConfig(t, "Include @DIR@/config.d/*\nHost *\n  User me\n", work)
	path := filepath.Join(dir, "config.d", "10-work.conf")
	file := func() string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	typed(m, "s", "web", "enter", "a", "e")
	toOptions(t, m)
	if got := screen(m); !strings.Contains(got, "unchanged ▾") {
		t.Errorf("nothing has changed yet:\n%s", got)
	}
	typed(m, "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "nothing to change") {
		t.Fatalf("nothing has changed, status %q", m.status)
	}
	typed(m, "enter")
	onOption(t, m, "ConnectTimeout 5")
	typed(m, "backspace", "7", "esc")
	if got := screen(m); !strings.Contains(got, "1 option changed ▾") {
		t.Errorf("one is different now:\n%s", got)
	}
	typed(m, "ctrl+s", "down", "enter")
	if got, want := file(), strings.ReplaceAll(work, "ConnectTimeout 5", "ConnectTimeout 7"); got != want {
		t.Errorf("status %q, file\n%s", m.status, got)
	}

	typed(m, "e")
	_, s := toOptions(t, m)
	typed(m, "enter", "ctrl+u", "enter", "enter", "ctrl+u", "esc")
	if s.text() != "" || !strings.Contains(screen(m), "2 options changed ▾") {
		t.Errorf("all are gone: %q\n%s", s.text(), screen(m))
	}
	typed(m, "ctrl+s", "down", "enter")
	if got := file(); got != manyHosts {
		t.Errorf("status %q, file\n%s", m.status, got)
	}

	// Where they differ, no key and no clipboard changes them. The rest can still change.
	work = strings.Replace(manyHosts, "  HostName web1", "  LogLevel ERROR\n  HostName web1", 1)
	if err := os.WriteFile(path, []byte(work), 0o600); err != nil {
		t.Fatal(err)
	}
	settle(m, press(m, "r"))
	typed(m, "e")
	_, s = toOptions(t, m)
	typed(m, "x", " ", "backspace")
	m.Update(tea.PasteMsg{Content: "IPQoS none"})
	if got := screen(m); s.text() != "" || !strings.Contains(got, "different values here") {
		t.Errorf("must stay locked: %q\n%s", s.text(), got)
	}
	option(t, m, "BatchMode")
	typed(m, " ")
	if got := screen(m); !regexp.MustCompile(`BatchMode +not set `).MatchString(got) {
		t.Errorf("not set is a change of its own:\n%s", got)
	}
	typed(m, " ", "ctrl+s", "down", "enter") // yes, saved from the open field
	if got := file(); strings.Count(got, "BatchMode yes") != 2 || strings.Count(got, "LogLevel ERROR") != 1 {
		t.Errorf("status %q, file\n%s", m.status, got)
	}
}
