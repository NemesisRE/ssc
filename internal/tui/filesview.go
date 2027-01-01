package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/theme"
)

// How the two sides of the view for files are drawn.

const (
	bothSides = 80 // a narrower window shows only the side in use
	sidesGap  = 1
	sizeWidth = 8
)

// filesShape says how many lines a side has above and below its rows.
func (m *model) filesShape() (above, below int) {
	l := m.layout()
	room := m.height - l.rows - l.below
	title := 1
	if l.titled { // it is in the frame
		title = 0
	}
	switch {
	case room < 6:
		return 1, 0 // only the folder
	case room < 14:
		return title + 1, 1
	}
	return title + 2, 3
}

// sidePlace returns where a side is, with its frame. Without room for it, the width is 0.
func (m *model) sidePlace(at int) (x, width int) {
	if m.preview {
		switch {
		case at != m.files.looks:
			return 0, 0
		case m.width >= bothSides && at == here: // its preview is at the left
			return m.width - m.previewList(), m.previewList()
		case m.width >= bothSides:
			return 0, m.previewList()
		case m.scrolling():
			return 0, 0
		}
		return 0, m.width
	}
	if m.width < bothSides {
		if at != m.files.at {
			return 0, 0
		}
		return 0, m.width
	}
	left := (m.width - sidesGap) / 2
	if at == here {
		return 0, left
	}
	return left + sidesGap, m.width - left - sidesGap
}

// sideAt returns the side at a column of the screen.
func (m *model) sideAt(x int) int {
	for at := range m.files.sides {
		if from, width := m.sidePlace(at); x >= from && x < from+width {
			return at
		}
	}
	return m.files.at
}

// overFiles reports whether a line of the screen is in the sides.
func (m *model) overFiles(y int) bool {
	above, below := m.filesShape()
	l := m.layout()
	return m.tab == tabFiles && y >= l.head && y < l.head+above+1+m.rowsHeight()+below
}

func (m *model) sideTitle(at int) string {
	f := &m.files
	name := i18n.T("this computer")
	if at == there {
		name = f.shownHost()
		if n := len(f.targets); n != 1 && !m.preview {
			name = i18n.Count(n, "%d host", "%d hosts", n)
		}
		if f.session != nil && f.session.Sudo() {
			name += " (sudo)"
		}
	}
	switch {
	case m.preview:
		return name
	case m.source() == at:
		return i18n.Tf("From: %s", name)
	}
	return i18n.Tf("To: %s", name)
}

func (m *model) renderFiles() []string {
	if m.sliding > 0 && m.width >= bothSides {
		return m.renderSliding()
	}
	var out []string
	add := func(lines []string) {
		if out == nil {
			out = lines
			return
		}
		for i := range out {
			out[i] += strings.Repeat(" ", sidesGap) + lines[i]
		}
	}
	preview := func(of int) {
		if _, width := m.previewPlace(); m.preview && m.files.looks == of && width > 0 {
			add(m.renderPreview(width))
		}
	}
	preview(here)
	for at := range m.files.sides {
		if _, width := m.sidePlace(at); width > 0 {
			add(m.renderSide(at, width))
		}
	}
	preview(there)
	return out
}

func (m *model) renderSide(at, width int) []string {
	f, l := &m.files, m.layout()
	s := &f.sides[at]
	active := at == f.at && !m.scrolling()
	if width--; l.framed {
		width--
	}
	above, below := m.filesShape()
	height := m.rowsHeight()

	shown := ""
	if at == there && len(f.targets) > 1 && !m.preview {
		shown = i18n.Tf("shown: %s", sshconfig.Clean(f.shownHost()))
	}
	title, icon := sshconfig.Clean(m.sideTitle(at)), draw.IconComputer
	if at == there {
		icon = draw.IconHost
	}
	dir := m.showDir(at, s.dir)
	if s.reading > 0 {
		dir = strings.TrimSpace(dir + "  " + i18n.T("reading …"))
	}
	inner := max(1, width-2)
	// The end of a path says more than its begin.
	if w := ansi.StringWidth(dir); w > inner {
		dir = ansi.TruncateLeft(dir, w-inner+1, "…")
	}
	dir = draw.Strong.Render(dir)
	var lines []string
	add := func(text string) { lines = append(lines, draw.Pad(ansi.Truncate(text, width, "…"), width)) }
	if !l.titled && above > 1 {
		head := draw.Heading.Render(draw.Icon(icon) + title)
		if room := inner - ansi.StringWidth(head) - ansi.StringWidth(shown); shown != "" && room > 1 {
			head += strings.Repeat(" ", room) + draw.Dim.Render(shown)
		}
		add(" " + head)
	}
	add(" " + dir)
	for len(lines) < above {
		add("")
	}

	rows := f.rows(at)
	visible := make([]int, len(rows))
	for i := range visible {
		visible[i] = i
	}
	cursor, offset := s.cursor, s.offset
	if at == f.at {
		visible, cursor, offset = m.visible(tabFiles), m.cursor[tabFiles], m.offset[tabFiles]
	}
	cursor = max(0, min(cursor, len(visible)-1))
	offset = max(0, min(offset, len(visible)-height, cursor))
	if cursor >= offset+height {
		offset = cursor - height + 1
	}
	c := m.fileColumns(width, len(s.marks) > 0)
	add(draw.Heading.Render(c.line(strings.Repeat(" ", c.before), []string{i18n.T("NAME"), i18n.T("SIZE"), i18n.T("CHANGED")})))
	last := above + 1 + height
	for pos := offset; pos < len(visible) && len(lines) < last; pos++ {
		lines = append(lines, c.row(rows[visible[pos]], s.marks, active, pos == cursor))
	}
	if text := m.emptySide(at, len(visible)); text != "" {
		for _, t := range draw.WrapWords(text, max(8, width-len(noMarker))) {
			if len(lines) < last {
				add(noMarker + draw.Dim.Render(t))
			}
		}
	}
	for len(lines) < last {
		add("")
	}
	if below > 1 {
		lines = append(lines, draw.Line.Render(strings.Repeat("─", width)))
		below--
	}
	foot := m.sideFoot(at)
	for i := range below {
		if i < len(foot) {
			add(" " + ansi.Truncate(foot[i], inner, "…"))
		} else {
			add("")
		}
	}

	switch {
	case l.titled:
		if shown != "" {
			title += ", " + shown
		}
		return draw.TitledFrame(lines, width, icon, title, active)
	case l.framed:
		return draw.Frame(lines, width, active)
	}
	bar := draw.EdgeLook(active).Render("│")
	for i := range lines {
		lines[i] = bar + lines[i]
	}
	return lines
}

// emptySide says why there is nothing to see.
func (m *model) emptySide(at, visible int) string {
	s := &m.files.sides[at]
	switch {
	case s.err != "":
		return s.err
	case s.blind:
		return i18n.T("This host has no SFTP, so ssc cannot show its files. Copying to it works: search for the path of the folder.")
	case s.reading > 0 && s.list == nil:
		return ""
	case visible == 0 && at == m.files.at && m.query != "":
		return i18n.T("Nothing found.")
	case len(s.list) == 0 && s.dir != "":
		return i18n.T("This folder is empty.")
	}
	return ""
}

// sideFoot is what there is to know about a side.
func (m *model) sideFoot(at int) (out []string) {
	f := &m.files
	s := &f.sides[at]
	if at == there && len(f.targets) > 1 && !s.blind {
		var dots, missing, lost []string
		for _, t := range f.targets {
			r, known := f.has[t.Host]
			look, name := draw.Good, sshconfig.Clean(t.Host)
			switch {
			case !known || !r.State.Ended():
				look = draw.Dim
			case r.State == fleet.Failed:
				look, missing = draw.Bad, append(missing, name)
			case r.State != fleet.Done:
				look, lost = draw.Bad, append(lost, name+" ("+sshconfig.Clean(r.Reason)+")")
			}
			dots = append(dots, look.Render(strings.TrimSpace(draw.StateMark(known && r.State == fleet.Done)))+" "+draw.Base.Render(name))
		}
		out = append(out, strings.Join(dots, "   "))
		var wrong []string
		if len(missing) > 0 && s.dir != "" {
			wrong = append(wrong, i18n.Tf("Folder missing on %s", strings.Join(missing, ", ")))
		}
		if len(lost) > 0 {
			wrong = append(wrong, i18n.Tf("No access to %s", strings.Join(lost, ", ")))
		}
		if len(wrong) > 0 {
			out = append(out, draw.Bad.Render(strings.Join(wrong, ". ")))
		}
	}
	if s.note != "" {
		out = append(out, draw.Warn.Render(s.note))
	}
	if text := s.selectedFiles(); text != "" {
		out = append(out, draw.Dim.Render(text))
	}
	return out
}

// fileColumns are the widths in a side.
type fileColumns struct {
	width, before     int
	name, size, since int
	boxes             bool
}

func (m *model) fileColumns(width int, boxes bool) fileColumns {
	c := fileColumns{width: width - ansi.StringWidth(draw.CursorEnd()), before: len(noMarker), boxes: boxes}
	if boxes {
		c.before += lipgloss.Width(pickMark(true))
	}
	c.before += lipgloss.Width(draw.Icon(draw.IconFolder))
	c.name = max(1, c.width-c.before-1)
	if date := ansi.StringWidth(i18n.DateTime(m.now())); c.name >= 20+sizeWidth+date+2*columnGap {
		c.since = max(date, ansi.StringWidth(i18n.T("CHANGED")))
		c.name -= c.since + columnGap
	}
	if c.name >= 14+sizeWidth+columnGap {
		c.size = sizeWidth
		c.name -= c.size + columnGap
	}
	return c
}

func (c fileColumns) line(before string, cells []string) string {
	out := before + c.cell(cells[0], c.name, false)
	if c.size > 0 {
		out += strings.Repeat(" ", columnGap) + c.cell(cells[1], c.size, true)
	}
	if c.since > 0 {
		out += strings.Repeat(" ", columnGap) + c.cell(cells[2], c.since, false)
	}
	return out
}

func (fileColumns) cell(text string, width int, right bool) string {
	text = ansi.Truncate(text, width, "…")
	gap := strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
	if right {
		return gap + text
	}
	return text + gap
}

func (c fileColumns) row(r fileRow, marks map[string]bool, active, current bool) string {
	picked := marks[r.Name] && !r.up
	on := func(s lipgloss.Style) lipgloss.Style {
		if current && active {
			return draw.OnCursor(s)
		}
		return s
	}
	marker := noMarker
	if current && active {
		marker = draw.Marker()
	}
	out := on(draw.Accent).Render(marker)
	if c.boxes {
		box := strings.Repeat(" ", lipgloss.Width(pickMark(true)))
		if !r.up {
			box = pickMark(picked)
		}
		out += on(pickLook(picked)).Render(box)
	}
	icon, look := draw.IconFile, draw.Strong.Bold(false)
	iconLook := draw.Dim
	if r.Dir {
		icon, iconLook = draw.IconFolder, draw.Jump
	}
	if picked {
		look, iconLook = draw.Accent, draw.Accent
	}
	cells := r.cells()
	for i := range cells {
		cells[i] = sshconfig.Clean(cells[i])
	}
	out += on(iconLook).Render(draw.Icon(icon)) + on(look.Bold(current && active)).Render(c.cell(cells[0], c.name, false))
	rest := ""
	if c.size > 0 {
		rest += strings.Repeat(" ", columnGap) + c.cell(cells[1], c.size, true)
	}
	if c.since > 0 {
		rest += strings.Repeat(" ", columnGap) + c.cell(cells[2], c.since, false)
	}
	out = ansi.Truncate(out+on(draw.Dim).Render(rest), c.width, "")
	out += on(draw.Base).Render(strings.Repeat(" ", max(0, c.width-ansi.StringWidth(out))))
	switch {
	case current && active:
		return out + draw.CursorEnd()
	case draw.Style == theme.P10k || draw.Style == theme.Pills:
		return out + strings.Repeat(" ", ansi.StringWidth(draw.CursorEnd()))
	}
	return out
}
