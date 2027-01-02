// Package config reads and changes ssc's own settings. They are optional: ssc
// works without the file, and creates it only when a setting is changed in ssc.
package config

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/keyboard"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/theme"
	"github.com/NemesisRE/ssc/internal/xdg"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// Config holds the settings.
type Config struct {
	Language   string `yaml:"language"`    // empty follows the system
	Theme      string `yaml:"theme"`       // how the interface is drawn
	ColorTheme string `yaml:"color_theme"` // its colours
	NerdFont   bool   `yaml:"nerd_font"`   // the terminal's font has the icons

	// Keyboard is the language of a keyboard without Latin letters. Empty follows the
	// system.
	Keyboard string `yaml:"keyboard"`

	// DateFormat and TimeFormat are written as in strftime. Empty follows the language.
	DateFormat string `yaml:"date_format"`
	TimeFormat string `yaml:"time_format"`

	// SuggestedTags replaces the standard ones. It is nil if it is not set.
	SuggestedTags []string `yaml:"suggested_tags"`

	// ProductionTags mark the hosts that need an extra yes among several. It is nil if it is
	// not set.
	ProductionTags []string `yaml:"production_tags"`

	AnsibleInventory string `yaml:"ansible_inventory"` // file or folder for the import

	// KittenSSH opens sessions with the ssh of kitty, if ssc runs in kitty.
	KittenSSH bool `yaml:"kitten_ssh"`

	// CheckReachability is nil if it is not set, which means yes.
	CheckReachability *bool `yaml:"check_reachability"`

	// CheckUpdates is nil if it is not set, which means yes.
	CheckUpdates *bool `yaml:"check_updates"`

	// UnusedAfterDays is 0 if it is not set.
	UnusedAfterDays int `yaml:"unused_after_days"`

	// SnippetSeconds is 0 if it is not set.
	SnippetSeconds int `yaml:"snippet_timeout"`

	// KeepResultsDays is nil if it is not set, and 0 to save no results.
	KeepResultsDays *int `yaml:"keep_results"`

	// SessionsIn is the program for several sessions side by side. Empty takes the one that
	// fits best.
	SessionsIn string `yaml:"sessions_in"`

	// SessionsLayout is how they are arranged. Empty is a grid.
	SessionsLayout string `yaml:"sessions_layout"`

	Commands []Command `yaml:"commands"`

	Lists []List `yaml:"lists"` // the first one wins
}

const (
	maxSnippetSeconds = 24 * 60 * 60
	maxResultsDays    = 365
)

// ChecksReachability reports whether ssc checks hosts by itself.
func (c Config) ChecksReachability() bool {
	return c.CheckReachability == nil || *c.CheckReachability
}

// ChecksUpdates reports whether ssc looks for new versions by itself.
func (c Config) ChecksUpdates() bool { return c.CheckUpdates == nil || *c.CheckUpdates }

// UnusedAfter is the number of days without an answer or a connection after which ssc
// suggests to clean up a host.
func (c Config) UnusedAfter() int { return cmp.Or(c.UnusedAfterDays, 90) }

// Production are the tags of production systems.
func (c Config) Production() []string {
	if c.ProductionTags == nil {
		return []string{"ENV::prod"}
	}
	return c.ProductionTags
}

// SnippetTimeout is how long a snippet may take on a host.
func (c Config) SnippetTimeout() time.Duration {
	return time.Duration(cmp.Or(c.SnippetSeconds, 60)) * time.Second
}

// KeepResults is how many days the results of snippets are saved, 0 for not at all.
func (c Config) KeepResults() int {
	if c.KeepResultsDays == nil {
		return 7
	}
	return *c.KeepResultsDays
}

// List is where a list of hosts comes from, one of Git, SSH and File.
type List struct {
	Name string `yaml:"name"`
	Git  string `yaml:"git,omitempty"`
	SSH  string `yaml:"ssh,omitempty"`  // a host, usually a jump host
	Path string `yaml:"path,omitempty"` // the file in the repository or on the host
	File string `yaml:"file,omitempty"`

	// TunnelPorts are other local ports for tunnels of the list, by name.
	TunnelPorts map[string]int `yaml:"tunnel_ports,omitempty"`
}

// Source returns the list as one that keeps its state below dir.
func (l List) Source(dir string) hostlist.Source {
	return hostlist.Source{Name: l.Name, Git: l.Git, SSH: l.SSH, Path: l.Path, File: xdg.Expand(l.File), Dir: filepath.Join(dir, l.Name)}
}

// DefaultPath returns the settings file of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.Config()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

// Load reads the file. A missing file means default settings. With an error, the
// returned settings are still usable: they leave out what is wrong.
func Load(path string) (Config, error) {
	data, err := xdg.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	partial, err := yamlfile.Decode(data, &c)
	if err != nil {
		err = errors.New(i18n.Tf("%s: %v", path, err))
	}
	if !partial {
		return Config{}, err
	}
	if _, ok := i18n.Match(c.Language); c.Language != "" && !ok {
		err = errors.New(i18n.Tf("%s: there is no language %q, only %s", path, c.Language, strings.Join(i18n.Languages(), ", ")))
		c.Language = ""
	}
	for _, o := range []struct {
		key   string
		value *string
		known []string
	}{{"color_theme", &c.ColorTheme, theme.SchemeIDs()}, {"theme", &c.Theme, theme.Styles()}, {"keyboard", &c.Keyboard, keyboard.Languages()}, {"sessions_in", &c.SessionsIn, panes.IDs()}, {"sessions_layout", &c.SessionsLayout, panes.Layouts()}} {
		if *o.value != "" && !slices.Contains(o.known, *o.value) {
			err = errors.New(i18n.Tf("%s: there is no %s %q, only %s", path, o.key, *o.value, strings.Join(o.known, ", ")))
			*o.value = ""
		}
	}
	for _, o := range []struct {
		key   string
		value *string
		parts []string
	}{{"date_format", &c.DateFormat, i18n.DateParts}, {"time_format", &c.TimeFormat, i18n.TimeParts}} {
		if *o.value == "" {
			continue
		}
		if wrong := i18n.CheckFormat(*o.value, o.parts); wrong != nil {
			err = errors.New(i18n.Tf("%s: %s: %v", path, o.key, wrong))
			*o.value = ""
		}
	}
	for _, o := range []struct {
		key  string
		tags *[]string
	}{{"suggested_tags", &c.SuggestedTags}, {"production_tags", &c.ProductionTags}} {
		*o.tags = slices.DeleteFunc(*o.tags, func(t string) bool {
			if tags.Valid(t) {
				return false
			}
			err = errors.New(i18n.Tf("%s: %q in %s is not a tag", path, t, o.key))
			return true
		})
	}
	if c.UnusedAfterDays < 0 {
		err = errors.New(i18n.Tf("%s: %s must be a number of days", path, "unused_after_days"))
		c.UnusedAfterDays = 0
	}
	if c.SnippetSeconds < 0 || c.SnippetSeconds > maxSnippetSeconds {
		err = errors.New(i18n.Tf("%s: %s must be a number of seconds, one day at most", path, "snippet_timeout"))
		c.SnippetSeconds = 0
	}
	if days := c.KeepResults(); days < 0 || days > maxResultsDays {
		err = errors.New(i18n.Tf("%s: %s must be a number of days, one year at most", path, "keep_results"))
		c.KeepResultsDays = nil
	}
	good, wrong := checkCommands(c.Commands)
	if c.Commands = good; wrong != nil {
		err = errors.New(i18n.Tf("%s: %v", path, wrong))
	}
	names := map[string]bool{}
	c.Lists = slices.DeleteFunc(c.Lists, func(t List) bool {
		key, wrong := strings.ToLower(t.Name), t.Source("").Check()
		if wrong == nil && names[key] {
			wrong = errors.New(i18n.Tf("There are two lists with the name %s", t.Name))
		}
		names[key] = true
		if wrong != nil {
			err = errors.New(i18n.Tf("%s: %v", path, wrong))
		}
		return wrong != nil
	})
	for _, t := range c.Lists {
		maps.DeleteFunc(t.TunnelPorts, func(tunnel string, port int) bool {
			if port > 0 && port < 65536 {
				return false
			}
			err = errors.New(i18n.Tf("%s: the port %d of the tunnel %s is not valid", path, port, tunnel))
			return true
		})
	}
	return c, err
}

// The settings that ssc can change, with the comment for a new line.
var comments = map[string]string{
	"language":           "# Language of the interface, such as \"en\" or \"de\". Empty follows the system.\n",
	"theme":              "# How the interface is drawn: \"" + strings.Join(theme.Styles(), "\", \"") + "\".\n",
	"color_theme":        "# Colours of the interface, such as \"" + theme.SchemeIDs()[0] + "\".\n",
	"ansible_inventory":  "# Ansible inventory for the import, a file or a folder.\n",
	"check_reachability": "# Check by itself whether hosts answer, if that needs no login.\n",
	"check_updates":      "# Ask GitHub once a day whether there is a new version of ssc.\n",
	"unused_after_days":  "# Suggest to clean up hosts after so many days without an answer or a connection.\n",
	"snippet_timeout":    "# How many seconds a snippet may take on a host.\n",
	"keep_results":       "# How many days the results of snippets are saved, 0 for not at all.\n",
	"sessions_in":        "# Where several sessions open side by side: \"" + strings.Join(panes.IDs(), "\", \"") + "\". Empty decides by itself.\n",
	"sessions_layout":    "# How they are arranged: \"" + strings.Join(panes.Layouts(), "\", \"") + "\".\n",
	"kitten_ssh":         "# Open sessions with \"kitten ssh\" in kitty, which brings its terminfo and shell integration along.\n",
	"nerd_font":          "# Icons and arrows, for a terminal with a font from nerdfonts.com.\n",
}

// Set changes a setting in the file, to a string, a bool or a number. It leaves everything
// else in the file as it is, including comments.
func Set(path, key string, value any) error {
	data, err := xdg.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := string(data)
	encoded, err := yaml.Marshal(value)
	if err != nil {
		return err
	}
	literal := strings.TrimSuffix(string(encoded), "\n")
	// Only a one-line value, so that a comment behind it survives.
	line := regexp.MustCompile(`(?m)^(` + regexp.QuoteMeta(key) + `[ \t]*:)[ \t]*("(?:[^"\\\n]|\\.)*"|'(?:[^'\n]|'')*'|[^\s"'#|>\[{&*!][^\r\n]*?)?([ \t]+#[^\r\n]*)?[ \t]*(\r?)$`)
	if at := line.FindStringSubmatchIndex(text); at != nil {
		text = text[:at[3]] + " " + literal + line.ReplaceAllString(text[at[0]:at[1]], "$3$4") + text[at[1]:]
	} else {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += comments[key] + key + ": " + literal + "\n"
	}
	return write(path, text, key, func(Config) bool {
		var all map[string]any
		return yaml.Unmarshal([]byte(text), &all) == nil && all[key] == value
	})
}

// write replaces the file if it then says what it should. It never writes one
// that ssc could not read again.
func write(path, text, key string, ok func(Config) bool) error {
	var all Config
	if err := yaml.Unmarshal([]byte(text), &all); err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	if !ok(all) {
		return errors.New(i18n.Tf("%s: please change %s there by hand", path, key))
	}
	return xdg.WriteFile(path, []byte(text))
}
