// Package detach runs programs that must not use the terminal.
package detach

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// FromTerminal keeps a program from asking on the terminal, which shows the
// interface.
func FromTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Env = append(cmd.Environ(), "SSH_ASKPASS_REQUIRE=never")
}

// Gently changes nothing here: Windows can only end a program at once.
func Gently(*exec.Cmd) {}
