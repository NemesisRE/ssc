package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/natural"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// suggest lets a text field offer values. Any other text is still possible.
func suggest(in *input, values []string) {
	in.one, in.suggest = true, func() []string { return values }
}

// distinct sorts names and leaves out empty and repeated ones.
func distinct(names []string) []string {
	var out []string
	for _, n := range names {
		if n != "" && !containsFold(out, n) {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, natural.Compare)
	return out
}

// withDirect adds the way without a jump host, if there is any to choose from.
func withDirect(jumps []string) []string {
	if len(jumps) == 0 {
		return nil
	}
	return append(jumps, i18n.T("direct"))
}

// suggestJumps returns the jump hosts of the config except the host with these names.
func (m *model) suggestJumps(except ...string) []string {
	var out []string
	for _, b := range m.survey.Bastions {
		if !slices.ContainsFunc(except, b.Is) {
			out = append(out, b.Name)
		}
	}
	return withDirect(distinct(out))
}

// suggestListJumps returns what jumpFor finds too.
func (m *model) suggestListJumps(l hostlist.List) []string {
	var out []string
	for _, j := range slices.Concat(l.JumpHosts, m.lists.combined.JumpHosts) {
		out = append(out, j.Name)
	}
	for _, b := range m.survey.Bastions {
		out = append(out, b.Name)
	}
	return withDirect(distinct(out))
}

func (m *model) suggestNetworks(l hostlist.List) []string {
	var out []string
	for _, v := range l.Networks {
		out = append(out, v.Name)
	}
	for _, v := range m.networkRows() {
		out = append(out, v.Name)
	}
	return distinct(out)
}

// suggestHosts returns the hosts of the config that are no tunnels.
func (m *model) suggestHosts() []string {
	var out []string
	for i, h := range m.survey.Hosts {
		if len(m.survey.Settings[i].Forwards) == 0 {
			out = append(out, h.Name)
		}
	}
	return distinct(out)
}

// suggestListHosts returns the hosts of a list. With own, those of the config can come along.
func (m *model) suggestListHosts(l hostlist.List, own bool) []string {
	var out []string
	for _, h := range l.Hosts {
		out = append(out, h.Name)
	}
	for _, j := range l.JumpHosts {
		out = append(out, j.Name)
	}
	if own {
		out = append(out, m.suggestHosts()...)
	}
	return distinct(out)
}

// suggestKeys returns the keys in ~/.ssh that have a public key next to them.
func suggestKeys() []string {
	home, err := sshconfig.HomeDir()
	if err != nil {
		return nil
	}
	return keysIn(filepath.Join(home, ".ssh"))
}

func keysIn(dir string) []string {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil // then there is nothing to suggest
	}
	var out []string
	for _, f := range files {
		name, public := strings.CutSuffix(f.Name(), ".pub")
		private := slices.ContainsFunc(files, func(o os.DirEntry) bool { return o.Name() == name && !o.IsDir() })
		if public && private && !strings.ContainsAny(name, " \t\"'#%$") {
			out = append(out, "~/.ssh/"+name)
		}
	}
	return distinct(out)
}
