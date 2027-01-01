package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/reach"
)

// addList includes a file without the wizard, and does not take it over yet.
func addList(t *testing.T, m *model, file string) {
	t.Helper()
	name := hostlist.NameFor(file, func(string) bool { return false })
	if err := config.AddList(m.settings, config.List{Name: name, File: file}); err != nil {
		t.Fatal(err)
	}
	m.reloadLists()
	settle(m, m.loginList(len(m.lists.all)-1))
}

func TestList(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\nHost *.example.com\n  User me\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	list := filepath.Join(dir, "hosts.yaml")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(list, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	created := filepath.Join(dir, "config.d", "zz-ssc-shared-01-file-hosts.conf")
	const first = `version: 1
jump_hosts:
  - {name: gate, address: gate.example.com}
hosts:
  - {name: db01.example.com, jump: gate, port: 2222, tags: ["ENV::prod"]}
`
	write(first)

	addList(t, m, list)
	if !strings.Contains(m.status, "New version of the lists: hosts") {
		t.Fatalf("status %q", m.status)
	}
	if _, err := os.Stat(created); err == nil {
		t.Fatal("nothing may change before a yes")
	}
	toLists(m)
	typed(m, "down", "down", "enter")
	if s := screen(m); !strings.Contains(s, "Your logins go through them") || !strings.Contains(s, "+ gate: gate.example.com") || !strings.Contains(s, "+ db01.example.com") {
		t.Fatalf("no preview:\n%s", s)
	}
	typed(m, "down", "enter")
	if !strings.Contains(m.status, "List hosts taken over") {
		t.Fatalf("status %q", m.status)
	}
	leaveLists(m)
	m.selectHost("db01")
	if s := screen(m); !strings.Contains(s, "list hosts") || current(m) != "db01" || !strings.Contains(s, "2222") {
		t.Errorf("host is not there:\n%s", s)
	}
	if len(m.survey.Patterns) != 1 {
		t.Errorf("%d patterns, the values of shared hosts are none", len(m.survey.Patterns))
	}
	host := m.visible(tabHosts)[m.cursor[tabHosts]]
	if s := m.survey.Settings[host]; s.User != "me" || s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}

	// Tags of the list stay, own ones come on top.
	typed(m, "t", "n", "ENV::test", "enter")
	if m.prompt == nil || !strings.Contains(m.prompt.err, "ENV::prod") {
		t.Error("a conflict with the list must be reported")
	}
	typed(m, "esc", "t", "n", "SVC:db", "enter", "esc")
	if got := strings.Join(m.tagsOf(host), "|"); got != "ENV::prod|SVC:db" {
		t.Errorf("tags %q", got)
	}
	// A mistake keeps the last state.
	write(strings.Replace(first, "port:", "prot:", 1))
	toLists(m)
	typed(m, "r")
	if !strings.Contains(m.status, "Not up to date") || len(m.lists.hosts) != 1 {
		t.Errorf("status %q", m.status)
	}
	atList(m, "hosts")
	if !strings.Contains(screen(m), `unknown name "prot"`) {
		t.Errorf("the reason is missing:\n%s", screen(m))
	}
	typed(m, "esc")
	write(first)
	toLists(m)
	typed(m, "r")
	if !strings.Contains(m.status, "up to date") {
		t.Errorf("status %q", m.status)
	}

	toLists(m)
	typed(m, "down", "down", "D", "down", "enter")
	if !strings.Contains(m.status, "no longer used") || len(m.survey.Hosts) != 1 || len(m.own.Lists) != 0 {
		t.Errorf("status %q, %d hosts", m.status, len(m.survey.Hosts))
	}
	if _, err := os.Stat(created); err == nil {
		t.Error("the file must go away")
	}
}

// Each list has its own file. What does not fit the settings any more goes away.
func TestFilePerList(t *testing.T) {
	const old = "Host old01 old01.example.com\n  HostName old01.example.com\n"
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	put := func(path, text string) string {
		t.Helper()
		path = filepath.Join(dir, path)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	files := func() string {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(dir, "config.d", "zz-*"))
		if err != nil {
			t.Fatal(err)
		}
		for i := range found {
			found[i] = filepath.Base(found[i])
		}
		return strings.Join(found, " ")
	}
	put("config.d/zz-ssc-shared-09-file-old.conf", old)
	typed(m, "r")
	m.status = ""
	if s := screen(m); !strings.Contains(s, "0 Messages !1") {
		t.Errorf("no warning:\n%s", s)
	}
	for _, name := range []string{"db", "infra"} {
		addList(t, m, put(name+".yaml", "version: 1\nhosts: [{name: "+name+"01.example.com}]\n"))
		m.status = ""
		if s := screen(m); !strings.Contains(s, "0 Messages i1") {
			t.Errorf("no message:\n%s", s)
		}
		atList(m, name)
		typed(m, "enter", "down", "enter")
	}
	if got := files(); got != "zz-ssc-shared-01-file-db.conf zz-ssc-shared-02-file-infra.conf" {
		t.Fatalf("files %q", got)
	}
	if m.status = ""; strings.Contains(screen(m), ": 7 ") || len(m.survey.Hosts) != 3 {
		t.Errorf("%d hosts:\n%s", len(m.survey.Hosts), screen(m))
	}

	toLists(m)
	typed(m, "down", "down", "D", "down", "enter")
	if got := files(); got != "zz-ssc-shared-01-file-infra.conf" {
		t.Errorf("after the removal of the first list: %q, %s", got, m.status)
	}

	put("config.d/zz-ssc-shared-07-git-gone.conf", old)
	leaveLists(m)
	typed(m, "r")
	m.toLists()
	m.cursor[tabLists] = 0
	m.followLists()
	for _, key := range []string{"e", "A", "D"} { // that row is no list
		if typed(m, key); m.tab != tabLists || m.menu != nil {
			t.Errorf("%s did something:\n%s", key, screen(m))
		}
	}
	if s := screen(m); !strings.Contains(s, "The SSH files do not fit the") {
		t.Errorf("the lists do not say that their files are wrong:\n%s", s)
	}
	m.show(tabMessages)
	m.cursor[tabMessages] = slices.IndexFunc(m.messages(), func(n message) bool { return strings.Contains(n.text, "do not fit") })
	if typed(m, "enter"); !strings.Contains(screen(m), "zz-ssc-shared-07-git-gone.conf goes away.") {
		t.Errorf("does not say what goes away:\n%s", screen(m))
	}
	typed(m, "down", "enter")
	if got := files(); got != "zz-ssc-shared-01-file-infra.conf" {
		t.Errorf("left %q", got)
	}

	// Removed by hand from the settings.
	put("ssc.yaml", "")
	m.reloadLists()
	m.show(tabMessages)
	m.cursor[tabMessages] = slices.IndexFunc(m.messages(), func(n message) bool { return strings.Contains(n.text, "do not fit") })
	typed(m, "enter", "down", "enter")
	if got := files(); got != "" || len(m.survey.Hosts) != 1 || len(m.messages()) > 0 {
		t.Errorf("left %q, %d hosts, %q", got, len(m.survey.Hosts), m.status)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "config.d", "10-work.conf")); err != nil || strings.Contains(string(data), "infra") {
		t.Error("a host of a list in a file of the user")
	}
}

func TestLongPreviewScrolls(t *testing.T) {
	m := start(t, 80, 20)
	d := &menu{title: "Title", items: []menuItem{{label: "Cancel"}, {label: "Yes"}}}
	for range 40 {
		d.items = append(d.items, menuItem{label: "line", heading: true})
	}
	d.items = append(d.items, menuItem{label: "the end", heading: true})
	m.openMenu(d)
	if s := screen(m); strings.Contains(s, "the end") || !strings.Contains(s, "more") {
		t.Fatalf("must say that there is more:\n%s", s)
	}
	for range 80 {
		press(m, "down")
		screen(m)
	}
	if s := screen(m); !strings.Contains(s, "the end") || d.cursor != 1 {
		t.Errorf("not at the end:\n%s", s)
	}
	for range 80 {
		press(m, "up")
	}
	if s := screen(m); !strings.Contains(s, "Cancel") || d.cursor != 0 {
		t.Errorf("not at the top:\n%s", s)
	}
}

func TestWriteList(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n  ProxyJump gate\n  User me\nHost gate\n  HostName gate.example.com\n  Port 2222\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	list := filepath.Join(dir, "hosts.yaml")
	if err := os.WriteFile(list, []byte("# Ours\nversion: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(list)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	addList(t, m, list)
	toLists(m)
	typed(m, "down", "down", "enter", "down", "enter")
	leaveLists(m)

	// An own host, with the jump host that the list lacks.
	m.selectHost("web01")
	typed(m, "L")
	if m.form == nil || m.form.err != "" {
		t.Fatalf("no form, status %q", m.status)
	}
	// The user differs from the local one, so it can go along, but only if chosen.
	if s := screen(m); !strings.Contains(s, "■ everybody their own") || strings.Contains(s, "■ me") || strings.Contains(m.form.preview.Preview, "User me") {
		t.Errorf("no choice of the user:\n%s", s)
	}
	typed(m, "tab", "tab", "tab", "tab", "right")
	if m.form.preview == nil || !strings.Contains(m.form.preview.Preview, "User me") {
		t.Error("the chosen user must go along")
	}
	typed(m, "backspace", "ctrl+s")
	if s := screen(m); !strings.Contains(s, "+ gate: gate.example.com:2222") || !strings.Contains(s, "+ web01.example.com: ProxyJump gate") || strings.Contains(read(), "web01") {
		t.Fatalf("no question:\n%s", s)
	}
	typed(m, "down", "enter")
	want := "# Ours\nversion: 1\njump_hosts:\n  - name: gate\n    address: gate.example.com\n    port: 2222\nhosts:\n  - name: web01.example.com\n    jump: gate\n"
	if got := read(); got != want {
		t.Fatalf("list is now:\n%s", got)
	}
	if m.menu == nil || !strings.Contains(m.menu.title, "Use the new version") {
		t.Fatal("the new state must be shown before it is used")
	}
	typed(m, "down", "enter")

	// One that comes from the list.
	if err := os.WriteFile(list, []byte(want+"  # the big one\n  - name: db01.example.com # here\n    port: 2200\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	toLists(m)
	typed(m, "r", "V", "down", "enter")
	leaveLists(m)
	m.selectHost("db01")
	typed(m, "e")
	if m.form == nil {
		t.Fatalf("no form, status %q", m.status)
	}
	typed(m, "tab", "tab", "tab", "nobody")
	if !strings.Contains(m.form.err, "nobody") {
		t.Errorf("an unknown jump host must be reported: %q", m.form.err)
	}
	typed(m, "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "tab", "tab", "tab", "SVC:db", "ctrl+s", "down", "enter")
	if got := read(); got != want+"  # the big one\n  - name: db01.example.com # here\n    port: 2200\n    tags: ['SVC:db']\n" && got != want+"  # the big one\n  - name: db01.example.com # here\n    port: 2200\n    tags: [SVC:db]\n" {
		t.Errorf("list is now:\n%s", got)
	}
	typed(m, "down", "enter")
	m.selectHost("db01")
	typed(m, "D", "down", "enter")
	if got := read(); got != want+"  # the big one\n" {
		t.Errorf("list is now:\n%s", got)
	}
}

func TestImportIntoList(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n  User me\nHost db01.example.com\n  Port 2222\nHost gate\n  HostName gate.example.com\nHost far.example.com\n  ProxyJump gate,other\nMatch host *.example.com,!gate.example.com,!far.example.com\n  ProxyJump gate\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	m.knownHosts = filepath.Join(dir, "known_hosts")
	list := filepath.Join(dir, "hosts.yaml")
	for path, text := range map[string]string{
		m.knownHosts: "db01.example.com ssh-ed25519 A\nmail01.example.com ssh-ed25519 A\nprivate.example.org ssh-ed25519 A\ngate.example.com ssh-ed25519 A\n",
		list:         "version: 1\nhosts:\n  - name: old.example.com # stays\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	addList(t, m, list)
	toLists(m)
	typed(m, "down", "down", "enter", "down", "enter")
	leaveLists(m)

	typed(m, "I")
	answers(m, reach.Up, "mail01.example.com", "private.example.org")
	if len(m.picked()) != 2 {
		t.Fatalf("%d hosts selected for the own config, want 2", len(m.picked()))
	}
	typed(m, "X", "down", "enter")
	if s := screen(m); m.target() != "hosts" || m.rowCount() != 4 || !strings.Contains(s, "your SSH config") || strings.Contains(s, "old.example.com") {
		t.Fatalf("target %q, %d rows, status %q:\n%s", m.target(), m.rowCount(), m.status, s)
	}
	if len(m.picked()) != 0 {
		t.Fatal("nothing may be selected for others")
	}
	for i, r := range m.imports.rows {
		m.imports.rows[i].picked = r.Address != "private.example.org"
	}
	typed(m, "enter")
	if s := screen(m); !strings.Contains(s, "+ gate: gate.example.com") || !strings.Contains(s, "+ mail01.example.com") || strings.Contains(s, "+ private") {
		t.Fatalf("no preview, status %q:\n%s", m.status, s)
	}
	// The user of web01 differs from the local one. It only goes along if chosen.
	typed(m, "down", "down", "enter")
	if s := screen(m); !strings.Contains(s, "■ Write users") || !strings.Contains(s, "+ web01.example.com: User me") {
		t.Fatalf("the user must go along:\n%s", s)
	}
	typed(m, "enter")
	if s := screen(m); strings.Contains(s, "■ Write users") || strings.Contains(s, "User me") {
		t.Fatalf("the user must stay here:\n%s", s)
	}
	typed(m, "up", "enter")
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	want := `version: 1
hosts:
  - name: old.example.com # stays
  - name: db01.example.com
    port: 2222
    jump: gate
  - name: web01.example.com
    jump: gate
  - name: mail01.example.com
    jump: gate
jump_hosts:
  - name: gate
    address: gate.example.com
`
	if string(data) != want {
		t.Fatalf("list is now:\n%s", data)
	}
	typed(m, "down", "enter")
	if m.rowCount() != 1 {
		t.Errorf("%d rows, only the private host is left", m.rowCount())
	}
	// Back to the own config, nothing is carried over.
	typed(m, "a", "I")
	if m.target() != "" || len(m.picked()) != 1 {
		t.Errorf("target %q, %d selected", m.target(), len(m.picked()))
	}
}

func TestExportKeepsUserOfList(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n  User me\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	list := filepath.Join(dir, "hosts.yaml")
	if err := os.WriteFile(list, []byte("version: 1\nhosts:\n  - {name: app01.example.com, user: deploy}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, list)
	toLists(m)
	typed(m, "down", "down", "enter", "down", "enter")
	leaveLists(m)
	typed(m, "X", "enter", "a", "enter")
	if s := screen(m); !strings.Contains(s, "+ app01.example.com: User deploy") || !strings.Contains(s, "+ web01.example.com") || strings.Contains(s, "User me") {
		t.Errorf("only the user of the list goes along unasked:\n%s", s)
	}
}

func TestExportToFile(t *testing.T) {
	m, _ := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n  ProxyJump gate\n  User me\nHost gate\n  HostName gate.example.com\n")
	path := filepath.Join(t.TempDir(), "hosts.yaml")
	typed(m, "X")
	if m.target() != fileTarget || m.rowCount() != 1 || len(m.picked()) != 0 {
		t.Fatalf("target %q, %d rows, %d selected", m.target(), m.rowCount(), len(m.picked()))
	}
	export := func(path string) {
		typed(m, "enter", "down", "enter")
		if m.prompt == nil {
			t.Fatalf("no question for the file, status %q:\n%s", m.status, screen(m))
		}
		for range m.prompt.value() {
			typed(m, "backspace")
		}
		typed(m, path, "enter")
	}
	typed(m, "a")
	export(path)
	if !strings.Contains(m.status, "1 entry written to "+path) || !strings.Contains(m.status, "gate:") {
		t.Errorf("status %q", m.status)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, list, _ := strings.Cut(string(data), "\n"); list != "version: 1\njump_hosts:\n  - name: gate\n    address: gate.example.com\nhosts:\n  - name: web01.example.com\n    jump: gate\n" {
		t.Errorf("file:\n%s", data)
	}
	export(path) // an own file is replaced
	if m.prompt != nil {
		t.Errorf("error %q", m.prompt.err)
	}
	for file, want := range map[string]string{
		filepath.Join(filepath.Dir(m.path), "config.d", "x.yaml"): "outside the folder",
		path: "does not come from an export",
	} {
		if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
		if export(file); m.prompt == nil || !strings.Contains(m.prompt.err, want) {
			t.Errorf("%s must be refused, status %q", file, m.status)
		}
		typed(m, "esc", "esc")
	}
	if data, _ := os.ReadFile(path); string(data) != "mine" {
		t.Error("a foreign file must stay")
	}
}

// leaveLists closes them and shows all entries again.
func leaveLists(m *model) {
	m.show(tabHosts)
	if m.listsShown() {
		typed(m, "7")
	}
	m.chooseAll()
}

// atList opens the lists with the cursor on one of them, whatever was open before.
func atList(m *model, name string) {
	toLists(m)
	m.cursor[tabLists] = slices.IndexFunc(m.scopes(), func(c scope) bool { return c.name == name })
	m.followLists()
}

// toLists opens the lists with the cursor on the first row, whatever was open before.
func toLists(m *model) {
	for range 2 {
		if m.tab != tabLists {
			typed(m, "7")
		}
	}
	typed(m, "home")
}

// Nobody knows the content of such a list yet, so Enter cannot show it and says why.
func TestListNotFetchedYet(t *testing.T) {
	m, dir := realConfig(t, mainText, "Host gate\n  HostName 192.0.2.1\n  ControlPath "+filepath.ToSlash(t.TempDir())+"/%C\nHost web01\n  ProxyJump gate\n")
	m.lists.dir = filepath.Join(dir, "lists")
	m.own.Lists = []config.List{{Name: "ops", SSH: "gate", Path: "/srv/ops.yaml"}}
	m.openLists()
	settle(m, m.fetchAllLists(true))
	atList(m, "ops")
	m.status = ""
	if typed(m, "enter"); m.status != "Not connected to gate, A logs in." {
		t.Errorf("status %q", m.status)
	}
}

// Such a list has nothing to show in any view, but it can be filled.
func TestListWithoutHosts(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	file := filepath.Join(dir, "empty.yaml")
	if err := os.WriteFile(file, []byte("version: 1\nhosts: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, file)
	toLists(m)
	typed(m, "down", "down", "enter", "down", "enter")
	leaveLists(m)
	m.status = ""
	atList(m, "empty")
	if typed(m, "enter"); m.status != "The list empty has nothing to show yet, e opens it." {
		t.Fatalf("status %q, screen:\n%s", m.status, screen(m))
	}
	if typed(m, "e"); m.tab != tabList {
		t.Errorf("7 and e lead to view %d, status %q", m.tab, m.status)
	}
}
