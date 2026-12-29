package sshconfig

import (
	"cmp"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/NemesisRE/ssc/internal/natural"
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
	hosts, _ := c.findHosts()
	return hosts
}

// findHosts also reports names that lead to another machine than their entry
// says, because an earlier entry has them as well.
func (c *Config) findHosts() ([]Host, []Problem) {
	var out []Host
	var twice []Problem
	var address []string      // the fixed HostName of each host in out
	index := map[string]int{} // lower-case name -> position in out
	for _, b := range c.Blocks {
		if b.Match {
			continue
		}
		fixed, _ := b.Option("HostName")
		if strings.Contains(fixed, "%h") {
			fixed = ""
		}
		for _, names := range groupNames(b) {
			at := -1
			names = slices.DeleteFunc(names, func(n string) bool {
				i, ok := index[strings.ToLower(n)]
				if ok && fixed != "" && address[i] != "" && !strings.EqualFold(fixed, address[i]) {
					twice = append(twice, Problem{
						Kind: NameTwice, Severity: Warning, File: b.File, Line: b.Line,
						Subject: n, Detail: out[i].File + ":" + strconv.Itoa(out[i].Line),
					})
					return true
				}
				if ok && at < 0 {
					at = i
				}
				return false
			})
			if len(names) == 0 {
				continue
			}
			if at < 0 {
				out, address = append(out, Host{File: b.File, Line: b.Line}), append(address, "")
				at = len(out) - 1
			}
			address[at] = cmp.Or(address[at], fixed)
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
		SortNames(names)
		out[i].Name, out[i].Aliases = names[0], names[1:]
	}
	slices.SortStableFunc(out, func(a, b Host) int {
		return natural.Compare(a.Name, b.Name)
	})
	return out, twice
}

// Patterns returns the blocks that name no concrete host at all.
func (c *Config) Patterns() []Block {
	var out []Block
	for _, b := range c.Blocks {
		if (b.Match || len(concreteNames(b)) == 0) && !b.OfListHost() {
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

// SortNames puts the name to show first. That is the first one without a dot, in
// the order of the config, then full names, the short ones first, and at last IP
// addresses.
func SortNames(names []string) {
	rank := func(n string) int {
		if _, err := netip.ParseAddr(n); err == nil {
			return math.MaxInt
		}
		return strings.Count(n, ".")
	}
	slices.SortStableFunc(names, func(a, b string) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 || rank(a) == 0 {
			return c
		}
		return cmp.Compare(len(a), len(b))
	})
}
