package config

import (
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// RenameSuggestedTag puts now in the place of a suggested tag, if the file has that one.
func RenameSuggestedTag(path, old, now string) error {
	return changeTags(path, "suggested_tags", "", func(list []string) []string {
		at := tagAt(list, old)
		switch {
		case at < 0:
		case tagAt(list, now) >= 0 && tagAt(list, now) != at:
			list = slices.Delete(list, at, at+1)
		default:
			list[at] = now
		}
		return list
	}, func(c Config) []string { return c.SuggestedTags })
}

// AddProductionTag makes a tag one of those for production systems. The others stay.
func AddProductionTag(path, tag string) error {
	return changeTags(path, "production_tags", "# Hosts with one of these tags need an extra yes among several.\n", func(list []string) []string {
		if tagAt(list, tag) < 0 {
			list = append(list, tag)
		}
		return list
	}, Config.Production)
}

func tagAt(list []string, tag string) int {
	return slices.IndexFunc(list, func(t string) bool { return strings.EqualFold(t, tag) })
}

// changeTags writes a list of tags anew and leaves the rest of the file as it is, with the
// style of the list: in one line, or one line for each.
func changeTags(path, key, comment string, change func([]string) []string, of func(Config) []string) error {
	data, err := xdg.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var now Config
	if err := yaml.Unmarshal(data, &now); err != nil {
		return errors.New(i18n.Tf("%s: %v", path, err))
	}
	before := of(now)
	after := change(slices.Clone(before))
	if slices.Equal(before, after) {
		return nil
	}
	text := string(data)
	oneLine := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `[ \t]*:[ \t]*(\[[^\]\r\n]*\])[ \t]*(?:#.*)?\r?$`)
	switch at := oneLine.FindStringSubmatchIndex(text); {
	case at != nil:
		literal, err := flow(after)
		if err != nil {
			return err
		}
		text = text[:at[2]] + literal + text[at[3]:]
	case !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `[ \t]*:`).MatchString(text):
		literal, err := flow(after)
		if err != nil {
			return err
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += comment + key + ": " + literal + "\n"
	default:
		if data, err = changeLines(data, key, before, after); err != nil {
			return errors.New(i18n.Tf("%s: %v", path, err))
		}
		text = string(data)
	}
	return write(path, text, key, func(c Config) bool { return slices.Equal(of(c), after) })
}

// changeLines does it for a list with one line for each tag: one is new, gone or different.
func changeLines(data []byte, key string, before, after []string) ([]byte, error) {
	if len(after) > len(before) {
		return yamlfile.AddItem(data, key, "", after[len(after)-1])
	}
	at := 0
	for at < len(after) && after[at] == before[at] {
		at++
	}
	this := func(item *yaml.Node) bool { return item.Value == before[at] }
	if len(after) < len(before) {
		return yamlfile.ChangeItem(data, key, this, nil)
	}
	return yamlfile.ChangeItem(data, key, this, func(item *yaml.Node) error {
		item.Value = after[at]
		return nil
	})
}

func flow(list []string) (string, error) {
	var node yaml.Node
	if err := node.Encode(list); err != nil {
		return "", err
	}
	node.Style = yaml.FlowStyle
	for _, item := range node.Content {
		item.Style = yaml.DoubleQuotedStyle
	}
	text, err := yamlfile.Encode(&node)
	return strings.TrimSuffix(string(text), "\n"), err
}
