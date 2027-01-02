package sshconfig

import (
	"path/filepath"
	"slices"
	"strings"
)

// Severity tells how serious a problem is.
type Severity int

// Severities, from harmless to serious.
const (
	Warning Severity = iota
	Error
)

// Kind identifies a problem. Message returns its text.
type Kind string

// Problems that ssc looks for.
const (
	// BracketPattern is a Host pattern with a [..] set, which ssh does not know.
	BracketPattern Kind = "bracket-pattern"
	// IncludeInBlock is an Include that only applies to the enclosing block.
	IncludeInBlock Kind = "include-in-block"
	// IncludeLate is an Include behind general settings, which then win.
	IncludeLate Kind = "include-late"
	// IncludeTooDeep is an Include beyond OpenSSH's nesting limit.
	IncludeTooDeep Kind = "include-too-deep"
	// IncludeUnknown is an Include with variables that ssc or ssh cannot replace.
	IncludeUnknown Kind = "include-unknown"
	// Unreadable is an included file that cannot be read.
	Unreadable Kind = "unreadable"
	// BackupLoaded is a leftover backup file that an Include also loads.
	BackupLoaded Kind = "backup-loaded"
	// ResolveFailed is a host for which `ssh -G` reports an error.
	ResolveFailed Kind = "resolve-failed"
	// AliasDiffers is a host whose names lead to different settings.
	AliasDiffers Kind = "alias-differs"
	// NameTwice is a name in two entries with different addresses.
	NameTwice Kind = "name-twice"
	// ShortNamesDiffer means that short names miss settings of their full names.
	ShortNamesDiffer Kind = "short-names-differ"
	// JumpLoop is a jump host that ssh would reach through itself.
	JumpLoop Kind = "jump-loop"
	// SlowExec is a Match block whose command takes long, for every host.
	SlowExec Kind = "slow-exec"
)

// Problem is something in the configuration that does not work as it looks.
type Problem struct {
	Kind        Kind
	Severity    Severity
	File        string
	Line        int
	Subject     string
	Detail      string
	Suggestions []string // replacements, the directives for AliasDiffers, or the loops for ShortNamesDiffer
}

func checkBlocks(blocks []Block) []Problem {
	var out []Problem
	for _, b := range blocks {
		if b.Match {
			continue
		}
		for _, p := range b.Patterns {
			if !hasBracketSet(p) {
				continue
			}
			out = append(out, Problem{
				Kind: BracketPattern, Severity: Error, File: b.File, Line: b.Line,
				Subject: p, Suggestions: bracketSuggestions(p),
			})
		}
	}
	return out
}

func checkFiles(files []string) []Problem {
	var out []Problem
	for _, f := range files[1:] {
		base := strings.ToLower(filepath.Base(f))
		backup := strings.HasSuffix(base, "~")
		for _, ext := range []string{".bak", ".backup", ".old", ".orig", ".save", ".swp"} {
			backup = backup || strings.HasSuffix(base, ext)
		}
		if backup {
			out = append(out, Problem{Kind: BackupLoaded, Severity: Warning, File: f, Subject: filepath.Base(f)})
		}
	}
	return out
}

// hasBracketSet reports a shell-style [..] set. IPv6 literals contain a colon
// and are left alone.
func hasBracketSet(p string) bool {
	open := strings.IndexByte(p, '[')
	return open >= 0 && strings.IndexByte(p[open:], ']') > 1 && !strings.Contains(p, ":")
}

// bracketSuggestions offers patterns that ssh does understand: the names spelled
// out, which is exact, and the broader "?" for any single character.
func bracketSuggestions(p string) []string {
	open := strings.IndexByte(p, '[')
	end := open + strings.IndexByte(p[open:], ']')
	before, set, after := p[:open], p[open+1:end], p[end+1:]
	var out []string
	if chars := expandSet(set); len(chars) > 0 && !hasBracketSet(after) {
		names := make([]string, 0, len(chars))
		for _, c := range chars {
			names = append(names, before+string(c)+after)
		}
		out = append(out, strings.Join(names, " "))
	}
	broad := before + "?" + after
	for hasBracketSet(broad) {
		o := strings.IndexByte(broad, '[')
		e := o + strings.IndexByte(broad[o:], ']')
		broad = broad[:o] + "?" + broad[e+1:]
	}
	return append(out, broad)
}

// expandSet lists the characters of a set such as "1-3" or "abc", or nothing
// if it is negated or too large to be worth spelling out.
func expandSet(set string) []byte {
	const limit = 10
	if set[0] == '!' || set[0] == '^' {
		return nil
	}
	var out []byte
	for i := 0; i < len(set); i++ {
		first, last := set[i], set[i]
		if i+2 < len(set) && set[i+1] == '-' {
			last = set[i+2]
			i += 2
		}
		if last < first || int(last-first) >= limit {
			return nil
		}
		for offset := range last - first + 1 {
			if c := first + offset; !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
		if len(out) > limit {
			return nil
		}
	}
	return out
}
