package hostlist

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// Snippet is a saved command that somebody can run on several hosts. A shared one is
// foreign code for the servers of everybody who uses the list. So ssc shows all of it
// before it can be used, asks before every start, and never starts one by itself.
type Snippet struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
	Command     string `yaml:"command"` // for the shell on the host, with several lines if needed
	// Interactive runs it in a shell that reads files such as .bashrc, like after a login.
	Interactive bool `yaml:"interactive,omitempty"`
}

const (
	maxSnippetName = 60
	// maxCommand fits into a command line on Windows, whatever has to be quoted.
	maxCommand = 8 << 10
)

// Hidden reports whether nobody can see a character, or whether it changes how others
// look. With one of these, a command could do something else than it seems to.
func Hidden(r rune) bool {
	switch r {
	case ' ':
		return false
	case utf8.RuneError, '\u2800': // the braille pattern without dots
		return true
	}
	return !unicode.IsPrint(r) || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// Visible shows characters that nobody could see by their number. Lines and tabs stay.
func Visible(text string) string {
	var out strings.Builder
	for _, r := range text {
		if r != '\n' && r != '\t' && Hidden(r) {
			fmt.Fprintf(&out, "<U+%04X>", r)
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

// Check reports values that a snippet cannot have.
func (s Snippet) Check() []error {
	c := checker{name: s.Name}
	c.want(s.Name != "" && s.Name == strings.TrimSpace(s.Name) && utf8.RuneCountInString(s.Name) <= maxSnippetName && !strings.ContainsFunc(s.Name, Hidden), "name", s.Name)
	c.want(!strings.ContainsFunc(s.Description, Hidden), "description", s.Description)
	wrong := func(text string) { c.wrong = append(c.wrong, invalid{"command", text}) }
	switch at := strings.IndexFunc(s.Command, func(r rune) bool { return r != '\n' && r != '\t' && Hidden(r) }); {
	case strings.TrimSpace(s.Command) == "":
		wrong(i18n.Tf("%s: the command is missing", s.Name))
	case len(s.Command) > maxCommand:
		wrong(i18n.Tf("%s: the command is longer than %d bytes", s.Name, maxCommand))
	case at >= 0:
		r, _ := utf8.DecodeRuneInString(s.Command[at:])
		wrong(i18n.Tf("%s: the command has the invisible character %s", s.Name, fmt.Sprintf("U+%04X", r)))
	}
	return c.wrong
}

// Lines of a command in Changes begin with one of these, so that they cannot be mistaken
// for anything else in there.
const (
	CodeMark = "  │ "
	OldMark  = "  - │ "
	NewMark  = "  + │ "
)

// Code splits a line of Changes into its mark and the command. The mark is empty if the
// line has none.
func Code(line string) (mark, command string) {
	for _, m := range []string{CodeMark, OldMark, NewMark} {
		if rest, ok := strings.CutPrefix(line, m); ok {
			return m, rest
		}
	}
	return "", line
}

func (s Snippet) lines(mark string) []string {
	var out []string
	for l := range strings.SplitSeq(strings.TrimRight(Visible(s.Command), "\n"), "\n") {
		out = append(out, mark+l)
	}
	return out
}

func (s Snippet) title(sign string) string {
	out := sign + " " + Visible(s.Name)
	if s.Interactive {
		out += " (" + i18n.T("interactive shell") + ")"
	}
	if s.Description != "" {
		out += ": " + Visible(s.Description)
	}
	return out
}

// diffSnippets has the whole command of everything that is new or different.
func diffSnippets(old, now []Snippet) []string {
	find := func(list []Snippet, name string) int {
		return slices.IndexFunc(list, func(s Snippet) bool { return s.Name == name })
	}
	var out []string
	for _, s := range now {
		at := find(old, s.Name)
		switch {
		case at < 0:
			out = append(append(out, s.title("+")), s.lines(NewMark)...)
		case old[at] == s:
		case old[at].Command == s.Command: // the command is worth reading again anyway
			out = append(append(out, s.title("~")), s.lines(CodeMark)...)
		default:
			out = append(append(append(out, s.title("~")), old[at].lines(OldMark)...), s.lines(NewMark)...)
		}
	}
	for _, s := range old {
		if find(now, s.Name) < 0 {
			out = append(out, s.title("-"))
		}
	}
	return out
}

// SnippetChange is a new, changed or deleted snippet in a list.
type SnippetChange struct {
	Old *Snippet // nil for a new one
	New *Snippet // nil to delete it
}

// Title describes the change.
func (c SnippetChange) Title() string {
	switch {
	case c.Old == nil:
		return "Add snippet " + c.New.Name
	case c.New == nil:
		return "Remove snippet " + c.Old.Name
	}
	return "Change snippet " + c.Old.Name
}

// Diff describes the change like List.Diff.
func (c SnippetChange) Diff() Changes {
	var before, after List
	if c.Old != nil {
		before.Snippets = []Snippet{*c.Old}
	}
	if c.New != nil {
		after.Snippets = []Snippet{*c.New}
	}
	return after.Diff(before)
}

// Apply works like that of Change.
func (c SnippetChange) Apply(data []byte) ([]byte, error) {
	before, err := Parse(data)
	if err != nil {
		return nil, err
	}
	want, at := before.clone(), -1
	if c.Old != nil {
		if at = slices.Index(before.Snippets, *c.Old); at < 0 {
			return nil, errors.New(i18n.Tf("Somebody else has changed %s in the meantime.", c.Old.Name))
		}
	}
	switch {
	case c.Old == nil:
		data, err = yamlfile.AddItem(data, keySnippets, "", *c.New)
		want.Snippets = append(want.Snippets, *c.New)
	case c.New == nil:
		data, err = yamlfile.ChangeItem(data, keySnippets, named(c.Old.Name), nil)
		want.Snippets = slices.Delete(want.Snippets, at, at+1)
	default:
		data, err = yamlfile.ChangeItem(data, keySnippets, named(c.Old.Name), func(item *yaml.Node) error { return c.New.set(item, *c.Old) })
		want.Snippets[at] = *c.New
	}
	if err != nil {
		return nil, err
	}
	return data, says(data, want, cmp.Or(c.Old, c.New).Name)
}

func (s Snippet) set(item *yaml.Node, old Snippet) error {
	return setFields(item, []field{
		{"name", old.Name, s.Name, false},
		{"description", old.Description, s.Description, s.Description == ""},
		{"command", old.Command, s.Command, false},
		{"interactive", old.Interactive, s.Interactive, !s.Interactive},
	})
}
