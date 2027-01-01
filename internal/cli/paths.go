package cli

import (
	"fmt"
	"io"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/paths"
)

// printPaths prints full paths, so that they also work in other programs.
func printPaths(w io.Writer, config string) {
	for i, g := range paths.All(config) {
		if i > 0 {
			_, _ = fmt.Fprintln(w)
		}
		_, _ = fmt.Fprintln(w, g.Title)
		var rows [][2]string
		for _, e := range g.Entries {
			what := e.What
			if e.Missing {
				what = i18n.Tf("%s (not there yet)", what)
			}
			rows = append(rows, [2]string{clean(e.Path), what})
		}
		table(w, rows)
	}
}
