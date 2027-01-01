package tui

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/transfer"
)

// The view for files has three columns: this computer, a host, and what is in the file of the
// host under the cursor. The window shows two of them and slides to the left or right.

const (
	// mostPreview is how much of a file the preview reads.
	mostPreview = 256 << 10
	// previewPause is how long the cursor has to stay on a file before ssc reads it.
	previewPause = 150 * time.Millisecond
	previewSide  = 8 // cells for a step sideways
)

type (
	// previewKey is what the preview is of. Anything else in it means another content.
	previewKey struct {
		host, path string
		root       bool
		size       int64
		time       int64
	}
	filePreview struct {
		previewKey
		number    int // of the last question
		reading   bool
		source    draw.Source
		more      bool   // the file is longer
		note      string // why there is nothing to see
		top, left int
	}
	previewSoonMsg struct{ number int }
	previewMsg     struct {
		number int
		source draw.Source
		more   bool
		note   string
	}
)

// previewing reports whether the preview is beside the files, or above them in a narrow window.
func (m *model) previewing() bool { return m.tab == tabFiles && m.preview }

// togglePreview slides to the other two columns. The way back leads to the same side.
func (m *model) togglePreview() {
	f := &m.files
	m.preview, m.inDetails = !m.preview, false
	if m.preview {
		f.cameFrom = f.at
		m.toSide(there)
	} else {
		m.toSide(f.cameFrom)
	}
	m.clamp()
	m.saveView()
}

const (
	slideSteps = 8
	slidePause = 20 * time.Millisecond
)

type slideMsg struct{}

// slide begins to move the columns after a change of the preview. In a narrow window there is
// only one of them.
func (m *model) slide() tea.Cmd {
	if m.after == nil || m.width < bothSides {
		m.sliding = 0
		return nil
	}
	moving := m.sliding > 0
	if m.sliding = slideSteps - m.sliding; moving { // turned around on the way
		return nil
	}
	return m.after(slidePause, slideMsg{})
}

func (m *model) slideOn() tea.Cmd {
	if m.sliding = max(0, m.sliding-1); m.sliding == 0 {
		return nil
	}
	return m.after(slidePause, slideMsg{})
}

// renderSliding cuts the window out of all three columns, somewhere on the way.
func (m *model) renderSliding() []string {
	way := float64(m.sliding) / slideSteps
	way = way * way * (3 - 2*way) // slow at both ends
	if m.preview {
		way = 1 - way
	}
	part := func(from, to int) int { return from + int(math.Round(float64(to-from)*way)) }
	left := (m.width - sidesGap) / 2
	list := m.previewList()
	gone := part(0, left+sidesGap)
	columns := [][]string{m.renderSide(here, left), m.renderSide(there, part(m.width-left-sidesGap, list)), m.renderPreview(m.width - list - sidesGap)}
	out := make([]string, len(columns[0]))
	gap := strings.Repeat(" ", sidesGap)
	for i := range out {
		out[i] = draw.Pad(ansi.Cut(columns[0][i]+gap+columns[1][i]+gap+columns[2][i], gone, gone+m.width), m.width)
	}
	return out
}

// previewList is how wide the list is beside the preview.
func (m *model) previewList() int { return max(36, m.width*2/5) }

// previewPlace is where the preview is, with its frame.
func (m *model) previewPlace() (x, width int) {
	if _, list := m.sidePlace(there); m.width >= bothSides {
		x = list + sidesGap
	} else if list > 0 {
		return 0, 0
	}
	return x, m.width - x
}

// fileHere is the file under the cursor and its path, if it is on a host.
func (m *model) fileHere() (r fileRow, path string, ok bool) {
	f := &m.files
	r, ok = m.selectedFile()
	if !ok || r.up || r.Dir || f.at != there || f.session == nil {
		return r, "", false
	}
	return r, transfer.Remote{}.Join(f.sides[there].dir, r.Name), true
}

// shownFile is the row whose file the preview shows, also if the keys are at the other side.
func (m *model) shownFile() (fileRow, bool) {
	f := &m.files
	if f.at == there {
		r, _, ok := m.fileHere()
		return r, ok
	}
	rows, at := f.rows(there), f.sides[there].cursor
	if at >= len(rows) || rows[at].Dir {
		return fileRow{}, false
	}
	return rows[at], true
}

// lookIntoFile runs after everything that happens, and reads the file that the cursor has
// come to.
func (m *model) lookIntoFile() tea.Cmd {
	if !m.previewing() || m.files.sides[there].reading > 0 {
		return nil
	}
	p := &m.files.view
	var key previewKey
	r, path, ok := m.fileHere()
	if ok {
		key = previewKey{host: m.files.shownHost(), path: path, root: m.files.session.Sudo(), size: r.Size, time: r.Time.Unix()}
	}
	if key == p.previewKey {
		return nil
	}
	same := key.path == p.path
	*p = filePreview{previewKey: key, number: p.number + 1, top: p.top, left: p.left}
	if !same {
		p.top, p.left = 0, 0
	}
	if !ok {
		return nil
	}
	p.reading = true
	soon := previewSoonMsg{p.number}
	if m.after == nil || m.sliding > 0 { // the cursor is not on its way to another file
		return func() tea.Msg { return soon }
	}
	return m.after(previewPause, soon)
}

func (m *model) readPreview(msg previewSoonMsg) tea.Cmd {
	f := &m.files
	if msg.number != f.view.number || f.session == nil || !m.previewing() {
		return nil
	}
	on, ctx, path, root := f.session.On(f.targets[f.shown]), f.ctx, f.view.path, f.view.root
	return func() tea.Msg {
		out := previewMsg{number: msg.number}
		data, _, more, err := on.Read(ctx, path, mostPreview)
		switch {
		case err != nil:
			out.note = m.whyNoFile(err, root)
		case !draw.IsText(data):
			out.note = i18n.T("This is not a text.")
		case len(data) == 0:
			out.note = i18n.T("This file is empty.")
		default:
			out.source, out.more = draw.NewSource(path, string(data)), more
		}
		return out
	}
}

// whyNoFile is for the user, who can do something about some of the errors.
func (*model) whyNoFile(err error, root bool) string {
	switch {
	case errors.Is(err, os.ErrPermission) && !root:
		return i18n.T("No permission. # tries it with sudo.")
	case errors.Is(err, os.ErrPermission):
		return i18n.T("No permission, not even with sudo.")
	case errors.Is(err, os.ErrNotExist):
		return i18n.T("The file is not there any more.")
	case errors.Is(err, transfer.ErrNoFile):
		return i18n.T("This is not a file with a content, but for example a socket.")
	}
	return oneLine(err.Error())
}

func (m *model) gotPreview(msg previewMsg) {
	p := &m.files.view
	if msg.number != p.number {
		return
	}
	p.reading, p.source, p.more, p.note = false, msg.source, msg.more, msg.note
	m.scrollPreview(0)
}

// previewRows is how many lines of the file have room.
func (m *model) previewRows() int {
	above, below := m.filesShape()
	if room := above + 1 + m.rowsHeight() + below; room > 4 {
		return room - m.previewHead() - 1
	}
	return 1
}

// previewHead is how many lines are above the file.
func (m *model) previewHead() int {
	if above, _ := m.filesShape(); above < 2 || m.layout().titled {
		return 1
	}
	return 2
}

func (m *model) scrollPreview(delta int) {
	p := &m.files.view
	p.top = max(0, min(p.top+delta, p.source.Len()-m.previewRows()))
}

// previewSideways scrolls long lines. Beyond the first column is the list, and beyond that
// this computer.
func (m *model) previewSideways(delta int) {
	p := &m.files.view
	switch {
	case !m.scrolling() && delta < 0:
		m.togglePreview()
		m.toSide(here)
	case !m.scrolling():
		m.searching, m.inDetails = false, delta > 0
	case delta < 0 && p.left == 0:
		m.inDetails = false
	default:
		widest := 0
		for i := p.top; i < min(p.source.Len(), p.top+m.previewRows()); i++ {
			widest = max(widest, draw.Width(p.source.Line(i)))
		}
		p.left = max(0, min(p.left+delta*previewSide, max(p.left, widest-previewSide)))
	}
}

// previewInfo are the facts about the file that the list has no room for.
func (m *model) previewInfo(r fileRow) string {
	parts := []string{r.Mode.Perm().String(), sizeText(r.Size)}
	if r.Mode.Perm() == 0 {
		parts = parts[1:]
	}
	if kind := m.files.view.source.Kind; kind != "" {
		parts = append(parts, kind)
	}
	if r.Link {
		parts = append(parts, i18n.T("link"))
	}
	if m.draftOf(m.files.view.host, m.files.view.path) != nil {
		parts = append(parts, i18n.T("with changes that are not saved"))
	}
	return strings.Join(parts, "  ")
}

func (m *model) renderPreview(width int) []string {
	l, p := m.layout(), &m.files.view
	active := m.scrolling()
	if width--; l.framed {
		width--
	}
	above, below := m.filesShape()
	last := above + 1 + m.rowsHeight() + below
	r, isFile := m.shownFile()
	title := i18n.T("Preview")
	info := ""
	if isFile {
		title = sshconfig.Clean(r.Name)
		info = m.previewInfo(r)
	}
	inner := max(1, width-2)
	var lines []string
	add := func(text string) {
		if len(lines) < last {
			lines = append(lines, draw.Pad(ansi.Truncate(text, width, ""), width))
		}
	}
	if m.previewHead() > 1 {
		add(" " + draw.Heading.Render(ansi.Truncate(draw.Icon(draw.IconFile)+title, inner, "…")))
	}
	add(" " + draw.Dim.Render(ansi.Truncate(info, inner, "…")))
	note := p.note
	switch {
	case p.reading:
		note = i18n.T("reading …")
	case !isFile:
		note = i18n.T("Select a file to look into it.")
	}
	rows := m.previewRows()
	if note != "" {
		for _, t := range draw.WrapWords(note, inner) {
			add(" " + draw.Dim.Render(t))
		}
	} else {
		digits := len(strconv.Itoa(p.source.Len()))
		for i := p.top; i < min(p.source.Len(), p.top+rows); i++ {
			number := strconv.Itoa(i + 1)
			text := p.source.Line(i)
			room := max(0, width-digits-4)
			line := ansi.Cut(draw.Render(text, p.left+room), p.left, p.left+room)
			end := " "
			if draw.Width(text) > p.left+room {
				end = draw.Accent.Render("›")
			}
			add(" " + draw.Dim.Render(strings.Repeat(" ", digits-len(number))+number) + draw.Line.Render("│") + draw.Pad(line, room) + end)
		}
	}
	for len(lines) < last-1 {
		add("")
	}
	foot := ""
	if note == "" {
		foot = moreDetails(p.top, max(0, p.source.Len()-p.top-rows))
		if p.more && p.top+rows >= p.source.Len() {
			foot = draw.Warn.Render(i18n.Tf("Only the first %s are shown.", sizeText(mostPreview)))
		}
	}
	add(" " + ansi.Truncate(foot, inner, "…"))
	switch {
	case l.titled:
		return draw.TitledFrame(lines, width, draw.IconFile, title, active)
	case l.framed:
		return draw.Frame(lines, width, active)
	}
	bar := draw.EdgeLook(active).Render("│")
	for i := range lines {
		lines[i] = bar + lines[i]
	}
	return lines
}

// Sudo is for the hosts of the view, and ends with it.

type sudoMsg struct {
	session *transfer.Session
	asked   int
	errs    map[string]error
	all     []fleet.Target
}

func (m *model) toggleSudo() tea.Cmd {
	f := &m.files
	if f.session == nil {
		return nil
	}
	if f.session.Sudo() {
		f.session.UseSudo(false)
		m.say(i18n.T("Without sudo again."), false)
		return m.readSide(there, f.sides[there].dir, m.focused())
	}
	return m.trySudo(f.targets, "")
}

// focused is the name under the cursor on the side of the host.
func (m *model) focused() string {
	if r, ok := m.selectedFile(); ok && m.files.at == there {
		return r.Name
	}
	return ""
}

func (m *model) trySudo(targets []fleet.Target, password string) tea.Cmd {
	f := &m.files
	f.asked++
	session, ctx, asked := f.session, f.ctx, f.asked
	m.say(i18n.T("asking for sudo …"), false)
	return func() tea.Msg {
		return sudoMsg{session: session, asked: asked, all: targets, errs: session.TrySudo(ctx, targets, password)}
	}
}

func (m *model) gotSudo(msg sudoMsg) tea.Cmd {
	f := &m.files
	if msg.session != f.session || !m.waitsFor(msg.asked) {
		return nil
	}
	var wait []fleet.Target
	var names []string
	wrong := false
	for _, t := range msg.all {
		err := msg.errs[t.Host]
		switch {
		case errors.Is(err, transfer.ErrPassword), errors.Is(err, transfer.ErrWrongPassword):
			wait, names = append(wait, t), append(names, sshconfig.Clean(t.Host))
			wrong = wrong || errors.Is(err, transfer.ErrWrongPassword)
		case err != nil && t.Host == f.shownHost(): // the others say it in the line for the hosts
			m.say(i18n.Tf("No sudo on %s: %s", t.Host, oneLine(err.Error())), true)
			return nil
		}
	}
	if len(wait) > 0 {
		m.prompt = newPrompt(i18n.Tf("Password for sudo on %s:", strings.Join(names, ", ")), "", nil, func(text string) tea.Cmd {
			if text == "" {
				return nil
			}
			m.prompt = nil
			return m.trySudo(wait, text)
		})
		m.prompt.secret, m.prompt.enter = true, i18n.T("continue")
		if wrong {
			m.prompt.err = i18n.T("wrong password")
		}
		return nil
	}
	f.session.UseSudo(true)
	m.say(i18n.T("You are root on the hosts now, # ends it."), false)
	return m.readSide(there, f.sides[there].dir, m.focused())
}
