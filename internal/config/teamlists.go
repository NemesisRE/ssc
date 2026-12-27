package config

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const teamKey = "team_lists"

// AddTeamList writes a further list to the file, behind the others. The rest of
// the file stays as it is.
func AddTeamList(path string, t TeamList) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	encoded, err := yaml.Marshal([]TeamList{t})
	if err != nil {
		return err
	}
	item := strings.SplitAfter(strings.TrimSuffix(string(encoded), "\n"), "\n")
	item[len(item)-1] += "\n"

	text := string(data)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	lines := strings.SplitAfter(text, "\n")
	at, indent, head := len(lines), "  ", "# Lists of hosts that teams share. The first one wins.\n"+teamKey+":\n"
	if key, list := findTeamLists(data); key != nil {
		head = ""
		if at = key.Line; list.Kind == yaml.SequenceNode && len(list.Content) > 0 {
			at, indent = lastLine(list), strings.Repeat(" ", list.Column-1)
		}
	}
	for i := range item {
		item[i] = indent + item[i]
	}
	text = strings.Join(slices.Insert(lines, at, head+strings.Join(item, "")), "")
	return write(path, text, teamKey, func(all Config) bool {
		return len(all.TeamLists) > 0 && all.TeamLists[len(all.TeamLists)-1] == t
	})
}

// RemoveTeamList deletes a list and leaves the rest of the file as it is.
func RemoveTeamList(path, name string) error {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(data), "\n")
	if key, list := findTeamLists(data); key != nil {
		for _, item := range list.Content {
			var t TeamList
			if item.Decode(&t) != nil || t.Name != name {
				continue
			}
			from, to := item.Line, lastLine(item)
			if len(list.Content) == 1 {
				from = key.Line
			}
			lines = slices.Delete(lines, from-1, to)
			break
		}
	}
	return write(path, strings.Join(lines, ""), teamKey, func(all Config) bool {
		return !slices.ContainsFunc(all.TeamLists, func(t TeamList) bool { return t.Name == name })
	})
}

// findTeamLists returns the key and its value, or nil.
func findTeamLists(data []byte) (key, list *yaml.Node) {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil
	}
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i].Value == teamKey {
			return pairs[i], pairs[i+1]
		}
	}
	return nil, nil
}

func lastLine(n *yaml.Node) int {
	last := n.Line
	for _, c := range n.Content {
		last = max(last, lastLine(c))
	}
	return last
}
