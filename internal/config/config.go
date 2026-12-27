// Package config reads and changes ssc's own settings. They are optional: ssc
// works without the file, and creates it only when a setting is changed in ssc.
package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Config holds the settings.
type Config struct {
	Language string `toml:"language"` // empty follows the system
}

// DefaultPath returns the settings file of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.Config()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// Load reads the file. A missing file means default settings. With an error, the
// returned settings are still usable: they leave out what is wrong.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	meta, err := toml.Decode(string(data), &c)
	if err != nil {
		return Config{}, errors.New(i18n.Tf("%s: %v", path, err))
	}
	if c.Language != "" && !i18n.Supported(c.Language) {
		err = errors.New(i18n.Tf("%s: there is no language %q, only %s", path, c.Language, strings.Join(i18n.Languages(), ", ")))
		c.Language = ""
		return c, err
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return c, errors.New(i18n.Tf("%s: unknown setting %q", path, unknown[0].String()))
	}
	return c, nil
}

const languageComment = "# Language of the interface, such as \"en\" or \"de\". Empty follows the system.\n"

// languageLine is the setting with a one-line string, so that a comment behind
// the value survives.
var languageLine = regexp.MustCompile(`(?m)^([ \t]*language[ \t]*=[ \t]*)("[^"\n]*"|'[^'\n]*')`)

// SetLanguage changes the language in the file and leaves everything else in it
// as it is, including comments.
func SetLanguage(path, lang string) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text, value := string(data), strconv.Quote(lang)
	if at := languageLine.FindStringSubmatchIndex(text); at != nil {
		text = text[:at[4]] + value + text[at[5]:]
	} else {
		// At the top, because a line at the end could belong to a table.
		text = languageComment + "language = " + value + "\n" + text
	}
	// Never write a file that ssc could not read again.
	var c Config
	if _, err := toml.Decode(text, &c); err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	if c.Language != lang {
		return errors.New(i18n.Tf("%s: please change the language there by hand", path))
	}
	return xdg.WriteFile(path, []byte(text))
}
