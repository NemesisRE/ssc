package tui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// lookEvery is how often ssc looks for new versions while it runs.
const lookEvery = time.Hour

// level says how much a message matters.
type level int

const (
	levelError level = iota
	levelWarning
	levelInfo
	levelCount
)

func (l level) label() string {
	return []string{i18n.T("error"), i18n.T("warning"), i18n.T("info")}[l]
}

func (l level) look() lipgloss.Style { return []lipgloss.Style{draw.Bad, draw.Heading, draw.Accent}[l] }

// mark tells the levels apart without colours.
func (l level) mark() string {
	if draw.NerdFont {
		return []string{draw.IconError, draw.IconWarning, draw.IconInfo}[l] + " "
	}
	return []string{"✗", "!", "i"}[l]
}

// message is something that the user should know and can do something about. What has no
// answer in ssc does not belong here.
type message struct {
	level  level
	text   string
	detail func() []string
	enter  string // what Enter does, and the same for a button
	button string
	run    func() tea.Cmd

	problem *sshconfig.Problem // in the SSH config
}

// messages are the rows of the view, what matters most comes first.
func (m *model) messages() []message {
	if m.survey == nil {
		return nil
	}
	var out []message
	for i := range m.survey.Problems {
		out = append(out, m.problemMessage(&m.survey.Problems[i]))
	}
	if m.lists.outdated && !m.newLists() { // taking over a list updates all files
		out = append(out, message{
			level: levelWarning, text: i18n.T("The SSH files do not fit the lists"),
			enter: i18n.T("update"), button: i18n.T("Update"), run: m.updateListFiles,
		})
	}
	for i, l := range m.lists.all {
		switch {
		case l.next != nil:
			out = append(out, message{
				level: levelInfo, text: i18n.Tf("New version of the shared list %s", l.source.Name),
				detail: func() []string { return strings.Split(listPreview(*l.next, l.used, nil), "\n") },
				enter:  i18n.T("show changes"), button: i18n.T("Show changes"), run: func() tea.Cmd { return m.takeOver(i) },
			})
		case l.err != "" && !l.missing:
			failed := message{
				level: levelInfo, text: i18n.Tf("The shared list %s is not up to date", l.source.Name),
				detail: func() []string { return []string{l.err} },
				enter:  i18n.T("log in"), button: i18n.T("Log in"), run: func() tea.Cmd { return m.loginList(i) },
			}
			if l.source.File != "" {
				failed.enter, failed.button = i18n.T("try again"), i18n.T("Try again")
			}
			out = append(out, failed)
		}
	}
	for _, u := range m.unclearNetworks() {
		out = append(out, u.message(m))
	}
	if n := m.toCleanUp(); n > 0 {
		out = append(out, message{
			level: levelInfo, text: i18n.Count(n, "%d host does not answer any more or is there twice", "%d hosts do not answer any more or are there twice", n),
			detail: func() []string { return []string{i18n.T("Nothing changes until you decide.")} },
			enter:  i18n.T("show"), button: i18n.T("Show"), run: func() tea.Cmd { return m.show(tabCleanup) },
		})
	}
	if len(m.updates.newer) > 0 {
		out = append(out, message{
			level: levelInfo, text: i18n.T("New version of ssc") + ": " + m.updateTitle(), detail: m.updateNotes,
			enter: i18n.T("details"), button: i18n.T("Details"), run: m.showUpdates,
		})
	}
	slices.SortStableFunc(out, func(a, b message) int { return int(a.level - b.level) })
	return out
}

func (m *model) problemMessage(p *sshconfig.Problem) message {
	out := message{level: levelWarning, text: p.Message(), problem: p, detail: p.Advice}
	if p.Severity == sshconfig.Error {
		out.level = levelError
	}
	switch {
	case fixable(*p):
		out.enter, out.button, out.run = i18n.T("correct"), i18n.T("Fix"), func() tea.Cmd { return m.fixProblem(*p) }
	case sshconfig.IsListFile(p.File):
		out.enter, out.button = i18n.T("shared lists"), i18n.T("Shared lists")
		out.run = func() tea.Cmd { m.openMenu(m.listMenu()); return nil }
	default:
		out.enter, out.button, out.run = i18n.T("open in your editor"), i18n.T("Open in your editor"), m.openEditor
	}
	return out
}

func (m *model) selectedMessage() (message, bool) {
	i, ok := m.selected()
	if !ok || m.tab != tabMessages {
		return message{}, false
	}
	return m.messages()[i], true
}

// where names the place of a message for the list, if it has one.
func (n message) where() string {
	if n.problem == nil {
		return ""
	}
	return baseName(n.problem.File) + ":" + strconv.Itoa(max(1, n.problem.Line))
}

// describe returns the lines for the details.
func (n message) describe(width int, title func(symbol, text string), add func(string)) {
	add(n.level.look().Render(n.level.label()))
	add(draw.Base.Render(sshconfig.Clean(oneLine(n.text))))
	var more []string
	if n.detail != nil {
		more = n.detail()
	}
	look := draw.Base
	if n.problem != nil && len(more) > 0 {
		title(draw.IconCheck, i18n.T("Suggestion"))
		look = draw.Good
	} else if len(more) > 0 {
		add("")
	}
	for _, l := range draw.Lines(more, look, width) {
		for _, part := range draw.WrapRow(l, width) {
			add(part)
		}
	}
	if n.problem != nil {
		title(draw.IconFile, i18n.T("Source"))
		add(draw.Dim.Render(sshconfig.Clean(n.problem.Where())))
	}
}

// levelCounts returns the numbers for the title of the view, those above zero.
func (m *model) levelCounts() []draw.Piece {
	var n [levelCount]int
	for _, msg := range m.messages() {
		n[msg.level]++
	}
	var out []draw.Piece
	for l, count := range n {
		if count > 0 {
			out = append(out, draw.Piece{Text: " " + level(l).mark() + strconv.Itoa(count), Style: level(l).look()})
		}
	}
	return out
}

// lookAgain looks for new versions of the lists and of ssc from time to time, for those
// who keep it open. It waits while something is open that a new version could disturb.
func (m *model) lookAgain() tea.Cmd {
	if m.looked.IsZero() {
		m.looked = m.now() // the start has just done it
	}
	if m.now().Sub(m.looked) < lookEvery || m.lists.fetching || m.menu != nil || m.form != nil || m.prompt != nil {
		return nil
	}
	m.looked = m.now()
	for i := range m.lists.all {
		m.lists.all[i].tried = false // see fetchRemote
	}
	return tea.Batch(m.fetchAllLists(false), m.checkUpdates())
}

// sameList reports whether two versions of a list have the same content.
func sameList(a *hostlist.List, b hostlist.List) bool { return a != nil && b.Diff(*a).None() }
