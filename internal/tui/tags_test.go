package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

// Hosts take over the tags of their patterns, and what they say themselves wins.
func TestTagsOfPatterns(t *testing.T) {
	m, _ := realConfig(t, "Host web01.example.com db01.example.com\n  User me\nHost other.example.org\n  User me\n"+
		"Host *.example.com\n  Port 2222\nMatch exec \"true\"\n  Compression yes\nHost *\n  ServerAliveInterval 9\n", "")
	of := func(name string) string {
		i := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return containsFold(h.Names(), name) })
		return strings.Join(m.tagsOf(i), " ")
	}
	on := func(pattern string) {
		t.Helper()
		typed(m, "4")
		m.cursor[tabPatterns] = slices.IndexFunc(m.survey.Patterns, func(b sshconfig.Block) bool { return b.Patterns[0] == pattern })
	}
	want := func(web, other string) {
		t.Helper()
		if of("web01.example.com") != web || of("other.example.org") != other {
			t.Errorf("web01 %q, other %q, want %q, %q, status %q", of("web01.example.com"), of("other.example.org"), web, other, m.status)
		}
	}
	on("*")
	typed(m, "t", "n", "ENV::dev", "enter", "n", "everywhere", "enter", "esc")
	on("*.example.com")
	typed(m, "t", "n", "ENV::prod", "enter")
	if s := screen(m); !strings.Contains(s, "Tags of Host *.example.com") {
		t.Errorf("the menu is gone:\n%s", s)
	}
	typed(m, "esc")
	want("ENV::prod everywhere", "ENV::dev everywhere")
	if s := screen(m); !strings.Contains(s, "prod") {
		t.Errorf("the details have no tags:\n%s", s)
	}

	typed(m, "1")
	m.selectHost("web01.example.com")
	typed(m, "t")
	if s := screen(m); !strings.Contains(s, "From a pattern") || !strings.Contains(s, "ENV::prod  (Host *.example.com)") || strings.Contains(s, "ENV::dev") {
		t.Errorf("the menu of the host:\n%s", s)
	}
	typed(m, "n", "ENV::test", "enter", "esc")
	want("ENV::test everywhere", "ENV::dev everywhere")
	typed(m, "ctrl+z")
	want("ENV::prod everywhere", "ENV::dev everywhere")

	// The tags follow a pattern that changes in ssc, and go with it.
	on("*.example.com")
	typed(m, "e", "ctrl+u", "*.example.org", "ctrl+s")
	want("ENV::dev everywhere", "ENV::prod everywhere")
	on("*.example.org")
	typed(m, "D")
	pickItem(t, m, "Delete")
	want("ENV::dev everywhere", "ENV::dev everywhere")
	typed(m, "ctrl+z")
	want("ENV::dev everywhere", "ENV::prod everywhere")

	on("exec")
	typed(m, "t")
	if m.menu != nil || !strings.Contains(m.status, "Only ssh knows") {
		t.Errorf("status %q", m.status)
	}
}

// The form of a pattern has the same field as that of a host.
func TestPatternFormTags(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.override\nInclude @DIR@/config.d/*.conf\nHost *\n  ServerAliveInterval 9\n",
		"Host web01.example.com\n  User me\nHost *.example.com\n  Port 2222\n")
	on := func(pattern string) {
		t.Helper()
		typed(m, "4")
		m.cursor[tabPatterns] = slices.IndexFunc(m.survey.Patterns, func(b sshconfig.Block) bool { return b.Patterns[0] == pattern })
	}
	field := func(text string) {
		t.Helper()
		m.form.cursor = slices.IndexFunc(m.form.fields, func(in *input) bool { return in.label == "Tags" })
		typed(m, "ctrl+u")
		if text != "" {
			typed(m, text)
		}
		settle(m, m.replan())
	}
	want := func(pattern, list string) {
		t.Helper()
		if got := strings.Join(m.tags.Get([]string{"Host " + pattern}), " "); got != list || m.form != nil {
			t.Errorf("%s has %q, want %q, status %q", pattern, got, list, m.status)
		}
	}
	on("*.example.com")
	typed(m, "e")
	field("ENV::prod, ENV::dev")
	if m.form.err == "" {
		t.Error("two values of ENV are accepted")
	}
	field("ENV::prod, SVC:web")
	typed(m, "ctrl+s")
	want("*.example.com", "ENV::prod SVC:web")
	if got := m.tagsOf(0); len(got) != 2 {
		t.Errorf("the host has %q", got)
	}
	typed(m, "ctrl+z")
	want("*.example.com", "")
	typed(m, "ctrl+y")
	want("*.example.com", "ENV::prod SVC:web")

	// Another text and other tags at once.
	on("*.example.com")
	typed(m, "e", "ctrl+u", "web*")
	field("SVC:web")
	typed(m, "ctrl+s")
	want("*.example.com", "")
	want("web*", "SVC:web")
	on("web*")
	typed(m, "e")
	field("")
	typed(m, "ctrl+s")
	want("web*", "")

	// A new pattern does not take over what an old one has left.
	if err := m.tags.Set([]string{"Host db*"}, []string{"old"}); err != nil {
		t.Fatal(err)
	}
	typed(m, "n", "db*", "tab", "tab", "me")
	typed(m, "ctrl+s")
	want("db*", "")

	// ssc does not change the main file, but the tags are not in there.
	on("*")
	typed(m, "e")
	field("everywhere")
	typed(m, "ctrl+s")
	want("*", "everywhere")
	if _, err := os.Stat(filepath.Join(dir, "config.override")); err == nil {
		t.Error("only for a tag, config.override was written")
	}

	m.tags = brokenTags(t)
	on("db*")
	typed(m, "e")
	field("new")
	typed(m, "ctrl+s")
	if !strings.Contains(m.status, "The tags could not be saved") {
		t.Errorf("status %q", m.status)
	}
}

// brokenTags cannot be saved.
func brokenTags(t *testing.T) *tags.Store {
	t.Helper()
	blocker := filepath.Join(t.TempDir(), "blocker")
	store, err := tags.Open(filepath.Join(blocker, "tags.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return store
}

// Many tags do not fill the form. The field with the cursor shows all, because it is a text.
func TestTagsInForm(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	list := []string{"ENV::prod", "SVC:web", "important", "SVC:db"}
	for _, h := range m.survey.Hosts {
		if err := m.tags.Set(h.Names(), list); err != nil {
			t.Fatal(err)
		}
	}
	typed(m, "e")
	in := fieldAt(t, m, "Tags")
	m.form.cursor = 0
	if s := screen(m); !strings.Contains(s, "ENV::prod, SVC:web +2 ▾") || strings.Contains(s, "important, SVC:db") {
		t.Errorf("two tags fit and two are counted:\n%s", s)
	}
	m.form.cursor = slices.Index(m.form.fields, in)
	if s := screen(m); !strings.Contains(s, "ENV::prod, SVC:web, important, SVC:db") {
		t.Errorf("while editing, all tags are there:\n%s", s)
	}
	if got := splitTags(in.value()); !slices.Equal(got, list) {
		t.Errorf("the value must stay complete: %q", got)
	}
	m.form = nil
	typed(m, "a", "e")
	if s := screen(m); !strings.Contains(s, "unchanged (ENV::prod, SVC:web +2)") {
		t.Errorf("the hint for several hosts is short, too:\n%s", s)
	}
}

// Wherever tags are to choose from, they have the same order, however their group is written.
func TestTagOrder(t *testing.T) {
	m := start(t, 120, 50)
	for _, e := range []struct{ host, tags string }{{"db01", "we, SVC:api, Env::WAN"}, {"web01.example.com", "ENV::LAN"}, {"gate", "ENV::dev"}} {
		if err := m.tags.Set([]string{e.host}, splitTags(e.tags)); err != nil {
			t.Fatal(err)
		}
	}
	labels := func() string {
		var out []string
		for _, it := range m.menu.items {
			out = append(out, strings.TrimLeft(it.label, " ☐□"))
		}
		return strings.Join(out, "|")
	}
	want := "ENV::prod|ENV::staging|ENV::test|ENV::dev|ENV::LAN|ENV::WAN|SVC:web|SVC:db|SVC:dns|SVC:mail|SVC:monitoring|SVC:api|we"
	if got := strings.Join(m.suggestTags(nil), "|"); got != want {
		t.Errorf("suggestions: %s", got)
	}
	press(m, "f")
	if got, want := labels(), "# ENV|dev (1)|LAN (1)|WAN (1)|# SVC|api (1)|Tags without a group|we (1)"; !strings.HasSuffix(got, want) {
		t.Errorf("filter: %s", got)
	}
	press(m, "esc")

	m.selectHost("db01")
	press(m, "t")
	if got := labels(); got != "Env::WAN|SVC:api|we" {
		t.Errorf("tags of a host: %s", got)
	}
	press(m, "down", "D") // SVC:api, the second one there but not in the file
	if got := strings.Join(m.tags.Get([]string{"db01"}), "|"); got != "we|Env::WAN" {
		t.Errorf("after deleting: %s", got)
	}
	press(m, "n", "SVC:web", "enter")
	if at := m.menu.items[m.menu.cursor].label; at != "SVC:web" {
		t.Errorf("the cursor is on %q and not on the new tag", at)
	}
}

// A new tag is written like the others of its group. What is saved already stays.
func TestTagSpelling(t *testing.T) {
	m := start(t, 120, 50)
	saved := func(host string) string { return strings.Join(m.tags.Get([]string{host}), "|") }
	for host, list := range map[string][]string{"gate": {"ENV::LAN"}, "web01.example.com": {"ENV::dev"}, "db01": {"Env::WAN"}} {
		if err := m.tags.Set([]string{host}, list); err != nil {
			t.Fatal(err)
		}
	}
	m.selectHost("db01")
	press(m, "t", "n", "svc:web", "enter", "n", "Svc:db", "enter", "esc")
	if got := saved("db01"); got != "Env::WAN|svc:web|svc:db" {
		t.Errorf("new ones: %s", got)
	}
	if list, err := m.parseTags("Env::WAN, SVC:api", m.tags.Get([]string{"db01"})); err != nil || strings.Join(list, "|") != "Env::WAN|svc:api" {
		t.Errorf("in the form: %q, %v", list, err)
	}
	// Only its spelling changes, and that is what the user wants.
	press(m, "t", "e", "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "eNV::WAN", "enter", "esc")
	if got := saved("db01"); got != "eNV::WAN|svc:web|svc:db" {
		t.Errorf("edited: %s", got)
	}
	// For several hosts.
	m.selectHost("gate")
	press(m, " ", "t", "n", "SVC:mail", "enter", "esc")
	if got := saved("gate"); got != "ENV::LAN|svc:mail" {
		t.Errorf("marked: %s", got)
	}
}
