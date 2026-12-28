package theme

import "fmt"

// UpRow is the colour behind a row whose host answers.
func (s Scheme) UpRow() string { return mix(s.Background, s.Good, 16) }

// DownRow is the colour behind a row whose host does not answer.
func (s Scheme) DownRow() string { return mix(s.Background, s.Bad, 10) }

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
