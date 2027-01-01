package panes

import (
	"strconv"
	"strings"
)

// windowsTerminalArgs opens a tab, in the window of ssc or a new one, and splits it. A split
// always divides the pane with the focus, and the new pane has the focus then. So first
// come the columns from left to right, then the rows of each column from the last one back.
func windowsTerminalArgs(j Job, inside bool) []string {
	window := "new"
	if inside {
		window = "0" // the one used last
	}
	rows := j.rowsOf()
	args := []string{"-w", window}
	open := func(host string, how ...string) {
		if len(args) > 2 {
			args = append(args, ";")
		}
		args = append(append(args, how...), "--title", label(host), "--suppressApplicationTitle")
		for _, arg := range j.command(host) {
			args = append(args, strings.ReplaceAll(arg, ";", `\;`))
		}
	}
	// share is the part of a pane that the new one takes, if so many have to fit there.
	share := func(left int) string {
		return strconv.FormatFloat(float64(left-1)/float64(left), 'f', 3, 64)
	}
	columns := len(rows[0])
	open(rows[0][0], "new-tab")
	for c := 1; c < columns; c++ {
		open(rows[0][c], "split-pane", "-V", "--size", share(columns-c+1))
	}
	for c := columns - 1; c >= 0; c-- {
		height := len(rows)
		if c >= len(rows[height-1]) {
			height-- // the last row can be shorter
		}
		for r := 1; r < height; r++ {
			open(rows[r][c], "split-pane", "-H", "--size", share(height-r+1))
		}
		if c > 0 {
			args = append(args, ";", "move-focus", "left")
		}
	}
	if len(j.Hosts) > 1 {
		args = append(args, ";", "move-focus", "first")
	}
	return args
}
