package theme

import "fmt"

// CursorRow is the colour behind the row with the cursor.
func (s Scheme) CursorRow() string { return mix(s.Background, s.Accent, 22) }

// Faint is for examples in empty fields of a form, clearly weaker than any value.
func (s Scheme) Faint() string { return mix(s.Panel, s.Muted, 70) }

// A line of a comparison has a light background. What differs within the line has a stronger
// one, and there the text is Bright, because the other colours would be too weak.
const lineTint, partTint = 22, 42

// Added is the colour behind a new line, and behind what is new within it.
func (s Scheme) Added() (line, part string) {
	return tints(s.Panel, s.Good)
}

// Removed is the same for a line that goes away.
func (s Scheme) Removed() (line, part string) {
	return tints(s.Panel, s.Bad)
}

// tints mixes a colour into the background. Most schemes have soft colours, from which only
// grey would be left, so they get stronger before.
func tints(back, colour string) (line, part string) {
	var c [3]int
	_, _ = fmt.Sscanf(colour, "#%02x%02x%02x", &c[0], &c[1], &c[2])
	low, high := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	for i := range c {
		c[i] = (c[i] - low) * high / max(1, high-low)
	}
	colour = mix(colour, fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]), 60)
	return mix(back, colour, lineTint), mix(back, colour, partTint)
}

// mix adds some percent of a second colour.
func mix(a, b string, percent int) string {
	var x, y [3]int
	_, _ = fmt.Sscanf(a, "#%02x%02x%02x", &x[0], &x[1], &x[2])
	_, _ = fmt.Sscanf(b, "#%02x%02x%02x", &y[0], &y[1], &y[2])
	for i := range x {
		x[i] += (y[i] - x[i]) * percent / 100
	}
	return fmt.Sprintf("#%02x%02x%02x", x[0], x[1], x[2])
}
