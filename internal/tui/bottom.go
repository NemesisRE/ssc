package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// The last line of the screen has the keys and, behind them, the last message. A
// prompt such as the one for a tag takes it over, and its menu opens above it.

// How long messages stay. Errors take longer to read and matter more, and work
// that goes on replaces its message at the end.
const (
	showDone  = 6 * time.Second
	showError = 20 * time.Second
	showBusy  = 2 * time.Minute
)

// forgetMsg removes a message, unless there is a newer one.
type forgetMsg struct{ said int }

func (m *model) say(text string, bad bool) {
	m.status, m.statusBad = i18n.System(text), bad
	m.said++
}

// forget removes the current message later.
func (m *model) forget() tea.Cmd {
	if m.after == nil {
		return nil
	}
	return m.after(m.messageTime(), forgetMsg{m.said})
}

func (m *model) messageTime() time.Duration {
	switch {
	case m.statusBad:
		return showError
	case strings.HasSuffix(m.status, "…"):
		return showBusy
	}
	return showDone
}

// later delivers a message after some time.
func later(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

func (m *model) bottom() strip {
	out, _ := m.lastLine()
	return out
}

// lastLine also returns the keys that had no room.
func (m *model) lastLine() (out strip, rest []hint) {
	out.y = m.height - 1
	const gap = 2
	keys := func(room int) (pieces []draw.Piece) {
		var line []hint
		line, rest = m.hints(room)
		return renderHints(line)
	}
	if m.prompt != nil {
		text := m.promptLine() + strings.Repeat(" ", gap)
		out.pieces = append([]draw.Piece{{Text: text}}, keys(m.width-ansi.StringWidth(text))...)
		return out, rest
	}
	if m.status == "" {
		out.pieces = keys(m.width)
		return out, rest
	}
	look, symbol := draw.Good, draw.IconCheck
	if m.statusBad {
		look, symbol = draw.Bad, draw.IconProblem
	}
	text := draw.Icon(symbol) + m.status
	// A long message is worth more than the keys, which come back after it. In a
	// menu it is the other way round.
	room := m.width - ansi.StringWidth(text) - gap
	if m.menu != nil {
		room = m.width
	}
	out.pieces = keys(room)
	room = max(0, m.width-draw.Width(out.pieces))
	said := draw.Piece{Text: ansi.Truncate(text, room, "…"), Style: look}
	if m.leaving() { // with the mouse, a click on it is the second q
		said.Key = char('q')
	}
	out.pieces = append(out.pieces, said)
	return out, rest
}

func (m *model) promptLine() string {
	p := m.prompt
	// The end of a long text stays visible, also in a narrow window.
	label := ansi.Truncate(p.label, max(0, m.width-30), "…") + " "
	text := draw.Heading.Render(label) + p.render(true, m.width-ansi.StringWidth(label))
	if left := m.width - ansi.StringWidth(text); p.err != "" && left > 0 {
		text += draw.Bad.Render(ansi.Truncate("  "+p.err, left, "…"))
	} else if p.advice != nil && left > 0 {
		value := p.value()
		if list := p.matches(); p.picked >= 0 && p.picked < len(list) {
			value = list[p.picked]
		}
		if advice := p.advice(value); advice != "" {
			text += draw.Warn.Render(ansi.Truncate("  "+advice, left, "…"))
		}
	}
	return text
}

// connectedBastions counts the jump hosts with an open connection.
func (m *model) connectedBastions() int {
	n := 0
	for _, b := range m.survey.Bastions {
		if m.open.bastions[b.Dest] {
			n++
		}
	}
	return n
}
