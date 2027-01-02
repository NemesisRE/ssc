package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/NemesisRE/ssc/internal/archive"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
	"github.com/NemesisRE/ssc/internal/state"
)

// archiveText is an archive with two hosts of an SSH config.
func archiveText(config string) string {
	return fmt.Sprintf(`version: 1
hosts:
  - name: old01
    aliases: [old01.example.com]
    archived: 2026-05-01T10:00:00Z
    config: %[1]q
    address: old01.example.com
    user: admin
    port: "22"
    jump: gate
    tags: [ENV::prod]
    entries:
      - file: /c/config.d/10-work.conf
        text: |-
          Host old01 old01.example.com
            HostName old01.example.com
  - name: gate
    archived: 2026-06-01T10:00:00Z
    config: %[1]q
    address: 192.0.2.7
    entries:
      - file: /c/config.d/10-work.conf
        text: Host gate
`, archive.Key(config))
}

const cleanHosts = `Host gate
  HostName gate.example.com

# the old database
Host db1 db1.example.com
  HostName 192.0.2.10
  ProxyJump gate

Host db1-root
  HostName 192.0.2.10
  User root
  Port 22
  ProxyJump gate

Host web1
  HostName web1.example.com

Host web2
  HostName web2.example.com
`

// cleanModel is a year after ssc has begun to take notes.
func cleanModel(t *testing.T) (*model, string) {
	t.Helper()
	m, dir := realConfig(t, "Include @DIR@/config.d/*\nHost *\n  User me\n", cleanHosts)
	m.archive.path = filepath.Join(dir, "archive.yaml")
	m.connections, m.reach.history = filepath.Join(dir, "connections.jsonl"), filepath.Join(dir, "reachability.jsonl")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	connected := func(host string, days int) {
		if err := state.AddConnection(m.connections, m.path, host, now.AddDate(0, 0, -days)); err != nil {
			t.Fatal(err)
		}
	}
	connected("gone", 365)
	connected("db1", 1)
	connected("db1-root", 1)
	connected("web2", 100)
	for _, days := range []int{200, 100, 1} { // gate answers at the same time, so the network was there
		at := now.AddDate(0, 0, -days)
		checks := map[string]state.Check{"web1.example.com 22 ": {At: at, Reason: "no answer"}, "gate.example.com 22 ": {At: at, Up: true}}
		if _, err := state.AddHistory(m.reach.history, checks); err != nil {
			t.Fatal(err)
		}
	}
	typed(m, "r")
	return m, dir
}

func rowsText(m *model) string {
	var out []string
	cells := m.cells(m.tab)
	for _, i := range m.visible(m.tab) {
		out = append(out, strings.Join(cells[i], "|"))
	}
	return strings.Join(out, "\n")
}

func TestSuspects(t *testing.T) {
	m, _ := cleanModel(t)
	if n := m.toCleanUp(); n != 2 {
		t.Errorf("%d in the messages, a host that was only not used is no news", n)
	}
	typed(m, "Z")
	want := strings.Join([]string{
		"web1|no answer, no connection|none known|none known|10-work.conf",
		"db1-root|same address as db1|never checked|2026-11-30|10-work.conf",
		"web2|no connection|never checked|2026-08-23|10-work.conf",
	}, "\n")
	if got := rowsText(m); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if s := screen(m); !strings.Contains(s, "It only knows the connections that were") || !strings.Contains(s, "to 2026-11-30") {
		t.Errorf("no reasons:\n%s", s)
	}
	// A shorter or longer time changes the view at once.
	m.own.UnusedAfterDays = 180
	if m.findSuspects(); strings.Contains(rowsText(m), "web2") || !strings.Contains(rowsText(m), "web1|no answer") {
		t.Errorf("180 days:\n%s", rowsText(m))
	}
	m.own.UnusedAfterDays = 365
	if m.findSuspects(); strings.Contains(rowsText(m), "web1|no answer") {
		t.Errorf("365 days:\n%s", rowsText(m))
	}
	// The same host key is only a hint, and only for hosts that differ otherwise.
	m.own.UnusedAfterDays = 3650
	m.cleanup.keys = map[string][]string{"web1": {"x"}, "web2": {"y", "x"}, "db1": {"z"}, "db1-root": {"z"}}
	if m.findSuspects(); !strings.Contains(rowsText(m), "web2|same host key as web1") || strings.Contains(rowsText(m), "same host key as db1") || m.toCleanUp() != 1 {
		t.Errorf("host keys:\n%s", rowsText(m))
	}
	// Search and sorting work as in the list of hosts.
	typed(m, "s", "web", "enter")
	if m.rowCount() != 1 {
		t.Errorf("search:\n%s", rowsText(m))
	}
	typed(m, "esc", "o", "enter", "esc")
	if !strings.HasPrefix(rowsText(m), "db1-root") {
		t.Errorf("sorted by name:\n%s", rowsText(m))
	}
	typed(m, "esc")
	if m.tab != tabHosts {
		t.Error("Esc has to lead back")
	}
}

func TestKeepSuspects(t *testing.T) {
	m, _ := cleanModel(t)
	typed(m, "Z", "down", "enter")
	if s := screen(m); !strings.Contains(s, "What should happen to db1-root and db1?") || !strings.Contains(s, "root") || !strings.Contains(s, "That can be intended") {
		t.Fatalf("no comparison:\n%s", s)
	}
	pickItem(t, m, "Keep both and do not suggest again")
	if s := rowsText(m); strings.Contains(s, "db1-root") || m.rowCount() != 2 {
		t.Fatalf("still there, status %q\n%s", m.status, s)
	}
	typed(m, "a", "enter")
	pickItem(t, m, "Keep and do not suggest again")
	if m.rowCount() != 0 || m.marking() || !strings.Contains(screen(m), "Nothing to clean up") {
		t.Fatalf("status %q\n%s", m.status, screen(m))
	}
	typed(m, "r") // from the file
	if m.rowCount() != 0 {
		t.Error("forgotten")
	}
	m.toggleFilter(whyField, whyKept)
	if m.rowCount() != 3 {
		t.Fatalf("the filter shows\n%s", rowsText(m))
	}
	typed(m, "enter")
	pickItem(t, m, "Suggest it again")
	typed(m, "f")
	pickItem(t, m, "Clear filter")
	if m.rowCount() != 1 {
		t.Errorf("suggested again:\n%s", rowsText(m))
	}
}

// pickItem chooses an entry of the open menu.
func pickItem(t *testing.T, m *model, label string) {
	t.Helper()
	if m.menu == nil {
		t.Fatalf("no menu for %q, status %q", label, m.status)
	}
	at := slices.IndexFunc(m.menu.items, func(it menuItem) bool { return it.label == label })
	if at < 0 {
		t.Fatalf("no %q in %q:\n%s", label, m.menu.title, screen(m))
	}
	m.menu.cursor = at
	typed(m, "enter")
}

func TestArchiveAndBack(t *testing.T) {
	m, dir := cleanModel(t)
	file := filepath.Join(dir, "config.d", "10-work.conf")
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if err := m.tags.Set([]string{"db1", "db1.example.com"}, []string{"ENV::prod"}); err != nil {
		t.Fatal(err)
	}
	m.selectHost("db1")
	if typed(m, "x"); !strings.Contains(screen(m), "Archive db1?") || !strings.Contains(screen(m), "# the old database") {
		t.Fatalf("no question, status %q\n%s", m.status, screen(m))
	}
	if typed(m, "esc"); read(file) != cleanHosts {
		t.Fatal("changed without a yes")
	}
	// The jump host stays, because the other one needs it.
	typed(m, "a", "x")
	if s := screen(m); !strings.Contains(s, "Archive 4 hosts?") && !strings.Contains(s, "Archive 5 hosts?") {
		t.Fatalf("status %q\n%s", m.status, s)
	}
	typed(m, "esc", "esc")
	m.selectHost("db1")
	typed(m, "x")
	pickItem(t, m, "Archive this")
	if s := read(file); strings.Contains(s, "Host db1 ") || strings.Contains(s, "database") || !strings.Contains(m.status, "backup") || !strings.Contains(m.status, "R shows it") {
		t.Fatalf("status %q\n%s", m.status, s)
	}
	if len(m.tags.Get([]string{"db1", "db1.example.com"})) > 0 || strings.Contains(rowsText(m), "db1.example") {
		t.Error("something of it is left")
	}
	if s := read(m.archive.path); !strings.Contains(s, "# the old database") || !strings.Contains(s, "ENV::prod") {
		t.Fatalf("archive:\n%s", s)
	}
	// ssh is asked for the import, but the host is not suggested again.
	if !m.archivedNames()["192.0.2.10"] || !m.archivedNames()["db1.example.com"] {
		t.Errorf("the import knows %v", m.archivedNames())
	}

	typed(m, "R", "s", "tag=prod", "enter")
	if s := rowsText(m); !strings.HasPrefix(s, "db1|192.0.2.10|gate|prod|me|10-work.conf|2026-12-01") {
		t.Fatalf("archive view: %s", s)
	}
	typed(m, "enter")
	if !strings.Contains(screen(m), "Bring db1 back?") {
		t.Fatalf("status %q\n%s", m.status, screen(m))
	}
	pickItem(t, m, "Bring back")
	if got := read(file); got != cleanHosts {
		t.Errorf("status %q, not as it was:\n%s", m.status, got)
	}
	if m.tab != tabHosts || current(m) != "db1" || !slices.Equal(m.tags.Get([]string{"db1", "db1.example.com"}), []string{"ENV::prod"}) || len(m.archive.hosts) != 0 {
		t.Errorf("view %d, host %s, tags %v", m.tab, current(m), m.tags.Get([]string{"db1", "db1.example.com"}))
	}
}

func TestReturnWithNewName(t *testing.T) {
	m, _ := cleanModel(t)
	if err := os.WriteFile(m.archive.path, []byte(archiveText(m.path)), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "r", "R", "enter") // gate, which is there again
	if m.prompt == nil || !strings.Contains(screen(m), "Another host is called gate now") {
		t.Fatalf("status %q\n%s", m.status, screen(m))
	}
	if typed(m, "ctrl+u", "enter"); m.prompt == nil || m.prompt.err != "The name is missing." {
		t.Fatalf("an empty name: status %q", m.status)
	}
	if typed(m, "web1", "enter"); m.prompt == nil || m.prompt.err == "" {
		t.Fatal("web1 is taken as well")
	}
	typed(m, "ctrl+u", "gate2", "enter")
	if s := screen(m); !strings.Contains(s, "Bring gate2 back?") || !strings.Contains(s, "ssh does not read") {
		t.Fatalf("status %q\n%s", m.status, s)
	}
	pickItem(t, m, "Bring back")
	if current(m) != "gate2" || len(m.archive.hosts) != 1 {
		t.Fatalf("status %q, host %s", m.status, current(m))
	}
	if i, _ := m.selected(); m.survey.Settings[i].HostName != "192.0.2.7" {
		t.Error("the new name must not change the address")
	}
	// What is left can go for good, but only after a question.
	typed(m, "R", "D")
	if !strings.Contains(screen(m), "Delete old01 for good?") {
		t.Fatalf("no question:\n%s", screen(m))
	}
	pickItem(t, m, "Delete")
	if len(m.archive.hosts) != 0 || !strings.Contains(screen(m), "The archive is empty") {
		t.Errorf("status %q\n%s", m.status, screen(m))
	}
}

func TestMergeInView(t *testing.T) {
	m, dir := cleanModel(t)
	_ = m.tags.Set([]string{"db1", "db1.example.com"}, []string{"ENV::prod", "SVC:db"})
	_ = m.tags.Set([]string{"db1-root"}, []string{"ENV::test", "important"})
	typed(m, "Z", "down", "enter")
	pickItem(t, m, "Merge them, db1 stays")
	if s := screen(m); m.form == nil || !strings.Contains(s, "Merge db1-root into db1") || !strings.Contains(s, "ENV::test") {
		t.Fatalf("status %q\n%s", m.status, s)
	}
	typed(m, "right", "tab", "right", "ctrl+s") // the user of db1-root, and its environment
	if m.form != nil {
		t.Fatalf("not saved: %s", m.form.err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf"))
	if s := string(data); !strings.Contains(s, "Host db1 db1.example.com db1-root\n") || !strings.Contains(s, "User root") || strings.Count(s, "192.0.2.10") != 1 {
		t.Errorf("status %q\n%s", m.status, s)
	}
	if got := m.tags.Get([]string{"db1-root"}); !slices.Equal(got, []string{"ENV::test", "SVC:db", "important"}) {
		t.Errorf("tags %v", got)
	}
	if strings.Contains(rowsText(m), "db1") {
		t.Errorf("still there twice:\n%s", rowsText(m))
	}
}

// ssc reports hosts from shared lists, but does not touch them.
func TestListHostsAreOnlyReported(t *testing.T) {
	m, _ := cleanModel(t)
	at := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return h.Name == "db1" })
	was := m.survey.Hosts[at].File
	m.survey.Hosts[at].File = filepath.Join(filepath.Dir(m.survey.Hosts[at].File), "zz-ssc-shared-01-h-infra.conf")
	if !sshconfig.IsListFile(m.survey.Hosts[at].File) {
		t.Fatal("not the name of a list")
	}
	for i, b := range m.survey.Config.Blocks {
		if b.File == was && b.Line == m.survey.Hosts[at].Line {
			m.survey.Config.Blocks[i].File = m.survey.Hosts[at].File
		}
	}
	m.findSuspects()
	typed(m, "Z", "down", "enter")
	for _, it := range m.menu.items {
		if strings.HasPrefix(it.label, "Merge") || it.label == "Archive db1" || it.label == "Delete db1" {
			t.Errorf("offers %q", it.label)
		}
	}
	typed(m, "esc")
	m.show(tabHosts)
	m.selectHost("db1")
	if typed(m, "x"); m.menu != nil || !m.statusBad {
		t.Errorf("status %q", m.status)
	}
}

// The keys come from known_hosts. A CA is meant for several machines and says nothing.
func TestSameHostKey(t *testing.T) {
	m, dir := realConfig(t, "Host web1\nHost web2\nHost db1\nHost db2\nHost *\n  UserKnownHostsFile \"@DIR@/known_hosts\"\n  GlobalKnownHostsFile \"@DIR@/system\"\n", "")
	key := func() string {
		k, _ := sshtest.Key(t, "")
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k.PublicKey())))
	}
	one, two := key(), key()
	text := "web1 " + one + "\nweb2 " + one + "\n@cert-authority db1,db2 " + two + "\n"
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "r", "Z")
	settle(m, m.readSameKeys())
	if got := rowsText(m); !strings.Contains(got, "web2|same host key as web1") || strings.Contains(got, "db") {
		t.Errorf("got\n%s", got)
	}
}

func TestArchiveSaysWhatStays(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\nHost *.example.com\n  User me\n", `Host app.example.com

Host app-db
  HostName app.example.com
  User me
  LocalForward 5432 localhost:5432
`)
	m.archive.path = filepath.Join(dir, "archive.yaml")
	typed(m, "r")
	m.selectHost("app.example.com")
	typed(m, "x")
	if s := screen(m); !strings.Contains(s, "Tunnels to the same machine stay: app-db") || !strings.Contains(s, "A pattern still fits") {
		t.Errorf("status %q\n%s", m.status, s)
	}
}

func TestDeleteSuspects(t *testing.T) {
	m, dir := cleanModel(t)
	file := filepath.Join(dir, "config.d", "10-work.conf")
	typed(m, "Z", "s", "web1", "enter", "D")
	sees(t, m, "Really delete web1?")
	pickItem(t, m, "Delete")
	if s := content(t, file); strings.Contains(s, "web1") || !strings.Contains(s, "Host web2") {
		t.Fatalf("status %q\n%s", m.status, s)
	}
	typed(m, "Z", "esc", "Z", "a")
	sees(t, m, "hosts selected")
	typed(m, "D")
	sees(t, m, "Really delete", "hosts?", "db1")
}

// Without the Include, hosts from the archive would have no place.
func TestReturnNeedsSetup(t *testing.T) {
	m, dir := realConfig(t, "Host web01\n  HostName web01.example.com\n", "")
	m.archive.path = filepath.Join(dir, "archive.yaml")
	if err := os.WriteFile(m.archive.path, []byte(archiveText(m.path)), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "r", "R", "s", "old01", "enter", "enter")
	if s := screen(m); !strings.Contains(s, "Include") || strings.Contains(s, "Bring old01 back?") {
		t.Errorf("status %q\n%s", m.status, s)
	}
}

// The name is taken, and then ssc needs its setup first. Only one of both can be open.
func TestBringBackBeforeSetup(t *testing.T) {
	m, dir := realConfig(t, "Host gate\n  HostName 192.0.2.1\n", "")
	m.archive.path = filepath.Join(dir, "archive.yaml")
	if err := os.WriteFile(m.archive.path, []byte(archiveText(m.path)), 0o600); err != nil {
		t.Fatal(err)
	}
	m.openArchive()
	typed(m, "R")
	m.cursor[tabArchive] = slices.IndexFunc(m.visible(tabArchive), func(i int) bool { return m.archive.hosts[i].Name == "gate" })
	if typed(m, "enter"); m.prompt == nil {
		t.Fatalf("no question for another name:\n%s", screen(m))
	}
	if typed(m, "2", "enter"); m.menu == nil || m.prompt != nil {
		t.Errorf("the setup has to be the only question:\n%s", screen(m))
	}
}
