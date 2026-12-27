// Package yamlfile reads YAML files that people write by hand.
package yamlfile

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/NemesisRE/ssc/internal/i18n"
)

var unknownField = regexp.MustCompile(`^(line \d+): field (.*) not found in type \S+$`)

// Decode reads a file into v, a pointer to a struct. Unknown names are errors,
// so that a typo does not go unnoticed. An empty file leaves v as it is. partial
// tells that the rest of the file is in v despite the error.
func Decode(data []byte, v any) (partial bool, err error) {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	err = d.Decode(v)
	var wrong *yaml.TypeError
	switch {
	case errors.Is(err, io.EOF):
		return true, nil
	case errors.As(err, &wrong):
		lines := make([]string, len(wrong.Errors))
		for i, l := range wrong.Errors {
			lines[i] = l
			if m := unknownField.FindStringSubmatch(l); m != nil {
				lines[i] = i18n.Tf("%s: unknown name %q", m[1], m[2])
			}
		}
		return true, errors.New(strings.Join(lines, "\n"))
	case err != nil:
		return false, errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if err := d.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return true, errors.New(i18n.T("There is more than one document in the file."))
	}
	return true, nil
}
