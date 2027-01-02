package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Snippets run on several hosts at once, and never without a question that shows all of
// it. The results stay in the view until the next run, and in files, see results.go.

type (
	// runState is the last run of a snippet.
	runState struct {
		run     *fleet.Run // nil for a saved one
		at      time.Time  // when it has started, zero before the first one
		file    string     // where it is saved
		news    bool       // it has ended while the user was somewhere else
		snippet snippetRow
		results []fleet.Result // of all hosts, in their order
		groups  []resultGroup
		ended   bool
		copy    *copyRun // nil for a snippet
	}
	// resultGroup are hosts with the same result and the same output.
	resultGroup struct {
		fleet.Result
		hosts []string
		copy  *copyRun
	}
	// fleetMsg has news of a run.
	fleetMsg struct {
		run     *fleet.Run
		results []fleet.Result
		ended   bool
	}
)

func (r *runState) going() bool { return r.run != nil && !r.ended }

func (r *runState) finished() int {
	n := 0
	for _, h := range r.results {
		if h.State.Ended() {
			n++
		}
	}
	return n
}

// readyFor splits hosts into those that a snippet can run on now, and the others with the
// reason. login are the jump hosts that need a login first, which can ask for a code.
func (m *model) readyFor(hosts []string) (targets []fleet.Target, skipped []string, login []sshconfig.Bastion) {
	loop := m.jumpLoop()
	byReason := map[string][]string{}
	var reasons []string
	skip := func(host, why string) {
		if byReason[why] == nil {
			reasons = append(reasons, why)
		}
		byReason[why] = append(byReason[why], host)
	}
	for _, name := range hosts {
		i := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return h.Name == name })
		if i < 0 {
			continue // gone in the meantime
		}
		s := m.survey.Settings[i]
		dest := sshconfig.FirstHop(s.ProxyJump)
		b, known := m.bastion(dest)
		shared := known && m.control.CanShare(b.Settings)
		switch {
		case s.Err != nil:
			skip(name, oneLine(s.Err.Error()))
		case dest != "" && loop: // ssh would start itself without end
			skip(name, i18n.T("A jump host leads back to itself, see 0."))
		case shared && !m.open.bastions[b.Dest]:
			skip(name, i18n.Tf("Not connected to %s", b.Name))
			if !slices.ContainsFunc(login, func(o sshconfig.Bastion) bool { return o.Dest == b.Dest }) {
				login = append(login, b)
			}
		default:
			targets = append(targets, fleet.Target{Host: name, Jump: dest, Open: shared})
		}
	}
	for _, why := range reasons {
		skipped = append(skipped, why+":", "  "+strings.Join(byReason[why], ", "))
	}
	return targets, skipped, login
}

func hostsOf(targets []fleet.Target) []string {
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = t.Host
	}
	return names
}

// loginItems offer to connect the jump hosts that need a login, and then go on with again.
func (m *model) loginItems(login []sshconfig.Bastion, again func() tea.Cmd) (out []menuItem) {
	for _, b := range login {
		label := i18n.Tf("Connect %s and go on", b.Name)
		out = append(out, menuItem{label: label, enter: label, run: func() tea.Cmd { return m.loginAnd(b, again) }})
	}
	return out
}

// loginAnd connects a jump host and then goes on with again.
func (m *model) loginAnd(b sshconfig.Bastion, again func() tea.Cmd) tea.Cmd {
	cmd := m.toggleBastion(b)
	if cmd != nil {
		m.why = func() tea.Cmd {
			if m.open.bastions == nil {
				m.open.bastions = map[string]bool{}
			}
			m.open.bastions[b.Dest] = m.control.BastionOpen(m.ctx, b)
			return again()
		}
	}
	return cmd
}

// report returns what adds lines and sections with a title below the answers of a question.
func (d *menu) report(width int) (line func(...draw.Piece), section func(title string, look lipgloss.Style, texts ...string)) {
	line = func(pieces ...draw.Piece) { d.items = append(d.items, menuItem{heading: true, pieces: pieces}) }
	section = func(title string, look lipgloss.Style, texts ...string) {
		line(draw.Piece{Text: " "})
		line(draw.Piece{Text: title, Style: draw.Heading})
		for _, text := range texts {
			indent := draw.ConfigIndent
			for strings.HasPrefix(text, " ") {
				text, indent = text[1:], indent+" "
			}
			for _, l := range draw.WrapWords(sshconfig.Clean(text), width-len(indent)) {
				line(draw.Piece{Text: indent + l, Style: look})
			}
		}
	}
	return line, section
}

// askRun is the question before every start. It shows the whole command and all hosts.
func (m *model) askRun(r snippetRow, hosts []string, hidden int) tea.Cmd {
	if m.runs.going() {
		m.say(i18n.Tf("%s is still running, Y shows it.", m.runs.snippet.Name), true)
		return nil
	}
	m.snippets.last = r.Name
	return m.ifAnswered(hosts, false, func() tea.Cmd { return m.askRunOn(r, hosts, hidden, false) })
}

// askRunOn is the same question, after the user has included production systems or not.
func (m *model) askRunOn(r snippetRow, hosts []string, hidden int, included bool) tea.Cmd {
	targets, skipped, login := m.readyFor(hosts)
	risky := m.productionAmong(hostsOf(targets), len(hosts), included)
	targets = slices.DeleteFunc(targets, func(t fleet.Target) bool { return risky.leavesOut(t.Host) })
	d := &menu{title: i18n.Count(len(targets), "Run %[2]s on %[1]d host?", "Run %[2]s on %[1]d hosts?", len(targets), r.Name), dialog: true, items: []menuItem{cancelItem()}}
	switch {
	case len(targets) == 0 && risky.asks:
		d.title = i18n.Tf("Run %s on production systems?", r.Name)
	case len(targets) == 0:
		d.title = i18n.Tf("%s cannot run yet", r.Name)
		if len(login) == 0 {
			d.title = i18n.Tf("%s cannot run on these hosts", r.Name)
		}
	case len(targets) == 1:
		d.title = i18n.Tf("Run %s on %s?", r.Name, targets[0].Host)
	}
	if len(targets) > 0 {
		yes := i18n.T("Run")
		d.items = append(d.items, menuItem{label: yes, enter: yes, run: func() tea.Cmd { return m.startRun(r, targets) }})
	}
	if risky.asks {
		d.items = append(d.items, risky.box(m, func(on bool) tea.Cmd { return m.askRunOn(r, hosts, hidden, on) }))
	}
	// After a login there can be more production systems, so the user decides again.
	d.items = append(d.items, m.loginItems(login, func() tea.Cmd { return m.askRunOn(r, hosts, hidden, false) })...)
	width := m.dialogWidth()
	line, section := d.report(width)
	risky.show(section)
	section(i18n.T("Command"), draw.Base)
	for _, l := range draw.Code(strings.TrimRight(r.Command, "\n"), width) {
		line(l...)
	}
	section(i18n.T("Shell"), draw.Base, shellText(r.Interactive))
	origin := i18n.T("your own snippet")
	for _, l := range m.lists.all {
		if r.list != "" && l.source.Name == r.list {
			origin = i18n.Tf("the shared list %s, %s", r.list, l.source.Place())
		}
	}
	section(i18n.T("From"), draw.Base, origin)
	if len(targets) > 0 {
		names := hostsOf(targets)
		section(i18n.T("Hosts"), draw.Base, strings.Join(names, ", "))
		if noNetwork := m.withoutNetwork(names); len(noNetwork) > 0 {
			section(i18n.T("Without the network they need"), draw.Warn, noNetwork...)
		}
	}
	if hidden > 0 {
		skipped = append(skipped, i18n.Count(hidden, "%d selected host is hidden by search or filter.", "%d selected hosts are hidden by search or filter.", hidden))
	}
	if len(skipped) > 0 {
		section(i18n.T("Not on these hosts"), draw.Dim, skipped...)
	}
	line(draw.Piece{Text: " "})
	for _, l := range draw.WrapWords(i18n.Tf("A host has %s. What asks for a password fails.", limitText(int(m.own.SnippetTimeout().Seconds()))), width) {
		line(draw.Piece{Text: l, Style: draw.Dim})
	}
	m.openMenu(d)
	return nil
}

func (m *model) startRun(r snippetRow, targets []fleet.Target) tea.Cmd {
	runner := fleet.Runner{SSH: m.resolver, Self: m.control.Self, Timeout: m.own.SnippetTimeout(), Interactive: r.Interactive}
	next := runState{snippet: r, results: make([]fleet.Result, len(targets))}
	for i, t := range targets {
		next.results[i].Host = t.Host
	}
	next.run = runner.Start(m.ctx, targets, r.Command)
	return m.showRun(next)
}

// showRun shows the results of what has just started.
func (m *model) showRun(r runState) tea.Cmd {
	m.runs = r
	m.runs.at = m.now()
	m.runs.group()
	m.query, m.searching = "", false
	m.cursor[tabResults], m.offset[tabResults] = 0, 0
	m.status = ""
	return tea.Batch(m.show(tabResults), m.runs.wait())
}

// wait brings the next news, several at once if there are more already.
func (r *runState) wait() tea.Cmd {
	run := r.run
	return func() tea.Msg {
		msg := fleetMsg{run: run}
		var n fleet.Result
		var more bool
		select {
		case n, more = <-run.Results:
		case n = <-run.Progress:
			msg.results = append(msg.results, n)
			return msg
		}
		for more {
			msg.results = append(msg.results, n)
			select {
			case n, more = <-run.Results:
				continue
			default:
			}
			return msg
		}
		msg.ended = true
		return msg
	}
}

func (m *model) gotResults(msg fleetMsg) tea.Cmd {
	r := &m.runs
	if msg.run != r.run {
		return nil
	}
	// The same host stays selected while the groups change.
	keep := ""
	if i, ok := m.selected(); ok && m.tab == tabResults && m.cursor[tabResults] > 0 {
		keep = r.groups[i].hosts[0]
	}
	r.take(msg.results)
	r.ended = msg.ended
	r.group()
	for pos, i := range m.visible(tabResults) {
		if keep != "" && slices.Contains(r.groups[i].hosts, keep) {
			m.cursor[tabResults] = pos
		}
	}
	m.clamp()
	if !r.ended {
		return r.wait()
	}
	bad := 0
	for _, h := range r.results {
		if h.State != fleet.Done {
			bad++
		}
	}
	text := r.snippet.Name + ": " + i18n.Tf("%d ok, %d not", len(r.results)-bad, bad)
	if m.tab != tabResults {
		r.news = true
		text += ". " + i18n.T("Y shows the results.")
	}
	wrong := m.saveRun()
	if wrong != "" {
		text += ". " + wrong
	}
	m.say(text, bad > 0 || wrong != "")
	if r.copy != nil {
		return m.copiedFiles(bad)
	}
	return nil
}

// take notes the news about hosts.
func (r *runState) take(news []fleet.Result) {
	for _, n := range news {
		if i := slices.IndexFunc(r.results, func(o fleet.Result) bool { return o.Host == n.Host }); i >= 0 && (n.State.Ended() || !r.results[i].State.Ended()) {
			r.results[i] = n
		}
	}
}

// group puts equal results together. What failed comes first, then what only few hosts
// have answered, because that is what one looks for.
func (r *runState) group() {
	at := map[string]int{}
	r.groups = nil
	for _, h := range r.results {
		key := fmt.Sprintf("%d %d %s %x", h.State, h.Code, h.Reason, h.Sum)
		if r.copy != nil { // each host has its own progress and command
			key = h.Host
		}
		i, known := at[key]
		if !known {
			i, at[key] = len(r.groups), len(r.groups)
			r.groups = append(r.groups, resultGroup{Result: h, copy: r.copy})
		}
		r.groups[i].hosts = append(r.groups[i].hosts, h.Host)
	}
	for _, g := range r.groups {
		slices.SortFunc(g.hosts, natural.Compare)
	}
	rank := func(g resultGroup) int {
		switch g.State {
		case fleet.Done:
			return 1
		case fleet.Running:
			return 2
		case fleet.Waiting:
			return 3
		}
		return 0
	}
	slices.SortStableFunc(r.groups, func(a, b resultGroup) int {
		if n := rank(a) - rank(b); n != 0 {
			return n
		}
		if n := len(a.hosts) - len(b.hosts); n != 0 {
			return n
		}
		return natural.Compare(a.hosts[0], b.hosts[0])
	})
}

func (g resultGroup) label() string {
	switch g.State {
	case fleet.Done:
		if g.copy != nil {
			return i18n.T("copied")
		}
		return i18n.T("ok")
	case fleet.Failed:
		if g.copy != nil {
			return i18n.T("failed")
		}
		return i18n.Tf("exit code %d", g.Code)
	case fleet.Disconnected:
		return i18n.T("no connection")
	case fleet.TooSlow:
		return i18n.T("too slow")
	case fleet.Stopped:
		return i18n.T("stopped")
	case fleet.Skipped:
		return i18n.T("not started")
	case fleet.Running:
		return i18n.T("running …")
	}
	return i18n.T("waiting")
}

func (g resultGroup) look() lipgloss.Style {
	if !g.State.Ended() {
		return draw.Dim
	}
	if g.State != fleet.Done {
		return draw.Bad
	}
	return draw.Good
}

// names is short enough for a column.
func (g resultGroup) names() string {
	if n := len(g.hosts); n > 1 {
		return strconv.Itoa(n) + ": " + strings.Join(g.hosts, ", ")
	}
	return g.hosts[0]
}

func (g resultGroup) cells() []string {
	if g.copy != nil {
		return g.copy.cells(g)
	}
	first, more, _ := strings.Cut(strings.TrimLeft(g.Text, "\n"), "\n")
	if n := strings.Count(more, "\n") + 1; more != "" {
		first += "  (" + i18n.Count(n, "%d more line", "%d more lines", n) + ")"
	}
	switch {
	case g.Reason != "":
		first = g.Reason
	case first == "" && g.State.Ended() && g.State != fleet.Skipped:
		first = i18n.T("no output")
	}
	return []string{g.label(), g.names(), first}
}

// explain says what somebody has to know about a result besides its name.
func (g resultGroup) explain() string {
	switch {
	case g.Reason != "":
		return g.Reason
	case g.copy != nil && g.State == fleet.Stopped:
		return i18n.T("You have stopped it. One file may not be complete.")
	case g.copy != nil:
		return ""
	case g.State == fleet.TooSlow:
		return i18n.T("The time was over. The command may still be running on the host.")
	case g.State == fleet.Stopped:
		return i18n.T("You have stopped it. The command may still be running on the host.")
	case g.State == fleet.Failed && g.Code == 127:
		return i18n.T("The shell has not found a program. If it works after a login, choose the interactive shell in the snippet, which also reads files such as .bashrc.")
	case g.State == fleet.Failed && g.Code == 255:
		return i18n.T("ssh itself uses this code as well, if a connection breaks.")
	}
	return ""
}

func (m *model) describeResult(g resultGroup, title func(symbol, s string), field func(name, value string, look lipgloss.Style), add func(string)) {
	if g.copy != nil {
		job := g.copy.job
		from, to := m.showDir(here, job.From), m.showDir(there, job.To)
		if !job.Up {
			from, to = m.showDir(there, job.From), m.showDir(here, job.To)
		}
		field(i18n.T("Files"), g.copy.what(), draw.Base)
		field(i18n.T("Source"), from, draw.Base)
		field(i18n.T("Target"), to, draw.Base)
	} else {
		field(i18n.T("Snippet"), m.runs.snippet.Name, draw.Base)
	}
	field(i18n.T("Result"), g.label(), g.look())
	started, took := m.resultTime(g)
	field(i18n.T("Started"), started, draw.Base)
	field(i18n.T("Time"), took, draw.Base)
	if text := g.explain(); text != "" {
		add(draw.Dim.Render(sshconfig.Clean(text)))
	}
	title(draw.IconHost, i18n.T("Hosts")+" ("+strconv.Itoa(len(g.hosts))+")")
	const most = 8
	add(draw.Base.Render(sshconfig.Clean(strings.Join(g.hosts[:min(len(g.hosts), most)], ", "))))
	if more := len(g.hosts) - most; more > 0 {
		add(draw.Dim.Render(i18n.Tf("and %d more", more)))
	}
	if g.copy != nil {
		title(draw.IconCommand, i18n.T("Command"))
		if command := g.copy.commands[g.Host]; command != "" {
			m.addCommand(command, add)
		} else {
			add(draw.Dim.Render(byItself()))
		}
	}
	title(draw.IconCommand, i18n.T("Output"))
	if g.Text == "" || g.State == fleet.Running {
		add(draw.Dim.Render(i18n.T("nothing")))
		return
	}
	out := m.outputOf(g.Text)
	for i := range min(out.Len(), m.rowsHeight()) {
		for _, part := range draw.Wrap(out.Line(i), m.detailInner()) {
			add(draw.Render(part, m.detailInner()))
		}
	}
}

// showOutput opens the whole output of a group. name is the snippet, empty for a copy.
func (m *model) showOutput(g resultGroup, name string) {
	title := g.hosts[0]
	if n := len(g.hosts); n > 1 {
		title = i18n.Count(n, "%d host", "%d hosts", n)
	}
	d := &menu{title: title + ": " + g.label(), info: true}
	width := max(12, m.width-6)
	add := func(text string, look lipgloss.Style) {
		for _, l := range draw.Wrap([]draw.Piece{{Text: text, Style: look}}, width) {
			d.items = append(d.items, menuItem{heading: true, pieces: append(l, draw.Piece{})})
		}
	}
	started, took := m.resultTime(g)
	if what := slices.DeleteFunc([]string{sshconfig.Clean(name), started, took}, func(s string) bool { return s == "" }); len(what) > 0 {
		add(strings.Join(what, " · "), draw.Heading)
	}
	if len(g.hosts) > 1 {
		for _, l := range draw.WrapWords(sshconfig.Clean(strings.Join(g.hosts, ", ")), min(width, formWidth)) {
			add(l, draw.Dim)
		}
	}
	if text := g.explain(); text != "" {
		for _, l := range draw.WrapWords(sshconfig.Clean(text), min(width, formWidth)) {
			add(l, draw.Base)
		}
	}
	if len(d.items) > 0 {
		add(" ", draw.Base)
	}
	if g.copy != nil {
		if command := g.copy.commands[g.Host]; command != "" {
			for _, l := range draw.Code(command, width) {
				d.items = append(d.items, menuItem{heading: true, pieces: l})
			}
		} else {
			add(byItself(), draw.Dim)
		}
		add(" ", draw.Base)
	}
	if g.Text == "" || g.State == fleet.Running {
		add(i18n.T("no output"), draw.Dim)
	} else {
		out := m.outputOf(g.Text)
		for i := range out.Len() {
			for _, l := range draw.Wrap(out.Line(i), width) {
				d.items = append(d.items, menuItem{heading: true, pieces: append(l, draw.Piece{})})
			}
		}
	}
	m.openMenu(d)
}

func (m *model) stopRun() {
	if m.runs.going() {
		m.runs.run.Stop()
		if m.runs.copy != nil {
			m.say(i18n.T("Copying was stopped. One file on each host may not be complete."), false)
			return
		}
		m.say(i18n.Tf("%s was stopped. Where it had begun, it may go on.", m.runs.snippet.Name), false)
	}
}

// endRun does not leave an ssh behind when ssc ends.
func (m *model) endRun() {
	if m.runs.going() {
		m.runs.run.Stop()
		m.runs.run.Wait()
		m.runs.take(m.runs.run.Final()) // the news may already be on the way to somebody else
		m.runs.ended = true
		m.runs.group()
		_ = m.saveRun() // nobody would see why not
	}
}

func limitText(seconds int) string {
	if seconds%60 == 0 && seconds > 60 {
		return i18n.Count(seconds/60, "%d minute", "%d minutes", seconds/60)
	}
	return i18n.Count(seconds, "%d second", "%d seconds", seconds)
}
