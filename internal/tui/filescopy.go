package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/transfer"
)

// Before ssc copies, it looks at all hosts and asks, with the files that would be
// overwritten. A trial run also names all others.

type (
	filesCheckedMsg struct {
		asked int
		plans []transfer.Plan
		err   error
	}
	filesTriedMsg struct {
		asked  int
		plans  []transfer.Plan
		trials []transfer.Trial
		byScp  []transfer.Plan // not tried
		from   *menu
	}
	// copyChoice is what the question lets the user change.
	copyChoice struct {
		create bool // folders that are missing
		all    bool // also what is the same
		risky  bool // also on production systems
	}
)

// mostFiles is how many files the question names for each host.
const mostFiles = 8

// filesToCopy are the names at the source, selected or at the cursor.
func (m *model) filesToCopy() []string {
	f := &m.files
	s := &f.sides[m.source()]
	var out []string
	for _, e := range s.list { // in the order of the screen
		if s.marks[e.Name] {
			out = append(out, e.Name)
		}
	}
	if r, ok := m.selectedFile(); ok && len(out) == 0 && !r.up {
		out = append(out, r.Name)
	}
	return out
}

// checkFiles finds out what copying would do, for the question.
func (m *model) checkFiles() tea.Cmd {
	f := &m.files
	names := m.filesToCopy()
	from, to := &f.sides[m.source()], &f.sides[1-m.source()]
	switch {
	case m.runs.going():
		m.say(i18n.Tf("%s is still running, Y shows it.", m.runs.snippet.Name), true)
		return nil
	case len(names) == 0:
		m.say(i18n.T("Select what to copy with Space."), false)
		return nil
	case from.reading > 0 || to.reading > 0 || f.session == nil:
		m.say(i18n.T("ssc is still reading the folder."), false)
		return nil
	case to.dir == "":
		m.say(i18n.T("There is no folder to copy to."), true)
		return nil
	}
	f.asked++
	job := transfer.Job{Up: m.source() == here, From: from.dir, To: to.dir, Names: names, Apart: len(f.targets) > 1}
	asked, session, ctx, targets := f.asked, f.session, f.ctx, f.targets
	m.say(i18n.T("looking at what is there already …"), false)
	return func() tea.Msg {
		plans, err := session.Check(ctx, targets, job)
		return filesCheckedMsg{asked: asked, plans: plans, err: err}
	}
}

// waitsFor reports whether an answer still belongs to what is on the screen.
func (m *model) waitsFor(asked int) bool {
	if asked != m.files.asked || m.tab != tabFiles {
		return false
	}
	m.status = ""
	return m.menu == nil && m.form == nil && m.prompt == nil
}

func (m *model) askCopyFiles(msg filesCheckedMsg) {
	if !m.waitsFor(msg.asked) {
		return
	}
	if msg.err != nil {
		m.say(oneLine(msg.err.Error()), true)
		return
	}
	m.openMenu(m.copyMenu(msg.plans, copyChoice{all: m.files.all}))
}

// copyable splits the plans into those that work and the reasons against the others.
func copyable(plans []transfer.Plan, c copyChoice) (out []transfer.Plan, skipped []string) {
	why := func(p transfer.Plan) string {
		if p.Skip == "" && p.Missing && !c.create {
			return i18n.T("the folder is not there")
		}
		return oneLine(p.Skip)
	}
	var not []transfer.Plan
	for _, p := range plans {
		if why(p) == "" {
			out = append(out, p)
		} else {
			not = append(not, p)
		}
	}
	return out, byReason(not, why)
}

// byReason names the hosts, once for all with the same reason.
func byReason(plans []transfer.Plan, why func(transfer.Plan) string) (out []string) {
	hosts := map[string][]string{}
	var reasons []string
	for _, p := range plans {
		r := why(p)
		if hosts[r] == nil {
			reasons = append(reasons, r)
		}
		hosts[r] = append(hosts[r], p.Host)
	}
	for _, r := range reasons {
		out = append(out, r+":", "  "+strings.Join(hosts[r], ", "))
	}
	return out
}

// copyMenu is the question before every copy.
func (m *model) copyMenu(plans []transfer.Plan, c copyChoice) *menu {
	job, sudo := plans[0].Job, m.files.session.Sudo()
	var usable []string
	for _, p := range plans {
		if job.Up && p.Skip == "" { // a download changes nothing there
			usable = append(usable, p.Host)
		}
	}
	risky := m.productionAmong(usable, len(plans), c.risky)
	chosen := slices.DeleteFunc(slices.Clone(plans), func(p transfer.Plan) bool { return risky.leavesOut(p.Host) })
	ready, skipped := copyable(chosen, c)
	by := m.ways(ready, c.all)
	tried := append(slices.Clip(by[transfer.Rsync]), by[transfer.Direct]...)
	d := &menu{title: i18n.Count(len(plans), "Copy to %[2]s?", "Copy to %[1]d hosts?", len(plans), plans[0].Host), dialog: true, items: []menuItem{cancelItem()}}
	if !job.Up {
		d.title = i18n.Count(len(plans), "Copy from %[2]s?", "Copy from %[1]d hosts?", len(plans), plans[0].Host)
	}
	if len(ready) > 0 {
		yes := i18n.T("Copy")
		d.items = append(d.items, menuItem{label: yes, enter: yes, run: func() tea.Cmd { return m.startCopy(ready, c.all, nil) }})
	}
	if len(tried) > 0 {
		try := i18n.T("Trial run, changes nothing")
		d.items = append(d.items, menuItem{label: try, enter: i18n.T("Trial run"), run: func() tea.Cmd { return m.tryCopy(tried, by[transfer.Scp], d) }})
	}
	change := func(on bool, label string, flip func(*copyChoice)) {
		d.items = append(d.items, toggle(on, label, func() tea.Cmd {
			next := c
			flip(&next)
			m.files.all = next.all
			again := m.copyMenu(plans, next)
			again.cursor = max(0, slices.IndexFunc(again.items, func(it menuItem) bool { return it.toggle && strings.HasSuffix(it.label, label) }))
			m.openMenu(again)
			return nil
		}))
	}
	if risky.asks {
		change(c.risky, risky.label(), func(c *copyChoice) { c.risky = !c.risky })
	}
	var missing []string
	for _, p := range chosen {
		if p.Missing && p.Skip == "" && job.Up {
			missing = append(missing, p.Host)
		}
	}
	if len(missing) > 0 {
		label := i18n.Tf("Create the missing folder on %s", missing[0])
		if len(missing) > 1 {
			label = i18n.Tf("Create the missing folder on %d hosts", len(missing))
		}
		change(c.create, label, func(c *copyChoice) { c.create = !c.create })
	}
	if slices.ContainsFunc(plans, func(p transfer.Plan) bool {
		return !sudo && p.Skip == "" && m.files.session.Way(p, false) != transfer.Scp
	}) {
		change(!c.all, i18n.T("Copy only what differs"), func(c *copyChoice) { c.all = !c.all })
	}

	width := m.dialogWidth()
	line, section := d.report(width)
	risky.show(section)
	from, to := m.showDir(here, job.From), m.showDir(there, job.To)
	if !job.Up {
		from, to = m.showDir(there, job.From), m.showDir(here, job.To)
		if job.Apart {
			to = i18n.Tf("%s, with a folder for each host", to)
		}
	}
	what := shortList(job.Names)
	if len(ready) > 0 && job.Up && len(ready[0].Files) > 0 {
		what += " (" + filesText(ready[0].Files, ready[0].More) + ")"
	}
	section(i18n.T("Source"), draw.Base, from, "  "+what)
	section(i18n.T("Target"), draw.Base, to)
	if sudo && job.Up {
		section(i18n.T("With sudo"), draw.Warn, i18n.T("New files belong to root, those that are there keep their owner."))
	}
	if len(ready) > 0 {
		if len(plans) > 1 {
			names := make([]string, len(ready))
			for i, p := range ready {
				names[i] = p.Host
				if !job.Up && len(p.Files) > 0 {
					names[i] += " (" + filesText(p.Files, p.More) + ")"
				}
			}
			section(i18n.T("Hosts"), draw.Base, strings.Join(names, ", "))
		}
		old := m.overwritten(ready, c.all)
		look := draw.Warn
		if len(old) == 0 {
			old, look = []string{i18n.T("None")}, draw.Dim
		}
		section(i18n.T("Overwritten files"), look, old...)
	}
	if len(by[transfer.Rsync]) > 0 && len(by[transfer.Direct]) > 0 {
		section(i18n.T("Without rsync"), draw.Dim, byReason(by[transfer.Direct], func(p transfer.Plan) string { return p.NoRsync })...)
	}
	if len(tried) > 0 && len(by[transfer.Scp]) > 0 {
		section(i18n.T("With scp, because these hosts have no SFTP"), draw.Dim, namesOf(by[transfer.Scp]))
	}
	if len(skipped) > 0 {
		section(i18n.T("Not on these hosts"), draw.Dim, skipped...)
	}
	if len(ready) > 0 {
		title := i18n.T("Command")
		if len(ready) > 1 {
			title = i18n.T("Command, once for each host")
		}
		section(title, draw.Base)
		for _, way := range []transfer.Way{transfer.Rsync, transfer.Scp} {
			if len(by[way]) == 0 {
				continue
			}
			for _, l := range draw.Code(m.files.session.Command(by[way][0], way), width) {
				line(l...)
			}
		}
		if len(by[transfer.Direct]) > 0 {
			line(draw.Piece{Text: draw.ConfigIndent + byItself(), Style: draw.Dim})
		}
	}
	return d
}

// ways separates the hosts by how they get the files.
func (m *model) ways(plans []transfer.Plan, all bool) map[transfer.Way][]transfer.Plan {
	out := map[transfer.Way][]transfer.Plan{}
	for _, p := range plans {
		way := m.files.session.Way(p, all)
		out[way] = append(out[way], p)
	}
	return out
}

// byItself stands where the command would be.
func byItself() string { return i18n.T("none, ssc copies by itself over SFTP") }

func namesOf(plans []transfer.Plan) string {
	names := make([]string, len(plans))
	for i, p := range plans {
		names[i] = p.Host
	}
	return strings.Join(names, ", ")
}

// shortList names so many files that somebody still reads them.
func shortList(names []string) string {
	if more := len(names) - mostFiles; more > 0 {
		return strings.Join(names[:mostFiles], ", ") + ", " + i18n.Tf("and %d more", more)
	}
	return strings.Join(names, ", ")
}

// filesText says how many files there are and how large they are.
func filesText(files []transfer.File, more bool) string {
	var size int64
	for _, f := range files {
		size += f.Size
	}
	text := i18n.Count(len(files), "%d file", "%d files", len(files)) + ", " + sizeText(size)
	if more {
		text = i18n.Tf("more than %s", text)
	}
	return text
}

// overwritten names the files that are replaced, once for all hosts with the same ones.
func (m *model) overwritten(plans []transfer.Plan, all bool) (out []string) {
	hosts := map[string][]string{}
	var order []string
	for _, p := range plans {
		var names []string
		differs := m.files.session.Way(p, all) != transfer.Scp
		for _, f := range p.Replaces() {
			if differs && f.Same(*f.Old) {
				continue
			}
			name := f.Path
			if f.Old.Dir || f.Old.Time.Unix() > f.Time.Unix() {
				name += " (" + i18n.T("newer there") + ")"
				if f.Old.Dir {
					name = f.Path + " (" + i18n.T("a folder there") + ")"
				}
			}
			names = append(names, name)
		}
		text := shortList(names)
		switch {
		case p.Blind:
			text = i18n.T("not known, because the host has no SFTP")
		case text != "" && p.More:
			text += ", " + i18n.T("maybe more")
		case text == "":
			continue
		}
		if hosts[text] == nil {
			order = append(order, text)
		}
		hosts[text] = append(hosts[text], p.Host)
	}
	for _, text := range order {
		if len(plans) > 1 {
			out = append(out, strings.Join(hosts[text], ", ")+":", "  "+text)
			continue
		}
		out = append(out, text)
	}
	return out
}

// tryCopy finds out what copying would do.
func (m *model) tryCopy(plans, byScp []transfer.Plan, from *menu) tea.Cmd {
	m.files.asked++
	asked, session, ctx := m.files.asked, m.files.session, m.files.ctx
	m.say(i18n.T("Finding out what would change …"), false)
	return func() tea.Msg {
		return filesTriedMsg{asked: asked, plans: plans, trials: session.Try(ctx, plans), byScp: byScp, from: from}
	}
}

// askTried is the second question, with all changes.
func (m *model) askTried(msg filesTriedMsg) {
	if !m.waitsFor(msg.asked) {
		return
	}
	var ready []transfer.Plan
	counts := map[string]string{}
	type same struct {
		hosts []string
		trial transfer.Trial
		files int
	}
	groups := map[string]*same{}
	var order, unchanged, failed []string
	for i, t := range msg.trials {
		switch {
		case t.Err != "":
			failed = append(failed, t.Host+":", "  "+t.Err)
			continue
		case len(t.Changes) == 0:
			unchanged = append(unchanged, t.Host)
			continue
		}
		ready = append(ready, msg.plans[i])
		counts[t.Host] = i18n.Count(len(t.Changes), "%d file", "%d files", len(t.Changes))
		key := fmt.Sprintf("%#v", t.Changes)
		if groups[key] == nil {
			groups[key], order = &same{trial: t, files: len(msg.plans[i].Files)}, append(order, key)
		}
		groups[key].hosts = append(groups[key].hosts, t.Host)
	}
	d := &menu{title: i18n.T("This would be copied"), dialog: true, items: []menuItem{cancelItem()}, back: msg.from}
	if ready = append(ready, msg.byScp...); len(ready) > 0 {
		yes := i18n.T("Copy like this")
		d.items = append(d.items, menuItem{label: yes, enter: yes, run: func() tea.Cmd { return m.startCopy(ready, false, counts) }})
	}
	width := m.dialogWidth()
	line, section := d.report(width)
	for _, key := range order {
		g := groups[key]
		section(strings.Join(g.hosts, ", "), draw.Base)
		const most = 30
		for _, c := range g.trial.Changes[:min(len(g.trial.Changes), most)] {
			mark, look := "~ ", draw.Warn
			if c.New {
				mark, look = "+ ", draw.Good
			}
			for i, l := range draw.Wrap([]draw.Piece{{Text: sshconfig.Clean(c.Path), Style: look}}, width-2) {
				if i > 0 {
					mark = "  "
				}
				line(append([]draw.Piece{{Text: draw.ConfigIndent + mark, Style: look}}, l...)...)
			}
		}
		if more := len(g.trial.Changes) - most; more > 0 {
			line(draw.Piece{Text: draw.ConfigIndent + "  " + i18n.Tf("and %d more", more), Style: draw.Dim})
		}
		if n := g.files - len(g.trial.Changes); n > 0 {
			line(draw.Piece{Text: draw.ConfigIndent + "= " + i18n.Count(n, "%d file stays as it is", "%d files stay as they are", n), Style: draw.Dim})
		}
	}
	if len(order) > 0 {
		line(draw.Piece{Text: " "})
		line(draw.Piece{Text: i18n.T("+ new, ~ replaced"), Style: draw.Dim})
	}
	if len(msg.byScp) > 0 {
		section(i18n.T("Not tried, scp copies everything"), draw.Base, namesOf(msg.byScp))
	}
	if len(unchanged) > 0 {
		section(i18n.T("Nothing to do on these hosts"), draw.Dim, strings.Join(unchanged, ", "))
	}
	if len(failed) > 0 {
		section(i18n.T("The trial run did not work"), draw.Bad, failed...)
	}
	m.openMenu(d)
}

// startCopy copies. A trial run has counted what each host will get.
func (m *model) startCopy(plans []transfer.Plan, all bool, counted map[string]string) tea.Cmd {
	c := &copyRun{job: plans[0].Job, commands: map[string]string{}, files: map[string]string{}}
	r := runState{copy: c, snippet: snippetRow{Snippet: hostlist.Snippet{Name: i18n.T("Copying")}}, results: make([]fleet.Result, len(plans))}
	for i, p := range plans {
		r.results[i].Host = p.Host
		way := m.files.session.Way(p, all)
		c.commands[p.Host] = m.files.session.Command(p, way)
		files := p.Files
		if way != transfer.Scp {
			files = p.Changes()
		}
		switch text, ok := counted[p.Host]; {
		case ok:
			c.files[p.Host] = text
		case len(p.Files) > 0 && len(files) == 0 && !p.More:
			c.files[p.Host] = i18n.T("nothing was different")
		case len(files) > 0:
			c.files[p.Host] = filesText(files, p.More)
		}
	}
	m.noUndo(i18n.T("ssc does not undo copying files."))
	// Not the context of the view, which ends when somebody leaves it.
	session := &transfer.Session{SSH: m.resolver, Self: m.control.Self}
	session.Like(m.files.session)
	r.run = session.Start(m.ctx, plans, all)
	c.session = session
	return m.showRun(r)
}

// copyRun is what the results know about a copy besides the hosts.
type copyRun struct {
	session  *transfer.Session
	job      transfer.Job
	commands map[string]string // by host
	files    map[string]string // how many and how large
}

// what names the files for the details.
func (c *copyRun) what() string { return shortList(c.job.Names) }

func (c *copyRun) cells(g resultGroup) []string {
	text := g.Reason
	if text == "" && g.State.Ended() {
		text, _, _ = strings.Cut(strings.TrimLeft(g.Text, "\n"), "\n")
	}
	switch {
	case text != "":
	case g.State == fleet.Done:
		text = c.files[g.Host]
	case g.State == fleet.Running && g.Text != "":
		text = g.Text + " %"
		if n, err := strconv.Atoi(g.Text); err == nil {
			const wide = 20
			n = min(n, 100) * wide / 100
			text = strings.Repeat("█", n) + strings.Repeat("░", wide-n) + " " + text
		}
	case g.State == fleet.Stopped:
		text = i18n.T("One file may not be complete.")
	}
	return []string{g.label(), g.names(), text}
}

// copiedFiles follows the end of a copy: the folders have changed.
func (m *model) copiedFiles(bad int) tea.Cmd {
	c := m.runs.copy
	if bad == 0 {
		for at := range m.files.sides {
			m.files.sides[at].marks = nil
		}
	}
	session := c.session
	done := func() tea.Msg { session.Close(); return nil }
	if m.tab != tabFiles {
		return done
	}
	return tea.Batch(done, m.readBothSides())
}

// endFiles leaves no connection behind when ssc ends.
func (m *model) endFiles() {
	if cmd := m.closeFiles(); cmd != nil {
		cmd()
	}
	if c := m.runs.copy; c != nil {
		c.session.Close()
	}
	for _, c := range m.files.drafts {
		c.forget()
	}
}
