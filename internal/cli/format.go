package cli

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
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
		text, err := yamlfile.Encode(v)
		if err != nil {
			return err
		}
		_, err = w.Write(text)
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
