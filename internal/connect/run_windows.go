package connect

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

// Run starts ssh and waits for it. Windows cannot replace a process.
func Run(program string, args, env []string) (int, error) {
	signal.Ignore(os.Interrupt)           // Ctrl+C is for ssh, which gets it as well
	cmd := exec.Command(program, args...) //nolint:gosec,noctx // the user's own call
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}
	return 0, err
}
