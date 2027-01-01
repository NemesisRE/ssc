package fleet

import (
	"bytes"
	"strings"
)

// interactive wraps a command for the login shell of the host, so that it runs in a second
// one that also reads the files for a person, such as .bashrc. Some shells complain there
// that they have no terminal, and the files can print a greeting. All of that comes before
// the mark. The host itself puts errors and output into one stream, so the mark is good for
// both.
func interactive(command, mark string) string {
	// A backslash between single quotes means itself in bash and zsh, but not always in fish.
	quote := strings.NewReplacer(`'`, `'\''`, `\`, `'\\'`)
	return `"$SHELL" -ic 'echo ` + mark + "\n" + quote.Replace(command) + `' 2>&1`
}

// after passes on what follows the line with the mark, or everything if there is none:
// then something went wrong before the command, and somebody has to see it.
type after struct {
	to    *collector
	mark  string
	held  []byte
	found bool
}

func (a *after) Write(p []byte) (int, error) {
	if a.found {
		return a.to.Write(p)
	}
	a.held = append(a.held, p...)
	_, rest, found := bytes.Cut(a.held, []byte(a.mark+"\n"))
	switch {
	case found:
		a.held = rest
		a.end()
	case len(a.held) > keepBytes:
		a.end()
	}
	return len(p), nil
}

// end passes on what is still held.
func (a *after) end() {
	if len(a.held) > 0 {
		_, _ = a.to.Write(a.held) // never an error
	}
	a.held, a.found = nil, true
}
