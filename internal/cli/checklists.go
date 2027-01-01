package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// exportAnsible turns the output of `ansible-inventory --list` into a list.
func exportAnsible(in io.Reader, stdout, stderr io.Writer) int {
	list, skipped, err := hostlist.FromAnsible(in)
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

// finding is a problem in the output for scripts. Pipelines depend on the names.
type finding struct {
	File     string `json:"file" yaml:"file"`
	Line     int    `json:"line,omitempty" yaml:"line,omitempty"`
	Severity string `json:"severity" yaml:"severity"` // error or warning, in every language
	Message  string `json:"message" yaml:"message"`
}

// checkLists checks the files of lists.
func checkLists(files []string, set settable, in io.Reader, stdout, stderr io.Writer) int {
	if len(files) == 0 {
		return fail(stderr, errors.New(i18n.T("which file? For example: ssc check-list hosts.yaml")))
	}
	texts, lists := make([][]byte, len(files)), make([]hostlist.Named, len(files))
	for i, file := range files {
		var err error
		if file == "-" {
			texts[i], err = io.ReadAll(in)
		} else {
			texts[i], err = os.ReadFile(file) //nolint:gosec // the user has named it
		}
		if err != nil {
			return fail(stderr, err)
		}
		lists[i].Name = file
		lists[i].List, _ = hostlist.Check(texts[i])
	}
	var found []finding
	code := exitOK
	add := func(file string, f hostlist.Finding) {
		out := finding{File: file, Line: f.Line, Severity: "error", Message: clean(f.Text)}
		if f.Warning {
			out.Severity = "warning"
		}
		if !f.Warning || set.strict {
			code = exitProblems
		}
		found = append(found, out)
	}
	said := map[string]bool{}
	for i, file := range files {
		var others []hostlist.List
		for j := range lists {
			if j != i {
				others = append(others, lists[j].List)
			}
		}
		_, wrong := hostlist.Check(texts[i], others...)
		for _, f := range wrong {
			said[f.Text] = true
			add(file, f)
		}
	}
	if len(files) > 1 && code == exitOK { // broken lists only lead to more of the same
		for _, note := range hostlist.Combine(lists, func(string) bool { return true }).Notes {
			if !said[note] {
				add(strings.Join(files, ", "), hostlist.Finding{Warning: true, Text: note})
			}
		}
	}
	if set.format != "" {
		if err := encode(stdout, set.format, append([]finding{}, found...)); err != nil {
			return fail(stderr, err)
		}
		return code
	}
	for _, f := range found {
		where, severity := clean(f.File), sshconfig.Error
		if f.Line > 0 {
			where = fmt.Sprintf("%s:%d", where, f.Line)
		}
		if f.Severity == "warning" {
			severity = sshconfig.Warning
		}
		_, _ = fmt.Fprintf(stdout, "%s: %s: %s\n", where, severity.Label(), f.Message)
	}
	if len(found) == 0 {
		for _, l := range lists {
			_, _ = fmt.Fprintf(stdout, "%s: %s\n", clean(l.Name), i18n.Tf("No problems found. Jump hosts: %d, hosts: %d, tunnels: %d, snippets: %d, networks: %d", len(l.List.JumpHosts), len(l.List.Hosts), len(l.List.Tunnels), len(l.List.Snippets), len(l.List.Networks)))
		}
	}
	return code
}
