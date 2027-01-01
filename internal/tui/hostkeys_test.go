package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/hostkeys"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

func TestHostKeyMessages(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	a, _ := sshtest.Key(t, "")
	b, _ := sshtest.Key(t, "")
	file := filepath.Join(t.TempDir(), "known_hosts")
	saved := func(names string, key ssh.PublicKey) []hostkeys.Line {
		t.Helper()
		if err := os.WriteFile(file, []byte(names+" "+string(ssh.MarshalAuthorizedKey(key))), 0o600); err != nil {
			t.Fatal(err)
		}
		lines, err := hostkeys.Read(file)
		if err != nil || len(lines) != 1 {
			t.Fatal(lines, err)
		}
		return lines
	}
	place := hostkeys.Place{Name: "gate", User: []string{file}}

	// In the background, only another key is worth a word.
	m.status = ""
	m.Update(hostKeyMsg{host: "gate", place: place, key: a.PublicKey(), quiet: true})
	m.Update(hostKeyMsg{host: "gate", err: errors.New("x"), quiet: true})
	if m.status != "" || m.menu != nil {
		t.Errorf("status %q", m.status)
	}
	m.Update(hostKeyMsg{host: "gate", place: place, lines: saved("gate", b.PublicKey()), key: a.PublicKey(), quiet: true})
	if m.status != "The host key of gate has changed, H compares the keys." || m.menu != nil {
		t.Errorf("status %q", m.status)
	}

	// A rule for many hosts does not go away because of one of them.
	m.Update(hostKeyMsg{host: "gate", place: place, lines: saved("*", b.PublicKey()), key: a.PublicKey()})
	if m.menu == nil || !m.menu.items[0].cancel || !m.menu.items[1].heading || !strings.Contains(screen(m), "ssc does not change it") {
		t.Errorf("%+v", m.menu)
	}
	typed(m, "esc")
	m.Update(hostKeyMsg{host: "gate", place: hostkeys.Place{Name: "gate"}, key: a.PublicKey()})
	if m.menu == nil || strings.Contains(screen(m), "Trust and save") {
		t.Error("there is no file to save it in")
	}
}

func TestRemoveHostKeys(t *testing.T) {
	m, dir := realConfig(t, "Host gate\nHost web01\nHost *\n  UserKnownHostsFile \"@DIR@/known_hosts\"\n  GlobalKnownHostsFile \"@DIR@/system\"\n", "")
	key, _ := sshtest.Key(t, "")
	text := string(ssh.MarshalAuthorizedKey(key.PublicKey()))
	put := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("known_hosts", "# mine\nold1.example.com "+text+knownhosts.HashHostname("web01")+" "+text+"old2.example.com "+text+"@revoked * "+text)
	put("system", "gate "+text)
	typed(m, "HH")
	if n := len(m.keys.rows); n != 5 {
		t.Fatalf("%d rows", n)
	}
	if r := m.keys.rows[4]; r.title() != "web01" || len(r.hosts) != 1 {
		t.Errorf("%q used by %q", r.title(), r.hosts)
	}
	for _, row := range []int{0, 1} { // the rule and the file of the system
		m.cursor[tabKeys] = row
		if typed(m, "D"); m.menu != nil || !m.statusBad {
			t.Errorf("row %d can be removed", row)
		}
	}
	m.cursor[tabKeys] = 2
	if typed(m, "D"); len(m.menu.items) < 3 || strings.Contains(screen(m), "Remove all") {
		t.Error("without a search, only one key may go away")
	}
	typed(m, "esc", "s", "nowhere", "enter")
	if typed(m, "D"); m.menu != nil {
		t.Error("nothing is found, so there is nothing to remove")
	}
	typed(m, "esc", "s", "old", "enter", "D", "down", "down", "enter")
	got, err := os.ReadFile(filepath.Join(dir, "known_hosts"))
	if err != nil || strings.Contains(string(got), "old") || strings.Count(string(got), "\n") != 3 || len(m.keys.rows) != 3 {
		t.Errorf("%d rows, %v\n%s", len(m.keys.rows), err, got)
	}
}

// TestSearchIgnoresHashes has a hidden name and a fingerprint with the word by chance.
func TestSearchIgnoresHashes(t *testing.T) {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), "old") }
	hidden := knownhosts.HashHostname("web01")
	for !has(hidden) {
		hidden = knownhosts.HashHostname("web01")
	}
	key, _ := sshtest.Key(t, "")
	for !has(hostkeys.Fingerprint(key.PublicKey())) {
		key, _ = sshtest.Key(t, "")
	}
	text := " " + string(ssh.MarshalAuthorizedKey(key.PublicKey()))
	file := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(file, []byte(hidden+text+"old1"+text+"web02"+text), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, err := hostkeys.Read(file)
	if err != nil || len(lines) != 3 {
		t.Fatal(lines, err)
	}
	m, _ := realConfig(t, mainText, workText)
	m.keys = keyState{done: true, rows: []keyRow{{Line: lines[0], name: "web01"}, {Line: lines[1]}, {Line: lines[2]}}}
	m.tab = tabKeys
	if m.setQuery("old"); !slices.Equal(m.visible(tabKeys), []int{1}) {
		t.Errorf("found the rows %v", m.visible(tabKeys))
	}
}

func TestSearchHints(t *testing.T) {
	for v := range tabCount {
		if searchHint(v) == "" {
			t.Errorf("view %d does not say what its search finds", v)
		}
	}
	m, _ := realConfig(t, mainText, workText)
	key, _ := sshtest.Key(t, "")
	file := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(file, []byte("gate,192.0.2.9 "+string(ssh.MarshalAuthorizedKey(key.PublicKey()))), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, err := hostkeys.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	m.keys = keyState{done: true, rows: []keyRow{{Line: lines[0], name: "gate"}}}
	m.tab = tabKeys
	for _, query := range []string{hostkeys.Fingerprint(key.PublicKey()), "192.0.2.9", "known_hosts:1"} {
		if m.setQuery(query); m.rowCount() != 1 {
			t.Errorf("%q is not found", query)
		}
	}
	if m.setQuery("elsewhere"); m.rowCount() != 0 {
		t.Error("found too much")
	}
}
