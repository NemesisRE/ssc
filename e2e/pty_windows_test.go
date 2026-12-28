package e2e

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"

	"github.com/charmbracelet/x/conpty"
)

// startInTerminal uses the pseudo console of Windows, which os/exec cannot do.
func startInTerminal(cmd *exec.Cmd) (terminal io.ReadWriteCloser, wait func() error, err error) {
	p, err := conpty.New(windowWidth, windowHeight, 0)
	if err != nil {
		return nil, nil, err
	}
	pid, handle, err := p.Spawn(cmd.Path, cmd.Args, &syscall.ProcAttr{Env: cmd.Env})
	if err != nil {
		_ = p.Close()
		return nil, nil, err
	}
	if cmd.Process, err = os.FindProcess(pid); err != nil {
		_ = p.Close()
		return nil, nil, err
	}
	_ = syscall.CloseHandle(syscall.Handle(handle))
	return p, func() error {
		state, err := cmd.Process.Wait()
		if err == nil && !state.Success() {
			err = fmt.Errorf("exit status %d", state.ExitCode())
		}
		return err
	}, nil
}
