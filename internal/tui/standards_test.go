package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/panes"
)

// The tests in this file hold the rules for the interface in CONTRIBUTING.md.
// TestRandomInput checks depth and checkPlaces after every key and click.

// meanings are the texts that a key may have. A key means the same everywhere, only
// the words fit the view. Do not add a second meaning: take another key.
var meanings = map[string][]string{
	"a": {"reachable, all or none", "select all or none"},
	"A": {"log in"},
	"b": {"jump host on or off"},
	"B": {"restore a backup"},
	"c": {"correct"},
	"C": {"check the setup of the SSH config"},
	"d": {"details", "preview on or off"},               // what there is to see about the row
	"D": {"delete", "disconnect", "stop using", "stop"}, // what is lost comes back only by hand
	"e": {"edit"},
	"E": {"open in your editor"},
	"f": {"filter"},
	"F": {"favorite"},
	"H": {"view: Host keys"},
	"J": {"run a snippet"},
	"K": {"SSH keys for the login"},
	"i": {"Ansible inventory"},
	"L": {"write to a list"},
	"m": {"menu of the selected row"},
	"M": {"connect in a window beside ssc"},
	"n": {"new", "new tag", "new list", "new snippet", "new network", "new command"},
	"N": {"Network (VPN or LAN)"},
	"o": {"sort"},
	"O": {"open in the browser"},
	"p": {"check connection"},
	"P": {"check all", "check all connections"},
	"q": {"quit"},
	"r": {"reload", "refresh"},
	"s": {"search"},
	"S": {"view: Sockets"},
	"t": {"tags", "give to hosts"},
	"T": {"tunnel"},
	"u": {"undo"},
	"U": {"look for a new version of ssc"},
	"V": {"show changes"},
	"v": {"move to the files of ssc"},
	"w": {"save (1)"},
	"W": {"find out why it does not connect"},
	"y": {"copy a command or the address"},
	"I": {"view: Import"},
	"X": {"view: Export"},
	"x": {"archive"},
	"R": {"view: Archive"},
	"Z": {"view: Clean up"},
	"Y": {"view: Results", "earlier results"},
	"z": {"files: browse and copy", "upload", "download"}, // all about copying files
	"Q": {"other host"},
	"!": {"start a program on this computer"}, // as in vi and less
	"#": {"sudo on or off"},                   // as the prompt of root
	",": {"settings"},
	"-": {"select up to here"},
	".": {"where ssc keeps its files"}, // as the names of hidden files
	"/": {"search the keys"},
	"?": {"keys", "help"},
}

func TestOneKeyOneMeaning(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	in(m, panes.Place{Kind: panes.Tmux})
	typed(m, "T", "enter", "8080", "tab", "localhost:80", "ctrl+s")
	m.lists.dir = t.TempDir()
	m.own.Lists = []config.List{{Name: "infra", SSH: "gate", Path: "/srv/infra.yaml"}}
	m.openLists()
	m.Update(listsMsg{found: map[string]fetched{"infra": {list: hostlist.List{Hosts: []hostlist.Host{{Name: "web01.example.com"}, {Name: "web02.example.com"}}}}}})
	m.imports = imports{done: true, rows: []importRow{{Address: "new01.example.com"}}}
	m.filter = map[string][]string{"jump": {"none"}}
	addSnippets(t, m)
	addNetworks(t, m)
	someResults(m)
	addResults(t, m)
	someFiles(m)

	seen := map[string]bool{}
	check := func(where, key, text string) {
		seen[key] = true
		if len(key) == 1 && (key < "0" || key > "9") && !slices.Contains(meanings[key], text) {
			t.Errorf("%s: %s is %q, elsewhere it is %q", where, key, text, meanings[key])
		}
	}
	keys := func(d *menu) {
		for _, k := range d.keys {
			check(d.title, string(k.key), k.text)
		}
	}
	for v := range tabCount {
		m.show(v)
		for row := range max(1, m.rowCount()) {
			m.cursor[v] = row
			for _, a := range m.actions() {
				check(m.tabTitles()[v].name, a.name, a.text)
			}
		}
	}
	m.show(tabHosts)
	typed(m, "t", "n", "important", "enter")
	keys(m.menu)
	typed(m, "esc", "N")
	keys(m.menu)
	typed(m, "esc", "?")
	keys(m.menu)
	typed(m, "esc", "J")
	keys(m.menu)
	typed(m, "esc")
	atList(m, "infra")
	for _, a := range m.actions() {
		check("lists", a.name, a.text)
	}
	leaveLists(m)
	m.filter = map[string][]string{} // a deletion makes a backup
	typed(m, "home", "D", "down", "enter")
	typed(m, "B")
	if m.menu == nil {
		t.Fatalf("no backup, status %q", m.status)
	}
	keys(m.menu)
	typed(m, "esc")
	atList(m, "infra")
	typed(m, "e", "D", "down", "enter")
	for _, a := range m.actions() {
		check("changed list", a.name, a.text)
	}
	for key := range meanings {
		if !seen[key] {
			t.Errorf("%s was in no view, so this test has not checked it", key)
		}
	}
}

// depth is how many times Esc has to be pressed until no window is open.
func depth(m *model) int {
	d, n := m.menu, 0
	switch {
	case m.form != nil:
		d, n = m.form.back, 1
		if m.form.drop != nil {
			n++
		}
	case m.menu == nil && m.prompt != nil:
		d, n = m.prompt.back, 1
	}
	for ; d != nil; d = d.back {
		n++
	}
	return n
}

// checkPlaces expects lists at the bottom left in one size, and everything else in
// the middle. Questions start with the harmless answer.
func checkPlaces(t *testing.T, m *model, lists map[[2]int]menuBox) {
	t.Helper()
	size := [2]int{m.width, m.height}
	if m.width < minWidth || m.height < minHeight {
		return
	}
	if m.form != nil {
		x, y, width, height := m.formArea()
		if left, right := x, m.width-x-width; max(left-right, right-left) > 1 || max(y-(m.height-1-height-y), m.height-1-height-y-y) > 1 {
			t.Errorf("%v: the form %q is not in the middle", size, m.form.title)
		}
	}
	d := m.menu
	if d == nil {
		return
	}
	if i := slices.IndexFunc(d.items, func(i menuItem) bool { return i.cancel }); i >= 0 && !d.dialog || d.dialog && i > 0 {
		t.Errorf("the question %q has to be a dialog that begins with its harmless answer", d.title)
	}
	single := 0
	for _, it := range d.items {
		marked := slices.ContainsFunc([]string{pickMark(true), pickMark(false), radioMark(true), radioMark(false), "●"}, func(s string) bool { return strings.HasPrefix(it.label, s) })
		if marked != it.choice || !strings.HasPrefix(it.label, it.mark()) {
			t.Errorf("%q in %q: boxes are for several, round marks for only one", it.label, d.title)
		}
		if it.choice && !it.toggle && it.picked {
			single++
		}
	}
	if single > 1 {
		t.Errorf("%q has %d selected items, but round marks allow only one", d.title, single)
	}
	b := m.menuBox(d)
	if d.wizard { // like the forms between its steps
		_, y, _, height := m.formArea()
		if b.y != y-1 || b.rows+b.note+len(b.foot)+1 != height {
			t.Errorf("%v: the step %q has another place or height than the forms", size, d.title)
		}
	}
	if d.dialog || d.info || d.wizard {
		if left, right := b.x, m.width-b.x-b.width-4; max(left-right, right-left) > 1 {
			t.Errorf("%v: %q is not in the middle", size, d.title)
		}
		return
	}
	if d.at != nil || m.height < 16 { // the keys may need all of the smallest windows
		return
	}
	first, known := lists[size]
	if !known {
		lists[size] = b
		return
	}
	if b.x != first.x || b.y != first.y || b.width != first.width || b.rows+b.note+len(b.foot) != first.rows+first.note+len(first.foot) {
		t.Errorf("%v: the list %q has another place or size than the others", size, d.title)
	}
}

func TestEscGoesOneStepBack(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addSnippets(t, m)
	addNetworks(t, m)
	for _, path := range [][]string{
		{"m", "t", "n"},
		{"m", "e"},
		{"m", "D"},
		{"m", "T"},
		{"t", "n"},
		{"N"},
		{"N", "n"},
		{",", "enter"},
		{"f"},
		{"o"},
		{"n"},
		{"?"},
		{"J"},
		{"J", "n"},
		{"!"},
		{"5", "n"},
		{"6", "n"},
		{"8", "n"},
		{"?", "/"},
	} {
		m.show(tabHosts)
		typed(m, path...)
		if depth(m) == 0 {
			t.Errorf("%v opens nothing, status %q", path, m.status)
		}
		for n := depth(m); n > 0; n-- {
			if typed(m, "esc"); depth(m) != n-1 {
				t.Fatalf("%v: Esc went from step %d to step %d", path, n, depth(m))
			}
		}
	}
	// Without anything open, Esc does nothing that could end ssc.
	for range 3 {
		if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape}); cmd != nil {
			if _, quits := cmd().(tea.QuitMsg); quits {
				t.Fatal("only q ends ssc")
			}
		}
	}
}
