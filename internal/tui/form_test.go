package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// realConfig starts the interface with a config that it can change.
func realConfig(t *testing.T, main, work string) (*model, string) {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	i18n.SetLanguage("en")
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	if main != "" {
		main = strings.ReplaceAll(main, "@DIR@", filepath.ToSlash(dir))
		if err := os.WriteFile(config, []byte(main), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if work != "" {
		if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.d", "10-work.conf"), []byte(work), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(context.Background(), config, sshconfig.Resolver{Config: config})
	m.control.Children = false
	m.openTags(filepath.Join(dir, "tags.json"))
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 34})
	settle(m, m.load(false))
	return m, dir
}

// settle runs commands until nothing is left to do.
func settle(m *model, cmd tea.Cmd) {
	for cmd != nil {
		msg := cmd()
		if _, ok := msg.(tea.QuitMsg); ok {
			return
		}
		_, cmd = m.Update(msg)
	}
}

func typed(m *model, keys ...string) {
	for _, k := range keys {
		settle(m, press(m, k))
	}
}

func screen(m *model) string { return ansi.Strip(m.render()) }

func hostNames(m *model) string {
	var out []string
	for _, h := range m.survey.Hosts {
		out = append(out, h.Name)
	}
	return strings.Join(out, " ")
}

const (
	mainText = "Include \"@DIR@/config.d/*\"\nMatch final all\n"
	workText = "Host gate\n  HostName 192.0.2.1\n\nHost db01 db01.example.com\n  HostName db01.example.com\n\nHost mgmt0[1-2]\n  User x\n\nHost *.example.com\n  ProxyJump gate\n"
)

func TestCreateEditDelete(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "n", "web01.example.com")
	s := screen(m)
	for _, want := range []string{"New host", "Host web01 web01.example.com", "00-ssc-hosts.conf", "gate"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing in\n%s", want, s)
		}
	}
	typed(m, "enter")
	if m.form != nil || current(m) != "web01" || m.statusBad {
		t.Fatalf("selected %q, status %q", current(m), m.status)
	}
	typed(m, "t", "n", "Env::Prod", "enter", "esc")
	typed(m, "e", "tab") // the short name
	m.form.fields[1].text, m.form.fields[1].pos = nil, 0
	typed(m, "www", "enter")
	if current(m) != "www" || len(m.tagsOf(m.visible(tabHosts)[m.cursor[tabHosts]])) != 1 {
		t.Errorf("selected %q, status %q", current(m), m.status)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "config.backup")); len(entries) != 1 {
		t.Errorf("%d backups", len(entries))
	}
	typed(m, "d", "enter") // the first choice is to cancel
	if !strings.Contains(hostNames(m), "www") {
		t.Error("deleted without a yes")
	}
	typed(m, "d", "down", "enter")
	if hostNames(m) != "db01 gate" {
		t.Errorf("hosts %q, status %q", hostNames(m), m.status)
	}
}

func TestFormErrorsAndCancel(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "n", "db01.example.com", "enter")
	if m.form == nil || !m.form.failed || !strings.Contains(screen(m), "exists already") {
		t.Fatalf("an existing host must be refused:\n%s", screen(m))
	}
	typed(m, "q") // a letter, not "quit"
	if m.form == nil || m.form.fields[0].value() != "db01.example.comq" {
		t.Error("letters belong to the field")
	}
	typed(m, "esc")
	if m.form != nil {
		t.Error("Esc must close the form")
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "config.d")); len(entries) != 1 {
		t.Error("nothing may be written")
	}
}

func TestFormMouse(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "3", "n")
	lines := strings.Split(screen(m), "\n")
	if len(lines) != 34 {
		t.Fatalf("%d lines", len(lines))
	}
	for y, l := range lines {
		if strings.Contains(l, "Key file") {
			m.Update(tea.MouseClickMsg{X: 5, Y: y, Button: tea.MouseLeft})
		}
	}
	if got := m.form.fields[m.form.cursor].label; got != "Key file" {
		t.Errorf("clicked field: %s", got)
	}
	x := strings.Index(lines[33], "Esc")
	m.Update(tea.MouseClickMsg{X: x, Y: 33, Button: tea.MouseLeft})
	if m.form != nil {
		t.Error("a click on Esc must close the form")
	}
}

func TestOtherForms(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "3", "n", "gate2.example.net", "tab", "tab", "tab", "tab", "tab", "*.example.net", "enter")
	if len(m.survey.Bastions) != 2 {
		t.Fatalf("bastions %+v, status %q\n%s", m.survey.Bastions, m.status, screen(m))
	}
	typed(m, "2", "n", "*.example.org", "tab", "gate2", "enter")
	if len(m.survey.Patterns) != 5 { // three of them old, one from the jump host
		t.Errorf("%d patterns, status %q", len(m.survey.Patterns), m.status)
	}
	typed(m, "1", "w", "enter", "8080", "tab", "localhost:80", "enter")
	if m.tab != tabTunnels || !strings.Contains(hostNames(m), "db01-8080") {
		t.Errorf("hosts %q, status %q", hostNames(m), m.status)
	}
	typed(m, "d", "down", "enter")
	if strings.Contains(hostNames(m), "db01-8080") {
		t.Errorf("status %q", m.status)
	}
	// The check offers to correct the pattern: as hosts, after a preview.
	typed(m, "0", "enter", "enter", "down", "enter")
	data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
	if !strings.Contains(string(data), "Host mgmt01 mgmt02\n") {
		t.Errorf("status %q, file\n%s", m.status, data)
	}
}

func TestSetupInTheInterface(t *testing.T) {
	m, _ := realConfig(t, "", "")
	if m.menu == nil || !strings.Contains(screen(m), "No SSH config found") {
		t.Fatalf("a config must be offered\n%s", screen(m))
	}
	typed(m, "down", "enter")
	if m.survey == nil || m.loadErr != nil {
		t.Fatalf("status %q, error %v", m.status, m.loadErr)
	}
	typed(m, "n", "web.example.com", "enter")
	if hostNames(m) != "web" {
		t.Errorf("hosts %q", hostNames(m))
	}

	m, _ = realConfig(t, "", "")
	typed(m, "esc")
	if m.loadErr == nil {
		t.Error("without a config ssc has to end")
	}

	m, dir := realConfig(t, "Host x\n  User y\n", "")
	typed(m, "n", "down", "enter", "n")
	data, _ := os.ReadFile(filepath.Join(dir, "config"))
	if m.form == nil || !strings.HasPrefix(string(data), "Include ") {
		t.Errorf("status %q, file\n%s", m.status, data)
	}
}

// Terminals report the backspace key in different ways.
func TestBackspace(t *testing.T) {
	keys := map[string]tea.KeyPressMsg{
		"plain":     {Code: tea.KeyBackspace},
		"shift":     {Code: tea.KeyBackspace, Mod: tea.ModShift},
		"control-h": {Code: 'h', Mod: tea.ModCtrl},
		"with text": {Code: tea.KeyBackspace, Text: "\x7f"},
	}
	for name, key := range keys {
		m := start(t, 120, 20)
		press(m, "t", "n", "abc")
		m.Update(key)
		if got := m.prompt.value(); got != "ab" {
			t.Errorf("%s: the tag is %q", name, got)
		}
		press(m, "esc", "s", "abc")
		m.Update(key)
		if m.query != "ab" {
			t.Errorf("%s: the search is %q", name, m.query)
		}
		in := newInput("", "", "abc")
		if in.key(key, key.String()); in.value() != "ab" {
			t.Errorf("%s: the field is %q", name, in.value())
		}
	}
	in := newInput("", "", "web01.example")
	word := tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModAlt}
	if in.key(word, word.String()); in.value() != "web01." {
		t.Errorf("Alt deletes a word, got %q", in.value())
	}
}

func TestPromptInNarrowWindow(t *testing.T) {
	m := start(t, 50, 20)
	press(m, "t", "n", "a-rather-long-tag-name-that-does-not-fit-here")
	if line := ansi.Strip(m.renderStatus()); !strings.Contains(line, "fit-here") || ansi.StringWidth(line) > 50 {
		t.Errorf("the end must be visible: %q", line)
	}
	press(m, "backspace")
	if line := ansi.Strip(m.renderStatus()); !strings.Contains(line, "fit-her ") {
		t.Errorf("the change must be visible: %q", line)
	}
}

func TestSwitches(t *testing.T) {
	work := strings.Replace(workText, "  HostName db01.example.com\n", "  HostName db01.example.com\n  forwardagent=yes\n  Compression yes\n  ServerAliveInterval 7\n  LogLevel ERROR\n", 1)
	m, dir := realConfig(t, mainText, work)
	typed(m, "e")
	field := func(label string) *input {
		t.Helper()
		for i, in := range m.form.fields {
			if in.label == label {
				m.form.cursor = i
				return in
			}
		}
		t.Fatalf("no field %s", label)
		return nil
	}
	if in := field("ServerAliveInterval"); in.choices[in.chosen] != "7" {
		t.Errorf("a value of its own must stay: %+v", in)
	}
	if got := field("Further options").value(); got != "LogLevel ERROR" {
		t.Errorf("further options: %q", got)
	}
	if in := field("IdentitiesOnly"); in.chosen != 0 || in.hint != "no" {
		t.Errorf("not set, and ssh says no: %+v", in)
	}
	typed(m, "right") // yes
	field("Compression")
	if s := screen(m); !strings.Contains(s, "○ not set  ● yes  ○ no") || !strings.Contains(s, "slow lines") {
		t.Errorf("screen:\n%s", s)
	}
	settle(m, press(m, "backspace")) // not set
	typed(m, "enter")
	data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
	want := strings.Replace(work, "  Compression yes\n", "", 1)
	want = strings.Replace(want, "  LogLevel ERROR\n", "  LogLevel ERROR\n  IdentitiesOnly yes\n", 1)
	if string(data) != want {
		t.Errorf("status %q, file\n%s", m.status, data)
	}

	// The same option twice is a mistake.
	typed(m, "e")
	field("Further options").insert("; IdentitiesOnly no")
	typed(m, "enter")
	if m.form == nil || !strings.Contains(m.form.err, "IdentitiesOnly") {
		t.Error("the option is set twice")
	}

	// With the mouse.
	typed(m, "esc", "n", "web01.example.com")
	for y, l := range strings.Split(screen(m), "\n") {
		if before, _, ok := strings.Cut(l, "○ yes"); ok && strings.Contains(l, "ForwardAgent ") {
			_, cmd := m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before) + 2, Y: y, Button: tea.MouseLeft})
			settle(m, cmd)
			break
		}
	}
	if s := screen(m); !strings.Contains(s, "  ForwardAgent yes") || !strings.Contains(s, "administrators") {
		t.Errorf("the click must turn it on and show the risk:\n%s", s)
	}
}
