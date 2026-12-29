package edit

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Part is an entry of a host as it stands in a file.
type Part struct {
	File string
	Text string // with the comment above it
	// The headers of the entries around it, empty if there are none.
	Before, After string
}

// Taken is a host that leaves the config, with all its entries.
type Taken struct {
	Host     sshconfig.Host
	Settings sshconfig.Settings
	Parts    []Part // in the order of ssh
}

// TakeHosts plans to remove hosts and returns everything that their entries say. Jump hosts
// that something still uses stay.
func (e Editor) TakeHosts(ctx context.Context, hosts []sshconfig.Host) (*Plan, []Taken, []Skipped, error) {
	hosts, skipped := e.removable(ctx, hosts)
	hosts = slices.DeleteFunc(hosts, func(h sshconfig.Host) bool {
		at := slices.IndexFunc(e.Survey.Patterns, func(b sshconfig.Block) bool {
			jump, _ := b.Option("ProxyJump")
			return slices.ContainsFunc(sshconfig.JumpHosts(jump), func(j string) bool { return containsFold(h.Names(), j) })
		})
		if at >= 0 {
			skipped = append(skipped, Skipped{h.Name, i18n.Tf("It is the jump host in %s.", e.Survey.Patterns[at].Title())})
		}
		return at >= 0
	})
	out := make([]Taken, len(hosts))
	for i, h := range hosts {
		out[i].Host = h
		if at := slices.IndexFunc(e.Survey.Hosts, func(o sshconfig.Host) bool { return o.Name == h.Name }); at >= 0 {
			out[i].Settings = e.Survey.Settings[at]
		}
	}
	p, err := e.deleteHosts(ctx, hosts, func(file string, t *text, s span) {
		_, words := sshconfig.SplitLine(t.lines[s.start])
		around := Part{File: file}
		if s.end < len(t.lines) {
			if next := slices.IndexFunc(t.lines[s.end:], isHeader); next >= 0 {
				around.Before = strings.TrimSpace(t.lines[s.end+next])
			}
		}
		for _, l := range t.lines[:s.start] {
			if isHeader(l) {
				around.After = strings.TrimSpace(l)
			}
		}
		for i, h := range hosts {
			own := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return !containsFold(h.Names(), w) })
			if len(own) == 0 {
				continue
			}
			part := around
			copied := &text{lines: slices.Clone(t.lines[t.withComment(s.start):s.end])}
			// Exceptions alone do not make it an entry of others as well.
			if slices.ContainsFunc(words, func(w string) bool { return !containsFold(own, w) && !strings.HasPrefix(w, "!") }) {
				copied.setPatterns(slices.IndexFunc(copied.lines, isHeader), own)
			}
			part.Text = strings.Join(copied.lines, "\n")
			// The blocks come from the end of each file, and the last file first.
			out[i].Parts = append([]Part{part}, out[i].Parts...)
		}
	})
	if err != nil {
		return nil, nil, nil, err
	}
	p.Syntax = true
	var texts []string
	for _, taken := range out {
		for _, part := range taken.Parts {
			texts = append(texts, part.Text)
		}
	}
	p.Preview = strings.Join(texts, "\n\n")
	return p, out, skipped, nil
}

// Return is a host that comes back.
type Return struct {
	Names    []string // the one to show first
	Rename   string   // takes the place of the first one, if that is taken
	Settings sshconfig.Settings
	Parts    []Part
}

// ErrTaken means that a host of today has the name of one that should come back.
var ErrTaken = i18n.Error("Another host has this name now.")

// ReturnHosts plans to put hosts back where they were. notes say what is different now.
func (e Editor) ReturnHosts(ctx context.Context, hosts []Return) (p *Plan, notes []string, skipped []Skipped, err error) {
	p = &Plan{Syntax: true}
	files := map[string]*text{}
	changes := map[string]FileChange{}
	var order, texts []string
	used := map[string]bool{} // by the hosts before
	type back struct {
		Return
		name string
	}
	var done []back
	note := func(text string) {
		if !slices.Contains(notes, text) {
			notes = append(notes, text)
		}
	}
	for _, h := range hosts {
		first := cmp.Or(h.Rename, h.Names[0])
		if h.Rename != "" {
			if err := e.checkName(h.Rename, nil); err != nil {
				return nil, nil, nil, err
			}
		}
		if e.taken(first, nil) || used[strings.ToLower(first)] {
			skipped = append(skipped, Skipped{h.Names[0], ErrTaken.Error()})
			continue
		}
		names := []string{first}
		for _, n := range h.Names[1:] {
			if e.taken(n, nil) || used[strings.ToLower(n)] {
				note(i18n.Tf("Another host has the name %s now, so %s comes back without it.", n, first))
				continue
			}
			names = append(names, n)
		}
		var parts []string
		fixed := false
		for _, part := range h.Parts {
			t := parseText([]byte(part.Text))
			at := slices.IndexFunc(t.lines, isHeader)
			if at < 0 {
				return nil, nil, nil, errors.New(i18n.Tf("The entry of %s in the archive is broken.", h.Names[0]))
			}
			_, words := sshconfig.SplitLine(t.lines[at])
			var now []string
			for _, w := range words {
				switch {
				case strings.EqualFold(w, h.Names[0]):
					now = append(now, first)
				case !sshconfig.IsName(w) || containsFold(names, w):
					now = append(now, w)
				}
			}
			if !slices.ContainsFunc(now, sshconfig.IsName) {
				continue
			}
			if !slices.Equal(now, words) {
				t.setPatterns(at, now)
			}
			s := span{at, len(t.lines)}
			// The new name says nothing about the address.
			if h.Rename != "" && !fixed && !t.has(s, "HostName") && h.Settings.HostName != "" {
				t.set(s, "HostName", h.Settings.HostName)
			}
			fixed = true
			parts = append(parts, strings.Join(t.lines, "\n"))

			file, where := e.homeAgain(ctx, part.File)
			if file == "" {
				return nil, nil, nil, ErrNoInclude
			}
			if where != "" {
				note(where)
			}
			if files[file] == nil {
				c, old, err := e.open(ctx, file)
				if err != nil {
					return nil, nil, nil, err
				}
				if !c.exists {
					old.lines = []string{"# Created by ssc. You can edit this file."}
				}
				files[file], changes[file], order = old, c, append(order, file)
			}
			files[file].insert(part, t.lines)
		}
		if len(parts) == 0 {
			return nil, nil, nil, errors.New(i18n.Tf("The entry of %s in the archive is broken.", h.Names[0]))
		}
		texts, p.Names = append(texts, parts...), append(p.Names, names...)
		for _, n := range names {
			used[strings.ToLower(n)] = true
		}
		done = append(done, back{h, first})
	}
	trial := map[string][]byte{}
	for _, file := range order {
		c := changes[file]
		c.after = files[file].bytes()
		trial[file] = c.after
		p.Changes = append(p.Changes, c)
	}
	p.Preview = strings.Join(texts, "\n\n")
	if len(p.Changes) == 0 {
		return p, notes, skipped, nil
	}
	r, clean, err := e.Resolver.Trial(e.Path, trial)
	defer clean()
	if err != nil {
		return nil, nil, nil, err
	}
	names := make([]sshconfig.Host, len(done))
	for i, h := range done {
		names[i].Name = h.name
	}
	for i, now := range r.ResolveAll(ctx, names) {
		if now.Err != nil {
			return nil, nil, nil, now.Err
		}
		was := route(done[i].Settings)
		for k, value := range route(now) {
			if was[k][1] != "" && was[k][1] != value[1] {
				note(i18n.Tf("%s: %s is %s now, before it was %s.", names[i].Name, value[0], cmp.Or(value[1], Direct), was[k][1]))
			}
		}
	}
	return p, notes, skipped, nil
}

// route are the values that decide where a connection leads.
func route(s sshconfig.Settings) [4][2]string {
	return [4][2]string{{"HostName", s.HostName}, {"User", s.User}, {"Port", s.Port}, {"ProxyJump", cmp.Or(s.ProxyJump, Direct)}}
}

// homeAgain returns the file for an entry that comes back, and why it is another one.
func (e Editor) homeAgain(ctx context.Context, file string) (path, why string) {
	if !slices.Contains(e.Survey.Config.Files, file) {
		why = i18n.Tf("ssh does not read %s any more.", file)
	} else if err := e.Editable(ctx, file); err != nil {
		why = err.Error()
	} else {
		return file, ""
	}
	path = e.Survey.Config.IncludedFile(HostFile)
	return path, why + " " + i18n.Tf("The entry goes to %s.", path)
}

// insert puts an entry back between its neighbours, as far as they are still there.
func (t *text) insert(part Part, lines []string) {
	find := func(header string) int {
		return slices.IndexFunc(t.lines, func(l string) bool { return header != "" && isHeader(l) && strings.TrimSpace(l) == header })
	}
	if at := find(part.Before); at >= 0 {
		t.lines = slices.Insert(t.lines, t.withComment(at), append(slices.Clone(lines), "")...)
		return
	}
	if at := find(part.After); at >= 0 {
		t.lines = slices.Insert(t.lines, t.end(at), append([]string{""}, lines...)...)
		return
	}
	t.append(strings.Join(lines, "\n"))
}

// NamedByPattern returns the names that ssh still knows through a pattern for some hosts
// after their entries are gone. A pattern for all hosts says nothing.
func (e Editor) NamedByPattern(names []string) []string {
	var out []string
	for _, n := range names {
		if slices.ContainsFunc(e.Survey.Patterns, func(b sshconfig.Block) bool {
			return !b.Match && !slices.Contains(b.Patterns, "*") && b.Matches(n, false)
		}) {
			out = append(out, n)
		}
	}
	return out
}
