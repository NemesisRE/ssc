package tui

import (
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/panes"
)

func nothingOpen(m *model) bool { return m.menu == nil && m.form == nil && m.prompt == nil }

func TestSameKeyClosesWindow(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.archive.path = filepath.Join(dir, "archive.yaml")
	m.openArchive()
	in(m, panes.Place{Kind: panes.Tmux})
	addSnippets(t, m)
	addNetworks(t, m)
	for _, k := range []string{"f", "o", "t", "m", "?", ",", ".", "N", "K", "W", "J", "y", "D", "x"} {
		m.show(tabHosts)
		if typed(m, k); nothingOpen(m) {
			t.Errorf("%s opens nothing, status %q", k, m.status)
		}
		if typed(m, k); !nothingOpen(m) || m.tab != tabHosts {
			t.Errorf("the second %s does not close what the first one has opened", k)
			m.menu, m.form, m.prompt = nil, nil, nil
		}
	}
}

func TestSameKeyInsideWindow(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	if typed(m, "f", "end", "enter", "f"); !nothingOpen(m) || len(m.filter) == 0 {
		t.Error("f must close the filter and keep what is selected there")
	}
	m.filter = map[string][]string{}
	typed(m, "m", "t")
	if typed(m, "t"); !nothingOpen(m) {
		t.Error("t must close the tags that were opened from the menu of the row")
	}
	// Another key does not close it, and a text takes the letter.
	typed(m, "f", "o")
	if m.menu == nil {
		t.Error("o has closed the filter")
	}
	typed(m, "f", "n", "n")
	if m.form == nil || m.form.fields[m.form.cursor].value() != "n" {
		t.Error("the second n must be text in the form")
	}
	// A question about a form leads back to it.
	typed(m, "esc")
	if m.menu == nil {
		t.Fatal("no question about the text")
	}
	if typed(m, "n"); m.form == nil {
		t.Error("the text is lost")
	}
}

func TestSameKeyInSettings(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, ",", "enter")
	if m.form == nil || m.form.drop == nil {
		t.Fatal("no themes to choose")
	}
	if typed(m, ","); !nothingOpen(m) {
		t.Error("the settings are still open")
	}
}

func TestSameKeyAfterMouse(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "f", "f")
	m.Update(tea.MouseClickMsg{X: 5, Y: m.layout().rows, Button: tea.MouseRight})
	if m.menu == nil {
		t.Fatal("no menu of the row")
	}
	if typed(m, "m"); m.menu != nil {
		t.Error("m must close the menu of a right click, too")
	}
	typed(m, "f", "f")
	if m.Update(tea.MouseClickMsg{X: 5, Y: m.layout().rows, Button: tea.MouseLeft}); m.opener != "" {
		t.Errorf("%s has opened nothing that the mouse opens", m.opener)
	}
}

func TestSameKeyInWizard(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.opener = "n"
	first := &menu{title: "first"}
	m.wizardStep(first, nil)
	m.wizardStep(&menu{title: "second"}, first)
	if typed(m, "n"); m.menu == nil || m.menu.title != "second" {
		t.Error("n must not throw away the steps before")
	}
	m.openMenu(first)
	if typed(m, "n"); m.menu != nil {
		t.Error("nothing was entered yet, so n closes the first step")
	}
}

func TestSameKeyLeavesView(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addNetworks(t, m)
	for _, c := range []struct {
		key  string
		view tab
	}{{"6", tabNetworks}, {"8", tabTags}, {"I", tabImport}, {"X", tabExport}, {"Z", tabCleanup}, {"R", tabArchive}, {"S", tabShared}} {
		m.show(tabTunnels)
		if typed(m, c.key); m.view() != c.view {
			t.Errorf("%s leads to %d, not %d", c.key, m.view(), c.view)
		}
		if typed(m, c.key); m.view() != tabTunnels {
			t.Errorf("the second %s must lead back", c.key)
		}
	}
	// What has a title at the top is no short visit.
	if typed(m, "4", "4"); m.view() != tabPatterns {
		t.Error("4 must stay at the patterns")
	}
	// H asks first if there is a host.
	typed(m, "1", "H", "H")
	if m.tab != tabKeys {
		t.Fatal("no host keys")
	}
	if typed(m, "H"); m.view() != tabHosts {
		t.Error("H must lead back from the host keys")
	}
	someResults(m)
	if typed(m, "Y"); m.tab != tabResults {
		t.Fatal("no results")
	}
	if typed(m, "Y"); m.view() != tabHosts {
		t.Error("Y must lead back from the results")
	}
}

func TestSameKeyForExport(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.lists.dir = t.TempDir()
	m.own.Lists = []config.List{{Name: "infra", SSH: "gate", Path: "/srv/infra.yaml"}}
	m.openLists()
	m.Update(listsMsg{found: map[string]fetched{"infra": {list: hostlist.List{Hosts: []hostlist.Host{{Name: "web01.example.com"}}}}}})
	if typed(m, "X"); m.tab != tabExport || m.menu == nil {
		t.Fatal("X must ask for the target")
	}
	if typed(m, "X"); m.tab != tabHosts || m.menu != nil {
		t.Error("the second X must take back both the view and the question")
	}
	typed(m, "X", "esc", "X")
	if m.tab != tabExport || m.menu == nil {
		t.Fatal("X must ask for another target")
	}
	if typed(m, "X"); m.tab != tabExport || m.menu != nil {
		t.Error("X must close only the question if the view was open before")
	}
}
