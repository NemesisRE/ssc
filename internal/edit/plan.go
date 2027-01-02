package edit

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Entry holds the values of a host, a jump host or a pattern. Empty means that
// the block does not set it.
type Entry struct {
	Name    string // short name, or the patterns
	Address string
	Aliases string // further names or IP addresses, separated by spaces
	Jump    string
	User    string
	Port    string
	Key     string
	Domains string // only for a new jump host: patterns that go through it
	More    string // further options, separated by semicolons
}

// Tunnel is a forward with an entry of its own.
type Tunnel struct {
	Name   string // of the entry, empty for a suggestion or to keep it
	Host   string // the host it goes through, only for a new one
	Kind   sshconfig.ForwardKind
	Listen string
	Target string
}

// Direct is the value of Entry.Jump for no jump host, whatever a pattern says.
const Direct = "none"

var ownFields = []string{"HostName", "ProxyJump", "User", "Port", "IdentityFile"}

func fail(text string) error { return errors.New(text) }

// Blocks returns the blocks that name a host.
func (e Editor) Blocks(h sshconfig.Host) []sshconfig.Block {
	var out []sshconfig.Block
	for _, b := range e.Survey.Config.Blocks {
		if !b.Match && slices.ContainsFunc(b.Patterns, func(p string) bool { return sshconfig.IsName(p) && containsFold(h.Names(), p) }) {
			out = append(out, b)
		}
	}
	return out
}

// Read returns the values of a block for a form.
func (e Editor) Read(ctx context.Context, b sshconfig.Block) (Entry, error) {
	_, t, err := e.open(ctx, b.File)
	if err != nil {
		return Entry{}, err
	}
	s, err := t.block(b.Line, b.Patterns)
	if err != nil {
		return Entry{}, e.changed(b.File)
	}
	get := func(key string) string { v, _ := b.Option(key); return v }
	out := Entry{
		Address: get("HostName"), Jump: get("ProxyJump"), User: get("User"), Port: get("Port"),
		Key: get("IdentityFile"), More: strings.Join(t.others(s, ownFields), "; "),
	}
	if names := namesOf(b); len(names) > 0 {
		if out.Address == "" {
			out.Address = longest(names)
		}
		sshconfig.SortNames(names)
		out.Name = names[0]
		out.Aliases = strings.Join(names, " ")
		out.Aliases = strings.Join(out.aliases(), " ")
	} else {
		out.Name = strings.Join(b.Patterns, " ")
	}
	return out, nil
}

func (e Editor) changed(file string) error {
	return errors.New(i18n.Tf("%s has changed in the meantime, press r to read it again", file))
}

func namesOf(b sshconfig.Block) []string {
	return slices.DeleteFunc(slices.Clone(b.Patterns), func(p string) bool { return !sshconfig.IsName(p) })
}

// aliases returns the further names, without those that the entry has anyway.
func (v Entry) aliases() []string {
	var out []string
	for _, a := range SplitNames(v.Aliases) {
		if !strings.EqualFold(a, v.Name) && !strings.EqualFold(a, v.Address) && !containsFold(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// SplitNames splits a list of names at spaces and commas.
func SplitNames(text string) []string {
	names := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' })
	if len(names) == 0 {
		return nil
	}
	return names
}

// model is the name whose settings the others should get. That is the address,
// but patterns such as *.example.com do not match an IP address.
func (v Entry) model() string {
	if _, err := netip.ParseAddr(v.Address); err != nil {
		return v.Address
	}
	for _, n := range append([]string{v.Name}, v.aliases()...) {
		if _, err := netip.ParseAddr(n); err != nil && strings.Contains(n, ".") {
			return n
		}
	}
	return v.Address
}

func longest(names []string) string {
	return slices.MaxFunc(names, func(a, b string) int { return len(a) - len(b) })
}

// NewHost plans a new host, or a new jump host.
func (e Editor) NewHost(ctx context.Context, v Entry, bastion bool) (*Plan, error) {
	v = v.trim()
	if v.Address == "" {
		return nil, fail(i18n.T("Please enter a full name or an IP address."))
	}
	if v.Name == "" {
		v.Name = e.ShortName(v.Address)
	}
	if err := e.checkEntry(v, nil); err != nil {
		return nil, err
	}
	file := e.Survey.Config.IncludedFile(map[bool]string{true: BastionFile, false: HostFile}[bastion])
	if file == "" {
		return nil, ErrNoInclude
	}
	if bastion {
		v.Jump = Direct
	}
	names := []string{v.Name}
	if !strings.EqualFold(v.Name, v.Address) {
		names = append(names, v.Address)
	}
	names = append(names, v.aliases()...)
	t := &text{lines: []string{"Host " + strings.Join(names, " ")}}
	s, err := e.fillHost(ctx, t, span{0, 1}, v, nil, names)
	if err != nil {
		return nil, err
	}
	p := &Plan{Names: names}
	p.Inherited = e.Resolver.Resolve(ctx, v.model())
	if s, err = e.complete(ctx, t, s, names, v.model(), nil); err != nil {
		return nil, err
	}
	if err := e.add(ctx, p, file, t.show(s)); err != nil {
		return nil, err
	}
	if bastion && v.Domains != "" {
		words := strings.Fields(v.Domains)
		if err := checkPatterns(words); err != nil {
			return nil, err
		}
		if patterns := e.Survey.Config.IncludedFile(PatternFile); patterns == "" {
			return nil, ErrNoInclude
		} else if err := e.add(ctx, p, patterns, "Host "+strings.Join(words, " ")+"\n  ProxyJump "+v.Name); err != nil {
			return nil, err
		}
		p.Wide = true
	}
	return p, nil
}

// NewHosts plans many hosts at once, such as from an import. A name that is taken
// gets replaced by the suggested one.
func (e Editor) NewHosts(ctx context.Context, list []Entry) (*Plan, error) {
	file := e.Survey.Config.IncludedFile(HostFile)
	if file == "" {
		return nil, ErrNoInclude
	}
	grown := *e.Survey // also knows the new names
	grown.Hosts, grown.Settings = slices.Clone(grown.Hosts), slices.Clone(grown.Settings)
	all := Editor{Survey: &grown, Path: e.Path, Resolver: e.Resolver}
	var short, full []sshconfig.Host
	var blocks []*text
	var standard []bool // the entry wants the standard port
	p := &Plan{}
	for _, v := range list {
		v = v.trim()
		if v.Name == "" || all.taken(v.Name, nil) {
			v.Name = all.ShortName(v.Address)
		}
		if err := all.checkEntry(v, nil); err != nil {
			return nil, err
		}
		host := sshconfig.Host{Name: v.Name}
		if !strings.EqualFold(v.Name, v.Address) {
			host.Aliases = []string{v.Address}
		}
		grown.Hosts, grown.Settings = append(grown.Hosts, host), append(grown.Settings, sshconfig.Settings{HostName: v.Address})
		t := &text{lines: []string{"Host " + strings.Join(host.Names(), " ")}}
		w := v
		if w.Port == standardPort {
			w.Port = "" // written below, if a pattern sets another one
		}
		if _, err := t.fill(span{0, 1}, w, nil); err != nil {
			return nil, err
		}
		blocks, p.Names = append(blocks, t), append(p.Names, host.Names()...)
		short, full = append(short, host), append(full, sshconfig.Host{Name: v.Address})
		standard = append(standard, v.Port == standardPort)
	}
	join := func() string {
		out := make([]string, len(blocks))
		for i, t := range blocks {
			out[i] = strings.Join(t.lines, "\n")
		}
		return strings.Join(out, "\n\n")
	}
	r, done, err := e.Resolver.With(join(), e.Path)
	defer done()
	if err != nil {
		return nil, err
	}
	// As in complete, but with one temporary file for all.
	got, want := r.ResolveAll(ctx, short), r.ResolveAll(ctx, full)
	for i, t := range blocks {
		if err := cmp.Or(got[i].Err, want[i].Err); err != nil {
			return nil, err
		}
		s := span{0, len(t.lines)}
		if standard[i] && (got[i].Port != standardPort || want[i].Port != standardPort) {
			s = t.set(s, "Port", standardPort)
			got[i].Port, want[i].Port = standardPort, standardPort
		}
		t.copySettings(s, got[i], want[i])
	}
	return p, e.add(ctx, p, file, join())
}

// complete writes out what the names would not get from the patterns for the
// model, so that all of them always lead to the same connection. It leaves the
// options in skip alone.
func (e Editor) complete(ctx context.Context, t *text, s span, names []string, model string, skip []string) (span, error) {
	r, done, err := e.Resolver.With(t.show(s), e.Path)
	defer done()
	if err != nil {
		return s, err
	}
	want := r.Resolve(ctx, model)
	if want.Err != nil {
		return s, want.Err
	}
	hosts := make([]sshconfig.Host, len(names))
	for i, n := range names {
		hosts[i].Name = n
	}
	for _, got := range r.ResolveAll(ctx, hosts) {
		if got.Err != nil {
			return s, got.Err
		}
		s = t.copySettings(s, got, want, skip...)
	}
	return s, nil
}

// copySettings adds the options in which got differs from want.
func (t *text) copySettings(s span, got, want sshconfig.Settings, skip ...string) span {
	if got.ProxyJump != want.ProxyJump && !slices.Contains(skip, "ProxyJump") {
		jump := want.ProxyJump
		if jump == "" {
			jump = Direct
		}
		s = t.set(s, "ProxyJump", jump)
	}
	if got.User != want.User && !slices.Contains(skip, "User") {
		s = t.set(s, "User", want.User)
	}
	if got.Port != want.Port && !slices.Contains(skip, "Port") {
		s = t.set(s, "Port", want.Port)
	}
	if got.ForwardAgent != want.ForwardAgent && !slices.Contains(skip, "ForwardAgent") {
		s = t.set(s, "ForwardAgent", map[bool]string{true: "yes", false: "no"}[want.ForwardAgent])
	}
	return s
}

func (e Editor) add(ctx context.Context, p *Plan, file, block string) error {
	c, t, err := e.open(ctx, file)
	if err != nil {
		return err
	}
	if !c.exists {
		t.lines = []string{"# Created by ssc. You can edit this file."}
	}
	t.append(block)
	c.after = t.bytes()
	p.Changes = append(p.Changes, c)
	if p.Preview != "" {
		p.Preview += "\n\n"
	}
	p.Preview += block
	p.Syntax = true
	return nil
}

// change plans an edit of one block.
func (e Editor) change(ctx context.Context, b sshconfig.Block, do func(*text, span) (span, error)) (*Plan, error) {
	c, t, err := e.open(ctx, b.File)
	if err != nil {
		return nil, err
	}
	s, err := t.block(b.Line, b.Patterns)
	if err != nil {
		return nil, e.changed(b.File)
	}
	if s, err = do(t, s); err != nil {
		return nil, err
	}
	p := &Plan{}
	if s.end > s.start {
		p.Preview, p.Syntax = t.show(s), true
		p.first, p.last = s.start+1, s.end
	}
	c.after = t.bytes()
	p.Changes = []FileChange{c}
	return p, nil
}

// EditHost plans new values for the block of a host.
func (e Editor) EditHost(ctx context.Context, h sshconfig.Host, b sshconfig.Block, v Entry) (*Plan, error) {
	old, err := e.Read(ctx, b)
	if err != nil {
		return nil, err
	}
	v = v.trim()
	if b.Machines() > 1 {
		v.Name, v.Address, v.Aliases = old.Name, old.Address, old.Aliases
	}
	if v.Name == "" || v.Address == "" {
		return nil, fail(i18n.T("Name and address must not be empty."))
	}
	own := append(h.Names(), namesOf(b)...) // the block can name further machines
	if err := e.checkEntry(v, own); err != nil {
		return nil, err
	}
	aliases := v.aliases()
	added := slices.DeleteFunc(slices.Clone(aliases), func(a string) bool { return containsFold(own, a) })
	if len(added) > 0 && strings.Contains(v.Address, "%h") {
		return nil, fail(i18n.T("An alias needs a fixed address, without %h."))
	}
	var patterns []string
	for _, p := range b.Patterns {
		switch {
		case p == old.Name && old.Name == old.Address && v.Name != v.Address:
			patterns = append(patterns, v.Name, v.Address)
		case p == old.Name:
			patterns = append(patterns, v.Name)
		case strings.EqualFold(p, old.Address):
			patterns = append(patterns, v.Address)
		case containsFold(old.aliases(), p) && !containsFold(append([]string{v.Name, v.Address}, aliases...), p):
			// taken out in the form
		default:
			patterns = append(patterns, p)
		}
	}
	patterns = unique(append(patterns, slices.DeleteFunc(slices.Clone(aliases), func(a string) bool { return containsFold(patterns, a) })...))
	if _, fixed := b.Option("HostName"); !fixed && v.Address == old.Address && v.Name == old.Name && len(added) == 0 {
		v.Address = "" // the block never set it
	}
	p, err := e.change(ctx, b, func(t *text, s span) (span, error) {
		if !slices.Equal(patterns, b.Patterns) {
			t.setPatterns(s.start, patterns)
		}
		s, err := e.fillHost(ctx, t, s, v, t.others(s, ownFields), slices.DeleteFunc(slices.Clone(patterns), func(p string) bool { return !sshconfig.IsName(p) }))
		if err != nil || len(added) == 0 {
			return s, err
		}
		// The saved entry still sets what the user has just taken out.
		var removed []string
		for _, key := range []string{"ProxyJump", "User", "Port", "ForwardAgent"} {
			if _, before := b.Option(key); before && !t.has(s, key) {
				removed = append(removed, key)
			}
		}
		return e.complete(ctx, t, s, added, h.Name, removed)
	})
	if err != nil {
		return nil, err
	}
	p.Names = append(namesOf(b), patterns...)
	return p, nil
}

// unique drops words that are in the list already.
func unique(words []string) []string {
	var out []string
	for _, w := range words {
		if !containsFold(out, w) {
			out = append(out, w)
		}
	}
	return out
}

func (t *text) has(s span, key string) bool {
	return slices.ContainsFunc(t.lines[s.start:s.end], func(l string) bool { k, _ := sshconfig.SplitLine(l); return strings.EqualFold(k, key) })
}

const standardPort = "22"

// fillHost is fill for a host with these names. It writes the standard port only if the
// names would get another one from a pattern.
func (e Editor) fillHost(ctx context.Context, t *text, s span, v Entry, more, names []string) (span, error) {
	if v.Port != standardPort || t.has(s, "Port") {
		return t.fill(s, v, more)
	}
	v.Port = ""
	s, err := t.fill(s, v, more)
	if err != nil {
		return s, err
	}
	r, done, err := e.Resolver.With(t.show(s), e.Path)
	defer done()
	if err != nil {
		return s, err
	}
	hosts := make([]sshconfig.Host, len(names))
	for i, n := range names {
		hosts[i].Name = n
	}
	// An error of ssh comes up again when the change is checked.
	if slices.ContainsFunc(r.ResolveAll(ctx, hosts), func(got sshconfig.Settings) bool { return got.Err == nil && got.Port != standardPort }) {
		s = t.set(s, "Port", standardPort)
	}
	return s, nil
}

// fill sets the options of an entry. more are the further options so far.
func (t *text) fill(s span, v Entry, more []string) (span, error) {
	for _, o := range [][2]string{{"HostName", v.Address}, {"ProxyJump", v.Jump}, {"User", v.User}, {"Port", v.Port}, {"IdentityFile", v.Key}} {
		s = t.set(s, o[0], o[1])
	}
	want, err := splitMore(v.More)
	if err != nil {
		return s, err
	}
	return t.change(s, more, want), nil
}

// change turns the further options of an entry into others.
func (t *text) change(s span, old, want []string) span {
	added := slices.DeleteFunc(slices.Clone(want), func(o string) bool { return slices.Contains(old, o) })
	for _, o := range old {
		if slices.Contains(want, o) {
			continue
		}
		key, _ := sshconfig.SplitLine(o)
		at := slices.IndexFunc(added, func(a string) bool { k, _ := sshconfig.SplitLine(a); return strings.EqualFold(k, key) })
		if at < 0 {
			s = t.remove(s, o)
			continue
		}
		t.replace(t.find(s, o), added[at])
		added = slices.Delete(added, at, at+1)
	}
	for _, o := range added {
		s = t.add(s, o)
	}
	return s
}

var option = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*[ \t=]+\S`)

func splitMore(more string) ([]string, error) {
	var out []string
	for o := range strings.SplitSeq(more, ";") {
		if o = strings.TrimSpace(o); o == "" {
			continue
		}
		key, _ := sshconfig.SplitLine(o)
		if !option.MatchString(o) || containsFold([]string{"host", "match", "include"}, key) {
			return nil, errors.New(i18n.Tf("%q is not an option like ForwardAgent yes", o))
		}
		if containsFold(ownFields, key) && !strings.EqualFold(key, "IdentityFile") { // ssh tries several
			return nil, errors.New(i18n.Tf("%s has a field of its own", key))
		}
		out = append(out, o)
	}
	return out, nil
}

// DeleteHost plans to remove a host from all blocks that name it.
func (e Editor) DeleteHost(ctx context.Context, h sshconfig.Host) (*Plan, error) {
	if users := e.usersOf(h, nil); len(users) > 0 {
		return nil, errors.New(i18n.Tf("%s is the jump host of %s", h.Name, strings.Join(users, ", ")))
	}
	return e.deleteHosts(ctx, []sshconfig.Host{h}, nil)
}

// usersOf lists the hosts behind a jump host, without those in gone.
func (e Editor) usersOf(h sshconfig.Host, gone []sshconfig.Host) []string {
	var users []string
	for i, set := range e.Survey.Settings {
		o := e.Survey.Hosts[i]
		if o.Name == h.Name || slices.ContainsFunc(gone, func(g sshconfig.Host) bool { return g.Name == o.Name }) {
			continue
		}
		if slices.ContainsFunc(sshconfig.JumpHosts(set.ProxyJump), func(j string) bool { return containsFold(h.Names(), j) }) {
			users = append(users, o.Name)
		}
	}
	return users
}

// deleteHosts plans to remove hosts from all blocks that name them. taken sees each block
// before that, and then the comment above a block that goes away goes with it.
func (e Editor) deleteHosts(ctx context.Context, hosts []sshconfig.Host, taken func(file string, t *text, s span)) (*Plan, error) {
	p := &Plan{}
	var blocks []sshconfig.Block
	for _, h := range hosts {
		p.Names = append(p.Names, h.Names()...)
		for _, b := range e.Blocks(h) {
			if !slices.ContainsFunc(blocks, func(o sshconfig.Block) bool { return o.File == b.File && o.Line == b.Line }) {
				blocks = append(blocks, b)
			}
		}
	}
	err := e.changeBlocks(ctx, p, blocks, func(file string, t *text, s span) {
		if taken != nil {
			taken(file, t, s)
		}
		_, words := sshconfig.SplitLine(t.lines[s.start])
		rest := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return sshconfig.IsName(w) && containsFold(p.Names, w) })
		if slices.ContainsFunc(rest, func(w string) bool { return !strings.HasPrefix(w, "!") }) {
			t.setPatterns(s.start, rest)
			return
		}
		if taken != nil {
			s.start = t.withComment(s.start)
		}
		t.deleteBlock(s)
	})
	return p, err
}

// NewPattern plans a new pattern.
func (e Editor) NewPattern(ctx context.Context, v Entry) (*Plan, error) {
	v = v.trim()
	words := strings.Fields(v.Name)
	if err := checkPatterns(words); err != nil {
		return nil, err
	}
	for _, b := range e.Survey.Patterns {
		if !b.Match && slices.Equal(b.Patterns, words) {
			return nil, fail(i18n.T("This pattern exists already."))
		}
	}
	v.Name, v.Address = "", ""
	if err := e.checkValues(v); err != nil {
		return nil, err
	}
	file := e.Survey.Config.IncludedFile(PatternFile)
	if file == "" {
		return nil, ErrNoInclude
	}
	t := &text{lines: []string{"Host " + strings.Join(words, " ")}}
	s, err := t.fill(span{0, 1}, v, nil)
	if err != nil {
		return nil, err
	}
	if s.end == 1 {
		return nil, fail(i18n.T("The pattern does not set anything yet, for example a jump host."))
	}
	p := &Plan{Wide: true}
	return p, e.add(ctx, p, file, t.show(s))
}

// EditPattern plans new values for a pattern.
func (e Editor) EditPattern(ctx context.Context, b sshconfig.Block, v Entry) (*Plan, error) {
	if b.Match {
		return nil, fail(i18n.T("ssc cannot change Match blocks, please use an editor."))
	}
	v = v.trim()
	words := strings.Fields(v.Name)
	if !slices.Equal(words, b.Patterns) {
		if err := checkPatterns(words); err != nil {
			return nil, err
		}
	}
	v.Name, v.Address = "", ""
	if err := e.checkValues(v); err != nil {
		return nil, err
	}
	if fixed, ok := b.Option("HostName"); ok {
		v.Address = fixed // no field for it, so keep it
	}
	p, err := e.change(ctx, b, func(t *text, s span) (span, error) {
		if !slices.Equal(words, b.Patterns) {
			t.setPatterns(s.start, words)
		}
		return t.fill(s, v, t.others(s, ownFields))
	})
	if err != nil {
		return nil, err
	}
	p.Wide = true
	return p, nil
}

// DeletePattern plans to remove a pattern.
func (e Editor) DeletePattern(ctx context.Context, b sshconfig.Block) (*Plan, error) {
	if b.Match {
		return nil, fail(i18n.T("ssc cannot change Match blocks, please use an editor."))
	}
	p, err := e.change(ctx, b, func(t *text, s span) (span, error) {
		t.deleteBlock(s)
		return span{}, nil
	})
	if err != nil {
		return nil, err
	}
	p.Wide = true
	return p, nil
}

// FixPattern plans to replace one word of a Host line by others.
func (e Editor) FixPattern(ctx context.Context, problem sshconfig.Problem, by string) (*Plan, error) {
	for _, b := range e.Survey.Config.Blocks {
		if b.File != problem.File || b.Line != problem.Line {
			continue
		}
		var words []string
		for _, w := range b.Patterns {
			if w == problem.Subject {
				words = append(words, strings.Fields(by)...)
			} else {
				words = append(words, w)
			}
		}
		p, err := e.change(ctx, b, func(t *text, s span) (span, error) {
			t.setPatterns(s.start, words)
			return s, nil
		})
		if err != nil {
			return nil, err
		}
		p.Wide = true
		return p, nil
	}
	return nil, e.changed(problem.File)
}

var address = regexp.MustCompile(`^[A-Za-z0-9_:.-]+$`)

// NewTunnel plans an entry that opens a forward through a host.
func (e Editor) NewTunnel(ctx context.Context, v Tunnel) (*Plan, string, error) {
	v = v.trim()
	at := slices.IndexFunc(e.Survey.Hosts, func(h sshconfig.Host) bool { return containsFold(h.Names(), v.Host) })
	if at < 0 {
		return nil, "", errors.New(i18n.Tf("ssc does not know the host %q", v.Host))
	}
	if err := v.check(); err != nil {
		return nil, "", err
	}
	file := e.Survey.Config.IncludedFile(TunnelFile)
	if file == "" {
		return nil, "", ErrNoInclude
	}
	suffix := v.Listen[strings.LastIndexByte(v.Listen, ':')+1:]
	if v.Kind == sshconfig.DynamicForward {
		suffix = "proxy"
	}
	name := cmp.Or(v.Name, e.Survey.Hosts[at].Name+"-"+suffix)
	for n := 2; v.Name == "" && e.taken(name, nil); n++ {
		name = e.Survey.Hosts[at].Name + "-" + suffix + "-" + strconv.Itoa(n)
	}
	if err := e.checkName(name, nil); err != nil {
		return nil, "", err
	}
	want := e.Survey.Settings[at]
	if want.Err != nil {
		return nil, "", want.Err
	}
	t := &text{lines: []string{
		"Host " + name, "  HostName " + want.HostName, "  " + v.option(),
		// A connection of its own: ssh would leave the port open on a shared one.
		"  ControlMaster no", "  ControlPath none", "  ExitOnForwardFailure yes",
	}}
	s := span{0, len(t.lines)}
	r, done, err := e.Resolver.With(t.show(s), e.Path)
	defer done()
	if err != nil {
		return nil, "", err
	}
	got := r.Resolve(ctx, name)
	if got.Err != nil {
		return nil, "", got.Err
	}
	s = t.copySettings(s, got, want)
	p := &Plan{Names: []string{name}}
	if len(got.Forwards) > 1 {
		// "Match final" also applies the block of the host itself.
		p.Note = i18n.Tf("This also opens the other forwards of %s.", v.Host)
	}
	return p, name, e.add(ctx, p, file, t.show(s))
}

// ReadTunnels returns the forwards that the blocks of a host contain, with the
// block of each. Those from patterns are not among them.
func (e Editor) ReadTunnels(h sshconfig.Host) ([]Tunnel, []sshconfig.Block) {
	var out []Tunnel
	var blocks []sshconfig.Block
	for _, b := range e.Blocks(h) {
		for _, o := range b.Options {
			words := strings.Fields(o.Value)
			for _, k := range []sshconfig.ForwardKind{sshconfig.LocalForward, sshconfig.RemoteForward, sshconfig.DynamicForward} {
				if !strings.EqualFold(o.Key, k.Keyword()) || len(words) == 0 {
					continue
				}
				v := Tunnel{Host: h.Name, Kind: k, Listen: words[0]}
				if len(words) > 1 {
					v.Target = words[1]
				}
				out, blocks = append(out, v), append(blocks, b)
			}
		}
	}
	return out, blocks
}

// EditTunnel plans new values for a forward, or removes it if v is nil. An entry
// that is only there for this forward goes away completely.
func (e Editor) EditTunnel(ctx context.Context, h sshconfig.Host, b sshconfig.Block, old Tunnel, v *Tunnel) (*Plan, error) {
	if list, _ := e.ReadTunnels(h); v == nil && filepath.Base(b.File) == TunnelFile && len(list) == 1 {
		return e.DeleteHost(ctx, h)
	}
	if v != nil {
		*v = v.trim()
		if err := v.check(); err != nil {
			return nil, err
		}
	}
	rename := v != nil && v.Name != "" && v.Name != h.Name && OwnTunnel(b)
	if rename {
		if err := e.checkName(v.Name, h.Names()); err != nil {
			return nil, err
		}
	}
	p, err := e.change(ctx, b, func(t *text, s span) (span, error) {
		for i := s.start + 1; i < s.end; i++ {
			key, args := sshconfig.SplitLine(t.lines[i])
			if !strings.EqualFold(key, old.Kind.Keyword()) || strings.Join(args, " ") != strings.TrimSpace(old.Listen+" "+old.Target) {
				continue
			}
			if v == nil {
				t.delete(i, i+1)
				s.end--
			} else {
				t.replace(i, v.option())
			}
			if !rename {
				return s, nil
			}
			if strings.EqualFold(v.Name, h.Name) {
				t.setPatterns(s.start, []string{v.Name})
				return s, nil
			}
			// The patterns may know the new name, or no longer know it.
			t.setPatterns(s.start, []string{h.Name, v.Name})
			s, err := e.complete(ctx, t, s, []string{v.Name}, h.Name, nil)
			t.setPatterns(s.start, []string{v.Name})
			return s, err
		}
		return s, e.changed(b.File)
	})
	if err != nil {
		return nil, err
	}
	p.Names = namesOf(b)
	if rename {
		p.Names = append([]string{v.Name}, p.Names...)
	}
	return p, nil
}

// OwnTunnel reports whether a block is there only for a tunnel. The name then belongs to
// the tunnel and not to a host.
func OwnTunnel(b sshconfig.Block) bool {
	return filepath.Base(b.File) == TunnelFile && len(b.Patterns) == 1
}

func (v Tunnel) option() string {
	return strings.TrimSpace(v.Kind.Keyword() + " " + v.Listen + " " + v.Target)
}

func (v Tunnel) trim() Tunnel {
	v.Name, v.Host, v.Listen, v.Target = strings.TrimSpace(v.Name), strings.TrimSpace(v.Host), strings.TrimSpace(v.Listen), strings.TrimSpace(v.Target)
	if v.Kind == sshconfig.DynamicForward {
		v.Target = ""
	}
	return v
}

var (
	listen  = regexp.MustCompile(`^(?:(?:[A-Za-z0-9_.*-]+|\[[0-9A-Fa-f:.]+\]):)?([0-9]+)$`)
	service = regexp.MustCompile(`^(?:[A-Za-z0-9_.-]+|\[[0-9A-Fa-f:.]+\]):([0-9]+)$`)
)

func (v Tunnel) check() error {
	if m := listen.FindStringSubmatch(v.Listen); m == nil || !validPort(m[1]) {
		return fail(i18n.T("Please enter a port from 1 to 65535."))
	}
	if v.Kind == sshconfig.DynamicForward {
		return nil
	}
	if m := service.FindStringSubmatch(v.Target); m == nil || !validPort(m[1]) {
		return fail(i18n.T("Please enter the service as name:port, for example localhost:5432."))
	}
	return nil
}

// ShortName suggests a name for an address: its first label, or with the next
// labels behind an underscore if that is taken. An underscore is not allowed in
// real host names, so it is always clear that this is a short name.
func (e Editor) ShortName(addr string) string {
	labels := strings.Split(addr, ".")
	if len(labels) < 2 || strings.Contains(addr, ":") || !strings.ContainsFunc(labels[len(labels)-1], func(r rune) bool { return r < '0' || r > '9' }) {
		return addr
	}
	name := labels[0]
	for n := 2; e.taken(name, nil) && n <= len(labels); n++ {
		name = labels[0] + "_" + strings.Join(labels[1:n], ".")
	}
	return name
}

func (e Editor) taken(name string, except []string) bool {
	if containsFold(except, name) {
		return false
	}
	return slices.ContainsFunc(e.Survey.Hosts, func(h sshconfig.Host) bool { return containsFold(h.Names(), name) })
}

func (v Entry) trim() Entry {
	for _, f := range []*string{&v.Name, &v.Address, &v.Aliases, &v.Jump, &v.User, &v.Port, &v.Key, &v.Domains, &v.More} {
		*f = strings.TrimSpace(*f)
	}
	if strings.EqualFold(v.Jump, "direct") || strings.EqualFold(v.Jump, i18n.T("direct")) {
		v.Jump = Direct
	}
	return v
}

func validName(s string) bool {
	return address.MatchString(s) && s[0] != '-' && sshconfig.IsName(s)
}

func (e Editor) checkName(name string, own []string) error {
	switch {
	case !validName(name):
		return fail(i18n.T("A name can contain letters, digits, dots, hyphens and underscores."))
	case e.taken(name, own):
		return errors.New(i18n.Tf("The name %s exists already.", name))
	}
	return nil
}

func (e Editor) checkEntry(v Entry, own []string) error {
	if !validName(strings.ReplaceAll(v.Address, "%h", "h")) {
		return fail(i18n.T("The address must be a name or an IP address, without spaces."))
	}
	if err := e.checkName(v.Name, own); err != nil {
		return err
	}
	if own == nil && e.taken(v.Address, own) {
		return errors.New(i18n.Tf("The name %s exists already.", v.Address))
	}
	for _, a := range v.aliases() {
		if !validName(a) {
			return errors.New(i18n.Tf("The alias %q must be a name or an IP address.", a))
		}
		if containsFold(own, a) {
			continue
		}
		for i, h := range e.Survey.Hosts {
			if containsFold(own, h.Name) {
				continue
			}
			if containsFold(h.Names(), a) {
				return errors.New(i18n.Tf("%s is already a name of %s.", a, h.Name))
			}
			if strings.EqualFold(e.Survey.Settings[i].HostName, a) {
				return errors.New(i18n.Tf("%s is the address of %s.", a, h.Name))
			}
		}
	}
	return e.checkValues(v)
}

var userName = regexp.MustCompile(`^[^\s"'#;-][^\s"'#;]*$`)

func (e Editor) checkValues(v Entry) error {
	if strings.ContainsFunc(v.User+v.Key+v.More+v.Jump, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return fail(i18n.T("Control characters are not allowed."))
	}
	if v.User != "" && !userName.MatchString(v.User) {
		return fail(i18n.T("The user name contains a character that is not allowed."))
	}
	if v.Port != "" && !validPort(v.Port) {
		return fail(i18n.T("Please enter a port from 1 to 65535."))
	}
	if strings.Contains(v.Key, `"`) {
		return fail(i18n.T("The key file must not contain quotes."))
	}
	if strings.ContainsAny(v.Jump, " \t\"'#") {
		return fail(i18n.T("Several jump hosts are separated by commas, without spaces."))
	}
	for _, j := range sshconfig.JumpHosts(v.Jump) {
		known := slices.ContainsFunc(e.Survey.Bastions, func(b sshconfig.Bastion) bool { return b.Is(j) })
		if !known && !e.taken(j, nil) && !strings.ContainsAny(j, ".:%") {
			return errors.New(i18n.Tf("ssc does not know the jump host %q, create it first", j))
		}
	}
	return nil
}

func validPort(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0 && n < 65536
}

var pattern = regexp.MustCompile(`^!?[A-Za-z0-9_.:*?-]+$`)

func checkPatterns(words []string) error {
	positive, wild := false, false
	for _, w := range words {
		if strings.ContainsAny(w, "[]{}()") {
			return fail(i18n.T("ssh knows only * and ? in patterns, no brackets."))
		}
		if !pattern.MatchString(w) || w[0] == '-' {
			return errors.New(i18n.Tf("The pattern %q contains a character that no host name has.", w))
		}
		if w[0] != '!' {
			positive = true
			wild = wild || strings.ContainsAny(w, "*?")
		}
	}
	switch {
	case len(words) == 0:
		return fail(i18n.T("Please enter a pattern, for example *.example.com."))
	case !positive:
		return fail(i18n.T("Exceptions alone match nothing, add a pattern without !."))
	case !wild:
		return fail(i18n.T("Without * or ? this is a host, please create it as one."))
	}
	return nil
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(o string) bool { return strings.EqualFold(o, s) })
}

const sharedLogin = `  ControlMaster auto
  ControlPath ~/.ssh/cm-%C
  ControlPersist 10m
`

// includeLine is the Include for ssc's files. ssh resolves "~", so the line also
// fits a config that is shared between computers.
func (e Editor) includeLine() string {
	folder := filepath.Dir(e.Path)
	if home, err := sshconfig.HomeDir(); err == nil && folder == filepath.Join(home, ".ssh") {
		return "Include ~/.ssh/config.d/*"
	}
	return "Include " + quote(filepath.ToSlash(folder)+"/config.d/*")
}

// Setup plans what is missing for ssh to read ssc's files, or returns nil if
// everything is in place. Without a config it proposes one.
func (e Editor) Setup(ctx context.Context) (*Plan, error) {
	p := &Plan{Wide: true, Syntax: true}
	if e.Survey == nil {
		body := e.includeLine() + "\n\nHost *\n  ServerAliveInterval 60\n  ServerAliveCountMax 3\n  ConnectTimeout 10\n"
		if runtime.GOOS != "windows" {
			body += sharedLogin
		}
		p.Preview = strings.TrimSuffix(body, "\n")
		p.Changes = []FileChange{{Path: e.Path, after: []byte(body)}}
		return p, nil
	}
	var misplaced []sshconfig.Problem
	for _, problem := range e.Survey.Problems {
		if problem.File == e.Survey.Config.Path && (problem.Kind == sshconfig.IncludeInBlock || problem.Kind == sshconfig.IncludeLate) {
			misplaced = append(misplaced, problem)
		}
	}
	reads := e.Survey.Config.IncludedFile(HostFile) != ""
	if reads && len(misplaced) == 0 {
		return nil, nil
	}
	c, t, err := e.open(ctx, e.Survey.Config.Path)
	if err != nil {
		return nil, err
	}
	var top []string
	slices.SortFunc(misplaced, func(a, b sshconfig.Problem) int { return b.Line - a.Line })
	for _, problem := range misplaced {
		at := problem.Line - 1
		if at < 0 || at >= len(t.lines) {
			return nil, e.changed(c.Path)
		}
		if key, _ := sshconfig.SplitLine(t.lines[at]); !strings.EqualFold(key, "include") {
			return nil, e.changed(c.Path)
		}
		top = append([]string{strings.TrimSpace(t.lines[at])}, top...)
		t.delete(at, at+1)
	}
	if line := e.includeLine(); !reads && !slices.ContainsFunc(top, func(l string) bool { return strings.Contains(l, "config.d/") }) {
		top = append([]string{line}, top...)
	}
	// Behind the comment that opens the file, if an empty line separates it.
	at := 0
	for i, l := range t.lines {
		if strings.TrimSpace(l) == "" {
			at = i + 1
			break
		}
		if !strings.HasPrefix(l, "#") {
			break
		}
	}
	p.Preview = strings.Join(top, "\n")
	t.lines = slices.Insert(t.lines, at, append(top, "")...)
	c.after = t.bytes()
	p.Changes = []FileChange{c}
	return p, nil
}

// Global returns the "Host *" block of config.override, which holds settings
// for a single computer. The path is empty if the config does not include it.
func (e Editor) Global() (string, *sshconfig.Block) {
	path := e.Survey.Config.Included("config.override")
	for _, b := range e.Survey.Config.Blocks {
		if path != "" && filepath.Clean(b.File) == filepath.Clean(path) && !b.Match && slices.Equal(b.Patterns, []string{"*"}) {
			return path, &b
		}
	}
	return path, nil
}

// EditGlobal plans general values in config.override.
func (e Editor) EditGlobal(ctx context.Context, v Entry) (*Plan, error) {
	path, b := e.Global()
	if path == "" {
		return nil, ErrNoInclude
	}
	v.Name = "*"
	if b != nil {
		return e.EditPattern(ctx, *b, v)
	}
	if v = v.trim(); v.Name == "*" {
		v.Address = ""
	}
	if err := e.checkValues(v); err != nil {
		return nil, err
	}
	t := &text{lines: []string{"Host *"}}
	s, err := t.fill(span{0, 1}, v, nil)
	if err != nil {
		return nil, err
	}
	if s.end == 1 {
		return nil, fail(i18n.T("The pattern does not set anything yet, for example a jump host."))
	}
	p := &Plan{Wide: true}
	return p, e.add(ctx, p, path, t.show(s))
}
