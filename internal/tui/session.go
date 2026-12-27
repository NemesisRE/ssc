package tui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// sshFailed is the exit code ssh uses for its own errors. Any other code comes
// from the remote command and says nothing about the connection.
const sshFailed = 255

// session runs ssh in the foreground. If ssh itself fails, it waits for Enter:
// the interface would otherwise cover the error message at once.
type session struct {
	cmd    *exec.Cmd
	detach bool // the command moves to the background after the login
}

func (s *session) SetStdin(r io.Reader)  { s.cmd.Stdin = r }
func (s *session) SetStdout(w io.Writer) { s.cmd.Stdout = w }
func (s *session) SetStderr(w io.Writer) { s.cmd.Stderr = w }

func (s *session) Run() error {
	run := s.cmd.Run
	if s.detach {
		run = func() error { return runDetached(s.cmd) }
	}
	err := run()
	var exit *exec.ExitError
	if err == nil || (errors.As(err, &exit) && exit.ExitCode() != sshFailed) {
		return nil
	}
	_, _ = fmt.Fprintf(s.cmd.Stdout, "\n%s", i18n.T("Press Enter to return to ssc."))
	_, _ = bufio.NewReader(s.cmd.Stdin).ReadString('\n')
	return err
}
