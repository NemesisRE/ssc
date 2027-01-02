package tui

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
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
	m.panes = func() []panes.Place { return nil } // no test opens windows
	m.openTags(filepath.Join(dir, "tags.json"))
	m.openFavorites(filepath.Join(dir, "favorites.json"))
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 34})
	settle(m, m.load(false))
	return m, dir
}

// settle runs commands until nothing is left to do.
func settle(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.QuitMsg:
	case tea.BatchMsg:
		for _, c := range msg {
			settle(m, c)
		}
	default:
		_, next := m.Update(msg)
		settle(m, next)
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
	typed(m, "ctrl+s")
	if m.form != nil || current(m) != "web01" || m.statusBad {
		t.Fatalf("selected %q, status %q", current(m), m.status)
	}
	typed(m, "t", "n", "Env::Prod", "enter", "esc")
	typed(m, "e")
	if s := screen(m); strings.Contains(s, " ⋮ ") || !strings.Contains(s, "Host web01 web01.example.com") {
		t.Errorf("nothing to compare yet:\n%s", s)
	}
	typed(m, "tab") // the short name
	m.form.fields[1].text, m.form.fields[1].pos = nil, 0
	typed(m, "www")
	if s := screen(m); !strings.Contains(s, "│Host web01 web01.example.com") || !strings.Contains(s, "│Host www web01.example.com") {
		t.Errorf("the entry before and after is missing:\n%s", s)
	}
	typed(m, "ctrl+s")
	if current(m) != "www" || len(m.tagsOf(m.visible(tabHosts)[m.cursor[tabHosts]])) != 1 {
		t.Errorf("selected %q, status %q", current(m), m.status)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "config.backup")); len(entries) != 2 { // the first one is empty
		t.Errorf("%d backups", len(entries))
	}
	typed(m, "D", "enter") // the first choice is to cancel
	if !strings.Contains(hostNames(m), "www") {
		t.Error("deleted without a yes")
	}
	typed(m, "D", "down", "enter")
	if hostNames(m) != "db01 gate" {
		t.Errorf("hosts %q, status %q", hostNames(m), m.status)
	}
}

func TestFormErrorsAndCancel(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "n", "db01.example.com", "ctrl+s")
	if m.form == nil || !m.form.failed || !strings.Contains(screen(m), "exists already") {
		t.Fatalf("an existing host must be refused:\n%s", screen(m))
	}
	typed(m, "q") // a letter, not "quit"
	if m.form == nil || m.form.fields[0].value() != "db01.example.comq" {
		t.Error("letters belong to the field")
	}
	typed(m, "esc", "down", "enter")
	if m.form != nil {
		t.Error("Discard must close the form")
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "config.d")); len(entries) != 1 {
		t.Error("nothing may be written")
	}
}

func TestFormMouse(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "2", "n")
	lines := strings.Split(screen(m), "\n")
	if len(lines) != 34 {
		t.Fatalf("%d lines", len(lines))
	}
	for y, l := range lines {
		if strings.Contains(l, "Key file") {
			m.Update(tea.MouseClickMsg{X: m.width / 2, Y: y, Button: tea.MouseLeft})
		}
	}
	if got := m.form.fields[m.form.cursor].label; got != "Key file" {
		t.Errorf("clicked field: %s", got)
	}
	before, _, _ := strings.Cut(lines[33], "Esc")
	x := ansi.StringWidth(before)
	m.Update(tea.MouseClickMsg{X: x, Y: 33, Button: tea.MouseLeft})
	if m.form != nil {
		t.Error("a click on Esc must close the form")
	}
}

func TestExamples(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n")
	field := func() *input { return m.form.fields[m.form.cursor] }
	last := func() string { lines := strings.Split(screen(m), "\n"); return lines[len(lines)-1] }
	if !strings.Contains(last(), "→  take over") {
		t.Errorf("no key for the example: %s", last())
	}
	typed(m, "right")
	if got := field().value(); got != "web03.example.com" || field().pos != len(got) || m.form.preview == nil {
		t.Errorf("→ took %q, preview %v", got, m.form.preview)
	}
	if strings.Contains(last(), "→") {
		t.Errorf("a filled field offers nothing: %s", last())
	}
	typed(m, "left", "right")
	if got := field().value(); got != "web03.example.com" {
		t.Errorf("→ in a text only moves: %q", got)
	}
	typed(m, "tab") // the suggested short name is a value too
	if typed(m, "right"); field().value() != "web03" {
		t.Errorf("short name: %q", field().value())
	}
	for field().label != "Key file" {
		typed(m, "tab")
	}
	if typed(m, "right"); field().value() != "" || strings.Contains(last(), "→") {
		t.Errorf("an explanation is not a value: %q, %s", field().value(), last())
	}

	// The same with the mouse.
	for field().label != "Port" {
		typed(m, "tab")
	}
	before, _, _ := strings.Cut(last(), "→")
	x := ansi.StringWidth(before)
	m.Update(tea.MouseClickMsg{X: x, Y: m.height - 1, Button: tea.MouseLeft})
	if field().value() != "22" {
		t.Errorf("a click on the key took %q", field().value())
	}
}

func TestOtherForms(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "2", "n", "gate2.example.net", "tab", "tab", "tab", "tab", "tab", "tab", "*.example.net", "ctrl+s")
	if len(m.survey.Bastions) != 2 {
		t.Fatalf("bastions %+v, status %q\n%s", m.survey.Bastions, m.status, screen(m))
	}
	typed(m, "4", "n", "*.example.org", "tab", "gate2", "ctrl+s")
	if len(m.survey.Patterns) != 5 { // three of them old, one from the jump host
		t.Errorf("%d patterns, status %q", len(m.survey.Patterns), m.status)
	}
	typed(m, "1", "T", "enter", "8080", "tab", "localhost:80", "ctrl+s")
	if m.tab != tabTunnels || !strings.Contains(hostNames(m), "db01-8080") {
		t.Errorf("hosts %q, status %q", hostNames(m), m.status)
	}
	typed(m, "e", "up", "up", "ctrl+u", "shop", "ctrl+s")
	if h, ok := m.selected(); !ok || m.survey.Hosts[m.tunnels()[h]].Name != "shop" || strings.Contains(hostNames(m), "db01-8080") {
		t.Errorf("hosts %q, status %q", hostNames(m), m.status)
	}
	typed(m, "e", "up", "up", "ctrl+u", "db01", "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "exists already") {
		t.Errorf("a name that is taken, status %q", m.status)
	}
	typed(m, "esc", "down", "enter")
	typed(m, "D", "down", "enter")
	if strings.Contains(hostNames(m), "shop") {
		t.Errorf("status %q", m.status)
	}
	// The check offers to correct the pattern: as hosts, after a preview.
	typed(m, "0", "enter", "enter", "down", "enter")
	data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
	if !strings.Contains(string(data), "Host mgmt01 mgmt02\n") {
		t.Errorf("status %q, file\n%s", m.status, data)
	}
}

// Entries that stand for more than one thing.
func TestSharedEntries(t *testing.T) {
	m, dir := realConfig(t, mainText, `Host gate
  HostName 192.0.2.1
  LocalForward 8080 localhost:80
  RemoteForward 9090 localhost:90
Host a.example.org b.example.org
  User both
Host *.example.org
  Compression yes
`)
	file := func() string {
		data, err := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// Two machines have one entry: the names stay, the user is new for both.
	m.selectHost("b.example.org")
	typed(m, "e")
	if m.form == nil {
		t.Fatalf("status %q", m.status)
	}
	at := slices.IndexFunc(m.form.fields, func(f *input) bool { return f.label == "User" })
	for range at - m.form.cursor {
		typed(m, "tab")
	}
	typed(m, "ctrl+u", "new", "ctrl+s")
	if m.form != nil || current(m) != "b.example.org" || !strings.Contains(file(), "Host a.example.org b.example.org\n  User new\n") {
		t.Fatalf("status %q, selected %q\n%s\n%s", m.status, current(m), file(), screen(m))
	}

	// A host with two forwards: only the chosen one changes or goes.
	typed(m, "3")
	m.open.tunnels = map[string]bool{"gate": true}
	if typed(m, "D"); m.menu != nil || !strings.Contains(m.status, "is running") {
		t.Errorf("a tunnel that runs must not change, status %q", m.status)
	}
	m.open.tunnels = nil
	typed(m, "e")
	pickItem(t, m, "RemoteForward 9090 localhost:90")
	if s := screen(m); m.form == nil || !strings.Contains(s, "Port on the target") {
		t.Errorf("a remote forward opens its port over there:\n%s", s)
	}
	typed(m, "ctrl+u", "9091", "ctrl+s")
	typed(m, "D")
	pickItem(t, m, "LocalForward 8080 localhost:80")
	pickItem(t, m, "Delete")
	if !strings.HasPrefix(file(), "Host gate\n  HostName 192.0.2.1\n  RemoteForward 9091 localhost:90\nHost a") {
		t.Errorf("status %q, file\n%s", m.status, file())
	}

	// A pattern.
	typed(m, "4")
	m.cursor[tabPatterns] = slices.IndexFunc(m.survey.Patterns, func(b sshconfig.Block) bool { return b.Patterns[0] == "*.example.org" })
	typed(m, "e", "tab", "gate", "ctrl+s")
	if !strings.Contains(file(), "Host *.example.org\n  Compression yes\n  ProxyJump gate\n") {
		t.Errorf("status %q, file\n%s", m.status, file())
	}
	typed(m, "D", "enter")
	if !strings.Contains(file(), "Host *.example.org") {
		t.Error("deleted without a yes")
	}
	typed(m, "D")
	pickItem(t, m, "Delete")
	if strings.Contains(file(), "*.example.org") || !strings.Contains(file(), "User new") {
		t.Errorf("status %q, file\n%s", m.status, file())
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
	typed(m, "n", "web.example.com", "ctrl+s")
	if hostNames(m) != "web" {
		t.Errorf("hosts %q", hostNames(m))
	}

	m, _ = realConfig(t, "", "")
	if typed(m, "esc"); m.menu == nil || m.loadErr != nil {
		t.Error("Esc must not end ssc")
	}
	if typed(m, "enter"); m.loadErr == nil {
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
		press(m, "esc", "esc", "s", "abc") // the question, then the menu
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
	if line := ansi.Strip(draw.Render(m.bottom().pieces, m.width)); !strings.Contains(line, "fit-here") || ansi.StringWidth(line) > 50 {
		t.Errorf("the end must be visible: %q", line)
	}
	press(m, "backspace")
	if line := ansi.Strip(draw.Render(m.bottom().pieces, m.width)); !strings.Contains(line, "fit-her ") {
		t.Errorf("the change must be visible: %q", line)
	}
}

// option opens the dropdown with the yes/no options and goes to one of them.
func option(t *testing.T, m *model, label string) *input {
	t.Helper()
	m.closeDrop(false)
	m.form.cursor = slices.IndexFunc(m.form.fields, func(in *input) bool { return in.group != nil })
	press(m, "enter")
	for i, in := range m.form.fields[m.form.cursor].group {
		if in.label == label {
			m.moveDrop(i)
			return in
		}
	}
	t.Fatalf("no option %s", label)
	return nil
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
	if in := option(t, m, "IdentitiesOnly"); in.chosen != 0 || in.hint != "no" {
		t.Errorf("not set, and ssh says no: %+v", in)
	}
	typed(m, "right") // yes
	option(t, m, "Compression")
	if s := screen(m); !strings.Contains(s, "3 options set ▴") || !strings.Contains(s, "slow lines") {
		t.Errorf("screen:\n%s", s)
	}
	settle(m, press(m, "backspace")) // not set
	typed(m, "ctrl+s")
	data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
	want := strings.Replace(work, "  Compression yes\n", "", 1)
	want = strings.Replace(want, "  LogLevel ERROR\n", "  LogLevel ERROR\n  IdentitiesOnly yes\n", 1)
	if string(data) != want {
		t.Errorf("status %q, file\n%s", m.status, data)
	}

	// The same option twice is a mistake.
	typed(m, "e")
	field("Further options")
	typed(m, "IdentitiesOnly no", "esc")
	typed(m, "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "IdentitiesOnly") {
		t.Error("the option is set twice")
	}

	// With the mouse.
	typed(m, "esc", "down", "enter", "n", "web01.example.com")
	option(t, m, "ForwardAgent")
	for y, l := range strings.Split(screen(m), "\n") {
		if before, _, ok := strings.Cut(l, "ForwardAgent "); ok {
			_, cmd := m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before) + 2, Y: y, Button: tea.MouseLeft})
			settle(m, cmd)
			break
		}
	}
	if s := screen(m); !strings.Contains(s, "1 option set") || !strings.Contains(s, "administrators") {
		t.Errorf("the click must turn it on and show the risk:\n%s", s)
	}
}

func TestImport(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.settings = filepath.Join(dir, "ssc.yaml")
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	m.knownHosts = write("known_hosts", "db01.example.com ssh-ed25519 A\nweb07.example.com ssh-ed25519 A\n192.0.2.9 ssh-ed25519 A\n|1|a=|b= ssh-ed25519 A\n")
	typed(m, "I")
	if s := screen(m); m.rowCount() != 2 || !strings.Contains(s, "▌· □ web07.example.com") || !strings.Contains(s, " · □ 192.0.2.9") {
		t.Fatalf("status %q, screen:\n%s", m.status, s)
	}
	if !strings.Contains(m.status, "2 new, 1 in your config already, 1 hashed") {
		t.Errorf("status %q", m.status)
	}

	// A wrong path keeps the prompt open.
	typed(m, "i", filepath.Join(dir, "nothing"), "enter")
	if m.prompt == nil || m.prompt.err == "" {
		t.Error("a missing file must be reported")
	}
	typed(m, "esc", "i", write("inventory", "[all]\nmail01.example.com\nnas ansible_host=192.0.2.10\n"), "enter")
	if m.rowCount() != 4 || !strings.Contains(m.status, "4 new") {
		t.Errorf("%d rows, status %q", m.rowCount(), m.status)
	}
	if data, _ := os.ReadFile(m.settings); !strings.Contains(string(data), "ansible_inventory: ") {
		t.Errorf("the inventory must be remembered: %q", data)
	}

	answers(m, reach.Up, "web07.example.com", "mail01.example.com")
	settle(m, press(m, "s", "mail", "esc", "enter")) // Esc clears the search
	if m.menu == nil || !strings.Contains(m.menu.title, "2 hosts") {
		t.Fatalf("no question, status %q", m.status)
	}
	if strings.Contains(m.menu.title, "did not answer") {
		t.Errorf("all of them answer: %q", m.menu.title)
	}
	typed(m, "down", "enter")
	data, _ := os.ReadFile(filepath.Join(dir, "config.d", "00-ssc-hosts.conf"))
	for _, want := range []string{"Host mail01 mail01.example.com\n", "Host web07 web07.example.com\n"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%q is missing, status %q, file:\n%s", want, m.status, data)
		}
	}
	if m.rowCount() != 2 || !strings.Contains(m.status, "2 hosts created") {
		t.Errorf("the created hosts must leave the list, %d rows, status %q", m.rowCount(), m.status)
	}

	typed(m, "a", "a")
	if len(m.picked()) != 0 {
		t.Error("a must select all, then none")
	}
	typed(m, "enter")
	if m.menu != nil || !strings.Contains(m.status, "Nothing is selected") {
		t.Errorf("status %q", m.status)
	}
	settle(m, press(m, "a"))
	typed(m, "enter")
	if m.menu == nil || !strings.Contains(m.menu.title, "2 hosts") || !strings.Contains(m.menu.title, "2 of them did not answer") {
		t.Errorf("status %q", m.status)
	}
}

func TestReach(t *testing.T) {
	m, _ := realConfig(t, "Host a\n  HostName 192.0.2.1\nHost b\n  HostName 192.0.2.2\n  ProxyJump gate\nHost c\n  HostName 192.0.2.3\n  ProxyJump gate\nHost gate\n  HostName 192.0.2.9\n  ControlPath /tmp/none-%C\n", "")
	if !m.control.CanShare(m.survey.Bastions[0].Settings) {
		t.Fatal("the jump host must be shareable")
	}
	press(m, "down")
	if cmd := press(m, "p"); cmd != nil || m.status != "Connect gate first, with b." {
		t.Errorf("a jump host that may need a code must not be asked: %q", m.status)
	}

	// Without shared connections, only one host asks the jump host at first.
	m.survey.Bastions[0].Settings.ControlPath = ""
	m.reach = reachState{}
	press(m, "P")
	if len(m.reach.waiting) != 4 || m.status != "Checking hosts, 0 of 4 done …" {
		t.Errorf("waiting for %v, status %q", m.reach.waiting, m.status)
	}
	if press(m, "P") != nil {
		t.Error("a host must not be checked twice at once")
	}
	target := func(host string) string {
		i := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return h.Name == host })
		return reachTarget{name: host, settings: m.survey.Settings[i]}.target()
	}
	c := m.survey.Settings[slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return h.Name == "c" })]
	m.Update(reachMsg{host: "a", target: target("a"), result: reach.Result{State: reach.Up, Server: "OpenSSH_9.6"}})
	m.Update(reachMsg{host: "gate", target: target("gate"), result: reach.Result{State: reach.Down, Err: reach.ErrNoAnswer}})
	_, cmd := m.Update(reachMsg{
		host: "b", target: target("b"), result: reach.Result{Err: errors.New("Permission denied")},
		rest: []reachTarget{{name: "c", settings: c}},
	})
	if cmd != nil || m.status != "1 reachable, 1 not, 2 unknown" {
		t.Errorf("status %q", m.status)
	}
	if s := screen(m); !strings.Contains(s, "● a ") || !strings.Contains(s, "│   ○ gate ") || !strings.Contains(s, "Permission denied") {
		t.Errorf("screen:\n%s", s)
	}

	// A dead connection to the jump host says nothing about the host.
	press(m, "p")
	m.Update(reachMsg{host: "b", target: target("b"), result: reach.Result{Err: reach.ErrJumpSilent}})
	if !strings.Contains(m.status, "unknown") || !strings.Contains(m.status, "the jump host no longer answers") {
		t.Errorf("status %q", m.status)
	}
}

func TestAutoReach(t *testing.T) {
	m, dir := realConfig(t, "Host a\n  HostName 192.0.2.1\nHost a2\n  HostName 192.0.2.1\nHost b\n  HostName 192.0.2.2\n  ProxyJump gate\nHost c\n  HostName 192.0.2.3\n  ProxyJump open\nHost d\n  ProxyCommand nc %h %p\nHost gate\n  HostName 192.0.2.9\n  ControlPath /tmp/none-%C\nHost open\n  HostName 192.0.2.10\n", "")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	due := func() string {
		var names []string
		for _, t := range m.dueForReach() {
			names = append(names, t.name)
		}
		return strings.Join(names, " ")
	}
	if m.autoReach() != nil {
		t.Error("nothing may run without a place for the results")
	}
	m.reach.file = filepath.Join(dir, "checks.json")
	// a2 is the same server as a. b and c need a login, and d is unknown.
	if got := due(); got != "a gate open" {
		t.Fatalf("due: %q", got)
	}
	off := false
	if m.own.CheckReachability = &off; m.autoReach() != nil {
		t.Error("it must be possible to turn it off")
	}
	m.own.CheckReachability = nil
	m.open.bastions = map[string]bool{"gate": true, "open": true}
	if got := due(); got != "a b gate open" {
		t.Fatalf("with a connected jump host: %q", got)
	}
	if m.autoReach() == nil || len(m.reach.auto) != autoReachAtOnce || due() != "open" {
		t.Fatalf("running %v, due %q", m.reach.auto, due())
	}
	if m.autoReach() != nil {
		t.Error("too many at once")
	}
	m.status = "before"
	m.own.CheckReachability = &off // starts nothing new, but takes the results
	for target := range maps.Clone(m.reach.auto) {
		result := reach.Result{State: reach.Up, Server: "OpenSSH_9.6"}
		if strings.HasPrefix(target, "192.0.2.2 ") {
			result = reach.Result{Err: errors.New("no connection")}
		}
		m.Update(reachMsg{target: target, result: result, auto: true})
	}
	if s := screen(m); m.status != "before" || !strings.Contains(s, "● gate ") || !strings.Contains(s, "● a2 ") || !strings.Contains(s, "· b ") {
		t.Errorf("status %q, screen:\n%s", m.status, s)
	}

	// The next start knows the results. After a while they are checked again.
	file := m.reach.file
	m.reach = reachState{file: file}
	m.readChecks()
	if got := due(); got != "b open" {
		t.Errorf("after a restart: %q", got)
	}
	now = now.Add(autoReachEvery)
	if got := due(); got != "a b gate open" {
		t.Errorf("later: %q", got)
	}

	// The history knows when a host that is down has last answered.
	m.own.CheckReachability, m.reach.auto = &off, map[string]bool{}
	m.reach.history = filepath.Join(dir, "reachability.jsonl")
	m.selectHost("a")
	answered := now.In(time.Local).Format("2006-01-02 15:04")
	m.Update(reachMsg{target: m.hostTargets(0)[0].target(), result: reach.Result{State: reach.Up, Server: "x"}, auto: true})
	now = now.Add(48 * time.Hour)
	for i := range m.survey.Hosts {
		result := reach.Result{State: reach.Up, Server: "x"}
		if m.hostTargets(i)[0].target() == m.hostTargets(0)[0].target() {
			result = reach.Result{State: reach.Down, Err: reach.ErrNoAnswer}
		}
		m.Update(reachMsg{target: m.hostTargets(i)[0].target(), result: result, auto: true})
	}
	m.selectHost(m.survey.Hosts[0].Name)
	if s := screen(m); !strings.Contains(s, "last answered "+answered) {
		t.Errorf("no last answer %s:\n%s", answered, s)
	}
}

func TestKeysMenu(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 60})
	typed(m, "?")
	s := screen(m)
	for _, want := range []string{"In this view: Hosts", "jump host on or off", "Everywhere", "Views", "1           Hosts", "6           Networks (VPN, LAN)", "0           Messages", "7           Shared lists", "Move", "between the two columns"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing:\n%s", want, s)
		}
	}
	for _, key := range []string{"q", "?", "enter", "esc"} { // they do nothing else here
		if cmd := press(m, key); m.menu != nil || cmd != nil {
			t.Errorf("%s must only close the list", key)
		}
		typed(m, "?")
	}
	typed(m, "esc")
	typed(m, "?", "t")
	if m.menu == nil || m.menu.title == "Keys" {
		t.Error("t must open the tags")
	}
	typed(m, "esc", "4", "?")
	if s := screen(m); !strings.Contains(s, "In this view: Patterns") || strings.Contains(s, "jump host on or off") {
		t.Errorf("the keys of another view:\n%s", s)
	}
	typed(m, "esc", "s", "?")
	if m.menu != nil || m.query != "?" {
		t.Error("? is text in the search")
	}

	// In a small window, the last keys can be reached by scrolling.
	typed(m, "esc", "1")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	typed(m, "?")
	if s := screen(m); !strings.Contains(s, "In this view: Hosts") {
		t.Errorf("the list must begin at its top:\n%s", s)
	}
	typed(m, "end")
	if s := screen(m); !strings.Contains(s, "one step back: ") {
		t.Errorf("the end is missing:\n%s", s)
	}
}

func TestKeysMenuRunsTheMarkedKey(t *testing.T) {
	for _, width := range []int{80, 130} { // with one and with two columns
		m, _ := realConfig(t, mainText, workText)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 60})
		typed(m, "?", "down", "down") // after Enter
		if s := screen(m); !strings.Contains(s, "▌  f ") || !strings.Contains(s, "Enter  run") {
			t.Fatalf("the filter is not marked:\n%s", s)
		}
		if typed(m, "enter"); m.menu == nil || m.menu.title != "Filter" {
			t.Errorf("Enter must open the filter:\n%s", screen(m))
		}
		typed(m, "esc", "?", "end") // it only says how to move, so Enter closes the overview
		if s := screen(m); !strings.Contains(s, "▌  Esc ") || strings.Contains(s, "Enter  run") {
			t.Errorf("wrong mark at the end:\n%s", s)
		}
		if typed(m, "enter"); m.menu != nil {
			t.Error("Enter must close the overview")
		}
		typed(m, "?")
		for y, l := range strings.Split(screen(m), "\n") {
			if before, _, ok := strings.Cut(l, "settings"); ok {
				m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft})
				break
			}
		}
		if m.form == nil {
			t.Errorf("a click must open the settings:\n%s", screen(m))
		}
	}

	// Sideways goes to the other column, and not onto a title.
	m, _ := realConfig(t, mainText, workText)
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 60})
	typed(m, "?", "down", "right")
	if s := screen(m); !strings.Contains(s, "▌  q ") {
		t.Errorf("the other column has no mark:\n%s", s)
	}
	if typed(m, "left", "left"); !strings.Contains(screen(m), "▌  Enter ") {
		t.Errorf("the first column has no mark:\n%s", screen(m))
	}
	// Next to a title, the entry above it gets the mark.
	line := func(text string) string {
		for l := range strings.SplitSeq(screen(m), "\n") {
			if strings.Contains(l, text) {
				return l
			}
		}
		return ""
	}
	for n := 0; n < 40 && !strings.Contains(line("    Views "), "│ ▌  "); n++ {
		typed(m, "down")
	}
	if typed(m, "right"); !strings.Contains(line("look for a new version"), "▌  U ") {
		t.Errorf("wrong mark next to a title:\n%s", screen(m))
	}
	before := screen(m)
	if typed(m, "right"); screen(m) != before {
		t.Errorf("there is no column further right:\n%s", screen(m))
	}
}

// Without room for the logo, its name and version are in the title, as far as they fit.
func TestKeysMenuTitle(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	for _, c := range []struct {
		width, height int
		version, want string
	}{
		{110, 30, "v1.2.3", "SSH Session Console v1.2.3 │"},
		{110, 30, "", "SSH Session Console │"},
		{60, 18, "v1.2.3", "SSH Session Console v1.2.3 │"},
		{minWidth, 18, "v1.2.3-0.20270101101914-8fe96fe117bc", "Keys"},
		{60, 18, "v1.2.3-0.20270101101914-8fe96fe117bc+a", "ssc v1.2.3-0.20270101101914-8fe96fe117bc+a │"},
		{120, 60, "v1.2.3", ""}, // beside the logo
	} {
		m.updates.build.Version = c.version
		m.Update(tea.WindowSizeMsg{Width: c.width, Height: c.height})
		typed(m, "?")
		title := ""
		for l := range strings.SplitSeq(screen(m), "\n") {
			if strings.Contains(l, "│ Keys ") {
				title = l
			}
		}
		if !strings.Contains(title, c.want) || c.want == "" && title != "" || c.want == "Keys" && strings.Contains(title, "ssc") {
			t.Errorf("%d cells, version %q: %q, want %q", c.width, c.version, title, c.want)
		}
		typed(m, "esc")
	}
}

// Only what is really cut off has dots at its end, not the spaces behind a short text.
func TestKeysMenuMarksOnlyCutTexts(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })
	m, _ := realConfig(t, mainText, workText)
	i18n.SetLanguage("de")
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 60})
	typed(m, "?", "down", "right") // q, whose mark goes over all of the column
	s := screen(m)
	for l := range strings.SplitSeq(s, "\n") {
		if short := strings.Contains(l, " beenden ") || strings.Contains(l, " Meldungen "); short && strings.Contains(l, "…") {
			t.Errorf("nothing is cut off here: %q", l)
		}
	}
	if !strings.Contains(s, "rückgängig gemachte Änd") || !strings.Contains(s, "…") {
		t.Errorf("the longest text has no dots:\n%s", s)
	}
}

func TestSearchKeys(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 50})
	typed(m, "?")
	before := m.menuBox(m.menu)
	for _, c := range []struct{ query, want string }{
		{"K", "K"}, {"1", "1"}, {"ssh login", "K"}, {"undo last", "Ctrl+Z"}, {"TUNNELS", "3"}, {"z", "z"}, {"Z", "Z"}, {"?", ""}, {"nonsense", ""},
	} {
		typed(m, "/", c.query)
		got := ""
		if it := m.menu.items[m.menu.cursor]; !it.heading {
			got = it.key
		}
		if got != c.want {
			t.Errorf("%q finds %q, want %q:\n%s", c.query, got, c.want, screen(m))
		}
		if b := m.menuBox(m.menu); b.x != before.x || b.y != before.y || b.width != before.width || b.rows+b.note != before.rows+before.note {
			t.Errorf("%q: the window has moved from %+v to %+v", c.query, before, b)
		}
		typed(m, "esc")
	}
	if typed(m, "/", "nonsense", "enter"); m.menu == nil || !strings.Contains(screen(m), "no key fits") {
		t.Errorf("Enter has nothing to run:\n%s", screen(m))
	}
	typed(m, "esc", "/", "half a page", "enter") // only to read
	if m.menu == nil || strings.Contains(screen(m), "Enter  run") {
		t.Errorf("Enter must not run a key that only moves:\n%s", screen(m))
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24}) // the text stays
	if s := screen(m); !strings.Contains(s, "half a page█") || !strings.Contains(s, "half a page up or down") {
		t.Errorf("the search is lost:\n%s", s)
	}
	if typed(m, "esc", "/", "view tunnels", "enter"); m.tab != tabTunnels || m.menu != nil {
		t.Errorf("tab %v:\n%s", m.tab, screen(m))
	}
	if typed(m, ":"); m.menu != nil || m.prompt != nil {
		t.Error(": has no meaning any more")
	}
}

func TestKeysMenuLogo(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })
	bigMarker, _, _ := strings.Cut(draw.LogoText(), "\n")
	var smallBuf strings.Builder
	for _, p := range draw.LogoIconLines()[0] {
		smallBuf.WriteString(p.Text)
	}
	smallMarker := smallBuf.String()

	sizes := []struct{ w, h int }{
		{80, 24},
		{120, 30},
		{120, 34},
		{120, 43},
		{120, 47},
		{120, 51},
		{200, 70},
	}
	for _, lang := range []string{"en", "de"} {
		for _, sz := range sizes {
			m, _ := realConfig(t, mainText, workText)
			i18n.SetLanguage(lang)
			m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
			typed(m, "?")
			if m.menu == nil {
				t.Fatalf("%s %dx%d: keys menu did not open", lang, sz.w, sz.h)
			}
			b := m.menuBox(m.menu)
			s := screen(m)
			hasBig := strings.Contains(s, bigMarker)
			hasSmall := strings.Contains(s, smallMarker)
			if (m.menu.title == "") != (hasBig || hasSmall) {
				t.Errorf("%s %dx%d: a title belongs there only without the logo:\n%s", lang, sz.w, sz.h, s)
			}
			if (hasBig || hasSmall) && b.note > 0 {
				t.Errorf("%s %dx%d: logo causes scrolling (note=%d):\n%s", lang, sz.w, sz.h, b.note, s)
			}
			if sz.w == 120 && sz.h == 51 && !hasBig {
				t.Errorf("%s %dx%d: expected big logo:\n%s", lang, sz.w, sz.h, s)
			}
			if sz.w == 80 && sz.h == 24 && (hasBig || hasSmall) {
				t.Errorf("%s %dx%d: keys alone do not fit, expected no logo:\n%s", lang, sz.w, sz.h, s)
			}
			// Check directly against the menu without logo header.
			keyCount := len(m.menu.items)
			for i, it := range m.menu.items {
				if draw.Width(it.pieces) == 0 {
					keyCount = len(m.menu.items) - i - 1
					break
				}
			}
			bare := *m.menu
			bare.items = m.menu.items[len(m.menu.items)-keyCount:]
			prev := m.menu
			m.menu = &bare
			bareBox := m.menuBox(&bare)
			m.menu = prev
			if bareBox.note > 0 && (hasBig || hasSmall) {
				t.Errorf("%s %dx%d: keys alone do not fit (note=%d) yet logo is shown:\n%s", lang, sz.w, sz.h, bareBox.note, s)
			}
			if !hasBig && !hasSmall && b.note == 0 {
				// Confirm German vs English logs never overflow silently when a logo is skipped.
				t.Logf("%s %dx%d: no logo (note=%d, bareNote=%d)", lang, sz.w, sz.h, b.note, bareBox.note)
			} else {
				t.Logf("%s %dx%d: big=%v small=%v note=%d bareNote=%d", lang, sz.w, sz.h, hasBig, hasSmall, b.note, bareBox.note)
			}
		}
	}

	// Resizing while the popover is open re-selects the logo live.
	steps := []struct {
		w, h      int
		wantBig   bool
		wantSmall bool
		wantNote  int
	}{
		{120, 51, true, false, 0},
		{120, 47, false, true, 0},
		{120, 43, false, false, 0},
		{80, 24, false, false, 1},
		{120, 51, true, false, 0},
	}
	for _, lang := range []string{"en", "de"} {
		m, _ := realConfig(t, mainText, workText)
		i18n.SetLanguage(lang)
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 51})
		typed(m, "?")
		for _, st := range steps {
			m.Update(tea.WindowSizeMsg{Width: st.w, Height: st.h})
			if m.menu == nil {
				t.Fatalf("%s resize %dx%d: keys menu closed", lang, st.w, st.h)
			}
			b := m.menuBox(m.menu)
			s := screen(m)
			hasBig := strings.Contains(s, bigMarker)
			hasSmall := strings.Contains(s, smallMarker)
			if hasBig != st.wantBig || hasSmall != st.wantSmall || b.note != st.wantNote {
				t.Errorf("%s resize %dx%d: got big=%v small=%v note=%d, want big=%v small=%v note=%d",
					lang, st.w, st.h, hasBig, hasSmall, b.note, st.wantBig, st.wantSmall, st.wantNote)
			}
		}
	}
}

func TestRowMenu(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "m")
	if m.menu == nil || m.menu.title != "db01" || !slices.ContainsFunc(m.menu.items, func(it menuItem) bool { return it.key == "p" && it.label == "check connection" }) || !strings.Contains(screen(m), " N       Network") {
		t.Fatalf("no menu for the row:\n%s", screen(m))
	}
	typed(m, "t") // the keys of the view work in the menu
	if m.menu == nil || m.menu.title == "db01" {
		t.Error("t must open the tags")
	}
	typed(m, "n", "esc")
	if m.menu == nil || m.menu.title == "db01" {
		t.Error("Esc must lead from the question back to the tags")
	}
	if typed(m, "esc"); m.menu == nil || m.menu.title != "db01" {
		t.Error("Esc must lead from the tags back to the menu of the row")
	}
	typed(m, "esc")

	// A right click near the edge selects the row, and the menu stays visible.
	y := m.layout().rows + 1
	m.Update(tea.MouseClickMsg{X: m.listWidth() - 2, Y: y, Button: tea.MouseRight})
	if m.menu == nil || m.menu.title != "gate" {
		t.Fatalf("a right click must open the menu of its row:\n%s", screen(m))
	}
	box := m.menuBox(m.menu)
	m.Update(tea.MouseClickMsg{X: box.x + 3, Y: box.y + 3, Button: tea.MouseLeft}) // the second item, edit
	if m.form == nil {
		t.Errorf("the click must edit the host:\n%s", screen(m))
	}
	typed(m, "esc", "esc")

	typed(m, "4", "down")
	if s := screen(m); !strings.Contains(s, "db01.example.com") {
		t.Errorf("the hosts of a pattern are missing:\n%s", s)
	}
	m.height = 40
	typed(m, "1", "up")
	if s := screen(m); !strings.Contains(s, "Patterns") || !strings.Contains(s, "ProxyJump Host *.example.com") {
		t.Errorf("the origin of a value is missing:\n%s", s)
	}
}

func TestAliases(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "n", "test.example.com", "tab", "tab", "test_example 192.0.2.7", "ctrl+s")
	h, _ := m.selectedHost()
	if m.form != nil || strings.Join(h.Names(), " ") != "test test_example test.example.com 192.0.2.7" {
		t.Fatalf("host %+v, screen:\n%s", h, screen(m))
	}
	typed(m, "s", "192.0.2.7")
	if m.rowCount() != 1 {
		t.Errorf("%d rows for the alias", m.rowCount())
	}
	typed(m, "esc", "esc")

	// The aliases can go along into a list.
	list := filepath.Join(dir, "hosts.yaml")
	m.lists.dir = filepath.Join(dir, "lists")
	m.settings = filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(list, []byte("version: 1\nhosts:\n  - name: old.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, list)
	toLists(m)
	typed(m, "down", "down", "enter", "down", "enter")
	leaveLists(m)
	m.selectHost("test")
	typed(m, "L")
	if m.form == nil || !strings.Contains(m.form.preview.Preview, "test_example 192.0.2.7") {
		t.Fatalf("status %q, screen:\n%s", m.status, screen(m))
	}
	i, _ := m.selected()
	if h, err := m.shared(i); err != nil || h.Aliases != nil {
		t.Errorf("many hosts at once must not take aliases along: %+v, %v", h, err)
	}
}

func TestSharedConnections(t *testing.T) {
	m, _ := realConfig(t, "Host web01\n  HostName 192.0.2.1\n  ProxyJump gate\nHost gate\n  HostName 192.0.2.9\n  User me\n  Port 2222\n", "")
	now := time.Date(2026, 1, 3, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	known := control.Known{Name: "gate", Settings: m.survey.Settings[0]}
	gate := control.Connection{Socket: "/run/b", Names: []string{"gate"}, Known: known, PID: 42, Since: now.Add(-26 * time.Hour)}
	dead := control.Connection{Socket: "/run/c", State: control.Dead, Since: now}
	m.Update(openMsg{turn: 99, shared: []control.Connection{gate, dead}})
	typed(m, "S")
	if s := screen(m); !strings.Contains(s, "me@192.0.2.9:2222") || !strings.Contains(s, "1 d 2 h") || !strings.Contains(s, "42") || !strings.Contains(s, "left over") {
		t.Errorf("screen:\n%s", s)
	}
	m.Update(openMsg{turn: 99, shared: []control.Connection{{Socket: "/run/b", State: control.Silent, Since: now}}})
	if s := screen(m); !strings.Contains(s, "does not answer") {
		t.Errorf("screen:\n%s", s)
	}
	m.Update(openMsg{turn: 99, shared: []control.Connection{gate, dead}})
	// The list changes by itself. The selection must stay with its connection.
	m.Update(openMsg{turn: 99, shared: []control.Connection{{Socket: "/run/a", Names: []string{"a"}}, gate, dead}})
	if c, _ := m.selectedConnection(); c.Socket != gate.Socket {
		t.Fatalf("selected %+v", c)
	}
	typed(m, "enter")
	if len(m.menu.items) != 3 || m.menu.cursor != 0 {
		t.Fatalf("menu %+v", m.menu)
	}
	typed(m, "down", "down", "enter")
	if s := screen(m); m.menu == nil || m.menu.cursor != 0 || !strings.Contains(s, "Really disconnect gate") || !strings.Contains(s, "web01") {
		t.Errorf("no question:\n%s", s)
	}
	typed(m, "esc", "esc", "down", "D")
	if s := screen(m); !strings.Contains(s, "Remove the file") || len(m.menu.items) != 4 {
		t.Errorf("a dead one can only be removed:\n%s", s)
	}
	typed(m, "esc")

	// Where ssh has no sockets, there are only the connections of ssc.
	list := held(m.survey, openMsg{bastions: map[string]bool{"gate": true}})
	if len(list) != 1 || list[0].Names[0] != "gate" {
		t.Fatalf("held %+v", list)
	}
	m.Update(openMsg{turn: 99, shared: list})
	typed(m, "enter")
	if len(m.menu.items) != 2 {
		t.Errorf("ssc cannot let its own connection run out: %+v", m.menu.items)
	}
}

func TestNoWayInCircles(t *testing.T) {
	m := start(t, 120, 30)
	m.survey.Bastions[0].Settings.ProxyJump = "relay"
	m.survey.Bastions = append(m.survey.Bastions, sshconfig.Bastion{Name: "relay", Dest: "relay", Settings: sshconfig.Settings{ProxyJump: "GATE"}})
	for what, cmd := range map[string]func() tea.Cmd{
		"connect":   func() tea.Cmd { return m.connect("db01") },
		"jump host": func() tea.Cmd { return m.toggleBastion(m.survey.Bastions[0]) },
		"tunnel":    func() tea.Cmd { return m.toggleTunnel("web01_example") },
	} {
		m.status = ""
		if cmd() != nil || !strings.Contains(m.status, "leads back to itself") {
			t.Errorf("%s: ssh would start itself without end, status %q", what, m.status)
		}
	}
	if m.connect("gate") == nil {
		t.Error("a host without a jump host must work")
	}
}

// A change goes on in the background. Whoever leaves ssc meanwhile must not get
// a config that nobody has checked.
func TestLeavingWaitsForAChange(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "n", "web01.example.com")
	save := m.saveForm()
	m.writing.mu.Lock() // as if another change was running
	done := make(chan tea.Msg)
	go func() { done <- save() }()
	select {
	case <-done:
		t.Fatal("two changes at once")
	case <-time.After(50 * time.Millisecond):
	}
	m.writing.mu.Unlock()
	if msg, ok := (<-done).(appliedMsg); !ok || msg.err != nil {
		t.Fatalf("not saved: %+v", msg)
	}

	var out strings.Builder
	m.writing.mu.Lock()
	m.writing.err = errors.New("ssh cannot use it")
	time.AfterFunc(50*time.Millisecond, m.writing.mu.Unlock)
	if err := m.writing.finish(&out); err == nil || out.Len() == 0 {
		t.Errorf("error %v, output %q", err, out.String())
	}
	late := make(chan tea.Msg, 1)
	go func() { late <- m.apply(&edit.Plan{}, func() string { return "" })() }()
	select {
	case <-late:
		t.Error("a change started after the end")
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := os.Stat(filepath.Join(dir, "config.d", "00-ssc-hosts.conf")); err != nil {
		t.Error(err)
	}
}

func TestFormsInNarrowWindow(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.Update(tea.WindowSizeMsg{Width: minWidth, Height: minHeight})
	for _, lang := range []string{"en", "de"} {
		i18n.SetLanguage(lang)
		for _, open := range []func() tea.Cmd{
			func() tea.Cmd { return m.hostForm(nil, false, "") },
			func() tea.Cmd { return m.hostForm(nil, true, "") },
			func() tea.Cmd { return m.patternForm(nil) },
			func() tea.Cmd {
				return m.tunnelForm(nil, nil, edit.Tunnel{Kind: sshconfig.LocalForward})
			},
		} {
			open()
			for range m.form.fields {
				typed(m, "a-long-name-that-does-not-fit.example.com")
				for l := range strings.SplitSeq(m.render(), "\n") {
					if w := ansi.StringWidth(l); w > minWidth {
						t.Errorf("%s: %d cells wide: %q", lang, w, ansi.Strip(l))
					}
				}
				typed(m, "tab")
			}
		}
	}
	i18n.SetLanguage("en")
}

func TestPathsBreakBetweenFolders(t *testing.T) {
	m := start(t, 100, 40)
	m.form = &form{title: "x", fields: []*input{newInput("a", "", "")}}
	for _, dir := range []string{"/very/long/", `C:\very\long\`} {
		for n := range 60 {
			m.form.info = "Entry in " + dir + strings.Repeat("x", n+20) + dir[len(dir)-1:] + "config.d" + dir[len(dir)-1:] + "00-ssc-hosts.conf:"
			lines, _, _ := m.formLines()
			if s := ansi.Strip(strings.Join(lines, "\n")); !strings.Contains(s, "00-ssc-hosts.conf:") {
				t.Fatalf("the file name is torn apart:\n%s", s)
			}
		}
	}
}

func TestYesNoOptions(t *testing.T) {
	notes := yesNoNotes()
	for _, o := range sshconfig.YesNo {
		if notes[o] == "" {
			t.Errorf("%s has no explanation", o)
		}
	}
	if len(notes) != len(sshconfig.YesNo) {
		t.Errorf("%d explanations for %d options", len(notes), len(sshconfig.YesNo))
	}

	// ssh refuses a config with an option that it does not know. What the file has stays.
	known := map[string]string{"forwardagent": "no", "compression": "no"}
	s := newSwitches("VisualHostKey yes", nil, known)
	var got []string
	for _, in := range s.fields[0].group {
		got = append(got, in.label)
	}
	if strings.Join(got, " ") != "ForwardAgent Compression VisualHostKey" {
		t.Errorf("offered: %q", got)
	}
}

// Keys and the mouse change an option, and the dropdown stays open for the next one.
func TestYesNoDropdown(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	typed(m, "e")
	m.form.cursor = slices.IndexFunc(m.form.fields, func(in *input) bool { return in.group != nil })
	typed(m, "x", "backspace", "right")
	m.Update(tea.PasteMsg{Content: "pasted"})
	if in := m.form.fields[m.form.cursor]; in.value() != "" || len(in.text) != 0 || m.form.dirty() || !strings.Contains(screen(m), "not set ▾") {
		t.Fatalf("the closed field takes no text: %q\n%s", in.value(), screen(m))
	}
	typed(m, " ")
	if m.form.drop == nil {
		t.Fatal("Space opens the dropdown")
	}
	batch := option(t, m, "BatchMode")
	if s := screen(m); batch.hint != "no" || !strings.Contains(s, "not set (no)") || !strings.Contains(s, "meant for scripts") {
		t.Errorf("value in effect and explanation are missing: %q\n%s", batch.hint, s)
	}
	if pubkey := option(t, m, "PubkeyAuthentication"); pubkey.hint != "yes" {
		t.Errorf("ssh -G says true, which is yes: %q", pubkey.hint)
	}
	option(t, m, "BatchMode")
	typed(m, " ", " ")
	if m.form.drop == nil || batch.choices[batch.chosen] != "no" {
		t.Errorf("twice Space is no: %+v", batch)
	}
	typed(m, "left", "enter")
	if s := screen(m); m.form == nil || m.form.drop != nil || !strings.Contains(s, "1 option set ▾") || !m.form.dirty() {
		t.Fatalf("Enter closes the dropdown and keeps the value:\n%s", s)
	}
	typed(m, "ctrl+s")
	if data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf")); !strings.Contains(string(data), "  BatchMode yes\n") {
		t.Errorf("status %q, file\n%s", m.status, data)
	}
}

// The values of all switches stand in columns, whatever the language calls them.
func TestChoicesAreInColumns(t *testing.T) {
	defer i18n.SetLanguage("en")
	for _, language := range []string{"en", "de"} {
		i18n.SetLanguage(language)
		for _, more := range []string{"", "ForwardAgent yes", "ServerAliveInterval 12345", "ForwardAgent /run/agent.sock"} {
			m := start(t, 130, 40)
			s := newSwitches(more, map[string]string{"compression": "no", "identitiesonly": "yes", "serveraliveinterval": "0"}, nil)
			m.form = &form{title: "x", fields: s.inputs}
			var columns []int
			for i, in := range s.inputs {
				x := 0
				for c, p := range m.choicePieces(i) {
					if c%3 == 0 { // a box, the text and a gap
						if c/3 == len(columns) {
							columns = append(columns, x)
						}
						if columns[c/3] != x {
							t.Errorf("%s, %q: value %d of %s begins at %d, above at %d", language, more, c/3, in.label, x, columns[c/3])
						}
					}
					x += ansi.StringWidth(p.Text)
				}
			}
		}
	}
}

func TestHostFormTagsAndNetwork(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)

	focusField := func(label string) {
		t.Helper()
		for i, f := range m.form.fields {
			if f.label == label {
				m.form.cursor = i
				return
			}
		}
		t.Fatalf("field %q not found in form", label)
	}

	// Edit db01: change only Tags and network.
	m.selectHost("db01")
	typed(m, "e")
	focusField("Tags")
	typed(m, "ENV::prod, ENV::dev")
	settle(m, m.replan())
	if m.form.err == "" {
		t.Fatal("expected scoped tag conflict error in hostForm")
	}
	typed(m, "ctrl+u", "ENV::prod, SVC:db")
	focusField("Network")
	typed(m, " ", "down", "enter") // none -> corp
	settle(m, m.replan())
	if m.form.err != "" {
		t.Fatalf("unexpected form error: %s", m.form.err)
	}
	typed(m, "ctrl+s")
	db01Names := []string{"db01", "db01.example.com"}
	if got := m.tags.Get(db01Names); !slices.Equal(got, []string{"ENV::prod", "SVC:db"}) {
		t.Fatalf("expected db01 tags [ENV::prod SVC:db], got %v", got)
	}
	if got := m.networks.store.HostNetwork(db01Names); got != "corp" {
		t.Fatalf("expected db01 network corp, got %q", got)
	}

	// Undo reverts Tags and network changes.
	if cmd := press(m, "ctrl+z"); cmd != nil {
		settle(m, cmd)
	}
	if got := m.tags.Get(db01Names); len(got) != 0 {
		t.Fatalf("expected Ctrl+Z to clear db01 tags, got %v", got)
	}
	if got := m.networks.store.HostNetwork(db01Names); got != "" {
		t.Fatalf("expected Ctrl+Z to clear db01 network, got %q", got)
	}

	// Create a new host with Tags and network.
	typed(m, "n", "web09.example.com")
	focusField("Tags")
	typed(m, "SVC:web")
	focusField("Network")
	typed(m, " ", "down", "enter") // none -> corp
	settle(m, m.replan())
	typed(m, "ctrl+s")
	if got := m.tags.Get([]string{"web09", "web09.example.com"}); !slices.Equal(got, []string{"SVC:web"}) {
		t.Fatalf("expected web09 tags [SVC:web], got %v", got)
	}
	if got := m.networks.store.HostNetwork([]string{"web09", "web09.example.com"}); got != "corp" {
		t.Fatalf("expected web09 network corp, got %q", got)
	}
}

func TestHostFormTagsAndNetworkEdgeCases(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)

	focusField := func(label string) {
		t.Helper()
		for i, f := range m.form.fields {
			if f.label == label {
				m.form.cursor = i
				return
			}
		}
		t.Fatalf("field %q not found in form", label)
	}

	// A stored network name missing from networks.yaml is preserved and preselected.
	db01Names := []string{"db01", "db01.example.com"}
	if err := m.networks.store.SetHostNetwork(db01Names, "legacy-network"); err != nil {
		t.Fatal(err)
	}
	m.selectHost("db01")
	typed(m, "e")
	focusField("Network")
	networkIn := m.form.fields[m.form.cursor]
	if networkIn.chosen == 0 || networkIn.choices[networkIn.chosen] != "legacy-network" {
		t.Fatalf("expected legacy-network selected, got chosen=%d choices=%v", networkIn.chosen, networkIn.choices)
	}
	typed(m, "esc")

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
	m.selectHost("db01")
	typed(m, "e")
	focusField("Tags")
	typed(m, "SVC:db")
	focusField("Network")
	typed(m, " ", "down", "enter") // none -> corp
	settle(m, m.replan())
	typed(m, "ctrl+s")
	if !strings.Contains(m.status, "The networks could not be saved") {
		t.Fatalf("expected network save error in status, got %q", m.status)
	}
}

func TestFormNetworkDropdown(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)
	m.networks.path = ""
	m.lists.combined.Networks = []hostlist.Network{
		{Name: "very-long-network-alpha"},
		{Name: "beta"},
		{Name: "gamma"},
		{Name: "delta"},
		{Name: "epsilon"},
		{Name: "zeta"},
		{Name: "eta"},
	}

	m.selectHost("db01")
	typed(m, "e")
	widthsWithNetwork := m.form.choiceWidths()
	var networkIdx int
	for i, f := range m.form.fields {
		if f.label == "Network" {
			networkIdx = i
			break
		}
	}
	// Long network names in a dropdown must not widen horizontal switch columns.
	if len(widthsWithNetwork) == 0 || widthsWithNetwork[0] >= len("very-long-network-alpha") {
		t.Fatalf("expected dropdown network excluded from choiceWidths, got %v", widthsWithNetwork)
	}
	m.form.cursor = networkIdx
	closed := ansi.Strip(screen(m))
	if !strings.Contains(closed, "automatic ▾") {
		t.Fatalf("expected compact closed network dropdown arrow:\n%s", closed)
	}

	// Open with Enter, scroll past dropMaxRows, and cancel with Esc.
	typed(m, "enter")
	if m.form.drop == nil || m.form.drop.field != networkIdx {
		t.Fatal("expected Enter to open network dropdown")
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "automatic ▴") || !strings.Contains(s, radioMark(true)+"automatic") || !strings.Contains(s, radioMark(false)+"corp") || strings.Contains(s, pickMark(true)+"automatic") || !strings.Contains(s, "↓") {
		t.Fatalf("expected open scrollable network dropdown with radio marks:\n%s", s)
	}
	for range 7 {
		typed(m, "down")
	}
	if m.form.drop.scroll == 0 {
		t.Fatal("expected dropdown to scroll past dropMaxRows")
	}
	for range 7 {
		typed(m, "up")
	}
	if m.form.drop.scroll != 0 || m.form.drop.cursor != 0 {
		t.Fatalf("expected dropdown to scroll back to top, got scroll=%d cursor=%d", m.form.drop.scroll, m.form.drop.cursor)
	}
	typed(m, "esc")
	if m.form == nil || m.form.drop != nil || m.form.fields[networkIdx].chosen != 0 {
		t.Fatalf("expected Esc to close dropdown without changing selection: form=%v drop=%v chosen=%d", m.form != nil, m.form.drop, m.form.fields[networkIdx].chosen)
	}

	// Select via keyboard (choices are sorted alphabetically after "automatic").
	typed(m, "enter", "down", "down", "enter")
	if m.form.drop != nil || m.form.fields[networkIdx].choices[m.form.fields[networkIdx].chosen] != "corp" {
		t.Fatalf("expected corp selected, got chosen=%d choices=%v", m.form.fields[networkIdx].chosen, m.form.fields[networkIdx].choices)
	}

	// Select via Space opening and mouse click on dropdown row ("automatic").
	typed(m, " ")
	clicked := false
	_, at, extra := m.formLines()
	left, top, _, _ := m.formArea()
	for _, z := range extra {
		if z.y == at[networkIdx]+1 {
			m.Update(tea.MouseClickMsg{X: left + z.from, Y: top + z.y, Button: tea.MouseLeft})
			clicked = true
			break
		}
	}
	if !clicked || m.form.drop != nil || m.form.fields[networkIdx].chosen != 0 {
		t.Fatalf("expected mouse click to select first network dropdown item: clicked=%v drop=%v chosen=%d", clicked, m.form.drop, m.form.fields[networkIdx].chosen)
	}

	// Open with Shift+Tab close, Space select inside dropdown, and clicking header to toggle.
	typed(m, "enter")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.form.drop != nil || m.form.cursor != networkIdx-1 {
		t.Fatalf("expected Shift+Tab to close dropdown and move cursor back: drop=%v cursor=%d", m.form.drop, m.form.cursor)
	}
	m.form.cursor = networkIdx
	typed(m, "enter", "down", " ")
	if m.form.drop != nil || m.form.fields[networkIdx].choices[m.form.fields[networkIdx].chosen] != "beta" {
		t.Fatalf("expected Space inside choice dropdown to select beta: drop=%v chosen=%d", m.form.drop, m.form.fields[networkIdx].chosen)
	}
	_, at, extra = m.formLines()
	left, top, _, _ = m.formArea()
	for _, z := range extra {
		if z.y == at[networkIdx] {
			m.Update(tea.MouseClickMsg{X: left + z.from, Y: top + z.y, Button: tea.MouseLeft})
			if m.form.drop == nil || m.form.drop.field != networkIdx {
				t.Fatal("expected click on choice dropdown header to open it")
			}
			_, atOpen, extraOpen := m.formLines()
			for _, zo := range extraOpen {
				if zo.y == atOpen[networkIdx] {
					m.Update(tea.MouseClickMsg{X: left + zo.from, Y: top + zo.y, Button: tea.MouseLeft})
					break
				}
			}
			if m.form.drop != nil {
				t.Fatal("expected second click on choice dropdown header to close it")
			}
			break
		}
	}
	// Defensive no-op guards on openDrop/moveDrop.
	m.openDrop(-1)
	m.moveDrop(0)
	m.moveDrop(1)
	m.openDrop(0)
	m.form.drop = &formDrop{field: 0}
	m.moveDrop(1)
	m.form.drop = &formDrop{field: networkIdx, cursor: 0}
	m.moveDrop(-1)
	m.form.drop = nil

	// Ctrl+S saves even while a dropdown is open.
	typed(m, "enter", "down", "down", "enter", "enter", "ctrl+s")
	if m.form != nil {
		t.Fatalf("expected Ctrl+S to save and close form even with dropdown open, status=%q", m.status)
	}
}

func TestFormTagAutocompleteAndDropdown(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.selectHost("db01")
	typed(m, "e")
	var tagsIdx int
	for i, f := range m.form.fields {
		if f.label == "Tags" {
			tagsIdx = i
			break
		}
	}
	m.form.cursor = tagsIdx
	tagsIn := m.form.fields[tagsIdx]

	// Defensive no-op guards on empty/locked/plain fields.
	tagsIn.applyCompletion()
	if tagsIn.value() != "" {
		t.Fatalf("applyCompletion with no match should keep value empty, got %q", tagsIn.value())
	}
	if got := (&input{locked: true, suggest: tagsIn.suggest}).hasDropdown(); got {
		t.Fatal("locked field should not report hasDropdown")
	}
	if got := m.form.dropItems(0); got != nil {
		t.Fatalf("plain text field dropItems should return nil, got %v", got)
	}

	// Inline dropdown arrow is shown on the Tags row (no horizontal chip strip below).
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "▾") || strings.Contains(s, "ENV::prod  ENV::staging") {
		t.Fatalf("expected inline ▾ on Tags row without chip strip:\n%s", s)
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "Ctrl+S") || !strings.Contains(s, "select") {
		t.Fatalf("expected Ctrl+S save and Enter select hints:\n%s", s)
	}

	// Inline completion with → renders seamlessly with no gap before the suffix.
	typed(m, "ENV::p")
	if full, suffix := tagsIn.tagCompletion(); full != "ENV::prod" || suffix != "rod" {
		t.Fatalf("expected completion ENV::prod (rod), got %q (%q)", full, suffix)
	}
	if !tagsIn.offers() {
		t.Fatal("expected offers() true while tag completion is available")
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "ENV::prod") || strings.Contains(s, "ENV::p rod") || !strings.Contains(s, "take over") {
		t.Fatalf("expected seamless inline completion and hint:\n%s", s)
	}
	typed(m, "right")
	if tagsIn.value() != "ENV::prod" {
		t.Fatalf("expected → to complete to ENV::prod, got %q", tagsIn.value())
	}

	// Click the inline ▾ button on the Tags row to open the tag checklist dropdown.
	typed(m, "ctrl+u")
	_, at, extra := m.formLines()
	left, top, _, _ := m.formArea()
	var btnZone *zone
	for i := range extra {
		if extra[i].y == at[tagsIdx] {
			btnZone = &extra[i]
		}
	}
	if btnZone == nil {
		t.Fatal("expected inline ▾ button zone on Tags row")
	}
	m.Update(tea.MouseClickMsg{X: left + btnZone.from, Y: top + btnZone.y, Button: tea.MouseLeft})
	if m.form.drop == nil || m.form.drop.field != tagsIdx {
		t.Fatal("expected clicking inline ▾ button to open tag checklist dropdown")
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, "▴") {
		t.Fatalf("expected open tag dropdown arrow ▴:\n%s", s)
	}

	// Click a row inside the open tag checklist dropdown to toggle it, then close with Enter.
	_, at, extra = m.formLines()
	clickedRow := false
	for _, z := range extra {
		if z.y == at[tagsIdx]+1 {
			m.Update(tea.MouseClickMsg{X: left + z.from, Y: top + z.y, Button: tea.MouseLeft})
			clickedRow = true
			break
		}
	}
	if !clickedRow || !tagsIn.hasTag("ENV::prod") {
		t.Fatalf("expected clicking tag dropdown row to toggle ENV::prod: clicked=%v value=%q", clickedRow, tagsIn.value())
	}
	typed(m, "enter")
	if m.form == nil || m.form.drop != nil {
		t.Fatalf("expected Enter to close tag dropdown without closing form: form=%v drop=%v", m.form != nil, m.form.drop)
	}

	// Clicking the inline ▾ arrow while open closes it via toggle.
	m.Update(tea.MouseClickMsg{X: left + btnZone.from, Y: top + btnZone.y, Button: tea.MouseLeft})
	if m.form.drop == nil {
		t.Fatal("expected click on ▾ to open tag dropdown")
	}
	m.Update(tea.MouseClickMsg{X: left + btnZone.from, Y: top + btnZone.y, Button: tea.MouseLeft})
	if m.form.drop != nil {
		t.Fatal("expected click on ▴ to close tag dropdown")
	}

	// Open multi-select checklist dropdown with Enter, toggle a tag on and off, and verify mixed radio/checkbox marks.
	typed(m, "ctrl+u", "enter")
	if m.form.drop == nil || m.form.drop.field != tagsIdx {
		t.Fatal("expected Enter to open tag checklist dropdown")
	}
	typed(m, " ") // select first standard tag (ENV::prod)
	if !tagsIn.hasTag("ENV::prod") {
		t.Fatalf("expected Space to add ENV::prod, got %q", tagsIn.value())
	}
	if s := ansi.Strip(screen(m)); !strings.Contains(s, radioMark(true)+"ENV::prod") || !strings.Contains(s, radioMark(false)+"ENV::staging") || !strings.Contains(s, pickMark(false)+"SVC:web") {
		t.Fatalf("expected radio marks for scoped tags and checkboxes for non-scoped tags:\n%s", s)
	}
	typed(m, "down", " ") // select ENV::staging (replaces scoped ENV::prod)
	if tagsIn.hasTag("ENV::prod") || !tagsIn.hasTag("ENV::staging") {
		t.Fatalf("expected scoped tag replacement in checklist, got %q", tagsIn.value())
	}
	typed(m, " ") // toggle ENV::staging off
	if tagsIn.value() != "" {
		t.Fatalf("expected Space to remove ENV::staging, got %q", tagsIn.value())
	}
	typed(m, "esc")
	if m.form == nil || m.form.drop != nil {
		t.Fatalf("expected Esc to close tag dropdown without closing form: form=%v drop=%v", m.form != nil, m.form.drop)
	}

	// Enter on a plain text field advances to the next field instead of saving.
	m.form.cursor = 0
	typed(m, "enter")
	if m.form == nil || m.form.cursor != 1 {
		t.Fatalf("expected Enter on plain text field to advance cursor to 1, got form=%v cursor=%d", m.form != nil, m.form.cursor)
	}
}

func TestFormDiscardChangesDialog(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)

	// Unmodified form closes immediately on Esc.
	typed(m, "n", "esc")
	if m.form != nil || m.menu != nil {
		t.Fatalf("expected unmodified form to close immediately on Esc, got form=%v menu=%v", m.form != nil, m.menu != nil)
	}

	// Modified form opens "Discard changes?" dialog with Cancel selected first.
	typed(m, "n", "web99.example.com", "esc")
	if m.form != nil || m.menu == nil || m.menu.title != "Discard changes?" || m.menu.cursor != 0 {
		t.Fatalf("expected Discard changes? dialog on dirty Esc: form=%v menu=%v", m.form != nil, m.menu)
	}
	// Esc inside dialog returns to the form preserving edits.
	typed(m, "esc")
	if m.form == nil || m.menu != nil || m.form.fields[0].value() != "web99.example.com" {
		t.Fatalf("expected Esc in dialog to return to form with edits preserved")
	}
	// Selecting Cancel returns to the form preserving edits.
	typed(m, "esc", "enter")
	if m.form == nil || m.menu != nil || m.form.fields[0].value() != "web99.example.com" {
		t.Fatalf("expected Cancel in dialog to return to form with edits preserved")
	}
	// Selecting Discard closes the form without writing anything.
	typed(m, "esc", "down", "enter")
	if m.form != nil || m.menu != nil {
		t.Fatalf("expected Discard to close form and dialog, got form=%v menu=%v", m.form != nil, m.menu != nil)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "config.d")); len(entries) != 1 {
		t.Fatalf("expected nothing written after discard, got %d files", len(entries))
	}

	// When opened from a host menu, Discard returns cleanly to that menu without corrupting back pointers.
	typed(m, "m", "e", "tab", "x", "esc", "down", "enter")
	if m.form != nil || m.menu == nil {
		t.Fatalf("expected Discard from menu-opened form to return to menu, got form=%v menu=%v", m.form != nil, m.menu != nil)
	}
	typed(m, "esc")
	if m.menu != nil {
		t.Fatalf("expected Esc to close the menu cleanly after Discard, got menu=%q", m.menu.title)
	}
}
