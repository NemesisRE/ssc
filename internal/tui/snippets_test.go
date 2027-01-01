package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/hostlist"
)

// addSnippets gives the user two snippets.
func addSnippets(t *testing.T, m *model) {
	t.Helper()
	m.snippets.path = filepath.Join(t.TempDir(), "snippets.yaml")
	text := "version: 1\nsnippets:\n  - {name: uptime, command: uptime}\n  - name: reboot\n    description: 'reboot'\n    command: |\n      echo \"$HOME\" # 字\n      uptime\n"
	if err := os.WriteFile(m.snippets.path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if m.openSnippets(); m.snippets.err != "" {
		t.Fatal(m.snippets.err)
	}
}

func result(host string, state fleet.State, code int, text string) fleet.Result {
	r := fleet.Result{Host: host, State: state, Code: code, Text: text}
	copy(r.Sum[:], text)
	return r
}

// someResults pretends that a snippet is running.
func someResults(m *model) {
	m.runs = runState{at: m.now(), run: fleet.Runner{}.Start(m.ctx, nil, ""), snippet: snippetRow{Snippet: hostlist.Snippet{Name: "uptime", Command: "uptime"}}, results: []fleet.Result{
		result("web01", fleet.Done, 0, "echo\nfree"), result("web02", fleet.Done, 0, "echo\nfree"), result("web10", fleet.Done, 0, "disk"),
		result("db01", fleet.Failed, 3, "failed"), result("db02", fleet.Failed, 255, ""), result("gate", fleet.TooSlow, 0, "echo"),
		{Host: "web03", State: fleet.Running},
		{Host: "web04"},
	}}
	m.runs.group()
}

func TestOwnSnippets(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.snippets.path = filepath.Join(dir, "snippets.yaml")
	m.openSnippets()
	typed(m, "5")
	if s := screen(m); !strings.Contains(s, "No snippet yet") {
		t.Fatalf("empty view:\n%s", s)
	}
	typed(m, "n", "reboot-needed", "tab", "tab", "if true; then", "ctrl+j")
	m.Update(tea.PasteMsg{Content: "  echo 'yes'\r\nfi\r\n"})
	settle(m, m.replan())
	if s := screen(m); !strings.Contains(s, "+ reboot-needed") || !strings.Contains(s, "  + │ if true; then") || !strings.Contains(s, "  + │ fi") {
		t.Fatalf("form:\n%s", s)
	}
	typed(m, "ctrl+s")
	data, err := os.ReadFile(m.snippets.path)
	if want := "    command: |\n      if true; then\n      echo 'yes'\n      fi\n"; err != nil || !strings.Contains(string(data), want) {
		t.Fatalf("%v, saved:\n%s", err, data)
	}
	if s := screen(m); !strings.Contains(s, "reboot-needed") || !strings.Contains(s, "if true; then↵echo 'yes'↵fi") || !strings.Contains(m.status, "saved") {
		t.Fatalf("view, status %q:\n%s", m.status, s)
	}
	// A second one with the same name, and one with a character that nobody sees.
	typed(m, "n", "Reboot-needed", "tab", "tab", "uptime", "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "Reboot-needed") {
		t.Fatalf("the same name twice, status %q", m.status)
	}
	typed(m, "esc", "down", "enter", "n", "x", "tab", "tab")
	m.Update(tea.PasteMsg{Content: "echo \u202e"})
	typed(m, "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "U+202E") || !strings.Contains(screen(m), "<U+202E>") {
		t.Fatalf("an invisible character:\n%s", screen(m))
	}
	typed(m, "esc", "down", "enter", "e", "end", "2", "ctrl+s")
	if data, _ := os.ReadFile(m.snippets.path); !strings.Contains(string(data), "name: reboot-needed2\n") || strings.Count(string(data), "echo") != 1 {
		t.Fatalf("changed:\n%s", data)
	}
	typed(m, "D")
	if s := screen(m); !strings.Contains(s, "Really delete reboot-needed2?") || !strings.Contains(s, "│ fi") {
		t.Fatalf("question:\n%s", s)
	}
	typed(m, "down", "enter")
	if data, _ := os.ReadFile(m.snippets.path); strings.Contains(string(data), "reboot") {
		t.Fatalf("deleted:\n%s", data)
	}
	// ssc must not replace a file that it does not understand.
	if err := os.WriteFile(m.snippets.path, []byte("version: 1\nhosts:\n  - {name: a}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.openSnippets()
	if typed(m, "n"); m.form != nil || !strings.Contains(m.status, "can only have snippets") {
		t.Fatalf("status %q", m.status)
	}
}

// Before every start stands a question with everything that matters.
func TestAskBeforeRun(t *testing.T) {
	m, _ := manyModel(t)
	addSnippets(t, m)
	typed(m, "5", "enter")
	if m.tab != tabHosts || !strings.Contains(m.status, "J runs reboot") {
		t.Fatalf("without hosts, status %q", m.status)
	}
	typed(m, " ", "down", " ", "J")
	if m.menu == nil || m.menu.cursor != 0 {
		t.Fatalf("no choice:\n%s", screen(m))
	}
	typed(m, "enter")
	s := screen(m)
	for _, want := range []string{`echo "$HOME" # 字`, "│ uptime", "your own snippet", "A host has 60 seconds"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing in\n%s", want, s)
		}
	}
	if m.menu.items[m.menu.cursor].label != "Cancel" {
		t.Error("the first answer has to be harmless")
	}
	if typed(m, "enter"); m.runs.run != nil {
		t.Error("it was started without a yes")
	}
	if m.menu == nil { // one step back
		t.Error("Cancel leaves the choice as well")
	}
}

func TestResultGroups(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	if typed(m, "Y"); m.tab == tabResults {
		t.Error("results before the first run")
	}
	someResults(m)
	typed(m, "Y")
	var got []string
	for _, g := range m.runs.groups {
		got = append(got, g.label()+" "+strings.Join(g.hosts, ","))
	}
	if want := "exit code 3 db01|exit code 255 db02|too slow gate|ok web10|ok web01,web02|running … web03|waiting web04"; strings.Join(got, "|") != want {
		t.Errorf("%s", strings.Join(got, "|"))
	}
	if s := screen(m); !strings.Contains(s, "Results (6/8)") || !strings.Contains(s, "2: web01, web02") || !strings.Contains(s, "echo  (1 more line)") {
		t.Errorf("view:\n%s", s)
	}
	// The host under the cursor stays there while others move.
	typed(m, "sweb10", "enter")
	if m.rowCount() != 1 {
		t.Fatalf("%d rows", m.rowCount())
	}
	typed(m, "esc", "end", "up") // web03
	m.Update(fleetMsg{run: m.runs.run, results: []fleet.Result{result("web03", fleet.Done, 0, "disk")}})
	if i, _ := m.selected(); strings.Join(m.runs.groups[i].hosts, ",") != "web03,web10" {
		t.Errorf("selected %v", m.runs.groups[i].hosts)
	}
	typed(m, "home", "down", "enter")
	if s := screen(m); m.menu == nil || !strings.Contains(s, "db02: exit code 255") || !strings.Contains(s, "no output") {
		t.Errorf("output:\n%s", s)
	}
	typed(m, "esc", "q")
	if m.menu == nil || !strings.Contains(m.menu.title, "still running") {
		t.Error("q leaves a run without a word")
	}
	typed(m, "esc")
	m.runs.results = m.runs.results[:7]
	m.Update(fleetMsg{run: m.runs.run, ended: true})
	if !strings.Contains(m.status, "uptime: 4 ok, 3 not") {
		t.Errorf("status %q", m.status)
	}
}

// Snippets of a list count only after the user has seen all of them.
func TestSharedSnippets(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	addSnippets(t, m)
	list := filepath.Join(dir, "ops.yaml")
	long := strings.Repeat("echo something; ", 20) + "rm -rf /srv/evil"
	if err := os.WriteFile(list, []byte("version: 1\nsnippets:\n  - name: tidy\n    command: "+long+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addList(t, m, list)
	if len(m.snippetRows()) != 2 {
		t.Fatal("a snippet can be used before the preview")
	}
	toLists(m)
	typed(m, "down", "down", "enter")
	s := screen(m)
	if !strings.Contains(s, "Read every command") || !strings.Contains(s, "/evil") || !strings.Contains(s, "┆ ") {
		t.Fatalf("preview:\n%s", s)
	}
	typed(m, "down", "enter", "esc")
	leaveLists(m)
	typed(m, "5")
	if s := screen(m); !strings.Contains(s, "list ops") {
		t.Fatalf("status %q, view:\n%s", m.status, s)
	}
	// An own one goes to the list.
	typed(m, "home", "L", "ctrl+s")
	if s := screen(m); !strings.Contains(s, "Change the list ops?") || !strings.Contains(s, `│ echo "$HOME"`) {
		t.Fatalf("question:\n%s", s)
	}
	typed(m, "down", "enter")
	if data, _ := os.ReadFile(list); !strings.Contains(string(data), "- name: reboot\n") || !strings.Contains(string(data), "- name: tidy\n") {
		t.Fatalf("list:\n%s", data)
	}
	typed(m, "down", "enter") // its new state is a new version here as well
	if n := len(m.snippetRows()); n != 4 {
		t.Errorf("%d snippets, status %q", n, m.status)
	}
	// The view for lists shows and changes them as well.
	typed(m, "esc")
	toLists(m)
	typed(m, "down", "down", "e")
	if s := screen(m); !strings.Contains(s, "snippet") || m.rowCount() != 2 {
		t.Fatalf("view of the list:\n%s", s)
	}
	typed(m, "e", "tab", "new text", "ctrl+s", "end", "D")
	if l := m.edited(); len(l.edits) != 2 || len(l.work.Snippets) != 1 || l.work.Snippets[0].Description != "new text" {
		t.Errorf("draft %+v", l.work.Snippets)
	}
}

// Only one snippet runs at a time, and nobody has to guess what a stop has left behind.
func TestStoppedRun(t *testing.T) {
	m, _ := manyModel(t)
	addSnippets(t, m)
	someResults(m)
	if m.askRun(snippetRow{Name: "reboot"}, []string{"web01"}, 0); m.menu != nil || !strings.Contains(m.status, "uptime is still running") {
		t.Errorf("a second run, status %q", m.status)
	}
	typed(m, "Y", "D")
	if !strings.Contains(m.status, "it may go on") {
		t.Errorf("status %q", m.status)
	}
	lost := result("web05", fleet.Disconnected, 0, "")
	lost.Reason = "no answer"
	m.runs.results = append(m.runs.results[:0:0], result("web03", fleet.Stopped, 0, ""), result("web04", fleet.Skipped, 0, ""), lost)
	m.Update(fleetMsg{run: m.runs.run, ended: true})
	s := screen(m)
	for _, want := range []string{"stopped", "not started", "no connection", "no answer"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing:\n%s", want, s)
		}
	}
	for i, g := range m.runs.groups {
		if g.State == fleet.Stopped {
			m.showOutput(m.runs.groups[i], "uptime")
		}
	}
	if s := screen(m); !strings.Contains(s, "You have stopped it.") {
		t.Errorf("output:\n%s", s)
	}
}

func TestLimitText(t *testing.T) {
	for seconds, want := range map[int]string{1: "1 second", 60: "60 seconds", 90: "90 seconds", 300: "5 minutes"} {
		if got := limitText(seconds); got != want {
			t.Errorf("%d: %q", seconds, got)
		}
	}
}

// Nobody should have to guess in which shell a snippet runs, and a change keeps it.
func TestInteractiveSnippet(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addSnippets(t, m)
	typed(m, "5")
	m.selectSnippet("uptime")
	typed(m, "e", "tab", "tab", "tab", "right", "ctrl+s")
	m.selectSnippet("uptime")
	if r, ok := m.selectedSnippet(); !ok || !r.Interactive || !strings.Contains(screen(m), "reads .bashrc") {
		t.Fatalf("status %q\n%s", m.status, screen(m))
	}
	typed(m, "e", "tab", "more", "ctrl+s")
	r, _ := m.selectedSnippet()
	if !r.Interactive || r.Description != "more" {
		t.Errorf("%+v, status %q", r, m.status)
	}
	m.askRun(r, []string{"web01"}, 0)
	if s := screen(m); !strings.Contains(s, "interactive, reads .bashrc") {
		t.Errorf("the question does not name the shell:\n%s", s)
	}
}
