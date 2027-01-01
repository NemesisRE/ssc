package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"

	"golang.org/x/term"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/terminal"
)

// sshFailed is what ssh returns for its own errors.
const sshFailed = 255

// ssh takes the place of the ssh program, for example by an alias.
func ssh(ctx context.Context, args []string, cfg config.Config, stderr io.Writer) int {
	raw, kitten := args, ""
	if cfg.KittenSSH && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		kitten = connect.Kitten(os.Getenv)
	}
	program, args, env, err := connect.Command(ctx, self(), kitten, args)
	if err == nil {
		listDir, _ := hostlist.DefaultDir()
		networkPath, _ := network.DefaultPath()
		if cat := network.LoadCatalog(cfg, listDir, networkPath); len(cat.HostNetworks) > 0 {
			if warn := connect.CheckNetwork(ctx, program, raw, cat, network.Checker{}); warn != "" {
				_, _ = fmt.Fprintln(stderr, "ssc:", clean(warn))
			}
		}
		var code int
		if code, err = connect.Run(program, args, env); err == nil {
			return code
		}
	}
	fail(stderr, err)
	return sshFailed
}

func self() string {
	if path, err := os.Executable(); err == nil {
		return path
	}
	return os.Args[0]
}

// pane is what runs in a pane beside others. It is ssc ssh, but the pane stays open if ssh
// fails: it would otherwise take the reason along.
func pane(ctx context.Context, arg string, stderr io.Writer) int {
	host, file, err := panes.Session(arg)
	if err != nil {
		return fail(stderr, err)
	}
	args := []string{"ssh", "--", host}
	if file != "" {
		args = append([]string{"-F", file}, args...)
	}
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)          // Ctrl+C is for ssh, which gets it as well
	cmd := exec.CommandContext(ctx, self(), args...) //nolint:gosec // ssc itself, no shell
	p := &terminal.Program{Cmd: cmd, End: i18n.T("Press Enter to close this window.")}
	p.SetStdin(os.Stdin)
	p.SetStdout(os.Stdout)
	p.SetStderr(os.Stderr)
	if p.Run() != nil {
		return sshFailed
	}
	return exitOK
}
