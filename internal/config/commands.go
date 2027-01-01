package config

import (
	"errors"
	"io/fs"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// Command starts a program on this computer with the values of a host. Only the user's own
// settings can have some: one from a shared list would be code of somebody else.
type Command struct {
	Name     string `yaml:"name"`
	Run      string `yaml:"run"`                // words as for a shell, but no shell runs them
	Terminal bool   `yaml:"terminal,omitempty"` // it needs the terminal until it ends
}

const (
	commandsKey    = "commands"
	maxCommandName = 60
)

// Placeholders are the values of a host that a command can use, in double braces.
func Placeholders() []string { return []string{"name", "address", "user", "port", "jump"} }

var placeholder = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// words splits the command at its spaces. Quotes keep some together. A backslash is nothing
// special, because Windows has it in paths.
func (c Command) words() ([]string, error) {
	var (
		out   []string
		word  strings.Builder
		began bool
		quote rune
	)
	for _, r := range c.Run {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote, began = r, true
		case quote == 0 && unicode.IsSpace(r):
			if began {
				out = append(out, word.String())
			}
			word.Reset()
			began = false
		default:
			word.WriteRune(r)
			began = true
		}
	}
	if quote != 0 {
		return nil, errors.New(i18n.Tf("%s: a quote is missing at the end", c.Name))
	}
	if began {
		out = append(out, word.String())
	}
	if len(out) == 0 || out[0] == "" {
		return nil, errors.New(i18n.Tf("%s: the command is missing", c.Name))
	}
	return out, nil
}

// Check reports what is wrong with a command.
func (c Command) Check() error {
	if c.Name == "" || c.Name != strings.TrimSpace(c.Name) || utf8.RuneCountInString(c.Name) > maxCommandName || strings.ContainsFunc(c.Name, hostlist.Hidden) {
		return errors.New(i18n.Tf("%q is not a name for a command", c.Name))
	}
	if _, err := c.words(); err != nil {
		return err
	}
	for _, p := range placeholder.FindAllString(c.Run, -1) {
		if !slices.Contains(Placeholders(), strings.Trim(p, "{}")) {
			return errors.New(i18n.Tf("%s: there is no %s, only %s", c.Name, p, "{{"+strings.Join(Placeholders(), "}}, {{")+"}}"))
		}
	}
	return nil
}

// Fill returns the program and its arguments for a host. A value never becomes a further
// argument, and never an option: names can come from a shared list.
func (c Command) Fill(values map[string]string) ([]string, error) {
	return c.fill(values, runtime.GOOS)
}

func (c Command) fill(values map[string]string, system string) ([]string, error) {
	words, err := c.words()
	if err != nil {
		return nil, err
	}
	for i, w := range words {
		words[i] = xdg.Expand(placeholder.ReplaceAllStringFunc(w, func(p string) string {
			value := values[strings.Trim(p, "{}")]
			switch {
			case value == "":
				err = errors.New(i18n.Tf("This host has no value for %s.", p))
			case strings.HasPrefix(w, p) && strings.HasPrefix(value, "-"),
				strings.ContainsFunc(value, unicode.IsControl),
				// Many programs are batch files there, and cmd.exe reads their arguments again.
				system == "windows" && strings.ContainsAny(value, "\"%&|<>^!()"):
				err = errors.New(i18n.Tf("ssc does not hand %q to a program.", value))
			}
			return value
		}))
	}
	return words, err
}

// checkCommands leaves out what is wrong, and returns the last problem.
func checkCommands(list []Command) (good []Command, err error) {
	for _, c := range list {
		wrong := c.Check()
		if wrong == nil && slices.ContainsFunc(good, func(o Command) bool { return strings.EqualFold(o.Name, c.Name) }) {
			wrong = errors.New(i18n.Tf("There are two commands with the name %s", c.Name))
		}
		if wrong != nil {
			err = wrong
			continue
		}
		good = append(good, c)
	}
	return good, err
}

// ChangeCommand adds a command without old, and deletes one without now. The rest of the
// file stays as it is.
func ChangeCommand(path string, old, now *Command) error {
	data, err := xdg.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	this := func(item *yaml.Node) bool {
		var c Command
		return item.Decode(&c) == nil && c == *old
	}
	switch {
	case old == nil:
		data, err = yamlfile.AddItem(data, commandsKey, "# Programs on this computer that ssc starts with the values of a host.\n", *now)
	case now == nil:
		data, err = yamlfile.ChangeItem(data, commandsKey, this, nil)
	default:
		data, err = yamlfile.ChangeItem(data, commandsKey, this, func(item *yaml.Node) error {
			var terminal any // without a value, the line goes away
			if now.Terminal {
				terminal = true
			}
			return errors.Join(yamlfile.SetField(item, "name", now.Name), yamlfile.SetField(item, "run", now.Run), yamlfile.SetField(item, "terminal", terminal))
		})
	}
	if err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	return write(path, string(data), commandsKey, func(all Config) bool {
		_, wrong := checkCommands(all.Commands)
		return wrong == nil && (now == nil || slices.Contains(all.Commands, *now))
	})
}
