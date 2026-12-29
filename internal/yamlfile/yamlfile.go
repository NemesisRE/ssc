// Package yamlfile reads YAML files that people write by hand.
package yamlfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// Problem is something wrong in a file. Line is 0 if it is not known.
type Problem struct {
	Line int
	Text string
}

func (p Problem) Error() string {
	if p.Line == 0 {
		return p.Text
	}
	return i18n.Tf("line %d: %s", p.Line, p.Text)
}

// Problems is everything that is wrong in a file.
type Problems []Problem

func (p Problems) Error() string {
	lines := make([]string, len(p))
	for i := range p {
		lines[i] = p[i].Error()
	}
	return strings.Join(lines, "\n")
}

var (
	inLine       = regexp.MustCompile(`(?s)^line (\d+): (.*)$`)
	unknownField = regexp.MustCompile(`^field (.*) not found in type \S+$`)
	twice        = regexp.MustCompile(`^mapping key "(.*)" already defined at line (\d+)$`)
	wrongType    = regexp.MustCompile("(?s)^cannot construct !!\\w+(?: `(.*)`)? into ")
)

// problem reads a message of the YAML library.
func problem(text string) Problem {
	p := Problem{Text: strings.TrimPrefix(text, "yaml: ")}
	if m := inLine.FindStringSubmatch(p.Text); m != nil {
		p.Line, _ = strconv.Atoi(m[1])
		p.Text = m[2]
	}
	if m := unknownField.FindStringSubmatch(p.Text); m != nil {
		p.Text = i18n.Tf("unknown name %q", m[1])
	} else if m := twice.FindStringSubmatch(p.Text); m != nil {
		p.Text = i18n.Tf("%q is there twice, first in line %s", m[1], m[2])
	} else if m := wrongType.FindStringSubmatch(p.Text); m != nil && m[1] != "" {
		p.Text = i18n.Tf("%q does not fit here", m[1])
	} else if m != nil {
		p.Text = i18n.T("a list or a group does not fit here, or one is missing")
	} else {
		p.Text = i18n.Tf("not valid YAML (%s)", p.Text)
	}
	return p
}

// Encode writes v with an indent of two spaces. It never breaks a long line: the
// functions that change one entry of a file count on it.
func Encode(v any) ([]byte, error) {
	return yaml.Dump(v, yaml.WithV3Defaults(), yaml.WithIndent(2), yaml.WithLineWidth(-1))
}

// Decode reads a file into v, a pointer to a struct. Unknown names are errors,
// so that a typo does not go unnoticed. An empty file leaves v as it is. partial
// tells that the rest of the file is in v despite the error, which is of the type
// Problems.
func Decode(data []byte, v any) (partial bool, err error) {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	err = d.Decode(v)
	var wrong *yaml.LoadErrors
	switch {
	case errors.Is(err, io.EOF):
		return true, nil
	case errors.As(err, &wrong):
		all := make(Problems, len(wrong.Errors))
		for i, e := range wrong.Errors {
			all[i] = problem(fmt.Sprintf("line %d: %s", e.Mark.Line, e.Message))
		}
		return true, all
	case err != nil:
		return false, Problems{problem(err.Error())}
	}
	if err := d.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return true, Problems{{Text: i18n.T("There is more than one document in the file.")}}
	}
	return true, nil
}
