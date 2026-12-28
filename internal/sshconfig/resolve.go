package sshconfig

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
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
	Forwards     []Forward
	// Options has the values of further options that forms offer, by the keyword in
	// lower case.
	Options map[string]string
	Err     error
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

func (r Resolver) effective(ctx context.Context, host string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, r.Program(), r.Args(host, "-G")...) //nolint:gosec // no shell, host follows "--"
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = errors.New(msg)
		}
		return "", err
	}
	return stdout.String(), nil
}

// ResolveAll resolves many hosts, a few at a time, and keeps their order.
func (r Resolver) ResolveAll(ctx context.Context, hosts []Host) []Settings {
	workers := max(8, runtime.NumCPU())
	out := make([]Settings, len(hosts))
	slots := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, h := range hosts {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			out[i] = r.Resolve(ctx, h.Name)
		})
	}
	wg.Wait()
	return out
}

func parseSettings(s string) Settings {
	var out Settings
	for line := range strings.Lines(s) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		key = strings.ToLower(key)
		if f, ok := parseForward(key, value); ok {
			out.Forwards = addForward(out.Forwards, f)
			continue
		}
		switch key {
		case "forwardagent", "compression", "identitiesonly", "serveraliveinterval":
			if out.Options == nil {
				out.Options = map[string]string{}
			}
			out.Options[key] = value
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
		}
	}
	return out
}
