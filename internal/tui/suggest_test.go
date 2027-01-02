package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/hostlist"
)

func fieldAt(t *testing.T, m *model, label string) *input {
	t.Helper()
	at := slices.IndexFunc(m.form.fields, func(in *input) bool { return in.label == label })
	if at < 0 {
		t.Fatalf("no field %q:\n%s", label, screen(m))
	}
	m.form.cursor = at
	return m.form.fields[at]
}

// Zellij keeps Ctrl+S, so a form also saves with Enter on its button, and with a click.
func TestSaveButton(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n", "web99.example.com", "up")
	if s := screen(m); !strings.Contains(s, "▌                  [ Save ]") || !strings.Contains(s, "Enter  save") {
		t.Errorf("the button is not selected:\n%s", s)
	}
	typed(m, "x", " ", "backspace") // no text
	typed(m, "enter")
	if m.form != nil || current(m) != "web99" {
		t.Fatalf("not saved:\n%s", screen(m))
	}

	typed(m, "n", "web98.example.com")
	for y, l := range strings.Split(screen(m), "\n") {
		if before, _, ok := strings.Cut(l, "[ Save ]"); ok {
			_, cmd := m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before) + 2, Y: y, Button: tea.MouseLeft})
			settle(m, cmd)
			break
		}
	}
	if m.form != nil || current(m) != "web98" {
		t.Errorf("a click does not save:\n%s", screen(m))
	}

	// Back from the question, there is still one button.
	typed(m, "a", "e", "tab", "deploy", "ctrl+s", "esc")
	if n := strings.Count(screen(m), "[ Save ]"); n != 1 {
		t.Errorf("%d buttons:\n%s", n, screen(m))
	}
	typed(m, "esc", "down", "enter")
	typed(m, ",")
	if strings.Contains(screen(m), "[ Save ]") {
		t.Error("the settings apply at once")
	}
}

func TestJumpHostDropdown(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n", "web99.example.com")
	jump := fieldAt(t, m, "Jump host")
	typed(m, "enter")
	if s := screen(m); m.form.drop == nil || !strings.Contains(s, "○ gate") || !strings.Contains(s, "○ direct") {
		t.Fatalf("no jump hosts:\n%s", s)
	}
	typed(m, "end", "enter")
	if jump.value() != "direct" || m.form.drop != nil {
		t.Errorf("value %q", jump.value())
	}
	typed(m, "enter")
	if s := screen(m); !strings.Contains(s, "◉ direct") || m.form.drop.cursor != 1 {
		t.Errorf("the current value is not selected:\n%s", s)
	}
	typed(m, "ctrl+u", "g") // typing narrows it down
	if items := m.form.dropItems(m.form.cursor); len(items) != 1 || items[0] != "gate" {
		t.Errorf("items %q", items)
	}
	typed(m, " ")
	if jump.value() != "gate" {
		t.Errorf("value %q", jump.value())
	}
	typed(m, "ctrl+u", "me@other:2222", "ctrl+s") // anything else is possible
	if m.form != nil && strings.Contains(m.form.err, "gate") {
		t.Errorf("error %q", m.form.err)
	}
}

func TestOwnJumpHostIsNotSuggested(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	if got := m.suggestJumps("gate"); got != nil {
		t.Errorf("suggests %q for itself", got)
	}
}

func TestSuggestionsInLists(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	l := hostlist.List{
		Networks:  []hostlist.Network{{Name: "corp"}},
		JumpHosts: []hostlist.JumpHost{{Name: "bastion", Address: "192.0.2.9"}},
		Hosts:     []hostlist.Host{{Name: "web7.example.com", Tags: []string{"SVC:seven"}}},
	}
	m.listHostForm(sharedList{}, l, nil, hostlist.Host{}, nil)
	for label, want := range map[string]string{"Jump host": "bastion", "Network": "corp", "Tags": "SVC:seven"} {
		if got := fieldAt(t, m, label).suggest(); !slices.Contains(got, want) {
			t.Errorf("%s: %q", label, got)
		}
	}
	m.listTunnelForm(sharedList{}, l, nil, hostlist.Tunnel{}, nil)
	if got := fieldAt(t, m, "Host").suggest(); !slices.Contains(got, "web7.example.com") || !slices.Contains(got, "db01") {
		t.Errorf("hosts %q", got)
	}
	m.listTunnelForm(sharedList{}, l, &hostlist.Tunnel{Name: "x"}, hostlist.Tunnel{}, nil)
	if got := fieldAt(t, m, "Host").suggest(); slices.Contains(got, "db01") {
		t.Errorf("a host that the list does not have: %q", got)
	}
}

func TestKeysInFolder(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"id_work", "id_work.pub", "id_work-cert.pub", "gone.pub", "config", "with space", "with space.pub"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := keysIn(dir); !slices.Equal(got, []string{"~/.ssh/id_work"}) {
		t.Errorf("keys %q", got)
	}
	if got := keysIn(filepath.Join(dir, "none")); got != nil {
		t.Errorf("keys %q", got)
	}
}

// Long dropdowns have the same keys as menus, and a low window shows the selected row.
func TestLongDropdown(t *testing.T) {
	m := start(t, 100, 15)
	values := make([]string, 20)
	for i := range values {
		values[i] = "value-" + string(rune('a'+i))
	}
	m.form = &form{fields: []*input{newInput("One", "", ""), newInput("Two", "", ""), newInput("Three", "", ""), {label: "Four", choices: values, dropdown: true}}, cursor: 3}
	typed(m, "enter")
	for _, c := range []struct {
		key  string
		code rune
		want int
	}{{"end", 0, 19}, {"pgup", tea.KeyPgUp, 13}, {"k", 0, 12}, {"j", 0, 13}, {"home", 0, 0}, {"pgdown", tea.KeyPgDown, 6}, {"G", 0, 19}, {"gg", 0, 0}} {
		if c.code != 0 {
			m.Update(tea.KeyPressMsg{Code: c.code})
		} else {
			press(m, c.key)
		}
		if m.form.drop.cursor != c.want {
			t.Errorf("%s leads to %d, not %d", c.key, m.form.drop.cursor, c.want)
		}
		if s := screen(m); !strings.Contains(s, values[c.want]) {
			t.Errorf("%s: %s is not visible:\n%s", c.key, values[c.want], s)
		}
	}
}

func TestPickSuggestionWithTheMouse(t *testing.T) {
	m := start(t, 100, 30)
	in := newInput("Network", "", "")
	in.one, in.dropdown, in.suggest = true, true, func() []string { return []string{"office", "lab"} }
	m.form = &form{fields: []*input{in, newInput("Two", "", "")}}
	typed(m, "enter")
	for y, line := range strings.Split(screen(m), "\n") {
		if before, _, ok := strings.Cut(line, "lab"); ok {
			m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft})
			break
		}
	}
	if in.value() != "lab" || m.form.drop != nil {
		t.Errorf("%q is chosen:\n%s", in.value(), screen(m))
	}
}

// In a shared list, its own hosts decide how a group is written, not the user's tags.
func TestSpellingInLists(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	if err := m.tags.Set([]string{"db01"}, []string{"ENV::prod"}); err != nil {
		t.Fatal(err)
	}
	old := hostlist.Host{Name: "web8.example.com", Tags: []string{"env::dev"}}
	l := hostlist.List{Hosts: []hostlist.Host{{Name: "web7.example.com", Tags: []string{"Env::test"}}, {Name: "web9.example.com", Tags: []string{"Env::prod"}}, old}}
	for text, want := range map[string]string{"env::dev": "env::dev", "ENV::staging": "Env::staging"} {
		var got []string
		m.listHostForm(sharedList{}, l, &old, old, func(c hostlist.Change) { got = c.New.Tags })
		in := fieldAt(t, m, "Tags")
		if all := in.suggest(); !slices.Contains(all, "Env::staging") || slices.Contains(all, "ENV::staging") {
			t.Errorf("suggestions: %q", all)
		}
		in.text = []rune(text)
		m.saveForm()
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%s becomes %q, want %s", text, got, want)
		}
	}
}
