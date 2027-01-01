package sshconfig

import (
	"slices"
	"strconv"
	"strings"
)

// Matches reports whether a Host block applies to a name as typed. Of the Match
// blocks it knows only `Match all`; final says whether `Match final all` counts as
// well.
func (b Block) Matches(name string, final bool) bool {
	if b.Match {
		words := strings.ToLower(strings.Join(b.Patterns, " "))
		return words == "all" || (final && words == "final all")
	}
	found := false
	for _, p := range b.Patterns {
		rest, not := strings.CutPrefix(p, "!")
		if !matchPattern(rest, name) {
			continue
		}
		if not {
			return false
		}
		found = true
	}
	return found
}

// matchPattern knows * and ?, like ssh. It cares about upper and lower case.
func matchPattern(pattern, s string) bool {
	star, next := -1, 0
	i := 0
	for p := 0; i < len(s); {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, next = p, i
			p++
		case p < len(pattern) && (pattern[p] == '?' || pattern[p] == s[i]):
			p++
			i++
		case star >= 0: // let the last * take one more
			next++
			p, i = star+1, next
		default:
			return false
		}
		if i == len(s) {
			return strings.Trim(pattern[p:], "*") == ""
		}
	}
	return strings.Trim(pattern, "*") == ""
}

// Known reports whether ssc can tell to which hosts a block applies. Only ssh knows
// it for a Match block with other conditions than those that ssc writes itself.
func (b Block) Known() bool {
	if !b.Match || b.Matches("", true) {
		return true
	}
	_, ok := b.conditions()
	return ok
}

// condition is a word of a Match block with its patterns.
type condition struct {
	original bool // the name as typed, not the HostName
	patterns Block
}

// conditions reads "final host a,b" and "final originalhost a,b". Without final, the
// HostName that ssh compares may not be complete yet.
func (b Block) conditions() (out []condition, ok bool) {
	if !b.Match || len(b.Patterns) < 3 || len(b.Patterns)%2 == 0 || !strings.EqualFold(b.Patterns[0], "final") {
		return nil, false
	}
	for words := range slices.Chunk(b.Patterns[1:], 2) {
		original := strings.EqualFold(words[0], "originalhost")
		if !original && !strings.EqualFold(words[0], "host") {
			return nil, false
		}
		out = append(out, condition{original, Block{Patterns: strings.Split(words[1], ",")}})
	}
	return out, true
}

// pass is one reading of the config by ssh.
type pass struct {
	name     string
	original string // as typed
	final    bool
}

// in reports whether a block applies in one reading of the config.
func (p pass) in(b Block) bool {
	conditions, ok := b.conditions()
	if !ok {
		return b.Matches(p.name, p.final)
	}
	return p.final && !slices.ContainsFunc(conditions, func(c condition) bool {
		name := p.name
		if c.original {
			name = p.original
		}
		return !c.patterns.Matches(name, false)
	})
}

// passes returns the names that ssh compares with the patterns: the one that was
// typed, and with a `Match final` somewhere also the HostName.
func (c *Config) passes(name string, s Settings) []pass {
	out := []pass{{name, name, false}}
	for _, b := range c.Blocks {
		if b.Match && slices.ContainsFunc(b.Patterns, func(p string) bool { return strings.EqualFold(p, "final") }) {
			return append(out, pass{s.HostName, name, true})
		}
	}
	return out
}

// Applies reports whether a block applies to a host under any of its names.
func (c *Config) Applies(b Block, h Host, s Settings) bool {
	for _, name := range h.Names() {
		for _, p := range c.passes(name, s) {
			if p.in(b) {
				return true
			}
		}
	}
	return false
}

// Origin is the block that sets an option of a host.
type Origin struct {
	Key, Value string
	Block      Block
}

// Origins tells which blocks set the options of a host. An option is missing if
// ssc is not sure, for example because a Match block or the system-wide config
// sets it: only a value that ssh confirms counts.
func (c *Config) Origins(h Host, s Settings) []Origin {
	yes := map[bool]string{true: "yes", false: "no"}
	effective := []struct{ key, value string }{
		{"User", s.User},
		{"Port", s.Port},
		{"ProxyJump", s.ProxyJump},
		{"ForwardAgent", yes[s.ForwardAgent]},
		{"Compression", s.Options["compression"]},
		{"IdentitiesOnly", s.Options["identitiesonly"]},
		{"ServerAliveInterval", s.Options["serveraliveinterval"]},
	}
	var out []Origin
	for _, e := range effective {
		if o, ok := c.origin(e.key, h.Name, s); ok && !o.Block.OfListHost() && sameValue(o.Value, e.value) {
			out = append(out, o)
		}
	}
	return out
}

func (c *Config) origin(key, name string, s Settings) (Origin, bool) {
	for _, p := range c.passes(name, s) {
		for _, b := range c.Blocks {
			if value, ok := b.Option(key); ok && p.in(b) {
				return Origin{Key: key, Value: value, Block: b}, true
			}
		}
	}
	return Origin{}, false
}

func sameValue(a, b string) bool {
	if x, err := strconv.Atoi(a); err == nil {
		y, err := strconv.Atoi(b)
		return err == nil && x == y
	}
	return strings.EqualFold(a, b)
}
