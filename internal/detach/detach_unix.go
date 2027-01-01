//go:build unix

// Package detach runs programs that must not use the terminal.
package detach

import (
	"os/exec"
	"syscall"
)

// FromTerminal keeps a program from asking on the terminal, which shows the
// interface. BatchMode does not reach the ssh that it starts for a further jump
// host. The session of its own also lets the end reach both of them.
func FromTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(cmd.Environ(), "SSH_ASKPASS_REQUIRE=never")
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// Gently lets a program tidy up when it is stopped, for example the half of a file that
// rsync has written. WaitDelay says how long it has for that.
func Gently(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}
