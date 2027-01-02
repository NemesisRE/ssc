package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/hostlist"
)

// withLists has two lists, whose hosts share a jump host that only the first one brings along.
func withLists(t *testing.T) *model {
	t.Helper()
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host own01\n  HostName 192.0.2.5\nHost gate\n  HostName 192.0.2.1\nHost own02\n  ProxyJump gate\n")
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	for _, l := range [][2]string{
		{"infra", "version: 1\njump_hosts: [{name: bastion, address: bastion.example.com}]\nhosts: [{name: ci01.example.com, jump: bastion}, {name: db01.example.com, jump: bastion}]\n" +
			"networks: [{name: office, subnets: [198.51.100.0/24]}]\n"},
		{"shop", "version: 1\nhosts: [{name: shop01.example.com, jump: bastion, network: office}]\nsnippets: [{name: stock, command: 'echo \"$HOME\"'}]\ntunnels: [{name: metrics, host: shop01.example.com, local_port: 3000, target: 'localhost:3000'}]\n"},
	} {
		file := filepath.Join(dir, l[0]+".yaml")
		if err := os.WriteFile(file, []byte(l[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		addList(t, m, file)
		atList(m, l[0])
		typed(m, "enter", "down", "enter")
	}
	leaveLists(m)
	m.status = ""
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
	return m
}

// columnNames names the columns that are on the screen, and the one with the keys.
func columnNames(m *model) string {
	names := map[tab]string{tabLists: "lists", tabDetails: "details", tabHosts: "hosts", tabBastions: "jumps", tabPatterns: "patterns", tabNetworks: "networks", tabTags: "tags", tabTunnels: "tunnels", tabSnippets: "snippets"}
	var out []string
	for _, c := range m.shownColumns() {
		name := names[c.tab]
		if c.tab == m.tab && !m.scrolling() || c.tab == tabDetails && m.scrolling() {
			name = "[" + name + "]"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

// shownHosts are the rows of the host list, or of the column with the hosts of a group.
func shownHosts(m *model) string { return strings.Join(m.namesOf(m.visible(tabHosts)), " ") }

func TestKeysMoveBetweenColumns(t *testing.T) {
	m := withLists(t)
	type step struct{ key, want string }
	for _, path := range [][]step{
		{ // simple view
			{"1", "[hosts] details"},
			{"right", "hosts [details]"},
			{"right", "hosts [details]"},
			{"left", "[hosts] details"},
			{"left", "[lists] hosts"},
			{"left", "[lists] hosts"},
			{"l", "lists [hosts]"},
			{"l", "hosts [details]"},
			{"h", "[hosts] details"},
			{"h", "[lists] hosts"},
			{"d", "[hosts] details"},
			{"7", "[lists] hosts"},
			{"tab", "lists [hosts]"},
			{"tab", "[lists] hosts"},
			{"enter", "lists [hosts]"},
			{"esc", "[hosts] details"},
			{"7", "[lists] hosts"},
			{"3", "lists [tunnels]"},
			{"7", "[tunnels] details"},
			{"7", "[lists] tunnels"},
			{"esc", "[tunnels] details"},
			{"d", "[tunnels]"},
			{"right", "tunnels [details]"},
			{"tab", "[tunnels] details"},
		},
		{ // group view
			{"2", "[jumps] hosts"},
			{"right", "jumps [hosts]"},
			{"right", "hosts [details]"},
			{"left", "[hosts] details"},
			{"left", "[jumps] hosts"},
			{"left", "[lists] jumps"},
			{"right", "lists [jumps]"},
			{"right", "jumps [hosts]"},
			{"esc", "[jumps] hosts"},
			{"d", "[hosts] details"},
			{"d", "jumps [hosts]"},
			{"tab", "[jumps] hosts"},
			{"tab", "jumps [hosts]"},
			{"d", "[hosts] details"},
			{"esc", "jumps [hosts]"},
			{"esc", "[jumps] hosts"},
			{"7", "[lists] jumps"},
			{"d", "[hosts] details"},
			{"2", "[jumps] hosts"},
			{"4", "[patterns] hosts"},
			{"6", "[networks] hosts"},
			{"esc", "[patterns] hosts"},
			{"8", "[tags] hosts"},
			{"7", "[lists] tags"},
			{"esc", "[tags] hosts"},
			{"esc", "[patterns] hosts"},
		},
	} {
		for i, s := range path {
			if typed(m, s.key); columnNames(m) != s.want {
				t.Fatalf("step %d, %s leads to %s, want %s\n%s", i, s.key, columnNames(m), s.want, screen(m))
			}
		}
	}
}

func TestListSelectsEverywhere(t *testing.T) {
	m := withLists(t)
	rows := func(t tab) string {
		var out []string
		m.show(t)
		for _, i := range m.visible(t) {
			out = append(out, m.cells(t)[i][0])
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		list string
		want map[tab]string
	}{
		{"infra", map[tab]string{tabHosts: "bastion ci01 db01", tabBastions: "bastion", tabTunnels: "", tabSnippets: "", tabNetworks: "office"}},
		// The jump host and the network are from the other list, but its host needs them.
		{"shop", map[tab]string{tabHosts: "shop01", tabBastions: "bastion", tabTunnels: "metrics", tabSnippets: "stock", tabNetworks: "office"}},
		{"", map[tab]string{tabHosts: "bastion ci01 db01 gate own01 own02 shop01", tabBastions: "bastion gate", tabTunnels: "metrics", tabSnippets: "stock", tabNetworks: "office"}},
	} {
		if c.list == "" {
			m.chooseAll()
		} else {
			atList(m, c.list)
		}
		for v, want := range c.want {
			if got := rows(v); got != want {
				t.Errorf("list %q, view %d has %q, want %q", c.list, v, got, want)
			}
		}
	}

	// What is missing has a reason on the screen, also in a narrow window, and one click ends it.
	toLists(m)
	typed(m, "down", "tab")
	if got := rows(tabHosts); got != "gate own01 own02" || rows(tabBastions) != "gate" {
		t.Errorf("own hosts: %q", got)
	}
	for _, width := range []int{60, 140} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 36})
		if s := screen(m); !strings.Contains(s, "your own ×") || !strings.Contains(s, "2 Jump") {
			t.Errorf("%d cells: nobody knows why hosts are missing:\n%s", width, s)
		}
	}
	m.show(tabHosts)
	m.selectHost("own01")
	for y, l := range strings.Split(screen(m), "\n") {
		if before, _, ok := strings.Cut(l, "×"); ok {
			m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft})
			break
		}
	}
	if m.lists.only.any() || current(m) != "own01" || m.rowCount() != 7 {
		t.Errorf("after the click: %+v, %d hosts, on %s", m.lists.only, m.rowCount(), current(m))
	}

	// Esc takes the selection back at last, after the search.
	atList(m, "shop")
	typed(m, "enter", "s", "shop", "enter", "esc")
	if m.query != "" || !m.lists.only.any() {
		t.Errorf("Esc has to end the search first: %q %+v", m.query, m.lists.only)
	}
	if typed(m, "esc"); m.listsShown() || !m.lists.only.any() {
		t.Error("then the column")
	}
	if typed(m, "esc"); m.lists.only.any() {
		t.Error("then the selection")
	}
}

func TestHostsOfGroup(t *testing.T) {
	m := withLists(t)
	m.selectHost("own01")
	typed(m, "2", "right")
	if got := shownHosts(m); got != "ci01 db01 shop01" {
		t.Errorf("hosts of bastion: %q", got)
	}
	// The keys do the same as in the host list.
	typed(m, "down", " ")
	if rows, _ := m.markedHosts(); len(rows) != 1 || current(m) != "db01" || !strings.Contains(screen(m), "bastion: ") {
		t.Errorf("%d rows, on %s:\n%s", len(rows), current(m), screen(m))
	}
	typed(m, "esc", "s", "shop", "enter")
	if got := shownHosts(m); got != "shop01" {
		t.Errorf("the search finds %q", got)
	}
	// Another group begins at its top, without a search that nobody sees.
	typed(m, "left", "down")
	if m.query != "" || shownHosts(m) != "own02" {
		t.Errorf("hosts of gate: %q, search %q", shownHosts(m), m.query)
	}
	// The host list still has its own cursor.
	if typed(m, "1"); current(m) != "own01" {
		t.Errorf("the host list is on %s", current(m))
	}
	// A change of the config in the meantime does not move it either.
	typed(m, "2", "up", "right", "r")
	if current(m) != "ci01" || columnNames(m) != "jumps [hosts]" {
		t.Errorf("%s, on %s", columnNames(m), current(m))
	}
	if typed(m, "1"); current(m) != "own01" {
		t.Errorf("after a reload, the host list is on %s", current(m))
	}
	// A filter of the hosts is not one of the host list.
	typed(m, "2", "right")
	m.toggleFilter("jump", "gate")
	if s := screen(m); m.rowCount() != 0 || len(m.filter) != 0 || !strings.Contains(s, "clear filter") {
		t.Errorf("filter %v:\n%s", m.filter, s)
	}
	m.clearFilter()
	if m.rowCount() != 3 {
		t.Errorf("%d hosts without the filter", m.rowCount())
	}
}

func TestNetworkAndPatternHaveHosts(t *testing.T) {
	m := withLists(t)
	if typed(m, "6"); shownHosts(m) != "shop01" || !strings.Contains(screen(m), "198.51.100.0/24") {
		t.Errorf("hosts of the network: %q\n%s", shownHosts(m), screen(m))
	}
	m, _ = realConfig(t, mainText, workText)
	typed(m, "4")
	if s := screen(m); shownHosts(m) != "" || !strings.Contains(s, "No host belongs to it.") {
		t.Errorf("hosts of mgmt: %q\n%s", shownHosts(m), s)
	}
	if typed(m, "d"); m.columns.deeper || !strings.Contains(m.status, "no host") {
		t.Errorf("there are no details, status %q", m.status)
	}
	if typed(m, "down"); shownHosts(m) != "db01" {
		t.Errorf("hosts of the pattern: %q", shownHosts(m))
	}
	// Its keys still belong to the pattern.
	if typed(m, "e"); m.form == nil {
		t.Error("e must edit the pattern")
	}
}

func TestMatchWithUnknownHosts(t *testing.T) {
	m, _ := realConfig(t, "Match exec \"true\"\n  User admin\nHost web01\n  HostName 192.0.2.1\n", "")
	if typed(m, "4"); !strings.Contains(screen(m), "Only ssh knows to which hosts it applies.") {
		t.Errorf("screen:\n%s", screen(m))
	}
}

func TestColumnsWithMouse(t *testing.T) {
	m := withLists(t)
	click := func(text string) {
		t.Helper()
		for y, l := range strings.Split(screen(m), "\n") {
			if before, _, ok := strings.Cut(l, text); ok && y >= m.layout().rows {
				m.Update(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft})
				return
			}
		}
		t.Fatalf("%q is not there:\n%s", text, screen(m))
	}
	typed(m, "7")
	if click("shop "); shownHosts(m) != "shop01" || columnNames(m) != "[lists] hosts" {
		t.Errorf("%s with %q", columnNames(m), shownHosts(m))
	}
	if click("shop01.example.com"); columnNames(m) != "lists [hosts]" || current(m) != "shop01" {
		t.Errorf("%s on %s", columnNames(m), current(m))
	}
	// The wheel acts where the mouse is, and scrolls the text below the lists.
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	m.Update(tea.MouseWheelMsg{X: 10, Y: m.layout().rows, Button: tea.MouseWheelUp})
	if columnNames(m) != "[lists] hosts" || m.lists.only.name != "infra" {
		t.Errorf("%s, %+v", columnNames(m), m.lists.only)
	}
	before := screen(m)
	if !strings.Contains(before, "↓ ") {
		t.Fatalf("the text about the list has room:\n%s", before)
	}
	m.Update(tea.MouseWheelMsg{X: 10, Y: m.height - 4, Button: tea.MouseWheelDown})
	if s := screen(m); !strings.Contains(s, "↑ 1 more") || m.lists.only.name != "infra" {
		t.Errorf("the wheel does not scroll the text:\n%s", s)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift})
	if screen(m) != before {
		t.Errorf("Shift and ↑ do not lead back:\n%s", screen(m))
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
	if typed(m, "down"); strings.Contains(screen(m), "↑ 1 more") {
		t.Errorf("another list begins at the top:\n%s", screen(m))
	}
	// A right click selects the row of the other column.
	m.Update(tea.MouseClickMsg{X: 60, Y: m.layout().rows, Button: tea.MouseRight})
	if m.menu == nil || m.menu.title != "shop01" {
		t.Errorf("no menu for the host:\n%s", screen(m))
	}
}

func TestColumnsInNarrowWindow(t *testing.T) {
	m := withLists(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for i, s := range []struct{ key, want string }{
		{"1", "[hosts]"}, {"left", "[lists]"}, {"right", "[hosts]"}, {"7", "[lists]"}, {"7", "[hosts]"}, {"2", "[jumps]"}, {"right", "[hosts]"}, {"left", "[jumps]"}, {"h", "[lists]"}, {"enter", "[jumps]"}, {"tab", "[hosts]"}, {"tab", "[jumps]"},
	} {
		if typed(m, s.key); columnNames(m) != s.want {
			t.Fatalf("step %d, %s leads to %s, want %s", i, s.key, columnNames(m), s.want)
		}
	}
	typed(m, "right", "right")
	if m.menu == nil || m.menu.title != "ci01" {
		t.Fatalf("no details:\n%s", screen(m))
	}
	if typed(m, "left"); m.menu != nil || columnNames(m) != "[hosts]" {
		t.Errorf("← must close them:\n%s", screen(m))
	}
	// A wider window shows the same place.
	if m.Update(tea.WindowSizeMsg{Width: 140, Height: 24}); columnNames(m) != "jumps [hosts]" {
		t.Errorf("wide: %s", columnNames(m))
	}
}

func TestColumnsSlide(t *testing.T) {
	m := withLists(t)
	started := 0
	m.after = func(_ time.Duration, msg tea.Msg) tea.Cmd {
		if _, slides := msg.(slideMsg); slides {
			started++
		}
		return nil
	}
	row := func() string { return strings.Split(ansi.Strip(m.render()), "\n")[m.layout().head] }
	for _, path := range [][]string{{"7"}, {"d"}, {"2"}, {"7"}, {"right", "right"}, {"d"}} {
		for _, key := range path {
			m.Update(codeOf(key))
		}
		if path[0] == "2" {
			if m.sliding != 0 {
				t.Error("another view does not slide")
			}
			continue
		}
		if m.sliding == 0 {
			t.Fatalf("%v does not slide", path)
		}
		seen := []string{row()}
		for m.sliding > 0 {
			m.Update(slideMsg{})
			if r := row(); ansi.StringWidth(r) != m.width {
				t.Errorf("%v: %d cells: %q", path, ansi.StringWidth(r), r)
			} else if r != seen[len(seen)-1] {
				seen = append(seen, r)
			}
		}
		if len(seen) < 5 {
			t.Errorf("%v: only %d pictures on the way", path, len(seen))
		}
	}
	// Who turns around on the way does not wait for the rest.
	m.Update(codeOf("1"))
	m.Update(codeOf("7"))
	m.Update(slideMsg{})
	m.Update(slideMsg{})
	was := started
	if m.Update(codeOf("7")); m.sliding != 2 || started != was {
		t.Errorf("%d steps left, %d starts more", m.sliding, started-was)
	}
}

func codeOf(key string) tea.KeyPressMsg {
	if key == "right" {
		return tea.KeyPressMsg{Code: tea.KeyRight}
	}
	return char([]rune(key)[0])
}

func TestListActions(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "7")
	if s := screen(m); !strings.Contains(s, "No list yet") || !strings.Contains(s, "brings along hosts") {
		t.Errorf("without a list:\n%s", s)
	}
	m = withLists(t)
	m.lists.all[1].next = &hostlist.List{}
	m.lists.all[0].err = "cannot be reached"
	m.lists.combined.Notes = []string{"db01 is in both"}
	typed(m, "7")
	s := screen(m)
	for _, want := range []string{"not up to date", "new version", "db01 is in both"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing:\n%s", want, s)
		}
	}
	if !slices.ContainsFunc(m.actions(), func(a action) bool { return a.name == "V" }) {
		t.Error("V shows what is new, wherever the cursor is")
	}
	if typed(m, "V"); m.menu == nil || !strings.Contains(m.menu.title, "shop") {
		t.Errorf("V leads to %+v", m.menu)
	}
	typed(m, "esc", "s", "not", "enter")
	if m.rowCount() != 1 || m.lists.only.name != "infra" || !strings.Contains(screen(m), "cannot be reached") {
		t.Errorf("the search leaves %d rows, %+v", m.rowCount(), m.lists.only)
	}
}

// TestEscNamedOnce: with a search, Esc clears it first, so the last line must not
// promise the way back as well.
func TestEscNamedOnce(t *testing.T) {
	m := withLists(t)
	typed(m, "7")
	last := func() string {
		lines := strings.Split(strings.TrimRight(screen(m), "\n"), "\n")
		return lines[len(lines)-1]
	}
	if l := last(); strings.Count(l, "Esc") != 1 || !strings.Contains(l, "back") {
		t.Errorf("without a search: %s", l)
	}
	typed(m, "sshop")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if l := last(); strings.Count(l, "Esc") != 1 || !strings.Contains(l, "clear") {
		t.Errorf("with a search: %s", l)
	}
}
