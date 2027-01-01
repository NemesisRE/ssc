package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/results"
)

// addResults saves two runs, one from today and one from some days ago.
func addResults(t *testing.T, m *model) {
	t.Helper()
	m.saved.dir = filepath.Join(t.TempDir(), "results")
	for _, r := range []struct {
		name  string
		age   time.Duration
		hosts []fleet.Result
	}{
		{"disk", 50 * time.Hour, []fleet.Result{result("web01", fleet.Done, 0, "free"), result("db01", fleet.Failed, 3, "echo")}},
		{"uptime", 0, []fleet.Result{result("web01", fleet.Done, 0, "echo\nfree"), result("db01", fleet.Done, 0, "echo\nfree"), result("gate", fleet.TooSlow, 0, "")}},
	} {
		at := m.now().Add(-r.age)
		for i := range r.hosts {
			r.hosts[i].At, r.hosts[i].Took = at, 1500*time.Millisecond
		}
		if _, err := results.Save(m.saved.dir, results.Run{Config: m.path, Snippet: r.name, At: at, Results: r.hosts}); err != nil {
			t.Fatal(err)
		}
	}
	m.readResults()
}

func resultsModel(t *testing.T) *model {
	t.Helper()
	m, _ := realConfig(t, "Host gate\n  HostName gate.example.com\nHost web01 web01.example.com\nHost db01\nHost new01\n", "")
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 60})
	noon := time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local)
	m.now = func() time.Time { return noon }
	return m
}

func expect(t *testing.T, m *model, want ...string) {
	t.Helper()
	s := screen(m)
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Fatalf("%q is missing, status %q:\n%s", w, m.status, s)
		}
	}
}

// The results of a host are at the host, also after a new start.
func TestResultsOfHost(t *testing.T) {
	m := resultsModel(t)
	addResults(t, m)
	typed(m, "sdb01", "enter")
	expect(t, m, "uptime        ok · 12:00", "disk          exit code 3 · 2026-12-30")
	typed(m, "Y")
	expect(t, m, "Results of db01", "today, 12:00      uptime  ok", "2026-12-30 10:00  disk    exit code 3  echo")
	typed(m, "down", "enter")
	expect(t, m, "db01: exit code 3", "disk · 2026-12-30 10:00 · 1.5 s")
	typed(m, "esc", "Y") // the second Y leads to all hosts
	if m.tab != tabResults || len(m.runs.results) != 3 {
		t.Fatalf("view %d with %+v", m.tab, m.runs.results)
	}
	expect(t, m, "too slow", "2: db01, web01", "Started       today, 12:00")
	typed(m, "Y")
	expect(t, m, "Saved results", "uptime  2 ok, 1 not", "disk    1 ok, 1 not")
	typed(m, "down", "enter")
	if m.runs.snippet.Name != "disk" || m.menu != nil {
		t.Fatalf("still %s", m.runs.snippet.Name)
	}
	// A host where nothing has run leads to the last run, which stays the chosen one.
	typed(m, "esc")
	m.selectHost("new01")
	if typed(m, "Y"); m.tab != tabResults || m.runs.snippet.Name != "disk" {
		t.Errorf("view %d", m.tab)
	}
}

// The details name each snippet once, with its last result.
func TestResultsInDetails(t *testing.T) {
	m := resultsModel(t)
	m.saved.dir = t.TempDir()
	for i, name := range []string{"a", "b", "c", "d", "a", "a-very-long-name"} {
		at := m.now().Add(-time.Duration(20+i) * time.Hour)
		r := result("web01.example.com", fleet.Done, 0, "x") // by another name of the host
		r.At = at
		if _, err := results.Save(m.saved.dir, results.Run{Config: m.path, Snippet: name, At: at, Results: []fleet.Result{r}}); err != nil {
			t.Fatal(err)
		}
	}
	m.readResults()
	m.selectHost("web01")
	expect(t, m, "a             ok · yesterday", "Results (3 of 5)")
	m.selectHost("new01")
	if s := screen(m); strings.Contains(s, "ok · ") || !strings.Contains(s, "│ Results ") {
		t.Errorf("results of another host, or the lines below would jump:\n%s", s)
	}
	m.saved.dir = t.TempDir() // nobody who never runs a snippet needs the section
	m.readResults()
	if s := screen(m); strings.Contains(s, "│ Results ") {
		t.Errorf("an empty section:\n%s", s)
	}
}

func TestForgetResults(t *testing.T) {
	m := resultsModel(t)
	addResults(t, m)
	m.selectHost("db01")
	if typed(m, "Y", "up", "D"); m.menu.dialog {
		t.Error("D on the entry for all hosts")
	}
	typed(m, "down", "D", "enter") // Cancel leads back
	expect(t, m, "Results of db01")
	typed(m, "D")
	expect(t, m, "Delete saved results?", "Only uptime, today, 12:00", "All results of db01")
	typed(m, "down", "enter")
	h, _ := m.selectedHost()
	if got := m.resultsOf(h); len(got) != 1 || got[0].run.Snippet != "disk" || len(m.saved.runs) != 2 {
		t.Fatalf("left %+v", got)
	}
	if typed(m, "ctrl+z"); !strings.Contains(m.status, "do not come back") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "Y", "D", "down", "down", "enter")
	if len(m.resultsOf(h)) != 0 || len(m.saved.runs) != 2 {
		t.Fatalf("left %+v", m.saved.runs)
	}
	// In the view: one row, then the whole run, which ends the view.
	typed(m, "Y")
	expect(t, m, "web01", "gate")
	typed(m, "D", "down", "enter")
	if len(m.runs.results) != 1 || m.tab != tabResults {
		t.Fatalf("view %d, left %+v", m.tab, m.runs.results)
	}
	typed(m, "D", "down", "down", "enter")
	if m.tab != tabHosts || len(m.saved.runs) != 1 {
		t.Fatalf("view %d, %d runs", m.tab, len(m.saved.runs))
	}
	m.selectHost("web01")
	typed(m, "Y", "D", "end", "enter")
	if left, _ := os.ReadDir(m.saved.dir); len(left) != 0 || m.hasResults() {
		t.Errorf("left: %v", left)
	}
	if typed(m, "Y"); m.tab != tabHosts || !strings.Contains(m.status, "Nothing has run yet") {
		t.Errorf("status %q", m.status)
	}
}

// What has just ended is saved, and Y shows it even if the selected host has older results.
func TestSaveRun(t *testing.T) {
	m := resultsModel(t)
	addResults(t, m)
	m.selectHost("db01")
	end := func() {
		m.runs = runState{
			at: m.now().Add(time.Minute), run: fleet.Runner{}.Start(m.ctx, nil, ""), snippet: snippetRow{Snippet: hostlist.Snippet{Name: "df"}},
			results: []fleet.Result{result("web01", fleet.Done, 0, "disk"), {Host: "gate", State: fleet.Skipped}},
		}
		m.Update(fleetMsg{run: m.runs.run, ended: true})
	}
	end()
	if len(m.saved.runs) != 3 || m.saved.runs[0].Snippet != "df" || len(m.saved.runs[0].Results) != 1 {
		t.Fatalf("saved %+v", m.saved.runs)
	}
	if typed(m, "Y"); m.tab != tabResults || m.runs.snippet.Name != "df" {
		t.Errorf("view %d", m.tab)
	}
	typed(m, "esc", "Y")
	expect(t, m, "Results of db01")
	typed(m, "esc")

	good := m.saved.dir
	m.saved.dir = filepath.Join(m.path, "file") // not a folder
	if end(); !strings.Contains(m.status, "could not be saved") || !m.statusBad {
		t.Errorf("status %q", m.status)
	}
	m.saved.dir = good
	none := 0
	m.own.KeepResultsDays = &none
	if end(); m.runs.file != "" {
		t.Error("saved although the settings say no")
	}
	typed(m, "Y")
	if typed(m, "D"); m.menu != nil {
		t.Error("nothing of this run is saved that could be deleted")
	}
}

// Stopping ssc in the middle keeps what the hosts have answered until then.
func TestSaveAtTheEnd(t *testing.T) {
	m := resultsModel(t)
	m.saved.dir = t.TempDir()
	answered, started := make(chan struct{}), make(chan struct{})
	run := fleet.Each(t.Context(), []fleet.Target{{Host: "web01"}, {Host: "db01"}}, func(ctx context.Context, h fleet.Target, _ func(fleet.Result)) (fleet.Result, bool) {
		if h.Host == "web01" {
			close(answered)
			return result(h.Host, fleet.Done, 0, "disk"), false
		}
		close(started)
		<-ctx.Done()
		return result(h.Host, fleet.Stopped, 0, ""), false
	})
	m.runs = runState{at: m.now(), run: run, snippet: snippetRow{Snippet: hostlist.Snippet{Name: "df"}}, results: []fleet.Result{{Host: "web01"}, {Host: "db01"}}}
	go func() { // as the interface, which does not get to use it any more
		for range run.Results {
		}
	}()
	<-answered
	<-started
	m.endRun()
	if len(m.saved.runs) != 1 || len(m.saved.runs[0].Results) != 2 || m.saved.runs[0].Results[0].Text != "disk" {
		t.Fatalf("saved %+v", m.saved.runs)
	}
}

// Old results go by themselves, but not because of a mistake in the settings.
func TestOldResults(t *testing.T) {
	m := resultsModel(t)
	addResults(t, m)
	m.settings = filepath.Join(t.TempDir(), "config.yaml")
	m.set("keep_results", 1)
	if len(m.saved.runs) != 1 {
		t.Fatalf("%d runs, status %q", len(m.saved.runs), m.status)
	}
	if err := os.WriteFile(m.settings, []byte("keep_results: -1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := m.now().Add(8 * 24 * time.Hour)
	m.now = func() time.Time { return later }
	m.set("check_updates", false)
	if m.settingsErr == "" || len(m.saved.runs) != 1 {
		t.Fatalf("%d runs, error %q", len(m.saved.runs), m.settingsErr)
	}
	m.settingsErr = ""
	m.Update(tickMsg{})
	if len(m.saved.runs) != 0 {
		t.Error("ssc was open for a week, and the results are still there")
	}
}

// The results stand last and take the same room at each host, so nothing above them moves.
func TestResultsDoNotMoveDetails(t *testing.T) {
	m := resultsModel(t)
	addResults(t, m)
	for height := 30; height < 70; height += 3 {
		m.Update(tea.WindowSizeMsg{Width: 150, Height: height})
		want := 0
		for _, host := range []string{"new01", "gate"} { // nothing, and one result
			m.selectHost(host)
			all := m.detail()
			end := slices.IndexFunc(all, func(l string) bool { return strings.TrimSpace(ansi.Strip(l)) == "Results" })
			if end != len(all)-1-mostResults {
				t.Fatalf("height %d, %s: the results are in line %d of %d", height, host, end, len(all))
			}
			if want == 0 {
				want = end
			}
			if end != want {
				t.Errorf("height %d: %d lines above the results, or %d", height, want, end)
			}
		}
	}
}

func TestMissingProgram(t *testing.T) {
	g := resultGroup{}
	g.State, g.Code = fleet.Failed, 127
	if text := g.explain(); !strings.Contains(text, "interactive shell") {
		t.Errorf("no hint: %q", text)
	}
}
