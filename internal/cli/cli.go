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
	"strings"
	"text/tabwriter"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/hold"
	"github.com/NemesisRE/ssc/internal/i18n"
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
	flags := flag.NewFlagSet("ssc", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	sshConfig := flags.String("F", "", "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprint(stdout, i18n.T(i18n.Usage))
			return exitOK
		}
		return fail(stderr, err)
	}

	var own tui.Settings
	if file, err := config.DefaultPath(); err == nil {
		moved := config.Migrate(file)
		own.Config, own.Err = config.Load(file)
		if moved != nil {
			own.Err = moved
		}
		own.Path = file
		i18n.Use(own.Language)
	}

	path := *sshConfig
	if path == "" {
		var err error
		if path, err = sshconfig.DefaultPath(); err != nil {
			return fail(stderr, err)
		}
	}
	// Without -F, ssh also reads the system-wide file, so -F is only passed on.
	resolver := sshconfig.Resolver{Config: *sshConfig}

	switch command := flags.Arg(0); command {
	case "":
		if err := tui.Run(ctx, path, resolver, own); err != nil {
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
		if command == "list" {
			return list(stdout, stderr, s)
		}
		return check(stdout, s)
	case control.HoldCommand:
		if err := holdLogin(ctx, resolver, flags.Arg(1), flags.Arg(2)); err != nil {
			return fail(stderr, errors.New(cleanLines(err.Error())))
		}
		return exitOK
	case control.ProxyCommand:
		address := net.JoinHostPort(flags.Arg(2), flags.Arg(3))
		if err := hold.Proxy(ctx, flags.Arg(1), address, os.Stdin, stdout); err != nil {
			return fail(stderr, errors.New(clean(err.Error())))
		}
		return exitOK
	case "ssh":
		args := flags.Args()[1:]
		if *sshConfig != "" {
			args = append([]string{"-F", *sshConfig}, args...)
		}
		return ssh(ctx, args, stderr)
	case connect.ConnectedCommand:
		connect.Connected()
		return exitOK
	case "export-ansible":
		return exportAnsible(os.Stdin, stdout, stderr)
	case "version":
		_, _ = fmt.Fprintln(stdout, "ssc", version)
		return exitOK
	case "help":
		_, _ = fmt.Fprint(stdout, i18n.T(i18n.Usage))
		return exitOK
	default:
		return fail(stderr, errors.New(i18n.Tf("unknown command %q", command)))
	}
}

func fail(w io.Writer, err error) int {
	_, _ = fmt.Fprintln(w, "ssc:", err)
	return exitFailure
}

func failConfig(w io.Writer, path string, err error) int {
	if errors.Is(err, fs.ErrNotExist) {
		err = errors.New(i18n.Tf("No SSH config found at %s.", path))
	}
	return fail(w, err)
}

func check(w io.Writer, s *sshconfig.Survey) int {
	if len(s.Problems) == 0 {
		_, _ = fmt.Fprintln(w, i18n.Tf("%d hosts, %d patterns, no problems found.", len(s.Hosts), len(s.Patterns)))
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

func list(stdout, stderr io.Writer, s *sshconfig.Survey) int {
	code := exitOK
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, i18n.T("NAME\tADDRESS\tJUMP HOST\tSOURCE"))
	for i, h := range s.Hosts {
		set := s.Settings[i]
		row := []string{h.Name, set.HostName, set.ProxyJump, h.File}
		if set.Err != nil {
			row[1], row[2] = "?", "?"
			code = exitProblems
			_, _ = fmt.Fprintf(stderr, "ssc: %s\n", clean(i18n.Tf("ssh cannot use %q: %s", h.Name, set.Err.Error())))
		}
		for j, v := range row {
			if row[j] = clean(v); row[j] == "" {
				row[j] = "-"
			}
		}
		_, _ = fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	if err := tw.Flush(); err != nil {
		return fail(stderr, err)
	}
	return code
}

// clean keeps line breaks from ssh's messages readable and drops the rest.
func clean(s string) string {
	return sshconfig.Clean(strings.NewReplacer("\r\n", "; ", "\n", "; ", "\t", " ").Replace(s))
}
