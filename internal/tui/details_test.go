package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/crypto/ssh"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/sshtest"
	"github.com/NemesisRE/ssc/internal/state"
)

// What informs or asks opens in the middle, not where the lists are.
func TestDialogsAreCentered(t *testing.T) {
	for _, size := range [][2]int{{160, 40}, {100, 24}, {60, 12}} {
		m := start(t, size[0], size[1])
		for _, open := range []func(){func() { press(m, "?") }, func() { m.confirm("Really?", "Yes", &edit.Plan{Preview: "Host a"}, nil, nil) }} {
			open()
			if m.menu == nil {
				t.Fatalf("%v: nothing is open", size)
			}
			b := m.menuBox(m.menu)
			bottom := b.y + b.rows + b.note + len(b.foot) + 3
			if left, right := b.x, size[0]-b.x-b.width-4; left < 0 || right < 0 || left-right > 1 || right-left > 1 {
				t.Errorf("%v %s: %d cells on the left, %d on the right", size, m.menu.title, left, right)
			}
			if above, below := b.y, size[1]-1-bottom; above < 0 || below < 0 || above-below > 1 || below-above > 1 {
				t.Errorf("%v %s: %d lines above, %d below", size, m.menu.title, above, below)
			}
			for l := range strings.SplitSeq(screen(m), "\n") {
				if ansi.StringWidth(l) > size[0] {
					t.Errorf("%v: too wide: %q", size, l)
				}
			}
			press(m, "esc")
		}
	}
}

func TestToggleDetails(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	m := start(t, 140, 30)
	m.loadView(file)
	if s := screen(m); !strings.Contains(s, "Source") {
		t.Fatalf("no details:\n%s", s)
	}
	press(m, "d")
	if s := screen(m); strings.Contains(s, "Source") || m.listWidth() != 140 || m.menu != nil {
		t.Errorf("the details must close and leave their room to the list:\n%s", s)
	}
	again := start(t, 140, 30)
	if again.loadView(file); again.showsDetails() {
		t.Error("the next start must remember it")
	}
	if press(m, "d"); !m.showsDetails() {
		t.Error("d must open them again")
	}

	m = start(t, 80, 24)
	press(m, "d")
	if s := screen(m); m.menu == nil || !strings.Contains(s, "Connection") {
		t.Errorf("a narrow window shows the details in the middle:\n%s", s)
	}
	if press(m, "d"); m.menu != nil {
		t.Error("d must close them")
	}
}

func TestHostDetailOrder(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.height = 60
	// Pick a host with an alias and a pattern origin, then add tags.
	target := "db01"
	m.selectHost(target)
	idx, ok := m.selected()
	if !ok {
		t.Fatal("db01 not selected")
	}
	m.survey.Hosts[idx].Aliases = []string{"db01.internal.example.com"}
	if err := m.tags.Set(m.survey.Hosts[idx].Names(), []string{"ENV::prod", "SVC:db"}); err != nil {
		t.Fatal(err)
	}

	sectionLine := func(lines []string, title string) int {
		t.Helper()
		for i, l := range lines {
			if strings.Contains(ansi.Strip(l), title) {
				return i
			}
		}
		t.Fatalf("section %q not found in:\n%s", title, ansi.Strip(strings.Join(lines, "\n")))
		return -1
	}

	order := []string{"Connection", "Aliases", "Tags", "Activity", "Command", "Source", "Patterns", "Host key"}
	withoutActivity := m.detail()
	prev := -1
	posBefore := make(map[string]int, len(order))
	for _, title := range order {
		at := sectionLine(withoutActivity, title)
		if at <= prev {
			t.Errorf("%q (line %d) should appear after previous section (line %d)", title, at, prev)
		}
		posBefore[title] = at
		prev = at
	}
	if s := ansi.Strip(strings.Join(withoutActivity, "\n")); !strings.Contains(s, "never") || !strings.Contains(s, "Connections   0") || !strings.Contains(s, "today") {
		t.Errorf("a host without connections should say so:\n%s", s)
	}

	now := time.Date(2026, 12, 29, 13, 37, 0, 0, time.Local)
	m.now = func() time.Time { return now }

	// Connections to another host keep db01 at 0 since that date without moving anything.
	m.last = state.Log{"other": {now.AddDate(0, 0, -5)}}
	withOther := m.detail()
	if s := ansi.Strip(strings.Join(withOther, "\n")); !strings.Contains(s, "never") || !strings.Contains(s, "0 since ") {
		t.Errorf("an unused host with other activity should say so:\n%s", s)
	}
	if len(withOther) != len(withoutActivity) {
		t.Errorf("other activity changed the height from %d to %d lines", len(withoutActivity), len(withOther))
	}
	for _, title := range order {
		if at := sectionLine(withOther, title); at != posBefore[title] {
			t.Errorf("other activity shifted %q from line %d to line %d", title, posBefore[title], at)
		}
	}

	// Connections fill the chart that is already there, nothing moves.
	m.last = state.Log{strings.ToLower(m.survey.Hosts[idx].Name): {now.AddDate(0, 0, -5), now}}
	withActivity := m.detail()
	if len(withActivity) != len(withoutActivity) {
		t.Errorf("activity changed the height from %d to %d lines", len(withoutActivity), len(withActivity))
	}
	for _, title := range order {
		if at := sectionLine(withActivity, title); at != posBefore[title] {
			t.Errorf("activity shifted %q from line %d to line %d", title, posBefore[title], at)
		}
	}

	// A host without tags still has the section, with as many lines.
	if err := m.tags.Set(m.survey.Hosts[idx].Names(), nil); err != nil {
		t.Fatal(err)
	}
	untagged := m.detail()
	for _, title := range order {
		if at := sectionLine(untagged, title); at != posBefore[title] {
			t.Errorf("removing the tags shifted %q from line %d to line %d", title, posBefore[title], at)
		}
	}
	if s := ansi.Strip(strings.Join(untagged, "\n")); !strings.Contains(s, "None") {
		t.Errorf("an untagged host should say so:\n%s", s)
	}

	// A host without aliases still has the section, with as many lines.
	m.survey.Hosts[idx].Aliases = nil
	noAliases := m.detail()
	if len(noAliases) != len(withoutActivity) {
		t.Errorf("removing aliases changed the height from %d to %d lines", len(withoutActivity), len(noAliases))
	}
	for _, title := range order {
		if at := sectionLine(noAliases, title); at != posBefore[title] {
			t.Errorf("removing aliases shifted %q from line %d to line %d", title, posBefore[title], at)
		}
	}
	aliasSection := ansi.Strip(strings.Join(noAliases[posBefore["Aliases"]:posBefore["Tags"]], "\n"))
	if !strings.Contains(aliasSection, "None") {
		t.Errorf("a host without aliases should show None under Aliases:\n%s", aliasSection)
	}

	// Changing the number of host key lines must not shift sections above Host key.
	linesNoKeys := m.detail()
	keyA, _ := sshtest.Key(t, "")
	keyB, _ := sshtest.Key(t, "")
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	entry := m.survey.Settings[idx].HostName + " "
	content := entry + string(ssh.MarshalAuthorizedKey(keyA.PublicKey())) + entry + string(ssh.MarshalAuthorizedKey(keyB.PublicKey()))
	if err := os.WriteFile(knownHosts, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	m.survey.Settings[idx].Known.User = knownHosts
	m.survey.Settings[idx].Known.Global = ""
	m.survey.Settings[idx].Known.Command = ""
	m.keys.files = nil
	linesWithKeys := m.detail()
	if len(linesWithKeys) <= len(linesNoKeys) {
		t.Fatalf("expected saved host keys to add lines: %d <= %d", len(linesWithKeys), len(linesNoKeys))
	}
	for _, title := range order[:len(order)-1] {
		if at := sectionLine(linesWithKeys, title); at != posBefore[title] {
			t.Errorf("host keys shifted %q from line %d to line %d", title, posBefore[title], at)
		}
	}
}
