package inventory

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

const (
	maxInventory = 32 << 20
	maxRange     = 10000 // hosts from one line such as web[1:50]
)

// vars are the variables of a host that ssc understands.
type vars map[string]string

// Ansible reads an inventory: INI, YAML, the output of "ansible-inventory --list",
// or a folder with such files. ansible_user is ignored on purpose, because that is
// the user of Ansible and not the one of the person at the keyboard.
func Ansible(path string) (List, error) {
	path = Expand(path)
	info, err := os.Stat(path)
	if err != nil {
		return List{}, err
	}
	files := []string{path}
	if info.IsDir() {
		if files, err = inventoryFiles(path); err != nil {
			return List{}, err
		}
	}
	found := newCollector()
	for _, f := range files {
		if err := found.read(f); err != nil {
			return List{}, errors.New(i18n.Tf("%s: %v", f, err))
		}
	}
	if len(found.names) == 0 && found.skipped == 0 {
		return List{}, errors.New(i18n.Tf("%s contains no hosts", path))
	}
	return found.list(filepath.Base(path)), nil
}

// Expand replaces a leading ~.
func Expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == filepath.Separator) {
		if home, err := sshconfig.HomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

// inventoryFiles returns the files that Ansible would read in a folder.
func inventoryFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ignored := []string{".pyc", ".pyo", ".swp", ".bak", ".rpm", ".md", ".txt", ".rst", ".orig", ".cfg", ".retry"}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || slices.Contains(ignored, filepath.Ext(name)) {
			continue
		}
		out = append(out, filepath.Join(dir, name))
	}
	return out, nil
}

type collector struct {
	names   []string
	vars    map[string]vars
	skipped int
}

func newCollector() *collector { return &collector{vars: map[string]vars{}} }

func (c *collector) add(name string, v vars) {
	if name == "localhost" {
		return
	}
	if !usable(name) {
		c.skipped++
		return
	}
	old, ok := c.vars[name]
	if !ok {
		c.names = append(c.names, name)
		old = vars{}
		c.vars[name] = old
	}
	maps.Copy(old, v)
}

func (c *collector) read(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxInventory {
		return errors.New(i18n.T("this is not an inventory file"))
	}
	data, err := os.ReadFile(path) //nolint:gosec // chosen by the user
	if err != nil {
		return err
	}
	switch trimmed := bytes.TrimSpace(data); {
	case bytes.HasPrefix(trimmed, []byte("#!")):
		return errors.New(i18n.T("this is a script, and ssc runs none. Save the output of \"ansible-inventory --list\" to a file and use that."))
	case bytes.HasPrefix(trimmed, []byte("$ANSIBLE_VAULT")):
		return errors.New(i18n.T("this file is encrypted with Ansible Vault"))
	case bytes.HasPrefix(trimmed, []byte("{")), isYAML(path, trimmed):
		return c.yaml(data)
	}
	return c.ini(data)
}

// isYAML tells the formats apart like Ansible, by the name, or by the first line.
func isYAML(path string, data []byte) bool {
	switch filepath.Ext(path) {
	case ".yml", ".yaml", ".json":
		return true
	}
	for line := range bytes.Lines(data) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		return bytes.Equal(line, []byte("---")) || bytes.HasSuffix(line, []byte(":")) && line[0] != '['
	}
	return false
}

// yaml reads YAML and JSON. The nodes are read by hand, because an inventory can
// have tags such as !vault that only Ansible knows.
func (c *collector) yaml(data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return errors.New(i18n.T("this is not an inventory file"))
	}
	each(root, func(name string, group *yaml.Node) {
		if name != "_meta" {
			c.group(group, 0)
			return
		}
		// Only in the output of ansible-inventory.
		each(child(group, "hostvars"), func(host string, v *yaml.Node) { c.add(host, readVars(v)) })
	})
	return nil
}

func (c *collector) group(n *yaml.Node, depth int) {
	const deepest = 50 // an alias can make a group contain itself
	if depth > deepest {
		return
	}
	hosts := child(n, "hosts")
	if hosts != nil && hosts.Kind == yaml.SequenceNode {
		for _, h := range hosts.Content {
			c.add(h.Value, nil)
		}
	}
	each(hosts, func(pattern string, v *yaml.Node) {
		for _, name := range expandRange(pattern) {
			c.add(name, readVars(v))
		}
	})
	each(child(n, "children"), func(_ string, g *yaml.Node) { c.group(g, depth+1) })
}

func resolved(n *yaml.Node) *yaml.Node {
	if n != nil && n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

func each(n *yaml.Node, do func(string, *yaml.Node)) {
	if n = resolved(n); n == nil || n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		do(n.Content[i].Value, resolved(n.Content[i+1]))
	}
}

func child(n *yaml.Node, name string) (out *yaml.Node) {
	each(n, func(key string, v *yaml.Node) {
		if key == name {
			out = v
		}
	})
	return out
}

func readVars(n *yaml.Node) vars {
	out := vars{}
	each(n, func(key string, v *yaml.Node) {
		if v.Kind == yaml.ScalarNode && !strings.HasPrefix(v.Tag, "!vault") {
			out[key] = v.Value
		}
	})
	return out
}

var section = regexp.MustCompile(`^\[([^:\]]+)(?::(\w+))?\]`)

func (c *collector) ini(data []byte) error {
	skip := false // in a section with variables or groups
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if m := section.FindStringSubmatch(line); m != nil {
			skip = m[2] != "" && m[2] != "hosts"
			continue
		}
		if skip {
			continue
		}
		words := splitINI(line)
		v := vars{}
		for _, w := range words[1:] {
			if key, value, ok := strings.Cut(w, "="); ok {
				v[key] = value
			}
		}
		name := words[0]
		// web01:2222 is short for ansible_port, but not in an IPv6 address.
		if host, port, ok := strings.Cut(name, ":"); ok && !strings.Contains(port, ":") && !strings.Contains(host, "[") {
			if _, err := strconv.Atoi(port); err == nil {
				name = host
				if v["ansible_port"] == "" {
					v["ansible_port"] = port
				}
			}
		}
		for _, n := range expandRange(name) {
			c.add(n, v)
		}
	}
	return nil
}

// splitINI splits at spaces outside of quotes and stops at a comment.
func splitINI(line string) []string {
	var words []string
	var word strings.Builder
	quote, inWord := rune(0), false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		case r == '#' && !inWord:
			return words
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	if len(words) == 0 {
		return []string{""}
	}
	return words
}

var hostRange = regexp.MustCompile(`\[(\w+):(\w+)(?::(\d+))?\]`)

// expandRange resolves web[01:50] and db-[a:f], also with a step.
func expandRange(name string) []string {
	at := hostRange.FindStringSubmatchIndex(name)
	if at == nil {
		return []string{name}
	}
	part := func(i int) string {
		if at[2*i] < 0 {
			return ""
		}
		return name[at[2*i]:at[2*i+1]]
	}
	from, to := part(1), part(2)
	step, _ := strconv.ParseInt(part(3), 10, 16) // the largest one if it is too large, 0 without one
	step = max(1, step)
	var middle []string
	first, err1 := strconv.Atoi(from)
	last, err2 := strconv.Atoi(to)
	switch {
	case err1 == nil && err2 == nil && last-first < maxRange:
		for n := 0; n <= last-first; n += int(step) { // not up to last, n could overflow there
			s := strconv.Itoa(first + n)
			middle = append(middle, strings.Repeat("0", max(0, len(from)-len(s)))+s)
		}
	case len(from) == 1 && len(to) == 1:
		for r := rune(from[0]); r <= rune(to[0]); r += rune(step) {
			middle = append(middle, string(r))
		}
	}
	if len(middle) == 0 {
		return []string{name}
	}
	var out []string
	for _, rest := range expandRange(name[at[1]:]) {
		for _, m := range middle {
			if len(out) == maxRange {
				return out
			}
			out = append(out, name[:at[0]]+m+rest)
		}
	}
	slices.Sort(out)
	return out
}

func (c *collector) list(source string) List {
	out := List{Skipped: c.skipped}
	for _, name := range c.names {
		v := c.vars[name]
		if v["ansible_connection"] == "local" {
			continue
		}
		h := Host{Address: name, Sources: []string{source}}
		// The variable is a template or empty in some inventories.
		if target := v["ansible_host"]; usable(target) && !strings.EqualFold(target, name) && !h.Full() {
			h.Name, h.Address = name, target
		}
		if p, err := strconv.Atoi(v["ansible_port"]); err == nil && p > 0 && p < 65536 {
			h.Port = normal(strconv.Itoa(p))
		}
		out.Hosts = append(out.Hosts, h)
	}
	out.Hosts = Merge(out.Hosts)
	return out
}

// Places returns the usual inventories that exist here.
func Places() []string {
	var out []string
	for _, p := range []string{"~/.ansible/hosts", "/etc/ansible/hosts"} {
		if _, err := os.Stat(Expand(p)); !errors.Is(err, fs.ErrNotExist) {
			out = append(out, p)
		}
	}
	return out
}
