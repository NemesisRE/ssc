// Package config reads and changes ssc's own settings. They are optional: ssc
// works without the file, and creates it only when a setting is changed in ssc.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/theme"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Config holds the settings.
type Config struct {
	Language   string `toml:"language"`    // empty follows the system
	Theme      string `toml:"theme"`       // how the interface is drawn
	ColorTheme string `toml:"color_theme"` // its colours
	NerdFont   bool   `toml:"nerd_font"`   // the terminal's font has the icons

	// SuggestedTags replaces the standard ones. It is nil if it is not set.
	SuggestedTags []string `toml:"suggested_tags"`

	AnsibleInventory string `toml:"ansible_inventory"` // file or folder for the import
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
	}
	for _, o := range []struct {
		key   string
		value *string
		known []string
	}{{"color_theme", &c.ColorTheme, theme.SchemeIDs()}, {"theme", &c.Theme, theme.Styles()}} {
		if *o.value != "" && !slices.Contains(o.known, *o.value) {
			err = errors.New(i18n.Tf("%s: there is no %s %q, only %s", path, o.key, *o.value, strings.Join(o.known, ", ")))
			*o.value = ""
		}
	}
	c.SuggestedTags = slices.DeleteFunc(c.SuggestedTags, func(t string) bool {
		if tags.Valid(t) {
			return false
		}
		err = errors.New(i18n.Tf("%s: %q in %s is not a tag", path, t, "suggested_tags"))
		return true
	})
	if unknown := meta.Undecoded(); err == nil && len(unknown) > 0 {
		err = errors.New(i18n.Tf("%s: unknown setting %q", path, unknown[0].String()))
	}
	return c, err
}

// The settings that ssc can change, with the comment for a new line.
var comments = map[string]string{
	"language":          "# Language of the interface, such as \"en\" or \"de\". Empty follows the system.\n",
	"theme":             "# How the interface is drawn: \"" + strings.Join(theme.Styles(), "\", \"") + "\".\n",
	"color_theme":       "# Colours of the interface, such as \"" + theme.SchemeIDs()[0] + "\".\n",
	"ansible_inventory": "# Ansible inventory for the import, a file or a folder.\n",
	"nerd_font":         "# Icons and arrows, for a terminal with a font from nerdfonts.com.\n",
}

// Set changes a setting in the file, to a string or a bool. It leaves everything
// else in the file as it is, including comments.
func Set(path, key string, value any) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text, literal := string(data), fmt.Sprintf("%#v", value)
	// Only a one-line value, so that a comment behind it survives.
	line := regexp.MustCompile(`(?m)^([ \t]*` + regexp.QuoteMeta(key) + `[ \t]*=[ \t]*)("[^"\n]*"|'[^'\n]*'|true|false)`)
	if at := line.FindStringSubmatchIndex(text); at != nil {
		text = text[:at[4]] + literal + text[at[5]:]
	} else {
		// At the top, because a line at the end could belong to a table.
		text = comments[key] + key + " = " + literal + "\n" + text
	}
	// Never write a file that ssc could not read again.
	var all map[string]any
	if _, err := toml.Decode(text, &all); err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	if all[key] != value {
		return errors.New(i18n.Tf("%s: please change %s there by hand", path, key))
	}
	return xdg.WriteFile(path, []byte(text))
}
