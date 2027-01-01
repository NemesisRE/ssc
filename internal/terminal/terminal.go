// Package terminal runs programs that take over the terminal from the interface.
package terminal

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// sshFailed is the exit code ssh uses for its own errors. Any other code comes
// from the remote command and says nothing about the connection.
const sshFailed = 255

// Program is a program in the foreground, mostly ssh. If ssh itself fails, it waits for Enter:
// the interface would otherwise cover the error message at once.
type Program struct {
	Cmd    *exec.Cmd
	Detach bool   // the command moves to the background after the login
	Strict bool   // every exit code but 0 is a failure
	Quiet  int    // this one needs no look at the terminal
	Output bool   // the output is not for the terminal
	End    string // what to say while waiting for Enter, if it does not lead back to ssc
	out    io.Writer
	// Ready reports that a command which never ends by itself has done its work.
	Ready func() bool
	// LoggedIn reports that ssh has got through. What it says at the end is then no reason to
	// wait: the session was there, and has ended.
	LoggedIn func() bool
}

// ErrLost means that a session has not ended by itself: the host has closed the connection, for
// example to restart, or the network is gone.
var ErrLost = i18n.Error("the connection was lost")

// SetStdin is for tea.Exec.
func (s *Program) SetStdin(r io.Reader) { s.Cmd.Stdin = r }

// SetStdout is for tea.Exec.
func (s *Program) SetStdout(w io.Writer) {
	if s.out = w; !s.Output {
		s.Cmd.Stdout = w
	}
}

// SetStderr is for tea.Exec.
func (s *Program) SetStderr(w io.Writer) { s.Cmd.Stderr = w }

// Run starts the program and waits for its end. A failure of ssh waits for Enter.
func (s *Program) Run() error {
	run := s.Cmd.Run
	if s.Detach {
		run = func() error { return runDetached(s.Cmd) }
	}
	if s.Ready != nil {
		run = s.untilReady
	}
	restore := keepTerminal(s.Cmd.Stdin)
	err := run()
	restore()
	var exit *exec.ExitError
	if err == nil || (errors.As(err, &exit) && s.Ready == nil && !s.Strict && exit.ExitCode() != sshFailed) {
		return nil
	}
	if exit != nil && s.Quiet != 0 && exit.ExitCode() == s.Quiet {
		return err
	}
	if exit != nil && s.LoggedIn != nil && exit.ExitCode() == sshFailed && s.LoggedIn() {
		return ErrLost
	}
	waitForEnter(s.Cmd.Stdin, s.out, cmp.Or(s.End, i18n.T("Press Enter to return to ssc.")))
	return err
}

// keepTerminal returns a function that brings the terminal back to its present
// state, in case a program leaves it as it used it.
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
func waitForEnter(in io.Reader, out io.Writer, text string) {
	_, _ = fmt.Fprintf(out, "\n%s", text)
	buf := make([]byte, 4096) // a whole line, so that nothing is left for the next time
	for {
		// Whoever used the terminal before ssc can have left it without line input. Then
		// Enter is only a \r, and Ctrl+C is a key as well.
		n, err := in.Read(buf)
		if err != nil || bytes.ContainsAny(buf[:n], "\r\n\x03") {
			return
		}
	}
}

// untilReady leaves the command running once it is ready.
func (s *Program) untilReady() error {
	if err := s.Cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- s.Cmd.Wait() }()
	for {
		select {
		case err := <-done:
			return err
		case <-time.After(100 * time.Millisecond):
			if s.Ready() {
				return nil
			}
		}
	}
}

// Task is work of ssc itself in the foreground, such as changing a list: Git can ask for
// a login there, and the server can answer with a link.
type Task struct {
	Do          func(in io.Reader, out, errOut io.Writer) error
	Wait        bool // also after success
	In          io.Reader
	Out, ErrOut io.Writer
}

// SetStdin is for tea.Exec.
func (p *Task) SetStdin(r io.Reader) { p.In = r }

// SetStdout is for tea.Exec.
func (p *Task) SetStdout(w io.Writer) { p.Out = w }

// SetStderr is for tea.Exec.
func (p *Task) SetStderr(w io.Writer) { p.ErrOut = w }

// Run does the work and waits for Enter if there is something to read.
func (p *Task) Run() error {
	restore := keepTerminal(p.In)
	err := p.Do(p.In, p.Out, p.ErrOut)
	restore()
	if err != nil {
		_, _ = fmt.Fprintln(p.Out, sshconfig.Clean(i18n.System(strings.Join(strings.Fields(err.Error()), " "))))
	}
	if err != nil || p.Wait {
		waitForEnter(p.In, p.Out, i18n.T("Press Enter to return to ssc."))
	}
	return err
}
