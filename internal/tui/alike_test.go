package tui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/reach"
)

// The tests in this file hold what one window or form does to what the others do.

// pickedItems are the selected items of the open menu, without what stands behind the name.
func pickedItems(m *model) string {
	var out []string
	for _, it := range m.menu.items {
		if it.picked {
			out = append(out, strings.Fields(it.label)[1])
		}
	}
	return strings.Join(out, " ")
}

// atItem is the name of the item under the cursor.
func atItem(m *model) string {
	return strings.Join(strings.Fields(m.menu.items[m.menu.cursor].label)[1:], " ")
}

func TestFilterKeepsCursor(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "f", "down")
	want := atItem(m)
	if typed(m, " "); atItem(m) != want { // the item to clear the filter has come above it
		t.Errorf("Space moves the cursor from %q to %q", want, atItem(m))
	}
	if typed(m, " "); atItem(m) != want || len(m.filter) > 0 {
		t.Errorf("the second Space must undo the first, now at %q with %v", atItem(m), m.filter)
	}
}

func TestSelectSpanInMenu(t *testing.T) {
	m := eightHosts(t)
	m.settings, m.lists.dir = filepath.Join(t.TempDir(), "ssc.yaml"), t.TempDir()
	toLists(m)
	typed(m, "n", "down", "enter", "down", "down", "enter", filepath.Join(t.TempDir(), "team.yaml"), "enter", "enter")
	wantTitle(t, m, "Select the hosts")
	want := func(when, names string) {
		t.Helper()
		got := strings.NewReplacer("web", "", ".example.com", "").Replace(pickedItems(m))
		if got != names {
			t.Errorf("%s: %q selected, want %q", when, got, names)
		}
	}
	typed(m, "home", "shift+down", "shift+down")
	want("with Shift", "1 2 3")
	typed(m, "shift+up")
	want("shorter", "1 2")
	typed(m, "down", "down", " ", "down", "down", "-")
	want("up to here", "1 2 4 5 6")
	typed(m, "end", "shift+down")
	want("a new one at the end", "1 2 4 5 6 8")
	typed(m, "home", " ", "down", "-")
	want("taken back", "4 5 6 8")
	typed(m, "a", "a")
	want("none", "")
	typed(m, "-")
	want("without a start it is only this one", "2")
	wantTitle(t, m, "Select the hosts")
}

func TestShiftWithoutBoxes(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "o", "shift+down")
	if m.menu == nil || m.menu.cursor != 1 {
		t.Error("Shift must move in a menu without boxes")
	}
	if typed(m, "-"); m.menu == nil || m.menu.cursor != 1 {
		t.Error("there is nothing to select")
	}
}

func TestAllListsOrNone(t *testing.T) {
	m, dir := wizardModel(t)
	repo := listRepository(t, dir, map[string]string{"one.yaml": "version: 1\n", "two.yaml": "version: 1\n"})
	toLists(m)
	typed(m, "n", "enter", "enter", repo, "enter")
	wantTitle(t, m, "Which lists?")
	if typed(m, "a"); pickedItems(m) != "one.yaml two.yaml" {
		t.Errorf("all: %q", pickedItems(m))
	}
	if typed(m, "a"); pickedItems(m) != "" {
		t.Errorf("none: %q", pickedItems(m))
	}
}

func TestLettersInSettings(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, ",", "j", "j")
	icons := m.form.fields[2]
	if m.form.cursor != 2 {
		t.Fatalf("j leads to field %d", m.form.cursor)
	}
	was := icons.chosen
	m.settings = filepath.Join(t.TempDir(), "ssc.yaml")
	if typed(m, "l"); icons.chosen == was {
		t.Error("l must change the value like →")
	}
	typed(m, "h", "k")
	if icons.chosen != was || m.form.cursor != 1 {
		t.Errorf("value %d, field %d", icons.chosen, m.form.cursor)
	}
	typed(m, "enter", "ctrl+d")
	if m.form.drop.cursor == 0 {
		t.Error("Ctrl+D must move in the list")
	}
	typed(m, "ctrl+u", "q")
	if m.form == nil || m.form.drop != nil {
		t.Error("q must close only the list")
	}
	if typed(m, "q"); !nothingOpen(m) || m.leaving() {
		t.Error("q must close the settings, and nothing else")
	}
}

func TestListKeysInOptions(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n")
	m.form.cursor = slices.IndexFunc(m.form.fields, func(in *input) bool { return in.opts != nil })
	typed(m, "enter")
	first := m.form.drop.cursor
	if typed(m, "ctrl+d"); m.form.drop.cursor <= first {
		t.Error("Ctrl+D must move in the options")
	}
	if typed(m, "ctrl+b"); m.form.drop.cursor != first {
		t.Error("Ctrl+B must lead back")
	}
	if typed(m, "q"); m.form == nil || m.form.drop != nil {
		t.Error("q must close the options")
	}
}

func TestPromptSavesLikeForm(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "t", "n", "pgdown")
	if m.prompt.picked != menuPage-1 && m.prompt.picked != len(m.prompt.matches())-1 {
		t.Errorf("PgDn leads to %d", m.prompt.picked)
	}
	if typed(m, "pgup"); m.prompt.picked != -1 {
		t.Errorf("PgUp leads to %d", m.prompt.picked)
	}
	typed(m, "important", "ctrl+s")
	if m.prompt != nil || !strings.Contains(m.status, "Tag important set") {
		t.Errorf("Ctrl+S does not save, status %q", m.status)
	}
}

func TestDeleteCommandAsks(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.settings = filepath.Join(dir, "ssc.yaml")
	c := config.Command{Name: "editor", Run: "code {{name}}"}
	if !m.saveCommand(nil, &c, "") {
		t.Fatal(m.status)
	}
	typed(m, "!", "D")
	sees(t, m, "Really delete editor?", "code {{name}}")
	if typed(m, "enter"); len(m.own.Commands) != 1 || m.menu == nil {
		t.Error("Cancel comes first and leads back")
	}
	typed(m, "D", "down", "enter")
	if len(m.own.Commands) != 0 {
		t.Error("not deleted")
	}
	sees(t, m, "No command yet")
}

func TestEnterNamesAnswer(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "n", "x", "esc", "down")
	sees(t, m, "Discard changes?", "Enter  Discard")
}

func TestPatternWithoutHosts(t *testing.T) {
	m, _ := realConfig(t, mainText, workText+"\nHost *.example.net\n  User y\n")
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 40}) // otherwise the hosts are beside it
	m.show(tabPatterns)
	m.cursor[tabPatterns] = slices.IndexFunc(m.visible(tabPatterns), func(i int) bool { return m.survey.Patterns[i].Patterns[0] == "*.example.net" })
	lines := ansi.Strip(strings.Join(m.detail(), "\n"))
	if _, hosts, ok := strings.Cut(lines, "Applies to (0)"); !ok || !strings.Contains(strings.Split(hosts, "Source")[0], "None") {
		t.Errorf("an empty section:\n%s", lines)
	}
}

func TestFilterPatterns(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.show(tabPatterns)
	all := len(m.visible(tabPatterns))
	if all < 2 {
		t.Fatalf("too few patterns:\n%s", screen(m))
	}
	typed(m, "end")
	row, _ := m.selected()
	title := m.survey.Patterns[row].Title()
	if err := m.tags.Set([]string{title}, []string{"ENV:prod"}); err != nil {
		t.Fatal(err)
	}
	typed(m, "f")
	sees(t, m, "Source", "# ENV")
	pickItem(t, m, "□ prod (1)")
	typed(m, "esc")
	if got := m.visible(tabPatterns); len(got) != 1 || got[0] != row {
		t.Errorf("only %s has the tag, got %v", title, got)
	}
	sees(t, m, "ENV: prod")
	typed(m, "f", "home", "enter")
	if len(m.visible(tabPatterns)) != all {
		t.Errorf("the filter is still there:\n%s", screen(m))
	}
}

func TestCheckJumpHosts(t *testing.T) {
	m, _ := realConfig(t, "Host a\n  HostName 192.0.2.1\n  ProxyJump gate\nHost gate\n  HostName 192.0.2.9\n", "")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.show(tabBastions)
	sees(t, m, "Reachable", "not checked")
	for _, key := range []string{"p", "P"} {
		if cmd := press(m, key); cmd == nil || !m.reach.waiting["gate"] {
			t.Fatalf("%s checks nothing, status %q", key, m.status)
		}
		target := m.bastionTargets(0)[0].target()
		m.Update(reachMsg{host: "gate", target: target, result: reach.Result{State: reach.Down, Err: reach.ErrNoAnswer}})
		sees(t, m, "○ no (", "no answer")
	}
}

func TestPatternOnlySSHKnows(t *testing.T) {
	m, _ := realConfig(t, "Match exec \"false\"\n  User me\nHost web01\n  HostName 192.0.2.1\n", "")
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 40})
	m.show(tabPatterns)
	typed(m, "d")
	sees(t, m, "Applies to", "Only ssh knows to which hosts it applies.")
}

func TestMarksForOneAndSeveral(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, ",")
	sees(t, m, "○ off  ◉ on")
	store, err := network.Open(filepath.Join(t.TempDir(), "networks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m.networks.store = store
	if err := store.ChangeNetwork(hostlist.NetworkChange{New: &hostlist.Network{Name: "corp", Subnets: []string{"10.0.0.0/8"}}}); err != nil {
		t.Fatal(err)
	}
	typed(m, "esc", "N")
	sees(t, m, "○ corp")
	typed(m, "esc", "f")
	sees(t, m, "□ direct")
}
