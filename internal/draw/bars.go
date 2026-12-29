package draw

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
)

// Bars draws a column for each value, the highest one as high as all rows together. Any
// value above 0 can be seen. The first columns, before the values, are dots: nobody knows.
func Bars(unknown int, values []int, rows int, look lipgloss.Style) []string {
	steps := []rune(" ▁▂▃▄▅▆▇█")
	full := len(steps) - 1
	most := max(1, slices.Max(append([]int{0}, values...)))
	out := make([]string, rows)
	for row := range rows {
		below := (rows - 1 - row) * full
		var line strings.Builder
		for _, v := range values {
			height := (v*rows*full + most - 1) / most // rounded up
			line.WriteRune(steps[min(max(height-below, 0), full)])
		}
		dot := " "
		if row == rows-1 {
			dot = "·"
		}
		out[row] = Dim.Render(strings.Repeat(dot, unknown)) + look.Render(line.String())
	}
	return out
}
