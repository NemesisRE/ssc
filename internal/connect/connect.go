// Package connect starts ssh so that ssc learns which hosts were reached.
//
// ssh runs a LocalCommand once the login has worked, so a refused login or a
// host that does not answer leaves no trace. The exit code cannot tell: 255
// stands for an error of ssh, but the remote command can return it as well.
package connect

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
)

// ConnectedCommand is what ssh starts after the login. It is not for users.
const ConnectedCommand = "internal-connected"

// The name of the host and its config reach that command by the environment: a
// host name must never become part of a command line.
const (
	hostVariable   = "SSC_CONNECTED_HOST"
	configVariable = "SSC_CONNECTED_CONFIG"
)

// Command returns the ssh program, its arguments and its environment for a call
// with args. If anything is unclear, that is the call as it is. kitten is the program
// of kitty that starts ssh for a shell instead, or empty, see Kitten.
func Command(ctx context.Context, self, kitten string, args []string) (program string, argv, env []string, err error) {
	return command(ctx, self, kitten, args, true)
}

// Quiet is Command for calls that nobody sees. They are no connection of the user, so ssc
// does not note them.
func Quiet(ctx context.Context, self string, args []string) (program string, argv, env []string, err error) {
	return command(ctx, self, "", args, false)
}

func command(ctx context.Context, self, kitten string, args []string, note bool) (program string, argv, env []string, err error) {
	if program, err = find(self); err != nil {
		return "", nil, nil, err
	}
	extra, vars, o := options(ctx, program, self, args, note)
	argv, env = slices.Concat(extra, args), append(os.Environ(), vars...)
	if kitten != "" && o != nil && !parse(args).noShell && opensShell(o) {
		return kitten, slices.Concat([]string{"ssh"}, asConfigured(o), argv), env, nil
	}
	return program, argv, env, nil
}

// find looks for the real ssh. A link from ssh to ssc must not start ssc again.
func find(self string) (string, error) {
	program, err := exec.LookPath("ssh")
	if err != nil {
		return "", err
	}
	if a, err := os.Stat(program); err == nil {
		if b, err := os.Stat(self); err == nil && os.SameFile(a, b) {
			return "", i18n.Error("the ssh in PATH is ssc itself")
		}
	}
	return program, nil
}

func options(ctx context.Context, program, self string, args []string, note bool) (extra, vars []string, o sshconfig.Options) {
	call := parse(args)
	if call.host == "" || call.special {
		return nil, nil, nil
	}
	// All arguments go along, so that ssh evaluates its config as in the real call.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, append([]string{"-G"}, args...)...).Output() //nolint:gosec // the user's own call
	if err != nil {
		return nil, nil, nil // ssh will say what is wrong
	}
	o = sshconfig.ParseOptions(string(out))

	m := control.New(sshconfig.Resolver{SSH: program, Config: call.config})
	m.Self = self
	if !call.proxy {
		extra = append(m.Via(ctx, sshconfig.Settings{ProxyJump: o.First("proxyjump")}), m.Share(ctx, o)...)
	}
	path := o.First("controlpath")
	if m.Children && path != "" && path != "none" {
		// The ssh of Windows takes any ControlPath for a shared connection, without looking,
		// and then waits forever.
		extra = append(extra, "-o", "ControlPath=none")
	}
	if !note {
		return extra, nil, o
	}
	if o.First("permitlocalcommand") == "yes" && o.First("localcommand") != "" && o.First("localcommand") != "none" {
		return extra, nil, o // the user's own command matters more
	}
	config := call.config
	if config == "" {
		if config, err = sshconfig.DefaultPath(); err != nil {
			return extra, nil, o
		}
	} else if config, err = filepath.Abs(config); err != nil {
		return extra, nil, o
	}
	host := hostOf(call.host)
	if path != "" && path != "none" && m.Alive(ctx, call.host, path) {
		// Over a connection that is open already, ssh runs no LocalCommand.
		record(config, host)
		return extra, nil, o
	}
	return append(extra, "-o", "PermitLocalCommand=yes", "-o", "LocalCommand="+strings.ReplaceAll(quote(self), "%", "%%")+" "+ConnectedCommand),
		[]string{hostVariable + "=" + host, configVariable + "=" + config}, o
}

// Connected notes the connection that ssh has just made.
func Connected() {
	if host := os.Getenv(hostVariable); host != "" {
		record(os.Getenv(configVariable), host)
	}
}

// CheckNetwork checks whether any network required by the target host (directly or
// through ProxyJump) is disconnected and returns a warning message, or "".
func CheckNetwork(ctx context.Context, program string, args []string, cat network.Catalog, checker network.Checker) string {
	call := parse(args)
	if call.host == "" || call.special || len(cat.HostNetworks) == 0 {
		return ""
	}
	resolve := func(ask []string) (sshconfig.Options, bool) {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(rctx, program, append([]string{"-G"}, ask...)...).Output() //nolint:gosec // the user's own call
		if err != nil {
			return nil, false
		}
		return sshconfig.ParseOptions(string(out)), true
	}
	o, ok := resolve(args)
	if !ok {
		return ""
	}
	target := hostOf(call.host)
	namesOf := allNames(call.config)
	names := namesOf(target, o.First("hostname"))
	hop := func(name string) ([]string, string, bool) {
		ask := []string{"--", name}
		if call.config != "" {
			ask = append([]string{"-F", call.config}, ask...)
		}
		ho, ok := resolve(ask)
		if !ok {
			return nil, "", false
		}
		return namesOf(name, ho.First("hostname")), ho.First("proxyjump"), true
	}
	for _, req := range cat.Require(names, o.First("proxyjump"), hop) {
		if !req.Defined {
			continue
		}
		if checker.Check(ctx, req.Network).State != network.Up {
			if req.Via != "" {
				return i18n.Tf("%s needs the network %s (via %s), which is not connected", target, req.Name, req.Via)
			}
			return i18n.Tf("%s needs the network %s, which is not connected", target, req.Name)
		}
	}
	return ""
}

// allNames finds the other names of a host in the config. ssh does not tell them, but the
// network may be known under one of them.
func allNames(config string) func(name, address string) []string {
	if config == "" {
		config, _ = sshconfig.DefaultPath()
	}
	var hosts []sshconfig.Host
	if c, err := sshconfig.Load(config); err == nil {
		hosts = c.Hosts()
	}
	return func(name, address string) []string {
		out := []string{name}
		add := func(n string) {
			if n != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, n) }) {
				out = append(out, n)
			}
		}
		for _, h := range hosts {
			if names := h.Names(); slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) }) {
				for _, n := range names {
					add(n)
				}
			}
		}
		add(address)
		return out
	}
}

// record never fails aloud: the connection is what counts.
func record(config, host string) {
	if file, err := state.ConnectionsPath(); err == nil {
		_ = state.AddConnection(file, config, host, time.Now())
	}
}

var plainPath = regexp.MustCompile(`^[A-Za-z0-9_./+@:-]+$`)

// quote protects a path from the user's shell, which runs the LocalCommand. Not
// every shell runs a quoted name, so a path that needs no quotes gets none.
func quote(path string) string {
	switch {
	case runtime.GOOS == "windows":
		return `"` + path + `"`
	case plainPath.MatchString(path):
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

type call struct {
	host    string // as typed, with the user
	config  string // the value of -F
	proxy   bool   // the call says itself which way to take
	special bool   // it opens no session, for example ssh -O exit
	noShell bool   // it asks for a command, or only for a connection
	open    byte   // the last option, if its value is still missing
	ended   bool   // no more options after --
}

// Place is where a call with these arguments goes on, for the completion.
type Place struct {
	Host, Config string // what was given already
	Option       byte   // whose value comes next
	Ended        bool   // there can be no more options
}

// At returns the place behind args.
func At(args []string) Place {
	c := parse(args)
	return Place{Host: c.host, Config: c.config, Option: c.open, Ended: c.ended}
}

// parse reads arguments as ssh does: options can stand together (-4vA), have
// their value attached (-p22) or in the next argument, and follow the host.
func parse(args []string) call {
	const withValue = "BbcDEeFIiJLlmOoPpQRSWw"
	var c call
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			c.ended = true
			if c.host == "" && i+1 < len(args) {
				c.host = args[i+1]
				i++
			}
			c.noShell = c.noShell || i+1 < len(args)
			return c
		}
		if len(a) < 2 || a[0] != '-' {
			if c.host != "" {
				c.noShell = true
				return c // the remote command
			}
			c.host = a
			continue
		}
		for j := 1; j < len(a); j++ {
			letter := a[j]
			value := ""
			takes := strings.IndexByte(withValue, letter) >= 0
			if takes {
				if value = a[j+1:]; value == "" && i+1 < len(args) {
					i++
					value = args[i]
				} else if value == "" {
					c.open = letter
				}
			}
			switch letter {
			case 'F':
				c.config = value
			case 'J':
				c.proxy = true
			case 'o':
				key := strings.ToLower(strings.TrimSpace(value))
				c.proxy = c.proxy || strings.HasPrefix(key, "proxy")
			case 'G', 'O', 'Q', 'V', 'W':
				c.special = true
			case 'N', 'T', 'f', 'n', 's':
				c.noShell = true
			}
			if takes {
				break
			}
		}
	}
	return c
}

// hostOf returns the name in [user@]host or ssh://[user@]host[:port].
func hostOf(dest string) string {
	name, uri := strings.CutPrefix(dest, "ssh://")
	name = name[strings.LastIndexByte(name, '@')+1:]
	if uri {
		name = strings.TrimSuffix(name, "/")
		if i := strings.LastIndexByte(name, ':'); i >= 0 && !strings.HasSuffix(name, "]") {
			name = name[:i]
		}
	}
	return strings.Trim(name, "[]")
}
