package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/tags"
)

// withTags has tags from the user, a pattern, a shared list and the archive.
func withTags(t *testing.T) (*model, string) {
	t.Helper()
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n",
		"Host web01\n  HostName 192.0.2.1\nHost web02\n  HostName 192.0.2.2\nHost db01.example.org\n  User me\nHost *.example.org\n  Port 2222\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	list := filepath.Join(dir, "infra.yaml")
	if err := os.WriteFile(list, []byte("version: 1\nhosts: [{name: app01.example.com, tags: ['ENV::prod', 'SVC:web']}, {name: app02.example.com, tags: ['ENV::test', 'only']}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, list)
	atList(m, "infra")
	typed(m, "enter", "down", "enter")
	leaveLists(m)
	m.archive.path = filepath.Join(dir, "archive.yaml")
	if err := os.WriteFile(m.archive.path, []byte(strings.Replace(archiveText(m.path), "tags: [ENV::prod]", "tags: [ENV::prod, old]", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	m.openArchive()
	if err := m.tags.SetAll([]tags.Entry{
		{Names: []string{"web01"}, Tags: []string{"ENV::prod", "SVC:web"}},
		{Names: []string{"web02"}, Tags: []string{"ENV::dev", "SVC:web"}},
		{Names: []string{"Host *.example.org"}, Tags: []string{"ENV::prod"}},
		{Names: []string{"gone.example.net"}, Tags: []string{"ENV::prod"}},
	}); err != nil {
		t.Fatal(err)
	}
	m.status = ""
	typed(m, "8")
	return m, dir
}

// tagLines are the rows of the view, with the number of hosts.
func tagLines(m *model) string {
	var out []string
	for _, i := range m.visible(tabTags) {
		c := m.cells(tabTags)[i]
		out = append(out, c[0]+" "+c[1])
	}
	return strings.Join(out, ", ")
}

func onTag(t *testing.T, m *model, text string) {
	t.Helper()
	rows := m.tagRows()
	at := slices.IndexFunc(m.visible(tabTags), func(i int) bool { return rows[i].text == text })
	if at < 0 {
		t.Fatalf("no tag %s: %s", text, tagLines(m))
	}
	m.toColumn(tabTags)
	m.cursor[tabTags] = at
	m.followGroup()
}

func ownTags(m *model, name string) string { return strings.Join(m.tags.Get([]string{name}), " ") }

func TestTagView(t *testing.T) {
	m, _ := withTags(t)
	if got, want := tagLines(m), "ENV::prod 3, ENV::test 1, ENV::dev 1, SVC:web 3, only 1"; got != want {
		t.Errorf("tags: %s, want %s", got, want)
	}
	onTag(t, m, "ENV::prod")
	if got := shownHosts(m); got != "app01 db01.example.org web01" {
		t.Errorf("hosts: %s", got)
	}
	s := screen(m)
	for _, want := range []string{"your own, infra", "one for each host", "You           1 host", "Host *.example.org", "It marks production systems."} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q:\n%s", want, s)
		}
	}
	if typed(m, "enter"); m.tab != tabHosts {
		t.Error("Enter must lead to the hosts")
	}
	typed(m, "left", "s", "source=infra", "enter")
	if got := tagLines(m); got != "ENV::prod 3, ENV::test 1, SVC:web 3, only 1" {
		t.Errorf("search: %s", got)
	}
	typed(m, "esc")

	// A selected list shows only what its hosts have.
	atList(m, "infra")
	typed(m, "8")
	if got := tagLines(m); got != "ENV::prod 1, ENV::test 1, SVC:web 1, only 1" {
		t.Errorf("tags of the list: %s", got)
	}
}

func TestRenameTag(t *testing.T) {
	m, _ := withTags(t)
	onTag(t, m, "ENV::prod")
	typed(m, "e", "ctrl+u", "ENV::live", "enter")
	for name, want := range map[string]string{"web01": "ENV::live SVC:web", "Host *.example.org": "ENV::live", "gone.example.net": "ENV::live", "web02": "ENV::dev SVC:web"} {
		if got := ownTags(m, name); got != want {
			t.Errorf("%s has %q, want %q", name, got, want)
		}
	}
	if got := strings.Join(m.own.Production(), " "); got != "ENV::prod ENV::live" {
		t.Errorf("production systems: %s", got)
	}
	if got := strings.Join(m.archive.hosts[0].Tags, " "); got != "ENV::live old" {
		t.Errorf("the archive has %q", got)
	}
	if !strings.Contains(m.status, "ENV::prod is now ENV::live and marks production systems as well, but not in the list infra") {
		t.Errorf("status %q", m.status)
	}
	if r, _ := m.selectedTag(); r.text != "ENV::live" {
		t.Errorf("the cursor is on %q", r.text)
	}
	typed(m, "ctrl+z")
	if ownTags(m, "web01") != "ENV::prod SVC:web" || len(m.own.Production()) != 1 || m.archive.hosts[0].Tags[0] != "ENV::prod" {
		t.Errorf("not undone: %s, %q, %q, status %q", ownTags(m, "web01"), m.own.Production(), m.archive.hosts[0].Tags, m.status)
	}

	// Without anything to lose there is no question.
	onTag(t, m, "ENV::dev")
	if typed(m, "e", "ctrl+u", "env::Dev", "enter"); m.menu != nil || ownTags(m, "web02") != "env::Dev SVC:web" {
		t.Errorf("only the spelling: %q", ownTags(m, "web02"))
	}
	if typed(m, "e", "enter"); m.prompt != nil || m.menu != nil {
		t.Error("the same text must just close the question")
	}
	typed(m, "e", "ctrl+u", "a,b", "enter")
	if m.prompt == nil || m.prompt.err == "" {
		t.Error("a comma is no part of a tag")
	}
	typed(m, "esc")

	// Two become one, and it has to be clear what counts as a production system then.
	onTag(t, m, "ENV::prod")
	typed(m, "e", "ctrl+u", "ENV::test", "enter")
	if s := screen(m); !strings.Contains(s, "Rename ENV::prod to ENV::test?") || !strings.Contains(s, "ENV::test then marks production systems") {
		t.Errorf("no question:\n%s", s)
	}
	typed(m, "esc")

	// It becomes another tag that exists, and excludes one.
	onTag(t, m, "SVC:web")
	typed(m, "e", "ctrl+u", "ENV::test", "enter")
	if s := screen(m); !strings.Contains(s, "exists already") || !strings.Contains(s, "which 2 hosts lose") {
		t.Errorf("no warning:\n%s", s)
	}
	if pickItem(t, m, "Rename"); ownTags(m, "web01") != "ENV::test" {
		t.Errorf("web01 has %q", ownTags(m, "web01"))
	}
}

// If the settings cannot be changed, nothing else is, or production systems would lose
// their question.
func TestRenameTagWithoutSettings(t *testing.T) {
	m, _ := withTags(t)
	if err := os.WriteFile(m.settings, []byte("production_tags: [\n  ENV::prod]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	onTag(t, m, "ENV::prod")
	typed(m, "e", "ctrl+u", "ENV::live", "enter")
	if !strings.Contains(m.status, "by hand") || ownTags(m, "web01") != "ENV::prod SVC:web" {
		t.Errorf("web01 has %q, status %q", ownTags(m, "web01"), m.status)
	}
}

func TestDeleteTag(t *testing.T) {
	m, _ := withTags(t)
	onTag(t, m, "only")
	for _, key := range []string{"e", "D"} {
		if typed(m, key); m.menu != nil || m.prompt != nil || !strings.Contains(m.status, "comes from the list infra") {
			t.Errorf("%s: status %q", key, m.status)
		}
	}
	onTag(t, m, "ENV::prod")
	typed(m, "D")
	s := screen(m)
	for _, want := range []string{"Really delete ENV::prod?", "1 host loses it", "1 pattern loses it", "1 entry that is not in", "where the list infra sets it"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q:\n%s", want, s)
		}
	}
	pickItem(t, m, "Delete")
	if got := tagLines(m); got != "ENV::prod 1, ENV::test 1, ENV::dev 1, SVC:web 3, only 1" {
		t.Errorf("tags: %s", got)
	}
	if len(m.tags.Using("ENV::prod")) > 0 || len(m.archive.hosts[0].Tags) != 1 {
		t.Error("it is still somewhere")
	}
	if len(m.survey.Hosts) != 5 {
		t.Errorf("%d hosts are left", len(m.survey.Hosts))
	}
}

func TestGiveTag(t *testing.T) {
	m, _ := withTags(t)
	onTag(t, m, "ENV::prod")
	typed(m, "t")
	s := screen(m)
	for _, want := range []string{"Give ENV::prod to", "■ web01", "from a list", "a list sets ENV::test", "from a pattern", "■ Host *.example.org"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q:\n%s", want, s)
		}
	}
	// web02 gets it instead of its own one, web01 loses it. One Ctrl+Z takes back both.
	typed(m, "s", "web", "enter", "a")
	if s := screen(m); !strings.Contains(s, "instead of ENV::dev") || strings.Contains(s, "□") {
		t.Errorf("not all are selected:\n%s", s)
	}
	typed(m, "esc")
	m.menu.cursor = slices.IndexFunc(m.menu.items, func(it menuItem) bool { return strings.HasSuffix(it.label, "web01") })
	typed(m, " ", "enter")
	if ownTags(m, "web01") != "SVC:web" || ownTags(m, "web02") != "ENV::prod SVC:web" || !strings.Contains(m.status, "given to 1, taken from 1") {
		t.Errorf("web01 %q, web02 %q, status %q", ownTags(m, "web01"), ownTags(m, "web02"), m.status)
	}
	typed(m, "ctrl+z")
	if ownTags(m, "web01") != "ENV::prod SVC:web" || ownTags(m, "web02") != "ENV::dev SVC:web" {
		t.Errorf("not undone: %q, %q", ownTags(m, "web01"), ownTags(m, "web02"))
	}

	// Without a change, Enter only closes the menu.
	typed(m, "t", "enter")
	if m.menu != nil || len(m.steps.done) > 0 && strings.Contains(m.steps.done[len(m.steps.done)-1].title, "given") {
		t.Error("nothing was changed")
	}
}

func TestNewTag(t *testing.T) {
	m, _ := withTags(t)
	typed(m, "n", ":", "enter")
	if m.prompt == nil || m.prompt.err == "" {
		t.Fatal(": is no tag")
	}
	typed(m, "ctrl+u", "svc:mine", "enter")
	if m.menu == nil || m.menu.title != "Give svc:mine to" { // as typed
		t.Fatalf("no menu:\n%s", screen(m))
	}
	if typed(m, "enter"); m.menu == nil || !strings.Contains(m.status, "Nothing is selected") {
		t.Errorf("a tag needs a host, status %q", m.status)
	}
	typed(m, "/", "nobody")
	if s := screen(m); !strings.Contains(s, "no host fits") {
		t.Errorf("the search finds something:\n%s", s)
	}
	typed(m, "esc", "s", "db01", "enter", " ", "enter")
	if r, _ := m.selectedTag(); ownTags(m, "db01.example.org") != "svc:mine" || r.text != "svc:mine" {
		t.Errorf("db01 has %q, the cursor is on %q", ownTags(m, "db01.example.org"), r.text)
	}
}

func TestTagsUnreadable(t *testing.T) {
	m, _ := withTags(t)
	m.tags, m.tagsErr = nil, "broken"
	if got := tagLines(m); got != "ENV::prod 1, ENV::test 1, SVC:web 1, only 1" {
		t.Errorf("tags of the list: %s", got)
	}
	for _, key := range []string{"n", "e", "D", "t"} {
		m.status = ""
		if typed(m, key); m.status != "broken" || m.menu != nil || m.prompt != nil {
			t.Errorf("%s: status %q", key, m.status)
		}
	}
}

// The view keeps the spelling of a group as typed and only points out that others differ.
func TestTagViewSpelling(t *testing.T) {
	m, _ := withTags(t)
	const advice = "Other tags have ENV, not Env."
	if typed(m, "n", "Env::new"); !strings.Contains(screen(m), advice) {
		t.Errorf("no advice for a new tag\n%s", screen(m))
	}
	typed(m, "esc")
	onTag(t, m, "ENV::dev")
	if typed(m, "e", "ctrl+u", "Env::dev"); !strings.Contains(screen(m), advice) {
		t.Errorf("no advice for another name\n%s", screen(m))
	}
	if typed(m, "enter"); ownTags(m, "web02") != "Env::dev SVC:web" {
		t.Errorf("saved: %s", ownTags(m, "web02"))
	}
	// The list keeps its SVC:web, so there are still others.
	onTag(t, m, "SVC:web")
	if typed(m, "e", "ctrl+u", "Svc:web"); !strings.Contains(screen(m), "Other tags have SVC, not Svc.") {
		t.Errorf("no advice next to the tag of the list\n%s", screen(m))
	}
	typed(m, "esc")
	// Nobody else uses this group, so there is nothing to compare it with.
	if err := m.tags.Set([]string{"web01"}, []string{"Team::a"}); err != nil {
		t.Fatal(err)
	}
	onTag(t, m, "Team::a")
	if typed(m, "e", "ctrl+u", "TEAM::a"); strings.Contains(screen(m), "Other tags") {
		t.Errorf("advice without other tags\n%s", screen(m))
	}
}
