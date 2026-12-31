package sshconfig

import (
	"context"
	"errors"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// ssh matches patterns against the name as typed, so a short name misses what
// "Host *.example.com" says about its host. A "Match final" anywhere in the
// config makes ssh read it a second time with the HostName. That pass only fills
// in what is not set yet, so values of the short name itself still win.

// ShortNameFile is the file that ssc creates in a folder the config includes.
const ShortNameFile = "zz-ssc.conf"

// ShortNameText is its content.
const ShortNameText = `# Created by ssc. Delete this file to undo it.
#
# Makes ssh read the config a second time with the HostName. A short name then
# also gets the settings of patterns that match its full name, such as
# "Host *.example.com". Values that are set for the short name itself win.
Match final all
`

// ShortNames tells what a second pass would change.
type ShortNames struct {
	Changes []Change
	Loops   []string // jump hosts that would then lead back to themselves
	File    string   // where ssc can turn it on, empty if no Include fits
}

// Change is a host that would get other settings.
type Change struct {
	Name    string
	Options []string // such as "User admin"
}

// checkShortNames compares the settings of all hosts with those of a second
// pass. It returns nil if there is nothing to gain, and always a resolver for
// the config with a second pass and a function that removes its temporary file.
func (s *Survey) checkShortNames(ctx context.Context, r Resolver) (*ShortNames, Resolver, func(), error) {
	if s.Config.finalPass {
		return nil, r, func() {}, nil
	}
	file, err := wrap("", s.Config.Path, r.Config == "", "Match final all\n")
	if err != nil {
		return nil, r, func() {}, err
	}
	twice := Resolver{SSH: r.SSH, Config: file}.remembering()
	done := func() { _ = os.Remove(file) }

	var hosts []Host
	var before []Settings
	for i, h := range s.Hosts {
		if set := s.Settings[i]; set.Err == nil && !strings.EqualFold(set.HostName, h.Name) && !isAddress(set.HostName) {
			hosts, before = append(hosts, h), append(before, set)
		}
	}
	out := &ShortNames{File: s.Config.IncludedFile(ShortNameFile)}
	after := twice.ResolveAll(ctx, hosts)
	for i, set := range after {
		if set.Err != nil {
			continue // an ssh without "Match final"
		}
		if options := changedOptions(before[i], set); len(options) > 0 {
			out.Changes = append(out.Changes, Change{Name: hosts[i].Name, Options: options})
		}
	}
	if len(out.Changes) == 0 {
		return nil, twice, done, nil
	}
	settings := slices.Clone(s.Settings)
	for i, h := range s.Hosts {
		if at := slices.IndexFunc(hosts, func(o Host) bool { return o.Name == h.Name }); at >= 0 {
			settings[i] = after[at]
		}
	}
	known := s.jumpLoops(ctx, r, s.Settings)
	for _, name := range s.jumpLoops(ctx, twice, settings) {
		if !slices.Contains(known, name) {
			out.Loops = append(out.Loops, name)
		}
	}
	return out, twice, done, nil
}

func isAddress(name string) bool {
	_, err := netip.ParseAddr(name)
	return err == nil
}

// With returns a resolver for the config with an additional block in front of it,
// and a function that removes its temporary file.
func (r Resolver) With(block, path string) (Resolver, func(), error) {
	file, err := wrap(block+"\nMatch all\n", path, r.Config == "", "")
	if err != nil {
		return r, func() {}, err
	}
	return Resolver{SSH: r.SSH, Config: file}, func() { _ = os.Remove(file) }, nil
}

// wrap writes a config that includes path between two other texts. Because -F
// turns the system-wide file off, that has to be included as well.
func wrap(before, path string, system bool, after string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	text := before + "Include \"" + filepath.ToSlash(path) + "\"\n"
	if system {
		file := "/etc/ssh/ssh_config"
		if runtime.GOOS == "windows" {
			file = filepath.ToSlash(filepath.Join(os.Getenv("ProgramData"), "ssh", "ssh_config"))
		}
		text += "Include \"" + file + "\"\n"
	}
	f, err := os.CreateTemp("", "ssc-*.conf")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(text + after)
	if err := errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// changedOptions lists the settings of b that a does not have.
func changedOptions(a, b Settings) []string {
	agent := map[bool]string{true: "yes", false: "no"}
	values := map[string]string{
		"ProxyJump": b.ProxyJump, "ProxyCommand": b.ProxyCommand, "User": b.User,
		"Port": b.Port, "ForwardAgent": agent[b.ForwardAgent],
	}
	var out []string
	for _, name := range differences(a, b) {
		out = append(out, strings.TrimSpace(name+" "+values[name]))
	}
	return out
}

// jumpLoops returns the hosts and jump hosts that ssh can only reach through
// themselves. ssh notices that only in simple cases. In all others it starts
// itself again and again until it is stopped. of are the settings of the hosts.
func (s *Survey) jumpLoops(ctx context.Context, r Resolver, of []Settings) []string {
	settings := map[string]Settings{}
	for i, h := range s.Hosts {
		settings[strings.ToLower(h.Name)] = of[i]
	}
	resolve := func(names []string) {
		var todo []Host
		for _, n := range names {
			if _, ok := settings[strings.ToLower(n)]; !ok {
				settings[strings.ToLower(n)] = Settings{}
				todo = append(todo, Host{Name: n})
			}
		}
		for i, set := range r.ResolveAll(ctx, todo) {
			settings[strings.ToLower(todo[i].Name)] = set
		}
	}
	// Only a jump host can be part of a loop.
	var jumps []string
	for next := settings; ; {
		var found []string
		for _, set := range next {
			for _, hop := range JumpHosts(set.ProxyJump) {
				if set.Err == nil && !strings.Contains(hop, "%") && !containsFold(jumps, hop) {
					jumps = append(jumps, hop)
					found = append(found, hop)
				}
			}
		}
		if len(found) == 0 {
			break
		}
		resolve(found)
		next = map[string]Settings{}
		for _, n := range found {
			next[n] = settings[strings.ToLower(n)]
		}
	}
	slices.Sort(jumps)

	at := func(name string) string {
		set := settings[strings.ToLower(name)]
		return strings.ToLower(set.HostName) + ":" + set.Port
	}
	var out, places []string
	for _, start := range jumps {
		seen := map[string]bool{}
		var leadsBack func(name string) bool
		leadsBack = func(name string) bool {
			for _, hop := range JumpHosts(settings[strings.ToLower(name)].ProxyJump) {
				place := at(hop)
				if place == at(start) {
					return true
				}
				if !seen[place] {
					seen[place] = true
					if leadsBack(hop) {
						return true
					}
				}
			}
			return false
		}
		if settings[strings.ToLower(start)].Err == nil && !slices.Contains(places, at(start)) && leadsBack(start) {
			out, places = append(out, start), append(places, at(start))
		}
	}
	return out
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(v, s) })
}

// IncludedFile returns the path for a new file of ssc: in a folder next to the
// main file that is included as a whole, such as ~/.ssh/config.d/*. It returns
// "" if there is none, because ssh would not read the file.
func (c *Config) IncludedFile(name string) string {
	main, err := filepath.Abs(filepath.Dir(c.Path))
	if err != nil {
		return ""
	}
	for _, pattern := range c.includes {
		pattern = filepath.FromSlash(pattern) // Windows accepts both
		file := filepath.Join(filepath.Dir(pattern), name)
		if ok, err := filepath.Match(pattern, file); err != nil || !ok {
			continue
		}
		inside, err := filepath.Rel(main, file)
		if err != nil || !filepath.IsLocal(inside) {
			continue
		}
		if !strings.ContainsAny(filepath.Dir(inside), "*?[") {
			return file
		}
	}
	return ""
}

// Enable creates the file. It never replaces one that exists.
func (n *ShortNames) Enable() error {
	if n.File == "" || len(n.Loops) > 0 {
		return fs.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(n.File), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(n.File, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(ShortNameText)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(n.File)
	}
	return err
}

// Included returns the path of a file that an Include names directly and that
// always applies, or "".
func (c *Config) Included(name string) string {
	for _, pattern := range c.includes {
		clean := filepath.Clean(filepath.FromSlash(pattern))
		if filepath.Base(clean) == name {
			return clean
		}
	}
	return ""
}
