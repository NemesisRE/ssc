package tui

// formScroll is how far the preview of a form is scrolled. The fields above it stay
// where they are. Only if the window is too low for that, the whole form moves.
type formScroll struct {
	top    int  // lines, without pinned fields counted from where the current field is visible
	side   int  // cells to the right
	page   int  // lines that move at once, 0 if everything fits
	pinned bool // the fields stay
	over   int  // cells of the widest line of the preview that do not fit
}

// previewRows is how much of a preview has to be visible below the fields. Otherwise they
// scroll as well.
const previewRows = 4

// release shows the current field again, if scrolling has moved it.
func (s *formScroll) release() {
	if !s.pinned {
		s.top = 0
	}
}

// keys are the arrows that scroll, together with Shift.
func (s *formScroll) keys() string {
	switch {
	case s.page > 0 && s.over > 0:
		return "↑ ↓ ← →"
	case s.page > 0:
		return "↑ ↓"
	case s.over > 0:
		return "← →"
	}
	return ""
}

// fit returns the visible lines of a form, and where each line has gone, -1 if it is not
// visible. The first ones, head, are above the preview. Without room for both, the
// form begins at the line around.
func (s *formScroll) fit(lines []string, head, height, around int) (visible []string, move func(int) int) {
	if len(lines) <= height {
		s.page, s.pinned = 0, true
		return lines, func(y int) int { return y }
	}
	room := height
	if height > 1 {
		room-- // the last line says how much is left
	}
	last := len(lines) - room
	s.pinned = room-head >= previewRows
	from := 0
	if s.pinned {
		s.top = max(0, min(s.top, last))
		from = s.top
	} else {
		head = 0
		around = max(0, min(around, last))
		s.top = max(-around, min(s.top, last-around))
		from = around + s.top
	}
	s.page = max(1, room-head-1)
	visible = append(append(visible, lines[:head]...), lines[head+from:from+room]...)
	if height > 1 {
		visible = append(visible, noMarker+moreDetails(from, last-from))
	}
	return visible, func(y int) int {
		if y < head {
			return y
		}
		if y -= from; y < head || y >= room {
			return -1
		}
		return y
	}
}

// scrollFormKey scrolls with the keys that do so everywhere, and no field needs.
func (m *model) scrollFormKey(name string) bool {
	page := max(1, m.form.scroll.page)
	switch name {
	case "shift+up":
		m.scrollForm(-1, 0)
	case "shift+down":
		m.scrollForm(1, 0)
	case "pgup", "shift+pgup":
		m.scrollForm(-page, 0)
	case "pgdown", "shift+pgdown":
		m.scrollForm(page, 0)
	case "shift+left":
		m.scrollForm(0, -1)
	case "shift+right":
		m.scrollForm(0, 1)
	default:
		return false
	}
	return true
}

func (m *model) scrollForm(down, right int) {
	s := &m.form.scroll
	if s.page > 0 {
		s.top += down
	}
	if s.over > 0 {
		s.side = max(0, s.side+right*menuSide)
	}
	m.formLines() // limits it
}
