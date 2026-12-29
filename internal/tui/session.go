package tui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"golang.org/x/term"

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
	restore := keepTerminal(s.cmd.Stdin)
	err := run()
	dbg(s.out, "after")
	restore()
	var exit *exec.ExitError
	if err == nil || (errors.As(err, &exit) && s.ready == nil && !s.strict && exit.ExitCode() != sshFailed) {
		return nil
	}
	if exit != nil && s.quiet != 0 && exit.ExitCode() == s.quiet {
		return err
	}
	waitForEnter(s.cmd.Stdin, s.out)
	dbg(s.out, "read")
	return err
}

// keepTerminal returns a function that brings the terminal back to its present
// state. Some builds of ssh and git leave it as they used it.
func keepTerminal(in io.Reader) (restore func()) {
	f, ok := in.(interface{ Fd() uintptr })
	if !ok {
		return func() {}
	}
	state, err := term.GetState(int(f.Fd()))
	if err != nil {
		return func() {} // not a terminal
	}
	return func() { _ = term.Restore(int(f.Fd()), state) }
}

// waitForEnter leaves the output of a program on the screen until Enter.
func waitForEnter(in io.Reader, out io.Writer) {
	_, _ = fmt.Fprintf(out, "\n%s", i18n.T("Press Enter to return to ssc."))
	defer dbgWatch()()
	buf := make([]byte, 4096) // a whole line, so that nothing is left for the next time
	for {
		// Without line input, Enter is only a \r, and Ctrl+C comes as a key as well.
		n, err := in.Read(buf)
		dbg(out, fmt.Sprintf("got %q %v", buf[:n], err))
		if err != nil || bytes.ContainsAny(buf[:n], "\r\n\x03") {
			return
		}
	}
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
