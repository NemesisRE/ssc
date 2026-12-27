package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/NemesisRE/ssc/internal/team"
)

// exportAnsible turns the output of `ansible-inventory --list` into a team list.
func exportAnsible(in io.Reader, stdout, stderr io.Writer) int {
	list, skipped, err := team.FromAnsible(in)
	for _, s := range skipped {
		_, _ = fmt.Fprintln(stderr, "ssc:", clean(s.Error()))
	}
	if err != nil {
		return fail(stderr, errors.New(clean(err.Error())))
	}
	data, err := list.Encode()
	if err == nil {
		_, err = stdout.Write(data)
	}
	if err != nil {
		return fail(stderr, err)
	}
	return exitOK
}
