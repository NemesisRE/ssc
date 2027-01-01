package sshconfig

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/natural"
)

// Survey is a configuration together with what ssh makes of it.
type Survey struct {
	Config   *Config
	Hosts    []Host
	Settings []Settings // same order as Hosts
	Patterns []Block
	Bastions []Bastion
	Problems []Problem

	ShortNames *ShortNames // nil if short names already work like full names
}

// BastionFile is the file in which ssc creates jump hosts.
const BastionFile = "00-ssc-bastions.conf"

// ssc writes a file for each shared list, and nothing else goes there. ssh takes
// the first value it finds and reads files in alphabetical order: these come after
// all others but ShortNameFile, so that the user's own hosts and patterns win.
const listFilePrefix = "zz-ssc-shared-"

// The tunnels of a list have a file that ssh reads first, because they need a
// connection of their own even if the user's patterns share connections. Each entry
// only has the name of its tunnel, so nothing of the user changes.
const listTunnelPrefix = "00-ssc-shared-"

// ListFile names the file of a list. Its place in the settings comes first, since
// the first list wins.
func ListFile(place int, kind, name string) string {
	return fmt.Sprintf("%s%02d-%s-%s.conf", listFilePrefix, place, kind, name)
}

// ListTunnelFile names the file with the tunnels of a list.
func ListTunnelFile(place int, kind, name string) string {
	return listTunnelPrefix + strings.TrimPrefix(ListFile(place, kind, name), listFilePrefix)
}

// IsListFile reports whether ssc has created a file from a shared list.
func IsListFile(path string) bool {
	name := filepath.Base(path)
	return strings.HasSuffix(name, ".conf") &&
		(strings.HasPrefix(name, listFilePrefix) || strings.HasPrefix(name, listTunnelPrefix))
}

// OfListHost reports whether a block holds the values of a single host from a
// list. It is a Match block, but nothing that a user would call a pattern.
func (b Block) OfListHost() bool {
	return b.Match && IsListFile(b.File) && slices.Contains(b.Patterns, "originalhost")
}

// Bastion is a jump host that the config sends connections through.
type Bastion struct {
	Name     string
	Dest     string // what to pass to ssh, which can include a user and a port
	Settings Settings
	Hosts    int // hosts that use it
	// Others are more ways in which the config names it, such as its full name.
	Others []string
}

// Names returns all of them, Name first.
func (b Bastion) Names() []string {
	out := []string{b.Name}
	for _, n := range append([]string{b.Dest}, b.Others...) {
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, n) }) {
			out = append(out, n)
		}
	}
	return out
}

// Is reports whether a ProxyJump or a host with this name means the jump host.
func (b Bastion) Is(name string) bool {
	return name != "" && slices.ContainsFunc(b.Names(), func(n string) bool { return strings.EqualFold(n, name) })
}

// Take loads path and resolves every host in it.
func Take(ctx context.Context, path string, r Resolver) (*Survey, error) {
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	r = r.remembering()
	hosts, twice := cfg.findHosts()
	s := &Survey{Config: cfg, Hosts: hosts, Patterns: cfg.Patterns()}
	start := time.Now()
	s.Settings = r.ResolveAll(ctx, s.Hosts)
	took := time.Since(start)
	s.Bastions = s.findBastions(ctx, r)
	s.Problems = append(slices.Concat(cfg.Problems, twice), s.resolveProblems(ctx, r)...)
	if took > slowRead {
		s.Problems = append(s.Problems, cfg.execProblems()...)
	}
	short, second, done, err := s.checkShortNames(ctx, r)
	defer done()
	if err != nil {
		return nil, err
	}
	for _, name := range s.jumpLoops(ctx, r, s.Settings) {
		file, line := s.whereJump(name)
		s.Problems = append(s.Problems, Problem{Kind: JumpLoop, Severity: Error, File: cmp.Or(file, path), Line: line, Subject: name})
	}
	if s.ShortNames = short; short != nil {
		p := Problem{Kind: ShortNamesDiffer, Severity: Warning, File: path, Suggestions: short.Loops}
		names := make([]string, 0, len(short.Changes))
		for _, c := range short.Changes {
			names = append(names, c.Name)
		}
		p.Subject = strings.Join(names, ", ")
		s.Problems = append(s.Problems, p)
	}
	// Only what a second pass does not solve is worth a warning for each host.
	s.Problems = append(s.Problems, s.aliasProblems(ctx, second)...)
	slices.SortStableFunc(s.Problems, func(a, b Problem) int { return cmp.Compare(b.Severity, a.Severity) })
	return s, nil
}

// slowRead is how long ssh may take for all hosts before the commands of Match blocks are
// worth a warning.
var slowRead = 2 * time.Second

// execProblems reports the Match blocks with a command that ssh runs whatever the host is. It
// reads the conditions in their order and stops at the first one that does not fit.
func (c *Config) execProblems() []Problem {
	var out []Problem
	for _, b := range c.Blocks {
		if !b.Match {
			continue
		}
		for i := 0; i < len(b.Patterns); i++ {
			word, _, attached := strings.Cut(strings.ToLower(b.Patterns[i]), "=")
			if word == "host" || word == "originalhost" {
				break
			}
			if word == "exec" || word == "!exec" {
				out = append(out, Problem{Kind: SlowExec, Severity: Warning, File: b.File, Line: b.Line, Subject: b.Title()})
				break
			}
			if !attached && !slices.Contains([]string{"all", "canonical", "final", "!canonical", "!final"}, word) {
				i++ // its value
			}
		}
	}
	return out
}

// whereJump returns the entry of a jump host, or else what sends connections through it.
func (s *Survey) whereJump(name string) (file string, line int) {
	for _, h := range s.Hosts {
		if slices.ContainsFunc(h.Names(), func(n string) bool { return strings.EqualFold(n, name) }) {
			return h.File, h.Line
		}
	}
	for _, b := range s.Config.Blocks {
		if jump, ok := b.Option("ProxyJump"); ok && slices.ContainsFunc(JumpHosts(jump), func(n string) bool { return strings.EqualFold(n, name) }) {
			return b.File, b.Line
		}
	}
	return "", 0
}

// findBastions collects the first hop of every ProxyJump, from the hosts and
// from patterns that match none of them yet. Further hops of a chain can only
// be reached through the first one, so ssh has to open them itself.
func (s *Survey) findBastions(ctx context.Context, r Resolver) []Bastion {
	var out []Bastion
	add := func(proxyJump string, hosts int) {
		dest := FirstHop(proxyJump)
		if dest == "" {
			return
		}
		for i := range out {
			if strings.EqualFold(out[i].Dest, dest) {
				out[i].Hosts += hosts
				return
			}
		}
		out = append(out, Bastion{Name: JumpHosts(proxyJump)[0], Dest: dest, Hosts: hosts})
	}
	for _, set := range s.Settings {
		add(set.ProxyJump, 1)
	}
	for _, b := range s.Config.Blocks {
		if jump, ok := b.Option("ProxyJump"); ok && !strings.Contains(jump, "%") {
			add(jump, 0)
		}
	}
	for _, h := range s.Hosts { // new ones that nothing uses yet
		if filepath.Base(h.File) == BastionFile {
			add(h.Name, 0)
		}
	}
	slices.SortFunc(out, func(a, b Bastion) int { return natural.Compare(a.Dest, b.Dest) })
	targets := make([]Host, len(out))
	for i, b := range out {
		targets[i].Name = b.Dest
	}
	for i, set := range r.ResolveAll(ctx, targets) {
		out[i].Settings = set
	}
	return joinBastions(out)
}

// joinBastions makes one of the entries that lead to the same place in the same way, such
// as a short name from a Host block and the full name from a ProxyJump.
func joinBastions(list []Bastion) []Bastion {
	var out []Bastion
	for _, b := range list {
		at := slices.IndexFunc(out, func(o Bastion) bool { return o.same(b) })
		if at < 0 {
			out = append(out, b)
			continue
		}
		o := &out[at]
		o.Others = append(o.Names(), b.Names()...)
		if shorter(b.Name, o.Name) {
			o.Name = b.Name
		}
		if b.Hosts > o.Hosts { // what the hosts use decides about the socket
			o.Dest, o.Settings = b.Dest, b.Settings
		}
		o.Hosts += b.Hosts
	}
	return out
}

func (b Bastion) same(o Bastion) bool {
	s, t := b.Settings, o.Settings
	return s.Err == nil && t.Err == nil && s.HostName != "" && strings.EqualFold(s.HostName, t.HostName) &&
		s.Port == t.Port && s.User == t.User && s.ProxyJump == t.ProxyJump && s.ProxyCommand == t.ProxyCommand &&
		// With two sockets, both logins are needed if hosts use both names.
		(s.ControlPath == t.ControlPath || b.Hosts == 0 || o.Hosts == 0)
}

// shorter prefers what a person would type. An address is no name.
func shorter(a, b string) bool {
	if ipA, ipB := net.ParseIP(a) != nil, net.ParseIP(b) != nil; ipA != ipB {
		return ipB
	}
	return len(a) < len(b)
}

// FirstHop returns the first jump host in a form that ssh accepts as a
// destination, or "" without a jump host.
func FirstHop(proxyJump string) string {
	if len(JumpHosts(proxyJump)) == 0 {
		return ""
	}
	hop, _, _ := strings.Cut(proxyJump, ",")
	hop = strings.TrimSpace(hop)
	if !strings.HasPrefix(hop, "ssh://") && hop != JumpHosts(hop)[0] {
		hop = "ssh://" + hop
	}
	return hop
}

// resolveProblems reports hosts and jump hosts that ssh rejects. The same
// broken line breaks every host, so each message is reported once.
func (s *Survey) resolveProblems(ctx context.Context, r Resolver) []Problem {
	var out []Problem
	seen := map[string]bool{}
	report := func(h Host, err error) {
		if err == nil || seen[err.Error()] {
			return
		}
		seen[err.Error()] = true
		out = append(out, Problem{
			Kind: ResolveFailed, Severity: Error, File: h.File, Line: h.Line,
			Subject: h.Name, Detail: err.Error(),
		})
	}
	known := map[string]bool{}
	for i, h := range s.Hosts {
		for _, n := range h.Names() {
			known[strings.ToLower(n)] = true
		}
		report(h, s.Settings[i].Err)
	}
	for i, h := range s.Hosts {
		for _, jump := range JumpHosts(s.Settings[i].ProxyJump) {
			if key := strings.ToLower(jump); !known[key] {
				known[key] = true
				report(Host{Name: jump, File: h.File, Line: h.Line}, r.Resolve(ctx, jump).Err)
			}
		}
	}
	return out
}

// aliasProblems reports hosts that ssh reaches differently depending on which
// of their names is used. ssh matches patterns against the name as typed, so
// "Host *.example.com" does not apply to the short name of the same host.
func (s *Survey) aliasProblems(ctx context.Context, r Resolver) []Problem {
	var aliases, hosts []Host
	var owner []int
	for i, h := range s.Hosts {
		if s.Settings[i].Err != nil {
			continue
		}
		for _, a := range h.Aliases {
			aliases = append(aliases, Host{Name: a})
			hosts = append(hosts, h)
			owner = append(owner, i)
		}
	}
	first := r.ResolveAll(ctx, hosts)
	var out []Problem
	reported := map[int]bool{}
	for j, set := range r.ResolveAll(ctx, aliases) {
		i := owner[j]
		diff := differences(first[j], set)
		if first[j].Err != nil || set.Err != nil || len(diff) == 0 || reported[i] {
			continue
		}
		reported[i] = true
		h := s.Hosts[i]
		out = append(out, Problem{
			Kind: AliasDiffers, Severity: Warning, File: h.File, Line: h.Line,
			Subject: h.Name, Detail: aliases[j].Name, Suggestions: diff,
		})
	}
	return out
}

// differences names the directives in which a and b differ. HostName is left
// out: without a fixed one it always equals the name that was asked for.
func differences(a, b Settings) []string {
	var out []string
	add := func(name string, differ bool) {
		if differ {
			out = append(out, name)
		}
	}
	add("ProxyJump", a.ProxyJump != b.ProxyJump)
	add("ProxyCommand", a.ProxyCommand != b.ProxyCommand)
	add("User", a.User != b.User)
	add("Port", a.Port != b.Port)
	add("ForwardAgent", a.ForwardAgent != b.ForwardAgent)
	return out
}

// JumpHosts returns the host names of a ProxyJump value.
func JumpHosts(proxyJump string) []string {
	if proxyJump == "" || strings.EqualFold(proxyJump, "none") {
		return nil
	}
	var out []string
	for hop := range strings.SplitSeq(proxyJump, ",") {
		hop = strings.TrimPrefix(strings.TrimSpace(hop), "ssh://")
		if i := strings.LastIndexByte(hop, '@'); i >= 0 {
			hop = hop[i+1:]
		}
		if rest, ok := strings.CutPrefix(hop, "["); ok {
			hop, _, _ = strings.Cut(rest, "]")
		} else if strings.Count(hop, ":") == 1 {
			hop, _, _ = strings.Cut(hop, ":")
		}
		if hop != "" {
			out = append(out, hop)
		}
	}
	return out
}

// Clean replaces control characters, so that a value from a file can never
// move the cursor or change the terminal.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return '\ufffd'
		}
		return r
	}, s)
}
