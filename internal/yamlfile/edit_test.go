package yamlfile

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

type item struct {
	Name string   `yaml:"name"`
	Tags []string `yaml:"tags,omitempty,flow"`
}

// An entry is replaced line by line, so a long one must stay in its line.
func TestLongLines(t *testing.T) {
	long := item{Name: strings.TrimSpace(strings.Repeat("long word ", 30)), Tags: slices.Repeat([]string{"SERVICE:some-long-name"}, 20)}
	text := "version: 1\nhosts:\n  - name: a # first\n  - name: b\n"
	added, err := AddItem([]byte(text), "hosts", "", long)
	if err != nil || strings.Count(string(added), "\n") != 6 {
		t.Fatalf("%v:\n%s", err, added)
	}
	named := func(n *yaml.Node) bool { _, name := Field(n, "name"); return name.Value == long.Name }
	changed, err := ChangeItem(added, "hosts", named, func(n *yaml.Node) error { return SetField(n, "tags", append(long.Tags, "new")) })
	if err != nil || strings.Count(string(changed), "\n") != 6 || !strings.HasPrefix(string(changed), text) {
		t.Fatalf("%v:\n%s", err, changed)
	}
	if left, err := ChangeItem(changed, "hosts", named, nil); err != nil || string(left) != text {
		t.Errorf("%v:\n%s", err, left)
	}
}

func TestProblems(t *testing.T) {
	for text, want := range map[string]string{
		"name: [a]\n":           "line 1: a list or a group does not fit here, or one is missing",
		"tags: abc\n":           `line 1: "abc" does not fit here`,
		"tags: |\n  a\n  b\n":   `line 1: "a\nb\n" does not fit here`,
		"nam: a\n":              `line 1: unknown name "nam"`,
		"name: a\nname: b\n":    `line 2: "name" is there twice, first in line 1`,
		"name: a\n---\nname: b": "There is more than one document in the file.",
		"name: *a\n":            "line 1: not valid YAML (unknown anchor 'a' referenced)",
	} {
		if _, err := Decode([]byte(text), &item{}); err == nil || err.Error() != want {
			t.Errorf("%q: %v", text, err)
		}
	}
}
