package theme

import "fmt"

// CursorRow is the colour behind the row with the cursor.
func (s Scheme) CursorRow() string { return mix(s.Background, s.Accent, 22) }

// Faint is for examples in empty fields of a form, clearly weaker than any value.
func (s Scheme) Faint() string { return mix(s.Panel, s.Muted, 70) }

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
