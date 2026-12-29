package edit

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Move is a plan to put entries into the files of ssc.
type Move struct {
	*Plan

	Count   int      // entries that move
	Skipped []string // why others stay
	// Differences are the hosts for which ssh would then use other values. The files
	// of ssc are read at another time than the old ones, and the first value wins.
	Differences []sshconfig.Change
	Same        []sshconfig.Block // the entries without a part in the differences
}

// IsOwnFile reports whether a file is one that ssc creates for entries.
func IsOwnFile(path string) bool {
	return slices.Contains([]string{BastionFile, HostFile, TunnelFile, PatternFile}, filepath.Base(path))
}

// Move plans to move blocks, with the comments right above them, to the files of
// ssc. It changes nothing yet, but asks ssh what the result would be.
func (e Editor) Move(ctx context.Context, blocks []sshconfig.Block) (*Move, error) {
	out := &Move{Plan: &Plan{}}
	blocks = e.inOrder(blocks)
	type source struct {
		FileChange
		*text
	}
	files := map[string]*source{}
	var order []string // of the files, the ones that lose entries first
	refused := map[string]bool{}
	skip := func(reason string) {
		if !slices.Contains(out.Skipped, reason) {
			out.Skipped = append(out.Skipped, reason)
		}
	}
	var moving []sshconfig.Block
	for _, b := range blocks {
		switch {
		case refused[b.File], IsOwnFile(b.File):
			continue
		case b.Match:
			skip(i18n.T("ssc cannot change Match blocks, please use an editor."))
			continue
		case files[b.File] == nil:
			c, t, err := e.open(ctx, b.File)
			if err != nil {
				refused[b.File] = true
				skip(err.Error())
				continue
			}
			files[b.File], order = &source{c, t}, append(order, b.File)
		}
		moving = append(moving, b)
	}
	if len(moving) == 0 {
		if len(out.Skipped) > 0 {
			return nil, fail(strings.Join(out.Skipped, " "))
		}
		return nil, fail(i18n.T("Everything here is in the files of ssc already."))
	}

	// From the end, so that the numbers of the lines before stay right.
	gain := map[string][]string{}
	for _, b := range slices.Backward(moving) {
		t := files[b.File].text
		s, err := t.block(b.Line, b.Patterns)
		if err != nil {
			return nil, e.changed(b.File)
		}
		s.start = t.withComment(s.start)
		to := e.Survey.Config.IncludedFile(e.home(b))
		if to == "" {
			return nil, ErrNoInclude
		}
		gain[to] = append(gain[to], t.show(s))
		t.deleteBlock(s)
	}
	for _, name := range []string{BastionFile, HostFile, TunnelFile, PatternFile} {
		to := e.Survey.Config.IncludedFile(name)
		if len(gain[to]) == 0 {
			continue
		}
		c, t, err := e.open(ctx, to)
		if err != nil {
			return nil, err
		}
		if !c.exists {
			t.lines = []string{"# Created by ssc. You can edit this file."}
		}
		for _, block := range slices.Backward(gain[to]) {
			t.append(block)
		}
		files[to], order = &source{c, t}, append(order, to)
	}
	trial := map[string][]byte{}
	for _, path := range order {
		c := files[path].FileChange
		c.after = files[path].bytes()
		trial[path] = c.after
		out.Changes = append(out.Changes, c)
	}

	out.Count = len(moving)
	if len(moving) == 1 {
		for _, list := range gain {
			out.Preview, out.Syntax = list[0], true
		}
	} else {
		lines := make([]string, len(moving))
		for i, b := range moving {
			lines[i] = b.Title() + " → " + e.home(b)
		}
		out.Preview = strings.Join(lines, "\n")
	}
	return out, e.findDifferences(ctx, out, moving, trial)
}

// inOrder sorts blocks as ssh reads them, each of them once.
func (e Editor) inOrder(blocks []sshconfig.Block) []sshconfig.Block {
	at := func(b sshconfig.Block) int {
		return slices.IndexFunc(e.Survey.Config.Blocks, func(o sshconfig.Block) bool { return o.File == b.File && o.Line == b.Line })
	}
	out := slices.Clone(blocks)
	slices.SortStableFunc(out, func(a, b sshconfig.Block) int { return cmp.Compare(at(a), at(b)) })
	return slices.CompactFunc(out, func(a, b sshconfig.Block) bool { return a.File == b.File && a.Line == b.Line })
}

// home is the file of ssc that a block belongs to.
func (e Editor) home(b sshconfig.Block) string {
	names := namesOf(b)
	if len(names) == 0 {
		return PatternFile
	}
	if slices.ContainsFunc(e.Survey.Bastions, func(j sshconfig.Bastion) bool { return slices.ContainsFunc(names, j.Is) }) {
		return BastionFile
	}
	forwards := slices.ContainsFunc(b.Options, func(o sshconfig.Option) bool {
		return containsFold([]string{"LocalForward", "RemoteForward", "DynamicForward"}, o.Key)
	})
	if !forwards {
		return HostFile
	}
	// Only an entry beside the one of the machine itself is a tunnel and nothing else.
	var address string
	for i, h := range e.Survey.Hosts {
		if containsFold(h.Names(), names[0]) {
			address = e.Survey.Settings[i].HostName
		}
	}
	for i, h := range e.Survey.Hosts {
		if !containsFold(h.Names(), names[0]) && address != "" && strings.EqualFold(e.Survey.Settings[i].HostName, address) {
			return TunnelFile
		}
	}
	return HostFile
}

// withComment returns the first line of the comment right above a block. One at the
// top of a file is about the file.
func (t *text) withComment(start int) int {
	first := start
	for first > 0 && strings.HasPrefix(t.lines[first-1], "#") {
		first--
	}
	if first == 0 {
		return start
	}
	return first
}

// findDifferences asks ssh for all options of all names, with and without the
// change.
func (e Editor) findDifferences(ctx context.Context, m *Move, moving []sshconfig.Block, files map[string][]byte) error {
	before, done, err := e.Resolver.Trial(e.Path, nil)
	defer done()
	if err != nil {
		return err
	}
	after, done, err := e.Resolver.Trial(e.Path, files)
	defer done()
	if err != nil {
		return err
	}
	type probe struct{ name, title, host string }
	var probes []probe
	for _, h := range e.Survey.Hosts {
		for _, n := range h.Names() {
			probes = append(probes, probe{n, n, h.Name})
		}
	}
	// A pattern may also be for hosts that have no entry.
	for _, b := range moving {
		for _, p := range b.Patterns {
			if !sshconfig.IsName(p) && !strings.HasPrefix(p, "!") {
				probes = append(probes, probe{strings.NewReplacer("*", "ssc-test", "?", "x").Replace(p), p, ""})
			}
		}
	}
	names := make([]string, len(probes))
	for i, p := range probes {
		names[i] = p.name
	}
	old, now := before.OptionsOfAll(ctx, names), after.OptionsOfAll(ctx, names)
	var affected []string
	for i, p := range probes {
		var changes []string
		switch {
		case old[i].Err != nil:
			continue
		case now[i].Err != nil:
			changes = []string{now[i].Err.Error()}
		default:
			changes = old[i].Options.Differences(now[i].Options)
		}
		if len(changes) == 0 {
			continue
		}
		affected = append(affected, p.name)
		if p.host != "" && !slices.Contains(m.Names, p.host) {
			m.Names = append(m.Names, p.host)
		}
		m.Differences = append(m.Differences, sshconfig.Change{Name: p.title, Options: changes})
	}
	for _, b := range moving {
		if !slices.ContainsFunc(affected, func(n string) bool { return b.Matches(n, false) }) {
			m.Same = append(m.Same, b)
		}
	}
	return nil
}
