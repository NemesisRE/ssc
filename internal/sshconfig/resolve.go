package sshconfig

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// Settings are the effective values ssh would use for one host.
type Settings struct {
	HostName     string
	User         string
	Port         string
	ProxyJump    string
	ProxyCommand string
	ForwardAgent bool
	ControlPath  string // socket of the shared connection, empty if there is none
	// ControlPersist is how long it stays open without use, in seconds, or yes or no.
	ControlPersist string
	Forwards       []Forward
	// Options has the values of further options that forms offer, by the keyword in
	// lower case.
	Options map[string]string
	Known   Known
	Err     error
}

// Known tells where ssh looks for the host key.
type Known struct {
	Alias        string // HostKeyAlias
	User, Global string // lists of files, separated by spaces
	Hash         bool
	Command      string // KnownHostsCommand
}

// Resolver asks the installed ssh for effective settings.
type Resolver struct {
	SSH    string // the ssh program, "ssh" if empty
	Config string // passed as -F if set; otherwise ssh reads its usual files

	answers *answers // nil to ask ssh every time
}

// answers are the settings that ssh has already given, by the name as typed. Each
// question starts a program, which is most of what reading a config costs.
type answers struct {
	mu     sync.Mutex
	byName map[string]Settings
}

// remembering returns a resolver that asks only once for each name. It is for a
// single reading of the config, which can change afterwards.
func (r Resolver) remembering() Resolver {
	r.answers = &answers{byName: map[string]Settings{}}
	return r
}

// Args returns the arguments for ssh to reach host, after any extra options.
func (r Resolver) Args(host string, extra ...string) []string {
	args := append([]string{}, extra...)
	if r.Config != "" {
		args = append(args, "-F", r.Config)
	}
	return append(args, "--", host)
}

// Program returns the ssh program to run.
func (r Resolver) Program() string {
	if r.SSH == "" {
		return "ssh"
	}
	return r.SSH
}

// Resolve runs `ssh -G`. It opens no connection.
func (r Resolver) Resolve(ctx context.Context, host string) Settings {
	if a := r.answers; a != nil {
		a.mu.Lock()
		set, ok := a.byName[host]
		a.mu.Unlock()
		if ok {
			return set
		}
		r.answers = nil
		set = r.Resolve(ctx, host)
		a.mu.Lock()
		a.byName[host] = set
		a.mu.Unlock()
		return set
	}
	out, err := r.effective(ctx, host)
	if err != nil {
		return Settings{Err: err}
	}
	return parseSettings(out)
}

// Options are all effective options of a host, by the keyword in lower case.
type Options map[string][]string

// First returns the first value of an option, or "".
func (o Options) First(key string) string {
	if len(o[key]) == 0 {
		return ""
	}
	return o[key][0]
}

// Options runs `ssh -G` and returns everything it says.
func (r Resolver) Options(ctx context.Context, host string) (Options, error) {
	text, err := r.effective(ctx, host)
	if err != nil {
		return nil, err
	}
	return ParseOptions(text), nil
}

// ParseOptions reads what `ssh -G` prints.
func ParseOptions(text string) Options {
	out := Options{}
	for line := range strings.Lines(text) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		key = strings.ToLower(key)
		out[key] = append(out[key], value)
	}
	return out
}

// Answer is what ssh says about one name.
type Answer struct {
	Options Options
	Err     error
}

// OptionsOfAll asks for all options of many names, a few at a time.
func (r Resolver) OptionsOfAll(ctx context.Context, names []string) []Answer {
	out := make([]Answer, len(names))
	parallel(len(names), func(i int) { out[i].Options, out[i].Err = r.Options(ctx, names[i]) })
	return out
}

// Differences lists the options that have other values in now. The order counts,
// because ssh tries keys one after the other, but not for forwards.
func (o Options) Differences(now Options) []string {
	keys := slices.Sorted(maps.Keys(o))
	for k := range now {
		if _, ok := o[k]; !ok {
			keys = append(keys, k)
		}
	}
	var out []string
	for _, k := range keys {
		a, b := slices.Clone(o[k]), slices.Clone(now[k])
		if strings.HasSuffix(k, "forward") {
			slices.Sort(a)
			slices.Sort(b)
		}
		if !slices.Equal(a, b) {
			show := func(v []string) string { return cmp.Or(strings.Join(v, ", "), "-") }
			out = append(out, k+": "+show(a)+" → "+show(b))
		}
	}
	return out
}

// errTooSlow is mostly the fault of a command in a Match block.
var errTooSlow = i18n.Error("ssh -G takes too long, maybe because of a Match block with exec")

func (r Resolver) effective(ctx context.Context, host string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, r.Program(), r.Args(host, "-G")...) //nolint:gosec // no shell, host follows "--"
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errTooSlow
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = errors.New(msg)
		}
		return "", err
	}
	return stdout.String(), nil
}

// ResolveAll resolves many hosts, a few at a time, and keeps their order.
func (r Resolver) ResolveAll(ctx context.Context, hosts []Host) []Settings {
	out := make([]Settings, len(hosts))
	parallel(len(hosts), func(i int) { out[i] = r.Resolve(ctx, hosts[i].Name) })
	return out
}

// parallel calls do with the numbers below n, a few at a time.
func parallel(n int, do func(int)) {
	slots := make(chan struct{}, max(8, runtime.NumCPU()))
	var wg sync.WaitGroup
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			do(i)
		})
	}
	wg.Wait()
}

// Known returns where ssh looks for the host key.
func (o Options) Known() Known {
	return Known{
		Alias: o.First("hostkeyalias"), User: o.First("userknownhostsfile"), Global: o.First("globalknownhostsfile"),
		Hash: o.First("hashknownhosts") == "yes", Command: o.First("knownhostscommand"),
	}
}

func parseSettings(s string) Settings {
	out := Settings{Known: ParseOptions(s).Known()}
	for line := range strings.Lines(s) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		key = strings.ToLower(key)
		if f, ok := parseForward(key, value); ok {
			out.Forwards = addForward(out.Forwards, f)
			continue
		}
		if key == "serveraliveinterval" || slices.ContainsFunc(YesNo, func(o string) bool { return strings.EqualFold(o, key) }) {
			if out.Options == nil {
				out.Options = map[string]string{}
			}
			// ssh -G prints some options in these words, and reads both.
			out.Options[key] = cmp.Or(map[string]string{"true": "yes", "false": "no"}[value], value)
		}
		switch key {
		case "hostname":
			out.HostName = value
		case "user":
			out.User = value
		case "port":
			out.Port = value
		case "proxyjump":
			out.ProxyJump = value
		case "proxycommand":
			out.ProxyCommand = value
		case "forwardagent":
			out.ForwardAgent = value != "no"
		case "controlpath":
			if value != "none" {
				out.ControlPath = value
			}
		case "controlpersist":
			out.ControlPersist = value
		}
	}
	return out
}
