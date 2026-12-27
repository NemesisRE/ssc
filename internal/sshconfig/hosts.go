package sshconfig

import (
	"cmp"
	"slices"
	"strings"
)

// Host is a machine that is named in the configuration.
type Host struct {
	Name    string   // the name ssc shows and passes to ssh
	Aliases []string // further names of the same machine
	File    string
	Line    int
}

// Names returns Name followed by all aliases.
func (h Host) Names() []string { return append([]string{h.Name}, h.Aliases...) }

// Hosts returns every concrete host. A host that appears in several blocks is
// listed once, at the place where it appears first.
func (c *Config) Hosts() []Host {
	var out []Host
	index := map[string]int{} // lower-case name -> position in out
	for _, b := range c.Blocks {
		if b.Match {
			continue
		}
		for _, names := range groupNames(b) {
			at := -1
			for _, n := range names {
				if i, ok := index[strings.ToLower(n)]; ok {
					at = i
					break
				}
			}
			if at < 0 {
				out = append(out, Host{File: b.File, Line: b.Line})
				at = len(out) - 1
			}
			for _, n := range names {
				key := strings.ToLower(n)
				if _, ok := index[key]; !ok {
					index[key] = at
					out[at].Aliases = append(out[at].Aliases, n)
				}
			}
		}
	}
	for i := range out {
		names := out[i].Aliases
		slices.SortStableFunc(names, compareNames)
		out[i].Name, out[i].Aliases = names[0], names[1:]
	}
	slices.SortStableFunc(out, func(a, b Host) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// Patterns returns the blocks that name no concrete host at all.
func (c *Config) Patterns() []Block {
	var out []Block
	for _, b := range c.Blocks {
		if (b.Match || len(concreteNames(b)) == 0) && !b.OfTeamHost() {
			out = append(out, b)
		}
	}
	return out
}

// groupNames splits a block's concrete names into machines. With a fixed
// HostName all names are the same machine. Without one, ssh connects to each
// name as written, so only a short name and its FQDN belong together.
func groupNames(b Block) [][]string {
	names := concreteNames(b)
	if len(names) == 0 {
		return nil
	}
	if hn, ok := b.Option("HostName"); ok && !strings.Contains(hn, "%h") {
		return [][]string{names}
	}
	var groups [][]string
	for _, n := range names {
		found := false
		for i, g := range groups {
			if sameMachine(g[0], n) {
				groups[i] = append(g, n)
				found = true
				break
			}
		}
		if !found {
			groups = append(groups, []string{n})
		}
	}
	return groups
}

func sameMachine(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || strings.HasPrefix(a, b+".") || strings.HasPrefix(b, a+".")
}

func concreteNames(b Block) []string {
	var out []string
	for _, p := range b.Patterns {
		if IsName(p) {
			out = append(out, p)
		}
	}
	return out
}

// IsName reports whether a word of a Host line names one host.
func IsName(p string) bool {
	return p != "" && !strings.HasPrefix(p, "!") && !strings.HasPrefix(p, "-") &&
		!strings.ContainsAny(p, "*?") && !hasBracketSet(p)
}

// Machines tells how many different hosts a block names.
func (b Block) Machines() int { return len(groupNames(b)) }

// compareNames puts short names before FQDNs and shorter before longer ones.
func compareNames(a, b string) int {
	return cmp.Or(
		cmp.Compare(strings.Count(a, "."), strings.Count(b, ".")),
		cmp.Compare(len(a), len(b)),
	)
}
