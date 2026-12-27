package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTeamList(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\nHost *.example.com\n  User me\n")
	m.settings, m.team.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "team")
	list := filepath.Join(dir, "hosts.yaml")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(list, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	created := filepath.Join(dir, "config.d", "zz-ssc-team.conf")
	const first = `version: 1
jump_hosts:
  - {name: gate, address: gate.example.com}
hosts:
  - {name: db01.example.com, jump: gate, port: 2222, tags: ["ENV::prod"]}
`
	write(first)

	typed(m, "g", "n", list, "enter")
	if !strings.Contains(m.status, "New version of the team lists: hosts") {
		t.Fatalf("status %q", m.status)
	}
	if _, err := os.Stat(created); err == nil {
		t.Fatal("nothing may change before a yes")
	}
	typed(m, "g", "enter")
	if s := screen(m); !strings.Contains(s, "Your logins go through them") || !strings.Contains(s, "+ gate: gate.example.com") || !strings.Contains(s, "+ db01.example.com") {
		t.Fatalf("no preview:\n%s", s)
	}
	typed(m, "down", "enter")
	if !strings.Contains(m.status, "Team list hosts taken over") {
		t.Fatalf("status %q", m.status)
	}
	m.selectHost("db01")
	if s := screen(m); !strings.Contains(s, "team hosts") || current(m) != "db01" || !strings.Contains(s, "2222") {
		t.Errorf("host is not there:\n%s", s)
	}
	if len(m.survey.Patterns) != 1 {
		t.Errorf("%d patterns, the values of team hosts are none", len(m.survey.Patterns))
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
	for _, key := range []string{"e", "d"} {
		typed(m, key)
		if m.form != nil || m.menu != nil || !strings.Contains(m.status, "comes from a team list") {
			t.Errorf("%s: status %q", key, m.status)
		}
	}

	// A mistake keeps the last state.
	write(strings.Replace(first, "port:", "prot:", 1))
	typed(m, "g", "r")
	if !strings.Contains(m.status, "Not up to date") || len(m.team.hosts) != 1 {
		t.Errorf("status %q", m.status)
	}
	if typed(m, "g"); !strings.Contains(screen(m), `unknown name "prot"`) {
		t.Errorf("the reason is missing:\n%s", screen(m))
	}
	typed(m, "esc")
	write(first)
	typed(m, "g", "r")
	if !strings.Contains(m.status, "up to date") {
		t.Errorf("status %q", m.status)
	}

	typed(m, "g", "d", "down", "enter")
	if !strings.Contains(m.status, "no longer used") || len(m.survey.Hosts) != 1 || len(m.own.TeamLists) != 0 {
		t.Errorf("status %q, %d hosts", m.status, len(m.survey.Hosts))
	}
	if _, err := os.Stat(created); err == nil {
		t.Error("the file must go away")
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
