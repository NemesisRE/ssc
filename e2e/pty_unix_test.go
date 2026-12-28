//go:build !windows

package e2e

import (
	"io"
	"os/exec"

	"github.com/creack/pty"
)

func startInTerminal(cmd *exec.Cmd) (terminal io.ReadWriteCloser, wait func() error, err error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: windowHeight, Cols: windowWidth})
	return f, cmd.Wait, err
}
