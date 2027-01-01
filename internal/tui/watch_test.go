package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestChangesOfOthers(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	added := filepath.Join(dir, "config.d", "20-more.conf")
	m.settings = filepath.Join(dir, "config.yaml")
	look := func() { t.Helper(); settle(m, m.look(false)) }
	look()
	m.status = ""
	if look(); m.status != "" {
		t.Errorf("nothing has changed, but ssc says %q", m.status)
	}

	// The cursor stays on its row in every view, also in those that are not open.
	typed(m, "j")
	name := current(m)
	m.show(tabPatterns)
	m.cursor[tabPatterns] = m.rowCount() - 1
	row, _ := m.selected()
	pattern := m.survey.Patterns[row].Title()
	write(t, added, "Host aa01\n  HostName 192.0.2.9\nHost *.a.example.org\n  User a\n")
	look()
	if row, _ := m.selected(); m.survey.Patterns[row].Title() != pattern {
		t.Errorf("the cursor is on %s instead of %s", m.survey.Patterns[row].Title(), pattern)
	}
	m.show(tabHosts)
	if !strings.Contains(hostNames(m), "aa01") || current(m) != name {
		t.Errorf("hosts %s, the cursor is on %s instead of %s", hostNames(m), current(m), name)
	}
	if !strings.Contains(m.status, "read it again") {
		t.Errorf("ssc says %q", m.status)
	}

	// A menu belongs to the rows as they were.
	typed(m, "1", "m")
	if m.menu == nil {
		t.Fatal("no menu")
	}
	pending := m.survey
	write(t, added, "Host bb01\n  HostName 192.0.2.9\n")
	if look(); m.survey != pending {
		t.Error("the config was read below an open menu")
	}
	if m.look(true) == nil {
		t.Error("an open menu ends the regular looks for good")
	}
	typed(m, "esc")
	if look(); !strings.Contains(hostNames(m), "bb01") || strings.Contains(hostNames(m), "aa01") {
		t.Errorf("hosts after the menu: %s", hostNames(m))
	}

	// What was looked up before a change of our own is old.
	write(t, added, "Host cc01\n  HostName 192.0.2.9\n")
	late := m.look(false)()
	settle(m, m.load(true))
	mine := m.survey
	if m.Update(late); m.survey != mine {
		t.Error("an old look has replaced a newer config")
	}

	// A file that ssc is just writing can be taken back.
	_ = m.writing.do(func() error {
		write(t, added, "Host dd01\n  HostName 192.0.2.9\n")
		if msg, ok := m.look(false)().(lookedMsg); !ok || msg.survey != nil || msg.digest != "" {
			t.Errorf("read during a change: %+v", msg)
		}
		write(t, added, "Host cc01\n  HostName 192.0.2.9\n")
		return nil
	})

	// Tags and settings.
	other, err := tags.Open(m.tagFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Set([]string{"cc01"}, []string{"important"}); err != nil {
		t.Fatal(err)
	}
	if err := config.Set(m.settings, "unused_after_days", 30); err != nil {
		t.Fatal(err)
	}
	look()
	if got := m.tags.Get([]string{"cc01"}); len(got) != 1 || m.own.UnusedAfter() != 30 {
		t.Errorf("tags %q, %d days", got, m.own.UnusedAfter())
	}
	write(t, m.settings, "unused_after_days: [\n")
	if look(); m.own.UnusedAfter() != 30 || m.settingsErr == "" {
		t.Errorf("a broken file has changed the settings: %d days, %q", m.own.UnusedAfter(), m.settingsErr)
	}

	// A file that is just being replaced is no reason for a message.
	main := filepath.Join(dir, "config")
	if err := os.Rename(main, main+".new"); err != nil {
		t.Fatal(err)
	}
	m.status = ""
	if look(); m.status != "" || m.survey == nil {
		t.Errorf("ssc says %q", m.status)
	}
	if look(); m.status == "" {
		t.Error("a config that stays away needs a message")
	}
}

// TestDraftSurvivesOthers keeps changes of a list that another window has removed.
func TestDraftSurvivesOthers(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.settings, m.lists.dir = filepath.Join(dir, "config.yaml"), filepath.Join(dir, "lists")
	write(t, m.settings, "lists:\n- name: infra\n  file: /nope/infra.yaml\n")
	settle(m, m.look(false))
	if len(m.lists.all) != 1 {
		t.Fatalf("%d lists", len(m.lists.all))
	}
	m.lists.all[0].edits = []hostlist.Edit{hostlist.Change{New: &hostlist.Host{Name: "web09.example.com"}}}
	write(t, m.settings, "lists: []\n")
	if settle(m, m.look(false)); len(m.unsaved()) != 1 {
		t.Error("the draft is gone")
	}
	m.lists.all[0].edits = nil
	m.lists.edit = "infra"
	m.show(tabList)
	if settle(m, m.look(false)); len(m.lists.all) != 0 || m.tab != tabHosts {
		t.Errorf("%d lists, view %d", len(m.lists.all), m.tab)
	}
}

func TestDigest(t *testing.T) {
	dir := t.TempDir()
	main, more := filepath.Join(dir, "config"), filepath.Join(dir, "more.conf")
	write(t, main, "Include \""+filepath.ToSlash(dir)+"/*.conf\"\n")
	seen := map[string]bool{}
	for i, change := range []func(){
		func() {},
		func() { write(t, more, "Host a\n") },
		func() { write(t, more, "Host b\n") }, // the same size, perhaps within one tick of the clock
		func() { write(t, filepath.Join(dir, "z.conf"), "") },
	} {
		change()
		var last string
		for range 2 {
			c, err := sshconfig.Load(main)
			if err != nil {
				t.Fatal(err)
			}
			if last != "" && c.Digest != last {
				t.Errorf("step %d: the digest changes by itself", i)
			}
			last = c.Digest
		}
		if seen[last] {
			t.Errorf("step %d: the digest has not changed", i)
		}
		seen[last] = true
	}
}
