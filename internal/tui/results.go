package tui

import (
	"cmp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/results"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// What snippets have answered stays for some days, and each host shows its own results.

type (
	savedResults struct {
		dir    string // empty without a place for them
		runs   []results.Run
		byHost map[string][]savedResult // by name in lower case, the newest one first
	}
	// savedResult is what one host has answered in a run.
	savedResult struct {
		run *results.Run
		fleet.Result
	}
)

// mostResults limits the snippets in the details of a host.
const mostResults = 3

// readResults follows the files, which another ssc changes as well.
func (m *model) readResults() {
	s := &m.saved
	if s.dir == "" {
		return
	}
	s.runs, s.byHost = results.Read(s.dir, m.path, s.runs), map[string][]savedResult{}
	for i := range s.runs {
		for _, h := range s.runs[i].Results {
			name := strings.ToLower(h.Host)
			s.byHost[name] = append(s.byHost[name], savedResult{&s.runs[i], h})
		}
	}
}

// tidyResults removes what is too old. A mistake in the settings must not decide that.
func (m *model) tidyResults() {
	if m.saved.dir == "" || m.settingsErr != "" {
		return
	}
	if err := results.Tidy(m.saved.dir, time.Duration(m.own.KeepResults())*24*time.Hour, m.now()); err != nil {
		m.say(i18n.Tf("Old results could not be deleted: %s", oneLine(err.Error())), true)
	}
	m.readResults()
}

// expireResults deletes results while ssc is open for a long time.
func (m *model) expireResults() {
	if n := len(m.saved.runs); n > 0 && m.now().Sub(m.saved.runs[n-1].At) >= time.Duration(m.own.KeepResults())*24*time.Hour {
		m.tidyResults()
	}
}

// saveRun saves the results of a snippet that has ended, and returns what went wrong.
func (m *model) saveRun() string {
	r := &m.runs
	if r.copy != nil || m.saved.dir == "" || m.own.KeepResults() == 0 {
		return ""
	}
	file, err := results.Save(m.saved.dir, results.Run{Config: m.path, Snippet: r.snippet.Name, List: r.snippet.list, At: r.at, Results: r.results})
	if err != nil {
		return i18n.Tf("The results could not be saved: %s", oneLine(err.Error()))
	}
	r.file = file
	m.tidyResults()
	return ""
}

// resultsOf returns what a host has answered under any of its names, the newest one first.
func (m *model) resultsOf(h sshconfig.Host) []savedResult {
	var out []savedResult
	seen := map[string]bool{}
	for _, name := range h.Names() {
		if name = strings.ToLower(name); !seen[name] {
			seen[name] = true
			out = append(out, m.saved.byHost[name]...)
		}
	}
	slices.SortStableFunc(out, func(a, b savedResult) int { return b.At.Compare(a.At) })
	return out
}

func (r savedResult) group() resultGroup {
	r.Text = fleet.Clean(r.Text)
	return resultGroup{Result: r.Result, hosts: []string{r.Host}}
}

// hostResults are the last lines in the details of a host: the last result of each snippet.
// They always take the same room. Otherwise the chart above them, which gives way if there
// is not enough, would change from host to host.
func (m *model) hostResults(h sshconfig.Host, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) {
	type snippet struct{ name, list string }
	seen := map[snippet]bool{}
	var latest []savedResult
	for _, r := range m.resultsOf(h) {
		if s := (snippet{r.run.Snippet, r.run.List}); !seen[s] {
			seen[s] = true
			latest = append(latest, r)
		}
	}
	name := i18n.T("Results")
	if n := len(latest); n > mostResults {
		name += " (" + i18n.Tf("%d of %d", mostResults, n) + ")"
	}
	title(draw.IconResult, name)
	for i := range mostResults {
		if i >= len(latest) {
			add(when(i == 0, draw.Dim.Render(i18n.T("None"))))
			continue
		}
		r := latest[i]
		day := i18n.Date(r.At)
		switch daysBefore(r.At, m.now()) {
		case 0:
			day = i18n.Clock(r.At)
		case 1:
			day = i18n.T("yesterday")
		}
		g := resultGroup{Result: r.Result}
		field(ansi.Truncate(sshconfig.Clean(r.run.Snippet), 13, "…"), ansi.Truncate(g.label()+" · "+day, max(1, m.detailInner()-14), "…"), g.look())
	}
}

// outputOf colours an output. The details need the same one for every picture.
func (m *model) outputOf(text string) draw.Source {
	if s := &m.coloured; s.text != text || s.Len() == 0 {
		s.text, s.Source = text, draw.NewOutput(text)
	}
	return m.coloured.Source
}

// hasResults reports whether there is anything to show, from this session or an older one.
func (m *model) hasResults() bool { return !m.runs.at.IsZero() || len(m.saved.runs) > 0 }

// hostWithResults is the selected host, if something has run on it.
func (m *model) hostWithResults() (h sshconfig.Host, ok bool) {
	if h, ok = m.selectedHost(); ok && m.tab == tabHosts {
		return h, len(m.resultsOf(h)) > 0
	}
	return h, false
}

// askResults shows the results of the selected host, or those of the last run.
func (m *model) askResults() tea.Cmd {
	if m.tab == tabResults {
		if !m.runs.going() && len(m.saved.runs) > 0 {
			m.openMenu(m.runsMenu())
			return nil
		}
		return m.visit(tabResults)
	}
	// What has just ended comes first, because a message has said so.
	if h, ok := m.hostWithResults(); ok && !m.runs.going() && !m.runs.news {
		m.openMenu(m.hostResultsMenu(h))
		return nil
	}
	return m.showLastRun()
}

func (m *model) showLastRun() tea.Cmd {
	if !m.hasResults() {
		m.say(i18n.T("Nothing has run yet, J starts a snippet."), false)
		return nil
	}
	if m.runs.at.IsZero() {
		m.useRun(m.saved.runs[0])
	}
	m.runs.news = false
	m.searching = false
	m.keepRow(func() { m.setQuery("") }) // what was searched for before would hide hosts
	return m.show(tabResults)
}

// useRun puts a saved run into the view for results.
func (m *model) useRun(r results.Run) {
	m.runs = runState{snippet: snippetRow{list: r.List}, at: r.At, ended: true, file: r.File, results: slices.Clone(r.Results)}
	m.runs.snippet.Name = r.Snippet
	for i := range m.runs.results {
		m.runs.results[i].Text = fleet.Clean(m.runs.results[i].Text)
	}
	m.runs.group()
	m.cursor[tabResults], m.offset[tabResults] = 0, 0
}

// resultLines makes columns of equal width.
func resultLines(rows [][]string) []string {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if row[i] = sshconfig.Clean(cell); i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], ansi.StringWidth(row[i]))
		}
	}
	out := make([]string, len(rows))
	for i, row := range rows {
		for j, cell := range row {
			out[i] += cell + strings.Repeat(" ", widths[j]-ansi.StringWidth(cell)+columnGap)
		}
		out[i] = strings.TrimRight(out[i], " ")
	}
	return out
}

func (m *model) hostResultsMenu(h sshconfig.Host) *menu {
	list := m.resultsOf(h)
	rows := make([][]string, len(list))
	for i, r := range list {
		g := resultGroup{Result: r.Result, hosts: []string{r.Host}}
		rows[i] = []string{recently(r.At, m.now()), r.run.Snippet, g.label(), g.cells()[2]}
	}
	d := &menu{title: i18n.Tf("Results of %s", h.Name), enter: i18n.T("show the output"), cursor: 1, items: []menuItem{
		{key: "Y", label: i18n.T("Last run on all hosts"), enter: i18n.T("show"), run: m.showLastRun},
	}}
	for i, line := range resultLines(rows) {
		d.items = append(d.items, menuItem{label: line, run: func() tea.Cmd {
			m.showOutput(list[i].group(), list[i].run.Snippet)
			return nil
		}})
	}
	d.keys = []menuKey{{key: 'D', text: i18n.T("delete"), can: func(item int) bool { return item > 0 }, run: func(item int) {
		r := list[item-1]
		m.askForgetResults([]forgetting{
			{i18n.Tf("Only %s, %s", r.run.Snippet, recently(r.At, m.now())), func(run results.Run, host string) bool { return run.File == r.run.File && host == r.Host }},
			{i18n.Tf("All results of %s", h.Name), func(_ results.Run, host string) bool {
				return slices.ContainsFunc(h.Names(), func(name string) bool { return strings.EqualFold(name, host) })
			}},
		})
	}}}
	return d
}

// runsMenu chooses another run for the view.
func (m *model) runsMenu() *menu {
	runs := m.saved.runs
	rows := make([][]string, len(runs))
	d := &menu{title: i18n.T("Saved results"), enter: i18n.T("show")}
	for i, r := range runs {
		bad := 0
		for _, h := range r.Results {
			if h.State != fleet.Done {
				bad++
			}
		}
		rows[i] = []string{recently(r.At, m.now()), r.Snippet, i18n.Tf("%d ok, %d not", len(r.Results)-bad, bad)}
		if r.File == m.runs.file {
			d.cursor = i
		}
	}
	for i, line := range resultLines(rows) {
		d.items = append(d.items, menuItem{label: line, run: func() tea.Cmd {
			m.useRun(runs[i])
			m.clamp()
			return nil
		}})
	}
	return d
}

// forgetting is a part of the saved results that can be deleted.
type forgetting struct {
	label string
	gone  func(r results.Run, host string) bool
}

// askForgetResults offers to delete some results, or all of them.
func (m *model) askForgetResults(parts []forgetting) {
	d := &menu{title: i18n.T("Delete saved results?"), dialog: true, items: []menuItem{cancelItem()}}
	yes := i18n.T("Delete")
	for _, p := range parts {
		d.items = append(d.items, menuItem{label: p.label, enter: yes, run: func() tea.Cmd {
			return m.forgetResults(p.gone, results.Forget(m.saved.dir, m.saved.runs, p.gone))
		}})
	}
	d.items = append(d.items, menuItem{label: i18n.T("All saved results of all hosts"), enter: yes, run: func() tea.Cmd {
		return m.forgetResults(func(results.Run, string) bool { return true }, results.Clear(m.saved.dir))
	}})
	m.openMenu(d)
}

// forgetResults follows a deletion in the view, which has results of its own.
func (m *model) forgetResults(gone func(r results.Run, host string) bool, err error) tea.Cmd {
	m.readResults()
	if err != nil {
		m.say(oneLine(err.Error()), true)
		return nil
	}
	why := i18n.T("Deleted results do not come back.")
	m.noUndo(why)
	m.say(i18n.T("Results deleted"), false)
	r := &m.runs
	if r.file == "" {
		return nil
	}
	r.results = slices.DeleteFunc(r.results, func(h fleet.Result) bool { return gone(results.Run{File: r.file}, h.Host) })
	if r.group(); len(r.results) > 0 {
		m.clamp()
		return nil
	}
	m.runs = runState{}
	if m.tab == tabResults {
		return m.show(m.back)
	}
	return nil
}

// forgetGroup is D in the view for results.
func (m *model) forgetGroup() {
	i, ok := m.selected()
	if !ok || m.runs.file == "" {
		return
	}
	g, file := m.runs.groups[i], m.runs.file
	m.askForgetResults([]forgetting{
		{i18n.Tf("Only %s", ansi.Truncate(strings.Join(g.hosts, ", "), 40, "…")), func(r results.Run, host string) bool { return r.File == file && slices.Contains(g.hosts, host) }},
		{i18n.Tf("This run of %s", m.runs.snippet.Name), func(r results.Run, _ string) bool { return r.File == file }},
	})
}

// resultTime says at what time a result is from, and how long it took if that is clear.
func (m *model) resultTime(g resultGroup) (started, took string) {
	at := g.At
	if len(g.hosts) > 1 {
		at = cmp.Or(m.runs.at, at)
	}
	if !at.IsZero() {
		started = recently(at, m.now())
	}
	if len(g.hosts) == 1 && g.Took > 0 {
		took = i18n.Tf("%.1f s", g.Took.Seconds())
	}
	return started, took
}
