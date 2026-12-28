package cli

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// formats are for programs. Without one, the output is for people.
func formats() []string { return []string{"json", "yaml"} }

func formatOption() option {
	return option{"--format", strings.Join(formats(), "|"), i18n.T("print it for scripts"), formats()}
}

// format is one of formats, or "".
type format string

func (f *format) String() string { return string(*f) }

func (f *format) Set(text string) error {
	if !slices.Contains(formats(), text) {
		return errors.New(i18n.Tf("possible are %s", strings.Join(formats(), ", ")))
	}
	*f = format(text)
	return nil
}

// encode prints the same names and values in every format.
func encode(w io.Writer, f format, v any) error {
	if f == "yaml" {
		enc := yaml.NewEncoder(w)
		enc.SetIndent(2)
		if err := enc.Encode(v); err != nil {
			return err
		}
		return enc.Close()
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
