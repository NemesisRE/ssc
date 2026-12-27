package sshconfig

import (
	"cmp"
	"context"
	"slices"
	"strings"
)

// Survey is a configuration together with what ssh makes of it.
type Survey struct {
	Config   *Config
	Hosts    []Host
	Settings []Settings // same order as Hosts
	Patterns []Block
	Bastions []Bastion
	Problems []Problem
}

// Bastion is a jump host that the config sends connections through.
type Bastion struct {
	Name     string
	Dest     string // what to pass to ssh, which can include a user and a port
	Settings Settings
	Hosts    int // hosts that use it
}

// Take loads path and resolves every host in it.
func Take(ctx context.Context, path string, r Resolver) (*Survey, error) {
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	s := &Survey{Config: cfg, Hosts: cfg.Hosts(), Patterns: cfg.Patterns()}
	s.Settings = r.ResolveAll(ctx, s.Hosts)
	s.Bastions = s.findBastions(ctx, r)
	s.Problems = append(slices.Clone(cfg.Problems), s.resolveProblems(ctx, r)...)
	s.Problems = append(s.Problems, s.aliasProblems(ctx, r)...)
	slices.SortStableFunc(s.Problems, func(a, b Problem) int { return cmp.Compare(b.Severity, a.Severity) })
	return s, nil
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
	slices.SortFunc(out, func(a, b Bastion) int { return cmp.Compare(a.Dest, b.Dest) })
	targets := make([]Host, len(out))
	for i, b := range out {
		targets[i].Name = b.Dest
	}
	for i, set := range r.ResolveAll(ctx, targets) {
		out[i].Settings = set
	}
	return out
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
	var aliases []Host
	var owner []int
	for i, h := range s.Hosts {
		if s.Settings[i].Err != nil {
			continue
		}
		for _, a := range h.Aliases {
			aliases = append(aliases, Host{Name: a})
			owner = append(owner, i)
		}
	}
	// Where nothing sets a user, ssh takes the local one. That is a normal choice
	// and not worth a warning, so ask ssh for that name without any config.
	local := Resolver{SSH: r.SSH, Config: "none"}.Resolve(ctx, "localhost").User
	var out []Problem
	reported := map[int]bool{}
	for j, set := range r.ResolveAll(ctx, aliases) {
		i := owner[j]
		diff := differences(s.Settings[i], set, local)
		if set.Err != nil || len(diff) == 0 || reported[i] {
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
// out: without a fixed one it always equals the name that was asked for. A user
// counts only if both sides set one, that is, neither is the local user.
func differences(a, b Settings, local string) []string {
	var out []string
	add := func(name string, differ bool) {
		if differ {
			out = append(out, name)
		}
	}
	add("ProxyJump", a.ProxyJump != b.ProxyJump)
	add("ProxyCommand", a.ProxyCommand != b.ProxyCommand)
	add("User", a.User != b.User && a.User != local && b.User != local)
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
