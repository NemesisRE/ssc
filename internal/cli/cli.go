// Package cli is ssc's command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"regexp"
	"strings"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/hold"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tui"
)

// Exit codes.
const (
	exitOK       = 0
	exitProblems = 1 // the SSH config has errors
	exitFailure  = 2
)

// Run executes ssc and returns the exit code.
func Run(ctx context.Context, version string, args []string, stdout, stderr io.Writer) int {
	sshconfig.PreferNativeSSH()
	flags := flag.NewFlagSet("ssc", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var set settable
	flags.StringVar(&set.config, "F", "", "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			settings()
			usage(stdout)
			return exitOK
		}
		settings()
		return fail(stderr, wrongFlag(err))
	}

	own := settings()

	name, rest := flags.Arg(0), flags.Args()
	if c, ok := find(name); ok && name != "ssh" { // whose options are for the real ssh
		var err error
		if rest, err = c.parse(rest[1:], &set); errors.Is(err, flag.ErrHelp) {
			c.help(stdout)
			return exitOK
		} else if err != nil {
			return fail(stderr, wrongFlag(err))
		}
		if most := c.most(); most >= 0 && len(rest) > most {
			return fail(stderr, errors.New(i18n.Tf("unexpected argument %q", rest[most])))
		}
	}

	path := set.config
	if path == "" {
		var err error
		if path, err = sshconfig.DefaultPath(); err != nil {
			return fail(stderr, err)
		}
	}
	// Without -F, ssh also reads the system-wide file, so -F is only passed on.
	resolver := sshconfig.Resolver{Config: set.config}

	switch name {
	case "":
		if err := tui.Run(ctx, path, version, resolver, own); err != nil {
			return failConfig(stderr, path, err)
		}
		return exitOK
	case "check", "list":
		if own.Err != nil { // not worth stopping for
			_, _ = fmt.Fprintln(stderr, "ssc:", clean(own.Err.Error()))
		}
		s, err := sshconfig.Take(ctx, path, resolver)
		if err != nil {
			return failConfig(stderr, path, err)
		}
		switch {
		case set.format != "":
			return listFor(set.format, stdout, stderr, s, own.Config)
		case name == "list":
			return list(stdout, stderr, s)
		}
		return check(stdout, s)
	case control.HoldCommand:
		if err := holdLogin(ctx, resolver, flags.Arg(1), flags.Arg(2), flags.Arg(3)); err != nil {
			return fail(stderr, errors.New(cleanLines(err.Error())))
		}
		return exitOK
	case control.ProxyCommand:
		var err error
		if name := flags.Arg(1); flags.Arg(2) == "" {
			err = hold.ProxySession(ctx, name, os.Stdin, stdout)
		} else {
			err = hold.Proxy(ctx, name, net.JoinHostPort(flags.Arg(2), flags.Arg(3)), os.Stdin, stdout)
		}
		if err != nil {
			return fail(stderr, errors.New(clean(err.Error())))
		}
		return exitOK
	case "ssh":
		args := flags.Args()[1:]
		if set.config != "" {
			args = append([]string{"-F", set.config}, args...)
		}
		return ssh(ctx, args, own.Config, stderr)
	case panes.Command:
		return pane(ctx, flags.Arg(1), stderr)
	case connect.ConnectedCommand:
		connect.Connected()
		return exitOK
	case "export-ansible":
		return exportAnsible(os.Stdin, stdout, stderr)
	case "check-list":
		return checkLists(rest, set, os.Stdin, stdout, stderr)
	case "paths":
		printPaths(stdout, path)
		return exitOK
	case "version":
		_, _ = fmt.Fprintln(stdout, "ssc", version)
		return exitOK
	case "help":
		if len(rest) == 0 {
			usage(stdout)
			return exitOK
		}
		c, ok := find(rest[0])
		if !ok {
			return fail(stderr, errors.New(i18n.Tf("unknown command %q", rest[0])))
		}
		c.help(stdout)
		return exitOK
	case "completion":
		if len(rest) == 0 {
			return fail(stderr, errors.New(i18n.Tf("which shell? One of %s", strings.Join(shells(), ", "))))
		}
		script, err := completion(rest[0])
		if err == nil {
			_, err = stdout.Write(script)
		}
		if err != nil {
			return fail(stderr, err)
		}
		return exitOK
	case completeCommand:
		complete(stdout, flags.Args()[1:])
		return exitOK
	default:
		return fail(stderr, errors.New(i18n.Tf("unknown command %q", name)))
	}
}

// settings loads ssc's own settings and applies the language.
func settings() tui.Settings {
	var own tui.Settings
	if file, err := config.DefaultPath(); err == nil {
		own.Config, own.Err = config.Load(file)
		own.Path = file
		i18n.Use(own.Language)
		i18n.UseFormats(own.DateFormat, own.TimeFormat)
	}
	return own
}

func fail(w io.Writer, err error) int {
	_, _ = fmt.Fprintln(w, "ssc:", i18n.System(err.Error()))
	return exitFailure
}

// wrongFlag translates what the flag package says about a wrong option.
func wrongFlag(err error) error {
	text := err.Error()
	if name, ok := strings.CutPrefix(text, "flag provided but not defined: "); ok {
		return errors.New(i18n.Tf("there is no option %s", written(name)))
	}
	if name, ok := strings.CutPrefix(text, "flag needs an argument: "); ok {
		return errors.New(i18n.Tf("the option %s needs a value", written(name)))
	}
	if m := wrongValue.FindStringSubmatch(text); m != nil {
		return errors.New(i18n.Tf("wrong value %s for the option %s: %s", m[1], written(m[2]), m[3]))
	}
	return err
}

var wrongValue = regexp.MustCompile(`^invalid (?:boolean )?value (".*") for (?:flag )?(-\S+): (.*)$`)

// written writes the name of an option as the help does.
func written(name string) string {
	if name = strings.TrimLeft(name, "-"); len(name) > 1 {
		return "--" + name
	}
	return "-" + name
}

func failConfig(w io.Writer, path string, err error) int {
	if errors.Is(err, fs.ErrNotExist) {
		err = errors.New(i18n.Tf("No SSH config found at %s.", path))
	}
	return fail(w, err)
}

func check(w io.Writer, s *sshconfig.Survey) int {
	if len(s.Problems) == 0 {
		_, _ = fmt.Fprintln(w, i18n.Tf("No problems found. Hosts: %d, patterns: %d", len(s.Hosts), len(s.Patterns)))
		return exitOK
	}
	code := exitOK
	for _, p := range s.Problems {
		if p.Severity == sshconfig.Error {
			code = exitProblems
		}
		_, _ = fmt.Fprintf(w, "%s: %s: %s\n", clean(p.Where()), p.Severity.Label(), clean(p.Message()))
		for _, a := range p.Advice() {
			_, _ = fmt.Fprintf(w, "    %s %s\n", i18n.T("try:"), clean(a))
		}
	}
	return code
}

// clean keeps line breaks from ssh's messages readable and drops the rest.
func clean(s string) string {
	return sshconfig.Clean(i18n.System(strings.NewReplacer("\r\n", "; ", "\n", "; ", "\t", " ").Replace(s)))
}
