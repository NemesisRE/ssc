//go:build unix

package reach

import (
	"os/exec"
	"syscall"
)

// withoutTerminal keeps ssh from asking on the terminal, which shows the
// interface. BatchMode does not reach the ssh that it starts for a further jump
// host. The session of its own also lets the end reach both of them.
func withoutTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(cmd.Environ(), "SSH_ASKPASS_REQUIRE=never")
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
