package tui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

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
	strict bool // every exit code but 0 is a failure
	quiet  int  // this one needs no look at the terminal
	output bool // the output is not for the terminal
	out    io.Writer
	// ready reports that a command which never ends by itself has done its work.
	ready func() bool
}

func (s *session) SetStdin(r io.Reader) { s.cmd.Stdin = r }
func (s *session) SetStdout(w io.Writer) {
	if s.out = w; !s.output {
		s.cmd.Stdout = w
	}
}
func (s *session) SetStderr(w io.Writer) { s.cmd.Stderr = w }

func (s *session) Run() error {
	run := s.cmd.Run
	if s.detach {
		run = func() error { return runDetached(s.cmd) }
	}
	if s.ready != nil {
		run = s.untilReady
	}
	dbg(s.out, "before")
	err := run()
	dbg(s.out, "after")
	var exit *exec.ExitError
	if err == nil || (errors.As(err, &exit) && s.ready == nil && !s.strict && exit.ExitCode() != sshFailed) {
		return nil
	}
	if exit != nil && s.quiet != 0 && exit.ExitCode() == s.quiet {
		return err
	}
	_, _ = fmt.Fprintf(s.out, "\n%s", i18n.T("Press Enter to return to ssc."))
	_, _ = bufio.NewReader(s.cmd.Stdin).ReadString('\n')
	dbg(s.out, "read")
	return err
}

// untilReady leaves the command running once it is ready.
func (s *session) untilReady() error {
	if err := s.cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	for {
		select {
		case err := <-done:
			return err
		case <-time.After(100 * time.Millisecond):
			if s.ready() {
				return nil
			}
		}
	}
}
