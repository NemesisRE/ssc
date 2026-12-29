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

// Pick says which value counts after two hosts became one.
type Pick int

// PickBoth is only for options that ssh collects.
const (
	PickA Pick = iota
	PickB
	PickBoth
)

// Choice is an option in which two hosts differ. An empty side does not set it.
type Choice struct {
	Key     string
	A, B    []string
	Collect bool // ssh uses all values and not only the first
	Pick    Pick // what ssc suggests
}

// The options that ssh collects, see ssh_config(5).
var collected = []string{"IdentityFile", "CertificateFile", "LocalForward", "RemoteForward", "DynamicForward", "SendEnv", "SetEnv"}

// values returns the options in the blocks of a host, each key as it is written first.
func (e Editor) values(h sshconfig.Host) (keys []string, values map[string][]string) {
	values = map[string][]string{}
	for _, b := range e.Blocks(h) {
		for _, o := range b.Options {
			key := strings.ToLower(o.Key)
			_, known := values[key]
			if !known {
				keys = append(keys, o.Key)
			}
			if !known || containsFold(collected, key) && !slices.Contains(values[key], o.Value) {
				values[key] = append(values[key], o.Value)
			}
		}
	}
	return keys, values
}

func (e Editor) settingsOf(h sshconfig.Host) sshconfig.Settings {
	at := slices.IndexFunc(e.Survey.Hosts, func(o sshconfig.Host) bool { return o.Name == h.Name })
	return e.Survey.Settings[at]
}

// MergeChoices compares two hosts. Where a connection leads and as whom depends on the
// patterns too, so there the values count that ssh uses.
func (e Editor) MergeChoices(a, b sshconfig.Host) ([]Choice, error) {
	x, y := e.settingsOf(a), e.settingsOf(b)
	if err := cmp.Or(x.Err, y.Err); err != nil {
		return nil, err
	}
	var out []Choice
	yes := map[bool]string{true: "yes", false: "no"}
	routed := []string{"HostName", "User", "Port", "ProxyJump", "ForwardAgent"}
	for i, v := range [][2]string{
		{x.HostName, y.HostName},
		{x.User, y.User},
		{x.Port, y.Port},
		{cmp.Or(x.ProxyJump, Direct), cmp.Or(y.ProxyJump, Direct)},
		{yes[x.ForwardAgent], yes[y.ForwardAgent]},
	} {
		if !strings.EqualFold(v[0], v[1]) {
			out = append(out, Choice{Key: routed[i], A: v[:1:1], B: v[1:]})
		}
	}
	keys, of := e.values(a)
	more, other := e.values(b)
	for _, k := range more {
		if _, known := of[strings.ToLower(k)]; !known {
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		low := strings.ToLower(k)
		if containsFold(routed, k) || low == "include" || len(other[low]) == 0 || slices.Equal(of[low], other[low]) {
			continue
		}
		c := Choice{Key: k, A: of[low], B: other[low], Collect: containsFold(collected, k)}
		switch {
		case len(c.A) == 0:
			c.Pick = PickB // nothing speaks against it
		case c.Collect:
			c.Pick = PickBoth
		}
		out = append(out, c)
	}
	return out, nil
}

// Merge plans to make one entry of two hosts. a stays and gets the names of b, so whatever
// uses them goes on. The choices come from MergeChoices.
func (e Editor) Merge(ctx context.Context, a, b sshconfig.Host, choices []Choice) (*Plan, error) {
	mine, theirs := e.Blocks(a), e.Blocks(b)
	for _, h := range []sshconfig.Host{a, b} {
		if _, skipped := e.editable(ctx, []sshconfig.Host{h}, e.Blocks); len(skipped) > 0 {
			return nil, errors.New(h.Name + ": " + skipped[0].Why)
		}
	}
	for _, o := range e.Survey.Hosts {
		for _, block := range mine {
			if o.Name != a.Name && slices.ContainsFunc(block.Patterns, func(p string) bool { return containsFold(o.Names(), p) }) {
				return nil, errors.New(a.Name + ": " + i18n.Tf("It shares its entry with %s.", o.Name))
			}
		}
	}
	files, changes := map[string]*text{}, map[string]FileChange{}
	var order []string
	for _, block := range slices.Concat(mine, theirs) {
		if files[block.File] != nil {
			continue
		}
		c, t, err := e.open(ctx, block.File)
		if err != nil {
			return nil, err
		}
		for _, o := range slices.Concat(mine, theirs) {
			if o.File == block.File {
				if _, err := t.block(o.Line, o.Patterns); err != nil {
					return nil, e.changed(o.File)
				}
			}
		}
		files[block.File], changes[block.File], order = t, c, append(order, block.File)
	}

	var comments []string // they may say why the host is there
	for _, block := range slices.Backward(theirs) {
		t := files[block.File]
		s, _ := t.block(block.Line, block.Patterns)
		rest := slices.DeleteFunc(slices.Clone(block.Patterns), func(w string) bool { return containsFold(b.Names(), w) })
		if slices.ContainsFunc(rest, func(w string) bool { return !strings.HasPrefix(w, "!") }) {
			t.setPatterns(s.start, rest)
			continue
		}
		start := t.withComment(s.start)
		comments = append(slices.Clone(t.lines[start:s.start]), comments...)
		t.deleteBlock(span{start, s.end})
	}

	// Several entries of the same host all get the new names, the first one the options.
	p := &Plan{Syntax: true, Names: append(a.Names(), b.Names()...)}
	home := files[mine[0].File]
	first := func() span {
		at := slices.IndexFunc(home.lines, func(l string) bool { return names(l, a.Names()) })
		return span{at, home.end(at)}
	}
	for _, file := range order {
		t := files[file]
		for i, l := range t.lines {
			if names(l, a.Names()) {
				_, words := sshconfig.SplitLine(l)
				t.setPatterns(i, unique(append(words, b.Names()...)))
			}
		}
	}
	s := first()
	home.lines = slices.Insert(home.lines, s.start, comments...)
	setAll := func(key string, values []string) {
		if len(values) == 1 && !containsFold(collected, key) {
			home.set(first(), key, values[0])
			return
		}
		for _, file := range order {
			t := files[file]
			for i := 0; i < len(t.lines); i++ { // it gets shorter on the way
				if names(t.lines[i], a.Names()) {
					t.set(span{i, t.end(i)}, key, "")
				}
			}
		}
		for _, v := range values {
			home.add(first(), key+" "+v)
		}
	}
	address := e.settingsOf(a).HostName
	for _, c := range choices {
		value := c.A
		switch c.Pick {
		case PickA:
		case PickB:
			value = c.B
		case PickBoth:
			value = unique(slices.Concat(c.A, c.B))
		}
		if c.Key == "HostName" {
			address = value[0]
		} else if c.Pick != PickA {
			setAll(c.Key, value)
		}
	}
	if fixed, ok := mine[0].Option("HostName"); !ok || !strings.EqualFold(fixed, address) {
		home.set(first(), "HostName", address)
	}

	trial := func() map[string][]byte {
		out := map[string][]byte{}
		for _, file := range order {
			out[file] = files[file].bytes()
		}
		return out
	}
	r, done, err := e.Resolver.Trial(e.Path, trial())
	defer done()
	if err != nil {
		return nil, err
	}
	// The patterns know some names and others not.
	want := r.Resolve(ctx, a.Name)
	if want.Err != nil {
		return nil, want.Err
	}
	all := make([]sshconfig.Host, len(p.Names))
	for i, n := range p.Names {
		all[i].Name = n
	}
	for _, got := range r.ResolveAll(ctx, all) {
		if got.Err != nil {
			return nil, got.Err
		}
		home.copySettings(first(), got, want)
	}
	for _, file := range order {
		c := changes[file]
		c.after = files[file].bytes()
		p.Changes = append(p.Changes, c)
	}
	s = first()
	p.Preview = home.show(span{home.withComment(s.start), s.end})
	return p, nil
}

// names reports whether a line is the header of an entry for one of some names.
func names(line string, list []string) bool {
	key, words := sshconfig.SplitLine(line)
	return strings.EqualFold(key, "host") && slices.ContainsFunc(words, func(w string) bool { return containsFold(list, w) })
}
