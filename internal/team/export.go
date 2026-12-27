package team

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// exported is the first line of every file from an export. Only such a file is
// replaced by the next one.
const exported = "# Exported by ssc, which replaces this file with the next export.\n"

// Export writes a list to a file, which others can add as a team list.
func (l List) Export(path string) error {
	data, err := l.Encode()
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path) //nolint:gosec // the user has typed the path
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !strings.HasPrefix(string(old), exported):
		return errors.New(i18n.T("This file exists already and does not come from an export."))
	}
	return xdg.WriteFile(path, append([]byte(exported), data...))
}
