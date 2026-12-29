package yamlfile

import (
	"errors"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// The functions below change one entry of a list in a file and leave all other
// lines as they are, with their comments. They know the usual form of a list,
// with a dash for each entry. The caller checks that the result says what it
// should.

// AddItem puts entries behind the others of the list key. comment goes above a
// new list.
func AddItem(data []byte, key, comment string, items ...any) ([]byte, error) {
	nodes := make([]*yaml.Node, len(items))
	for i, item := range items {
		nodes[i] = &yaml.Node{}
		if err := nodes[i].Encode(item); err != nil {
			return nil, err
		}
	}
	text := string(data)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	lines := strings.SplitAfter(text, "\n")
	at, indent, head := len(lines), 2, comment+key+":\n"
	if name, list := find(data, key); name != nil {
		head = ""
		if at = name.Line; list.Kind == yaml.SequenceNode && len(list.Content) > 0 {
			if list.Style&yaml.FlowStyle != 0 {
				return nil, byHand(key)
			}
			at, indent = lastLine(lines, list, list), list.Column-1
		}
	}
	added, err := itemText(indent, nodes...)
	if err != nil {
		return nil, err
	}
	return []byte(strings.Join(slices.Insert(lines, at, head+added), "")), nil
}

// ChangeItem changes the first entry of the list key that match finds. Without
// change, it deletes the entry, and the list with its last one.
func ChangeItem(data []byte, key string, match func(*yaml.Node) bool, change func(*yaml.Node) error) ([]byte, error) {
	name, list := find(data, key)
	if name == nil {
		return nil, byHand(key)
	}
	at := slices.IndexFunc(list.Content, match)
	if at < 0 || list.Style&yaml.FlowStyle != 0 {
		return nil, byHand(key)
	}
	item, text := list.Content[at], ""
	lines := strings.SplitAfter(string(data), "\n")
	from, to := item.Line, lastLine(lines, list, item)
	if change == nil {
		if len(list.Content) == 1 {
			from = name.Line
		}
	} else {
		if err := change(item); err != nil {
			return nil, err
		}
		// These are in lines that stay.
		item.HeadComment, item.FootComment = "", ""
		if n := len(item.Content); n > 1 {
			item.Content[0].HeadComment, item.Content[n-2].FootComment, item.Content[n-1].FootComment = "", "", ""
		}
		var err error
		if text, err = itemText(list.Column-1, item); err != nil {
			return nil, err
		}
	}
	return []byte(strings.Join(slices.Replace(lines, from-1, to, text), "")), nil
}

func byHand(key string) error {
	return errors.New(i18n.Tf("Please change %s in the file by hand.", key))
}

func itemText(indent int, items ...*yaml.Node) (string, error) {
	text, err := Encode(&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items})
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for l := range strings.Lines(string(text)) {
		out.WriteString(strings.Repeat(" ", indent) + l)
	}
	return out.String(), nil
}

// find returns the key and its value in the file, or nil.
func find(data []byte, key string) (name, value *yaml.Node) {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil
	}
	return Field(doc.Content[0], key)
}

// Field returns the key and the value of a field of a mapping, or nil.
func Field(mapping *yaml.Node, key string) (name, value *yaml.Node) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i], mapping.Content[i+1]
		}
	}
	return nil, nil
}

// SetField sets a field of a mapping, or deletes it if value is nil. A comment
// behind the old value stays.
func SetField(mapping *yaml.Node, key string, value any) error {
	name, old := Field(mapping, key)
	if value == nil {
		if name != nil {
			at := slices.Index(mapping.Content, name)
			mapping.Content = slices.Delete(mapping.Content, at, at+2)
		}
		return nil
	}
	var node yaml.Node
	if err := node.Encode(value); err != nil {
		return err
	}
	if node.Kind != yaml.ScalarNode {
		node.Style = yaml.FlowStyle
	}
	if name == nil {
		mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &node)
		return nil
	}
	node.LineComment, node.FootComment = old.LineComment, old.FootComment
	*old = node
	return nil
}

// lastLine returns the last line of an entry of list, or of the whole list.
func lastLine(lines []string, list, n *yaml.Node) int {
	last := n
	for len(last.Content) > 0 {
		last = last.Content[len(last.Content)-1]
	}
	// A text can go on in the next lines, which all stand to the right of the dash.
	block := last.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
	end := last.Line
	for i := last.Line; i < len(lines); i++ {
		text := strings.TrimSpace(lines[i])
		switch {
		case text == "" && block: // belongs to it only if more follows
			continue
		case text == "", strings.HasPrefix(text, "#") && !block, len(lines[i])-len(strings.TrimLeft(lines[i], " ")) < list.Column:
			return end
		}
		end = i + 1
	}
	return end
}
